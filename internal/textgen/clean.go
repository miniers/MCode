package textgen

import (
	"strings"
	"unicode"
)

// punctuationToTrim 标题前后需要去除的标点符号与引号集合。
const punctuationToTrim = "\"'`*#.。,，;；:：!！?？-—_ “”‘’《》【】()（）"

// invalidTitleOpeners 标题开头的无效回复前缀。
var invalidTitleOpeners = []string{
	"i ", "i'", "sorry", "sure", "here", "please", "could you", "can you",
	"what ", "it seems", "it looks", "unfortunately", "there is no",
	"not enough", "need more", "maybe ", "the request", "this request",
	"抱歉", "对不起", "好的", "请问", "需要更多", "作为一个ai", "作为人工智能",
}

// invalidTitlePhrases 包含这些短语的回复不视为有效标题。
var invalidTitlePhrases = []string{
	"more context", "meaningful title", "as an ai", "cannot", "can't", "unable to",
	"更多上下文", "无法生成", "作为人工智能", "作为语言模型",
}

// containsCJK 判断字符切片中是否包含 CJK（汉字、假名、谚文）字符。
func containsCJK(runes []rune) bool {
	for _, r := range runes {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// CleanTitle 清洗模型输出为合规的会话标题。
// 去除引号、标点、前缀，取第一行非空；含 CJK 时限制 30 rune，否则限制 60 rune 并在空格边界截断。
// 若输出包含废话或无意义句子，返回空字符串。
func CleanTitle(raw string) string {
	lines := strings.Split(raw, "\n")
	var candidate string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed != "" {
			candidate = trimmed
			break
		}
	}
	if candidate == "" {
		return ""
	}

	candidate = strings.Trim(candidate, punctuationToTrim)

	prefixes := []string{"title:", "title：", "标题:", "标题：", "建议标题:", "建议标题："}
	for _, p := range prefixes {
		if strings.HasPrefix(strings.ToLower(candidate), p) {
			candidate = strings.Trim(candidate[len(p):], punctuationToTrim)
			break
		}
	}

	if candidate == "" {
		return ""
	}

	lower := strings.ToLower(candidate)
	for _, op := range invalidTitleOpeners {
		if strings.HasPrefix(lower, op) {
			return ""
		}
	}
	for _, ph := range invalidTitlePhrases {
		if strings.Contains(lower, ph) {
			return ""
		}
	}

	runes := []rune(candidate)
	if containsCJK(runes) {
		if len(runes) > 30 {
			runes = runes[:30]
		}
	} else if len(runes) > 60 {
		cut := 60
		for i := 60; i > 0; i-- {
			if runes[i] == ' ' {
				cut = i
				break
			}
		}
		runes = runes[:cut]
	}
	res := strings.Trim(string(runes), punctuationToTrim)
	return res
}

// CleanCommitMessage 清洗模型输出为合规的 Git 提交信息。
// 移除代码围栏与多余的首尾空白，并拦截写作计划和自检输出。
func CleanCommitMessage(raw string) string {
	cleaned := strings.TrimSpace(raw)
	// 去掉代码围栏 ```git, ```等
	lines := strings.Split(cleaned, "\n")
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			continue
		}
		filtered = append(filtered, line)
	}
	for i := len(filtered) - 1; i >= 0; i-- {
		if isCommitOutputMarker(filtered[i]) {
			filtered = filtered[i+1:]
			break
		}
	}
	result := strings.TrimSpace(strings.Join(filtered, "\n"))
	if result == "" {
		return ""
	}
	lines = strings.Split(result, "\n")
	if strings.Contains(lines[0], "撰写中") || strings.Contains(lines[0], "正在撰写") {
		return ""
	}
	for _, line := range lines {
		line = strings.TrimFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == '*' || r == '#' })
		i := 0
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i > 0 && i+1 < len(line) && line[i] == '.' && (line[i+1] == ' ' || line[i+1] == '\t') {
			line = strings.TrimFunc(line[i+1:], func(r rune) bool { return unicode.IsSpace(r) || r == '*' || r == '#' })
		}
		if strings.HasPrefix(line, "自检") {
			return ""
		}
	}
	return result
}

