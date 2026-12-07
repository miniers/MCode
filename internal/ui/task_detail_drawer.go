package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type taskDetailDrawerSplitOpts struct {
	AvailableWidth float32
	PreferredWidth float32
	SplitKey       string
	BoardKey       string
	HandleKey      string
	PaneKey        string
	OnWidthChange  func(float32)
	OnWidthCommit  func(float32)
	Board          func(boardWidth float32)
	Detail         func()
}

// renderTaskDetailDrawerSplit 在宽屏下渲染主区、可拖拽分隔手柄与右侧详情分栏，空间不足时仅渲染主区。
func renderTaskDetailDrawerSplit(opts taskDetailDrawerSplitOpts) {
	pane, boardWidth, detailWidth := kanbanDetailLayout(opts.AvailableWidth, opts.PreferredWidth)
	if !pane {
		if opts.Board != nil {
			opts.Board(boardWidth)
		}
		return
	}
	splitKey := opts.SplitKey
	if splitKey == "" {
		splitKey = "task-detail-split"
	}
	boardKey := opts.BoardKey
	if boardKey == "" {
		boardKey = "task-detail-board"
	}
	handleKey := opts.HandleKey
	if handleKey == "" {
		handleKey = "task-detail-handle"
	}
	paneKey := opts.PaneKey
	if paneKey == "" {
		paneKey = "task-detail-pane"
	}

	detailWidthSig := ui.NewSignal(detailWidth)

	ui.Row().Key(splitKey).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Key(boardKey).Style(s.Dynamic(func() s.Attr {
			_, bw, _ := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Get())
			return s.Of(s.Width(bw), s.Height(s.Fill), s.NoShrink(true))
		})).Children(func() {
			if opts.Board != nil {
				ui.Dynamic(func() {
					_, bw, _ := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Get())
					opts.Board(bw)
				})
			}
		})
		handle := ui.Box().Key(handleKey).Label(locale.T("sideTaskResizeDetail")).Style(s.Width(sidePaneHandleWidth), s.Height(s.Fill), s.NoShrink(true), s.Cursor(s.CursorResizeEW)).Focusable().Role(ui.RoleSplitter)
		hovered := ui.NewSignal(false)
		held := ui.NewSignal(false)
		handle.OnHover(func(in bool) { hovered.Set(in) })
		adjust := func(delta float32, commit bool) {
			_, _, cur := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Peek())
			_, _, width := kanbanDetailLayout(opts.AvailableWidth, max(KanbanDetailMinWidth, cur+delta))
			detailWidthSig.Set(width)
			if opts.OnWidthChange != nil {
				opts.OnWidthChange(width)
			}
			if commit && opts.OnWidthCommit != nil {
				opts.OnWidthCommit(clampTasksDetailWidth(width))
			}
		}
		var lastWinX float32
		handle.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					held.Set(true)
					lastWinX = ev.Window.X
				}
			case ui.PointerMove:
				if held.Peek() && ev.Button == 0 {
					dx := ev.Window.X - lastWinX
					lastWinX = ev.Window.X
					if dx != 0 {
						adjust(-dx, false)
					}
				}
			case ui.PointerRelease, ui.PointerCancel:
				if held.Peek() {
					held.Set(false)
					if opts.OnWidthCommit != nil {
						_, _, width := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Peek())
						opts.OnWidthCommit(clampTasksDetailWidth(width))
					}
				}
			}
		})
		handle.OnKey(func(k ui.KeyEvent) bool {
			switch k.Key {
			case ui.KeyLeft:
				adjust(sidePaneHandleStep, true)
				return true
			case ui.KeyRight:
				adjust(-sidePaneHandleStep, true)
				return true
			}
			return false
		})
		handle.Children(func() {
			ui.Box().Key(handleKey + "-line").Style(s.Dynamic(func() s.Attr {
				color := ThemeDivider()
				if held.Get() || hovered.Get() {
					color = ThemeAccent()
				}
				return s.Of(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left((sidePaneHandleWidth-Hairline)/2), s.Width(Hairline), s.Background(color))
			}))
		})
		ui.Column().Key(paneKey).Style(s.Dynamic(func() s.Attr {
			_, _, dw := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Get())
			return s.Of(s.Width(dw), s.Height(s.Fill), s.NoShrink(true), s.Background(ThemeSurfaceRaised()), motionSidePanel(false))
		})).Children(func() {
			if opts.Detail != nil {
				opts.Detail()
			}
		})
	})
}

type taskDetailDrawerSheetOpts struct {
	SheetKey string
	OnClose  func()
	OnEscape func()
	Content  func()
}

// renderTaskDetailDrawerSheet 在窄屏下以 ui.DialogBase 弹层承载详情内容，支持遮罩点击与 Esc 关闭。
func renderTaskDetailDrawerSheet(opts taskDetailDrawerSheetOpts) {
	c := ui.Current()
	sheetKey := opts.SheetKey
	if sheetKey == "" {
		sheetKey = "task-detail-sheet"
	}
	winSize := c.Size()
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(on, wasOn bool) {
		if wasOn && !on && opts.OnClose != nil {
			opts.OnClose()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(s.Dynamic(func() s.Attr {
			sz := winSize.Get()
			return s.Of(
				s.MaxWidth(max(0, sz.Width-Space8)),
				s.MaxHeight(max(0, sz.Height-Space8)),
				s.Padding(0),
			)
		}))
		if opts.OnEscape != nil {
			panel.OverlayShortcut(0, ui.KeyEscape, opts.OnEscape)
		}
		ui.Column().Key(sheetKey).Label(sheetKey).Style(s.Dynamic(func() s.Attr {
			sz := winSize.Get()
			sheetWidth, sheetHeight := min(settingsSheetWidth, sz.Width-Space8), sz.Height-Space8
			return s.Of(
				s.Width(sheetWidth), s.Height(sheetHeight),
				s.Background(ThemeSurface()), s.Radius(RadiusLG), motionDialog(),
			)
		})).Children(func() {
			if opts.Content != nil {
				opts.Content()
			}
		})
	})
}

