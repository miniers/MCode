package mcodeui

import (
	"fmt"
	"path/filepath"

	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/projctx"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	contextModalPadding float32 = Space5
	// contextNavWidth 取自设计稿（216px，参照 settingsNavWidth = 220）。
	contextNavWidth float32 = settingsNavWidth
	// contextDocRowHeight 是文档行在详情区顶部的高度。
	contextDocRowHeight float32 = 40
)

// renderContextModal 在根层挂载项目文档弹窗（760×600，居中卡片）。
func renderContextModal(s *chatState) {
	cp := getContextPanelState(s)
	if cp == nil {
		return
	}
	readOpen := func() bool {
		if s != nil {
			s.track()
		}
		contextPanelMu.Lock()
		open := cp.open
		contextPanelMu.Unlock()
		return open
	}
	initOpen := readOpen()
	openSig := ui.NewSignal(initOpen)
	ui.Watch(readOpen, func(on, _ bool) {
		if !on {
			modalDragReset(modalDragContextPanel)
		}
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragContextPanel)
			cp.requestClose(s)
			if readOpen() {
				openSig.Set(true)
			}
		}
	})

	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragContextPanel, CardKey: "context-modal-card", Label: "context-modal-card", Open: openSig}, func() {
		ui.Column().
			Style(func() ui.Style {
				sz := winSize.Get()
				width, height := modalResizeSize(modalDragContextPanel, min(ContextPanelWidth, sz.Width-80), min(ContextPanelHeight, sz.Height-80), min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
				return ui.Style{Width: style.Px(width), Height: style.Px(height), Overflow: style.Clip}
			}).
			Children(func() {
				// 与命令面板一致，弹窗打开时也在此处理 ⇧⌘K 关闭。
				ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyK, func() {
					s.toggleContextPanel()
				})
				renderContextHeader(s)
				ui.Dynamic(func() {
					if s != nil {
						s.track()
					}
					contextPanelMu.Lock()
					conflict := cp.conflict
					errMsg := cp.err
					creating := cp.creating
					contextPanelMu.Unlock()
					renderContextConflictBanner(s, conflict)
					if errMsg != "" && !conflict && !creating {
						renderContextErrorBanner(s, errMsg)
					}
				})
				ui.Row().Key("context-body").
					Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0), Background: ThemeSurfaceMain()}).
					Children(func() {
						renderContextNav(s)
						renderContextDocView(s)
					})
				modalResizeGrips(modalDragContextPanel, ContextPanelWidth, ContextPanelHeight)
			})
	})

	renderContextCreateDialog(s)

	// 未保存修改的离开确认挂在根层、且在面板弹窗之后渲染：嵌在面板卡片里会被裁剪，
	// 遮罩也只盖住卡片本身；后渲染的弹窗同时能优先拿到 Esc。
	renderContextLeaveConfirm(s)
}

// requestClose 请求关闭弹窗：有未保存修改时先确认「保存 / 放弃 / 取消」。
func (cp *contextPanelState) requestClose(s *chatState) {
	contextPanelMu.Lock()
	if cp.closed || !cp.open {
		contextPanelMu.Unlock()
		s.invalidate()
		return
	}
	if cp.dirty {
		cp.leaveOpen, cp.leaveDoc, cp.leaveTo, cp.leaveClos = true, cp.selected, "", true
		contextPanelMu.Unlock()
		s.invalidate()
		return
	}
	contextPanelMu.Unlock()
	s.closeContextPanel()
}

// completeContextPanel 对应「完成」按钮。
func (s *chatState) completeContextPanel() {
	cp := getContextPanelState(s)
	if cp == nil {
		return
	}
	cp.requestClose(s)
}

// contextBaseButtonStyle 返回弹窗内无背景按钮基座的基础样式，含按压缩放反馈。
func contextBaseButtonStyle() ui.Style {
	pressed := motionPressScale(true)
	return ui.Style{
		Radius:  RadiusSM,
		Gap:     Space2,
		Align:   style.Center,
		Pressed: &pressed,
	}.With(motionPressScale(false))
}

// contextBaseButton 是弹窗内不带外观的按钮基座。
func contextBaseButton(key any, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Style(contextBaseButtonStyle())
	if label != "" {
		b.Label(label)
	}
	return b
}

