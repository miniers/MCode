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
	revision  uint64
	signal    *ui.Signal[uint64]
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

func revertDialogSignal(st *revertDialogState) *ui.Signal[uint64] {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.signal == nil {
		st.signal = ui.NewSignal(st.revision)
	}
	return st.signal
}

func publishRevertDialog(s *chatState, st *revertDialogState) {
	if s == nil || st == nil {
		return
	}
	st.mu.Lock()
	st.revision++
	revision, sig := st.revision, st.signal
	st.mu.Unlock()
	if sig == nil {
		return
	}
	postFileManagerUI(s, nil, func() { sig.Set(revision) })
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
	publishRevertDialog(s, st)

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
		publishRevertDialog(s, st)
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
	publishRevertDialog(s, st)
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
	publishRevertDialog(s, st)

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
			publishRevertDialog(s, st)
			return
		}
		st.open = false
		st.preview = nil
		st.seq++
		st.mu.Unlock()
		publishRevertDialog(s, st)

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
	s.bindUIContext(c)
	st := getRevertDialogState(s)
	st.mu.Lock()
	initOpen := st.open
	st.mu.Unlock()
	openSig := ui.NewSignal(initOpen)
	ui.Watch(openSig.Get, func(v, prev bool) {
		if !v && prev {
			modalDragReset(modalDragRevert)
			s.closeRevertPreview()
		}
	})
	stSig := revertDialogSignal(st)
	ui.Watch(func() bool {
		stSig.Get()
		st.mu.Lock()
		open := st.open
		st.mu.Unlock()
		return open
	}, func(open, _ bool) {
		if !open {
			modalDragReset(modalDragRevert)
		}
		if openSig.Peek() != open {
			openSig.Set(open)
		}
	})

	winSize := c.Size()
	modalDragModal(modalDragRevert, openSig, func() {
		ui.Dynamic(func() {
			stSig.Get()
			st.mu.Lock()
			loading := st.loading
			errText := st.err
			executing := st.executing
			preview := st.preview
			st.mu.Unlock()
			sz := winSize.Get()
			winW, winH := sz.Width, sz.Height
			width, height := modalResizeSize(modalDragRevert, 480, max(440, winH-120), 360, 240, winW, winH)
			ui.Column().Key("modal-revert-card").
				Style(style.Width(width), style.Height(height), style.Background(style.Palette.Surface), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline), style.Radius(RadiusLG), style.Padding(Space5), style.Gap(Space4)).
				Children(func() {
					// 标题行同时是弹窗的拖拽把手。
					modalDragHandle(modalDragRevert, ui.Row().Key("modal-revert-title-row").Style(style.Width(style.Fill)).Children(func() {
						ui.Text(locale.T("miscRevertTitle")).
							Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
					}))

					switch {
					case loading:
						ui.Row().Key("modal-revert-loading").
							Style(style.Gap(Space2), style.Align(style.Center)).
							Children(func() {
								LoadingIndicator(nil, locale.T("miscRevertPreviewLoading"), IconSM)
							})
					case errText != "":
						ui.Text(errText).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
					case preview == nil || len(preview.Files) == 0:
						ui.Text(locale.T("miscRevertEmpty")).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(ThemeSecondaryText))
					default:
						renderRevertFileList(preview, height)
					}

					renderRevertDialogActions(s, loading, errText, executing, preview)
					modalResizeGrips(modalDragRevert, width, height)
				})
		})
	})
}

// renderRevertDialogActions 渲染弹窗底部：加载与错误态只提供关闭入口，其余展示统计与“取消 / 还原”。
func renderRevertDialogActions(s *chatState, loading bool, errText string, executing bool, preview *RevertPreview) {
	ui.Row().Key("modal-revert-actions").
		Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
		Children(func() {
			switch {
			case errText != "":
				ui.Box().Key("modal-revert-actions-spacer").Style(style.Grow(1))
				Button(ButtonOpts{
					Text:    locale.T("commonClose"),
					Variant: ButtonSecondary,
					OnClick: func() {
						s.closeRevertPreview()
					},
				})
			case loading:
				ui.Box().Key("modal-revert-actions-spacer").Style(style.Grow(1))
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
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeSecondaryText), style.Grow(1))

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
				Button(ButtonOpts{
					Text:     confirmText,
					Variant:  ButtonPrimary,
					Disabled: func() bool { return revert == 0 || executing },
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
		Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
		Children(func() {
			ui.Column().Key("modal-revert-list").
				Style(style.Width(style.Fill), style.Gap(Space0)).
				Children(func() {
					for _, f := range append(revertable, kept...) {
						renderRevertFileRow(f)
					}
				})
		})
}

// renderRevertFileRow 渲染单个文件行：路径、增删行数，被保留的文件用次要色标注。
func renderRevertFileRow(f RevertFile) {
	ui.Row().Key("modal-revert-row-"+f.Path).
		Style(style.Width(style.Fill), style.Padding(Space1, Space3), style.Gap(Space3), style.Align(style.Center)).
		Children(func() {
			ui.Text(f.Path).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

			if f.Additions > 0 {
				ui.Textf("+%d", f.Additions).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Success), style.NoShrink(true))
			}
			if f.Deletions > 0 {
				ui.Textf("-%d", f.Deletions).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Danger), style.NoShrink(true))
			}
			if f.IsKept {
				ui.Text(locale.T("miscRevertKept")).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeSecondaryText), style.NoShrink(true))
			}
		})
}
