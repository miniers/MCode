package mcodeui

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	composerContextDraftModalWidth       float32 = 640
	composerContextDraftModalHeight      float32 = 540
	composerContextDraftModalMinWidth    float32 = 360
	composerContextDraftModalMinHeight   float32 = 280
	composerContextDraftPreviewMaxHeight float32 = 220
)

type composerContextDraftState struct {
	mu                sync.Mutex
	open              bool
	openSig           *ui.Signal[bool]
	draftRevMu        sync.Mutex
	draftRevCount     uint64
	draftRevSig       *ui.Signal[uint64]
	openThreadID      string
	expandedLocalID   string
	expandedSnippetID int
	editingLocalID    string
	editText          string
	editingSnippetID  int
	scroll            *ui.ScrollState
}

func (st *composerContextDraftState) draftSignal() *ui.Signal[uint64] {
	if st == nil {
		return nil
	}
	if st.draftRevSig == nil {
		st.draftRevSig = ui.NewSignal(st.draftRevCount)
	}
	return st.draftRevSig
}

func (st *composerContextDraftState) bump(s *chatState) {
	if st == nil {
		return
	}
	st.draftRevMu.Lock()
	st.draftRevCount++
	n := st.draftRevCount
	st.draftRevMu.Unlock()
	if s == nil {
		if sig := st.draftSignal(); sig != nil {
			sig.Set(n)
		}
		return
	}
	postFileManagerUI(s, nil, func() {
		if sig := st.draftSignal(); sig != nil {
			sig.Set(n)
		}
	})
}

var composerContextDraftStates sync.Map // map[*chatState]*composerContextDraftState

func getComposerContextDraftState(s *chatState) *composerContextDraftState {
	if s == nil {
		return nil
	}
	if v, ok := composerContextDraftStates.Load(s); ok {
		return v.(*composerContextDraftState)
	}
	st := &composerContextDraftState{
		openSig: ui.NewSignal(false),
		scroll:  ui.NewScrollState(),
	}
	actual, _ := composerContextDraftStates.LoadOrStore(s, st)
	return actual.(*composerContextDraftState)
}

func openComposerContextDraftModal(s *chatState, focusLocalID string) {
	st := getComposerContextDraftState(s)
	if st == nil {
		return
	}
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()

	st.mu.Lock()
	st.open = true
	st.openThreadID = threadID
	st.expandedLocalID = focusLocalID
	st.expandedSnippetID = 0
	st.editingLocalID = ""
	st.editingSnippetID = 0
	st.editText = ""
	st.mu.Unlock()
	if st.openSig != nil {
		st.openSig.Set(true)
	}
	st.bump(s)
	s.invalidate()
}

func openComposerContextDraftForAttachment(s *chatState, localID string) {
	openComposerContextDraftModal(s, localID)
}

func closeComposerContextDraftModal(s *chatState) {
	st := getComposerContextDraftState(s)
	if st == nil {
		return
	}
	st.mu.Lock()
	wasOpen := st.open
	st.open = false
	st.openThreadID = ""
	st.expandedLocalID = ""
	st.expandedSnippetID = 0
	st.editingLocalID = ""
	st.editingSnippetID = 0
	st.editText = ""
	st.mu.Unlock()
	if st.openSig != nil && st.openSig.Peek() {
		st.openSig.Set(false)
	}
	st.bump(s)
	if wasOpen {
		s.invalidate()
	}
}

// contextSourceLabel 返回上下文条目的简洁中文来源标签。
func contextSourceLabel(kind string, isImage bool) string {
	switch kind {
	case contextKindReview:
		return locale.T("cmpDraftKindReview")
	case contextKindAnnotation:
		return locale.T("cmpDraftKindAnnotation")
	case contextKindConsole:
		return locale.T("cmpDraftKindConsole")
	case contextKindSelection:
		return locale.T("cmpDraftKindSelection")
	case contextKindText:
		return locale.T("cmpDraftKindText")
	}
	if isImage {
		return locale.T("cmpDraftKindImage")
	}
	return locale.T("cmpDraftKindText")
}

