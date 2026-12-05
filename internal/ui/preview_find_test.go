package mcodeui

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type previewFindTestPage struct {
	previewTestEventPage
	mu      sync.Mutex
	scripts []string
	onEval  func(string) (any, error)
}

func (p *previewFindTestPage) Eval(script string) (any, error) {
	p.mu.Lock()
	p.scripts = append(p.scripts, script)
	fn := p.onEval
	p.mu.Unlock()
	if fn != nil {
		return fn(script)
	}
	return `{"total":0,"index":0}`, nil
}

func (p *previewFindTestPage) recordedScripts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.scripts...)
}

func waitForPreviewFindEvalCount(t *testing.T, page *previewFindTestPage, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(page.recordedScripts()) >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待 Eval 次数=%d 超时，实际=%d", want, len(page.recordedScripts()))
}

func waitForPreviewFindState(t *testing.T, tab *browserTab, check func(*browserTab) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		previewMu.Lock()
		ok := check(tab)
		previewMu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	previewMu.Lock()
	defer previewMu.Unlock()
	t.Fatalf("等待搜索状态超时: open=%v query=%q index=%d total=%d", tab.findOpen, tab.findQuery, tab.findIndex, tab.findTotal)
}

func TestPreviewFindScriptEscapingAndClear(t *testing.T) {
	query := `a"b\c</script>`
	script := previewFindScript(query, 2)
	if strings.Contains(script, "</script>") {
		t.Fatalf("脚本包含未转义的 </script>: %s", script)
	}
	if !strings.Contains(script, `\u003c/script\u003e`) {
		t.Fatalf("脚本缺少转义后的 \\u003c/script\\u003e: %s", script)
	}
	if !strings.Contains(script, `a\"b\\c`) {
		t.Fatalf("脚本未正确转义引号与反斜杠: %s", script)
	}
	for _, want := range []string{
		"createTreeWalker",
		"toLowerCase",
		"script,style,noscript",
		"CSS.highlights",
		"::highlight(",
		`scrollIntoView({block: "center"})`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("查找脚本缺少 %q", want)
		}
	}

	clearScript := previewFindClearScript()
	for _, want := range []string{
		"CSS.highlights.delete",
		previewFindHighlightAllName,
		previewFindHighlightCurrentName,
		previewFindStyleElementID,
	} {
		if !strings.Contains(clearScript, want) {
			t.Fatalf("清除脚本缺少 %q", want)
		}
	}
}

func TestPreviewFindStateStepWrapAndClear(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	page := &previewFindTestPage{}
	page.onEval = func(script string) (any, error) {
		if script == previewFindClearScript() {
			return map[string]any{"total": 0, "index": 0}, nil
		}
		var idx int
		switch {
		case strings.HasSuffix(script, ", 1)"):
			idx = 1
		case strings.HasSuffix(script, ", 2)"):
			idx = 2
		case strings.HasSuffix(script, ", 3)"):
			idx = 3
		default:
			idx = 1
		}
		blob, _ := json.Marshal(previewFindResult{Total: 3, Index: idx})
		return string(blob), nil
	}

	tab := getPreviewState(s)
	previewMu.Lock()
	browserPromoteTabLocked(tab)
	previewNextPageID++
	tab.page, tab.pageID = page, previewNextPageID
	tab.url, tab.addr = "https://example.test/page", "https://example.test/page"
	previewMu.Unlock()

	if !openPreviewFind(s, tab) {
		t.Fatal("openPreviewFind 应返回 true")
	}
	setPreviewFindQuery(s, tab, "needle")
	waitForPreviewFindEvalCount(t, page, 1)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool {
		return bt.findOpen && bt.findTotal == 3 && bt.findIndex == 1
	})

	// 下一个：1 -> 2 -> 3 -> 1（首尾循环）
	stepPreviewFind(s, tab, false)
	waitForPreviewFindEvalCount(t, page, 2)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findIndex == 2 })

	stepPreviewFind(s, tab, false)
	waitForPreviewFindEvalCount(t, page, 3)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findIndex == 3 })

	stepPreviewFind(s, tab, false)
	waitForPreviewFindEvalCount(t, page, 4)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findIndex == 1 })

	// 上一个：1 -> 3 -> 2（首尾循环）
	stepPreviewFind(s, tab, true)
	waitForPreviewFindEvalCount(t, page, 5)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findIndex == 3 })

	stepPreviewFind(s, tab, true)
	waitForPreviewFindEvalCount(t, page, 6)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findIndex == 2 })

	// Esc 关闭并执行清除脚本
	if !handlePreviewFindKey(s, 0, ui.KeyEscape) {
		t.Fatal("搜索条打开时 Esc 应返回 handled")
	}
	waitForPreviewFindEvalCount(t, page, 7)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool {
		return !bt.findOpen && bt.findTotal == 0 && bt.findIndex == 0
	})
	scripts := page.recordedScripts()
	if scripts[len(scripts)-1] != previewFindClearScript() {
		t.Fatalf("关闭时未执行清除脚本: %q", scripts[len(scripts)-1])
	}
}

