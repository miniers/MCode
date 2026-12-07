package harness

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// resumeSessionToken is the placeholder in a stored resume template.
// A template is the argv after the binary, for example "--resume sessionid"
// or "resume sessionid".
const resumeSessionToken = "sessionid"

// defaultResumeTemplates are the resume commands known for agents that ship
// with mcode. A provider missing from this map has no menu entry unless a
// config override is registered. The token "sessionid" is replaced with the
// stored session id.
//
// Sources:
//   - claude: https://code.claude.com/docs/en/sessions (`claude --resume <session-id>`)
//   - commandcode, omp: the same `--resume` flag mcode already appends when it relaunches them
//   - pi: https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/cli.md (`--session`)
//   - codex: `codex resume [SESSION_ID]` (CLI subcommand, not `--resume`)
//   - droid: https://docs.factory.ai/cli/reference/cli-reference (`droid --resume [sessionId]`)
//   - devin: https://docs.devin.ai/cli/reference/commands (`--resume <SESSION_ID>`)
//   - cursor: https://cursor.com/docs/cli/reference/parameters (`--resume [chatId]`)
//   - cline: https://github.com/cline/cline/blob/main/docs/cli/cli-reference.mdx (`--id <session-id>`)
//   - opencode: https://opencode.ai/v1/docs/cli (`--session` / `-s`); v2 run also takes `--session`
//   - grok: https://docs.x.ai/build/cli/reference (`-r, --resume [<ID>]`)
//   - agy: https://antigravity.google/docs/cli/headless (`--conversation <id>`)
//   - vibe: `vibe --help` (`--resume [SESSION_ID]`)
//
// copilot's `--resume` is a picker with no session-id form, so it is absent.
var defaultResumeTemplates = map[string]string{
	"claude":      "--resume sessionid",
	"commandcode": "--resume sessionid",
	"omp":         "--resume sessionid",
	"pi":          "--session sessionid",
	"codex":       "resume sessionid",
	"droid":       "--resume sessionid",
	"devin":       "--resume sessionid",
	"cursor":      "--resume sessionid",
	"cline":       "--id sessionid",
	"opencode":    "--session sessionid",
	"grok":        "--resume sessionid",
	"agy":         "--conversation sessionid",
	"vibe":        "--resume sessionid",
}

var (
	resumeMu       sync.RWMutex
	resumeOverride = map[string]string{}
)

// RegisterResumeTemplate stores a config-supplied template for provider.
// An empty template removes the override and falls back to the built-in
// default, which may itself be empty.
func RegisterResumeTemplate(provider, template string) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return
	}
	resumeMu.Lock()
	defer resumeMu.Unlock()
	if strings.TrimSpace(template) == "" {
		delete(resumeOverride, provider)
		return
	}
	resumeOverride[provider] = strings.TrimSpace(template)
}

// ResumeTemplate returns the resume argv template for provider, or "" when
// the agent did not register one. The menu item is omitted in that case.
func ResumeTemplate(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	resumeMu.RLock()
	if t, ok := resumeOverride[provider]; ok {
		resumeMu.RUnlock()
		return t
	}
	resumeMu.RUnlock()
	return defaultResumeTemplates[provider]
}

// EnvVar 表示需要注入到 Resume 命令中的环境变量。
type EnvVar struct {
	Key   string
	Value string
}

// ResumeOptions 为恢复命令附加环境变量与额外 CLI 参数。
type ResumeOptions struct {
	Env       []EnvVar
	ExtraArgs []string
}

