package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestComposerSessionStatsPopoverSurvivesChangeStats(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	entry, capture := setupPopoverFlyoutTest(t)

	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "你好", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "世界", TurnIndex: 1, IsFinal: true},
	}
	fake.SetThreadUsage("t1", ThreadUsage{Total: TokenUsage{Input: 1200, Output: 300}})
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})

	s, view := buildRoot(fake)
	t.Cleanup(func() {
		setSessionStatsOpen(s, false)
		closeTerminals(s)
		s.close()
	})

	tt := ui.NewTester(func() {
		entry.ctx = ui.Current()
		view()
	}, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "1 个文件") && hasText(tt, "会话统计")
	})

	if err := tt.Click("会话统计"); err != nil {
		t.Fatalf("点击会话统计按钮失败: %v", err)
	}
	if !sessionStatsOpen(s) {
		t.Fatal("点击后会话统计浮窗应打开")
	}
	if len(capture.options) != 1 || len(capture.destroyedWindows) != 0 {
		t.Fatalf("首次打开浮窗状态异常: options=%d destroyed=%d", len(capture.options), len(capture.destroyedWindows))
	}

	threadChangeStatsMu.Lock()
	if st := threadChangeStatsStates[s]; st != nil && st.byThread["t1"] != nil {
		st.byThread["t1"].additions = 5
		st.byThread["t1"].deletions = 3
		st.byThread["t1"].files = 2
		st.byThread["t1"].loadedAt = time.Now()
	}
	threadChangeStatsMu.Unlock()
	s.publishComposerAux()
	s.invalidate()

	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	waitFor(t, tt, func() bool {
		return hasText(tt, "2 个文件") && hasText(tt, "+5") && hasText(tt, "-3")
	})

	if !sessionStatsOpen(s) {
		t.Fatal("改动统计变化后会话统计浮窗不应关闭")
	}
	if len(capture.destroyedWindows) != 0 {
		t.Fatalf("改动统计变化后浮窗不应被销毁关闭: destroyed=%d", len(capture.destroyedWindows))
	}
	if len(capture.options) != 1 {
		t.Fatalf("改动统计变化后浮窗不应关闭再重建: options=%d", len(capture.options))
	}

	assertReactiveClean(t, tt, "/composer.go:", "composer_changes_tab.go", "composer_capsules.go")
}

