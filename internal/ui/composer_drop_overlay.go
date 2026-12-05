package mcodeui

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// iconQueueGrip 是排队消息行首的六点拖拽手柄（lucide grip-vertical）。
var iconQueueGrip = parseLucideSVG(`<circle cx="9" cy="5" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="9" cy="19" r="1"/><circle cx="15" cy="5" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="15" cy="19" r="1"/>`)

// composerPolishState 存放输入区打磨的视图状态（D-9 拖拽覆盖层、D-14 排队区、附件浮层折叠与切换）。
// 这些状态只与渲染有关，因此用包级 map 按 *chatState 存放，不给 chatState 加字段。
type composerPolishState struct {
	fileDragOver       bool
	fileDragOverSig    *ui.Signal[bool]
	downloadsCollapsed bool
	mcpMenuVisited     bool
	// queueExpanded 按会话记住排队区是否展开。
	queueExpanded map[string]bool
	// queueDropBefore 按被拖拽项记住最近悬停行的落点（插到哪个 ID 之前）。
	queueDropBefore map[string]string
	queueDragging   map[string]bool
}

var (
	composerPolishMu     sync.Mutex
	composerPolishStates = make(map[*chatState]*composerPolishState)
)

// getComposerPolishState 取（必要时创建）会话的输入区视图状态；会话已关闭时顺手清理。
func getComposerPolishState(s *chatState) *composerPolishState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()

	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	if closed {
		delete(composerPolishStates, s)
		return nil
	}
	st := composerPolishStates[s]
	if st == nil {
		st = &composerPolishState{
			fileDragOverSig: ui.NewSignal(false),
			queueExpanded:   make(map[string]bool),
			queueDropBefore: make(map[string]string),
			queueDragging:   make(map[string]bool),
		}
		composerPolishStates[s] = st
	}
	return st
}

// setComposerFileDragOver 记录本帧聊天区是否处于文件拖拽悬停状态。
func setComposerFileDragOver(s *chatState, over bool) {
	st := getComposerPolishState(s)
	if st == nil {
		return
	}
	composerPolishMu.Lock()
	st.fileDragOver = over
	sig := st.fileDragOverSig
	composerPolishMu.Unlock()
	if sig != nil && sig.Peek() != over {
		sig.Set(over)
	}
}

// composerFileDragOver 返回聊天区的文件拖拽悬停状态。
func composerFileDragOver(s *chatState) bool {
	st := getComposerPolishState(s)
	if st == nil {
		return false
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	return st.fileDragOver
}

// downloadsExpandedFor 返回「最近下载」分组是否展开（默认展开）。
func downloadsExpandedFor(s *chatState) bool {
	st := getComposerPolishState(s)
	if st == nil {
		return true
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	return !st.downloadsCollapsed
}

// toggleDownloadsExpanded 切换「最近下载」分组的展开状态。
func toggleDownloadsExpanded(s *chatState) {
	st := getComposerPolishState(s)
	if st == nil {
		return
	}
	composerPolishMu.Lock()
	st.downloadsCollapsed = !st.downloadsCollapsed
	composerPolishMu.Unlock()
	if s != nil {
		s.publishComposerDownloads()
	}
}

// setMCPMenuVisited 记录附件浮层是否曾切入 MCP 二级页，供返回一级页时启用回退过渡。
func setMCPMenuVisited(s *chatState, visited bool) {
	st := getComposerPolishState(s)
	if st == nil {
		return
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	st.mcpMenuVisited = visited
}

// mcpMenuVisited 返回附件浮层本轮是否曾切入 MCP 二级页。
func mcpMenuVisited(s *chatState) bool {
	st := getComposerPolishState(s)
	if st == nil {
		return false
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	return st.mcpMenuVisited
}

// queueExpandedFor 返回指定会话的排队区是否展开（默认折叠）。
func queueExpandedFor(s *chatState, threadID string) bool {
	st := getComposerPolishState(s)
	if st == nil {
		return false
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	return st.queueExpanded[threadID]
}

// toggleQueueExpanded 翻转指定会话的排队区展开状态。
func toggleQueueExpanded(s *chatState, threadID string) {
	st := getComposerPolishState(s)
	if st == nil {
		return
	}
	composerPolishMu.Lock()
	st.queueExpanded[threadID] = !st.queueExpanded[threadID]
	composerPolishMu.Unlock()
	if s != nil {
		s.publishComposerQueueExpand()
	}
}

// setQueueDropBefore 记录拖拽项的落点；beforeID 为空表示清空该拖拽项的记录。
func setQueueDropBefore(s *chatState, draggedID, beforeID string) {
	st := getComposerPolishState(s)
	if st == nil || draggedID == "" {
		return
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	if beforeID == "" {
		delete(st.queueDropBefore, draggedID)
		return
	}
	st.queueDropBefore[draggedID] = beforeID
}

// queueDropBeforeFor 返回拖拽项最近一次悬停给出的落点。
func queueDropBeforeFor(s *chatState, draggedID string) string {
	st := getComposerPolishState(s)
	if st == nil {
		return ""
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	return st.queueDropBefore[draggedID]
}

func setQueueDragging(s *chatState, draggedID string, dragging bool) {
	st := getComposerPolishState(s)
	if st == nil || draggedID == "" {
		return
	}
	composerPolishMu.Lock()
	defer composerPolishMu.Unlock()
	if dragging {
		if !st.queueDragging[draggedID] {
			delete(st.queueDropBefore, draggedID)
		}
		st.queueDragging[draggedID] = true
	} else {
		delete(st.queueDragging, draggedID)
	}
}

// 拖拽覆盖层的几何与配色（D-9）。
const (
	composerDropOverlayInset      float32 = 8
	composerDropOverlayRadius     float32 = 16
	composerDropOverlayBorder     float32 = 2
	composerDropOverlayBorderA    float32 = 0.6
	composerDropOverlayFillA      float32 = 0.035
	composerDropOverlayPillHeight float32 = 32
	// composerQueueThumbIconSize 是排队项占位缩略图里的纸夹图标边长。
	composerQueueThumbIconSize float32 = 11
)

// composerDropRulesText 生成拖放覆盖层的规则提示，上限数字直接由附件大小常量格式化。
func composerDropRulesText() string {
	return locale.T("cmpDropLimitsNote",
		"perFile", formatFileSize(maxAttachmentBytes),
		"total", formatFileSize(maxTotalAttachmentBytes),
	)
}

// renderComposerDropOverlay 在时间线与输入区整块区域上方铺拖拽提示层。
// 覆盖层不接收指针（PassThrough + IgnoreInput），文件拖放由聊天区整体处理；
// mygo 没有虚线描边，这里用 2pt 实线 accent 描边替代。
func renderComposerDropOverlay(s *chatState) {
	st := getComposerPolishState(s)
	if st == nil {
		return
	}
	fadeMotion := motionTransition(ui.Transition{
		Animation:    ui.Animation{Duration: motionFast, Ease: motionEaseStandard},
		Opacity:      true,
		ExitDuration: motionFast,
		ExitEase:     motionEaseStandard,
	}, style.Opacity(0), style.Opacity(0))

	ui.Show(st.fileDragOverSig, func() {
		ui.Column().Key("composer-drop-overlay").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Position(style.Absolute),
					style.Left(composerDropOverlayInset),
					style.Top(composerDropOverlayInset),
					style.Right(composerDropOverlayInset),
					style.Bottom(composerDropOverlayInset),
					style.Radius(composerDropOverlayRadius),
					style.Background(ThemeAccent().Alpha(composerDropOverlayFillA)),
					style.BorderWidth(composerDropOverlayBorder),
					style.BorderColor(ThemeAccent().Alpha(composerDropOverlayBorderA)),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Gap(Space3), fadeMotion,
				)
			})).
			// 整层包括药丸都不接收指针：拖放事件由聊天区整体处理。
			PassThrough(true).
			IgnoreInput(true).
			Children(func() {
				ui.Row().Key("composer-drop-overlay-pill").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Height(composerDropOverlayPillHeight),
							style.Radius(RadiusPill),
							style.Padding(0, Space4),
							style.Gap(Space2),
							style.Align(style.Center),
							style.Background(ThemeSurface()),
							style.BorderWidth(Hairline),
							style.BorderColor(ThemeBorder()),
						)
					})).
					Children(func() {
						ui.Icon(iconPaperclip).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeAccent()))
							}))
						ui.Text(locale.T("cmpDropReleaseToAttach")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
							}))
					})

				ui.Row().Key("composer-drop-overlay-rules").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Padding(Space1, Space3),
							style.Radius(RadiusPill),
							style.Background(ThemeSurface().Alpha(0.85)),
							style.BorderWidth(Hairline),
							style.BorderColor(ThemeHairline()),
						)
					})).
					Children(func() {
						ui.Text(composerDropRulesText()).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
							}))
					})
			})
	})
}

