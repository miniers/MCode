package mcodeui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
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
		scroll.TrackScroll(p.Scroll)
	}
	scroll.Children(func() {
		ui.Column().Key("automation-items-col").Style(ui.Style{Width: s.Fill, Padding: s.Pad(0, Space3)}).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for index, a := range p.Visible {
				fields := automationVisualRowFields(a, p.ProjectNames[a.ProjectID], p.ScopeID, p.RunningIDs[a.ID], p.Now)
				// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
				row := ui.Column().Key("automation-item-" + a.ID).Focusable().Label(locale.T("swmAutoItemA11y", "name", a.Name)).Transition(motionListItem()).Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Padding: s.Pad(Space4, Space4), Radius: RadiusSM, Gap: Space1})
				if p.KeyboardFocusID != nil && *p.KeyboardFocusID == a.ID {
					row.Focus()
					*p.KeyboardFocusID = ""
				}
				if row.Focused() && !p.EditorOpen {
					next := index
					// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
					if row.Shortcut(0, ui.KeyUp) {
						next--
					} else if row.Shortcut(0, ui.KeyDown) {
						next++
					}
					if next >= 0 && next < len(p.Visible) && next != index {
						if p.KeyboardFocusID != nil {
							*p.KeyboardFocusID = p.Visible[next].ID
						}
						if p.OnSelect != nil {
							p.OnSelect(p.Visible[next])
						}
					}
					if row.Shortcut(0, ui.KeyEnter) && p.OnEdit != nil {
						p.OnEdit(a)
					}
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if a.ID == p.SelectedID {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					row.Background(ThemeSelected())
				} else if row.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					row.Background(ThemeHover())
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if row.Clicked() && p.OnSelect != nil {
					p.OnSelect(a)
				}
				row.Children(func() {
					ui.Row().Key("automation-item-row1-" + a.ID).Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Align: s.Center, Gap: Space2}).Children(func() {
						icon, color := automationListIcon(fields)
						ui.Icon(icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: color, NoShrink: true})
						weight := 400
						if a.ID == p.SelectedID || p.Unread[a.ID] > 0 {
							weight = weightFor(500)
						}
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Text(fields.Name).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: s.Weight(weight), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: s.Px(0), MaxLines: 1, Ellipsis: "…"}).Shrink(1)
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