func TestPreviewFindKeyHandlingAndReload(t *testing.T) {
	if handlePreviewFindKey(nil, previewFindOpenMods(), ui.KeyF) {
		t.Fatal("nil chatState 不应处理按键")
	}

	s := &chatState{}
	defer inspectorDisposeAllSessions(s)
	tab := getPreviewState(s)

	if handlePreviewFindKey(s, previewFindOpenMods(), ui.KeyF) {
		t.Fatal("无页面内容时不应打开页内查找")
	}

	page := &previewFindTestPage{
		onEval: func(string) (any, error) {
			return map[string]any{"total": 5, "index": 1}, nil
		},
	}
	previewMu.Lock()
	browserPromoteTabLocked(tab)
	previewNextPageID++
	tab.page, tab.pageID = page, previewNextPageID
	tab.url, tab.addr = "https://example.test/reload", "https://example.test/reload"
	token := previewPageTokenLocked(tab)
	previewMu.Unlock()
	previewBindPageCallbacks(s, token, page)

	if !handlePreviewFindKey(s, previewFindOpenMods(), ui.KeyF) {
		t.Fatal("有页面内容时 ⌘F/Ctrl+Shift+F 应返回 handled")
	}
	previewMu.Lock()
	if !tab.findOpen || !tab.findFocusPending {
		previewMu.Unlock()
		t.Fatalf("打开后应设置 findOpen 与 findFocusPending: %+v", tab)
	}
	tab.findFocusPending = false
	previewMu.Unlock()

	if !handlePreviewFindKey(s, previewFindOpenMods(), ui.KeyF) {
		t.Fatal("搜索条已打开时再次按 ⌘F/Ctrl+Shift+F 应返回 handled")
	}
	previewMu.Lock()
	if !tab.findFocusPending {
		previewMu.Unlock()
		t.Fatal("搜索条已打开时再次按 ⌘F 应重新请求输入框焦点")
	}
	previewMu.Unlock()

	setPreviewFindQuery(s, tab, "item")
	waitForPreviewFindEvalCount(t, page, 1)
	waitForPreviewFindState(t, tab, func(bt *browserTab) bool { return bt.findTotal == 5 && bt.findIndex == 1 })

	// 模拟页面重新加载完成，应自动重新执行搜索。
	page.finish()
	waitForPreviewFindEvalCount(t, page, 2)

	if !handlePreviewFindKey(s, 0, ui.KeyEscape) {
		t.Fatal("搜索条打开时 Esc 应返回 handled")
	}
	if handlePreviewFindKey(s, 0, ui.KeyEscape) {
		t.Fatal("搜索条已关闭时 Esc 不应返回 handled")
	}
}

