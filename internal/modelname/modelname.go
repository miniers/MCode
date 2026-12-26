// Package modelname 是模型短名与配对自动名的共用规则：桌面端直接调用，网页端用宿主下发的结果。
package modelname

import (
	"cmp"
	"strings"
	"unicode"

	"mcode/internal/locale"
)

// Brand 按模型名/ID 判断品牌键，未命中已知品牌时返回空串，由调用方退回接入方。
func Brand(modelID, modelName string) string {
	haystack := strings.ToLower(modelName + " " + modelID)
	switch {
	case strings.Contains(haystack, "claude"),
		strings.Contains(haystack, "opus"),
		strings.Contains(haystack, "sonnet"),
		strings.Contains(haystack, "haiku"),
		strings.Contains(haystack, "fable"):
		return "claude"
	case strings.Contains(haystack, "deepseek"):
		return "deepseek"
	case strings.Contains(haystack, "gemini"):
		return "gemini"
	case strings.Contains(haystack, "grok"):
		return "grok"
	case strings.Contains(haystack, "glm"):
		return "zai"
	case strings.Contains(haystack, "llama"),
		strings.HasPrefix(haystack, "meta/"),
		strings.HasPrefix(haystack, "meta-"):
		return "meta"
	case strings.Contains(haystack, "gpt"), strings.Contains(haystack, "codex"):
		return "codex"
	default:
		return ""
	}
}

// brandPrefixes 是短名需要去掉的品牌前缀（带一个空格），比较时不区分大小写。
var brandPrefixes = map[string]string{
	"claude":   "Claude ",
	"deepseek": "DeepSeek ",
	"meta":     "Meta ",
}

// kebabAcronyms 是 kebab 模型 ID 里需要整体大写的缩写段（如 gpt、glm、qwq）。
var kebabAcronyms = map[string]bool{
	"gpt": true,
	"glm": true,
	"qwq": true,
}

