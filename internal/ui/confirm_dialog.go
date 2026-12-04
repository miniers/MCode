package mcodeui

import (
	"fmt"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 统一三态确认弹窗：危险 / 安全 / 提示。
//
// 外观（卡片、标题、正文、明细、按钮行）全部由本组件负责，外壳统一走 modalDragModal
// （内部是 ui.DialogBase）；调用方只填文案与回调，不要再自己搭卡片，否则卡片外会多一圈黑边。

// ConfirmTone 是确认弹窗的语气，决定确认按钮的样式与键盘语义。
type ConfirmTone int

const (
	// ConfirmDanger 危险操作：确认按钮用破坏性样式（红），Enter 确认、Esc 取消。
	ConfirmDanger ConfirmTone = iota
	// ConfirmSafe 安全操作：确认按钮用主色，Enter 确认、Esc 取消。
	ConfirmSafe
	// ConfirmNotice 纯提示：只有一个「知道了」按钮，Enter / Esc 都关闭。
	ConfirmNotice
)

// 确认弹窗宽度三档：短文案 400、长文案 520、超长或带明细 720；窗口太窄时再夹紧。
const (
	confirmDialogWidthShort  float32 = 400
	confirmDialogWidthLong   float32 = 520
	confirmDialogWidthWide   float32 = 720
	confirmDialogLongRunes           = 28
	confirmDialogWideRunes           = 60
	confirmDialogWindowInset float32 = 80
)

// modalDragContextLeave 是「保存这次编辑？」确认框的拖拽 key。
// 其余确认框复用 modal_drag.go 里已有的 modalDrag* 常量，这里不重复定义。
const modalDragContextLeave = "modal-drag-context-leave"

// ConfirmDialog 描述一个确认弹窗。零值 Tone 即 ConfirmDanger。
type ConfirmDialog struct {
	Key    string // 拖拽 key，同时用作元素 key 前缀
	Open   bool
	Tone   ConfirmTone
	Title  string
	Body   string
	Detail []string // 可选的逐条明细（如待清理的 worktree），放在限高的滚动区里

	ConfirmLabel string
	CancelLabel  string
	OnConfirm    func()
	OnCancel     func()

	// 以下字段用于迁移既有弹窗时保留原行为，新写的弹窗通常不用填。
	ConfirmA11y     string // 确认按钮的无障碍名，默认取 ConfirmLabel
	CancelA11y      string // 取消按钮的无障碍名，默认取 CancelLabel
	ExtraLabel      string // 可选的第三个动作（如「放弃」），排在确认与取消之间
	OnExtra         func()
	ConfirmDisabled bool   // 确认按钮禁用（如提交进行中）
	ConfirmTooltip  string // 确认按钮禁用时的说明
	CancelAutoFocus bool   // 默认焦点放在「取消」：不可撤销的 git 操作用它防误按 Enter
	Footer          func() // 明细之后、按钮行之前的自定义内容（错误提示、必须勾选的复选框）
}

// RenderConfirmDialog 渲染确认弹窗；d.Open 为 false 时只复位拖拽偏移。
func RenderConfirmDialog(d ConfirmDialog) {
	c := ui.Current()
	key := d.Key
	if key == "" {
		key = "confirm-dialog"
	}
	if !d.Open {
		modalDragReset(key)
		return
	}

	// 一次渲染只执行一个回调：DialogBase 的 Esc / 点遮罩关闭与本组件 Enter 确认/取消
	// 可能落在同一帧，用 closed 去重，避免同帧触发两次回调。
	closed := false
	run := func(fn func()) {
		if closed || fn == nil {
			return
		}
		closed = true
		fn()
	}
	// 提示态只有「知道了」，Enter / Esc 都等同于按它。
	closeNotice := func() {
		if d.OnConfirm != nil {
			run(d.OnConfirm)
			return
		}
		run(d.OnCancel)
	}

	cancelText := d.CancelLabel
	if cancelText == "" {
		cancelText = locale.T("commonCancel")
	}
	confirmText := d.ConfirmLabel
	if confirmText == "" {
		if d.Tone == ConfirmNotice {
			confirmText = locale.T("miscGotIt")
		} else {
			confirmText = locale.T("commonConfirm")
		}
	}
	confirmVariant := ButtonPrimary
	if d.Tone == ConfirmDanger {
		confirmVariant = ButtonDanger
	}

	width, _ := c.Size()
	runes := utf8.RuneCountInString(d.Title + d.Body)
	panelWidth := confirmDialogWidthShort
	switch {
	case len(d.Detail) > 0 || runes > confirmDialogWideRunes:
		panelWidth = confirmDialogWidthWide
	case runes > confirmDialogLongRunes:
		panelWidth = confirmDialogWidthLong
	}

	open := true
	modalDragModal(key, &open, func() {
		var cancelBtn, extraBtn, confirmBtn ui.Element
		ui.Column().Key("confirm-" + key + "-card").
			Style(ui.Style{Width: s.Px(panelWidth), MaxWidth: s.Px(
				width - confirmDialogWindowInset), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: Hairline, Radius: RadiusLG, Padding: s.Pad(

				Space6), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(key, ui.Row().Key("confirm-"+key+"-title-row").Style(ui.Style{Width: s.Fill}).Children(func() {
					ui.Text(d.Title).
						Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.Body != "" {
					ui.Text(d.Body).
						Style(ui.Style{FontSize: uiFont(TypeBody), LineHeight: 1.45, TextColor: ThemeSecondaryText()})
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(d.Detail) > 0 {
					ui.ScrollView().Key("confirm-" + key + "-detail-scroll").
						Style(ui.Style{Width: s.Fill, MaxHeight: 240}).
						Children(func() {
							ui.Column().Key("confirm-" + key + "-detail").
								Style(ui.Style{Width: s.Fill, Gap: Space2}).
								Children(func() {
									for i, line := range d.Detail {
										itemKey := fmt.Sprintf("confirm-%s-detail-%d", key, i)
										ui.Row().Key(itemKey).Style(ui.Style{Width: s.Fill}).Children(func() {
											ui.Text(line).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
										})
									}
								})
						})
				}
				if d.Footer != nil {
					d.Footer()
				}

				ui.Row().Key("confirm-" + key + "-actions").
					Style(ui.Style{Width: s.Fill, Justify: s.End, Gap: Space3}).
					Children(func() {
						// 提示态没有取消与第三个动作，只有「知道了」。
						if d.Tone != ConfirmNotice {
							// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
							cancelBtn = Button(ButtonOpts{
								Text:    cancelText,
								Label:   d.CancelA11y,
								Variant: ButtonSecondary,
								OnClick: func() { run(d.OnCancel) },
							})
							if d.CancelAutoFocus {
								cancelBtn.AutoFocus()
							}
							if d.ExtraLabel != "" && d.OnExtra != nil {
								extraVariant := ButtonSecondary
								if d.Tone == ConfirmDanger {
									extraVariant = ButtonDanger
								}
								// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
								extraBtn = Button(ButtonOpts{
									Text:    d.ExtraLabel,
									Variant: extraVariant,
									OnClick: func() { run(d.OnExtra) },
								})
							}
						}
						// 默认焦点通常在确认按钮上，让 Enter 直接确认；
						// CancelAutoFocus 为 true 时把焦点放到「取消」上，防止不可撤销操作误按 Enter。
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						confirmBtn = Button(ButtonOpts{
							Text:     confirmText,
							Label:    d.ConfirmA11y,
							Variant:  confirmVariant,
							Disabled: d.ConfirmDisabled,
							Tooltip:  d.ConfirmTooltip,
							OnClick:  func() { run(d.OnConfirm) },
						})
						if !d.CancelAutoFocus || d.Tone == ConfirmNotice {
							confirmBtn.AutoFocus()
						}
					})
			})
		// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
		// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		if c.Shortcut(0, ui.KeyEnter) {
			switch {
			case cancelBtn.Valid() && cancelBtn.Focused():
				run(d.OnCancel)
			case extraBtn.Valid() && extraBtn.Focused():
				run(d.OnExtra)
			case confirmBtn.Valid() && confirmBtn.Focused():
				if d.Tone == ConfirmNotice {
					closeNotice()
				} else if !d.ConfirmDisabled {
					run(d.OnConfirm)
				}
			default:
				if d.Tone == ConfirmNotice {
					closeNotice()
				} else if d.CancelAutoFocus {
					run(d.OnCancel)
				} else if !d.ConfirmDisabled {
					run(d.OnConfirm)
				}
			}
			return
		}
	})

	// Esc 或点遮罩关闭时 DialogBase 只把开关置回 false，这里补上取消回调。
	if !open {
		modalDragReset(key)
		if d.Tone == ConfirmNotice {
			closeNotice()
		} else {
			run(d.OnCancel)
		}
	}
}
