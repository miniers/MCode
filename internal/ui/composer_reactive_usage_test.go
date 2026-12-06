package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestComposerReactiveCleanUsage(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var renderCount int
	prevHook := composerUsageContextRenderHook
	composerUsageContextRenderHook = func() { renderCount++ }
	t.Cleanup(func() { composerUsageContextRenderHook = prevHook })

	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{
		ID:     "claude",
		Name:   "Claude",
		Models: []ModelInfo{{ID: "m1", Name: "InitModel"}},
	}})
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}},
		map[string][]Thread{
			"p1": {{
				ID:        "t1",
				ProjectID: "p1",
				Title:     "会话一",
				Provider:  "claude",
				Model:     "m1",
				UpdatedAt: now,
			}},
		},
	)
	fake.SetThreadUsage("t1", ThreadUsage{
		Turns: map[int]TokenUsage{0: {Input: 50_000, Output: 1_000, ContextTokens: 50_000, ContextWindow: 200_000}},
		Total: TokenUsage{Input: 50_000, Output: 1_000},
	})

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	tt := ui.NewTester(view, 1200, 760)

	waitFor(t, tt, func() bool {
		return hasText(tt, "InitModel")
	})
	if err := tt.Click(locale.T("miscContextUsageLabel")); err != nil {
		t.Fatalf("点击上下文用量按钮失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find(locale.T("cmpUsagePanelLabel"))
		return ok && hasText(tt, "50k / 200k (25%)") && renderCount > 0
	})
	tt.Frame()

	countBefore := renderCount
	if countBefore == 0 {
		t.Fatal("打开用量浮层后应至少渲染一次上下文用量区域")
	}

	for i := range 3 {
		s.mu.Lock()
		s.messages = []Message{{ID: "m1", Role: "assistant", Text: "stream " + string(rune('a'+i))}}
		s.mu.Unlock()
		s.publishTimeline()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if renderCount != countBefore {
		t.Fatalf("用量不变的时间线流式更新不应重建上下文用量节点：before=%d after=%d", countBefore, renderCount)
	}

	s.mu.Lock()
	s.threadUsage = ThreadUsage{
		Turns: map[int]TokenUsage{0: {Input: 100_000, Output: 2_000, ContextTokens: 100_000, ContextWindow: 200_000}},
		Total: TokenUsage{Input: 100_000, Output: 2_000},
	}
	s.mu.Unlock()
	s.publishTimeline()
	waitFor(t, tt, func() bool {
		return hasText(tt, "100k / 200k (50%)")
	})
	if renderCount != countBefore {
		t.Fatalf("仅更新用量数字不应重建上下文用量节点：before=%d after=%d", countBefore, renderCount)
	}

	assertReactiveClean(t, tt, "composer_usage_panel.go", "composer_plan_pill.go", "composer_mcp_menu.go", "composer_downloads.go")
}
