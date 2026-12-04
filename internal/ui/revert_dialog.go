package mcodeui

import (
	"context"

	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// revertPreviewTimeout 是加载撤销预览的超时时间（测试中可调小）。
var revertPreviewTimeout = 15 * time.Second

const (
	// revertDialogSideMargin 是弹窗卡片左右两侧留白之和（每侧 40）。
	revertDialogSideMargin float32 = 80
	// revertListMinHeight 是文件列表在窗口很矮时保留的最小高度。
	revertListMinHeight float32 = 120
	// revertDialogChromeHeight 是弹窗标题、统计与底部按钮占用的总高度。
	revertDialogChromeHeight float32 = 320
)

// revertDialogState 维护“撤销此轮改动”预览弹窗的状态，按 chatState 附加（同 worktreeUIState）。
type revertDialogState struct {
	mu sync.Mutex

	open      bool
	threadID  string
	turnID    string
	loading   bool
	err       string
	preview   *RevertPreview
	executing bool
	seq       uint64 // 递增序号，丢弃过期的异步结果
}

var (
	revertDialogMu     sync.Mutex
	revertDialogStates = make(map[*chatState]*revertDialogState)
)

// getRevertDialogState 获取或初始化当前 chatState 的撤销预览状态。
func getRevertDialogState(s *chatState) *revertDialogState {
	revertDialogMu.Lock()
	defer revertDialogMu.Unlock()
	st, ok := revertDialogStates[s]
	if !ok {
		st = &revertDialogState{}
		revertDialogStates[s] = st
	}
	return st
}

// openRevertPreview 打开撤销预览弹窗，并异步加载指定轮次的改动预览。
func (s *chatState) openRevertPreview(threadID, turnID string) {
	if s == nil || threadID == "" || turnID == "" {
		return
	}
	st := getRevertDialogState(s)
	st.mu.Lock()
	st.open = true
	st.threadID = threadID
	st.turnID = turnID
	st.loading = true
	st.err = ""
	st.preview = nil
	st.executing = false
	st.seq++
	seq := st.seq
	st.mu.Unlock()
	s.invalidate()

	go func(tid, turn string) {
		ctx, cancel := context.WithTimeout(context.Background(), revertPreviewTimeout)
		defer cancel()
		preview, err := s.client.PreviewRevert(ctx, tid, turn)
		st.mu.Lock()
		if st.seq != seq {
			st.mu.Unlock()
			return
		}
		st.loading = false
		if err != nil {
			st.err = locale.T("miscRevertPreviewErr", "err", err.Error())
		} else {
			st.preview = preview
		}
		st.mu.Unlock()
		s.invalidate()
	}(threadID, turnID)
}

// closeRevertPreview 关闭撤销预览弹窗，并丢弃在途请求的结果。
func (s *chatState) closeRevertPreview() {
	if s == nil {
		return
	}
	st := getRevertDialogState(s)
	st.mu.Lock()
	st.open = false
	st.loading = false
	st.err = ""
	st.preview = nil
	st.executing = false
	st.seq++
	st.mu.Unlock()
	s.invalidate()
}

// confirmRevert 执行撤销：成功后提示并刷新当前会话历史，失败则在弹窗内展示错误。
func (s *chatState) confirmRevert() {
	if s == nil {
		return
	}
	st := getRevertDialogState(s)
	st.mu.Lock()
	if !st.open || st.loading || st.executing || st.preview == nil {
		st.mu.Unlock()
		return
	}
	tid, turnID := st.threadID, st.turnID
	count, _ := revertCounts(st.preview)
	st.executing = true
	st.err = ""
	st.mu.Unlock()
	s.invalidate()

	go func() {
		err := s.client.ExecuteRevert(context.Background(), tid, turnID)
		st.mu.Lock()
		if st.threadID != tid || st.turnID != turnID {
			st.mu.Unlock()
			return
		}
		st.executing = false
		if err != nil {
			st.err = locale.T("miscRevertExecErr", "err", err.Error())
			st.mu.Unlock()
			s.invalidate()
			return
		}
		st.open = false
		st.preview = nil
		st.seq++
		st.mu.Unlock()

		s.setToast(locale.T("miscRevertDoneToast", "count", count))
		s.mu.Lock()
		current := s.selectedThreadID
		s.mu.Unlock()
		if current == tid {
			// 复用会话切换路径重新加载历史消息
			s.selectThread(tid)
		}
		s.gitChanged(tid)
	}()
}

// revertCounts 统计预览中将被还原与被保留的文件数。
func revertCounts(p *RevertPreview) (int, int) {
	if p == nil {
		return 0, 0
	}
	revert, kept := 0, 0
	for _, f := range p.Files {
		if f.IsKept {
			kept++
		} else {
			revert++
		}
	}
	return revert, kept
}

// renderRevertDialog 渲染“撤销此轮改动”预览弹窗，由 renderChat 每帧调用。
func renderRevertDialog(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	st := getRevertDialogState(s)
	st.mu.Lock()
	open := st.open
	loading := st.loading
	errText := st.err
	executing := st.executing
	preview := st.preview
	st.mu.Unlock()
	if !open {
		modalDragReset(modalDragRevert)
		return
	}

	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragRevert, 480, max(440, winH-120), 360, 240, winW, winH)
	modalDragModal(modalDragRevert, &open, func() {
		ui.Column().Key("modal-revert-card").
			Style(ui.Style{Width: style.Px(width), Height: style.Px(
				height), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: Hairline, Radius: RadiusLG, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragRevert, ui.Row().Key("modal-revert-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("miscRevertTitle")).
						Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))

				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case loading:
					ui.Row().Key("modal-revert-loading").
						Style(ui.Style{Gap: Space2, Align: style.Center}).
						Children(func() {
							LoadingIndicator(nil, locale.T("miscRevertPreviewLoading"), IconSM)
						})
				case errText != "":
					ui.Text(errText).
						Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeDanger()})
				case preview == nil || len(preview.Files) == 0:
					ui.Text(locale.T("miscRevertEmpty")).
						Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
				default:
					renderRevertFileList(preview, height)
				}

				renderRevertDialogActions(s, loading, errText, executing, preview)
				modalResizeGrips(modalDragRevert, width, height)
			})
	})
	// DialogBase 已经把遮罩点击与 Esc 写回 open，这里同步清理状态。
	if !open {
		modalDragReset(modalDragRevert)
		s.closeRevertPreview()
	}
}