// contextPanelSnapshot 复制渲染需要的状态，避免渲染过程中长时间持锁。
// layerSwitch 表示是否渲染「项目 / 全局」层切换：全局层只有本地记忆后端使用。
type contextPanelSnapshot struct {
	path           string
	global         bool
	layerSwitch    bool
	section        string
	selected       string
	manifest       projctx.Manifest
	editing        bool
	draft          string
	dirty          bool
	conflict       bool
	conflictMsg    string
	err            string
	showSaved      bool
	saving         bool
	leaveOpen      bool
	leaveClos      bool
	creating       bool
	newName        string
	loading        bool
	headings       []contextDocHeading
	jumpHeadingIdx int
	jumpSeq        uint64
	draftRefs      map[string]bool
}

func snapshotContextPanel(s *chatState) contextPanelSnapshot {
	cp := getContextPanelState(s)
	snap := contextPanelSnapshot{jumpHeadingIdx: -1}
	if cp == nil {
		return snap
	}
	contextPanelMu.Lock()
	defer contextPanelMu.Unlock()
	cp.ensureHeadingsLocked()
	activePath := cp.activePath()
	var draftRefs map[string]bool
	if len(cp.drafts) > 0 && activePath != "" {
		for _, doc := range cp.manifest.Docs {
			ref := contextDocRef(doc)
			if _, ok := cp.drafts[filepath.Join(activePath, ref)]; ok {
				if draftRefs == nil {
					draftRefs = make(map[string]bool)
				}
				draftRefs[ref] = true
			}
		}
	}
	snap = contextPanelSnapshot{
		path:           activePath,
		global:         cp.global,
		section:        cp.section,
		selected:       cp.selected,
		manifest:       cp.manifest,
		editing:        cp.editing,
		draft:          cp.draft,
		dirty:          cp.dirty || cp.draft != cp.savedContent,
		conflict:       cp.conflict,
		conflictMsg:    cp.conflictMsg,
		err:            cp.err,
		showSaved:      cp.showSaved,
		saving:         cp.saving,
		leaveOpen:      cp.leaveOpen,
		leaveClos:      cp.leaveClos,
		creating:       cp.creating,
		newName:        cp.newName,
		loading:        cp.loading,
		headings:       cp.headings,
		jumpHeadingIdx: cp.jumpHeadingIdx,
		jumpSeq:        cp.jumpSeq,
		draftRefs:      draftRefs,
		layerSwitch:    s.client != nil && s.client.MemoryBackend() == config.MemoryBackendLocal,
	}
	return snap
}

// renderContextHeader 渲染头部（56 高）：图标块、标题与副标题、Finder 与「完成」。
func renderContextHeader(s *chatState) {
	readSnap := func() contextPanelSnapshot {
		if s != nil {
			s.track()
		}
		return snapshotContextPanel(s)
	}
	initSnap := readSnap()
	// 标题行同时是弹窗的拖拽把手。
	modalDragHandle(modalDragContextPanel, ui.Row().Key("context-modal-header").
		Style(ui.Style{Height: style.Px(panelHeaderHeight), Width: style.Fill, Padding: style.Pad(
			0, contextModalPadding), Gap: Space4, Align: style.Center, Borders: style.Pad(
			0, 0, Hairline, 0), BorderColor: ThemeBorder()}).
		Children(func() {
			ui.Row().Key("context-header-icon").
				Style(ui.Style{Width: style.Px(ControlLG), Height: style.Px(ControlLG), Radius: RadiusMD, Align: style.Center, Justify: style.Center, Background: ThemeAccent().Alpha(0.18)}).
				Children(func() {
					ui.Icon(IconBookOpen()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeAccent()})
				})

			ui.Column().Key("context-header-titles").
				Style(ui.Style{Justify: style.Center}).
				Children(func() {
					ui.Text(func() string {
						if readSnap().global {
							return locale.T("cmpCtxGlobalMemory")
						}
						return locale.T("cmpHeaderProjectDocs")
					}).Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
				})

			ui.Spacer()
			// 全局层只有本地记忆后端会读，nmem 后端不提供层切换，面板固定在项目层。
			ui.Show(func() bool { return readSnap().layerSwitch }, func() {
				initIndex := 0
				if initSnap.global {
					initIndex = 1
				}
				indexSig := ui.NewSignal(initIndex)
				ui.Watch(func() int {
					if readSnap().global {
						return 1
					}
					return 0
				}, func(idx, _ int) {
					if indexSig.Peek() != idx {
						indexSig.Set(idx)
					}
				})
				Segmented("context-layer-switch", indexSig, []Segment{
					{Label: locale.T("cmpScopeProject")},
					{Label: locale.T("cmpScopeGlobal")},
				}, func(idx int) {
					s.switchContextLayer(idx == 1)
				}).Label(locale.T("cmpCtxTierLabel")).Style(ui.Style{NoShrink: true})
			})

			Button(ButtonOpts{
				Icon:     IconFolderOpen(),
				Text:     locale.T("cmpCtxOpenInFileManager", "name", openInFileManagerName()),
				Disabled: func() bool { return readSnap().path == "" },
				OnClick: func() {
					if p := snapshotContextPanel(s).path; p != "" {
						revealContextItem(filepath.Join(p, filepath.FromSlash(projctx.DirName)))
					}
				},
				Variant: ButtonSecondary,
			}).Key("context-open-finder-btn")

			Button(ButtonOpts{
				Text:    locale.T("commonDone"),
				OnClick: func() { s.completeContextPanel() },
				Variant: ButtonPrimary,
			}).Key("context-done-btn")
		}))
}