func isCommitOutputMarker(line string) bool {
	line = strings.TrimFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == '*' || r == '#' })
	lower := strings.ToLower(line)
	for _, marker := range []string{"最终输出", "最终提交信息", "最终结果", "final output", "final commit message"} {
		if strings.HasPrefix(lower, marker) {
			rest := strings.TrimFunc(line[len(marker):], func(r rune) bool {
				return unicode.IsSpace(r) || strings.ContainsRune(":：.。", r)
			})
			rest = strings.TrimPrefix(rest, "如下")
			return strings.TrimFunc(rest, func(r rune) bool {
				return unicode.IsSpace(r) || strings.ContainsRune(":：.。", r)
			}) == ""
		}
	}
	return false
}

// stripCodeFences 去掉文本中的代码围栏行（如 ```、```markdown）并去除首尾空白。
func stripCodeFences(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// ParseMemoryCondense 解析记忆精简模型的输出，返回标题与正文。
// 第一行以 TITLE: 开头（大小写不敏感，允许全角冒号）时取其后为标题，剩余部分为正文；
// 没有该行时标题为空、全部内容都归正文。代码围栏会被去掉。
func ParseMemoryCondense(raw string) (title, content string) {
	cleaned := stripCodeFences(raw)
	if cleaned == "" {
		return "", ""
	}
	lines := strings.Split(cleaned, "\n")
	first := strings.TrimSpace(lines[0])
	lower := strings.ToLower(first)
	var rest string
	switch {
	case strings.HasPrefix(lower, "title:"):
		rest = first[len("title:"):]
	case strings.HasPrefix(lower, "title："):
		rest = first[len("title："):]
	default:
		return "", cleaned
	}
	title = strings.Trim(strings.TrimSpace(rest), "`\"'“”‘’")
	content = strings.TrimSpace(strings.Join(lines[1:], "\n"))
	return title, content
}

// ParseMemoryScope 解析记忆范围分类模型的输出，返回 scope（project / global）与简短理由。
// 无法明确识别为 global 时一律安全回落为 project。
func ParseMemoryScope(raw string) (scope, reason string) {
	cleaned := stripCodeFences(raw)
	scope = "project"
	if cleaned == "" {
		return scope, ""
	}
	for _, line := range strings.Split(cleaned, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "scope:") || strings.HasPrefix(lower, "scope："):
			val := strings.TrimSpace(trimmed[strings.IndexAny(trimmed, ":：")+1:])
			val = strings.ToLower(strings.Trim(val, "`\"'* "))
			if strings.HasPrefix(val, "global") {
				scope = "global"
			} else if strings.HasPrefix(val, "project") {
				scope = "project"
			}
		case strings.HasPrefix(lower, "reason:") || strings.HasPrefix(lower, "reason："):
			val := strings.TrimSpace(trimmed[strings.IndexAny(trimmed, ":：")+1:])
			reason = strings.Trim(val, "`\"'“”‘’")
		}
	}
	if strings.EqualFold(strings.TrimSpace(cleaned), "global") {
		scope = "global"
	}
	return scope, reason
}

// CleanBranchName 清洗模型输出为合规的 Git 分支名称 slug。
func CleanBranchName(raw string) string {
	lines := strings.Split(raw, "\n")
	var candidate string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed != "" {
			candidate = trimmed
			break
		}
	}
	if candidate == "" {
		return ""
	}

	candidate = strings.ToLower(strings.Trim(candidate, "\"'`*#. -_"))
	// 先剥除本地分支前缀，避免 slug 里残留 mcode-。
	if strings.HasPrefix(candidate, BranchPrefix) {
		candidate = strings.TrimPrefix(candidate, BranchPrefix)
	}

	var sb strings.Builder
	lastHyphen := false
	for _, r := range candidate {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			lastHyphen = false
		} else if r == '-' || r == '_' || unicode.IsSpace(r) {
			if !lastHyphen && sb.Len() > 0 {
				sb.WriteByte('-')
				lastHyphen = true
			}
		}
	}

	slug := strings.Trim(sb.String(), "-")
	runes := []rune(slug)
	if len(runes) > 40 {
		runes = runes[:40]
	}
	return strings.Trim(string(runes), "-")
}
