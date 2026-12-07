package mcodeui

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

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

// contextPanelRenderHook 在上下文面板动态区块重建时供测试统计次数，正式运行始终为 nil。
var contextPanelRenderHook func()

// renderContextModal 在根层挂载项目文档弹窗（760×600，居中卡片）。
func renderContextModal(s *chatState) {
	cp := getContextPanelState(s)
	if cp == nil {
		return
	}
	snapSig := s.contextPanelSignal()
	openMemo := ui.NewMemo(func() bool {
		return snapSig.Get().open
	})
	bannerMemo := ui.NewMemo(func() contextBannerKey {
		snap := snapSig.Get()
		return contextBannerKey{
			conflict:    snap.conflict,
			conflictMsg: snap.conflictMsg,
			errMsg:      snap.err,
			creating:    snap.creating,
		}
	})
	initOpen := snapSig.Peek().open
	openSig := ui.NewSignal(initOpen)
	ui.Watch(openMemo.Get, func(on, _ bool) {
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
			if snapshotContextPanel(s).open {
				openSig.Set(true)
			}
		}
	})

	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragContextPanel, CardKey: "context-modal-card", Label: "context-modal-card", Open: openSig}, func() {
		sheetDim := func() (float32, float32) {
			sz := winSize.Get()
			return modalResizeSheetContentSize(modalDragContextPanel, min(ContextPanelWidth, sz.Width-80), min(ContextPanelHeight, sz.Height-80), min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
		}
		ui.Column().
			Style(
				style.Width(func() float32 { w, _ := sheetDim(); return w }),
				style.Height(func() float32 { _, h := sheetDim(); return h }),
				style.Overflow(style.Clip),
			).
			Children(func() {
				// 与命令面板一致，弹窗打开时也在此处理 ⇧⌘K 关闭。
				ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyK, func() {
					s.toggleContextPanel()
				})
				renderContextHeader(s)
				ui.Dynamic(func() {
					if contextPanelRenderHook != nil {
						contextPanelRenderHook()
					}
					b := bannerMemo.Get()
					renderContextConflictBanner(s, b.conflict, b.conflictMsg)
					if b.errMsg != "" && !b.conflict && !b.creating {
						renderContextErrorBanner(s, b.errMsg)
					}
				})
				ui.Row().Key("context-body").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Background(ThemeSurfaceMain)).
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
		publishContextPanel(s)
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
func contextBaseButtonStyle() style.Attr {
	pressed := motionPressScale(true)
	return style.Of(
		style.Radius(RadiusSM),
		style.Gap(Space2),
		style.Align(style.Center),
		style.Pressed(pressed), motionPressScale(false),
	)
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
	open           bool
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

type contextBannerKey struct {
	conflict    bool
	conflictMsg string
	errMsg      string
	creating    bool
}

type contextNavKey struct {
	path      string
	section   string
	dirty     bool
	conflict  bool
	manifest  projctx.Manifest
	draftRefs map[string]bool
}

type contextSaveBtnState struct {
	saving   bool
	dirty    bool
	conflict bool
}

func contextPanelSnapshotEqual(a, b contextPanelSnapshot) bool {
	return a.open == b.open &&
		a.path == b.path &&
		a.global == b.global &&
		a.layerSwitch == b.layerSwitch &&
		a.section == b.section &&
		a.selected == b.selected &&
		a.editing == b.editing &&
		a.draft == b.draft &&
		a.dirty == b.dirty &&
		a.conflict == b.conflict &&
		a.conflictMsg == b.conflictMsg &&
		a.err == b.err &&
		a.showSaved == b.showSaved &&
		a.saving == b.saving &&
		a.leaveOpen == b.leaveOpen &&
		a.leaveClos == b.leaveClos &&
		a.creating == b.creating &&
		a.newName == b.newName &&
		a.loading == b.loading &&
		a.jumpHeadingIdx == b.jumpHeadingIdx &&
		a.jumpSeq == b.jumpSeq &&
		slices.Equal(a.manifest.Docs, b.manifest.Docs) &&
		slices.Equal(a.headings, b.headings) &&
		maps.Equal(a.draftRefs, b.draftRefs)
}

func contextNavKeyEqual(a, b contextNavKey) bool {
	return a.path == b.path &&
		a.section == b.section &&
		a.dirty == b.dirty &&
		a.conflict == b.conflict &&
		slices.Equal(a.manifest.Docs, b.manifest.Docs) &&
		maps.Equal(a.draftRefs, b.draftRefs)
}

func snapshotContextPanelLocked(cp *contextPanelState, layerSwitch bool) contextPanelSnapshot {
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
	manifest := cp.manifest
	manifest.Docs = slices.Clone(cp.manifest.Docs)
	return contextPanelSnapshot{
		open:           cp.open,
		path:           activePath,
		global:         cp.global,
		layerSwitch:    layerSwitch,
		section:        cp.section,
		selected:       cp.selected,
		manifest:       manifest,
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
		headings:       slices.Clone(cp.headings),
		jumpHeadingIdx: cp.jumpHeadingIdx,
		jumpSeq:        cp.jumpSeq,
		draftRefs:      draftRefs,
	}
}

func (s *chatState) contextPanelSignal() *ui.Signal[contextPanelSnapshot] {
	cp := getContextPanelState(s)
	if cp == nil {
		return ui.NewSignalFunc(contextPanelSnapshot{jumpHeadingIdx: -1}, contextPanelSnapshotEqual)
	}
	layerSwitch := s.client != nil && s.client.MemoryBackend() == config.MemoryBackendLocal
	contextPanelMu.Lock()
	sig := cp.snapSig
	if sig == nil {
		snap := snapshotContextPanelLocked(cp, layerSwitch)
		sig = ui.NewSignalFunc(snap, contextPanelSnapshotEqual)
		cp.snapSig = sig
	}
	contextPanelMu.Unlock()
	return sig
}

func publishContextPanel(s *chatState) {
	if s == nil {
		return
	}
	layerSwitch := s.client != nil && s.client.MemoryBackend() == config.MemoryBackendLocal
	contextPanelMu.Lock()
	cp := contextPanelStates[s]
	if cp == nil || cp.closed || cp.snapSig == nil {
		contextPanelMu.Unlock()
		return
	}
	snap := snapshotContextPanelLocked(cp, layerSwitch)
	sig := cp.snapSig
	cp.pubSeq++
	seq := cp.pubSeq
	contextPanelMu.Unlock()
	postFileManagerUI(s, nil, func() {
		contextPanelMu.Lock()
		stale := cp.closed || cp.snapSig != sig || cp.pubSeq != seq
		contextPanelMu.Unlock()
		if stale {
			return
		}
		sig.Set(snap)
	})
}

func snapshotContextPanel(s *chatState) contextPanelSnapshot {
	cp := getContextPanelState(s)
	if cp == nil {
		return contextPanelSnapshot{jumpHeadingIdx: -1}
	}
	layerSwitch := s.client != nil && s.client.MemoryBackend() == config.MemoryBackendLocal
	contextPanelMu.Lock()
	defer contextPanelMu.Unlock()
	return snapshotContextPanelLocked(cp, layerSwitch)
}

// renderContextHeader 渲染头部（56 高）：图标块、标题与副标题、Finder 与「完成」。
func renderContextHeader(s *chatState) {
	snapSig := s.contextPanelSignal()
	globalMemo := ui.NewMemo(func() bool {
		return snapSig.Get().global
	})
	layerSwitchMemo := ui.NewMemo(func() bool {
		return snapSig.Get().layerSwitch
	})
	noPathMemo := ui.NewMemo(func() bool {
		return snapSig.Get().path == ""
	})
	// 标题行同时是弹窗的拖拽把手。
	modalDragHandle(modalDragContextPanel, ui.Row().Key("context-modal-header").
		Style(style.Height(panelHeaderHeight), style.Width(style.Fill), style.Padding(0, contextModalPadding), style.Gap(Space4), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("context-header-icon").
				Style(style.Width(ControlLG), style.Height(ControlLG), style.Radius(RadiusMD), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent.Alpha(0.18))).
				Children(func() {
					ui.Icon(IconBookOpen()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Accent))
				})

			ui.Column().Key("context-header-titles").
				Style(style.Justify(style.Center)).
				Children(func() {
					ui.Text(func() string {
						if globalMemo.Get() {
							return locale.T("cmpCtxGlobalMemory")
						}
						return locale.T("cmpHeaderProjectDocs")
					}).Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				})

			ui.Spacer()
			// 全局层只有本地记忆后端会读，nmem 后端不提供层切换，面板固定在项目层。
			ui.Show(layerSwitchMemo, func() {
				initIndex := 0
				if snapSig.Peek().global {
					initIndex = 1
				}
				indexSig := ui.NewSignal(initIndex)
				ui.Watch(func() int {
					if globalMemo.Get() {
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
				}).Label(locale.T("cmpCtxTierLabel")).Style(style.NoShrink(true))
			})

			Button(ButtonOpts{
				Icon:     IconFolderOpen(),
				Text:     locale.T("cmpCtxOpenInFileManager", "name", openInFileManagerName()),
				Disabled: noPathMemo.Get,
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
	snapSig := s.contextPanelSignal()
	navMemo := ui.NewMemoFunc(func() contextNavKey {
		snap := snapSig.Get()
		return contextNavKey{
			path:      snap.path,
			section:   snap.section,
			dirty:     snap.dirty,
			conflict:  snap.conflict,
			manifest:  snap.manifest,
			draftRefs: snap.draftRefs,
		}
	}, contextNavKeyEqual)
	noPathMemo := ui.NewMemo(func() bool {
		return snapSig.Get().path == ""
	})
	ui.Column().Key("context-nav").
		Label("context-nav").
		Style(style.Width(contextNavWidth), style.NoShrink(true), style.Height(style.Fill), style.Background(style.Palette.Background), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.BorderWidth(0, Hairline, 0, 0)).
		Children(func() {
			ui.ScrollView().Key("context-nav-scroll").
				Label("context-nav-scroll").
				Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space3, Space2)).
				Children(func() {
					ui.Column().Key("context-nav-groups").
						Style(style.Width(style.Fill), style.Gap(Space4)).
						Children(func() {
							ui.Column().Key("context-nav-group-standard").
								Style(style.Width(style.Fill), style.Gap(Space0)).
								Children(func() {
									ui.Dynamic(func() {
										if contextPanelRenderHook != nil {
											contextPanelRenderHook()
										}
										nav := navMemo.Get()
										renderContextNavGroupBody(s, nav, "standard", locale.T("cmpCtxStandardDocs"), nav.manifest.Standard(), locale.T("cmpCtxNoProjectLinked"))
									})
								})
							ui.Column().Key("context-nav-group-custom").
								Style(style.Width(style.Fill), style.Gap(Space0)).
								Children(func() {
									ui.Dynamic(func() {
										if contextPanelRenderHook != nil {
											contextPanelRenderHook()
										}
										nav := navMemo.Get()
										emptyCustom := locale.T("cmpCtxNoCustomDocs")
										if nav.path == "" {
											emptyCustom = "—"
										}
										renderContextNavGroupBody(s, nav, "custom", locale.T("cmpCtxCustomDocs"), nav.manifest.Custom(), emptyCustom)
									})
								})
						})
				})

			ui.Column().Key("context-nav-footer").
				Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(Space2), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.BorderWidth(Hairline, 0, 0, 0)).
				Children(func() {
					hasPath := func() bool { return !noPathMemo.Get() }
					newBtn := contextBaseButton("context-nav-new-doc-btn", locale.T("cmpCtxNewCustomDoc")).
						Style(
							contextBaseButtonStyle(),
							style.Width(style.Fill),
							style.Height(ControlLG),
							style.Padding(0, Space2),
							motionFeedback(),
							style.When(hasPath, style.Of(
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
							)),
						).
						Tooltip(locale.T("cmpCtxNewCustomDoc")).
						Disabled(noPathMemo.Get).
						OnClick(func() {
							if snapshotContextPanel(s).path != "" {
								s.requestCreateContextDoc()
							}
						})
					newBtn.Children(func() {
						ui.Icon(IconPlus()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
						ui.Text(locale.T("cmpCtxNewCustomDoc")).
							Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(style.Weight(weightFor(500))), style.SingleLine(true), style.TextColor(style.Palette.Accent))
					})
				})
		})
}

func renderContextNavGroupBody(s *chatState, nav contextNavKey, key, title string, docs []projctx.DocInfo, emptyText string) {
	ui.Column().
		Style(style.Width(style.Fill), style.Gap(Space0)).
		Children(func() {
			ui.Row().Key("context-nav-head-"+key).
				Style(style.Width(style.Fill), style.Padding(0, Space2, Space1, Space2), style.Align(style.Center)).
				Children(func() {
					ui.Text(title).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemeTertiaryText))
				})
			if len(docs) == 0 {
				ui.Text(emptyText).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.Padding(Space2))
				return
			}
			for _, doc := range docs {
				renderContextNavRow(s, nav, doc)
			}
		})
}

