package mcodeui

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type automationListSnapshot struct {
	Visible      []Automation
	SelectedID   string
	Unread       map[string]int
	RunningIDs   map[string]bool
	ProjectNames map[string]string
	EditorOpen   bool
}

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
	Snapshot        func() automationListSnapshot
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
	snap := func() automationListSnapshot {
		if p.Snapshot != nil {
			return p.Snapshot()
		}
		return automationListSnapshot{
			Visible:      p.Visible,
			SelectedID:   p.SelectedID,
			Unread:       p.Unread,
			RunningIDs:   p.RunningIDs,
			ProjectNames: p.ProjectNames,
			EditorOpen:   p.EditorOpen,
		}
	}
	idsMemo := ui.NewMemoFunc(func() []string {
		vis := snap().Visible
		ids := make([]string, len(vis))
		for i, a := range vis {
			ids[i] = a.ID
		}
		return ids
	}, slices.Equal)
	rowsByID := make(map[string]ui.Element)
	scroll := ui.ScrollView().Key("automation-scroll-list").Style(s.Grow(1), s.Width(s.Fill))
	if p.Scroll != nil {
		scroll.TrackScroll(ensureScrollState(p.Scroll))
	}
	scroll.Children(func() {
		ui.Column().Key("automation-items-col").Style(s.Width(s.Fill), s.Padding(0, Space3)).Children(func() {
			ui.For(idsMemo, func(id string) string { return id }, func(id string) {
				row := ui.Column().Key("automation-item-" + id).Focusable().
					Label(func() string {
						for _, a := range snap().Visible {
							if a.ID == id {
								return locale.T("swmAutoItemA11y", "name", a.Name)
							}
						}
						return locale.T("swmAutoItemA11y", "name", id)
					}).
					Style(s.Dynamic(func() s.Attr {
						cur := snap()
						rowStyle := s.Of(s.Width(s.Fill), s.MinWidth(0), s.Padding(Space4, Space4), s.Radius(RadiusSM), s.Gap(Space1), motionListItem())
						if id == cur.SelectedID {
							rowStyle = s.Of(rowStyle, s.Background(ThemeSelected()))
						} else {
							rowStyle = s.Of(rowStyle, s.Hover(s.Background(ThemeHover())))
						}
						return rowStyle
					})).
					OnClick(func() {
						if p.OnSelect == nil {
							return
						}
						for _, a := range ui.Untrack(snap).Visible {
							if a.ID == id {
								p.OnSelect(a)
								return
							}
						}
					}).
					OnKey(func(ev ui.KeyEvent) bool {
						cur := ui.Untrack(snap)
						if cur.EditorOpen || ev.Mods != 0 {
							return false
						}
						index := -1
						for i, a := range cur.Visible {
							if a.ID == id {
								index = i
								break
							}
						}
						if index < 0 {
							return false
						}
						switch ev.Key {
						case ui.KeyUp, ui.KeyDown:
							next := index - 1
							if ev.Key == ui.KeyDown {
								next = index + 1
							}
							if next >= 0 && next < len(cur.Visible) {
								target := cur.Visible[next]
								if p.KeyboardFocusID != nil {
									*p.KeyboardFocusID = target.ID
								}
								if el, ok := rowsByID[target.ID]; ok {
									el.Focus()
									if p.KeyboardFocusID != nil {
										*p.KeyboardFocusID = ""
									}
								}
								if p.OnSelect != nil {
									p.OnSelect(target)
								}
								return true
							}
						case ui.KeyEnter:
							if p.OnEdit != nil {
								p.OnEdit(cur.Visible[index])
								return true
							}
						}
						return false
					})
				rowsByID[id] = row
				ui.OnCleanup(func() {
					if rowsByID[id] == row {
						delete(rowsByID, id)
					}
				})
				if p.KeyboardFocusID != nil && *p.KeyboardFocusID == id {
					row.Focus()
					*p.KeyboardFocusID = ""
				}
				row.Children(func() {
					ui.Dynamic(func() {
						cur := snap()
						var a Automation
						found := false
						for _, item := range cur.Visible {
							if item.ID == id {
								a = item
								found = true
								break
							}
						}
						if !found {
							return
						}
						fields := automationVisualRowFields(a, cur.ProjectNames[a.ProjectID], p.ScopeID, cur.RunningIDs[a.ID], p.Now)
						ui.Row().Key("automation-item-row1-"+a.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).Children(func() {
							icon, color := automationListIcon(fields)
							ui.Icon(icon).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(color), s.NoShrink(true))
							weight := 400
							if a.ID == cur.SelectedID || cur.Unread[a.ID] > 0 {
								weight = weightFor(500)
							}
							ui.Text(fields.Name).Style(s.FontSize(uiFont(TypeBody)), s.FontWeight(s.Weight(weight)), s.TextColor(ThemePrimaryText()), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if isStewardAutomationOrigin(a.Origin) {
								renderStewardOriginBadge("automation-origin-" + a.ID)
							}
							if cur.Unread[a.ID] > 0 {
								ui.Box().Key("automation-unread-dot-"+a.ID).Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill), s.Background(ThemeAccent()), s.NoShrink(true)).Label(locale.T("swmAutoUnread"))
							}
						})
						ui.Text(fields.Schedule).Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						parts := []string{}
						for _, part := range []string{fields.Next, fields.Plan, fields.Result} {
							if part != "" {
								parts = append(parts, part)
							}
						}
						if len(parts) > 0 {
							ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeSecondaryText()), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
				})
			})
		})
	})
}