func contextAttachmentSourceLabel(a composerAttachment) string {
	if a.ByPath && isDirectoryMime(a.MimeType) {
		return locale.T("cmpDraftKindFolder")
	}
	isImage := !a.ByPath && a.InspectorRef == nil && isAllowedImageMime(a.MimeType)
	kind := a.ContextKind
	if kind == "" {
		kind = classifyContextAttachment(a.Name, a.MimeType, a.InspectorRef)
	}
	if kind == "" && !isImage && a.PreviewText == "" {
		return locale.T("cmpDraftKindFile")
	}
	return contextSourceLabel(kind, isImage)
}

// contextAttachmentBadge 返回胶囊上显示的来源标签；仅对具名上下文或可读文本上下文显示，保持普通二进制附件简洁。
func contextAttachmentBadge(a composerAttachment) string {
	kind := a.ContextKind
	if kind == "" {
		kind = classifyContextAttachment(a.Name, a.MimeType, a.InspectorRef)
	}
	switch kind {
	case contextKindReview, contextKindAnnotation, contextKindConsole, contextKindSelection:
		return contextSourceLabel(kind, isAllowedImageMime(a.MimeType))
	case contextKindText:
		if a.PreviewText != "" {
			return contextSourceLabel(kind, false)
		}
	}
	return ""
}

func shouldShowContextDraftButton(attachments []composerAttachment, snippets []composerSnippet) bool {
	if len(attachments)+len(snippets) >= 2 {
		return true
	}
	for _, a := range attachments {
		if a.ContextKind != "" || a.PreviewText != "" || a.InspectorRef != nil {
			return true
		}
	}
	return false
}

func formatContextTextStats(text string) string {
	runes := utf8.RuneCountInString(text)
	lines := strings.Count(text, "\n") + 1
	return locale.T("cmpDraftCharsLines", "chars", runes, "lines", lines)
}

func (s *chatState) updateSnippet(id int, newText string) bool {
	if s == nil || len(newText) == 0 {
		return false
	}
	s.mu.Lock()
	if s.sending {
		s.mu.Unlock()
		return false
	}
	updated := false
	for i := range s.snippets {
		if s.snippets[i].ID == id {
			s.snippets[i].Text = newText
			updated = true
			break
		}
	}
	if !updated {
		s.mu.Unlock()
		return false
	}
	s.syncSnippetDraftLocked()
	s.mu.Unlock()
	s.persistDraftsAsync()
	s.publishComposerInput()
	s.invalidate()
	return true
}

type contextDraftSnapshot struct {
	open              bool
	expandedLocalID   string
	expandedSnippetID int
	editingLocalID    string
	editingSnippetID  int
}

func snapshotContextDraftState(st *composerContextDraftState, currentThreadID string) contextDraftSnapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.open && st.openThreadID != currentThreadID {
		st.open = false
		st.openThreadID = ""
		st.expandedLocalID = ""
		st.expandedSnippetID = 0
		st.editingLocalID = ""
		st.editingSnippetID = 0
		st.editText = ""
	}
	return contextDraftSnapshot{
		open:              st.open,
		expandedLocalID:   st.expandedLocalID,
		expandedSnippetID: st.expandedSnippetID,
		editingLocalID:    st.editingLocalID,
		editingSnippetID:  st.editingSnippetID,
	}
}

