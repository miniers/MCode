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

	ui.Row().Key(splitKey).Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
		ui.Column().Key(boardKey).Style(ui.Style{Width: s.Px(boardWidth), Height: s.Fill, NoShrink: true}).Children(func() {
			if opts.Board != nil {
				opts.Board(boardWidth)
			}
		})
		handle := ui.Box().Key(handleKey).Label(locale.T("sideTaskResizeDetail")).Style(ui.Style{Width: s.Px(sidePaneHandleWidth), Height: s.Fill, NoShrink: true, Cursor: s.CursorResizeEW}).Focusable().Role(ui.RoleSplitter)
		// TODO(mygo 1.0): .Dragged is not in 1.0: see docs/ui/migration.md
		dx, _, held := handle.Dragged()
		// TODO(mygo 1.0): DragEnded() is gone: use .OnDragging(func(bool) { … })
		_, _, released := handle.DragEnded()
		adjust := func(delta float32) float32 {
			_, _, width := kanbanDetailLayout(opts.AvailableWidth, max(KanbanDetailMinWidth, detailWidth+delta))
			if opts.OnWidthChange != nil {
				opts.OnWidthChange(width)
			}
			return width
		}
		if held && dx != 0 {
			detailWidth = adjust(-dx)
		}
		if released && opts.OnWidthCommit != nil {
			opts.OnWidthCommit(clampTasksDetailWidth(detailWidth))
		}
		// TODO(mygo 1.0): .OnShortcut is not in 1.0: see docs/ui/migration.md
		handle.OnShortcut(0, ui.KeyLeft, func() {
			width := adjust(sidePaneHandleStep)
			if opts.OnWidthCommit != nil {
				opts.OnWidthCommit(clampTasksDetailWidth(width))
			}
		})
		handle.OnShortcut(0, ui.KeyRight, func() {
			width := adjust(-sidePaneHandleStep)
			if opts.OnWidthCommit != nil {
				opts.OnWidthCommit(clampTasksDetailWidth(width))
			}
		})
		color := ThemeDivider()
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if held || handle.Hovered() {
			color = ThemeAccent()
		}
		handle.Children(func() {
			ui.Box().Key(handleKey + "-line").Style(ui.Style{Position: s.Absolute, Top: s.Px(0), Bottom: s.Px(0), Left: s.Px((sidePaneHandleWidth - Hairline) / 2), Width: s.Px(Hairline), Background: color})
		})
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		ui.Column().Key(paneKey).Style(ui.Style{Width: s.Px(detailWidth), Height: s.Fill, NoShrink: true, Background: ThemeSurfaceRaised()}).Transition(motionSidePanel(false)).Children(func() {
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
	winWidth, winHeight := c.Size()
	sheetWidth, sheetHeight := min(settingsSheetWidth, winWidth-Space8), winHeight-Space8
	open := true
	backdropClicked := false
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	ui.DialogBase(&open, func(backdrop, panel ui.Element) {
		backdrop.Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Background(s.Color{}.Alpha(ScrimOpacity))
		panel.MaxWidth(winWidth - Space8).MaxHeight(winHeight - Space8).Padding(0)
		ui.Box().Key(sheetKey + "-backdrop").Style(ui.Style{Width: s.Fill, Height: s.Fill}).OnClick(func() { backdropClicked = true })
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		ui.Column().Key(sheetKey).Label(sheetKey).Style(ui.Style{Width: s.Px(sheetWidth), Height: s.Px(sheetHeight), Background: ThemeSurface(), Radius: RadiusLG}).Transition(motionDialog()).Children(func() {
			if opts.Content != nil {
				opts.Content()
			}
		})
	})
	if !open {
		if !backdropClicked && opts.OnEscape != nil {
			opts.OnEscape()
		} else if opts.OnClose != nil {
			opts.OnClose()
		}
	}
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
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Row().Key(key + "-meta").Style(ui.Style{Grow: 1, MinWidth: s.Px(0), Align: s.Center, Gap: Space2}).Shrink(1).Children(func() {
				if opts.OriginSteward {
					renderStewardOriginBadge(key + "-origin")
				}
				if opts.StatusLabel != "" {
					kanbanToneBadge(key+"-status", opts.StatusLabel, opts.StatusColor)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if projectName != "" {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(projectName).Key(key + "-project").
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

							0)}).Tooltip(projectName).
						Shrink(1)

				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !hasMeta && displayTitle != "" {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(displayTitle).Key(key + "-title").
						Style(ui.Style{FontSize: uiFont(TypeHeading), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", Grow: 1, MinWidth: s.Px(

							0)}).Tooltip(displayTitle).
						Shrink(1)

				}
			})
			ui.Row().Key(key + "-actions").Style(ui.Style{NoShrink: true, Align: s.Center, Gap: Space1}).Children(func() {
				if opts.ThreadID != "" && opts.OnOpenThread != nil {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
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
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{
						Icon:    IconX(),
						Label:   closeLabel,
						Tooltip: closeTooltip,
						Variant: ButtonGhost,
						OnClick: opts.OnClose,
					})
				}
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hasMeta && displayTitle != "" {
			ui.Text(displayTitle).Key(key + "-title").
				Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", Width: s.Fill, MinWidth: s.Px(

					0)}).Tooltip(displayTitle)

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
