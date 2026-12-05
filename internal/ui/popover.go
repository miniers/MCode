package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// popoverCardShadow 给弹出层卡片补上统一的外阴影（ElevPopover，深浅主题的透明度由 elevationShadows 处理）。
// 阴影写进元素的底座样式，所以要先于该元素自己的 .Style 调用：.Style 在底座之上合并，
// 而 BaseStyle 会重置此前设置的 Style。
func popoverCardShadow(card ui.Element) ui.Element {
	return card.BaseStyle(elevationShadowAttr(ElevPopover))
}

// popoverRiseOffset 返回浮层出现时该移开的距离（DIP）：向下展开（Below*）时从下往上抬，
// 向上展开（Above*）时从上往下落。面板的实际落点由框架在空间不够时翻转，
// 而 Enter 样式在构建时就要定下来，所以方向只跟着调用方要求的落点走。
func popoverRiseOffset(align PopoverAlign) float32 {
	if align == AboveStart || align == AboveEnd {
		return -motionRiseOffset
	}
	return motionRiseOffset
}

// appPopover 是 ui.Popover 的去外层样式版本：面板自身不做 Padding/Background/
// Border/Shadow，由 fn 内容中的那一层卡片承担全部外观，避免出现“黑框套卡片”。
// 调用方只需传入锚点元素与 open 信号；点外部、按 Esc 由框架写回 open=false，
// onDismiss（可为 nil）在 open 由开变关时调用（包括调用方自己关闭）。
// 面板内容只在 open 为 true 时挂载，关闭时销毁。
//
// 按钮自己的 OnClick 里切换开合状态请调用 togglePopoverOpen(open)。
func appPopover(anchor ui.Element, open *ui.Signal[bool], onDismiss func(), fn func()) {
	anchoredPopover(anchor, anchoredPopoverProps{Open: open, OnDismiss: onDismiss}, func(panel ui.Element) {
		holdPopoverShortcuts(panel)
		panel.Style(s.FontFeatures("tnum"))
		fn()
	})
}

// appPopoverAbove 是 appPopover 的向上展开版本：面板的左下角贴在锚点左上角，
// 用于输入框上方的胶囊，避免浮层遮住输入框；空间不够时由框架翻转或夹紧位置。
// 除落点外与 appPopover 完全一致，外观仍由 fn 内容中的卡片承担。
func appPopoverAbove(anchor ui.Element, open *ui.Signal[bool], onDismiss func(), fn func()) {
	anchoredPopover(anchor, anchoredPopoverProps{Open: open, Align: AboveStart, OnDismiss: onDismiss}, func(panel ui.Element) {
		holdPopoverShortcuts(panel)
		panel.Style(s.FontFeatures("tnum"))
		fn()
	})
}

// anchoredMenu 在 Overlay 里渲染锚定在 trigger 下方的菜单面板：与触发按钮左对齐，
// 宽度限定在 [minWidth, maxWidth] 之间，高度不超过 maxHeight（超出部分由调用方的
// Scroll 内部滚动），纵向放不下时由框架翻到按钮上方，并夹在窗口可视区域内。
//
// 面板就是 PopoverBase 的面板本身：尺寸约束与锚点直接作用在可见卡片的容器上，
// 点外部或 Esc 关闭时写回 open 并调用 onDismiss（可为 nil）。
func anchoredMenu(key string, trigger ui.Element, open *ui.Signal[bool], onDismiss func(), minWidth, maxWidth, maxHeight float32, children func()) {
	anchoredPopover(trigger, anchoredPopoverProps{Key: key, Open: open, MinWidth: minWidth, MaxWidth: maxWidth, MaxHeight: maxHeight, OnDismiss: onDismiss}, func(panel ui.Element) {
		holdPopoverShortcuts(panel)
		panel.Style(s.FontFeatures("tnum")).Label(key).FocusGroup(ui.Vertical)
		children()
	})
}

func holdPopoverShortcuts(panel ui.Element) {
	for _, binding := range effectiveShortcutBindings() {
		switch binding.id {
		case "toggle-sidebar", "command-palette", "find-in-thread":
		default:
			if !binding.registered {
				continue
			}
		}
		if binding.key == ui.KeyEscape && binding.mods == 0 {
			continue
		}
		panel.OverlayShortcut(binding.mods, binding.key, func() {})
	}
}

// popoverCard 给直接由菜单项拼成的弹出层内容套上唯一的一层卡片外观
// （圆角、表面底色、边框与阴影），取代原先 ui.Popover 面板自带的样式。
// 外观写进元素的底座样式：调用方在它之后链式 .Style(...) 会合并其上，
// 但在它之前给元素设的 Style 会被重置，所以尺寸等样式要写在 popoverCard 之后。
func popoverCard(column ui.Element) ui.Element {
	return popoverCardStyle(column)
}
