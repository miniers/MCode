package mcodeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestWatchChangeSkipsMountRun(t *testing.T) {
	calls := 0
	var lastVal, lastPrev bool
	var sig *ui.Signal[bool]

	tt := ui.NewTesterWith(func() {
		sig = ui.NewSignal(true)
		watchChange(sig.Get, func(v, prev bool) {
			calls++
			lastVal = v
			lastPrev = prev
		})
		ui.ButtonBase().Key("watch-change-toggle").
			Label("Toggle").
			Style(ui.Style{Width: s.Px(80), Height: s.Px(30)}).
			OnClick(func() {
				sig.Set(false)
			})
	}, 400, 200, ui.TesterOptions{ReduceMotion: true})

	tt.Frame()
	if calls != 0 {
		t.Fatalf("挂载阶段不应触发 watchChange，got %d", calls)
	}
	if err := tt.Click("Toggle"); err != nil {
		t.Fatalf("点击按钮失败: %v", err)
	}
	tt.Frame()
	if calls != 1 {
		t.Fatalf("Set(false) 后应触发 1 次 watchChange，got %d", calls)
	}
	if lastVal || !lastPrev {
		t.Fatalf("回调参数不符: got (v=%v, prev=%v), want (false, true)", lastVal, lastPrev)
	}
}

func TestUpdateCapsuleOpenDoesNotRebuildLoop(t *testing.T) {
	setAppReduceMotion(t, false)
	_, chat, _ := newUpdateConfirmFixture(t)
	fs := getSidebarFooterState(chat)
	fs.updateOpen.Set(true)

	tt := ui.NewTesterWith(func() {
		ui.Column().Key("update-capsule-loop-root").Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
			ui.Spacer()
			renderSidebarBottomBar(chat)
		})
		renderSidebarModals(chat)
	}, 900, 700, ui.TesterOptions{})

	waitFor(t, tt, func() bool {
		return hasText(tt, "更新并重启")
	})
	if _, ok := chat.attentionClient(); ok {
		st := getAttentionInboxState(chat)
		waitFor(t, tt, func() bool {
			st.mu.Lock()
			done := !st.loading && !st.fetchedAt.IsZero()
			st.mu.Unlock()
			return done
		})
	} else {
		waitFor(t, tt, func() bool {
			sidebarFooterMu.Lock()
			done := !fs.kanbanLoading && !fs.kanbanFetchedAt.IsZero()
			sidebarFooterMu.Unlock()
			return done
		})
	}

	tt.Advance(time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("Advance(time.Second) 后仍请求下一帧")
	}
	made0 := tt.Stats().Made
	tt.Frame()
	made1 := tt.Stats().Made
	tt.Frame()
	made2 := tt.Stats().Made
	if made1 != made0 || made2 != made0 {
		t.Fatalf("静止帧不应继续重建节点: Made=%d -> %d -> %d", made0, made1, made2)
	}
}
