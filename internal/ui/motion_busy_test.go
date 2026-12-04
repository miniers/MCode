package mcodeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMotionBusyLoops(t *testing.T) {
	plan := &chatState{
		threads:  []Thread{{ID: "thread", IsRunning: true}},
		messages: []Message{todoToolMsg("plan", `{"todos":[{"content":"进行中","status":"in_progress"}]}`)},
	}
	cases := []struct {
		name  string
		label string
		view  func(*ui.Context)
	}{
		{"总管角标", "", func() {
			renderStewardSectionAvatarBusy("steward", "管", ThemeAccent())
		}},
		{"子代理运行状态", "", func() {
			renderRunningGlyph("bee", IconMD, ThemeAccent())
		}},
		{"派发占位", "正在派发", func() {
			renderSwarmDispatchPlaceholder("dispatch", swarmDispatchPlaceholderView{Visible: true, Text: "正在派发"})
		}},
		{"实时胶囊", "实时胶囊", func() {
			renderComposerCapsule(nil, composerCapsule{Key: "live", Label: "实时胶囊", Text: "运行中", Live: true})
		}},
		{"计划进度", "待办进度 0/1", func() {
			renderComposerPlanBar(plan, "thread")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setAppReduceMotion(t, true)
			visible := true
			view := func() {
				ui.Column().Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if visible {
						ui.Column().Key("busy").Label("忙碌图形").Children(func() { tc.view() })
					}
				})
			}
			tester := ui.NewTesterWith(view, 400, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tester.Frame()
			if rect, ok := tester.Find("忙碌图形"); !ok || rect.W <= 0 || rect.H <= 0 {
				t.Fatalf("忙碌图形不可见：%+v，存在=%v", rect, ok)
			}
			if tc.label != "" {
				if _, ok := tester.Find(tc.label); !ok {
					t.Fatalf("找不到忙碌内容 %q", tc.label)
				}
			}
			if tester.FramePending() {
				t.Fatal("减少动效时不应请求后续帧")
			}

			appReduceMotion.Store(false)
			tester.SetPreferences(ui.Preferences{})
			tester.Frame()
			// 正常模式通过 After 定时器低频刷新，不经过 FramePending。
			appReduceMotion.Store(true)
			tester.SetPreferences(ui.Preferences{ReduceMotion: true})
			tester.Frame()
			tester.Advance(2 * time.Second)
			if tester.FramePending() {
				t.Fatal("切换减少动效后仍持续请求帧")
			}
			visible = false
			tester.Frame()
			if _, ok := tester.Find("忙碌图形"); ok {
				t.Fatal("结束后忙碌图形仍可见")
			}
		})
	}
}

func TestMotionBusyMarqueePreferenceChange(t *testing.T) {
	setAppReduceMotion(t, false)
	tester := ui.NewTesterWith(func() {
		ui.Row().Style(ui.Style{Width: 100}).Children(func() {
			renderSidebarScrollingTitle("title", "很长的会话标题很长的会话标题很长的会话标题", true, 0, FontSizeThreadTitle, 0, ThemePrimaryText())
		})
	}, 120, 40, ui.TesterOptions{
		Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	tester.Frame()
	tester.Frame()
	tester.Advance(sidebarMarqueeDelay + 300*time.Millisecond)
	before := cloneImage(tester.Image())
	tester.Advance(200 * time.Millisecond)
	if !bandDiffers(before, tester.Image(), tester.Image().Bounds()) {
		t.Fatal("悬停溢出标题应持续滚动")
	}
	setAppReduceMotion(t, true)
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Frame()
	tester.Advance(2 * time.Second)
	if tester.FramePending() {
		t.Fatal("切换减少动效后跑马灯仍持续请求帧")
	}
	afterReduce := cloneImage(tester.Image())
	tester.Advance(200 * time.Millisecond)
	if bandDiffers(afterReduce, tester.Image(), tester.Image().Bounds()) {
		t.Fatal("切换减少动效后跑马灯不应继续滚动")
	}
}
