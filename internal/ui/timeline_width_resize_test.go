package mcodeui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestTimelineRowWidthFollowsWindowResize(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width string
		grows bool
	}{
		{name: "按比例", width: config.ContentWidthFull, grows: true},
		{name: "标准", width: config.ContentWidthStandard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MCODE_DATA", t.TempDir())
			t.Cleanup(waitUIStateWrites)
			setAppReduceMotion(t, true)
			oldText := "旧行 " + strings.TrimSpace(strings.Repeat("内容宽度测试 ", 15))
			newText := "新行 " + strings.TrimSpace(strings.Repeat("内容宽度测试 ", 15))
			messages := []Message{
				{ID: "old", Role: "assistant", Text: oldText, TurnIndex: 1, IsFinal: true},
				{ID: "other", Role: "assistant", Text: "另一条消息", TurnIndex: 2, IsFinal: true},
			}
			fake := NewFakeClient()
			fake.SetMessages("t1", messages)
			state, view := buildRoot(fake, WithInitialThread("t1"))
			t.Cleanup(state.close)
			state.sidebarCollapsed = true
			setChatSettings(state, &SettingsState{cfg: config.Config{Appearance: config.AppearanceConfig{ContentWidth: tc.width, ContentWidthPercent: 100}}})
			t.Cleanup(func() { setChatSettings(state, nil) })
			tt := ui.NewTester(view, 900, 700)
			waitFor(t, tt, func() bool { _, ok := tt.Find(oldText); return ok })
			settleLayoutFrames(tt)
			before, _ := tt.Find(oldText)
			tt.Resize(1400, 700)
			tt.Advance(time.Second)
			settleLayoutFrames(tt)
			after, ok := tt.Find(oldText)
			if !ok {
				t.Fatal("缩放后找不到旧消息")
			}
			if tc.grows && after.W <= before.W {
				t.Fatalf("缩放后旧消息宽度未增加: before=%v after=%v", before.W, after.W)
			}
			if !tc.grows && math.Abs(float64(after.W-before.W)) > 0.1 {
				t.Fatalf("标准档缩放后旧消息宽度改变: before=%v after=%v", before.W, after.W)
			}
			state.onWatchUpdate(ThreadUpdate{ThreadID: "t1", Messages: []Message{{ID: "new", Role: "assistant", Text: newText, TurnIndex: 3, IsFinal: true}}})
			waitFor(t, tt, func() bool { _, ok := tt.Find(newText); return ok })
			settleLayoutFrames(tt)
			oldRect, oldOK := tt.Find(oldText)
			newRect, newOK := tt.Find(newText)
			if !oldOK || !newOK || math.Abs(float64(oldRect.W-newRect.W)) > 0.1 {
				t.Fatalf("新旧消息宽度不一致: old=%+v (%v) new=%+v (%v)", oldRect, oldOK, newRect, newOK)
			}
		})
	}
}