// renderContextNav 渲染左侧竖排文档目录：四篇标准文档一组，自定义文档一组，新建入口固定在列表底部。
func renderContextNav(s *chatState) {
	readSnap := func() contextPanelSnapshot {
		if s != nil {
			s.track()
		}
		return snapshotContextPanel(s)
	}
	ui.Column().Key("context-nav").
		Label("context-nav").
		Style(ui.Style{Width: style.Px(contextNavWidth), NoShrink: true, Height: style.Fill, Background: ThemeSidebarBg(), Borders: style.Pad(
			0, Hairline, 0, 0), BorderColor: ThemeHairline()}).
		Children(func() {
			ui.ScrollView().Key("context-nav-scroll").
				Label("context-nav-scroll").
				Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Padding: style.Pad(Space3, Space2)}).
				Children(func() {
					ui.Dynamic(func() {
						snap := readSnap()
						standard := snap.manifest.Standard()
						customs := snap.manifest.Custom()
						ui.Column().Key("context-nav-groups").
							Style(ui.Style{Width: style.Fill, Gap: Space4}).
							Children(func() {
								renderContextNavGroup(s, snap, "standard", locale.T("cmpCtxStandardDocs"), standard, locale.T("cmpCtxNoProjectLinked"))
								emptyCustom := locale.T("cmpCtxNoCustomDocs")
								if snap.path == "" {
									emptyCustom = "—"
								}
								renderContextNavGroup(s, snap, "custom", locale.T("cmpCtxCustomDocs"), customs, emptyCustom)
							})
					})
				})

			ui.Column().Key("context-nav-footer").
				Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(Space2), Borders: style.Pad(Hairline, 0, 0, 0), BorderColor: ThemeHairline()}).
				Children(func() {
					hovered := ui.NewSignal(false)
					newBtn := contextBaseButton("context-nav-new-doc-btn", locale.T("cmpCtxNewCustomDoc")).
						Style(func() ui.Style {
							hasPath := readSnap().path != ""
							st := contextBaseButtonStyle().With(ui.Style{
								Width:   style.Fill,
								Height:  style.Px(ControlLG),
								Padding: style.Pad(0, Space2),
							}).With(motionFeedback())
							if hasPath {
								st.Cursor = style.CursorPointer
								if hovered.Get() {
									st.Background = ThemeOverlayHover()
								}
							}
							return st
						}).
						Tooltip(locale.T("cmpCtxNewCustomDoc")).
						Disabled(func() bool { return readSnap().path == "" }).
						OnHover(hovered.Set).
						OnClick(func() {
							if snapshotContextPanel(s).path != "" {
								s.requestCreateContextDoc()
							}
						})
					newBtn.Children(func() {
						ui.Icon(IconPlus()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeAccent()})
						ui.Text(locale.T("cmpCtxNewCustomDoc")).
							Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: style.Weight(weightFor(500)), MaxLines: 1, TextColor: ThemeAccent()})
					})
				})
		})
}