type taskDetailDrawerHeaderOpts struct {
	Key           string
	Leading       func()
	OriginSteward bool
	StatusLabel   string
	StatusColor   s.Color
	Title         string
	FallbackTitle string
	ProjectName   string
	ThreadID      string
	OnOpenThread  func()
	ExtraActions  func()
	CloseKey      string
	CloseLabel    string
	CloseTooltip  string
	OnClose       func()
	Dynamic       func() taskDetailDrawerHeaderOpts
}

// renderTaskDetailDrawerHeader 渲染统一的详情抽屉顶栏（返回入口、总管标记、状态徽标、项目名、标题、打开会话与关闭按钮）。
func renderTaskDetailDrawerHeader(opts taskDetailDrawerHeaderOpts) {
	key := opts.Key
	if key == "" {
		key = "task-detail-header"
	}
	headerMeta := func(cur taskDetailDrawerHeaderOpts) (string, string, bool) {
		displayTitle := strings.TrimSpace(cur.Title)
		if displayTitle == "" {
			displayTitle = strings.TrimSpace(cur.FallbackTitle)
		}
		projectName := strings.TrimSpace(cur.ProjectName)
		hasMeta := cur.OriginSteward || cur.StatusLabel != "" || projectName != ""
		return displayTitle, projectName, hasMeta
	}
	renderMeta := func(cur taskDetailDrawerHeaderOpts) {
		displayTitle, projectName, hasMeta := headerMeta(cur)
		if cur.OriginSteward {
			renderStewardOriginBadge(key + "-origin")
		}
		if cur.StatusLabel != "" {
			kanbanToneBadge(key+"-status", cur.StatusLabel, cur.StatusColor)
		}
		if projectName != "" {
			ui.Text(projectName).Key(key + "-project").
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeSecondaryText()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
				})).Tooltip(projectName)
		}
		if !hasMeta && displayTitle != "" {
			ui.Text(displayTitle).Key(key + "-title").
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(uiFont(TypeHeading)), s.FontWeight(600), s.TextColor(ThemePrimaryText()), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})).Tooltip(displayTitle)
		}
	}
	renderOpenThread := func(cur taskDetailDrawerHeaderOpts) {
		if cur.ThreadID != "" && cur.OnOpenThread != nil {
			Button(ButtonOpts{
				Key:     key + "-open-thread",
				Text:    locale.T("sideThreadOpen"),
				Label:   locale.T("sideThreadOpen"),
				Variant: ButtonSecondary,
				Size:    ControlSM,
				OnClick: cur.OnOpenThread,
			})
		}
	}
	renderClose := func(onClose func()) {
		if onClose == nil {
			return
		}
		closeKey := opts.CloseKey
		if closeKey == "" {
			closeKey = key + "-close"
		}
		closeLabel := opts.CloseLabel
		if closeLabel == "" {
			closeLabel = locale.T("commonClose")
		}
		closeTooltip := opts.CloseTooltip
		if closeTooltip == "" {
			closeTooltip = closeLabel
		}
		IconButton(IconButtonProps{
			Key:     closeKey,
			Icon:    IconX(),
			Label:   closeLabel,
			Tooltip: closeTooltip,
			Variant: ButtonGhost,
			OnClick: onClose,
		})
	}
	renderBottomTitle := func(cur taskDetailDrawerHeaderOpts) {
		displayTitle, _, hasMeta := headerMeta(cur)
		if hasMeta && displayTitle != "" {
			ui.Text(displayTitle).Key(key + "-title").
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(uiFont(TypeTitle)), s.FontWeight(600), s.TextColor(ThemePrimaryText()), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill), s.MinWidth(0))
				})).Tooltip(displayTitle)
		}
	}

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Padding(Space4, Space5), s.Gap(Space2)).Children(func() {
		ui.Row().Key(key+"-bar").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space2)).Children(func() {
			if opts.Dynamic != nil {
				ui.Dynamic(func() {
					if cur := opts.Dynamic(); cur.Leading != nil {
						cur.Leading()
					}
				})
				ui.Row().Key(key+"-meta").Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).Children(func() {
					ui.Dynamic(func() { renderMeta(opts.Dynamic()) })
				})
				ui.Row().Key(key+"-actions").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(Space1)).Children(func() {
					ui.Dynamic(func() { renderOpenThread(opts.Dynamic()) })
					if opts.ExtraActions != nil {
						opts.ExtraActions()
					}
					if opts.OnClose != nil {
						renderClose(opts.OnClose)
					} else {
						ui.Dynamic(func() { renderClose(opts.Dynamic().OnClose) })
					}
				})
				return
			}
			if opts.Leading != nil {
				opts.Leading()
			}
			ui.Row().Key(key+"-meta").Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).Children(func() {
				renderMeta(opts)
			})
			ui.Row().Key(key+"-actions").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(Space1)).Children(func() {
				renderOpenThread(opts)
				if opts.ExtraActions != nil {
					opts.ExtraActions()
				}
				renderClose(opts.OnClose)
			})
		})
		if opts.Dynamic != nil {
			ui.Dynamic(func() { renderBottomTitle(opts.Dynamic()) })
		} else {
			renderBottomTitle(opts)
		}
	})
}

// renderTaskDetailDrawerEmpty 渲染详情抽屉对象缺失时的统一空态。
func renderTaskDetailDrawerEmpty(key, title string) {
	EmptyState(EmptyStateProps{
		Key:     key,
		Title:   title,
		Compact: true,
	})
}
