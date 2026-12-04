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
	c := ui.Current()
	cp := getContextPanelState(s)
	if cp == nil {
		return
	}
	contextPanelMu.Lock()
	open := cp.open
	contextPanelMu.Unlock()
	if !open {
		modalDragReset(modalDragContextPanel)
		return
	}

	windowWidth, windowHeight := c.Size()
	width, height := modalResizeSize(modalDragContextPanel, min(ContextPanelWidth, windowWidth-80), min(ContextPanelHeight, windowHeight-80), min(360, max(0, windowWidth-modalDragPanelInset)), min(240, max(0, windowHeight-modalDragPanelInset)), windowWidth, windowHeight)

	Sheet(SheetProps{Key: modalDragContextPanel, CardKey: "context-modal-card", Label: "context-modal-card", Open: &open, Width: width, Height: height}, func() {
		// 与命令面板一致，弹窗打开时也在此处理 ⇧⌘K 关闭。
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyK, func() {
			s.toggleContextPanel()
		})
		renderContextHeader(s)
		contextPanelMu.Lock()
		conflict := cp.conflict
		errMsg := cp.err
		creating := cp.creating
		contextPanelMu.Unlock()
		renderContextConflictBanner(s, conflict)
		if errMsg != "" && !conflict && !creating {
			renderContextErrorBanner(s, errMsg)
		}
		ui.Row().Key("context-body").
			Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(

				0), Background: ThemeSurfaceMain()}).
			Children(func() {
				renderContextNav(s)
				renderContextDocView(s)
			})
		modalResizeGrips(modalDragContextPanel, width, height)
	}).Style(ui.Style{Overflow: style.Clip})
	// 点击遮罩或按 Esc 关闭时同样要经过未保存修改确认。
	if !open {
		modalDragReset(modalDragContextPanel)
		cp.requestClose(s)
	}

	// 未保存修改的离开确认挂在根层、且在面板弹窗之后渲染：嵌在面板卡片里会被裁剪，
	// 遮罩也只盖住卡片本身；后渲染的弹窗同时能优先拿到 Esc。
	contextPanelMu.Lock()
	leaveOpen := cp.leaveOpen
	contextPanelMu.Unlock()
	if leaveOpen {
		renderContextLeaveConfirm(s)
	}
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

// contextBaseButton 是弹窗内不带外观的按钮基座。
func contextBaseButton(key any, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Style(ui.Style{Radius: RadiusSM, Gap: Space2, Align: style.Center})
	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(b, "button-press-scale", b.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		b.Scale(scale, scale)
	}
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
	snap := snapshotContextPanel(s)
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
					title := locale.T("cmpHeaderProjectDocs")
					if snap.global {
						title = locale.T("cmpCtxGlobalMemory")
					}
					ui.Text(title).
						Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
				})

			ui.Spacer()
			// 全局层只有本地记忆后端会读，nmem 后端不提供层切换，面板固定在项目层。
			if snap.layerSwitch {
				index := 0
				if snap.global {
					index = 1
				}
				Segmented("context-layer-switch", &index, []Segment{
					{Label: locale.T("cmpScopeProject")},
					{Label: locale.T("cmpScopeGlobal")},
				}, func(idx int) {
					s.switchContextLayer(idx == 1)
				}).Label(locale.T("cmpCtxTierLabel")).Style(ui.Style{NoShrink: true})
			}

			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Icon:     IconFolderOpen(),
				Text:     locale.T("cmpCtxOpenInFileManager", "name", openInFileManagerName()),
				Disabled: snap.path == "",
				OnClick: func() {
					if snap.path != "" {
						revealContextItem(filepath.Join(snap.path, filepath.FromSlash(projctx.DirName)))
					}
				},
				Variant: ButtonSecondary,
			})

			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:    locale.T("commonDone"),
				OnClick: func() { s.completeContextPanel() },
				Variant: ButtonPrimary,
			})
		}))
}