func renderContextNavRow(s *chatState, nav contextNavKey, doc projctx.DocInfo) {
	ref := contextDocRef(doc)
	selected := nav.section == ref
	hasDraft := (selected && nav.dirty) || nav.draftRefs[ref]
	hasConflict := selected && nav.conflict

	tooltip := doc.Subtitle
	if !doc.Standard {
		tooltip = doc.RelativePath()
	}

	row := ui.Row().Key("context-nav-doc-"+doc.File).
		Style(
			style.Width(style.Fill),
			style.MinHeight(ControlLG),
			style.Padding(Space1, Space2),
			style.Radius(RadiusSM),
			style.Gap(Space2),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			motionFeedback(),
			style.When(func() bool { return selected }, style.Background(style.Palette.Text.Alpha(0.10))),
			style.When(func() bool { return !selected }, style.Hover(style.Background(style.Palette.Text.Alpha(0.05)))),
		).Focusable().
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
		ui.Icon(mapContextIcon(doc.Icon)).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(iconColor))

		ui.Column().Key("context-nav-main-"+doc.File).
			Style(style.Grow(1), style.MinWidth(0)).
			Children(func() {
				titleColor := ThemePrimaryText()
				if !doc.Exists && !selected {
					titleColor = ThemeSecondaryText()
				}
				titleStyle := style.Of(style.FontSize(uiFontBind(TypeBody)), style.SingleLine(true), style.TextColor(titleColor))
				if selected {
					titleStyle = style.Of(titleStyle, style.FontWeight(style.Weight(weightFor(600))))
				}
				ui.Text(doc.Title).Style(titleStyle)
				ui.Text(doc.File).
					Style(style.FontSize(uiFontBind(TypeMicro)), style.SingleLine(true), style.TextColor(ThemeTertiaryText))
			})

		switch {
		case hasConflict:
			ui.Box().Key("context-nav-conflict-"+doc.File).
				Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Danger), style.NoShrink(true))
		case hasDraft:
			ui.Box().Key("context-nav-dirty-"+doc.File).
				Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Warning), style.NoShrink(true))
		case !doc.Exists:
			ui.Row().Key("context-nav-tpl-"+doc.File).
				Style(style.Height(Space5), style.Padding(0, Space1), style.Radius(RadiusPill), style.Background(style.Palette.SurfaceHover), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					ui.Text(locale.T("cmpCtxTemplates")).
						Style(style.FontSize(uiFontBind(TypeMicro)), style.TextColor(ThemeTertiaryText))
				})
		}
	})
}

