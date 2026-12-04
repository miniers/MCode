package mcodeui

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMotionPanelsQuotaBounds(t *testing.T) {
	color := style.Color{R: 1, G: 2, B: 3, A: 255}
	for _, tc := range []struct {
		outer, inner         float64
		wantOuter, wantInner float64
	}{
		{0, 1, 0, 1},
		{-1, 2, 0, 1},
		{2, -1, 1, 0},
	} {
		got := makeQuotaRingSVG(false, tc.outer, tc.inner, true, true, color, color)
		want := makeQuotaRingSVG(false, tc.wantOuter, tc.wantInner, true, true, color, color)
		if got != want {
			t.Fatalf("额度圆环未限制在 0 到 1：%v, %v", tc.outer, tc.inner)
		}
	}
}

func TestMotionPanelsQuotaReducedJump(t *testing.T) {
	setAppReduceMotion(t, true)
	used := ui.NewSignal(float64(0))
	options := ui.TesterOptions{ReduceMotion: true}
	actual := ui.NewTesterWith(func() {
		renderComposerQuotaRing("motion-test", "额度", func() (outer, inner *quotaRingWindow) {
			return &quotaRingWindow{used: used.Get()}, nil
		})
	}, 40, 40, options)
	for _, u := range []float64{0, 100, 0, 100} {
		used.Set(u)
		actual.Frame()
		expected := ui.NewTesterWith(func() {
			color := quotaLevelColor(u)
			ui.Box().Key("expected").Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD)}).Children(func() {
				ui.Image(makeQuotaRingSVG(isDark(), u/100, 0, true, false, color, ThemeSecondaryText())).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD)})
			})
		}, 40, 40, options)
		expected.Frame()
		if !bytes.Equal(actual.Image().Pix, expected.Image().Pix) {
			t.Fatalf("额度 %v%% 未立即显示终值", u)
		}
		if actual.FrameRequested() {
			t.Fatal("减少动效时额度圆环仍请求帧")
		}
	}
}

func TestMotionPanelsReducedFeedback(t *testing.T) {
	setAppReduceMotion(t, true)
	x := ui.NewSignal(float32(0))
	color := ui.NewSignal(style.Color{R: 255, A: 255})
	options := ui.TesterOptions{ReduceMotion: true}
	actual := ui.NewTesterWith(func() {
		ui.Box().Key("item").Style(func() ui.Style {
			return ui.Style{Position: style.Absolute, Left: style.Px(x.Get()), Top: style.Px(0), Width: style.Px(20), Height: style.Px(20), Background: color.Get()}.With(motionFeedback())
		}).Label("item")
	}, 100, 40, options)
	x.Set(50)
	color.Set(style.Color{B: 255, A: 255})
	actual.Frame()
	expected := ui.NewTesterWith(func() {
		ui.Box().Key("item").Style(ui.Style{Position: style.Absolute, Left: style.Px(50), Top: style.Px(0), Width: style.Px(20), Height: style.Px(20), Background: style.Color{B: 255, A: 255}}).Label("item")
	}, 100, 40, options)
	expected.Frame()
	if !bytes.Equal(actual.Image().Pix, expected.Image().Pix) {
		t.Fatal("颜色或位置未立即到达终态")
	}
	if actual.FrameRequested() {
		t.Fatal("减少动效时反馈仍请求帧")
	}
}

func TestMotionPanelsModelPageReduced(t *testing.T) {
	setAppReduceMotion(t, true)
	depth := ui.NewSignal(0)
	selected := ui.NewSignal(float32(0))
	state := &ModelPickerState{}
	var slide *ui.Animated
	tester := ui.NewTesterWith(func() {
		ui.Dynamic(func() {
			d := depth.Get()
			ui.Column().Key("page").Style(modelPickerPageTransitionStyle(state, d)).Children(func() { ui.Text("模型页") })
		})
		slide = modelPickerTabSlide(selected.Get)
	}, 200, 100, ui.TesterOptions{ReduceMotion: true})
	for _, d := range []int{1, 2, 1, 0} {
		depth.Set(d)
		selected.Set(1 - selected.Peek())
		tester.Frame()
		if _, ok := tester.Find("模型页"); !ok || slide.Peek() != selected.Peek() {
			t.Fatalf("模型页或标签未到终态：depth=%d, slide=%v", d, slide.Peek())
		}
		if tester.FrameRequested() {
			t.Fatal("减少动效时模型页仍请求帧")
		}
	}
}

