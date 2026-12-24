package gate

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

// HardLock 描述一条危险命令硬锁规则。
type HardLock struct {
	ID     string
	Reason string
	// pattern 匹配 normalizeForLock 的结果，覆盖整条命令以及 &&、;、| 串联后的子命令。
	pattern *regexp.Regexp
}

// defaultHardLocks 是默认硬锁清单，与 noop 的 gates.ts 对齐。
// 每一项都允许出现在命令串的任意子命令位置，普通 feature 分支推送不受影响。
var defaultHardLocks = []HardLock{
	{
		ID:      "merge",
		Reason:  "merge PR",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*gh\s+pr\s+merge\b`),
	},
	{
		ID:      "push-force",
		Reason:  "force push",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*git\s+push\b[^\n;&|]*(?:--force-with-lease\b|--force\b|(?:^|\s)-[a-zA-Z]*f[a-zA-Z]*(?:[\s;&|]|$))`),
	},
	{
		ID:      "push-tags",
		Reason:  "push tags",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*git\s+push\b[^\n;&|]*\s--(?:tags|follow-tags)(?:\s|$|[;&|])`),
	},
	{
		ID:      "push-main",
		Reason:  "push to main or master",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*git\s+push\b[^\n;&|]*\s(?:main|master)(?:[\s;&|]|$)`),
	},
	{
		ID:      "tag-push",
		Reason:  "tag and push",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*git\s+tag\b[^\n;]*(?:&&|;|\|)[^\n;]*\bgit\s+push\b`),
	},
	{
		ID:      "publish",
		Reason:  "publish package",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*(?:npm|pnpm|yarn|bun|cargo)\s+publish\b`),
	},
	{
		ID:      "release",
		Reason:  "create release",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*gh\s+release\s+create\b`),
	},
	{
		ID:      "secret",
		Reason:  "modify repository secrets",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*gh\s+secret\b`),
	},
	{
		ID:      "repo-delete",
		Reason:  "delete repository",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*gh\s+repo\s+delete\b`),
	},
	{
		ID:      "repo-edit",
		Reason:  "modify repository settings",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*gh\s+repo\s+edit\b`),
	},
	{
		ID:      "destructive",
		Reason:  "delete root or home directory",
		pattern: regexp.MustCompile(`(?m)(?:^|[\n;&|])\s*rm\s+(?:-[a-zA-Z]*r[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*r[a-zA-Z]*)\s+(?:/(?:\*|(?:[\s;&|]|$))|~(?:[\s;&|]|/|$))`),
	},
}

// CheckHardLock 判断命令是否命中默认硬锁。override 非空表示本次运行已获用户解锁。
func CheckHardLock(command, override string) (HardLock, bool) {
	if strings.TrimSpace(override) != "" {
		return HardLock{}, false
	}
	if strings.TrimSpace(command) == "" {
		return HardLock{}, false
	}
	text := normalizeForLock(command)
	for _, lock := range defaultHardLocks {
		if lock.pattern.MatchString(text) {
			return lock, true
		}
	}
	return HardLock{}, false
}

// normalizeForLock 把命令拆成去掉包装的简单命令，再把等价写法统一成硬锁规则能匹配的形式，各命令以 ; 连接。
// 命令无法解析时返回原文，由规则直接匹配。
func normalizeForLock(command string) string {
	// 参数里的分隔符不是命令边界；重定向目标不属于参数。
	plain := strings.NewReplacer(";", "_", "&", "_", "|", "_", "\n", "_", "<", " ", ">", " ")
	var commands []string
	var visit func(words []string, depth int) bool
	visit = func(words []string, depth int) bool {
		for len(words) > 0 && slices.Contains(shellKeywords, words[0]) {
			words = words[1:]
		}
		name, args, script, ok := unwrapCommand(words)
		if !ok {
			return true
		}
		if script != "" {
			return scanCommands(script, depth+1, false, visit)
		}
		if name == "" {
			return false
		}
		switch {
		case name == "git" && len(args) > 0 && args[0] == "push":
			args = normalizePushArgs(args)
		case name == "rm":
			args = normalizeRemoveArgs(args)
		}
		commands = append(commands, plain.Replace(name+" "+strings.Join(args, " ")))
		return false
	}
	if scanCommands(command, 0, false, visit) {
		return command
	}
	return strings.Join(commands, ";")
}

var shellKeywords = []string{"if", "then", "elif", "else", "while", "until", "do", "!", "{"}

// normalizePushArgs 把 refspec 换成目标分支名，+ 前缀换成 --force：
// HEAD:main、+main、refs/heads/main 都等同推送 main。
func normalizePushArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			if rest, forced := strings.CutPrefix(a, "+"); forced {
				a = rest
				out = append(out, "--force")
			}
			if !strings.Contains(a, "://") {
				a = a[strings.LastIndexByte(a, ':')+1:]
			}
			a = strings.TrimPrefix(a, "refs/heads/")
		}
		out = append(out, a)
	}
	return out
}

// normalizeRemoveArgs 在递归删除根目录或主目录时返回统一写法，其余返回空。
func normalizeRemoveArgs(args []string) []string {
	home, _ := os.UserHomeDir()
	recursive, target := false, ""
	for i, a := range args {
		if a == "--" {
			continue
		}
		if strings.HasPrefix(a, "-") && !slices.Contains(args[:i], "--") {
			recursive = recursive || a == "--recursive" || !strings.HasPrefix(a, "--") && strings.ContainsAny(a, "rR")
			continue
		}
		switch dir := strings.TrimRight(strings.TrimSuffix(a, "*"), "/"); {
		case dir == "" && strings.HasPrefix(a, "/"):
			target = "/"
		case dir == "~" || dir == "$HOME" || dir == "${HOME}" || home != "" && dir == home:
			target = "~"
		}
	}
	if !recursive || target == "" {
		return nil
	}
	return []string{"-rf", target}
}

// ClaudeDeniedPatterns 返回传给 Claude CLI --disallowed-tools 的 Bash 模式。
// 这些模式与 defaultHardLocks 对应，供无法逐命令审批的外部 CLI 在启动时先挡住危险命令。
func ClaudeDeniedPatterns() []string {
	return []string{
		"Bash(gh pr merge:*)",
		"Bash(git push --force:*)",
		"Bash(git push --force-with-lease:*)",
		"Bash(git push -f:*)",
		"Bash(git push main:*)",
		"Bash(git push master:*)",
		"Bash(git push origin main:*)",
		"Bash(git push origin master:*)",
		"Bash(git push --tags:*)",
		"Bash(git push origin --tags:*)",
		"Bash(git push --follow-tags:*)",
		"Bash(npm publish:*)",
		"Bash(bun publish:*)",
		"Bash(cargo publish:*)",
		"Bash(gh release create:*)",
		"Bash(gh secret:*)",
		"Bash(gh repo delete:*)",
		"Bash(gh repo edit:*)",
		"Bash(rm -rf /:*)",
		"Bash(rm -rf ~:*)",
	}
}