func renderContextNavGroup(s *chatState, snap contextPanelSnapshot, key, title string, docs []projctx.DocInfo, emptyText string) {
	ui.Column().Key("context-nav-group-" + key).
		Style(ui.Style{Width: style.Fill, Gap: Space0}).
		Children(func() {
			ui.Row().Key("context-nav-head-" + key).
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space2, Space1, Space2), Align: style.Center}).
				Children(func() {
					ui.Text(title).
						Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(weightFor(600)), TextColor: ThemeTertiaryText()})
				})
			if len(docs) == 0 {
				ui.Text(emptyText).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), Padding: style.Pad(Space2)})
				return
			}
			for _, doc := range docs {
				renderContextNavRow(s, snap, doc)
			}
		})
}

func renderContextNavRow(s *chatState, snap contextPanelSnapshot, doc projctx.DocInfo) {
	ref := contextDocRef(doc)
	selected := snap.section == ref
	hasDraft := (selected && snap.dirty) || snap.draftRefs[ref]
	hasConflict := selected && snap.conflict

	tooltip := doc.Subtitle
	if !doc.Standard {
		tooltip = doc.RelativePath()
	}

	hovered := ui.NewSignal(false)
	row := ui.Row().Key("context-nav-doc-" + doc.File).
		Style(func() ui.Style {
			st := ui.Style{
				Width:     style.Fill,
				MinHeight: style.Px(ControlLG),
				Padding:   style.Pad(Space1, Space2),
				Radius:    RadiusSM,
				Gap:       Space2,
				Align:     style.Center,
				Cursor:    style.CursorPointer,
			}.With(motionFeedback())
			if selected {
				st.Background = ThemeOverlaySelected()
			} else if hovered.Get() {
				st.Background = ThemeOverlayHover()
			}
			return st
		}).Focusable().
		OnHover(hovered.Set).
		Tooltip(tooltip).
		Label(doc.Title)
	focusRing(row)

	row.OnClick(func() {
		s.switchContextSection(ref)
	})

	row.Children(func() {
		iconColor := ThemeSecondaryText()
		if selected {
			iconColor = ThemeAccent()
		}
		ui.Icon(mapContextIcon(doc.Icon)).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: iconColor})

		ui.Column().Key("context-nav-main-" + doc.File).
			Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).
			Children(func() {
				titleColor := ThemePrimaryText()
				if !doc.Exists && !selected {
					titleColor = ThemeSecondaryText()
				}
				titleStyle := ui.Style{FontSize: uiFont(TypeBody), MaxLines: 1, TextColor: titleColor}
				if selected {
					titleStyle.FontWeight = style.Weight(weightFor(600))
				}
				ui.Text(doc.Title).Style(titleStyle)
				ui.Text(doc.File).
					Style(ui.Style{FontSize: uiFont(TypeMicro), MaxLines: 1, TextColor: ThemeTertiaryText()})
			})

		switch {
		case hasConflict:
			ui.Box().Key("context-nav-conflict-" + doc.File).
				Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: ThemeDanger(), NoShrink: true})
		case hasDraft:
			ui.Box().Key("context-nav-dirty-" + doc.File).
				Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: ThemeWarning(), NoShrink: true})
		case !doc.Exists:
			ui.Row().Key("context-nav-tpl-" + doc.File).
				Style(ui.Style{Height: style.Px(Space5), Padding: style.Pad(0, Space1), Radius: RadiusPill, Background: ThemeOverlayHover(), Align: style.Center, Justify: style.Center, NoShrink: true}).
				Children(func() {
					ui.Text(locale.T("cmpCtxTemplates")).
						Style(ui.Style{FontSize: uiFont(TypeMicro), TextColor: ThemeTertiaryText()})
				})
		}
	})
}

// renderContextModeSwitch 渲染「编辑 / 预览」分段控件。
func renderContextModeSwitch(s *chatState, editing bool) {
	initIndex := 1
	if editing {
		initIndex = 0
	}
	indexSig := ui.NewSignal(initIndex)
	ui.Watch(func() int {
		if s != nil {
			s.track()
		}
		if snapshotContextPanel(s).editing {
			return 0
		}
		return 1
	}, func(idx, _ int) {
		if indexSig.Peek() != idx {
			indexSig.Set(idx)
		}
	})
	Segmented("context-mode-switch", indexSig, []Segment{
		{Label: locale.T("commonEdit")},
		{Label: locale.T("cmpPreview")},
	}, func(idx int) {
		cp := getContextPanelState(s)
		if cp != nil {
			contextPanelMu.Lock()
			cp.editing = idx == 0
			contextPanelMu.Unlock()
		}
		s.invalidate()
	}).Label(locale.T("cmpCtxEditOrPreview")).Style(ui.Style{NoShrink: true})
}