// renderContextNav 渲染左侧竖排文档目录：四篇标准文档一组，自定义文档一组，新建入口固定在列表底部。
func renderContextNav(s *chatState) {
	snap := snapshotContextPanel(s)
	standard := snap.manifest.Standard()
	customs := snap.manifest.Custom()

	ui.Column().Key("context-nav").
		Label("context-nav").
		Style(ui.Style{Width: style.Px(contextNavWidth), NoShrink: true, Height: style.Fill, Background: ThemeSidebarBg(), Borders: style.Pad(

			0, Hairline, 0, 0), BorderColor: ThemeHairline()}).
		Children(func() {
			ui.ScrollView().Key("context-nav-scroll").
				Label("context-nav-scroll").
				Style(ui.Style{Grow: 1, MinHeight: style.Px(
					0), Width: style.Fill, Padding: style.Pad(

					Space3, Space2)}).
				Children(func() {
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

			ui.Column().Key("context-nav-footer").
				Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(

					Space2), Borders: style.Pad(

					Hairline, 0, 0, 0), BorderColor: ThemeHairline()}).
				Children(func() {
					newBtn := contextBaseButton("context-nav-new-doc-btn", locale.T("cmpCtxNewCustomDoc")).
						Style(ui.Style{Width: style.Fill, Height: style.Px(
							ControlLG), Padding: style.Pad(

							0, Space2)}).
						Tooltip(locale.T("cmpCtxNewCustomDoc"))
					hoverTarget := float32(0)
					if snap.path != "" {
						// TODO(mygo 1.0): .Cursor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						newBtn = newBtn.Cursor(style.CursorPointer)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if newBtn.Hovered() {
							hoverTarget = 1
						}
					}
					var hover float32
					if reduceMotion() {
						// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
						hover = newBtn.Jump("context-nav-new-hover", hoverTarget)
					} else {
						// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
						hover = newBtn.AnimateTo("context-nav-new-hover", hoverTarget, ui.Animation{Duration: DurFast, Ease: EaseSnap})
					}
					if hover > 0 {
						bg := ThemeOverlayHover()
						bg.A = uint8(float32(bg.A)*hover + 0.5)
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						newBtn.Background(bg)
					}
					if snap.path == "" {
						newBtn = newBtn.Disabled(true)
					} else {
						newBtn = newBtn.OnClick(func() { s.requestCreateContextDoc() })
					}
					newBtn.Children(func() {
						ui.Icon(IconPlus()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeAccent()})
						ui.Text(locale.T("cmpCtxNewCustomDoc")).
							Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: style.Weight(
								weightFor(500)), MaxLines: 1, TextColor: ThemeAccent()})
					})
				})
		})
}

func renderContextNavGroup(s *chatState, snap contextPanelSnapshot, key, title string, docs []projctx.DocInfo, emptyText string) {
	ui.Column().Key("context-nav-group-" + key).
		Style(ui.Style{Width: style.Fill, Gap: Space0}).
		Children(func() {
			ui.Row().Key("context-nav-head-" + key).
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					0, Space2, Space1, Space2), Align: style.Center}).
				Children(func() {
					ui.Text(title).
						Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(
							weightFor(600)), TextColor: ThemeTertiaryText()})
				})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(docs) == 0 {
				ui.Text(emptyText).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), Padding: style.Pad(

						Space2)})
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

	// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
	row := ui.Row().Key("context-nav-doc-" + doc.File).
		Style(ui.Style{Width: style.Fill, MinHeight: style.Px(
			ControlLG), Padding: style.Pad(

			Space1, Space2), Radius: RadiusSM, Gap: Space2, Align: style.Center, Cursor: style.CursorPointer}).Focusable().
		KeepFocus().
		Tooltip(tooltip).
		Label(doc.Title)

	hoverTarget, selTarget := float32(0), float32(0)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if selected {
		selTarget = 1
	} else if row.Hovered() {
		hoverTarget = 1
	}
	var hover, sel float32
	if reduceMotion() {
		// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
		hover = row.Jump("context-nav-hover", hoverTarget)
		sel = row.Jump("context-nav-sel", selTarget)
	} else {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		hover = row.AnimateTo("context-nav-hover", hoverTarget, ui.Animation{Duration: DurFast, Ease: EaseSnap})
		sel = row.AnimateTo("context-nav-sel", selTarget, ui.Animation{Duration: DurFast, Ease: EaseSnap})
	}
	if selected {
		hover = 0
	}
	if hover > 0 || sel > 0 {
		bg := ThemeOverlayHover()
		bg.A = uint8(float32(bg.A)*hover + 0.5)
		bg = bg.Mix(ThemeOverlaySelected(), sel)
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(bg)
	}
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
			Style(ui.Style{Grow: 1, MinWidth: style.Px(
				0)}).
			Children(func() {
				titleColor := ThemePrimaryText()
				if !doc.Exists && !selected {
					titleColor = ThemeSecondaryText()
				}
				title := ui.Text(doc.Title).
					Style(ui.Style{FontSize: uiFont(TypeBody), MaxLines: 1, TextColor: titleColor})
				if selected {
					// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					title.FontWeight(weightFor(600))
				}
				ui.Text(doc.File).
					Style(ui.Style{FontSize: uiFont(TypeMicro), MaxLines: 1, TextColor: ThemeTertiaryText()})
			})

		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case hasConflict:
			ui.Box().Key("context-nav-conflict-" + doc.File).
				Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: ThemeDanger(), NoShrink: true})
		case hasDraft:
			ui.Box().Key("context-nav-dirty-" + doc.File).
				Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: ThemeWarning(), NoShrink: true})
		case !doc.Exists:
			ui.Row().Key("context-nav-tpl-" + doc.File).
				Style(ui.Style{Height: style.Px(Space5), Padding: style.Pad(
					0, Space1), Radius: RadiusPill, Background: ThemeOverlayHover(), Align: style.Center, Justify: style.Center, NoShrink: true}).
				Children(func() {
					ui.Text(locale.T("cmpCtxTemplates")).
						Style(ui.Style{FontSize: uiFont(TypeMicro), TextColor: ThemeTertiaryText()})
				})
		}
	})
}

