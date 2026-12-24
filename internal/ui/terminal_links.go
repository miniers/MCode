package mcodeui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
)

// 终端输出的链接识别：把一行（或被终端宽度折行后的若干行）里的 URL 与文件路径找出来，
// 供点击打开使用。所有识别都是纯函数，列号一律是 rune 下标（0 起、左闭右开），
// 与 terminal.go 里逐字符渲染的语义一致。

// terminalLinkKind 是终端输出里可点击目标的类型。
type terminalLinkKind int

const (
	// terminalLinkURL 是 http(s) 链接，交给系统默认浏览器打开。
	terminalLinkURL terminalLinkKind = iota
	// terminalLinkPath 是文件路径，可能带 :line 或 :line:col 后缀。
	terminalLinkPath
)

// terminalURLPattern 匹配文本里的 http(s) URL；尾部标点由 trimTerminalLinkTail 去掉。
// 与 mygo 内置的 urlPattern 保持一致：不跨空白与引号，也避开 ANSI 控制字符区间。
var terminalURLPattern = regexp.MustCompile(`(?i)https?://[^\s"'<>` + "`" + "\x00-\x1f]+")

// trimTerminalLinkTail 去掉句子尾部的标点，以及 URL 自己没有配对的右括号，
// 让「见 https://example.com/a.(」这类输出只把真正属于链接的部分算进识别结果。
func trimTerminalLinkTail(raw string) string {
	for len(raw) > 0 {
		switch last := raw[len(raw)-1]; last {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '`':
			raw = raw[:len(raw)-1]
			continue
		case ')', ']', '}':
			open := map[byte]string{')': "(", ']': "[", '}': "{"}[last]
			if strings.Count(raw, open) < strings.Count(raw, string(last)) {
				raw = raw[:len(raw)-1]
				continue
			}
		}
		return raw
	}
	return raw
}

// splitTerminalLinkPos 从路径尾部剥离 :line 与 :col；没有时行列号为 0。
func splitTerminalLinkPos(raw string) (body string, line, col int) {
	if head, n, ok := cutTerminalLinkNumber(raw); ok {
		if head2, n2, ok2 := cutTerminalLinkNumber(head); ok2 {
			return head2, n2, n
		}
		return head, n, 0
	}
	return raw, 0, 0
}

// cutTerminalLinkNumber 去掉形如 ":123" 的尾部数字后缀。
func cutTerminalLinkNumber(s string) (head string, n int, ok bool) {
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return s, 0, false
	}
	digits := s[i+1:]
	for _, r := range digits {
		if r < '0' || r > '9' {
			return s, 0, false
		}
	}
	parsed, err := strconv.Atoi(digits)
	if err != nil || parsed <= 0 {
		return s, 0, false
	}
	head = s[:i]
	// Windows 盘符（C:）不是行号。
	if len(head) == 1 && isTerminalAlpha(head[0]) {
		return s, 0, false
	}
	return head, parsed, true
}

// isTerminalAlpha 判断字节是否为 ASCII 字母。
func isTerminalAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// looksLikeTerminalPath 过滤正则的误报：必须含字母，并且含路径分隔符（或带 :line 后缀）。
// 这样「main.go」这种裸文件名、「v1.2」「example.com」这类普通单词不会被当成可点击路径。
func looksLikeTerminalPath(body string, line int) bool {
	if body == "" || body == "." || body == ".." {
		return false
	}
	// "//host/path" 与带 "scheme://" 的 URI 都不是本地文件路径。
	if strings.HasPrefix(body, "//") || strings.HasPrefix(body, `\\`) || strings.Contains(body, "://") {
		return false
	}
	hasLetter := false
	for _, r := range body {
		if unicode.IsLetter(r) {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return false
	}
	hasSep := strings.ContainsAny(body, `/\~`)
	return hasSep || line > 0
}

// classifyTerminalLink 判断一段被点击的文本是 URL 还是文件路径；两者都不像时 ok 为 false。
// mygo 的 OpenLink 回调对 URL 与路径走同一个入口，需要在这里区分：URL 让 mygo 用系统浏览器打开。
func classifyTerminalLink(raw string) (terminalLinkKind, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return terminalLinkPath, false
	}
	if loc := terminalURLPattern.FindStringIndex(trimmed); loc != nil && loc[0] == 0 {
		m := trimmed[loc[0]:loc[1]]
		// 调用方传来的文本可能带尾部标点（正则把标点一起吞了），两种形式都当 URL。
		if trimmedURL := trimTerminalLinkTail(trimmed); trimmedURL == trimTerminalLinkTail(m) {
			return terminalLinkURL, true
		}
	}
	body, line, _ := splitTerminalLinkPos(trimTerminalLinkTail(trimmed))
	if looksLikeTerminalPath(body, line) {
		return terminalLinkPath, true
	}
	return terminalLinkPath, false
}

// resolveTerminalLinkTarget 把终端里点到的原始文本解析成绝对路径与行列号。
// 相对路径基于终端标签的 dir（cwd）解析，路径必须真实存在才返回 ok；URL 一律返回 ok=false。
func resolveTerminalLinkTarget(cwd, raw string) (path string, line, col int, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0, 0, false
	}
	if kind, ok := classifyTerminalLink(trimmed); !ok || kind == terminalLinkURL {
		return "", 0, 0, false
	}
	body, line, col := splitTerminalLinkPos(trimTerminalLinkTail(trimmed))
	if !looksLikeTerminalPath(body, line) {
		return "", 0, 0, false
	}
	target := body
	switch {
	case body == "~" || strings.HasPrefix(body, "~/"):
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", 0, 0, false
		}
		rest := strings.TrimPrefix(body, "~/")
		if rest == "" || rest == body {
			target = home
		} else {
			target = filepath.Join(home, rest)
		}
	case filepath.IsAbs(body):
		target = body
	default:
		if cwd == "" {
			return "", 0, 0, false
		}
		target = filepath.Join(cwd, body)
	}
	target = filepath.Clean(target)
	if _, err := os.Stat(target); err != nil {
		return "", 0, 0, false
	}
	return target, line, col, true
}