// renderContextConflictBanner 渲染并发冲突横幅（danger 12% 背景）。
func renderContextConflictBanner(s *chatState, conflict bool) {
	if !conflict {
		return
	}
	msg := snapshotContextPanel(s).conflictMsg
	if msg == "" {
		msg = locale.T("cmpCtxConflictMsg")
	}
	ui.Row().Key("context-conflict-banner").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, contextModalPadding), Gap: Space4, Align: style.Center, Background: ThemeDanger().Alpha(0.12)}).
		Children(func() {
			ui.Icon(IconOctagonAlert()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeDanger()})
			ui.Text(msg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: style.Px(0)})
			ui.Spacer()
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxReloadFromDisk"),
				OnClick: func() { s.reloadContextDoc() },
				Variant: ButtonSecondary,
			}).Key("context-conflict-reload-btn").Style(ui.Style{NoShrink: true})
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxOverwriteDisk"),
				OnClick: func() { s.overwriteContextDoc() },
				Variant: ButtonDanger,
			}).Key("context-conflict-overwrite-btn").Style(ui.Style{NoShrink: true})
		})
}

// renderContextErrorBanner 渲染保存失败横幅，带「忽略」。
func renderContextErrorBanner(s *chatState, errMsg string) {
	Banner(BannerProps{
		Key:      "context-error-banner",
		Tone:     ToneDanger,
		Text:     errMsg,
		Action:   locale.T("cmpCtxIgnore"),
		OnAction: func() { s.dismissContextError() },
	})
}

// renderContextDocView 渲染文档详情行、章节跳转条与内容区（编辑 TextArea / 预览 markdown）。
func renderContextDocView(s *chatState) {
	readSnap := func() contextPanelSnapshot {
		if s != nil {
			s.track()
		}
		return snapshotContextPanel(s)
	}
	selectedMemo := ui.NewMemo(func() string {
		return readSnap().selected
	})
	ui.Dynamic(func() {
		selected := selectedMemo.Get()
		if selected == "" {
			ui.Column().Key("context-doc-empty").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill, Align: style.Center, Justify: style.Center}).Children(func() {
				ui.Text(locale.T("cmpCtxSelectDoc")).Style(ui.Style{TextColor: ThemeSecondaryText()})
			})
			return
		}
		initSnap := snapshotContextPanel(s)
		doc, ok := initSnap.manifest.Find(selected)
		if !ok {
			doc = projctx.DocInfo{
				Name:     projctx.TitleOf(selected),
				File:     selected,
				Title:    projctx.TitleOf(selected),
				Subtitle: locale.T("cmpCtxCustomDocsSubtitle"),
				Icon:     projctx.IconFile,
			}
		}
		filePath := filepath.Join(initSnap.path, filepath.FromSlash(doc.RelativePath()))

		ui.Column().Key("context-doc-view").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill}).Children(func() {
			renderContextDocDetails(s, doc, filePath)
			ui.Show(func() bool { return len(readSnap().headings) > 0 }, func() {
				renderContextHeadingBar(s)
			})

			bodyKeyMemo := ui.NewMemo(func() string {
				snap := readSnap()
				return fmt.Sprintf("%s\x00%v\x00%s", snap.selected, snap.editing, snap.path)
			})
			ui.Column().Key("context-doc-body").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Padding: style.Pad(contextModalPadding)}).Children(func() {
				ui.Dynamic(func() {
					_ = bodyKeyMemo.Get()
					snap := snapshotContextPanel(s)
					curFilePath := filepath.Join(snap.path, filepath.FromSlash(doc.RelativePath()))
					if snap.editing {
						draftSig := ui.NewSignal(snap.draft)
						lastSynced := snap.draft
						ui.Watch(func() string {
							return readSnap().draft
						}, func(d, _ string) {
							if d != lastSynced {
								lastSynced = d
								if draftSig.Peek() != d {
									draftSig.Set(d)
								}
							}
						})
						ui.Watch(draftSig.Get, func(d, prev string) {
							if d == prev || d == lastSynced {
								return
							}
							lastSynced = d
							s.editContextDraft(d)
							s.invalidate()
						})
						ta := ui.TextArea(draftSig)
						ta.AutoFocus().
							Key("context-editor-textarea-" + doc.File).
							Label(locale.T("cmpCtxContentLabel")).
							Style(ui.Style{
								Grow: 1, Width: style.Fill, FontSize: uiFont(TypeFootnote), Font: "monospace", LineHeight: 1.4,
								TextColor: ThemePrimaryText(), Background: style.Transparent, BorderColor: style.Transparent, Padding: style.Pad(0),
							})
						ui.Effect(func() {
							_ = readSnap()
							if offset, ok := s.consumeContextEditorJump(draftSig.Peek()); ok {
								ta.Focus()
								ta.SetTextSelection(offset, offset)
							}
						})
					} else {
						mdOpts, scrollState := contextPreviewMarkdownOpts(s, curFilePath, snap)
						scroll := ui.ScrollView().Key("context-preview-scroll").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
						if scrollState != nil {
							scroll = scroll.TrackScroll(scrollState)
						}
						scroll.Children(func() {
							mdView := markdown.View(func() string { return readSnap().draft }, mdOpts)
							mdView.Key("context-markdown-" + doc.File)
							ui.Watch(func() uint64 { return readSnap().jumpSeq }, func(seq, _ uint64) {
								if seq == 0 {
									return
								}
								cur := snapshotContextPanel(s)
								if cur.jumpHeadingIdx >= 0 {
									mdView.ScrollToAnchor(fmt.Sprintf("h2-%d", cur.jumpHeadingIdx))
								}
							})
						})
					}
				})
			})
		})
	})
}