// renderContextModeSwitch 渲染「编辑 / 预览」分段控件。
func renderContextModeSwitch(s *chatState, editing bool) {
	index := 1
	if editing {
		index = 0
	}
	Segmented("context-mode-switch", &index, []Segment{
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
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space3, contextModalPadding), Gap: Space4, Align: style.Center, Background: ThemeDanger().Alpha(0.12)}).
		Children(func() {
			ui.Icon(IconOctagonAlert()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeDanger()})
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(msg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: style.Px(0)}).Shrink(1)
			ui.Spacer()
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxReloadFromDisk"),
				OnClick: func() { s.reloadContextDoc() },
				Variant: ButtonSecondary,
			}).Style(ui.Style{NoShrink: true})
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxOverwriteDisk"),
				OnClick: func() { s.overwriteContextDoc() },
				Variant: ButtonDanger,
			}).Style(ui.Style{NoShrink: true})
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
	c := ui.Current()
	snap := snapshotContextPanel(s)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if snap.selected == "" {
		ui.Column().Key("context-doc-empty").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill, Align: style.Center, Justify: style.Center}).Children(func() {
			ui.Text(locale.T("cmpCtxSelectDoc")).Style(ui.Style{TextColor: ThemeSecondaryText()})
		})
		if snap.creating {
			renderContextCreateDialog(s, snap.newName)
		}
		return
	}
	doc, ok := snap.manifest.Find(snap.selected)
	if !ok {
		doc = projctx.DocInfo{
			Name:     projctx.TitleOf(snap.selected),
			File:     snap.selected,
			Title:    projctx.TitleOf(snap.selected),
			Subtitle: locale.T("cmpCtxCustomDocsSubtitle"),
			Icon:     projctx.IconFile,
		}
	}
	filePath := filepath.Join(snap.path, filepath.FromSlash(doc.RelativePath()))

	ui.Column().Key("context-doc-view").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill}).Children(func() {
		renderContextDocDetails(s, snap, doc, filePath)
		if len(snap.headings) > 0 {
			renderContextHeadingBar(s, snap)
		}

		draft := snap.draft
		ui.Column().Key("context-doc-body").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Padding: style.Pad(contextModalPadding)}).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if snap.editing {
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep draft in a *ui.Signal and pass it
				// TODO(mygo 1.0): a BorderWidth of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own BorderWidth stays
				// TODO(mygo 1.0): .OnChange is not in 1.0: see docs/ui/migration.md
				ta := ui.TextArea(&draft).Key("context-editor-textarea-" + doc.File).
					Label(locale.T("cmpCtxContentLabel")).
					Style(ui.Style{Grow: 1, Width: style.Fill, FontSize: uiFont(TypeFootnote), Font: "monospace", LineHeight: 1.4, TextColor: ThemePrimaryText(), Background: style.Transparent, Padding: style.Pad(

						0)}).
					OnChange(func() { s.editContextDraft(draft) }).
					AutoFocus()
				if offset, ok := s.consumeContextEditorJump(draft); ok {
					ta.Focus().SetTextSelection(offset, offset)
				}
			} else {
				mdOpts, scrollState := contextPreviewMarkdownOpts(s, filePath, snap)
				scroll := ui.ScrollView().Key("context-preview-scroll").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
				if scrollState != nil {
					scroll = scroll.TrackScroll(scrollState)
				}
				scroll.Children(func() {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					markdown.View(c.Key("context-markdown-"+doc.File), draft, mdOpts)
				})
			}
		})

		if snap.creating {
			renderContextCreateDialog(s, snap.newName)
		}
	})
}

