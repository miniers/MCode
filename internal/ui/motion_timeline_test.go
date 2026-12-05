package mcodeui

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

func TestMotionTimelineMessageEnter(t *testing.T) {
	setAppReduceMotion(t, true)
	options := ui.TesterOptions{ReduceMotion: true}
	view := func(animate bool) func() {
		return func() {
			row := ui.Box().Key("message").Style(style.Width(40), style.Height(20), style.Background(style.Color{R: 255, A: 255})).Label("message")
			animateMessageEnter(row, "new", animate)
		}
	}
	actual := ui.NewTesterWith(view(true), 100, 60, options)
	expected := ui.NewTesterWith(view(false), 100, 60, options)
	actual.Frame()
	expected.Frame()
	if !bytes.Equal(actual.Image().Pix, expected.Image().Pix) {
		t.Fatal("减少动效时新消息未立即完全显示")
	}
	if actual.FrameRequested() {
		t.Fatal("减少动效时消息入场仍请求帧")
	}

	storeReduceMotion(false)
	normal := ui.NewTester(view(true), 100, 60)
	normal.Advance(DurBase / 2)
	if !normal.FrameRequested() {
		t.Fatal("正常模式下消息应正在入场")
	}
	normal.Advance(DurBase)
	if normal.FrameRequested() {
		t.Fatal("消息入场结束后仍请求帧")
	}
}

func TestMotionTimelineSkeletonAndShimmer(t *testing.T) {
	options := ui.TesterOptions{ReduceMotion: true}
	t.Run("skeleton", func(t *testing.T) {
		setAppReduceMotion(t, true)
		view := func() {
			ui.Column().Style(style.Width(style.Fill)).Children(renderTimelineSkeleton)
		}
		tester := ui.NewTesterWith(view, 200, 100, options)
		tester.Frame()
		if _, scheduled := tester.NextTimer(); scheduled || tester.FrameRequested() {
			t.Fatal("减少动效时骨架屏仍请求帧")
		}
		storeReduceMotion(false)
		normal := ui.NewTester(view, 200, 100)
		normal.Advance(50 * time.Millisecond)
		if _, scheduled := normal.NextTimer(); !scheduled {
			t.Fatal("正常模式下骨架屏应持续呼吸")
		}
		storeReduceMotion(true)
		normal.Frame()
		normal.Advance(50 * time.Millisecond)
		if _, scheduled := normal.NextTimer(); scheduled || normal.FrameRequested() {
			t.Fatal("切换减少动效后骨架屏仍持续请求帧")
		}
	})
	t.Run("shimmer", func(t *testing.T) {
		setAppReduceMotion(t, true)
		view := func() {
			ui.Dynamic(func() {
				renderShimmerTitle("shimmer", "扫光", true, func() ui.Element {
					return ui.Text("标题")
				})
			})
		}
		tester := ui.NewTesterWith(view, 200, 100, options)
		tester.Frame()
		if _, ok := tester.Find("扫光"); ok || tester.FrameRequested() {
			t.Fatal("减少动效时扫光仍存在或请求帧")
		}
		storeReduceMotion(false)
		normal := ui.NewTester(view, 200, 100)
		normal.Frame()
		normal.Advance(50 * time.Millisecond)
		_, scheduled := normal.NextTimer()
		if _, ok := normal.Find("扫光"); !ok || !scheduled || normal.FrameRequested() {
			t.Fatal("正常模式下扫光应运行")
		}
		storeReduceMotion(true)
		normal.Frame()
		normal.Advance(50 * time.Millisecond)
		_, scheduled = normal.NextTimer()
		if _, ok := normal.Find("扫光"); ok || scheduled || normal.FrameRequested() {
			t.Fatal("切换减少动效后扫光仍存在或持续请求帧")
		}
	})
}

func TestMotionTimelineSkeletonDisappears(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	s.timelineLoadingThread = "motion-skeleton"
	tester := ui.NewTesterWith(func() {
		ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderTimelineSkeletonLayer(s, "motion-skeleton", false)
		})
	}, 300, 200, ui.TesterOptions{ReduceMotion: true})
	tester.Frame()
	before := append([]byte(nil), tester.Image().Pix...)
	s.timelineLoadingThread = ""
	s.publishTimeline()
	tester.Frame()
	if bytes.Equal(before, tester.Image().Pix) {
		t.Fatal("历史加载完成后骨架屏未消失")
	}
	if tester.FrameRequested() {
		t.Fatal("骨架屏消失后仍请求帧")
	}
}

func TestMotionTimelineSkeletonLoadError(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	s.timelineLoadingThread = "motion-skeleton"
	s.timelineLoadErrors = map[string]string{"motion-skeleton": "加载失败"}
	view := func() {
		ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderTimelineSkeletonLayer(s, "motion-skeleton", false)
		})
	}
	empty := func() { ui.Column().Key("host").Style(style.Width(style.Fill), style.Height(style.Fill)) }
	options := ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}}
	tester := ui.NewTesterWith(view, 300, 200, options)
	baseline := ui.NewTesterWith(empty, 300, 200, options)
	tester.Frame()
	baseline.Frame()
	if !bytes.Equal(tester.Image().Pix, baseline.Image().Pix) || tester.FrameRequested() {
		t.Fatal("历史加载出错时不应显示骨架或请求帧")
	}
}

func TestMotionTimelineReducedDock(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, true)
	var s *chatState
	tester := ui.NewTesterWith(Root(NewFakeClient(), func(cs *chatState) { s = cs }), 1000, 700,
		ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(s.close)
	waitChatReady(t, tester)
	if err := tester.Click("测试会话1"); err != nil {
		t.Fatalf("打开会话失败：%v", err)
	}
	waitForThreadReady(t, tester, s)
	waitFor(t, tester, func() bool { return hasText(tester, "构建") })
	setTestThreadMessages(s, testDockMessages())
	tester.Frame()
	dockedY, ok := composerToggleY(tester)
	if !ok {
		t.Fatal("找不到停靠输入框")
	}
	setTestThreadMessages(s, nil)
	tester.Frame()
	if y, ok := composerToggleY(tester); !ok || y >= dockedY-1 {
		t.Fatalf("空会话的输入框应在停靠位上方：实际 %.1f，停靠位 %.1f，存在=%v", y, dockedY, ok)
	}
	s.mu.Lock()
	s.armComposerDockPromote("t1")
	s.mu.Unlock()
	s.publishComposerInput()
	tester.Frame()
	if y, ok := composerToggleY(tester); !ok || y < dockedY-1 || y > dockedY+1 {
		t.Fatalf("减少动效时输入框未立即停靠：实际 %.1f，期望 %.1f，存在=%v", y, dockedY, ok)
	}
}
