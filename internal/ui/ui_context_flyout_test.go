package mcodeui

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestUIContextFallsBackAfterFlyoutCloses(t *testing.T) {
	var mainCtx, flyoutCtx, otherCtx *ui.Context
	ui.NewTester(func() { mainCtx = ui.Current() }, 10, 10)
	ui.NewTester(func() { flyoutCtx = ui.Current() }, 10, 10)
	ui.NewTester(func() { otherCtx = ui.Current() }, 10, 10)
	if mainCtx == nil || flyoutCtx == nil || otherCtx == nil {
		t.Fatalf("测试上下文未就绪: main=%v flyout=%v other=%v", mainCtx, flyoutCtx, otherCtx)
	}

	k := appFlyoutPopoverKey{host: mainCtx, key: "test-bind-ui-context-flyout"}
	appFlyoutPopoverMu.Lock()
	appFlyoutPopovers[k] = &appFlyoutPopoverEntry{
		appFlyout: appFlyout{
			window: new(mygo.Window),
			host:   flyoutCtx,
		},
	}
	appFlyoutPopoverMu.Unlock()
	t.Cleanup(func() {
		appFlyoutPopoverMu.Lock()
		delete(appFlyoutPopovers, k)
		appFlyoutPopoverMu.Unlock()
	})

	s := &chatState{}
	s.bindUIContext(mainCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("绑定主上下文后读取到 %v，期望 %v", got, mainCtx)
	}

	s.bindUIContext(flyoutCtx)
	if got := s.uiContext(); got != flyoutCtx {
		t.Fatalf("绑定浮层上下文后读取到 %v，期望 %v", got, flyoutCtx)
	}

	appFlyoutPopoverMu.Lock()
	delete(appFlyoutPopovers, k)
	appFlyoutPopoverMu.Unlock()

	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("浮层关闭后读取到 %v，期望退回 %v", got, mainCtx)
	}

	s.bindUIContext(otherCtx)
	if got := s.uiContext(); got != otherCtx {
		t.Fatalf("绑定普通上下文后读取到 %v，期望更新为 %v", got, otherCtx)
	}
}
