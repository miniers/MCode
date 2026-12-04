package mcodeui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type automationListProps struct {
	Visible         []Automation
	SelectedID      string
	Unread          map[string]int
	RunningIDs      map[string]bool
	ScopeID         string
	ProjectNames    map[string]string
	Scroll          *ui.ScrollState
	KeyboardFocusID *string
	EditorOpen      bool
	Now             time.Time
	OnSelect        func(Automation)
	OnEdit          func(Automation)
}

func automationListIcon(fields automationVisualRow) (*ui.SVG, s.Color) {
	switch {
	case fields.Kind == "running":
		return IconLoader(), ThemeAccent()
	case fields.Kind == "failed":
		return IconCircleX(), ThemeDanger()
	case fields.Plan == locale.T("swmAutoCompleted"):
		return IconCircleCheck(), ThemeSuccess()
	case fields.Plan != "":
		return IconCircleSmall(), ThemeSecondaryText()
	case fields.Kind == "succeeded":
		return IconCircleCheck(), ThemeSuccess()
	case fields.Kind == "stopped":
		return IconCircleStop(), ThemeSecondaryText()
	default:
		return IconCalendarClock(), ThemeTertiaryText()
	}
}

func renderAutomationList(p automationListProps) {
	scroll := ui.ScrollView().Key("automation-scroll-list").Style(ui.Style{Grow: 1, Width: s.Fill})
	if p.Scroll != nil {
		scroll.TrackScroll(ensureScrollState(p.Scroll))
	}
	scroll.Children(func() {
		ui.Column().Key("automation-items-col").Style(ui.Style{Width: s.Fill, Padding: s.Pad(0, Space3)}).Children(func() {
			for index, a := range p.Visible {
				index, a := index, a
				fields := automationVisualRowFields(a, p.ProjectNames[a.ProjectID], p.ScopeID, p.RunningIDs[a.ID], p.Now)
				rowStyle := ui.Style{Width: s.Fill, MinWidth: s.Px(0), Padding: s.Pad(Space4, Space4), Radius: RadiusSM, Gap: Space1}.With(motionListItem())
				if a.ID == p.SelectedID {
					rowStyle.Background = ThemeSelected()
				} else {
					rowStyle.Hover = &ui.Style{Background: ThemeHover()}
				}
				row := ui.Column().Key("automation-item-" + a.ID).Focusable().Label(locale.T("swmAutoItemA11y", "name", a.Name)).
					Style(rowStyle).
					OnClick(func() {
						if p.OnSelect != nil {
							p.OnSelect(a)
						}
					}).
					OnKey(func(ev ui.KeyEvent) bool {
						if p.EditorOpen || ev.Mods != 0 {
							return false
						}
						switch ev.Key {
						case ui.KeyUp, ui.KeyDown:
							next := index - 1
							if ev.Key == ui.KeyDown {
								next = index + 1
							}
							if next >= 0 && next < len(p.Visible) {
								if p.KeyboardFocusID != nil {
									*p.KeyboardFocusID = p.Visible[next].ID
								}
								if p.OnSelect != nil {
									p.OnSelect(p.Visible[next])
								}
								return true
							}
						case ui.KeyEnter:
							if p.OnEdit != nil {
								p.OnEdit(a)
								return true
							}
						}
						return false
					})
				if p.KeyboardFocusID != nil && *p.KeyboardFocusID == a.ID {
					row.Focus()
					*p.KeyboardFocusID = ""
				}
				row.Children(func() {
					ui.Row().Key("automation-item-row1-" + a.ID).Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Align: s.Center, Gap: Space2}).Children(func() {
						icon, color := automationListIcon(fields)
						ui.Icon(icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: color, NoShrink: true})
						weight := 400
						if a.ID == p.SelectedID || p.Unread[a.ID] > 0 {
							weight = weightFor(500)
						}
						ui.Text(fields.Name).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: s.Weight(weight), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: s.Px(0), MaxLines: 1, Ellipsis: "…"})
						if isStewardAutomationOrigin(a.Origin) {
							renderStewardOriginBadge("automation-origin-" + a.ID)
						}
						if p.Unread[a.ID] > 0 {
							ui.Box().Key("automation-unread-dot-" + a.ID).Style(ui.Style{Width: s.Px(Space2), Height: s.Px(Space2), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true}).Label(locale.T("swmAutoUnread"))
						}
					})
					ui.Text(fields.Schedule).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: s.Fill, MinWidth: s.Px(0), MaxLines: 1, Ellipsis: "…"})
					parts := []string{}
					for _, part := range []string{fields.Next, fields.Plan, fields.Result} {
						if part != "" {
							parts = append(parts, part)
						}
					}
					if len(parts) > 0 {
						ui.Text(strings.Join(parts, " · ")).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText(), Width: s.Fill, MinWidth: s.Px(0), MaxLines: 1, Ellipsis: "…"})
					}
				})
			}
		})
	})
}
