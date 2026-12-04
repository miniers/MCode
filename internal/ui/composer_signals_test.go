package mcodeui

import (
	"path"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestComposerNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var buildCount int
	prev := composerControlsRenderHook
	composerControlsRenderHook = func() { buildCount++ }
	t.Cleanup(func() { composerControlsRenderHook = prev })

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
		return hasText(tt, "InitModel") && buildCount > 0
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	countBefore := buildCount
	if countBefore == 0 {
		t.Fatal("渲染输入框后应至少构建一次快照")
	}
	sendRectBefore, ok := tt.Find(locale.T("miscSend"))
	if !ok {
		t.Fatal("渲染输入框后应存在发送按钮")
	}

	for range 3 {
		s.invalidate()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}
	if buildCount != countBefore {
		t.Fatalf("无关 invalidate 不应重建输入框状态：before=%d after=%d", countBefore, buildCount)
	}
	sendRectAfter, ok := tt.Find(locale.T("miscSend"))
	if !ok || sendRectAfter != sendRectBefore {
		t.Fatalf("无关 invalidate 不应改动发送按钮位置：before=%v after=%v ok=%v", sendRectBefore, sendRectAfter, ok)
	}
	assertComposerSignalDiagnostics(t, tt)
}

func TestComposerBackgroundCatalogAndQuotaUpdateSignals(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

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
		return hasText(tt, "InitModel")
	})

	// 后台目录更新：未在 UI 线程调 invalidate，输入框模型胶囊应通过信号自动刷新。
	s.mu.Lock()
	s.catalogRequestSeq++
	seq := s.catalogRequestSeq
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.applyProviderCatalog(seq, []ProviderInfo{{
			ID:     "claude",
			Name:   "Claude",
			Models: []ModelInfo{{ID: "m1", Name: "UpdatedModel"}},
		}}, getChatSettings(s))
		SetChatQuotaWindowsForProvider(s, "claude", []ProviderQuotaWindow{{
			ID:          "claude/session",
			Period:      "5h",
			Label:       "session",
			UsedPercent: 42,
			Active:      true,
		}})
	}()
	<-done

	waitFor(t, tt, func() bool {
		return hasText(tt, "UpdatedModel") && hasText(tt, "42%")
	})
	assertComposerSignalDiagnostics(t, tt)
}

func assertComposerSignalDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// 整窗同时挂载其他模块，未追踪读取只检查本次迁移的视图。
	for _, loc := range tt.Untracked() {
		file := path.Base(loc)
		if strings.HasPrefix(file, "composer") || strings.HasPrefix(file, "model_picker") {
			t.Errorf("Untracked=%s", loc)
		}
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("OwnedWrites=%v", got)
	}
}

func TestComposerStandaloneQuotaPublishesOnWindow(t *testing.T) {
	testenv.TempHome(t)
	s := newChatState(nil)
	t.Cleanup(s.close)

	th := &Thread{ID: "t1", Provider: "claude"}
	setQuota := func(used float64) {
		SetChatQuotaWindowsForProvider(s, th.Provider, []ProviderQuotaWindow{{
			Label: "5 hours", Period: "5h", UsedPercent: used,
		}})
	}
	setQuota(12)
	tt := quotaPopoverTester(s, th, 560, 480)
	tt.Frame()
	before := s.composerQuotaDataSignal().Peek()

	done := make(chan struct{})
	go func() {
		defer close(done)
		setQuota(42)
	}()
	<-done
	if got := s.composerQuotaDataSignal().Peek(); got != before {
		t.Fatal("后台额度更新必须等窗口处理投递")
	}

	tt.Frame()
	if got := s.composerQuotaDataSignal().Peek(); got == before {
		t.Fatal("窗口处理投递后应发布额度更新")
	}
}