// renderRevertDialogActions 渲染弹窗底部：加载与错误态只提供关闭入口，其余展示统计与“取消 / 还原”。
func renderRevertDialogActions(s *chatState, loading bool, errText string, executing bool, preview *RevertPreview) {
	ui.Row().Key("modal-revert-actions").
		Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case errText != "":
				ui.Box().Key("modal-revert-actions-spacer").Style(ui.Style{Grow: 1})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Text:    locale.T("commonClose"),
					Variant: ButtonSecondary,
					OnClick: func() {
						s.closeRevertPreview()
					},
				})
			case loading:
				ui.Box().Key("modal-revert-actions-spacer").Style(ui.Style{Grow: 1})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Text:    locale.T("commonCancel"),
					Variant: ButtonSecondary,
					OnClick: func() {
						s.closeRevertPreview()
					},
				})
			default:
				revert, kept := revertCounts(preview)
				ui.Text(locale.T("miscRevertSummary", "revert", revert, "kept", kept)).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Grow: 1})

				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Text:    locale.T("commonCancel"),
					Variant: ButtonSecondary,
					OnClick: func() {
						s.closeRevertPreview()
					},
				})

				confirmText := locale.T("miscRevertConfirm")
				if executing {
					confirmText = locale.T("miscReverting")
				}
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Text:     confirmText,
					Variant:  ButtonPrimary,
					Disabled: revert == 0 || executing,
					OnClick: func() {
						s.confirmRevert()
					},
				})
			}
		})
}

// renderRevertFileList 渲染文件清单：可还原的文件在前，被保留的排在最后。
func renderRevertFileList(preview *RevertPreview, height float32) {
	var revertable, kept []RevertFile
	for _, f := range preview.Files {
		if f.IsKept {
			kept = append(kept, f)
		} else {
			revertable = append(revertable, f)
		}
	}
	ui.ScrollView().Key("modal-revert-scroll").
		Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(

			0)}).
		Children(func() {
			ui.Column().Key("modal-revert-list").
				Style(ui.Style{Width: style.Fill, Gap: Space0}).
				Children(func() {
					for _, f := range append(revertable, kept...) {
						renderRevertFileRow(f)
					}
				})
		})
}

// renderRevertFileRow 渲染单个文件行：路径、增删行数，被保留的文件用次要色标注。
func renderRevertFileRow(f RevertFile) {
	ui.Row().Key("modal-revert-row-" + f.Path).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space1, Space3), Gap: Space3, Align: style.Center}).
		Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(f.Path).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(

					0), MaxLines: 1, Ellipsis: "…"}).Shrink(1)

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f.Additions > 0 {
				ui.Textf("+%d", f.Additions).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeSuccess(), NoShrink: true})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f.Deletions > 0 {
				ui.Textf("-%d", f.Deletions).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeDanger(), NoShrink: true})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f.IsKept {
				ui.Text(locale.T("miscRevertKept")).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), NoShrink: true})
			}
		})
}