// renderComposerContextDraftModal 渲染会话级「上下文草稿区」弹窗，支持预览、单条编辑/删除、合并与一键清空。
func renderComposerContextDraftModal(s *chatState) {
	c := ui.Current()
	st := getComposerContextDraftState(s)
	if st == nil {
		return
	}

	draftSnapshot := ui.NewMemo(func() contextDraftSnapshot {
		_ = st.draftSignal().Get()
		return snapshotContextDraftState(st, s.selectionSignal().Get())
	})
	ui.Watch(func() bool { return draftSnapshot.Get().open }, func(on, _ bool) {
		if st.openSig.Peek() != on {
			st.openSig.Set(on)
		}
	})

	ui.Watch(st.openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			closeComposerContextDraftModal(s)
		}
	})

	size := c.Size()
	dialogMotion := motionDialog()
	ui.DialogBase(st.openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(style.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(style.Dynamic(func() style.Attr {
			sz := size.Get()
			return style.Of(
				style.MaxWidth(max(0, sz.Width-Space8)),
				style.MaxHeight(max(0, sz.Height-Space8)),
				style.Padding(0),
			)
		}))

		ui.Column().Key("composer-context-draft-modal").
			Label(locale.T("cmpDraftModalTitle")).
			Style(style.Dynamic(func() style.Attr {
				sz := size.Get()
				cardW := min(composerContextDraftModalWidth, max(composerContextDraftModalMinWidth, sz.Width-Space8))
				cardH := min(composerContextDraftModalHeight, max(composerContextDraftModalMinHeight, sz.Height-Space8))
				return style.Of(
					style.Width(cardW),
					style.Height(cardH),
					style.Background(ThemeSurface()),
					style.BorderWidth(Hairline),
					style.BorderColor(ThemeBorder()),
					style.Radius(RadiusLG),
					style.Overflow(style.Clip), dialogMotion,
				)
			})).
			Children(func() {
				// 顶栏
				ui.Row().Key("composer-context-draft-header").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill),
							style.Padding(Space3, Space5),
							style.Gap(Space3),
							style.Align(style.Center),
							style.BorderColor(ThemeBorder()),
							style.BorderWidth(0, 0, Hairline, 0),
						)
					})).
					Children(func() {
						ui.Text(locale.T("cmpDraftModalTitle")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
							}))
						ui.Text(func() string {
							var totalCount int
							if s != nil {
								inp := s.composerInputSignal().Get()
								totalCount = len(inp.attachments) + len(inp.snippets)
							}
							return locale.T("cmpDraftTotalCount", "count", totalCount)
						}).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.Grow(1))
							}))
						IconButton(IconButtonProps{
							Key:     "composer-context-draft-header-close",
							Icon:    IconX(),
							Label:   locale.T("cmpDraftCloseModal"),
							Tooltip: locale.T("commonClose"),
							Size:    ControlSM,
							Variant: ButtonGhost,
							OnClick: func() { closeComposerContextDraftModal(s) },
						})
					})

				type draftModalSnap struct {
					attachments  []composerAttachment
					snippets     []composerSnippet
					sending      bool
					mergeableIDs []string
					totalCount   int
				}
				modalSnapMemo := ui.NewMemoFunc(func() draftModalSnap {
					var attachments []composerAttachment
					var snippets []composerSnippet
					var sending bool
					if s != nil {
						_ = s.selectionSignal().Get()
						_ = s.composerInputSignal().Get()
						s.mu.Lock()
						attachments = append([]composerAttachment(nil), s.attachments...)
						snippets = append([]composerSnippet(nil), s.snippets...)
						sending = s.sending
						s.mu.Unlock()
					}
					var mergeableIDs []string
					for _, a := range attachments {
						if isMergeableTextAttachment(a) {
							mergeableIDs = append(mergeableIDs, a.LocalID)
						}
					}
					return draftModalSnap{
						attachments:  attachments,
						snippets:     snippets,
						sending:      sending,
						mergeableIDs: mergeableIDs,
						totalCount:   len(attachments) + len(snippets),
					}
				}, func(a, b draftModalSnap) bool {
					return a.sending == b.sending &&
						a.totalCount == b.totalCount &&
						slices.Equal(a.mergeableIDs, b.mergeableIDs) &&
						slices.Equal(a.snippets, b.snippets) &&
						slices.EqualFunc(a.attachments, b.attachments, composerAttachmentEqual)
				})
				attachmentsMemo := ui.NewMemoFunc(func() []composerAttachment {
					return modalSnapMemo.Get().attachments
				}, func(a, b []composerAttachment) bool {
					return slices.EqualFunc(a, b, composerAttachmentEqual)
				})
				snippetsMemo := ui.NewMemoFunc(func() []composerSnippet {
					return modalSnapMemo.Get().snippets
				}, slices.Equal)
				isSending := func() bool { return modalSnapMemo.Get().sending }

				// 内容列表
				ui.ScrollView().Key("composer-context-draft-scroll").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
					TrackScroll(st.scroll).
					Children(func() {
						ui.Column().Key("composer-context-draft-list").
							Style(style.Width(style.Fill), style.Padding(Space4, Space5), style.Gap(Space3)).
							Children(func() {
								ui.Column().Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
									ui.Show(func() bool { return modalSnapMemo.Get().totalCount == 0 }, func() {
										ui.Text(locale.T("cmpDraftEmpty")).
											Style(style.Dynamic(func() style.Attr {
												return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
											}))
									}, func() {
										ui.For(attachmentsMemo, func(a composerAttachment) string { return a.LocalID }, func(att composerAttachment) {
											renderContextDraftAttachmentItem(s, st, draftSnapshot.Get, att, isSending)
										})
										ui.For(snippetsMemo, func(sn composerSnippet) int { return sn.ID }, func(sn composerSnippet) {
											renderContextDraftSnippetItem(s, st, draftSnapshot.Get, sn, isSending)
										})
									})
								})
							})
					})

				// 底栏操作区
				ui.Row().Key("composer-context-draft-footer").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill),
							style.Padding(Space3, Space5),
							style.Gap(Space2),
							style.Align(style.Center),
							style.BorderColor(ThemeBorder()),
							style.BorderWidth(Hairline, 0, 0, 0),
						)
					})).
					Children(func() {
						ui.Row().Style(style.Gap(Space2), style.Align(style.Center), style.Grow(1)).Children(func() {
							ui.Show(func() bool { return len(modalSnapMemo.Get().mergeableIDs) >= 2 }, func() {
								Button(ButtonOpts{
									Key:      "composer-context-draft-merge",
									Text:     locale.T("cmpDraftMergeAll"),
									Label:    locale.T("cmpDraftMergeAll"),
									Size:     ControlSM,
									Variant:  ButtonSecondary,
									Disabled: isSending,
									OnClick: func() {
										if s.mergeContextAttachments(modalSnapMemo.Peek().mergeableIDs) {
											s.mu.Lock()
											var newID string
											if n := len(s.attachments); n > 0 {
												newID = s.attachments[n-1].LocalID
											}
											s.mu.Unlock()
											st.mu.Lock()
											st.editingLocalID = ""
											st.editingSnippetID = 0
											st.editText = ""
											st.expandedLocalID = newID
											st.expandedSnippetID = 0
											st.mu.Unlock()
											st.bump(s)
										}
									},
								})
							})
							ui.Box().Style(style.Grow(1))
							ui.Show(func() bool { return modalSnapMemo.Get().totalCount > 0 }, func() {
								Button(ButtonOpts{
									Key:      "composer-context-draft-clear",
									Text:     locale.T("cmpClearAll"),
									Label:    locale.T("cmpClearAll"),
									Size:     ControlSM,
									Variant:  ButtonDanger,
									Disabled: isSending,
									OnClick: func() {
										s.clearContextDrafts()
										closeComposerContextDraftModal(s)
									},
								})
							})
							Button(ButtonOpts{
								Key:     "composer-context-draft-close",
								Text:    locale.T("commonClose"),
								Label:   locale.T("commonClose"),
								Size:    ControlSM,
								Variant: ButtonGhost,
								OnClick: func() { closeComposerContextDraftModal(s) },
							})
						})
					})
			})
	})
}