// renderQueueGrip 是排队行首的六点拖拽手柄，只有手柄是拖拽源。
func renderQueueGrip(s *chatState, item QueuedFollowUp, scope string) {
	grip := ui.Row().Key("composer-queue-grip-"+item.ID).
		Style(style.Width(Space4), style.Height(ControlKbd), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
		Tooltip(locale.T("cmpQueueDragReorderTip"))
	SortableSource(grip, scope, item.ID)
	grip.OnDragging(func(dragging bool) {
		setQueueDragging(s, item.ID, dragging)
	})
	grip.Children(func() {
		ui.Icon(iconQueueGrip).
			Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
	})
}

// renderQueueAttachmentThumb 画排队项行首的 20x20 占位缩略图。
// 排队数据里只有附件数量、没有附件字节，因此这里用纸夹占位而不是真实图片。
func renderQueueAttachmentThumb(item QueuedFollowUp) {
	thumb := ui.Row().Key("composer-queue-thumb-"+item.ID).
		Style(style.Width(ControlXS), style.Height(ControlXS), style.Radius(RadiusXS), style.Background(ThemeHover()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Justify(style.Center), style.Align(style.Center)).
		Tooltip(locale.T("cmpAttachmentsCount", "count", item.AttachmentCount))
	thumb.Children(func() {
		ui.Icon(iconPaperclip).
			Style(style.Width(composerQueueThumbIconSize), style.Height(composerQueueThumbIconSize), style.TextColor(ThemeSecondaryText()))
	})
}

// renderQueueDropLine 在目标行上沿画 2pt accent 插入线，提示松手后的落点。
func renderQueueDropLine(itemID string) {
	ui.Box().Key("composer-queue-drop-line-"+itemID).
		Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(-3), style.Height(Space0), style.Radius(RadiusPill), style.Background(ThemeAccent()))
}

// queueCollapsedSummary 返回折叠行里的首条排队消息摘要（12pt 单行）。
func queueCollapsedSummary(items []QueuedFollowUp) string {
	if len(items) == 0 {
		return ""
	}
	text := items[0].Text
	if text == "" {
		if items[0].AttachmentCount > 0 {
			return locale.T("cmpAttachmentsCount", "count", items[0].AttachmentCount)
		}
		return locale.T("cmpQueueEmptyMessage")
	}
	return truncateRunes(text, 24)
}