// renderContextModeSwitch 渲染「编辑 / 预览」分段控件。
func renderContextModeSwitch(s *chatState, editing bool) {
	snapSig := s.contextPanelSignal()
	editingMemo := ui.NewMemo(func() bool {
		return snapSig.Get().editing
	})
	initIndex := 1
	if editing {
		initIndex = 0
	}
	indexSig := ui.NewSignal(initIndex)
	ui.Watch(func() int {
		if editingMemo.Get() {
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
			publishContextPanel(s)
		}
		s.invalidate()
	}).Label(locale.T("cmpCtxEditOrPreview")).Style(style.NoShrink(true))
}

// renderContextConflictBanner 渲染并发冲突横幅（danger 12% 背景）。
func renderContextConflictBanner(s *chatState, conflict bool, msg string) {
	if !conflict {
		return
	}
	if msg == "" {
		msg = locale.T("cmpCtxConflictMsg")
	}
	ui.Row().Key("context-conflict-banner").
		Style(style.Width(style.Fill), style.Padding(Space3, contextModalPadding), style.Gap(Space4), style.Align(style.Center), style.Background(style.Palette.Danger.Alpha(0.12))).
		Children(func() {
			ui.Icon(IconOctagonAlert()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Danger))
			ui.Text(msg).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MinWidth(0))
			ui.Spacer()
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxReloadFromDisk"),
				OnClick: func() { s.reloadContextDoc() },
				Variant: ButtonSecondary,
			}).Key("context-conflict-reload-btn").Style(style.NoShrink(true))
			Button(ButtonOpts{
				Text:    locale.T("cmpCtxOverwriteDisk"),
				OnClick: func() { s.overwriteContextDoc() },
				Variant: ButtonDanger,
			}).Key("context-conflict-overwrite-btn").Style(style.NoShrink(true))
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
	snapSig := s.contextPanelSignal()
	selectedMemo := ui.NewMemo(func() string {
		return snapSig.Get().selected
	})
	hasHeadingsMemo := ui.NewMemo(func() bool {
		return len(snapSig.Get().headings) > 0
	})
	bodyKeyMemo := ui.NewMemo(func() string {
		snap := snapSig.Get()
		return fmt.Sprintf("%s\x00%v\x00%s", snap.selected, snap.editing, snap.path)
	})
	draftMemo := ui.NewMemo(func() string {
		return snapSig.Get().draft
	})
	jumpSeqMemo := ui.NewMemo(func() uint64 {
		return snapSig.Get().jumpSeq
	})
	ui.Dynamic(func() {
		if contextPanelRenderHook != nil {
			contextPanelRenderHook()
		}
		selected := selectedMemo.Get()
		if selected == "" {
			ui.Column().Key("context-doc-empty").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(locale.T("cmpCtxSelectDoc")).Style(style.TextColor(style.Palette.TextMuted))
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

		ui.Column().Key("context-doc-view-"+selected).Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
			renderContextDocDetails(s, doc, filePath)
			ui.Show(hasHeadingsMemo, func() {
				renderContextHeadingBar(s)
			})

			ui.Column().Key("context-doc-body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(contextModalPadding)).Children(func() {
				ui.Dynamic(func() {
					if contextPanelRenderHook != nil {
						contextPanelRenderHook()
					}
					_ = bodyKeyMemo.Get()
					snap := snapshotContextPanel(s)
					curFilePath := filepath.Join(snap.path, filepath.FromSlash(doc.RelativePath()))
					if snap.editing {
						draftSig := ui.NewSignal(snap.draft)
						lastSynced := snap.draft
						ui.Watch(draftMemo.Get, func(d, _ string) {
							if d != lastSynced {
								lastSynced = d
								if draftSig.Peek() != d {
									draftSig.Set(d)
								}
							}
						})
						watchChange(draftSig.Get, func(d, _ string) {
							if d == lastSynced {
								return
							}
							lastSynced = d
							s.editContextDraft(d)
							s.invalidate()
						})
						ta := ui.TextArea(draftSig)
						ta.AutoFocus().
							Key("context-editor-textarea-"+doc.File).
							Label(locale.T("cmpCtxContentLabel")).
							Style(
								style.Grow(1), style.Width(style.Fill), style.FontSize(uiFontBind(TypeFootnote)), style.Font("monospace"), style.LineHeight(1.4),
								style.TextColor(style.Palette.Text), style.Background(style.Transparent), style.BorderColor(style.Transparent), style.Padding(0),
							)
						ui.Effect(func() {
							_ = jumpSeqMemo.Get()
							if offset, ok := s.consumeContextEditorJump(draftSig.Peek()); ok {
								ta.Focus()
								ta.SetTextSelection(offset, offset)
							}
						})
					} else {
						scrollState := contextPreviewScrollState(s)
						scroll := ui.ScrollView().Key("context-preview-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
						if scrollState != nil {
							scroll = scroll.TrackScroll(scrollState)
						}
						scroll.Children(func() {
							var mdView *markdown.ViewElement
							themedMarkdownBlock(func() {
								curOpts, _ := contextPreviewMarkdownOpts(s, curFilePath, snap)
								mdView = markdown.View(draftMemo.Get, curOpts)
								mdView.Key("context-markdown-" + doc.File)
							})
							ui.Watch(jumpSeqMemo.Get, func(seq, _ uint64) {
								if seq == 0 || mdView == nil {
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
	snapSig := s.contextPanelSignal()
	headingsListMemo := ui.NewMemoFunc(func() []contextDocHeading {
		return snapSig.Get().headings
	}, slices.Equal)
	jumpIdxMemo := ui.NewMemo(func() int {
		return snapSig.Get().jumpHeadingIdx
	})
	type indexedHeading struct {
		index   int
		heading contextDocHeading
	}
	itemsMemo := ui.NewMemoFunc(func() []indexedHeading {
		headings := headingsListMemo.Get()
		out := make([]indexedHeading, len(headings))
		for i, h := range headings {
			out[i] = indexedHeading{index: i, heading: h}
		}
		return out
	}, slices.Equal)
	ui.Row().Key("context-heading-bar").
		Label("context-heading-bar").
		Style(style.Width(style.Fill), style.NoShrink(true), style.Background(style.Palette.Background), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("context-heading-scroll").
				Style(style.Width(style.Fill), style.Overflow(style.ScrollX), style.Padding(Space2, contextModalPadding)).
				Children(func() {
					ui.Row().Key("context-heading-row").
						Style(style.Gap(Space1), style.Align(style.Center)).
						Children(func() {
							ui.For(itemsMemo, func(item indexedHeading) int { return item.index }, func(item indexedHeading) {
								idx := item.index
								heading := item.heading
								active := func() bool { return jumpIdxMemo.Get() == idx }
								btn := contextBaseButton(fmt.Sprintf("context-heading-btn-%d", idx), heading.title).
									Group().
									Style(
										contextBaseButtonStyle(),
										style.Height(ControlXS),
										style.Padding(0, Space2),
										style.Radius(RadiusPill),
										style.NoShrink(true),
										style.Cursor(style.CursorPointer),
										motionFeedback(),
										style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
										style.When(active, style.Background(style.Palette.Accent.Alpha(0.12))),
									).
									OnClick(func() { s.jumpToContextHeading(idx) })
								btn.Children(func() {
									ui.Text(heading.title).Style(
										style.FontSize(uiFontBind(TypeCaption)),
										style.SingleLine(true),
										style.TextColor(style.Palette.TextMuted),
										style.GroupHover(style.TextColor(style.Palette.Text)),
										style.When(active, style.Of(
											style.TextColor(style.Palette.Accent),
											style.FontWeight(style.Weight(weightFor(600))),
										)),
									)
								})
							})
						})
				})
		})
}

func contextPreviewScrollState(s *chatState) *ui.ScrollState {
	cp := getContextPanelState(s)
	if cp == nil {
		return nil
	}
	contextPanelMu.Lock()
	if cp.previewScroll == nil {
		cp.previewScroll = ui.NewScrollState()
	}
	scrollState := cp.previewScroll
	contextPanelMu.Unlock()
	return scrollState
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
	if cp.previewScroll == nil {
		cp.previewScroll = ui.NewScrollState()
	}
	scrollState := cp.previewScroll
	contextPanelMu.Unlock()

	applyDocMarkdownTheme(s, opts, TypeBody)
	if s != nil {
		installMarkdownHooksWithBaseDir(opts, s, baseDir)
	}
	if snap.jumpSeq > 0 && snap.jumpHeadingIdx >= 0 {
		targetIdx := snap.jumpHeadingIdx
		opts.Anchor = func() string { return fmt.Sprintf("h2-%d", targetIdx) }
	} else {
		opts.Anchor = nil
	}
	opts.AnchorBlock = func(d *parser.Document, anchor string) int {
		var targetIdx int
		if _, err := fmt.Sscanf(anchor, "h2-%d", &targetIdx); err != nil || targetIdx < 0 {
			return -1
		}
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
	return opts, scrollState
}

// renderContextDocDetails 渲染 40 高的文档详情行：文件名 • 副标题、已保存徽标、外部编辑、
// 「编辑 / 预览」分段控件、Spinner、保存。
func renderContextDocDetails(s *chatState, doc projctx.DocInfo, filePath string) {
	snapSig := s.contextPanelSignal()
	showSavedMemo := ui.NewMemo(func() bool {
		return snapSig.Get().showSaved
	})
	savingMemo := ui.NewMemo(func() bool {
		return snapSig.Get().saving
	})
	saveBtnMemo := ui.NewMemo(func() contextSaveBtnState {
		snap := snapSig.Get()
		return contextSaveBtnState{
			saving:   snap.saving,
			dirty:    snap.dirty,
			conflict: snap.conflict,
		}
	})
	ui.Row().Key("context-doc-details").
		Style(style.Height(contextDocRowHeight), style.Width(style.Fill), style.Padding(0, contextModalPadding), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("context-doc-details-title").
				Style(style.Align(style.Center), style.Gap(Space2), style.Grow(1), style.MinWidth(0)).
				Children(func() {
					ui.Text(doc.File).
						Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(700), style.Font("monospace"), style.SingleLine(true), style.NoShrink(true), style.TextColor(style.Palette.Text))
					ui.Text("•").Style(style.FontSize(uiFontBind(TypeFootnote)), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
					ui.Text(doc.Subtitle).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))
				})

			ui.Show(showSavedMemo, func() {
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

			ui.Show(savingMemo, func() {
				LoadingIndicator(nil, "", IconSM)
			})

			renderContextModeSwitch(s, snapSig.Peek().editing)

			canSave := func() bool {
				st := saveBtnMemo.Get()
				return !st.saving && st.dirty && !st.conflict
			}
			saveColor := func() style.Color {
				st := saveBtnMemo.Get()
				if st.dirty || st.conflict {
					return ThemeOnAccent()
				}
				return ThemeSecondaryText()
			}
			b := contextBaseButton("context-save-btn", locale.T("commonSave")).
				Style(
					contextBaseButtonStyle(),
					style.Height(ControlSM),
					style.Padding(0, Space4),
					style.NoShrink(true),
					style.Background(func() style.Color {
						st := saveBtnMemo.Get()
						if st.dirty || st.conflict {
							return ThemeAccent()
						}
						return ThemeHover()
					}),
				).
				Disabled(func() bool { return !canSave() }).
				OnClick(func() {
					cur := snapshotContextPanel(s)
					if !cur.saving && cur.dirty && !cur.conflict {
						s.saveContextDoc()
					}
				})
			b.Children(func() {
				ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(func() style.Color { return saveColor() }))
				ui.Text(locale.T("commonSave")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(func() style.Color { return saveColor() }))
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
	snapSig := s.contextPanelSignal()
	leaveOpenMemo := ui.NewMemo(func() bool {
		snap := snapSig.Get()
		return snap.open && snap.leaveOpen
	})
	initLeave := snapSig.Peek()
	leaveSig := ui.NewSignal(initLeave.open && initLeave.leaveOpen)
	ui.Watch(leaveOpenMemo.Get, func(on, _ bool) {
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
	snapSig := s.contextPanelSignal()
	creatingMemo := ui.NewMemo(func() bool {
		return snapSig.Get().creating
	})
	newNameMemo := ui.NewMemo(func() string {
		return snapSig.Get().newName
	})
	errMemo := ui.NewMemo(func() string {
		return snapSig.Get().err
	})
	initCreating := snapSig.Peek().creating
	creatingSig := ui.NewSignal(initCreating)
	ui.Watch(creatingMemo.Get, func(on, _ bool) {
		if creatingSig.Peek() != on {
			creatingSig.Set(on)
		}
	})
	ui.Watch(creatingSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragContextCreate)
			if snapshotContextPanel(s).creating {
				s.cancelCreateContextDoc()
			}
		}
	})
	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragContextCreate, CardKey: "context-create-card", Label: "context-create-card", Open: creatingSig}, func() {
		initName := snapSig.Peek().newName
		nameSig := ui.NewSignal(initName)
		lastSynced := initName
		ui.Watch(newNameMemo.Get, func(name, _ string) {
			if name != lastSynced {
				lastSynced = name
				if nameSig.Peek() != name {
					nameSig.Set(name)
				}
			}
		})
		createDim := func() (float32, float32) {
			sz := winSize.Get()
			return modalResizeSize(modalDragContextCreate, 360, contextCreateDialogHeight, 360, 160, sz.Width, sz.Height)
		}
		ui.Column().
			Style(
				style.Width(func() float32 { w, _ := createDim(); return w }),
				style.Height(func() float32 { _, h := createDim(); return h }),
				style.Grow(1),
				style.Padding(Space5),
				style.Gap(Space4),
			).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragContextCreate, ui.Row().Key("context-create-title-row").Style(style.Width(style.Fill)).Children(func() {
					ui.Text(locale.T("cmpCtxNewCustomDoc")).Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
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
						publishContextPanel(s)
					},
				})
				ui.Show(func() bool {
					return errMemo.Get() != ""
				}, func() {
					ui.Text(errMemo.Get).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.Width(style.Fill))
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