func renderContextDraftBadge(key, label string) {
	ui.Row().Key(key).
		Style(style.Padding(Space0, Space2), style.Radius(RadiusSM), style.Background(ThemeHover()), style.Align(style.Center)).
		Children(func() {
			ui.Text(label).
				Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
		})
}

func renderContextDraftPreviewToggle(key, name string, expanded func() bool, onClick func()) {
	text := func() string {
		if expanded() {
			return locale.T("cmpCollapse")
		}
		return locale.T("cmpExpand")
	}
	Button(ButtonOpts{Key: key, Size: ControlSM, Variant: ButtonGhost, OnClick: onClick}).
		Label(func() string { return text() + " " + name }).
		Children(func() { ui.Text(text).Style(style.FontSize(uiFont(TypeFootnote))) })
}

func renderContextDraftAttachmentItem(s *chatState, st *composerContextDraftState, snap func() contextDraftSnapshot, a composerAttachment, sending func() bool) {
	isImage := !a.ByPath && a.InspectorRef == nil && isAllowedImageMime(a.MimeType)
	hasPreview := !isImage && !a.ByPath && a.PreviewText != ""
	truncated := hasPreview && a.Size > composerPreviewTextLimit
	expanded := func() bool { return snap().expandedLocalID == a.LocalID }
	editing := func() bool { return snap().editingLocalID == a.LocalID }
	sourceLabel := contextAttachmentSourceLabel(a)

	var stats string
	switch {
	case a.Err != "":
		stats = locale.T("cmpDraftUploadFailed")
	case a.ByPath && isDirectoryMime(a.MimeType):
		stats = locale.T("cmpDraftKindFolder")
	case hasPreview:
		stats = formatContextTextStats(a.PreviewText)
		if truncated {
			stats = locale.T("cmpDraftStatsReadOnly", "stats", stats)
		}
	case a.Size > 0:
		stats = formatFileSize(int64(a.Size))
	}

	itemKey := "composer-context-draft-att-" + a.LocalID
	ui.Column().Key(itemKey).
		Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Radius(RadiusMD), style.Background(ThemeSurfaceRaised()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder())).
		Children(func() {
			ui.Row().Key(itemKey+"-header").
				Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					if isImage && a.Thumb != nil {
						thumbBtn := ui.ButtonBase().Key(itemKey+"-thumb-btn").
							Label(locale.T("cmpAttachZoomPreview", "name", a.Name)).
							Style(style.Width(composerAttachThumbSize), style.Height(composerAttachThumbSize), style.Radius(RadiusSM), style.Overflow(style.Clip), style.Cursor(style.CursorPointer)).
							Tooltip(locale.T("cmpDraftClickToZoom")).
							OnClick(func() { openComposerAttachmentPreview(s, a) })
						focusRing(thumbBtn)
						thumbBtn.Children(func() {
							ui.Image(a.Thumb).
								Key(itemKey+"-thumb").
								Style(style.Width(composerAttachThumbSize), style.Height(composerAttachThumbSize))
						})
					}

					renderContextDraftBadge(itemKey+"-badge", sourceLabel)

					titleCol := ui.Column().Key(itemKey+"-meta").
						Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
						Children(func() {
							ui.Text(a.Name).
								Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"))
							if stats != "" {
								statsColor := ThemeSecondaryText()
								if a.Err != "" {
									statsColor = ThemeDanger()
								}
								ui.Text(stats).
									Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(statsColor), style.SingleLine(true))
							}
						})
					_ = titleCol

					if isImage {
						Button(ButtonOpts{
							Key:     itemKey + "-zoom",
							Text:    locale.T("cmpPreview"),
							Label:   locale.T("cmpAttachZoomPreview", "name", a.Name),
							Size:    ControlSM,
							Variant: ButtonGhost,
							OnClick: func() { openComposerAttachmentPreview(s, a) },
						})
					} else if hasPreview {
						renderContextDraftPreviewToggle(itemKey+"-toggle", a.Name, expanded, func() {
							st.mu.Lock()
							if st.expandedLocalID == a.LocalID {
								st.expandedLocalID = ""
							} else {
								st.expandedLocalID = a.LocalID
								st.expandedSnippetID = 0
							}
							st.mu.Unlock()
							st.bump(s)
							s.invalidate()
						})
						if !a.ByPath && !truncated {
							Button(ButtonOpts{
								Key:      itemKey + "-edit",
								Text:     locale.T("commonEdit"),
								Label:    locale.T("cmpEditItem", "name", a.Name),
								Size:     ControlSM,
								Variant:  ButtonGhost,
								Disabled: sending,
								OnClick: func() {
									st.mu.Lock()
									st.editingLocalID = a.LocalID
									st.editingSnippetID = 0
									st.editText = a.PreviewText
									st.expandedLocalID = a.LocalID
									st.expandedSnippetID = 0
									st.mu.Unlock()
									st.bump(s)
									s.invalidate()
								},
							})
						}
					}
					Button(ButtonOpts{
						Key:      itemKey + "-remove",
						Text:     locale.T("cmpRemove"),
						Label:    locale.T("cmpRemoveItem", "name", a.Name),
						Size:     ControlSM,
						Variant:  ButtonDanger,
						Disabled: sending,
						OnClick: func() {
							st.mu.Lock()
							if st.editingLocalID == a.LocalID {
								st.editingLocalID = ""
								st.editText = ""
							}
							if st.expandedLocalID == a.LocalID {
								st.expandedLocalID = ""
							}
							st.mu.Unlock()
							st.bump(s)
							s.removeAttachment(a.LocalID)
						},
					})
				})

			ui.Show(editing, func() {
				renderContextDraftEditor(st, itemKey+"-editor", locale.T("cmpEditItem", "name", a.Name), sending, func() {
					st.mu.Lock()
					newText := st.editText
					st.mu.Unlock()
					if s.updateTextAttachment(a.LocalID, newText) {
						st.mu.Lock()
						st.editingLocalID = ""
						st.editText = ""
						st.expandedLocalID = a.LocalID
						st.mu.Unlock()
						st.bump(s)
					}
				}, func() {
					st.mu.Lock()
					st.editingLocalID = ""
					st.editText = ""
					st.mu.Unlock()
					st.bump(s)
					s.invalidate()
				})
			})

			motionUnfoldBody(itemKey+"-preview-unfold", func() bool { return hasPreview && expanded() && !editing() }, func() {
				ui.Column().Key(itemKey+"-preview-wrap").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
					if truncated {
						ui.Text(locale.T("cmpDraftTooLargeReadOnly")).
							Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
					}
					ui.ScrollView().Key(itemKey+"-preview-scroll").
						Style(style.Width(style.Fill), style.MaxHeight(composerContextDraftPreviewMaxHeight), style.Padding(Space2), style.Radius(RadiusSM), style.Background(ThemeSurface()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder())).
						Children(func() {
							ui.Text(snippetPreview(a.PreviewText)).
								Style(style.Width(style.Fill), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText())).
								Selectable()
						})
				})
			})
			ui.Show(func() bool { return hasPreview && !expanded() && !editing() }, func() {
				if summary := snippetTitle(a.PreviewText); summary != "" {
					ui.Text(summary).
						Style(style.Width(style.Fill), style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
		})
}

func renderContextDraftSnippetItem(s *chatState, st *composerContextDraftState, snap func() contextDraftSnapshot, sn composerSnippet, sending func() bool) {
	title := snippetChipTitle(sn.Text)
	if title == "" {
		title = locale.T("cmpDraftSnippetNumbered", "id", sn.ID)
	}
	expanded := func() bool { return snap().expandedSnippetID == sn.ID }
	editing := func() bool { return snap().editingSnippetID == sn.ID }
	itemKey := "composer-context-draft-snippet-" + strconv.Itoa(sn.ID)

	ui.Column().Key(itemKey).
		Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Radius(RadiusMD), style.Background(ThemeSurfaceRaised()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder())).
		Children(func() {
			ui.Row().Key(itemKey+"-header").
				Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					renderContextDraftBadge(itemKey+"-badge", locale.T("cmpDraftSnippetBadge"))
					ui.Column().Key(itemKey+"-meta").
						Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
						Children(func() {
							ui.Text(title).
								Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(formatContextTextStats(sn.Text)).
								Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
						})
					renderContextDraftPreviewToggle(itemKey+"-toggle", title, expanded, func() {
						st.mu.Lock()
						if st.expandedSnippetID == sn.ID {
							st.expandedSnippetID = 0
						} else {
							st.expandedSnippetID = sn.ID
							st.expandedLocalID = ""
						}
						st.mu.Unlock()
						st.bump(s)
						s.invalidate()
					})
					Button(ButtonOpts{
						Key:      itemKey + "-edit",
						Text:     locale.T("commonEdit"),
						Label:    locale.T("cmpEditItem", "name", title),
						Size:     ControlSM,
						Variant:  ButtonGhost,
						Disabled: sending,
						OnClick: func() {
							st.mu.Lock()
							st.editingSnippetID = sn.ID
							st.editingLocalID = ""
							st.editText = sn.Text
							st.expandedSnippetID = sn.ID
							st.expandedLocalID = ""
							st.mu.Unlock()
							st.bump(s)
							s.invalidate()
						},
					})
					Button(ButtonOpts{
						Key:      itemKey + "-expand",
						Text:     locale.T("cmpInsertIntoInput"),
						Label:    locale.T("cmpInsertIntoInputItem", "name", title),
						Size:     ControlSM,
						Variant:  ButtonGhost,
						Disabled: sending,
						OnClick: func() {
							st.mu.Lock()
							if st.editingSnippetID == sn.ID {
								st.editingSnippetID = 0
								st.editText = ""
							}
							if st.expandedSnippetID == sn.ID {
								st.expandedSnippetID = 0
							}
							st.mu.Unlock()
							st.bump(s)
							s.expandSnippet(sn.ID)
						},
					})
					Button(ButtonOpts{
						Key:      itemKey + "-remove",
						Text:     locale.T("cmpRemove"),
						Label:    locale.T("cmpRemoveItem", "name", title),
						Size:     ControlSM,
						Variant:  ButtonDanger,
						Disabled: sending,
						OnClick: func() {
							st.mu.Lock()
							if st.editingSnippetID == sn.ID {
								st.editingSnippetID = 0
								st.editText = ""
							}
							if st.expandedSnippetID == sn.ID {
								st.expandedSnippetID = 0
							}
							st.mu.Unlock()
							st.bump(s)
							s.removeSnippet(sn.ID)
						},
					})
				})

			ui.Show(editing, func() {
				renderContextDraftEditor(st, itemKey+"-editor", locale.T("cmpEditItem", "name", title), sending, func() {
					st.mu.Lock()
					newText := st.editText
					st.mu.Unlock()
					if s.updateSnippet(sn.ID, newText) {
						st.mu.Lock()
						st.editingSnippetID = 0
						st.editText = ""
						st.expandedSnippetID = sn.ID
						st.mu.Unlock()
						st.bump(s)
					}
				}, func() {
					st.mu.Lock()
					st.editingSnippetID = 0
					st.editText = ""
					st.mu.Unlock()
					st.bump(s)
					s.invalidate()
				})
			})

			motionUnfoldBody(itemKey+"-preview-unfold", func() bool { return expanded() && !editing() }, func() {
				ui.ScrollView().Key(itemKey+"-preview-scroll").
					Style(style.Width(style.Fill), style.MaxHeight(composerContextDraftPreviewMaxHeight), style.Padding(Space2), style.Radius(RadiusSM), style.Background(ThemeSurface()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder())).
					Children(func() {
						ui.Text(snippetPreview(sn.Text)).
							Style(style.Width(style.Fill), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText())).
							Selectable()
					})
			})
		})
}