func renderContextHeadingBar(s *chatState) {
	ui.Row().Key("context-heading-bar").
		Label("context-heading-bar").
		Style(ui.Style{Width: style.Fill, NoShrink: true, Background: ThemeSidebarBg(), Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeHairline()}).
		Children(func() {
			ui.Row().Key("context-heading-scroll").
				Style(ui.Style{Width: style.Fill, Overflow: style.ScrollX, Padding: style.Pad(Space2, contextModalPadding)}).
				Children(func() {
					ui.Dynamic(func() {
						if s != nil {
							s.track()
						}
						snap := snapshotContextPanel(s)
						ui.Row().Key("context-heading-row").
							Style(ui.Style{Gap: Space1, Align: style.Center}).
							Children(func() {
								for i, h := range snap.headings {
									idx := i
									heading := h
									active := snap.jumpHeadingIdx == i
									hovered := ui.NewSignal(false)
									btn := contextBaseButton(fmt.Sprintf("context-heading-btn-%d", i), heading.title).
										Style(func() ui.Style {
											st := contextBaseButtonStyle().With(ui.Style{
												Height:   style.Px(ControlXS),
												Padding:  style.Pad(0, Space2),
												Radius:   RadiusPill,
												NoShrink: true,
												Cursor:   style.CursorPointer,
											}).With(motionFeedback())
											if active {
												st.Background = ThemeAccentSubtle()
											} else if hovered.Get() {
												st.Background = ThemeOverlayHover()
											}
											return st
										}).
										OnHover(hovered.Set).
										OnClick(func() { s.jumpToContextHeading(idx) })
									btn.Children(func() {
										ui.Text(heading.title).Style(func() ui.Style {
											st := ui.Style{FontSize: uiFont(TypeCaption), MaxLines: 1, TextColor: ThemeSecondaryText()}
											if active {
												st.TextColor = ThemeAccent()
												st.FontWeight = style.Weight(weightFor(600))
											} else if hovered.Get() {
												st.TextColor = ThemePrimaryText()
											}
											return st
										})
									})
								}
							})
					})
				})
		})
}

func contextPreviewMarkdownOpts(s *chatState, filePath string, snap contextPanelSnapshot) (*markdown.Options, *ui.ScrollState) {
	cp := getContextPanelState(s)
	if cp == nil {
		return &s.mdStaticOpts, nil
	}
	baseDir := ""
	if snap.path != "" && filepath.IsAbs(filePath) {
		baseDir = filepath.Dir(filePath)
	}
	contextPanelMu.Lock()
	if cp.previewMDOpts == nil {
		cp.previewMDOpts = &markdown.Options{}
	}
	opts := cp.previewMDOpts
	scrollState := ensureScrollState(&cp.previewScroll)
	contextPanelMu.Unlock()

	applyDocMarkdownTheme(s, opts, TypeBody)
	if s != nil {
		installMarkdownHooksWithBaseDir(opts, s, baseDir)
	}
	if snap.jumpSeq > 0 && snap.jumpHeadingIdx >= 0 {
		targetIdx := snap.jumpHeadingIdx
		opts.Anchor = func() string { return fmt.Sprintf("h2-%d", targetIdx) }
		opts.AnchorBlock = func(d *parser.Document, _ string) int {
			seen := 0
			for b := 1; b < d.Len(); b++ {
				blk := d.Block(b)
				if blk.Kind == parser.Heading && blk.Level == 2 {
					if seen == targetIdx {
						return b
					}
					seen++
				}
			}
			return -1
		}
	} else {
		opts.Anchor = nil
		opts.AnchorBlock = nil
	}
	return opts, scrollState
}