func TestComposerCapsulePopoverSurvivesTextChange(t *testing.T) {
	t.Run("修改胶囊文字不重挂载按钮和浮层", func(t *testing.T) {
		testenv.TempHome(t)
		stubTerminals(t)
		t.Cleanup(waitUIStateWrites)
		setAppReduceMotion(t, true)

		var bgMounts int
		prevMount := composerCapsuleMountHook
		composerCapsuleMountHook = func(key string) {
			if key == "composer-background-tasks-pill" {
				bgMounts++
			}
		}
		t.Cleanup(func() { composerCapsuleMountHook = prevMount })

		var panelBuilds int
		prevPanel := backgroundTasksPanelRenderHook
		backgroundTasksPanelRenderHook = func() { panelBuilds++ }
		t.Cleanup(func() { backgroundTasksPanelRenderHook = prevPanel })

		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(func() {
			closeTerminals(s)
			s.close()
		})
		tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{Now: now})

		waitFor(t, tt, func() bool {
			_, ok := tt.Find("会话标题拖动区")
			return ok && hasText(tt, "测试会话1")
		})

		m2 := backgroundTasksTestBackgroundAt("m2", "初始后台任务", now.Add(-10*time.Second))
		s.mu.Lock()
		s.selectedThreadID = "t1"
		s.messages = []Message{
			{ID: "m1", Role: "user", Text: "跑个后台任务", TurnIndex: 1},
			m2,
		}
		s.messagesRev++
		seedCapsuleThread(s, false, "")
		s.mu.Unlock()
		s.publishTimeline()
		s.publishComposerAux()
		s.invalidate()

		waitFor(t, tt, func() bool {
			_, ok := tt.Find("后台任务 · 1 个运行中")
			return ok && hasText(tt, "初始后台任务 · ")
		})

		clickText(t, tt, "后台任务 · 1 个运行中")
		waitFor(t, tt, func() bool {
			return hasText(tt, "后台任务") && hasText(tt, "1 个运行中")
		})

		openSig := s.composerView.backgroundTasksOpenSignal()
		if !s.composerView.backgroundTasksOpen || !openSig.Peek() {
			t.Fatalf("点击胶囊后浮层应处于打开状态: field=%v sig=%v", s.composerView.backgroundTasksOpen, openSig.Peek())
		}
		if bgMounts != 1 || panelBuilds != 1 {
			t.Fatalf("基线挂载与浮层构建次数异常: mounts=%d panelBuilds=%d", bgMounts, panelBuilds)
		}

		updated := backgroundTasksTestBackgroundAt("m2", "更新后的后台任务", now.Add(-10*time.Second))
		s.mu.Lock()
		s.messages[1] = updated
		s.messagesRev++
		s.mu.Unlock()
		s.publishTimeline()
		s.publishComposerAux()
		s.invalidate()

		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		waitFor(t, tt, func() bool {
			return hasText(tt, "更新后的后台任务 · ")
		})

		if !s.composerView.backgroundTasksOpen || !openSig.Peek() {
			t.Fatalf("仅改胶囊文字后浮层应保持打开: field=%v sig=%v", s.composerView.backgroundTasksOpen, openSig.Peek())
		}
		if !hasText(tt, "后台任务") || !hasText(tt, "1 个运行中") {
			t.Fatalf("仅改胶囊文字后浮层内容应保持可见: %v", tt.Texts())
		}
		if bgMounts != 1 {
			t.Fatalf("仅改胶囊文字不应重挂载胶囊按钮: mounts=%d", bgMounts)
		}
		if panelBuilds != 1 {
			t.Fatalf("仅改胶囊文字不应关闭并重建胶囊浮层: panelBuilds=%d", panelBuilds)
		}

		assertReactiveClean(t, tt, "/composer.go:", "composer_changes_tab.go", "composer_capsules.go")
	})

	t.Run("增删兄弟胶囊不重挂载已打开浮层", func(t *testing.T) {
		testenv.TempHome(t)
		setAppReduceMotion(t, true)

		var pillAMounts, popoverBuilds int
		prevMount := composerCapsuleMountHook
		composerCapsuleMountHook = func(key string) {
			if key == "pill-a" {
				pillAMounts++
			}
		}
		t.Cleanup(func() { composerCapsuleMountHook = prevMount })

		openSig := ui.NewSignal(true)
		makePillA := func(text string) composerCapsule {
			return composerCapsule{
				Key:         "pill-a",
				Label:       "胶囊 A",
				Text:        text,
				PopoverKey:  "pill-a-popover",
				PopoverOpen: openSig,
				PopoverBody: func() {
					popoverBuilds++
					ui.Column().Key("pill-a-popover-body").
						Label("浮层 A").
						Style(style.Width(180), style.Padding(8)).
						Children(func() {
							ui.Text("浮层内容 A").Style(style.FontSize(12))
						})
				},
			}
		}
		pillAText := ui.NewSignal("初始文案")
		showPillB := ui.NewSignal(false)
		capsules := func() []composerCapsule {
			list := []composerCapsule{makePillA(pillAText.Get())}
			if showPillB.Get() {
				list = append(list, composerCapsule{Key: "pill-b", Label: "胶囊 B", Text: "兄弟胶囊"})
			}
			return list
		}

		tt := ui.NewTester(func() {
			ui.Column().Key("test-host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Spacer().Style(style.Grow(1))
				renderComposerCapsuleRowStore(nil, capsules)
			})
		}, 600, 400)
		tt.Frame()

		if pillAMounts != 1 || popoverBuilds != 1 || !hasText(tt, "初始文案") || !hasText(tt, "浮层内容 A") {
			t.Fatalf("初始状态异常: mounts=%d popoverBuilds=%d texts=%v", pillAMounts, popoverBuilds, tt.Texts())
		}

		pillAText.Set("修改后文案")
		showPillB.Set(true)
		tt.Frame()

		if pillAMounts != 1 {
			t.Fatalf("修改文字与新增兄弟胶囊不应重挂载胶囊 A: mounts=%d", pillAMounts)
		}
		if popoverBuilds != 1 || !openSig.Peek() || !hasText(tt, "浮层内容 A") {
			t.Fatalf("修改文字与新增兄弟胶囊不应关闭或重建浮层 A: popoverBuilds=%d open=%v texts=%v", popoverBuilds, openSig.Peek(), tt.Texts())
		}
		if !hasText(tt, "修改后文案") || !hasText(tt, "兄弟胶囊") {
			t.Fatalf("更新后文本未生效: %v", tt.Texts())
		}

		assertReactiveClean(t, tt, "composer_capsules.go")
	})
}