func TestPreviewFindButtonVisibilityAndCounter(t *testing.T) {
	if got := previewFindCounterText("", 0, 0); got != "" {
		t.Fatalf("空查询计数=%q，期望空串", got)
	}
	if got := previewFindCounterText("abc", 0, 0); got != "0/0" {
		t.Fatalf("无匹配计数=%q，期望 0/0", got)
	}
	if got := previewFindCounterText("abc", 3, 12); got != "3/12" {
		t.Fatalf("有匹配计数=%q，期望 3/12", got)
	}

	s := sidePaneTestState(t)
	defer s.close()
	tt := ui.NewTester(func() { renderPreviewPanel(s) }, 800, 600)
	if _, ok := tt.Find("页内查找"); ok {
		t.Fatal("无页面内容时不应显示查找按钮")
	}

	tab := getPreviewState(s)
	previewMu.Lock()
	tab.url = "https://example.test/fail"
	tab.webFailed = true
	previewMu.Unlock()
	s.previewInvalidate()
	tt.Frame()
	if _, ok := tt.Find("页内查找"); ok {
		t.Fatal("WebView 创建失败时不应显示查找按钮")
	}

	page := &previewFindTestPage{}
	previewMu.Lock()
	tab.webFailed = false
	previewNextPageID++
	tab.page, tab.pageID = page, previewNextPageID
	previewMu.Unlock()
	s.previewInvalidate()
	tt.Frame()
	if _, ok := tt.Find("页内查找"); !ok {
		t.Fatal("存在页面内容且未失败时应显示查找按钮")
	}
}

func TestPreviewFindBarRenderAndAnimationSettles(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "normal"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			setAppReduceMotion(t, reduced)
			s := &chatState{}
			defer inspectorDisposeAllSessions(s)

			tab, _ := browserAttachTestPage(s, "https://example.test/doc")
			inspectorSelect(s, sidePanePreviewID, false)

			tt := ui.NewTesterWith(func() {
				s.bindUIContext(ui.Current())
				renderPreviewPanel(s)
			}, inspectorDefaultWidth, 600, ui.TesterOptions{ReduceMotion: reduced})
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()

			if !openPreviewFind(s, tab) {
				t.Fatal("openPreviewFind 应返回 true")
			}
			previewMu.Lock()
			tab.findQuery = "alpha"
			tab.findIndex = 3
			tab.findTotal = 12
			previewMu.Unlock()
			s.previewInvalidate()

			tt.Frame()
			if _, ok := tt.Find("页内查找"); !ok {
				t.Fatalf("打开后应渲染搜索条与输入框，texts=%v", tt.Texts())
			}
			if !hasText(tt, "3/12") {
				t.Fatalf("应显示匹配计数 3/12，texts=%v", tt.Texts())
			}

			tt.Advance(time.Second)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatal("打开搜索条动画结束后不应再请求下一帧")
			}

			previewMu.Lock()
			tab.findIndex = 0
			tab.findTotal = 0
			previewMu.Unlock()
			s.previewInvalidate()
			tt.Frame()
			if !hasText(tt, "0/0") {
				t.Fatalf("无匹配时应显示 0/0，texts=%v", tt.Texts())
			}

			closePreviewFind(s, tab)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatal("关闭搜索条动画结束后不应再请求下一帧")
			}
			if hasText(tt, "0/0") {
				t.Fatalf("关闭后不应再显示搜索计数，texts=%v", tt.Texts())
			}
		})
	}
}

func TestPreviewFindOpenIfFocused(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	tab, _ := browserAttachTestPage(s, "https://example.test/doc")
	inspectorSelect(s, sidePanePreviewID, false)

	if openPreviewFindIfFocused(s) {
		t.Fatal("预览未聚焦时 openPreviewFindIfFocused 应返回 false")
	}
	previewMu.Lock()
	if tab.findOpen {
		previewMu.Unlock()
		t.Fatal("预览未聚焦时搜索条不应打开")
	}
	if tab.owner == nil {
		previewMu.Unlock()
		t.Fatal("tab.owner 不应为 nil")
	}
	tab.owner.focused = true
	previewMu.Unlock()

	if !openPreviewFindIfFocused(s) {
		t.Fatal("预览面板打开且聚焦时 openPreviewFindIfFocused 应返回 true")
	}
	previewMu.Lock()
	open := tab.findOpen
	previewMu.Unlock()
	if !open {
		t.Fatal("openPreviewFindIfFocused 返回 true 后搜索条应处于打开状态")
	}
}
