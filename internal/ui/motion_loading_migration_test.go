package mcodeui

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMotionLoadingMigrationReduced(t *testing.T) {
	setAppReduceMotion(t, true)
	cases := []struct {
		name  string
		label string
		view  func(bool)
	}{
		{"文件预览", "正在读取文件…", func(loading bool) {
			renderFileManagerFileBody(nil, fileManagerTabSnapshot{fileLoading: loading}, "test-")
		}},
		{"PR 列表", "正在读取 PR 列表…", func(loading bool) {
			renderGitPRListPane(nil, nil, 0, loading, "", 200)
		}},
		{"PR 详情", "正在读取 PR 详情…", func(loading bool) {
			renderGitPRDetailPane(nil, nil, 1, loading, "", 200)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loading := ui.NewSignal(true)
			tester := ui.NewTesterWith(func() {
				ui.Dynamic(func() { tc.view(loading.Get()) })
			}, 500, 300, ui.TesterOptions{ReduceMotion: true})
			tester.Frame()
			if _, ok := tester.Find(tc.label); !ok {
				t.Fatalf("找不到加载状态 %q", tc.label)
			}
			if tester.FrameRequested() {
				t.Fatal("减少动效时加载状态仍请求后续帧")
			}
			loading.Set(false)
			tester.Frame()
			if _, ok := tester.Find(tc.label); ok {
				t.Fatalf("加载结束后仍显示 %q", tc.label)
			}
		})
	}
}

func TestSettingsSearchFocusReduced(t *testing.T) {
	setAppReduceMotion(t, true)
	old := settingsRowFocus
	t.Cleanup(func() { settingsRowFocus = old })
	settingsRowFocus.jumpID = "target"
	settingsRowFocus.highlightID = "target"
	settingsRowFocus.dynamicJump = false
	jumps := 0
	settingsRowFocus.onJump = func(string) { jumps++ }
	options := ui.TesterOptions{ReduceMotion: true}
	actual := ui.NewTesterWith(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			row := ui.Row().Key("target").Style(s.Width(s.Fill), s.Height(ControlMD), s.Background(ThemeSelected))
			applySettingsRowFocus(row, "target").Children(func() { ui.Text("目标") })
		})
	}, 300, 100, options)
	expected := ui.NewTesterWith(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			accent := ui.Untrack(ThemeAccent)
			ui.Row().Key("target").Style(s.Width(s.Fill), s.Height(ControlMD), s.Background(ThemeSelected)).
				DrawOver(func(p *ui.Painter, r ui.Rect) {
					p.Border(r, accent.Alpha(settingsSearchPulseMaxAlpha), settingsSearchPulseBorder, settingsSearchPulseRadius)
				}).Children(func() { ui.Text("目标") })
		})
	}, 300, 100, options)
	actual.Frame()
	expected.Frame()
	if jumps != 1 || settingsRowFocus.jumpID != "" {
		t.Fatalf("跳转未完成：次数=%d，目标=%q", jumps, settingsRowFocus.jumpID)
	}
	if !bytes.Equal(actual.Image().Pix, expected.Image().Pix) {
		t.Fatal("减少动效时搜索高亮未显示静态描边或改变了选中底色")
	}
	if actual.FrameRequested() {
		t.Fatal("减少动效时搜索高亮仍请求后续帧")
	}
}