func renderContextHeadingBar(s *chatState, snap contextPanelSnapshot) {
	ui.Row().Key("context-heading-bar").
		Label("context-heading-bar").
		Style(ui.Style{Width: style.Fill, NoShrink: true, Background: ThemeSidebarBg(), Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeHairline()}).
		Children(func() {
			// TODO(mygo 1.0): ui.ScrollHorizontal is not in 1.0: see docs/ui/migration.md
			ui.ScrollHorizontal().Key("context-heading-scroll").
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					Space2, contextModalPadding)}).
				Children(func() {
					ui.Row().Key("context-heading-row").
						Style(ui.Style{Gap: Space1, Align: style.Center}).
						Children(func() {
							// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							for i, h := range snap.headings {
								idx := i
								active := snap.jumpHeadingIdx == i
								btn := contextBaseButton(fmt.Sprintf("context-heading-btn-%d", i), h.title).
									Style(ui.Style{Height: style.Px(ControlXS), Padding: style.Pad(
										0, Space2), Radius: RadiusPill, NoShrink: true, Cursor: style.CursorPointer}).
									OnClick(func() { s.jumpToContextHeading(idx) })
								hoverTarget, activeTarget := float32(0), float32(0)
								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								if active {
									activeTarget = 1
								} else if btn.Hovered() {
									hoverTarget = 1
								}
								var hover, act float32
								if reduceMotion() {
									// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
									hover = btn.Jump("context-heading-hover", hoverTarget)
									act = btn.Jump("context-heading-active", activeTarget)
								} else {
									// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
									hover = btn.AnimateTo("context-heading-hover", hoverTarget, ui.Animation{Duration: DurFast, Ease: EaseSnap})
									act = btn.AnimateTo("context-heading-active", activeTarget, ui.Animation{Duration: DurFast, Ease: EaseSnap})
								}
								if active {
									hover = 0
								}
								if hover > 0 || act > 0 {
									bg := ThemeOverlayHover()
									bg.A = uint8(float32(bg.A)*hover + 0.5)
									bg = bg.Mix(ThemeAccentSubtle(), act)
									// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									btn.Background(bg)
								}
								textColor := ThemeSecondaryText()
								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								if active {
									textColor = ThemeAccent()
								} else if btn.Hovered() {
									textColor = ThemePrimaryText()
								}
								btn.Children(func() {
									t := ui.Text(h.title).
										Style(ui.Style{FontSize: uiFont(TypeCaption), MaxLines: 1, TextColor: textColor})
									if active {
										// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										t.FontWeight(weightFor(600))
									}
								})
							}
						})
				})
		})
}

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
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
	scrollState := &cp.previewScroll
	contextPanelMu.Unlock()

	applyDocMarkdownTheme(s, opts, TypeBody)
	if s != nil {
		installMarkdownHooksWithBaseDir(opts, s, baseDir)
	}
	if snap.jumpSeq > 0 && snap.jumpHeadingIdx >= 0 {
		targetIdx := snap.jumpHeadingIdx
		opts.Anchor = fmt.Sprintf("h2-%d", targetIdx)
		opts.AnchorVersion = snap.jumpSeq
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
		opts.Anchor = ""
		opts.AnchorVersion = 0
		opts.AnchorBlock = nil
	}
	return opts, scrollState
}

