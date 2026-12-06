package mcodeui

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// TestUserBubbleFitsNarrowContainer 验证窄容器（如子代理浮窗）中：
// 1. 已展开的长用户消息（含长行内代码）在气泡内换行，气泡与操作栏按钮均不超出容器右边界；
// 2. 短用户消息气泡仍按内容宽度收缩并右对齐。
func TestUserBubbleFitsNarrowContainer(t *testing.T) {
	const containerW float32 = 420

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	padX := timelineColumnPadX(s)
	contentW := containerW - 2*padX

	t.Run("长消息在窄容器内换行且不右溢", func(t *testing.T) {
		longCode := "github.com/egoist/mygo/plugins/terminal/internal/renderer/very_long_unbreakable_identifier_segment_exceeding_narrow_container"
		longPara := strings.Repeat("这是一段用于验证子代理窄容器下长用户消息自动换行的中文段落。", 20)
		longText := strings.Join([]string{
			longPara,
			"请核对下面的长行内代码与连续路径：",
			"`" + longCode + "`",
			"第一行补充说明。",
			"第二行补充说明。",
			"第三行补充说明。",
			"第四行补充说明。",
			"第五行补充说明。",
			"请确认展开后气泡和操作栏都不超出容器右边缘。",
		}, "\n")

		if !shouldCollapseUserText(longText, userCollapseLines, userCollapseRunes) {
			t.Fatalf("测试长消息应满足折叠阈值")
		}

		msg := Message{ID: "u-narrow-long", Role: "user", Text: longText, TurnIndex: 1, IsFinal: true}
		toggleUserMessageExpanded(nil, msg.ID)
		t.Cleanup(func() {
			if isUserMessageExpanded(msg.ID) {
				toggleUserMessageExpanded(nil, msg.ID)
			}
		})

		var container ui.Element
		tt := ui.NewTester(func() {
			container = ui.Column().Style(style.Width(containerW), style.Padding(0, padX)).Children(func() {
				renderUserMessage(s, msg)
			})
		}, 600, 700)

		var textRect ui.Rect
		waitFor(t, tt, func() bool {
			var ok bool
			textRect, ok = tt.Find(longText)
			return ok
		})
		if err := tt.Hover(longText); err != nil {
			t.Fatalf("悬停长消息失败: %v", err)
		}

		containerRect := container.Bounds()
		contentLeft := containerRect.X + padX
		contentRight := containerRect.X + containerRect.W - padX

		bubbleLeft := textRect.X - Space5
		bubbleRight := textRect.X + textRect.W + Space5
		if bubbleLeft < contentLeft-1 || bubbleRight > contentRight+1 {
			t.Fatalf("msg-user-bubble 横向越界: bubble=[%.1f, %.1f], content=[%.1f, %.1f]", bubbleLeft, bubbleRight, contentLeft, contentRight)
		}

		toggleRect, ok := tt.Find(locale.T("tlCollapse"))
		if !ok {
			t.Fatalf("未找到气泡内收起胶囊 %q", locale.T("tlCollapse"))
		}
		if toggleRect.X+toggleRect.W+Space5 > contentRight+1 {
			t.Fatalf("气泡内收起胶囊右边缘 %.1f 超出容器右边缘 %.1f", toggleRect.X+toggleRect.W+Space5, contentRight)
		}

		for _, label := range []string{
			locale.T("commonCopy"),
			locale.T("tlEditAction"),
			locale.T("commonMore"),
		} {
			btnRect, ok := tt.Find(label)
			if !ok {
				t.Fatalf("未找到操作栏按钮 %q", label)
			}
			if btnRect.X < contentLeft-1 || btnRect.X+btnRect.W > contentRight+1 {
				t.Fatalf("操作栏按钮 %q 横向越界: btn=[%.1f, %.1f], content=[%.1f, %.1f]",
					label, btnRect.X, btnRect.X+btnRect.W, contentLeft, contentRight)
			}
		}
	})

	t.Run("短消息按内容收缩并右对齐", func(t *testing.T) {
		shortText := "收到，继续。"
		msg := Message{ID: "u-narrow-short", Role: "user", Text: shortText, TurnIndex: 2, IsFinal: true}

		var container ui.Element
		tt := ui.NewTester(func() {
			container = ui.Column().Style(style.Width(containerW), style.Padding(0, padX)).Children(func() {
				renderUserMessage(s, msg)
			})
		}, 600, 700)

		var textRect ui.Rect
		waitFor(t, tt, func() bool {
			var ok bool
			textRect, ok = tt.Find(shortText)
			return ok
		})

		containerRect := container.Bounds()
		contentRight := containerRect.X + containerRect.W - padX
		bubbleW := textRect.W + 2*Space5
		bubbleRight := textRect.X + textRect.W + Space5

		if bubbleW >= contentW/2 {
			t.Fatalf("短消息气泡宽度应按内容收缩: got %.1f, contentW=%.1f", bubbleW, contentW)
		}
		if math.Abs(float64(bubbleRight-contentRight)) > 1.5 {
			t.Fatalf("短消息气泡应右对齐: bubbleRight=%.1f, contentRight=%.1f", bubbleRight, contentRight)
		}

		for _, label := range []string{
			locale.T("commonCopy"),
			locale.T("tlEditAction"),
			locale.T("commonMore"),
		} {
			btnRect, ok := tt.Find(label)
			if !ok {
				t.Fatalf("未找到操作栏按钮 %q", label)
			}
			if btnRect.X+btnRect.W > contentRight+1 {
				t.Fatalf("短消息操作栏按钮 %q 超出容器右边缘: %.1f > %.1f", label, btnRect.X+btnRect.W, contentRight)
			}
		}
	})
}
