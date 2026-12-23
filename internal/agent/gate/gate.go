// Package gate 实现内置 agent 的工具权限门禁。
package gate

import (
	"encoding/json"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"mcode/internal/agent/patch"
	"mcode/internal/harness"
	"mcode/internal/providers/loginenv"
)

// Input 保存一次工具调用的门禁输入，对应 TS 的 gate、event 和 cwd。
type Input struct {
	Mode harness.PermissionMode
	Plan bool
	// Sandboxed 为 true 表示 bash 在只读 OS 沙箱里运行，本地写入由内核拦截，门禁只拦远程写。
	Sandboxed   bool
	FinalReport bool
	ToolName    string
	ToolID      string
	Args        json.RawMessage
	// ReadOnlyHint 由已解析的工具描述的 ReadOnly 提供，不来自模型参数。
	ReadOnlyHint   bool
	WorkDir        string
	AdditionalDirs []string
	// ControlPlanePaths 包含调用方需要保护的额外控制面文件或目录。
	ControlPlanePaths []string
	// HardLocked 表示当前线程是看板任务执行会话，危险命令需要用户先答决策卡。
	HardLocked bool
	// HardLockOverride 非空表示任务已获一次性解锁，只对本次运行有效。
	HardLockOverride string
}

// Action 表示门禁决定，对应 TS 的 verdictWithoutAsking。
type Action string

const (
	// Allow 表示直接放行。
	Allow Action = "allow"
	// Deny 表示直接拦截。
	Deny Action = "deny"
	// Ask 表示需要询问用户。
	Ask Action = "ask"
	// DefaultBashTimeout 是 bash 未指定有效超时时的默认值。
	DefaultBashTimeout = 300 * time.Second
	// MaxBashTimeout 是 bash 超时上限。
	MaxBashTimeout = 1800 * time.Second
)

// Verdict 保存门禁决定及需要用户授权时的请求。
type Verdict struct {
	Action     Action
	Reason     string
	Request    harness.ApprovalRequest
	SessionKey string
}

// Session 保存本会话中用户允许的非敏感请求。
type Session struct {
	mu      sync.RWMutex
	allowed map[string]bool
}

// Allowed 判断请求是否已获本会话授权。
func (s *Session) Allowed(key string) bool {
	if key == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.allowed[key]
}

// Remember 记录本会话授权。
func (s *Session) Remember(key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.allowed == nil {
		s.allowed = make(map[string]bool)
	}
	s.allowed[key] = true
}

// ClampBashTimeout 按 TS 的 tool_call 处理默认 bash 超时和上限。
func ClampBashTimeout(seconds float64) time.Duration {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return DefaultBashTimeout
	}
	if seconds > 1800 {
		return MaxBashTimeout
	}
	return time.Duration(seconds * float64(time.Second))
}

// PlanModePrompt 返回 TS 的 PLAN_PROMPT。
func PlanModePrompt() string {
	return "Plan mode is on, so this turn is read-only: no file edits and no commands that change state. You can still investigate: read files, use grep / find / ls, run read-only shell commands (ls, cat, rg, git status, ...), and call the mcode MCP tools. Look into the task, then finish with the plan written in markdown."
}

// PlanSubmitPrompt 说明怎样提交计划，只在本轮带 exit_plan_mode 时追加。
func PlanSubmitPrompt() string {
	return "When the plan is ready, submit it with the exit_plan_mode tool instead of writing it as a reply."
}

// ReadOnlyPrompt 根据实际门禁白名单说明只读命令的使用范围。
func ReadOnlyPrompt(sandboxed bool) string {
	if sandboxed {
		return "Read-only mode: shell commands run in an OS sandbox. Local writes fail except under $TMPDIR; writing to remotes or devices (git push, curl with a body or non-GET method, gh writes, ssh/scp/rsync, adb install/push or shell writes) is refused. Other commands run normally."
	}
	var commands []string
	_, _, kind := loginenv.CommandShell("")
	powerShell := runtime.GOOS == "windows" && kind != "Git Bash"
	for _, name := range strings.Fields(safe) {
		if strings.Contains(name, "-") {
			if !powerShell {
				continue
			}
			parts := strings.Split(name, "-")
			for i, part := range parts {
				parts[i] = strings.ToUpper(part[:1]) + part[1:]
			}
			name = strings.Join(parts, "-")
		} else if strings.Contains(" gci gc gi gp gl gcm gps gsv sls select measure group ft fl ", " "+name+" ") {
			continue
		}
		commands = append(commands, name)
	}
	return "Read-only mode: only allowlisted read commands run. Do not retry denied commands with different syntax. Commands: " + strings.Join(commands, " ") +
		"; git " + strings.Join(strings.Fields(git), ", git ") + " (read options only; branch: " + strings.TrimSpace(branch) + "); find excludes " + strings.TrimSpace(find) +
		"; go version/env/list/doc/mod graph/mod why; gh read operations; adb devices, logcat -d, shell read commands; curl GET. Syntax: no redirects to files, no $vars or $(...), no unquoted parentheses or braces, no background &."
}

// IsLookOnly 对应 TS 的 LOOK_ONLY_TOOLS。
// bash_output 只读；kill_bash 只停止本引擎自己启动的后台任务，不改变外部状态。
func IsLookOnly(name string) bool {
	switch name {
	case "read", "recall", "list_files", "search_text", "grep", "find", "ls", "mcode_mcp_list", "ask_user_question", "exit_plan_mode", "todo_write", "vision", "bash_output", "kill_bash":
		return true
	}
	return false
}

// argString 按键名取字符串参数。先精确匹配；匹配不到时退回大小写不敏感匹配，
// 因为部分 provider 用 struct 解析参数，encoding/json 的键名匹配不区分大小写。
func argString(args map[string]any, key string) string {
	if value, ok := args[key]; ok {
		if s, ok := value.(string); ok {
			return s
		}
	}
	for k, value := range args {
		if !strings.EqualFold(k, key) {
			continue
		}
		if s, ok := value.(string); ok {
			return s
		}
	}
	return ""
}