// renderContextDocDetails 渲染 40 高的文档详情行：文件名 • 副标题、已保存徽标、外部编辑、
// 「编辑 / 预览」分段控件、Spinner、保存。
func renderContextDocDetails(s *chatState, doc projctx.DocInfo, filePath string) {
	readSnap := func() contextPanelSnapshot {
		if s != nil {
			s.track()
		}
		return snapshotContextPanel(s)
	}
	ui.Row().Key("context-doc-details").
		Style(ui.Style{Height: style.Px(contextDocRowHeight), Width: style.Fill, Padding: style.Pad(0, contextModalPadding), Gap: Space3, Align: style.Center, Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).
		Children(func() {
			ui.Row().Key("context-doc-details-title").
				Style(ui.Style{Align: style.Center, Gap: Space2, Grow: 1, MinWidth: style.Px(0)}).
				Children(func() {
					ui.Text(doc.File).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 700, Font: "monospace", MaxLines: 1, NoShrink: true, TextColor: ThemePrimaryText()})
					ui.Text("•").Style(ui.Style{FontSize: uiFont(TypeFootnote), NoShrink: true, TextColor: ThemeSecondaryText()})
					ui.Text(doc.Subtitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, MinWidth: style.Px(0), TextColor: ThemeSecondaryText()})
				})

			ui.Show(func() bool { return readSnap().showSaved }, func() {
				Capsule(CapsuleProps{
					Key:  "context-saved-badge",
					Text: locale.T("cmpCtxSaved"),
					Icon: IconCheck(),
					Tone: ToneSuccess,
					Size: ControlXS,
				})
			})

			IconButton(IconButtonProps{
				Icon:  IconSquarePen(),
				Label: locale.T("cmpCtxOpenInEditor"),
				OnClick: func() {
					cur := snapshotContextPanel(s)
					curPath := filepath.Join(cur.path, filepath.FromSlash(doc.RelativePath()))
					if curPath != "" {
						openContextDocInEditor(s, curPath)
					} else if filePath != "" {
						openContextDocInEditor(s, filePath)
					}
				},
				Variant: ButtonGhost,
			}).Key("context-open-editor-btn")

			ui.Show(func() bool { return readSnap().saving }, func() {
				LoadingIndicator(nil, "", IconSM)
			})

			renderContextModeSwitch(s, readSnap().editing)

			canSave := func() bool {
				snap := readSnap()
				return !snap.saving && snap.dirty && !snap.conflict
			}
			saveColor := func() style.Color {
				snap := readSnap()
				if snap.dirty || snap.conflict {
					return ThemeOnAccent()
				}
				return ThemeSecondaryText()
			}
			b := contextBaseButton("context-save-btn", locale.T("commonSave")).
				Style(func() ui.Style {
					snap := readSnap()
					saveBg := ThemeHover()
					if snap.dirty || snap.conflict {
						saveBg = ThemeAccent()
					}
					return contextBaseButtonStyle().With(ui.Style{
						Height:     style.Px(ControlSM),
						Padding:    style.Pad(0, Space4),
						NoShrink:   true,
						Background: saveBg,
					})
				}).
				Disabled(func() bool { return !canSave() }).
				OnClick(func() {
					if canSave() {
						s.saveContextDoc()
					}
				})
			b.Children(func() {
				ui.Icon(IconCheck()).Style(func() ui.Style {
					return ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: saveColor()}
				})
				ui.Text(locale.T("commonSave")).Style(func() ui.Style {
					return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: saveColor()}
				})
			})
		})
}

