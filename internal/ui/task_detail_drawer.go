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

	ui.Row().Key(splitKey).Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
		ui.Column().Key(boardKey).Style(func() ui.Style {
			_, bw, _ := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Get())
			return ui.Style{Width: s.Px(bw), Height: s.Fill, NoShrink: true}
		}).Children(func() {
			if opts.Board != nil {
				_, bw, _ := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Peek())
				opts.Board(bw)
			}
		})
		handle := ui.Box().Key(handleKey).Label(locale.T("sideTaskResizeDetail")).Style(ui.Style{Width: s.Px(sidePaneHandleWidth), Height: s.Fill, NoShrink: true, Cursor: s.CursorResizeEW}).Focusable().Role(ui.RoleSplitter)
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
			ui.Box().Key(handleKey + "-line").Style(func() ui.Style {
				color := ThemeDivider()
				if held.Get() || hovered.Get() {
					color = ThemeAccent()
				}
				return ui.Style{Position: s.Absolute, Top: s.Px(0), Bottom: s.Px(0), Left: s.Px((sidePaneHandleWidth - Hairline) / 2), Width: s.Px(Hairline), Background: color}
			})
		})
		ui.Column().Key(paneKey).Style(func() ui.Style {
			_, _, dw := kanbanDetailLayout(opts.AvailableWidth, detailWidthSig.Get())
			return ui.Style{Width: s.Px(dw), Height: s.Fill, NoShrink: true, Background: ThemeSurfaceRaised()}.With(motionSidePanel(false))
		}).Children(func() {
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
	escaped := false
	ui.Watch(open.Get, func(on, wasOn bool) {
		if wasOn && !on {
			if escaped && opts.OnEscape != nil {
				opts.OnEscape()
			} else if opts.OnClose != nil {
				opts.OnClose()
			}
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(ui.Style{
			Align: s.Center, Justify: s.Center, Background: s.RGBA(0, 0, 0, ScrimOpacity),
		})
		panel.Style(func() ui.Style {
			sz := winSize.Get()
			return ui.Style{
				MaxWidth:  s.Px(max(0, sz.Width-Space8)),
				MaxHeight: s.Px(max(0, sz.Height-Space8)),
				Padding:   s.Pad(0),
			}
		})
		if opts.OnEscape != nil {
			ui.Shortcut(0, ui.KeyEscape, func() {
				escaped = true
				open.Set(false)
			})
		}
		ui.Column().Key(sheetKey).Label(sheetKey).Style(func() ui.Style {
			sz := winSize.Get()
			sheetWidth, sheetHeight := min(settingsSheetWidth, sz.Width-Space8), sz.Height-Space8
			return ui.Style{
				Width: s.Px(sheetWidth), Height: s.Px(sheetHeight),
				Background: ThemeSurface(), Radius: RadiusLG,
			}.With(motionDialog())
		}).Children(func() {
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
}

// renderTaskDetailDrawerHeader 渲染统一的详情抽屉顶栏（返回入口、总管标记、状态徽标、项目名、标题、打开会话与关闭按钮）。
func renderTaskDetailDrawerHeader(opts taskDetailDrawerHeaderOpts) {
	key := opts.Key
	if key == "" {
		key = "task-detail-header"
	}
	displayTitle := strings.TrimSpace(opts.Title)
	if displayTitle == "" {
		displayTitle = strings.TrimSpace(opts.FallbackTitle)
	}
	projectName := strings.TrimSpace(opts.ProjectName)
	hasMeta := opts.OriginSteward || opts.StatusLabel != "" || projectName != ""

	ui.Column().Key(key).Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space4, Space5), Gap: Space2}).Children(func() {
		ui.Row().Key(key + "-bar").Style(ui.Style{Width: s.Fill, Align: s.Center, Gap: Space2}).Children(func() {
			if opts.Leading != nil {
				opts.Leading()
			}
			ui.Row().Key(key + "-meta").Style(ui.Style{Grow: 1, MinWidth: s.Px(0), Align: s.Center, Gap: Space2}).Children(func() {
				if opts.OriginSteward {
					renderStewardOriginBadge(key + "-origin")
				}
				if opts.StatusLabel != "" {
					kanbanToneBadge(key+"-status", opts.StatusLabel, opts.StatusColor)
				}
				if projectName != "" {
					ui.Text(projectName).Key(key + "-project").
						Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)}
						}).Tooltip(projectName)
				}
				if !hasMeta && displayTitle != "" {
					ui.Text(displayTitle).Key(key + "-title").
						Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeHeading), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", Grow: 1, MinWidth: s.Px(0)}
						}).Tooltip(displayTitle)
				}
			})
			ui.Row().Key(key + "-actions").Style(ui.Style{NoShrink: true, Align: s.Center, Gap: Space1}).Children(func() {
				if opts.ThreadID != "" && opts.OnOpenThread != nil {
					Button(ButtonOpts{
						Key:     key + "-open-thread",
						Text:    locale.T("sideThreadOpen"),
						Label:   locale.T("sideThreadOpen"),
						Variant: ButtonSecondary,
						Size:    ControlSM,
						OnClick: opts.OnOpenThread,
					})
				}
				if opts.ExtraActions != nil {
					opts.ExtraActions()
				}
				if opts.OnClose != nil {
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
						OnClick: opts.OnClose,
					})
				}
			})
		})
		if hasMeta && displayTitle != "" {
			ui.Text(displayTitle).Key(key + "-title").
				Style(func() ui.Style {
					return ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", Width: s.Fill, MinWidth: s.Px(0)}
				}).Tooltip(displayTitle)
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
