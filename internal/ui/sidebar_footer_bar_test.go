package mcodeui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/style"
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

func TestSidebarFooterBarDormantChevronSize(t *testing.T) {
	for _, tc := range []struct {
		name string
		open bool
		icon string
	}{
		{"closed", false, "thread-dormant-chevron-right-p1"},
		{"open", true, "thread-dormant-chevron-down-p1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				renderSidebarFooterBar(&chatState{}, sidebarMetrics{}, "p1", func() bool { return false }, func() bool { return false }, func() int { return 0 }, func() bool { return true }, func() int { return 2 }, func() bool { return tc.open }, nil)
			}, 480, 120)
			defer tt.Close()

			bounds, ok := tt.Find(tc.icon)
			if !ok {
				t.Fatal("未找到休眠箭头")
			}
			if math.Abs(float64(bounds.W-sidebarTinyIconSize)) > 0.01 || math.Abs(float64(bounds.H-sidebarTinyIconSize)) > 0.01 {
				t.Fatalf("休眠箭头尺寸错误: %+v，期望宽高 %v", bounds, sidebarTinyIconSize)
			}
			assertReactiveClean(t, tt, "sidebar")
		})
	}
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

func TestSidebarFooterBarFitsParentWidth(t *testing.T) {
	var footer ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Key("sidebar-footer-parent").Style(style.Width(260)).Children(func() {
			footer = renderSidebarFooterBar(&chatState{}, sidebarMetrics{}, "p1", func() bool { return true }, func() bool { return true }, func() int { return 7 }, func() bool { return true }, func() int { return 2 }, func() bool { return false }, nil)
		})
	}, 300, 120)
	defer tt.Close()

	footerBounds := footer.LayoutBounds()
	if right := footerBounds.X + footerBounds.W; right > 260-ListInset+0.5 {
		t.Fatalf("底栏超出父容器内边界: right=%.1f max=%.1f bounds=%+v", right, float32(260)-ListInset, footerBounds)
	}

	var dormant ui.AccessInfo
	foundDormant := false
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == "展开已休眠会话，共 2 条" {
			dormant = node
			foundDormant = true
			break
		}
	}
	if !foundDormant {
		t.Fatal("未找到休眠按钮")
	}
	parentRight := float32(260)
	maxRight := parentRight - ListInset
	if right := dormant.Bounds.X + dormant.Bounds.W; right > maxRight+0.5 {
		t.Fatalf("休眠按钮超出父容器内边界: right=%.1f max=%.1f bounds=%+v", right, maxRight, dormant.Bounds)
	}

	label, okLabel := tt.Find("加载更多")
	count, okCount := tt.Find("+7")
	if !okLabel || !okCount {
		t.Fatal("未找到加载更多文案或数量")
	}
	gap := count.X - (label.X + label.W)
	if gap < Space1-0.5 {
		t.Fatalf("加载更多数量与文案间距不足: gap=%.1f min=%.1f", gap, Space1)
	}
	assertReactiveClean(t, tt, "sidebar")
}