// renderContextLeaveConfirm 在有未保存修改时，切换文档或关闭弹窗前弹出「保存 / 放弃 / 取消」。
// 用统一的三态确认弹窗（安全态）：「保存并离开」是主按钮，Enter 即保存；Esc 取消。
func renderContextLeaveConfirm(s *chatState) {
	cp := getContextPanelState(s)
	if cp == nil {
		return
	}
	readLeaveOpen := func() bool {
		if s != nil {
			s.track()
		}
		contextPanelMu.Lock()
		open := cp.open && cp.leaveOpen
		contextPanelMu.Unlock()
		return open
	}
	leaveSig := ui.NewSignal(readLeaveOpen())
	ui.Watch(readLeaveOpen, func(on, _ bool) {
		if leaveSig.Peek() != on {
			leaveSig.Set(on)
		}
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragContextLeave,
		Open:         leaveSig,
		Tone:         ConfirmSafe,
		Title:        locale.T("cmpCtxSavePromptTitle"),
		Body:         locale.T("cmpCtxSavePromptBody"),
		ConfirmLabel: locale.T("cmpCtxSaveAndLeave"),
		ExtraLabel:   locale.T("cmpCtxDiscard"),
		CancelLabel:  locale.T("commonCancel"),
		OnConfirm:    func() { s.resolveContextLeave(true) },
		OnExtra:      func() { s.resolveContextLeave(false) },
		OnCancel:     func() { s.cancelContextLeave() },
	})
}

const contextCreateDialogHeight float32 = 240

// renderContextCreateDialog 渲染「新建自定义文档」的输入对话框。
func renderContextCreateDialog(s *chatState) {
	readState := func() (bool, string, string) {
		if s != nil {
			s.track()
		}
		snap := snapshotContextPanel(s)
		return snap.creating, snap.newName, snap.err
	}
	initCreating, _, _ := readState()
	creatingSig := ui.NewSignal(initCreating)
	ui.Watch(func() bool {
		c, _, _ := readState()
		return c
	}, func(on, _ bool) {
		if creatingSig.Peek() != on {
			creatingSig.Set(on)
		}
	})
	ui.Watch(creatingSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragContextCreate)
			if c, _, _ := readState(); c {
				s.cancelCreateContextDoc()
			}
		}
	})
	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragContextCreate, CardKey: "context-create-card", Label: "context-create-card", Open: creatingSig}, func() {
		_, initName, _ := readState()
		nameSig := ui.NewSignal(initName)
		lastSynced := initName
		ui.Watch(func() string {
			_, name, _ := readState()
			return name
		}, func(name, _ string) {
			if name != lastSynced {
				lastSynced = name
				if nameSig.Peek() != name {
					nameSig.Set(name)
				}
			}
		})
		ui.Column().
			Style(func() ui.Style {
				sz := winSize.Get()
				width, height := modalResizeSize(modalDragContextCreate, 360, contextCreateDialogHeight, 360, 160, sz.Width, sz.Height)
				return ui.Style{Width: style.Px(width), Height: style.Px(height), Grow: 1, Padding: style.Pad(Space5), Gap: Space4}
			}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragContextCreate, ui.Row().Key("context-create-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("cmpCtxNewCustomDoc")).Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))
				TextField(TextFieldProps{
					Key:         "context-new-name",
					Value:       nameSig,
					Label:       locale.T("cmpCtxDocNameLabel"),
					Placeholder: "api-spec.md",
					FillWidth:   true,
					AutoFocus:   true,
					OnChange: func(value string) {
						lastSynced = value
						cp := getContextPanelState(s)
						if cp == nil {
							return
						}
						contextPanelMu.Lock()
						cp.newName = value
						contextPanelMu.Unlock()
					},
				})
				ui.Show(func() bool {
					_, _, errMsg := readState()
					return errMsg != ""
				}, func() {
					ui.Text(func() string {
						_, _, errMsg := readState()
						return errMsg
					}).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Width: style.Fill})
				})
				FormActions("context-create-actions", func() {
					Button(ButtonOpts{
						Text: locale.T("commonCancel"),
						OnClick: func() {
							modalDragReset(modalDragContextCreate)
							s.cancelCreateContextDoc()
						},
						Variant: ButtonSecondary,
					}).Key("context-create-cancel-btn")
					Button(ButtonOpts{
						Text: locale.T("cmpCtxCreate"),
						OnClick: func() {
							modalDragReset(modalDragContextCreate)
							s.createContextDoc()
						},
						Variant: ButtonPrimary,
					}).Key("context-create-submit-btn")
				})
				modalResizeGripsMin(modalDragContextCreate, 360, contextCreateDialogHeight, 360, 160)
			})
	})
}