func TestMotionPanelsModelPageRapidReverse(t *testing.T) {
	depth := ui.NewSignal(0)
	selected := ui.NewSignal(float32(0))
	state := &ModelPickerState{}
	var slide *ui.Animated
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			d := depth.Get()
			ui.Column().Key("page").Style(modelPickerPageTransitionStyle(state, d)).Children(func() { ui.Text("模型页") })
		})
		slide = modelPickerTabSlide(selected.Get)
	}, 200, 100)
	depth.Set(1)
	selected.Set(1)
	tester.Frame()
	tester.Advance(DurFast)
	depth.Set(0)
	selected.Set(0)
	tester.Frame()
	tester.Advance(time.Second)
	if _, ok := tester.Find("模型页"); !ok || slide.Peek() < -0.001 || slide.Peek() > 0.001 {
		t.Fatalf("快速返回后模型页或标签未到终态：slide=%v", slide.Peek())
	}
	if tester.FrameRequested() {
		t.Fatal("模型页动效结束后仍请求帧")
	}
}

func TestMotionPanelsSwarmReduced(t *testing.T) {
	setAppReduceMotion(t, true)
	const lead = "motion-panels-test"
	key := lead + "|" + string(teamPanelID)
	defer func() {
		swarmFloatMu.Lock()
		delete(swarmDragPos, key)
		swarmFloatMu.Unlock()
	}()
	layout := panelLayout{paneW: 800, paneH: 600}
	frame := swarmFloatFrame{leadID: lead, scene: swarmScene{
		layout:      layout,
		slots:       map[panelID]panelSlot{teamPanelID: {corner: cornerTopLeading}},
		slotsOnSide: map[panelSide]int{panelSideLeading: 1},
		docks:       newPanelDocks(layout, panelReserve{}),
	}}
	show := ui.NewSignal(true)
	rev := ui.NewSignal(0)
	s := &chatState{}
	tester := ui.NewTesterWith(func() {
		frameMemo := ui.NewMemoFunc(func() swarmFloatFrame {
			rev.Get()
			return frame
		}, func(a, b swarmFloatFrame) bool { return false })
		ui.Column().Key("shell").Style(ui.Style{Width: style.Fill, Height: style.Fill}).Children(func() {
			ui.Show(show, func() {
				renderSwarmPanelCard(s, frameMemo, teamPanelID)
			})
		})
	}, 800, 600, ui.TesterOptions{ReduceMotion: true})
	initial, ok := tester.Find("编排")
	if !ok {
		t.Fatal("浮窗未显示")
	}
	swarmFloatMu.Lock()
	swarmDragPos[key] = panelPoint{x: 100, y: 150}
	swarmFloatMu.Unlock()
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	dragged, ok := tester.Find("编排")
	if !ok || dragged.X == initial.X || dragged.Y == initial.Y {
		t.Fatal("拖动时浮窗未跟随位置")
	}
	swarmFloatMu.Lock()
	delete(swarmDragPos, key)
	swarmFloatMu.Unlock()
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	rest, ok := tester.Find("编排")
	if !ok || rest.X != initial.X || rest.Y != initial.Y {
		t.Fatal("松手后浮窗未立即回到停靠位置")
	}
	show.Set(false)
	tester.Frame()
	tester.Advance(time.Millisecond)
	if _, ok := tester.Find("编排"); ok {
		t.Fatal("关闭后浮窗仍然可见")
	}
	if tester.FrameRequested() {
		t.Fatal("关闭浮窗后仍请求帧")
	}
}