// Check 对应 TS 的 kindOf、checkSensitive 和 verdictWithoutAsking。
func Check(in Input) Verdict {
	var args map[string]any
	_ = json.Unmarshal(in.Args, &args)
	str := func(key string) string {
		return argString(args, key)
	}
	kind := harness.RequestKindTool
	if in.ToolName == "bash" {
		kind = harness.RequestKindCommand
	} else if in.ToolName == "write" || in.ToolName == "edit" || in.ToolName == "apply_patch" {
		kind = harness.RequestKindFileChange
	}
	command := str("command")
	// 硬锁只作用于看板任务的 bash 类调用；普通交互会话 HardLocked 为 false，行为不变。
	if in.HardLocked && in.ToolName == "bash" {
		if lock, hit := CheckHardLock(command, in.HardLockOverride); hit {
			return Verdict{Action: Deny, Reason: "Dangerous operation locked; the user must answer the decision card to unlock it: " + lock.Reason}
		}
	}
	webFetch := in.ToolName == "web_fetch" || in.ToolName == "mcp__magpie_search__web_search" || in.ToolName == "mcp__magpie_search__web_fetch"
	var patchPaths []string
	if in.ToolName == "apply_patch" {
		patchPaths, _ = patch.Paths(str("input"))
	}
	sensitive := checkSensitive(in, args, kind, command)
	// 最终报告阶段禁用全部工具；对应 verdictWithoutAsking。
	if in.FinalReport {
		return Verdict{Action: Deny, Reason: "Blocked by mcode: this turn is only for the final report, so tools are off."}
	}
	commandReads := kind == harness.RequestKindCommand && (OnlyReads(command) || in.Sandboxed && !RemoteWrites(command))
	reads := IsLookOnly(in.ToolName) || commandReads || webFetch
	// 计划模式允许无敏感内容的调研，内置 MCP 交给常规规则。
	if in.Plan {
		if reads {
			if sensitive == "" {
				return Verdict{Action: Allow}
			}
		} else if !strings.HasPrefix(in.ToolName, "mcp__mcode__") {
			return Verdict{Action: Deny, Reason: "Blocked by mcode: plan mode only allows reading."}
		}
	}
	if in.Mode == harness.ModeReadOnly && !reads && !in.ReadOnlyHint && !(in.Plan && strings.HasPrefix(in.ToolName, "mcp__mcode__")) {
		if in.ToolName == "bash" {
			if in.Sandboxed {
				return Verdict{Action: Deny, Reason: "Read-only mode cannot write to remotes or devices (git push, curl data submission, gh write operations, ssh, adb install/push/shell write operations, etc.). Research only; locally only $TMPDIR is writable."}
			}
			return Verdict{Action: Deny, Reason: "Read-only mode can only run read-only commands. Use ls, cat, sed -n, rg, git log, go doc, or the read/grep tools; do not rephrase and retry a denied command."}
		}
		return Verdict{Action: Deny, Reason: "Read-only mode does not allow modifications: " + in.ToolName}
	}
	// 敏感调用总要询问，其余按模式决定放行。
	if sensitive == "" {
		if IsLookOnly(in.ToolName) || in.Mode == harness.ModeReadOnly && in.ReadOnlyHint || in.Mode == harness.ModeFullAccess || webFetch && (in.Mode == harness.ModeAuto || in.Mode == harness.ModeAutoAcceptEdits || in.Mode == harness.ModeReadOnly) || (in.Mode == harness.ModeAuto || in.Mode == harness.ModeAutoAcceptEdits) && kind == harness.RequestKindFileChange || (in.Mode == harness.ModeAuto || in.Mode == harness.ModeAutoAcceptEdits || in.Mode == harness.ModeReadOnly) && commandReads {
			return Verdict{Action: Allow}
		}
	}
	summary := ""
	switch {
	case in.ToolName == "apply_patch":
		summary = strings.Join(patchPaths, ", ")
	case webFetch:
		summary = str("url")
	case kind == harness.RequestKindCommand:
		summary = str("command")
	case kind == harness.RequestKindFileChange:
		summary = str("path")
	default:
		for _, k := range []string{"path", "pattern", "glob"} {
			if summary = str(k); summary != "" {
				break
			}
		}
	}
	name := in.ToolName
	if name == "" {
		name = "tool"
	}
	req := harness.ApprovalRequest{ToolID: in.ToolID, ToolName: name, Input: in.Args, Summary: summary, Sensitive: sensitive, Kind: kind}
	key := ""
	if sensitive == "" {
		b, err := json.Marshal([]any{in.ToolName, args})
		if err == nil {
			key = string(b)
		}
	}
	return Verdict{Action: Ask, Request: req, SessionKey: key}
}

// SensitiveFor 为外部 provider 的审批请求补算敏感标记；返回值同 checkSensitive。
func SensitiveFor(kind harness.RequestKind, toolName string, input json.RawMessage, command string, workDir string) string {
	var args map[string]any
	_ = json.Unmarshal(input, &args)
	return checkSensitive(Input{ToolName: toolName, WorkDir: workDir}, args, kind, command)
}

var nullRedirect = regexp.MustCompile(`(?i)\d*&?>>?\s*(?:/dev/null|\$null|NUL)([\s;|&]|$)`)
var fdRedirect = regexp.MustCompile(`\d?>&\d`)

// sc 在 Windows PowerShell 5.1 中是 Set-Content 的别名，所以不能加入白名单。
var safe = " ls cat head tail wc grep rg find tree du stat file pwd echo which sort diff cd whoami id uname printenv nl cut tr basename dirname realpath readlink md5 md5sum shasum sha1sum sha256sum od hexdump strings df uptime sw_vers ps jq true false tac rev paste comm cmp column fold expand seq cksum sha512sum b2sum type dir netstat where tasklist systeminfo findstr get-childitem gci get-content gc get-item gi get-itemproperty gp get-location gl test-path resolve-path split-path join-path get-filehash get-command gcm get-process gps get-service gsv get-date get-acl get-computerinfo get-ciminstance get-netipaddress get-nettcpconnection get-winevent select-string sls select-object select sort-object measure-object measure group-object group compare-object format-table ft format-list fl format-wide out-string convertto-json convertfrom-json write-output where-object "
var git = " status log diff show blame branch ls-files describe rev-parse rev-list shortlog cat-file ls-tree ls-remote show-ref name-rev merge-base for-each-ref count-objects grep whatchanged tag remote config reflog hash-object "
var branch = " -a -r -v -vv --list --all --remotes --show-current --verbose --contains --merged --no-merged "
var find = " -delete -exec -execdir -ok -okdir -fprint -fprint0 -fprintf -fls "

func goCheckArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		switch name {
		case "-v", "-race", "-short", "-failfast", "-fullpath", "-trimpath", "-a", "-n", "-x", "-json", "-benchmem", "-cover":
			if hasValue && value != "true" && value != "false" {
				return false
			}
		case "-timeout", "-run", "-count", "-tags", "-bench", "-benchtime", "-cpu", "-parallel", "-p", "-vet", "-shuffle", "-skip", "-C", "-list", "-covermode":
			if !hasValue {
				i++
				if i >= len(args) || strings.HasPrefix(args[i], "-") {
					return false
				}
			} else if value == "" {
				return false
			}
		case "-o":
			if !hasValue {
				i++
				if i >= len(args) {
					return false
				}
				value = args[i]
			}
			if value != "/dev/null" && !strings.EqualFold(value, "NUL") {
				return false
			}
		case "-mod":
			if !hasValue {
				i++
				if i >= len(args) {
					return false
				}
				value = args[i]
			}
			if value != "readonly" && value != "vendor" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// OnlyReads 判断 shell 命令是否仅包含允许的只读操作。
func OnlyReads(command string) bool {
	return onlyReads(command, false)
}

// OnlyReadsOrGoChecks 判断 shell 命令是否仅包含只读操作或有范围的 go 检查（只读档子代理可跑有范围的 go 检查）。
func OnlyReadsOrGoChecks(command string) bool {
	return onlyReads(command, true)
}

var currentOS = runtime.GOOS

var (
	timeoutDurationRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[smhd]?$`)
	perlAlarmRe       = regexp.MustCompile(`^alarm\s+[0-9]+(?:\.[0-9]+)?\s*;\s*exec\s+@ARGV\s*;?$`)
	sedPrintScriptRe  = regexp.MustCompile(`^(([0-9$]+,)?[0-9$]+p)(;([0-9$]+,)?[0-9$]+p)*$`)
)

func isEnvNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func matchSafeEnvVar(s string) int {
	for _, braced := range []string{"${HOME}", "${TMPDIR}"} {
		if strings.HasPrefix(s, braced) {
			return len(braced)
		}
	}
	for _, plain := range []string{"$HOME", "$TMPDIR"} {
		if strings.HasPrefix(s, plain) && (len(s) == len(plain) || !isEnvNameByte(s[len(plain)])) {
			return len(plain)
		}
	}
	return 0
}

func isBraceItemByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._/*?+-", rune(c))
}

func matchBraceExpansion(text string, start int) (int, bool) {
	end := 0
	hasComma := false
	for j := start + 1; j < len(text); j++ {
		c := text[j]
		if c == '}' {
			end = j
			break
		}
		if c == ',' {
			hasComma = true
			continue
		}
		if !isBraceItemByte(c) {
			return 0, false
		}
	}
	if end == 0 || !hasComma || end == start+1 {
		return 0, false
	}
	prevAdj := start > 0 && (isBraceItemByte(text[start-1]) || text[start-1] == '=')
	nextAdj := end+1 < len(text) && isBraceItemByte(text[end+1])
	if !prevAdj && !nextAdj {
		return 0, false
	}
	return end, true
}

func normalizeCommandName(p string) (string, bool) {
	if strings.HasPrefix(p, "/") {
		if path.Dir(p) != "/bin" && path.Dir(p) != "/usr/bin" {
			return "", false
		}
		p = filepath.Base(p)
	}
	return strings.TrimSuffix(strings.ToLower(p), ".exe"), true
}

func isAllowedWrapperEnv(token string) (matched, allowed bool) {
	key, val, ok := strings.Cut(token, "=")
	if !ok {
		return false, false
	}
	switch key {
	case "CGO_ENABLED":
		return true, val == "0" || val == "1"
	case "LC_ALL", "LANG", "TZ", "NO_COLOR", "GOOS", "GOARCH", "GOTOOLCHAIN":
		if val == "" {
			return true, false
		}
		for i := 0; i < len(val); i++ {
			c := val[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._/:+-", rune(c))) {
				return true, false
			}
		}
		return true, true
	default:
		return true, false
	}
}

func stripWrapperLayer(t []string, p string) (next []string, stripped, ok bool) {
	if matched, allowed := isAllowedWrapperEnv(t[0]); matched {
		if !allowed {
			return nil, false, false
		}
		return t[1:], true, true
	}
	switch p {
	case "rtk":
		rest := t[1:]
		if len(rest) == 0 {
			return rest, true, true
		}
		switch rest[0] {
		case "bypass", "proxy", "err", "test", "summary":
			rest = rest[1:]
		case "run":
			// run 带 - 开头参数时是 shell 字符串模式，无法按 argv 判断。
			if len(rest) > 1 && strings.HasPrefix(rest[1], "-") {
				return nil, false, false
			}
			rest = rest[1:]
		case "read", "smart", "json", "deps", "log":
			// 读取文件参数并输出，等同 cat；复制切片，不改原 token。
			rest = append([]string{"cat"}, rest[1:]...)
		}
		return rest, true, true
	case "time":
		rest := t[1:]
		if len(rest) > 0 && rest[0] == "-p" {
			rest = rest[1:]
		}
		return rest, true, true
	case "timeout", "gtimeout":
		idx := 1
		for idx < len(t) {
			a := t[idx]
			if a == "--foreground" || a == "--preserve-status" {
				idx++
				continue
			}
			if a == "-k" || a == "--kill-after" || a == "-s" || a == "--signal" {
				if idx+1 >= len(t) || t[idx+1] == "" {
					return nil, false, false
				}
				idx += 2
				continue
			}
			if strings.HasPrefix(a, "--kill-after=") {
				if a[len("--kill-after="):] == "" {
					return nil, false, false
				}
				idx++
				continue
			}
			if strings.HasPrefix(a, "--signal=") {
				if a[len("--signal="):] == "" {
					return nil, false, false
				}
				idx++
				continue
			}
			break
		}
		if idx >= len(t) || !timeoutDurationRe.MatchString(t[idx]) {
			return nil, false, false
		}
		return t[idx+1:], true, true
	case "perl":
		if len(t) < 4 || t[1] != "-e" || !perlAlarmRe.MatchString(strings.TrimSpace(t[2])) {
			return nil, false, false
		}
		rest := t[3:]
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		return rest, true, true
	}
	return t, false, true
}

func isDoubleQuoteEscapable(c byte) bool {
	return c == '"' || c == '\\' || c == '$' || c == '`' || c == '\n'
}

func onlyReads(command string, allowGoChecks bool) bool {
	if strings.TrimSpace(command) == "" {
		return false
	}
	// 丢弃输出及复制文件描述符不属于写文件。
	text := nullRedirect.ReplaceAllString(command, "$1")
	text = fdRedirect.ReplaceAllString(text, "")
	windows := currentOS == "windows"
	if windows && (strings.ContainsAny(text, "\r\n`") || strings.Contains(text, "$(")) {
		return false
	}
	// 仅在引号外拆分命令；引号未闭合时保守处理。
	var pieces []string
	start := 0
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote == '\'' {
			if !windows && (c == '\r' || c == '\n' || c == '`' || c == '$' && i+1 < len(text) && text[i+1] == '(') {
				return false
			}
			if c == '\'' {
				quote = 0
			}
			continue
		}
		if c == '\\' {
			if quote == 0 {
				if i+1 < len(text) {
					next := text[i+1]
					if next == '\\' {
						i++
						continue
					}
					if !windows {
						if next == '\r' && i+2 < len(text) && text[i+2] == '\n' {
							i += 2
							continue
						}
						if next == '\n' || next == ' ' || next == '(' || next == ')' {
							i++
							continue
						}
					}
					if next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z' || next >= '0' && next <= '9' || strings.ContainsRune("._-/:", rune(next)) {
						continue
					}
				}
				return false
			}
			// Windows 下 PowerShell 双引号内反斜杠不转义，仅在非 Windows 下按 POSIX 规则识别双引号转义。
			if windows {
				if quote == '"' && i+1 < len(text) && text[i+1] == '"' {
					return false
				}
				i++
				continue
			}
			if i+1 < len(text) && isDoubleQuoteEscapable(text[i+1]) {
				i++
			}
			continue
		}
		if !windows && (c == '\r' || c == '\n' || c == '`') {
			return false
		}
		if c == '$' {
			if n := matchSafeEnvVar(text[i:]); n > 0 {
				i += n - 1
				continue
			}
			if quote == 0 || i+1 < len(text) && (text[i+1] >= 'a' && text[i+1] <= 'z' || text[i+1] >= 'A' && text[i+1] <= 'Z' || text[i+1] >= '0' && text[i+1] <= '9' || strings.ContainsRune("_{(@*#?$!-", rune(text[i+1]))) {
				return false
			}
		}
		if quote == '"' {
			if c == '"' {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '{' {
			if end, ok := matchBraceExpansion(text, i); ok {
				i = end
				continue
			}
			return false
		}
		if strings.ContainsRune("<>(){}", rune(c)) {
			return false
		}
		if c == '&' {
			if i+1 < len(text) && text[i+1] == '&' {
				pieces = append(pieces, text[start:i])
				i++
				start = i + 1
				continue
			}
			return false
		}
		if c == '|' || c == ';' {
			pieces = append(pieces, text[start:i])
			if c == '|' && i+1 < len(text) && text[i+1] == '|' {
				i++
			}
			start = i + 1
		}
	}
	if quote != 0 {
		return false
	}
	pieces = append(pieces, text[start:])
	for _, piece := range pieces {
		var t []string
		var word strings.Builder
		var q byte
		started := false
		for i := 0; i < len(piece); i++ {
			c := piece[i]
			if c == '\\' && q == 0 && !windows && i+1 < len(piece) {
				next := piece[i+1]
				if next == '\r' && i+2 < len(piece) && piece[i+2] == '\n' {
					i += 2
					continue
				}
				if next == '\n' {
					i++
					continue
				}
				if next == ' ' || next == '(' || next == ')' {
					i++
					word.WriteByte(next)
					started = true
					continue
				}
			}
			if c == '\\' && q == '"' && i+1 < len(piece) {
				next := piece[i+1]
				if windows {
					i++
					word.WriteByte(next)
					started = true
					continue
				}
				if next == '\n' {
					i++
					continue
				}
				if isDoubleQuoteEscapable(next) {
					i++
					word.WriteByte(next)
					started = true
					continue
				}
			}
			if c == '\'' || c == '"' {
				if q == 0 {
					q = c
					started = true
					continue
				}
				if q == c {
					q = 0
					continue
				}
			}
			if q == 0 && (c == ' ' || c == '\t') {
				if started {
					t = append(t, word.String())
					word.Reset()
					started = false
				}
				continue
			}
			word.WriteByte(c)
			started = true
		}
		if started {
			t = append(t, word.String())
		}
		if len(t) == 0 {
			continue
		}
		p, ok := normalizeCommandName(t[0])
		if !ok {
			return false
		}
		for layer := 0; layer < 16; layer++ {
			next, stripped, ok := stripWrapperLayer(t, p)
			if !ok {
				return false
			}
			if !stripped {
				break
			}
			if len(next) == 0 {
				return false
			}
			t = next
			p, ok = normalizeCommandName(t[0])
			if !ok {
				return false
			}
			if layer == 15 {
				// 有界剥离达到上限仍为包装器时拒绝。
				if _, stillWrapped, _ := stripWrapperLayer(t, p); stillWrapped {
					return false
				}
			}
		}
		switch p {
		case "base64":
			for _, a := range t[1:] {
				if a == "-o" || strings.HasPrefix(a, "--output") {
					return false
				}
			}
			continue
		case "fd", "fdfind":
			for _, a := range t[1:] {
				name, _, _ := strings.Cut(a, "=")
				if name == "--exec" || name == "--exec-batch" || strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a[1:], "xX") {
					return false
				}
			}
			continue
		case "ipconfig":
			if len(t) != 1 && (len(t) != 2 || !strings.Contains(" /all -all /displaydns ", " "+strings.ToLower(t[1])+" ")) {
				return false
			}
			continue
		case "reg":
			if len(t) < 2 || !strings.EqualFold(t[1], "query") {
				return false
			}
			continue
		case "gh":
			if ghRemote(t[1:]) {
				return false
			}
			continue
		case "adb":
			if adbRemote(t[1:], 0) {
				return false
			}
			args := t[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				switch args[0] {
				case "-d", "-e", "-a":
					args = args[1:]
				case "-s", "-t", "-H", "-P", "-L":
					if len(args) < 2 {
						return false
					}
					args = args[2:]
				default:
					return false
				}
			}
			if len(args) == 0 || args[0] == "pull" {
				return false
			}
			continue
		case "curl":
			if !curlReads(t[1:]) {
				return false
			}
			continue
		case "hostname":
			if len(t) != 1 {
				return false
			}
			continue
		case "date":
			for _, a := range t[1:] {
				if a != "-u" && !strings.HasPrefix(a, "+") {
					return false
				}
			}
			continue
		case "env":
			if len(t) != 1 {
				return false
			}
			continue
		case "go", "defaults", "plutil", "command":
			if p == "go" && allowGoChecks && len(t) > 1 && (t[1] == "build" || t[1] == "test" || t[1] == "vet") {
				if !goCheckArgs(t[2:]) {
					return false
				}
				continue
			}
			allowed := map[string]string{"go": " version env list doc mod ", "defaults": " read ", "plutil": " -p ", "command": " -v -V "}
			if len(t) < 2 || !strings.Contains(allowed[p], " "+t[1]+" ") {
				return false
			}
			if p == "go" && t[1] == "env" {
				for _, a := range t[2:] {
					if strings.HasPrefix(a, "-") && a != "-json" && a != "-changed" {
						return false
					}
				}
			}
			if p == "go" && t[1] == "list" {
				for i := 2; i < len(t); i++ {
					a := t[i]
					if a == "-f" {
						i++
						if i >= len(t) {
							return false
						}
					} else if a == "-C" {
						i++
						if i >= len(t) || t[i] == "" {
							return false
						}
					} else if strings.HasPrefix(a, "-C=") {
						if a == "-C=" {
							return false
						}
					} else if strings.HasPrefix(a, "-") && !strings.Contains(" -m -json -e -deps -test -u -versions -find -compiled -retracted ", " "+a+" ") && !strings.HasPrefix(a, "-json=") && !strings.HasPrefix(a, "-f=") {
						return false
					}
				}
			}
			if p == "go" && t[1] == "mod" {
				if len(t) < 3 || t[2] != "graph" && t[2] != "why" {
					return false
				}
				for _, a := range t[3:] {
					if t[2] == "graph" || strings.HasPrefix(a, "-") && a != "-m" && a != "-vendor" {
						return false
					}
				}
			}
			if p == "plutil" {
				for _, a := range t[2:] {
					if strings.HasPrefix(a, "-") {
						return false
					}
				}
			}
			continue
		case "gofmt":
			listOrDiff := false
			for _, a := range t[1:] {
				switch a {
				case "-l", "-d":
					listOrDiff = true
				case "-e", "-s":
				default:
					if strings.HasPrefix(a, "-") {
						return false
					}
				}
			}
			if !listOrDiff {
				return false
			}
			continue
		case "agy", "dlv", "claude", "codex":
			if len(t) == 2 && (t[1] == "--version" || t[1] == "-v" || t[1] == "-V" || t[1] == "--help" || t[1] == "-h" || t[1] == "version") {
				continue
			}
			if p == "agy" && len(t) == 3 && t[1] == "acp" && (t[2] == "--help" || t[2] == "-h") {
				continue
			}
			return false
		case "node", "python3":
			if len(t) == 2 && (t[1] == "--version" || t[1] == "-V" || t[1] == "--help" || t[1] == "-h") {
				continue
			}
			return false
		case "sed":
			if len(t) < 3 || t[1] != "-n" || !sedPrintScriptRe.MatchString(t[2]) {
				return false
			}
			for _, a := range t[3:] {
				if strings.HasPrefix(a, "-") {
					return false
				}
			}
			continue
		case "uniq", "xxd":
			// 两者都支持将第二个位置参数作为输出文件。
			count := 0
			for _, a := range t[1:] {
				if a == "-" || !strings.HasPrefix(a, "-") {
					count++
				}
			}
			if count > 1 {
				return false
			}
			continue
		}
		// git 只允许只读子命令和安全的参数。
		if p == "git" {
			i := 1
			for i < len(t) && t[i] == "-C" {
				if i+1 >= len(t) || t[i+1] == "" || gitArgDenied(t[i+1]) {
					return false
				}
				i += 2
			}
			if i >= len(t) {
				return false
			}
			sub := t[i]
			args := t[i+1:]
			for _, a := range args {
				if gitArgDenied(a) {
					return false
				}
			}
			if sub == "worktree" {
				if len(args) < 1 || args[0] != "list" {
					return false
				}
				continue
			}
			if !strings.Contains(git, " "+sub+" ") {
				return false
			}
			for _, a := range args {
				if sub == "branch" && !strings.Contains(branch, " "+a+" ") {
					return false
				}
			}
			if !gitReadArgs(sub, args) {
				return false
			}
			continue
		}
		if !strings.Contains(safe, " "+p+" ") {
			return false
		}
		// 拒绝 rg、sort、tree 和 find 中可执行命令或写文件的参数。
		for _, a := range t[1:] {
			sortShortWrite := p == "sort" && strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a[1:], "oT")
			if p == "rg" && (a == "--pre" || strings.HasPrefix(a, "--pre=")) || p == "sort" && (sortShortWrite || strings.HasPrefix(a, "--output") || strings.HasPrefix(a, "--temporary-directory") || strings.HasPrefix(a, "--compress-program")) || p == "tree" && (strings.HasPrefix(a, "-o") || strings.HasPrefix(a, "--output")) || p == "find" && strings.Contains(find, " "+a+" ") {
				return false
			}
		}
	}
	return true
}