func renderContextDraftEditor(st *composerContextDraftState, key, label string, sending func() bool, onSave, onCancel func()) {
	st.mu.Lock()
	draft := ui.NewSignal(st.editText)
	st.mu.Unlock()
	ui.Watch(draft.Get, func(v, _ string) {
		st.mu.Lock()
		st.editText = v
		st.mu.Unlock()
	})
	ui.Column().Key(key).
		Style(style.Width(style.Fill), style.Gap(Space2)).
		Children(func() {
			area := ui.TextAreaBase(draft).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						onCancel()
						return true
					}
					return false
				})
			area.Key(key + "-textarea").
				Label(label).
				AutoFocus().
				Style(style.Dynamic(func() style.Attr {
					font := uiFont(TypeFootnote)
					pad := 2 * Space2
					return style.Of(
						style.Width(style.Fill),
						style.FontSize(font),
						style.LineHeight(textAreaLineHeight),
						style.MinHeight(5*font*textAreaLineHeight+pad),
						style.MaxHeight(12*font*textAreaLineHeight+pad),
						style.TextColor(ThemePrimaryText()),
						style.Background(ThemeSurface()),
						style.BorderWidth(Hairline),
						style.BorderColor(ThemeBorder()),
						style.Radius(RadiusSM),
						style.Padding(Space2, Space3),
					)
				}))
			ui.Row().Key(key+"-actions").
				Style(style.Width(style.Fill), style.Gap(Space2), style.Justify(style.End)).
				Children(func() {
					Button(ButtonOpts{
						Key:     key + "-cancel",
						Text:    locale.T("commonCancel"),
						Label:   locale.T("commonCancel"),
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: onCancel,
					})
					Button(ButtonOpts{
						Key:      key + "-save",
						Text:     locale.T("commonSave"),
						Label:    locale.T("commonSave"),
						Size:     ControlSM,
						Variant:  ButtonPrimary,
						Disabled: func() bool { return sending() || len(draft.Get()) == 0 },
						OnClick:  onSave,
					})
				})
		})
}
