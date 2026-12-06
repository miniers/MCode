package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestComposerReactiveCleanMain(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var panelBuilds int
	prevPanel := composerPanelRenderHook
	composerPanelRenderHook = func() { panelBuilds++ }
	t.Cleanup(func() { composerPanelRenderHook = prevPanel })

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

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	tt := ui.NewTester(view, 1200, 760)

	waitFor(t, tt, func() bool {
		return hasText(tt, "InitModel") && panelBuilds > 0
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	_ = tt.Click(locale.T("miscComposerCardLabel"))
	tt.Type("a")
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	beforeTyping := panelBuilds

	tt.Type("bcdef")
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if panelBuilds != beforeTyping {
		t.Fatalf("打字期间不应重建输入框外的面板节点：before=%d after=%d", beforeTyping, panelBuilds)
	}

	tt.Type(" @")
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if !s.addAttachment("note.txt", "text/plain", []byte("hello")) {
		t.Fatal("添加附件失败")
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	assertReactiveClean(t, tt,
		"/composer.go:",
		"composer_pr_bar.go",
		"composer_complete.go",
		"composer_attach.go",
		"composer_context_draft.go",
	)
}