func gitArgDenied(arg string) bool {
	if strings.HasPrefix(arg, "--") {
		name, _, _ := strings.Cut(arg, "=")
		if len(name) > 2 {
			for _, flag := range []string{"--output", "--exec-path", "--git-dir", "--work-tree", "--config-env", "--upload-pack", "--receive-pack", "--open-files-in-pager", "--ext-diff"} {
				if strings.HasPrefix(flag, name) {
					return true
				}
			}
		}
	}
	return strings.HasPrefix(arg, "-c")
}

func gitReadArgs(sub string, args []string) bool {
	switch sub {
	case "ls-remote":
		for _, a := range args {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "u") {
				return false
			}
		}
	case "grep":
		for _, a := range args {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "O") {
				return false
			}
		}
	case "remote":
		return len(args) == 0 || len(args) == 1 && (args[0] == "-v" || args[0] == "--verbose") || len(args) == 2 && (args[0] == "get-url" || args[0] == "show") && !strings.HasPrefix(args[1], "-")
	case "reflog":
		return len(args) == 0 || args[0] == "show"
	case "config":
		read := false
		for _, a := range args {
			switch a {
			case "--get", "--get-all", "--get-regexp", "-l", "--list":
				read = true
			case "--global", "--local", "--system", "--worktree", "--includes", "--no-includes", "--null", "-z", "--show-origin", "--show-scope":
			default:
				if strings.HasPrefix(a, "-") {
					return false
				}
			}
		}
		return read
	case "hash-object":
		for _, a := range args {
			name, _, _ := strings.Cut(a, "=")
			if name == "--write" || name == "--stdin-paths" || strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "w") {
				return false
			}
		}
	case "tag":
		list, positional := false, false
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "-l" || a == "--list":
				list = true
			case a == "-n":
			case strings.HasPrefix(a, "-n") && len(a) > 2 && strings.Trim(a[2:], "0123456789") == "":
			case strings.HasPrefix(a, "--sort="):
			case strings.HasPrefix(a, "--contains=") || strings.HasPrefix(a, "--points-at=") || strings.HasPrefix(a, "--merged=") || strings.HasPrefix(a, "--no-merged="):
				list = true
			case a == "--sort" || a == "--points-at":
				if a == "--points-at" {
					list = true
				}
				i++
				if i >= len(args) || strings.HasPrefix(args[i], "-") {
					return false
				}
			case a == "--contains" || a == "--merged" || a == "--no-merged":
				list = true
			case strings.HasPrefix(a, "-"):
				return false
			default:
				positional = true
			}
		}
		return !positional || list
	}
	return true
}

