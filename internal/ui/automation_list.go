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

func automationListIconSpec(fields automationVisualRow) (*ui.SVG, func() s.Color) {
	switch {
	case fields.Kind == "running":
		return IconLoader(), func() s.Color { return s.Palette.Accent }
	case fields.Kind == "failed":
		return IconCircleX(), func() s.Color { return s.Palette.Danger }
	case fields.Plan == locale.T("swmAutoCompleted"):
		return IconCircleCheck(), func() s.Color { return s.Palette.Success }
	case fields.Plan != "":
		return IconCircleSmall(), func() s.Color { return s.Palette.TextMuted }
	case fields.Kind == "succeeded":
		return IconCircleCheck(), func() s.Color { return s.Palette.Success }
	case fields.Kind == "stopped":
		return IconCircleStop(), func() s.Color { return s.Palette.TextMuted }
	default:
		return IconCalendarClock(), ThemeTertiaryText
	}
}

func automationListIcon(fields automationVisualRow) (*ui.SVG, s.Color) {
	icon, colorFn := automationListIconSpec(fields)
	return icon, colorFn()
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
		scroll.TrackScroll(p.Scroll)
	}
	scroll.Children(func() {
		ui.Column().Key("automation-items-col").Style(s.Width(s.Fill), s.Padding(0, Space3)).Children(func() {
			ui.For(idsMemo, func(id string) string { return id }, func(id string) {
				isSel := func() bool { return id == snap().SelectedID }
				row := ui.Column().Key("automation-item-"+id).Focusable().
					Label(func() string {
						for _, a := range snap().Visible {
							if a.ID == id {
								return locale.T("swmAutoItemA11y", "name", a.Name)
							}
						}
						return locale.T("swmAutoItemA11y", "name", id)
					}).
					Style(
						s.Width(s.Fill),
						s.MinWidth(0),
						s.Padding(Space4, Space4),
						s.Radius(RadiusSM),
						s.Gap(Space1),
						motionListItem(),
						s.When(isSel, s.Background(s.Palette.Text.Alpha(0.12))),
						s.When(func() bool { return !isSel() }, s.Hover(s.Background(s.Palette.Text.Alpha(0.08)))),
					).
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
					row.AutoFocus()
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
							icon, colorFn := automationListIconSpec(fields)
							ui.Icon(icon).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(colorFn), s.NoShrink(true))
							weight := 400
							if a.ID == cur.SelectedID || cur.Unread[a.ID] > 0 {
								weight = weightFor(500)
							}
							ui.Text(fields.Name).Style(s.FontSize(uiFontBind(TypeBody)), s.FontWeight(s.Weight(weight)), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if isStewardAutomationOrigin(a.Origin) {
								renderStewardOriginBadge("automation-origin-" + a.ID)
							}
							if cur.Unread[a.ID] > 0 {
								ui.Box().Key("automation-unread-dot-"+a.ID).Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill), s.Background(s.Palette.Accent), s.NoShrink(true)).Label(locale.T("swmAutoUnread"))
							}
						})
						ui.Text(fields.Schedule).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						parts := []string{}
						for _, part := range []string{fields.Next, fields.Plan, fields.Result} {
							if part != "" {
								parts = append(parts, part)
							}
						}
						if len(parts) > 0 {
							ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
				})
			})
		})
	})
}
