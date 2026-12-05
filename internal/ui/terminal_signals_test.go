package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestTerminalNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	setAppReduceMotion(t, true)
	stubTerminals(t)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	st := getTerminalState(s)
	tab, err := createTerminalTab(s, st, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	st.visible = true

	mounts := 0
	prev := terminalViewMounted
	terminalViewMounted = func(ui.Element) { mounts++ }
	t.Cleanup(func() { terminalViewMounted = prev })
	tt := ui.NewTester(func() { renderTerminalDock(s) }, 800, 600)
	if mounts != 1 {
		t.Fatalf("初次显示终端时挂载 %d 次，期望 1 次", mounts)
	}

	s.invalidate()
	tt.Frame()
	setTerminalDockHeightPreference(s, 300)
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("全局刷新或高度变化后挂载 %d 次，期望 1 次", mounts)
	}

	done := make(chan struct{})
	terminalDone = func(*terminal.Terminal) <-chan struct{} { return done }
	finished := attachTerminalListener(s, "t1", tab, tab.term)
	close(done)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("终端退出回调超时")
	}
	tt.Frame()
	if !hasText(tt, "终端已退出") {
		t.Fatal("后台退出后缺少终端退出提示")
	}
	if mounts != 1 {
		t.Fatalf("终端退出后累计挂载 %d 次，期望 1 次", mounts)
	}
}