func curlReads(args []string) bool {
	url := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "http://") || strings.HasPrefix(a, "https://") {
			url = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, value, hasValue := strings.Cut(a, "=")
			switch name {
			case "--silent", "--show-error", "--location", "--fail", "--head", "--include", "--verbose", "--compressed", "--insecure", "--globoff":
				if hasValue {
					return false
				}
				continue
			case "--max-time", "--connect-timeout", "--header", "--user-agent", "--referer", "--range", "--retry", "--retry-delay", "--write-out", "--request", "--output":
			default:
				return false
			}
			if !hasValue {
				i++
				if i >= len(args) {
					return false
				}
				value = args[i]
			}
			if !curlValueAllowed(name, value) {
				return false
			}
			continue
		}
		if len(a) < 2 || a[0] != '-' {
			return false
		}
		for j := 1; j < len(a); j++ {
			if strings.ContainsRune("sSLfIivkg", rune(a[j])) {
				continue
			}
			if !strings.ContainsRune("mHAerwXo", rune(a[j])) {
				return false
			}
			name, value := "-"+string(a[j]), a[j+1:]
			if value == "" {
				i++
				if i >= len(args) {
					return false
				}
				value = args[i]
			}
			if !curlValueAllowed(name, value) {
				return false
			}
			break
		}
	}
	return url
}