// prettifyKebabID 把 kebab 形式的模型 ID 排版成可读短名：claude-opus-5-5 → Claude Opus 5.5，
// gpt-5.6-luna → GPT-5.6 Luna。只处理不含空格且带连字符的输入，其余原样返回。规则：
// 丢弃 8 位纯数字日期段；连续的短数字段（每段不超过 2 位）用 . 拼成版本号；
// 缩写段全大写，v 紧跟数字的段首字母大写成 V4.1，数字开头的段保持原样，其余段首字母大写；
// 段间用空格连接，但缩写段后紧跟数字开头的段时改用 - 连接。
func prettifyKebabID(s string) string {
	if !strings.Contains(s, "-") || strings.ContainsAny(s, " \t\n") {
		return s
	}
	raw := strings.Split(s, "-")
	merged := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		part := raw[i]
		if part == "" {
			continue
		}
		if allDigits(part) {
			if len(part) == 8 {
				continue
			}
			if len(part) <= 2 {
				run := []string{part}
				for i+1 < len(raw) && allDigits(raw[i+1]) && len(raw[i+1]) <= 2 {
					i++
					run = append(run, raw[i])
				}
				merged = append(merged, strings.Join(run, "."))
				continue
			}
		}
		merged = append(merged, part)
	}
	if len(merged) == 0 {
		return s
	}
	segments := make([]string, len(merged))
	for i, part := range merged {
		segments[i] = prettifyKebabSegment(part)
	}
	var b strings.Builder
	for i, seg := range segments {
		if i > 0 {
			if kebabAcronyms[strings.ToLower(merged[i-1])] && seg[0] >= '0' && seg[0] <= '9' {
				b.WriteByte('-')
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(seg)
	}
	return b.String()
}

// prettifyKebabSegment 排版 kebab ID 的单个段：缩写段全大写，v4.1 这类版本段大写首字母，
// 数字开头的段保持原样，其余段只把首字母大写。
func prettifyKebabSegment(part string) string {
	if part == "" {
		return part
	}
	if kebabAcronyms[strings.ToLower(part)] {
		return strings.ToUpper(part)
	}
	if part[0] == 'v' && len(part) > 1 && part[1] >= '0' && part[1] <= '9' {
		return "V" + part[1:]
	}
	if part[0] >= '0' && part[0] <= '9' {
		return part
	}
	runes := []rune(part)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// Short 把模型显示名压成胶囊用的短名：先去掉「 · 」之后的附加说明（如 magpie 的
// routing group、端点名），再取 ID 末段、去日期与 (auto)/(latest) 后缀，
// 也去掉上下文窗口后缀（如 (1M context)、(200K context window)、[1m]，但 (Thinking) 这类括号保留），
// 再去掉品牌前缀（仅当剩余部分以字母开头，避免「Claude 3.7 Sonnet」变成「3.7 Sonnet」）。
func Short(name, brand string) string {
	name = strings.TrimSpace(name)
	if head, _, ok := strings.Cut(name, " · "); ok {
		if trimmed := strings.TrimSpace(head); trimmed != "" {
			name = trimmed
		}
	}
	if !strings.Contains(name, " ") && strings.Contains(name, "/") {
		if idx := strings.LastIndex(name, "/"); idx >= 0 {
			name = name[idx+1:]
		}
	}
	name = trimDateSuffix(name)
	for {
		trimmed := strings.TrimSpace(name)
		lower := strings.ToLower(trimmed)
		next := ""
		switch {
		case strings.HasSuffix(lower, "(auto)"):
			next = strings.TrimSpace(trimmed[:len(trimmed)-len("(auto)")])
		case strings.HasSuffix(lower, "(latest)"):
			next = strings.TrimSpace(trimmed[:len(trimmed)-len("(latest)")])
		case strings.HasSuffix(trimmed, ")"):
			next, _ = contextWindowParenTail(trimmed)
		case strings.HasSuffix(trimmed, "]"):
			next, _ = contextWindowBracketTail(trimmed)
		}
		if next == "" {
			name = trimmed
			break
		}
		name = next
	}
	name = prettifyKebabID(name)
	prefix, ok := brandPrefixes[brand]
	if !ok || len(name) <= len(prefix) {
		return name
	}
	if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
		return name
	}
	rest := name[len(prefix):]
	if r := []rune(rest); len(r) > 0 && unicode.IsLetter(r[0]) {
		return rest
	}
	return name
}

// contextWindowParenTail 去掉名字结尾的上下文窗口括号，如 (1M context)、(200K Context Window)、
// (1m context) (auto) 中已先去掉 (auto) 后的情形。括号内文字必须去掉 context/context window 后
// 剩下的部分以数字开头才算上下文标记，因此 (Thinking)、(context) 之类一律保留。
func contextWindowParenTail(name string) (string, bool) {
	if !strings.HasSuffix(name, ")") {
		return "", false
	}
	open := strings.LastIndex(name, "(")
	if open < 0 {
		return "", false
	}
	inner := strings.ToLower(strings.TrimSpace(name[open+1 : len(name)-1]))
	value := ""
	switch {
	case strings.HasSuffix(inner, "context window"):
		value = strings.TrimSpace(inner[:len(inner)-len("context window")])
	case strings.HasSuffix(inner, "context"):
		value = strings.TrimSpace(inner[:len(inner)-len("context")])
	default:
		return "", false
	}
	if value == "" || value[0] < '0' || value[0] > '9' {
		return "", false
	}
	return strings.TrimSpace(name[:open]), true
}

// contextWindowBracketTail 去掉名字结尾的方括号上下文标记，如 claude-opus-5-5[1m] 的 [1m]、
// model[200k] 的 [200k]；方括号内必须只有数字加 k 或 m（不区分大小写），其他方括号保留。
func contextWindowBracketTail(name string) (string, bool) {
	if !strings.HasSuffix(name, "]") {
		return "", false
	}
	open := strings.LastIndex(name, "[")
	if open < 0 {
		return "", false
	}
	inner := strings.ToLower(strings.TrimSpace(name[open+1 : len(name)-1]))
	if len(inner) < 2 {
		return "", false
	}
	unit := inner[len(inner)-1]
	if unit != 'k' && unit != 'm' {
		return "", false
	}
	for i := 0; i < len(inner)-1; i++ {
		if inner[i] < '0' || inner[i] > '9' {
			return "", false
		}
	}
	return strings.TrimSpace(name[:open]), true
}

// trimDateSuffix 去掉模型 ID 末尾的 -YYYYMMDD 日期后缀（如 claude-sonnet-4-5-20250929）。
func trimDateSuffix(name string) string {
	if len(name) < 9 || name[len(name)-9] != '-' {
		return name
	}
	for _, r := range name[len(name)-8:] {
		if r < '0' || r > '9' {
			return name
		}
	}
	return name[:len(name)-9]
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// IsAutoPairName 判断配对名是否为旧版自动生成的名字：全名标题（中英文占位词都算），
// 或快速保存时用全名拼出的默认名。lead、worker 是模型全名，空串表示该侧未指定模型。
func IsAutoPairName(name, lead, worker string) bool {
	if name == "" {
		return false
	}
	for _, tag := range []string{"zh-Hans", "en"} {
		l := locale.In(tag)
		if name == cmp.Or(lead, l.T("setPageSwarmAnyModel"))+" + "+cmp.Or(worker, l.T("setPageSwarmFollowLead")) {
			return true
		}
	}
	switch {
	case lead == "" && worker == "":
		return name == "模型配对"
	case worker == "":
		return name == lead
	case lead == "":
		return name == worker
	}
	return false
}
