package mcodeui

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLiveDotsRepaintWithoutRebuild(t *testing.T) {
	cases := []struct {
		name   string
		period time.Duration
		view   func(*ui.Context)
	}{
		{"status", statusDotPulsePeriod, func() { StatusDot(nil, StatusRunning, "运行中") }},
		{"capsule", swarmDispatchPulsePeriod, func() {
			renderComposerCapsule(nil, composerCapsule{Key: "live", Label: "实时胶囊", Text: "运行中", Live: true})
		}},
	}
	for _, tc := range cases {
		for _, reduced := range []bool{false, true} {
			name := "animated"
			if reduced {
				name = "reduced"
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				setAppReduceMotion(t, reduced)
				builds := 0
				tt := ui.NewTesterWith(func() {
					builds++
					tc.view()
				}, 400, 100, ui.TesterOptions{
					Preferences: ui.Preferences{ReduceMotion: reduced},
					Now:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				})
				tt.Frame()
				beforeBuilds := builds
				before := append([]byte(nil), tt.Image().Pix...)
				tt.Advance(tc.period / 2)
				same := bytes.Equal(before, tt.Image().Pix)
				if builds != beforeBuilds {
					t.Errorf("视图重建：%d → %d", beforeBuilds, builds)
				}
				if tt.FramePending() {
					t.Error("不应请求组件树的下一帧")
				}
				if same != reduced {
					t.Errorf("图像相同=%v，减少动效=%v", same, reduced)
				}
			})
		}
	}
}
