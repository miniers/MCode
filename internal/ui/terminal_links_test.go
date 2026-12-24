package mcodeui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
)

// TestTerminalLinkURLTail 验证 URL 尾部的标点、未配对的右括号都不算进链接。
func TestTerminalLinkURLTail(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"逗号结尾", "见 https://example.com/a?b=1, 后继续", "https://example.com/a?b=1"},
		{"括号包裹", "(https://x.dev/y).", "https://x.dev/y"},
		{"分号结尾与大写协议", "打开 HTTP://Example.COM/z; 结束", "HTTP://Example.COM/z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := terminalURLPattern.FindString(tc.line)
			if kind, ok := classifyTerminalLink(raw); !ok || kind != terminalLinkURL {
				t.Fatalf("%q 应识别为 URL，实际 (%v,%v)", raw, kind, ok)
			}
			if got := trimTerminalLinkTail(raw); got != tc.want {
				t.Fatalf("链接原文 = %q，想要 %q", got, tc.want)
			}
		})
	}
}

// TestTerminalLinkPathWithLineCol 验证 a/b.go:12:3 被整体识别，并解析出行列号。
func TestTerminalLinkPathWithLineCol(t *testing.T) {
	const raw = "a/b.go:12:3"
	if kind, ok := classifyTerminalLink(raw); !ok || kind != terminalLinkPath {
		t.Fatalf("想要路径类型，实际 (%v,%v)", kind, ok)
	}
	body, lineNo, col := splitTerminalLinkPos(raw)
	if body != "a/b.go" || lineNo != 12 || col != 3 {
		t.Fatalf("解析结果 = (%q,%d,%d)，想要 (a/b.go,12,3)", body, lineNo, col)
	}

	cwd := t.TempDir()
	target := filepath.Join(cwd, "a", "b.go")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, gotLine, gotCol, ok := resolveTerminalLinkTarget(cwd, raw)
	if !ok {
		t.Fatalf("相对路径应当能解析到已存在的文件")
	}
	if path != target || gotLine != 12 || gotCol != 3 {
		t.Fatalf("解析结果 = (%q,%d,%d)，想要 (%q,12,3)", path, gotLine, gotCol, target)
	}
}

// TestTerminalLinkParenPath 验证 x.ts:5) 去掉未配对的右括号后只剩 x.ts:5。
func TestTerminalLinkParenPath(t *testing.T) {
	raw := trimTerminalLinkTail("x.ts:5)")
	if raw != "x.ts:5" {
		t.Fatalf("链接 = %q，想要 x.ts:5", raw)
	}

	body, lineNo, col := splitTerminalLinkPos(raw)
	if body != "x.ts" || lineNo != 5 || col != 0 {
		t.Fatalf("解析结果 = (%q,%d,%d)，想要 (x.ts,5,0)", body, lineNo, col)
	}

	cwd := t.TempDir()
	target := filepath.Join(cwd, "x.ts")
	if err := os.WriteFile(target, []byte("export {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, gotLine, _, ok := resolveTerminalLinkTarget(cwd, raw)
	if !ok || path != target || gotLine != 5 {
		t.Fatalf("解析结果 = (%q,%d,%v)，想要 (%q,5,true)", path, gotLine, ok, target)
	}
}

// TestResolveTerminalLinkTargetRejects 验证不存在文件、URL 与纯单词都不算可点击目标。
func TestResolveTerminalLinkTargetRejects(t *testing.T) {
	cwd := t.TempDir()
	cases := []string{
		"./missing.go:1",
		"https://example.com/a",
		"main.go",
		"v1.2",
		"",
	}
	for _, raw := range cases {
		if path, _, _, ok := resolveTerminalLinkTarget(cwd, raw); ok {
			t.Fatalf("%q 不该解析成功，得到 %q", raw, path)
		}
	}
}

// TestClassifyTerminalLink 验证 URL 与路径的分类：OpenLink 回调要靠它决定是否交回 mygo。
func TestClassifyTerminalLink(t *testing.T) {
	if kind, ok := classifyTerminalLink("https://example.com/x"); !ok || kind != terminalLinkURL {
		t.Fatalf("URL 分类 = (%v,%v)", kind, ok)
	}
	if kind, ok := classifyTerminalLink("./internal/ui/terminal.go:12:3"); !ok || kind != terminalLinkPath {
		t.Fatalf("路径分类 = (%v,%v)", kind, ok)
	}
	if _, ok := classifyTerminalLink("随便一段话"); ok {
		t.Fatal("普通文本不该被识别成链接")
	}
}

type fakeLinkScreen struct {
	width int
	rows  []string
	soft  map[int]bool
}

func (f fakeLinkScreen) Size() (int, int)   { return f.width, len(f.rows) }
func (f fakeLinkScreen) Wraps(row int) bool { return f.soft[row] }
func (f fakeLinkScreen) RowText(row int) (string, []int) {
	var text []rune
	var cols []int
	col := 0
	for _, r := range f.rows[row] {
		text, cols = append(text, r), append(cols, col)
		if col++; r > 0x2e80 { // 宽字符占两列
			col++
		}
	}
	for ; col < f.width; col++ {
		text, cols = append(text, ' '), append(cols, col)
	}
	return string(text), cols
}

func TestWrappedTerminalPathAt(t *testing.T) {
	cwd := t.TempDir()
	for _, name := range []string{"internal/ui/terminal_links.go", "docs/a.md"} {
		target := filepath.Join(cwd, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const want = "internal/ui/terminal_links.go:12:3"
	cases := []struct {
		name     string
		screen   fakeLinkScreen
		col, row int
		text     string
		spans    []terminal.LinkSpan
	}{
		{"缩进续行点第二段", fakeLinkScreen{width: 24, rows: []string{"见 internal/ui/termin", "   al_links.go:12:3, ok"}}, 5, 1, want,
			[]terminal.LinkSpan{{Row: 0, Col0: 3, Col1: 21}, {Row: 1, Col0: 3, Col1: 19}}},
		{"工具调用括号跨三行", fakeLinkScreen{width: 16, rows: []string{"Update(internal", "  /ui/terminal", "  _links.go:12:3)"}}, 3, 1, want,
			[]terminal.LinkSpan{{Row: 0, Col0: 7, Col1: 15}, {Row: 1, Col0: 2, Col1: 14}, {Row: 2, Col0: 2, Col1: 16}}},
		{"括号前的文字不算链接", fakeLinkScreen{width: 16, rows: []string{"Update(internal", "  /ui/terminal", "  _links.go:12:3)"}}, 2, 0, "", nil},
		{"拼接后文件不存在", fakeLinkScreen{width: 12, rows: []string{"see docs/a", "  .txt"}}, 5, 0, "", nil},
		{"离右边缘太远不拼接", fakeLinkScreen{width: 40, rows: []string{"docs/", "a.md"}}, 1, 0, "", nil},
		{"软换行交给内置识别", fakeLinkScreen{width: 6, rows: []string{"docs/a", ".md"}, soft: map[int]bool{0: true}}, 1, 0, "", nil},
		{"空白处没有链接", fakeLinkScreen{width: 12, rows: []string{"see docs/a", "  .md"}}, 0, 1, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			link, ok := wrappedTerminalPathAt(tc.screen, cwd, tc.col, tc.row)
			if ok != (tc.text != "") || link.Text != tc.text || !slices.Equal(link.Spans, tc.spans) {
				t.Fatalf("链接 = %+v（%v），想要 %q %v", link, ok, tc.text, tc.spans)
			}
			if ok && !link.Path {
				t.Fatal("应标记为文件路径")
			}
		})
	}
}