// renderContextDocDetails 渲染 40 高的文档详情行：文件名 • 副标题、已保存徽标、外部编辑、
// 「编辑 / 预览」分段控件、Spinner、保存。
func renderContextDocDetails(s *chatState, snap contextPanelSnapshot, doc projctx.DocInfo, filePath string) {
	saveBg := ThemeHover()
	saveText := ThemeSecondaryText()
	if snap.dirty || snap.conflict {
		saveBg = ThemeAccent()
		saveText = ThemeOnAccent()
	}

	ui.Row().Key("context-doc-details").
		Style(ui.Style{Height: style.Px(contextDocRowHeight), Width: style.Fill, Padding: style.Pad(

			0, contextModalPadding), Gap: Space3, Align: style.Center, Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder()}).
		Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Row().Key("context-doc-details-title").
				Style(ui.Style{Align: style.Center, Gap: Space2, Grow: 1, MinWidth: style.Px(

					0)}).Shrink(1).
				Children(func() {
					ui.Text(doc.File).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 700, Font: "monospace", MaxLines: 1, NoShrink: true, TextColor: ThemePrimaryText()})
					ui.Text("•").Style(ui.Style{FontSize: uiFont(TypeFootnote), NoShrink: true, TextColor: ThemeSecondaryText()})
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(doc.Subtitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, MinWidth: style.Px(

							0), TextColor: ThemeSecondaryText()}).Shrink(1)

				})

			if snap.showSaved {
				Capsule(CapsuleProps{
					Key:  "context-saved-badge",
					Text: locale.T("cmpCtxSaved"),
					Icon: IconCheck(),
					Tone: ToneSuccess,
					Size: ControlXS,
				})
			}

			// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
			IconButton(IconButtonProps{
				Icon:  IconSquarePen(),
				Label: locale.T("cmpCtxOpenInEditor"),
				OnClick: func() {
					if filePath != "" {
						openContextDocInEditor(s, filePath)
					}
				},
				Variant: ButtonGhost,
			})

			if snap.saving {
				LoadingIndicator(nil, "", IconSM)
			}

			renderContextModeSwitch(s, snap.editing)

			b := contextBaseButton("context-save-btn", locale.T("commonSave")).
				Style(ui.Style{Height: style.Px(ControlSM), Padding: style.Pad(
					0, Space4), NoShrink: true, Background: saveBg})
			if snap.saving || !snap.dirty || snap.conflict {
				b = b.Disabled(true)
			} else {
				b = b.OnClick(func() { s.saveContextDoc() })
			}
			b.Children(func() {
				ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: saveText})
				ui.Text(locale.T("commonSave")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: saveText})
			})
		})
}

// renderContextLeaveConfirm 在有未保存修改时，切换文档或关闭弹窗前弹出「保存 / 放弃 / 取消」。
// 用统一的三态确认弹窗（安全态）：「保存并离开」是主按钮，Enter 即保存；Esc 取消。
func renderContextLeaveConfirm(s *chatState) {
	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragContextLeave,
		Open:         true,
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
func renderContextCreateDialog(s *chatState, initial string) {
	c := ui.Current()
	name := initial
	errMsg := snapshotContextPanel(s).err
	open := true
	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragContextCreate, 360, contextCreateDialogHeight, 360, 160, winW, winH)
	Sheet(SheetProps{Key: modalDragContextCreate, CardKey: "context-create-card", Label: "context-create-card", Open: &open, Width: width, Height: height}, func() {
		ui.Column().
			Style(ui.Style{Width: style.Fill, Grow: 1, Padding: style.Pad(
				Space5), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragContextCreate, ui.Row().Key("context-create-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("cmpCtxNewCustomDoc")).Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))
				TextField(TextFieldProps{Key: "context-new-name", Value: &name, Label: locale.T("cmpCtxDocNameLabel"), Placeholder: "api-spec.md", FillWidth: true, AutoFocus: true, OnChange: func(value string) {
					cp := getContextPanelState(s)
					if cp == nil {
						return
					}
					contextPanelMu.Lock()
					cp.newName = value
					contextPanelMu.Unlock()
				}})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if errMsg != "" {
					ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Width: style.Fill})
				}
				FormActions("context-create-actions", func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text: locale.T("commonCancel"),
						OnClick: func() {
							modalDragReset(modalDragContextCreate)
							s.cancelCreateContextDoc()
						},
						Variant: ButtonSecondary,
					})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text: locale.T("cmpCtxCreate"),
						OnClick: func() {
							modalDragReset(modalDragContextCreate)
							s.createContextDoc()
						},
						Variant: ButtonPrimary,
					})
				})
				modalResizeGripsMin(modalDragContextCreate, width, height, 360, 160)
			})
	})
	if !open {
		modalDragReset(modalDragContextCreate)
		s.cancelCreateContextDoc()
	}
}
