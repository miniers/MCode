package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMiscEnglishMainAndComposer(t *testing.T) {
	useTestLocale(t, "en")

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode", Path: "/tmp/mcode-misc-en"}},
		map[string][]Thread{
			"p1": {{
				ID:          "t1",
				ProjectID:   "p1",
				Title:       "Test chat",
				RuntimeMode: "auto",
				UpdatedAt:   time.Now().Add(-5 * time.Minute),
			}},
		},
	)

	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)

	tt := ui.NewTester(view, 1100, 720)
	waitFor(t, tt, func() bool {
		_, hasSend := tt.Find("Send")
		_, hasPerm := tt.Find("Permissions: Auto")
		return hasText(tt, "Test chat") && hasSend && hasPerm
	})

	wantPlaceholder := "Type a message, Enter to send, Shift+Enter for new line"
	foundPlaceholder := hasText(tt, wantPlaceholder)
	if !foundPlaceholder {
		for _, a := range tt.AccessAll() {
			if a.Placeholder == wantPlaceholder {
				foundPlaceholder = true
				break
			}
		}
	}
	if !foundPlaceholder {
		t.Fatalf("英文主界面缺少输入框占位 %q: texts=%v access=%+v", wantPlaceholder, tt.Texts(), tt.AccessAll())
	}
	if _, ok := tt.Find("Send"); !ok {
		t.Fatalf("英文主界面缺少发送按钮 Send: %v", tt.Texts())
	}
	if _, ok := tt.Find("Permissions: Auto"); !ok {
		t.Fatalf("英文主界面缺少权限按钮 Permissions: Auto: %v", tt.Texts())
	}
	for _, unwanted := range []string{"输入消息", "发送", "权限："} {
		if hasText(tt, unwanted) {
			t.Fatalf("英文主界面不应出现中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

func TestMiscEnglishRevertDialogPlural(t *testing.T) {
	useTestLocale(t, "en")

	cases := []struct {
		name  string
		files []RevertFile
		want  string
	}{
		{
			name: "singular",
			files: []RevertFile{
				{Path: "a.go", IsKept: false},
				{Path: "b.go", IsKept: true},
			},
			want: "Will revert 1 file, keep 1 file",
		},
		{
			name: "plural",
			files: []RevertFile{
				{Path: "a.go", IsKept: false},
				{Path: "b.go", IsKept: false},
				{Path: "c.go", IsKept: true},
				{Path: "d.go", IsKept: true},
				{Path: "e.go", IsKept: true},
			},
			want: "Will revert 2 files, keep 3 files",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			t.Cleanup(s.close)
			preview := &RevertPreview{Files: tc.files}
			tt := ui.NewTester(func() {
				renderRevertDialogActions(s, false, "", false, preview)
			}, 600, 120)

			if !hasText(tt, tc.want) {
				t.Fatalf("英文撤销弹窗缺少复数文案 %q: %v", tc.want, tt.Texts())
			}
			if _, ok := tt.Find("Revert"); !ok {
				t.Fatalf("英文撤销弹窗缺少 Revert 按钮: %v", tt.Texts())
			}
		})
	}
}