const (
	// terminalWrappedLinkMaxRows 是一条硬换行路径最多跨越的行数。
	terminalWrappedLinkMaxRows = 6
	// terminalWrappedLinkSlack 是硬换行处离右边缘的最大列数：程序常留几列边距再换行。
	terminalWrappedLinkSlack = 8
)

// terminalLinkToken 匹配可能属于路径的连续文本，断开位置与 mygo 内置的 pathToken 一致。
var terminalLinkToken = regexp.MustCompile("[^\\s\"'<>`，。；：！？、（）【】《》「」『』]+")

// terminalLinkScreen 是识别折行路径时读取的画面，由 terminal.LinkScreen 实现。
type terminalLinkScreen interface {
	Size() (cols, rows int)
	RowText(row int) (text string, cols []int)
	Wraps(row int) bool
}

// terminalLinkPiece 是一行里的一段连续文本。
type terminalLinkPiece struct {
	row  int
	text []rune
	cols []int // 每个 rune 的起始列，末尾多一项为结束列
	// first、last 表示它是行内第一段、最后一段；last 还要求它靠近右边缘。
	first, last bool
}

func terminalLinkPieces(screen terminalLinkScreen, row int) []terminalLinkPiece {
	width, rows := screen.Size()
	if row < 0 || row >= rows {
		return nil
	}
	text, cols := screen.RowText(row)
	cols = append(append([]int(nil), cols...), width)
	var out []terminalLinkPiece
	for _, m := range terminalLinkToken.FindAllStringIndex(text, -1) {
		a := utf8.RuneCountInString(text[:m[0]])
		piece := []rune(text[m[0]:m[1]])
		b := a + len(piece)
		if b >= len(cols) {
			break
		}
		out = append(out, terminalLinkPiece{
			row: row, text: piece, cols: cols[a : b+1],
			first: strings.TrimSpace(text[:m[0]]) == "",
			last:  strings.TrimSpace(text[m[1]:]) == "" && cols[b] >= width-terminalWrappedLinkSlack,
		})
	}
	return out
}

// wrappedTerminalPathAt 识别被程序硬换行（下一行可带缩进）的文件路径，返回 (col, row) 所在的整条路径。
// 只有拼接后的文件确实存在才算命中，其余情况返回 false，交给 mygo 内置识别。
func wrappedTerminalPathAt(screen terminalLinkScreen, cwd string, col, row int) (terminal.Link, bool) {
	var chain []terminalLinkPiece
	for _, p := range terminalLinkPieces(screen, row) {
		if col >= p.cols[0] && col < p.cols[len(p.text)] {
			chain = append(chain, p)
		}
	}
	if len(chain) == 0 {
		return terminal.Link{}, false
	}
	at := 0 // 鼠标所在段在 chain 里的下标
	for len(chain) < terminalWrappedLinkMaxRows && chain[0].first {
		prev := terminalLinkPieces(screen, chain[0].row-1)
		if len(prev) == 0 || !prev[len(prev)-1].last {
			break
		}
		chain = append([]terminalLinkPiece{prev[len(prev)-1]}, chain...)
		at++
	}
	for len(chain) < terminalWrappedLinkMaxRows && chain[len(chain)-1].last {
		next := terminalLinkPieces(screen, chain[len(chain)-1].row+1)
		if len(next) == 0 || !next[0].first {
			break
		}
		chain = append(chain, next[0])
	}
	// 相邻行可能只是恰好写满，从最长的拼接开始逐个核对。
	for n := len(chain); n >= 2; n-- {
		for start := max(0, at-n+1); start <= at && start+n <= len(chain); start++ {
			if link, ok := joinTerminalPath(screen, cwd, chain[start:start+n], at-start, col); ok {
				return link, true
			}
		}
	}
	return terminal.Link{}, false
}

// joinTerminalPath 把各段拼成一条路径并核对文件存在；at、col 是鼠标所在的段与列，必须落在路径内。
func joinTerminalPath(screen terminalLinkScreen, cwd string, pieces []terminalLinkPiece, at, col int) (terminal.Link, bool) {
	var text []rune
	hard, lastStart := false, 0
	for i, p := range pieces {
		lastStart = len(text)
		text = append(text, p.text...)
		if i < len(pieces)-1 && !screen.Wraps(p.row) {
			hard = true
		}
	}
	if !hard {
		return terminal.Link{}, false // 只有软换行时内置识别已能处理
	}
	for start := range pieces[0].text {
		// 路径可能跟在 Update( 或 --out= 之后。
		if start > 0 && !strings.ContainsRune("([{*=", text[start-1]) {
			continue
		}
		raw := trimTerminalLinkTail(string(text[start:]))
		end := start + utf8.RuneCountInString(raw)
		if end <= lastStart {
			continue
		}
		if _, _, _, ok := resolveTerminalLinkTarget(cwd, raw); !ok {
			continue
		}
		link := terminal.Link{Text: raw, Path: true}
		hit, offset := false, 0
		for i, p := range pieces {
			a, b := max(start-offset, 0), min(end-offset, len(p.text))
			link.Spans = append(link.Spans, terminal.LinkSpan{Row: p.row, Col0: p.cols[a], Col1: p.cols[b]})
			hit = hit || i == at && col >= p.cols[a] && col < p.cols[b]
			offset += len(p.text)
		}
		if hit {
			return link, true
		}
	}
	return terminal.Link{}, false
}