func curlValueAllowed(name, value string) bool {
	if value == "" {
		return false
	}
	if name == "-o" || name == "--output" {
		return value == "/dev/null" || strings.EqualFold(value, "NUL")
	}
	if name == "-X" || name == "--request" {
		return value == "GET" || value == "HEAD"
	}
	if name == "-H" || name == "--header" {
		return !strings.HasPrefix(value, "@")
	}
	return name != "-w" && name != "--write-out" || !strings.HasPrefix(value, "@") && !strings.Contains(value, "%output{")
}

// absolute 对应 TS 的 path.resolve。
func absolute(base, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	a, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return a
}

// within 对应 TS 的 isInsideOrEqual。
func within(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}

// realNearest 对应 TS 的 resolveNearestExisting，解析最近存在的父目录。
func realNearest(p string) string {
	cur := p
	var parts []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(parts) - 1; i >= 0; i-- {
				real = filepath.Join(real, parts[i])
			}
			return real
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		parts = append(parts, filepath.Base(cur))
		cur = parent
	}
}

// controlPaths 对应 TS 的 getControlPlaneDirs；额外路径由调用方提供。
func controlPaths(in Input) []string {
	home, _ := os.UserHomeDir()
	dirs := append([]string(nil), in.ControlPlanePaths...)
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".pi", "agent"), filepath.Join(home, ".mcode"))
	}
	if data := os.Getenv("MCODE_DATA"); data != "" && filepath.Clean(data) != filepath.Join(home, ".mcode") {
		dirs = append(dirs, data)
	}
	var out []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		a := absolute(in.WorkDir, d)
		out = append(out, a)
		if r, e := filepath.EvalSymlinks(a); e == nil && r != a {
			out = append(out, r)
		}
	}
	return out
}

