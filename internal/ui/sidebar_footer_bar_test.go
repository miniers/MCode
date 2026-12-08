package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSidebarFooterBarPaginationOnly(t *testing.T) {
	tt := ui.NewTester(func() {
		renderSidebarFooterBar(&chatState{}, sidebarMetrics{}, "p1", func() bool { return true }, func() bool { return false }, func() int { return 7 }, func() bool { return false }, func() int { return 0 }, func() bool { return false }, nil)
	}, 480, 120)
	defer tt.Close()

	if !hasText(tt, "加载更多") || !hasText(tt, "+7") {
		t.Fatal("分页底栏应显示加载更多和剩余条数")
	}
	if hasText(tt, "休眠") || hasText(tt, "已休眠会话") {
		t.Fatal("没有休眠会话时不应显示休眠开关")
	}
	assertReactiveClean(t, tt, "sidebar")
}

func TestSidebarFooterBarDormantOnlyUsesFullLabel(t *testing.T) {
	open := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		renderSidebarFooterBar(&chatState{}, sidebarMetrics{}, "p1", func() bool { return false }, func() bool { return false }, func() int { return 0 }, func() bool { return true }, func() int { return 2 }, open.Get, func() { open.Set(!open.Peek()) })
	}, 480, 120)
	defer tt.Close()

	if !hasText(tt, "已休眠会话") || !hasText(tt, "2") {
		t.Fatal("仅有休眠会话时应显示完整文案和条数")
	}
	assertReactiveClean(t, tt, "sidebar")
}

func TestSidebarFooterBarPaginationAndDormantToggle(t *testing.T) {
	open := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		renderSidebarFooterBar(&chatState{}, sidebarMetrics{}, "p1", func() bool { return true }, func() bool { return true }, func() int { return 7 }, func() bool { return true }, func() int { return 2 }, open.Get, func() { open.Set(!open.Peek()) })
		motionUnfoldBody("dormant-body", open.Get, func() {
			ui.Text("休眠会话行")
		})
	}, 480, 160)
	defer tt.Close()

	if !hasText(tt, "加载更多") || !hasText(tt, "+7") || !hasText(tt, "收起") || !hasText(tt, "休眠") {
		t.Fatal("分页与休眠同时存在时应显示底栏左右两组按钮")
	}
	if hasText(tt, "休眠会话行") {
		t.Fatal("休眠开关关闭时不应显示休眠会话行")
	}
	if err := tt.Click("展开已休眠会话，共 2 条"); err != nil {
		t.Fatalf("点击休眠开关失败: %v", err)
	}
	if !hasText(tt, "休眠会话行") {
		t.Fatal("展开休眠开关后应显示休眠会话行")
	}
	assertReactiveClean(t, tt, "sidebar")
}