// AgyIsolatedResumeOptions 构造 agy 隔离账号恢复命令所需的环境变量与命令行参数。
// accountHome 为空时返回零值。
func AgyIsolatedResumeOptions(accountHome string, powershell bool) ResumeOptions {
	accountHome = strings.TrimSpace(accountHome)
	if accountHome == "" {
		return ResumeOptions{}
	}
	var geminiDir string
	if powershell && strings.Contains(accountHome, `\`) && !strings.Contains(accountHome, `/`) {
		geminiDir = strings.TrimRight(accountHome, `\`) + `\.gemini`
	} else {
		geminiDir = filepath.Join(accountHome, ".gemini")
	}
	env := []EnvVar{{Key: "HOME", Value: accountHome}}
	if powershell {
		env = append(env, EnvVar{Key: "USERPROFILE", Value: accountHome})
	}
	return ResumeOptions{
		Env:       env,
		ExtraArgs: []string{"--gemini_dir", geminiDir},
	}
}

// FormatResumeCommand builds the shell command copied to the clipboard.
// It returns "" when the provider has no template, the binary is unknown,
// or the session id is empty.
func FormatResumeCommand(provider, binary, sessionID string) string {
	return formatResumeCommandWithArgs(provider, binary, sessionID, nil, shellQuote, false)
}

func formatResumeCommandWithArgs(provider, binary, sessionID string, extraArgs []string, quote func(string) string, callPrefix bool) string {
	tmpl := ResumeTemplate(provider)
	if tmpl == "" || binary == "" || sessionID == "" {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(provider), "omp") {
		sessionID = ompSessionID(sessionID)
	}
	if strings.EqualFold(strings.TrimSpace(provider), "vibe") && filepath.Base(binary) == "vibe-acp" {
		// vibe-acp 只跑 ACP，恢复会话用主命令 vibe。
		if binary == "vibe-acp" {
			binary = "vibe"
		} else {
			binary = filepath.Join(filepath.Dir(binary), "vibe")
		}
	}
	before, after, ok := strings.Cut(tmpl, resumeSessionToken)
	if !ok {
		return ""
	}
	quotedBinary := quote(binary)
	if callPrefix && quotedBinary != binary {
		quotedBinary = "& " + quotedBinary
	}
	parts := make([]string, 0, 1+len(extraArgs))
	parts = append(parts, quotedBinary)
	for _, arg := range extraArgs {
		if arg == "" {
			continue
		}
		parts = append(parts, quote(arg))
	}
	return strings.Join(parts, " ") + " " + before + quote(sessionID) + after
}

// ompSessionID returns the id omp --resume accepts. mcode stores the session
// file path; the id is the suffix of <timestamp>_<id>.jsonl. Anything else is
// returned unchanged.
func ompSessionID(session string) string {
	base := filepath.Base(session)
	if !strings.HasSuffix(base, ".jsonl") {
		return session
	}
	name := strings.TrimSuffix(base, ".jsonl")
	id := name[strings.LastIndex(name, "_")+1:]
	if !ompSessionIDPattern.MatchString(id) {
		return session
	}
	return id
}

var ompSessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// FormatResumeCommandIn is FormatResumeCommand with `cd <dir>` in front.
// dir is the project directory. A relative dir is made absolute. An empty dir
// leaves the command unchanged. An empty command stays empty. When powershell
// is true, PowerShell quoting, `; ` command separator, and `& ` call operator
// for quoted binaries are used.
func FormatResumeCommandIn(dir, provider, binary, sessionID string, powershell bool) string {
	return FormatResumeCommandInWithOptions(dir, provider, binary, sessionID, powershell, ResumeOptions{})
}

// FormatResumeCommandInWithOptions 在 FormatResumeCommandIn 基础上前置环境变量与额外 CLI 参数。
func FormatResumeCommandInWithOptions(dir, provider, binary, sessionID string, powershell bool, opts ResumeOptions) string {
	quote := shellQuote
	sep := " && "
	if powershell {
		quote = powershellQuote
		sep = "; "
	}
	cmd := formatResumeCommandWithArgs(provider, binary, sessionID, opts.ExtraArgs, quote, powershell)
	if cmd == "" {
		return ""
	}
	dir = strings.TrimSpace(dir)
	if dir != "" && !filepath.IsAbs(dir) {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}

	if powershell {
		segments := make([]string, 0, 2+len(opts.Env))
		if dir != "" {
			segments = append(segments, "cd "+quote(dir))
		}
		for _, ev := range opts.Env {
			k := strings.TrimSpace(ev.Key)
			if k == "" {
				continue
			}
			// PowerShell 环境变量赋值右侧必须加单引号，避免裸路径触发命令解析错误。
			segments = append(segments, "$env:"+k+" = "+powershellSingleQuote(ev.Value))
		}
		segments = append(segments, cmd)
		return strings.Join(segments, sep)
	}

	envAssignments := make([]string, 0, len(opts.Env))
	for _, ev := range opts.Env {
		k := strings.TrimSpace(ev.Key)
		if k == "" {
			continue
		}
		envAssignments = append(envAssignments, k+"="+quote(ev.Value))
	}
	if len(envAssignments) > 0 {
		cmd = strings.Join(envAssignments, " ") + " " + cmd
	}
	if dir == "" {
		return cmd
	}
	return "cd " + quote(dir) + sep + cmd
}

func needsShellQuote(arg string) bool {
	return arg != "" && strings.ContainsAny(arg, " \t\n\"'$`\\!*?[]()&|;<>")
}

// shellQuote quotes an argument that contains whitespace, quotes, or shell
// metacharacters. Other arguments are returned unchanged.
func shellQuote(arg string) string {
	if !needsShellQuote(arg) {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// powershellQuote quotes an argument using PowerShell single-quote rules.
func powershellQuote(arg string) string {
	if !needsShellQuote(arg) {
		return arg
	}
	return powershellSingleQuote(arg)
}

func powershellSingleQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "''") + "'"
}