// insideControlPlaneWorkDir 判断 WorkDir 是否严格位于某个控制面目录之内（不等于目录本身）。
// swarm 子代理副本与 bee worktree 都放在 ~/.mcode 下，此时副本自身的文件不属于控制面。
func insideControlPlaneWorkDir(in Input, dirs []string) bool {
	wd := absolute(in.WorkDir, ".")
	if wd == "" || wd == string(filepath.Separator) {
		return false
	}
	real := realNearest(wd)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if wd != d && within(wd, d) {
			return true
		}
		if real != d && within(real, d) {
			return true
		}
	}
	return false
}

// stripWorkDir 把文本中出现的 WorkDir 路径替换成 "."，让只引用副本自身的命令不再命中控制面。
func stripWorkDir(text string, roots ...string) string {
	for _, root := range roots {
		if root == "" || root == "." || root == string(filepath.Separator) {
			continue
		}
		var b strings.Builder
		for {
			idx := strings.Index(text, root)
			if idx < 0 {
				b.WriteString(text)
				break
			}
			tail := idx + len(root)
			if idx > 0 && isPathByte(text[idx-1]) || tail < len(text) && isPathByte(text[tail]) {
				// 只是一段更长路径的前缀，原样保留后再继续找。
				b.WriteString(text[:tail])
				text = text[tail:]
				continue
			}
			b.WriteString(text[:idx])
			b.WriteString(".")
			text = text[tail:]
		}
		text = b.String()
	}
	return text
}

// isPathByte 判断字节是否属于路径中的文件名字符。
func isPathByte(c byte) bool {
	return c == '_' || c == '.' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

var homeVariable = regexp.MustCompile(`\$HOME\b`)

func normalizeHome(text string) string {
	home, _ := os.UserHomeDir()
	text = strings.NewReplacer("'", "", "\"", "").Replace(text)
	if home == "" {
		return text
	}
	text = strings.ReplaceAll(text, "${HOME}", home)
	text = homeVariable.ReplaceAllStringFunc(text, func(string) string { return home })
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '~' && (i == 0 || strings.ContainsRune(" \t\r\n=;|&(<>", rune(text[i-1]))) && (i+1 == len(text) || text[i+1] == '/') {
			b.WriteString(home)
		} else {
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

func containsPath(text, path string) bool {
	for path != "" {
		i := strings.Index(text, path)
		if i < 0 {
			return false
		}
		end := i + len(path)
		if (i == 0 || !isPathByte(text[i-1]) && text[i-1] != '/') && (end == len(text) || strings.ContainsRune("/\\ \t\r\n\"';|&<>()", rune(text[end]))) {
			return true
		}
		text = text[end:]
	}
	return false
}

// checkSensitive 对应 TS 的 checkSensitive、isControlPlanePath 和 commandTouchesControlPlane。
func checkSensitive(in Input, args map[string]any, kind harness.RequestKind, command string) string {
	dirs := controlPaths(in)
	wd := absolute(in.WorkDir, ".")
	realWD := realNearest(wd)
	inside := insideControlPlaneWorkDir(in, dirs)
	var insideRoots []string
	if inside {
		insideRoots = []string{filepath.ToSlash(wd), filepath.ToSlash(realWD)}
	}
	get := func(key string) string {
		return argString(args, key)
	}
	// 不同 provider 的路径键名不一致，逐个尝试后再判定。
	target := ""
	for _, key := range []string{"path", "file_path", "filePath", "notebook_path", "Path", "absolute_path", "AbsolutePath", "DirectoryPath", "SearchPath"} {
		if target = get(key); target != "" {
			break
		}
	}
	// apply_patch 会同时改动多个文件，逐个路径检查。
	var patchTargets []string
	if in.ToolName == "apply_patch" {
		patchTargets, _ = patch.Paths(argString(args, "input"))
	}
	writeTargets := append([]string{target}, patchTargets...)
	// 控制面写入优先于凭证判断，且解析不存在目标的父目录符号链接。
	if kind == harness.RequestKindFileChange {
		for _, t := range writeTargets {
			if controlPlaneTarget(in, dirs, inside, wd, realWD, t) {
				return "controlPlane"
			}
		}
	}
	// 沙箱下写入由内核拦截、凭证文件读取已被 profile 禁止，不再按控制面路径判敏感。
	if kind == harness.RequestKindCommand && !in.Sandboxed && !OnlyReads(command) {
		probe := filepath.ToSlash(normalizeHome(command))
		if inside {
			// 先把副本自身路径折叠成 "."，只引用副本的命令不再误判。
			probe = stripWorkDir(probe, insideRoots...)
		}
		for _, d := range dirs {
			if containsPath(probe, filepath.ToSlash(d)) {
				return "controlPlane"
			}
		}
	}
	// fullAccess 仅豁免项目内的 .env，其他凭证仍需询问。
	project := ""
	if in.Mode == harness.ModeFullAccess {
		project = absolute(in.WorkDir, ".")
	}
	if IsLookOnly(in.ToolName) {
		for k, v := range args {
			s, ok := v.(string)
			if !ok {
				continue
			}
			k = strings.ToLower(k)
			if strings.Contains(k, "path") || strings.Contains(k, "pattern") || strings.Contains(k, "glob") || strings.Contains(k, "file") || strings.Contains(k, "dir") {
				if credential(s, project, insideRoots) {
					return "credential"
				}
			}
		}
	}
	if kind == harness.RequestKindCommand && credential(command, project, insideRoots) || (kind == harness.RequestKindFileChange || kind == harness.RequestKindTool) && credential(target, project, insideRoots) {
		return "credential"
	}
	if in.ToolName == "apply_patch" {
		for _, t := range patchTargets {
			if credential(t, project, insideRoots) {
				return "credential"
			}
		}
	}
	return ""
}

// controlPlaneTarget 判断单个写入目标是否落在控制面目录内。
// 位于控制面内的副本写自己的文件不算控制面；副本外的 ~/.mcode 路径照旧拦截。
func controlPlaneTarget(in Input, dirs []string, inside bool, wd, realWD, target string) bool {
	p := strings.TrimSpace(normalizeHome(target))
	if p == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	a := absolute(in.WorkDir, p)
	real := realNearest(a)
	if inside && (within(a, wd) || within(real, wd) || within(a, realWD) || within(real, realWD)) {
		return false
	}
	for _, d := range dirs {
		if within(a, d) || within(real, d) {
			return true
		}
	}
	return false
}

var procEnviron = regexp.MustCompile(`/proc/(self|[0-9]+)/environ\b`)
var envFile = regexp.MustCompile(`(^|[\\/\s"'` + "`" + `={}])\.env(\.[^\s\\/'"` + "`" + `=;:,&|{}]+)?`)

// maskQuotedEnvEscapes 把引号内 \.env 的反斜杠换成 NUL，避免 Git Bash 里的正则转义
// （rg "process\.env"）在 Windows 上被 ToSlash 当成路径分隔符。引号外的反斜杠保持原样，
// Windows 上仍是路径分隔符；引号内已有路径特征（盘符、~/、/、.\、..\ 或含空格）的也保持原样。
func maskQuotedEnvEscapes(text string) string {
	if !strings.Contains(text, `\.env`) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	var quote byte
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote != 0 && c == quote {
			quote = 0
			b.WriteByte(c)
			continue
		}
		if quote != 0 {
			if c == '\\' && i > 0 && isEnvNameByte(text[i-1]) && strings.HasPrefix(text[i+1:], ".env") && !quotedPathLike(text[start:i]) {
				b.WriteByte(0)
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			start = i + 1
		}
		b.WriteByte(c)
	}
	return b.String()
}

// quotedPathLike 判断引号内已出现的片段是否带路径特征。
func quotedPathLike(prefix string) bool {
	return strings.ContainsAny(prefix, ":~/ \t") || strings.HasPrefix(prefix, ".")
}

// mcodeConfigJSON 判断 text 是否指向 mcode 数据目录下的 JSON 配置文件。
func mcodeConfigJSON(text, home string) bool {
	text = filepath.ToSlash(text)
	roots := []string{"~/.mcode/"}
	if home != "" {
		roots = append(roots, filepath.ToSlash(filepath.Join(home, ".mcode"))+"/")
	}
	if data := os.Getenv("MCODE_DATA"); data != "" {
		roots = append(roots, filepath.ToSlash(filepath.Clean(data))+"/")
	}
	for _, root := range roots {
		for rest := text; ; {
			idx := strings.Index(rest, root)
			if idx < 0 {
				break
			}
			rest = rest[idx+len(root):]
			name := rest
			if end := strings.IndexAny(name, " \t\r\n\"'`=;|&:/\\"); end >= 0 {
				name = name[:end]
			}
			lower := strings.ToLower(name)
			if strings.Contains(name, "{") || strings.HasSuffix(lower, ".json") || strings.Contains(lower, ".json,") {
				return true
			}
		}
	}
	return false
}

// credential 对应 TS 的 touchesCredential 和 matchesEnvFile。
// insideRoots 是位于控制面内的工作目录，其中的 JSON 不算 mcode 配置。
func credential(text, project string, insideRoots []string) bool {
	home, _ := os.UserHomeDir()
	original := text
	text = filepath.ToSlash(normalizeHome(maskQuotedEnvEscapes(text)))
	for _, s := range []string{"~/.ssh/", "/.ssh/", "id_rsa", "id_ed25519", "~/.aws/", "~/.config/gcloud", "~/.docker/config.json", "~/.kube/config", "~/.netrc", "~/.pi/agent/auth.json", "~/.mcode/config.json", "~/.ssh", "~/.aws"} {
		if strings.Contains(original, s) || strings.Contains(text, s) {
			return true
		}
		if home != "" && strings.HasPrefix(s, "~/") && strings.Contains(text, filepath.ToSlash(filepath.Join(home, s[2:]))) {
			return true
		}
	}
	if strings.Contains(text, "{") {
		for _, d := range []string{"~/.docker/", "/.docker/", "~/.kube/", "/.kube/", "~/.pi/agent/", "/.pi/agent/"} {
			if strings.Contains(original, d) || strings.Contains(text, d) {
				return true
			}
			if home != "" && strings.HasPrefix(d, "~/") && strings.Contains(text, filepath.ToSlash(filepath.Join(home, d[2:]))+"/") {
				return true
			}
		}
	}
	// mcode 数据目录下的 JSON 都是控制面配置（always_allow.json、config.json、mcp.json 等）。
	if mcodeConfigJSON(stripWorkDir(text, insideRoots...), home) {
		return true
	}
	if procEnviron.MatchString(text) {
		return true
	}
	// 示例文件不是凭证；fullAccess 下项目内 .env 也可直接访问。
	for _, loc := range envFile.FindAllStringSubmatchIndex(text, -1) {
		start, end := loc[0], loc[1]
		if currentOS != "windows" && text[start] == '\\' && start > 0 && isEnvNameByte(text[start-1]) && strings.HasPrefix(text[start+1:], ".env") {
			continue
		}
		if end < len(text) && !strings.ContainsRune("\\/ \t\r\n\"'`=;:,&|{}", rune(text[end])) {
			continue
		}
		ext := ""
		if loc[4] >= 0 {
			ext = strings.ToLower(text[loc[4]+1 : loc[5]])
		}
		if ext == "example" || ext == "sample" || ext == "template" {
			continue
		}
		idx := strings.Index(text[start:end], ".env") + start
		tokenStart := idx
		for tokenStart > 0 && !strings.ContainsRune(" \t\r\n\"'`=;:,&|{}", rune(text[tokenStart-1])) {
			tokenStart--
		}
		// 保留 Windows 盘符，避免把 C:/... 截成 /...。
		if tokenStart >= 2 && text[tokenStart-1] == ':' && filepath.IsAbs(text[tokenStart-2:end]) {
			tokenStart -= 2
		}
		token := text[tokenStart:end]
		if strings.HasPrefix(token, "/") && !filepath.IsAbs(token) {
			return true
		}
		if project != "" && !strings.HasPrefix(token, "~") && within(absolute(project, token), project) {
			continue
		}
		return true
	}
	return false
}
