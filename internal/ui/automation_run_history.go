package mcodeui

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

var automationHistoryPopovers = make(map[*automationState]*struct{ filter, more bool })

func automationRunStatus(status string) (string, string) {
	switch status {
	case "running":
		return locale.T("swmAutoRunStatusRunning"), "running"
	case "succeeded", "success", "completed":
		return locale.T("swmAutoRunStatusSucceeded"), "succeeded"
	case "failed", "error":
		return locale.T("swmAutoRunStatusFailed"), "failed"
	case "skipped":
		return locale.T("swmAutoRunStatusSkipped"), "stopped"
	case "stopped", "canceled", "cancelled":
		return locale.T("swmAutoRunStatusStopped"), "stopped"
	case "":
		return locale.T("swmAutoRunStatusUnknown"), ""
	default:
		return status, ""
	}
}

func automationRunTriggerBadge(run AutomationRun) string {
	if run.Status == "skipped" {
		return locale.T("swmAutoRunStatusSkipped")
	}
	switch run.Trigger {
	case "catch_up":
		if run.MissedCount > 0 {
			return locale.T("swmAutoTriggerCatchUpMissed", "count", run.MissedCount)
		}
		return locale.T("swmAutoTriggerCatchUp")
	case "manual":
		return locale.T("swmAutoTriggerManual")
	case "skipped":
		return locale.T("swmAutoRunStatusSkipped")
	}
	return ""
}

func automationRunDate(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, now.Location())
	if day.Equal(today) {
		return locale.T("swmDateToday")
	}
	if day.Equal(today.AddDate(0, 0, -1)) {
		return locale.T("swmDateYesterday")
	}
	if strings.HasPrefix(i18n.Locale(), "en") {
		return i18n.FormatDate("en", at, i18n.DateOptions{Date: i18n.MediumStyle})
	}
	return at.Format("2006-01-02")
}

func automationRunDuration(run AutomationRun) string {
	if run.FinishedAt.IsZero() {
		if run.Status == "running" {
			return locale.T("swmAutoRunStatusRunning")
		}
		return "—"
	}
	return formatDuration(run.FinishedAt.Sub(run.StartedAt))
}

type automationRunsCacheEntry struct {
	fp      fpHash
	count   int
	firstID string
	lastID  string
	ordered []AutomationRun
}

var (
	automationRunsCacheMu        sync.Mutex
	automationRunsCache          = make(map[string]automationRunsCacheEntry)
	automationRunsCacheSortCount int64
)

func clearAutomationRunsCache() {
	automationRunsCacheMu.Lock()
	automationRunsCache = make(map[string]automationRunsCacheEntry)
	automationRunsCacheSortCount = 0
	automationRunsCacheMu.Unlock()
}

func automationRunsFingerprint(runs []AutomationRun) (fpHash, string, string) {
	h := newFPHash()
	h.int(len(runs))
	var firstID, lastID string
	if len(runs) > 0 {
		firstID = runs[0].ID
		lastID = runs[len(runs)-1].ID
	}
	for _, r := range runs {
		h.str(r.ID)
		h.str(r.AutomationID)
		h.str(r.ThreadID)
		h.str(r.Status)
		h.str(r.Summary)
		h.str(r.Error)
		h.str(r.Trigger)
		h.int(r.MissedCount)
		h.time(r.StartedAt)
		h.time(r.FinishedAt)
	}
	return h, firstID, lastID
}

// sortedAutomationRuns 按 StartedAt 降序排序并截断前 100 条，按自动化 ID 与运行记录指纹缓存。
func sortedAutomationRuns(selectedID string, runs []AutomationRun) []AutomationRun {
	fp, firstID, lastID := automationRunsFingerprint(runs)
	automationRunsCacheMu.Lock()
	if entry, ok := automationRunsCache[selectedID]; ok &&
		entry.fp == fp && entry.count == len(runs) &&
		entry.firstID == firstID && entry.lastID == lastID {
		ordered := entry.ordered
		automationRunsCacheMu.Unlock()
		return ordered
	}
	automationRunsCacheMu.Unlock()

	ordered := append([]AutomationRun(nil), runs...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].StartedAt.After(ordered[j].StartedAt) })
	if len(ordered) > 100 {
		ordered = ordered[:100]
	}

	automationRunsCacheMu.Lock()
	if len(automationRunsCache) >= 32 {
		automationRunsCache = make(map[string]automationRunsCacheEntry)
	}
	automationRunsCache[selectedID] = automationRunsCacheEntry{
		fp:      fp,
		count:   len(runs),
		firstID: firstID,
		lastID:  lastID,
		ordered: ordered,
	}
	automationRunsCacheSortCount++
	automationRunsCacheMu.Unlock()
	return ordered
}

func openAutomationRun(as *automationState, runID string) {
	as.detailTab = 0
	as.openRunID = runID
}

func renderAutomationRunHistory(s *chatState, as *automationState, isNew bool, selectedID string, selectedUnread int, includeArchived, runsLoading bool, runsErr string, runs []AutomationRun, runRead map[string]time.Time, runArchived map[string]bool, openRunID string) {
	c := ui.Current()
	if isNew || selectedID == "" {
		return
	}
	automationMu.Lock()
	view := automationRunsViewFor(as, selectedID)
	popovers := automationHistoryPopovers[as]
	if popovers == nil {
		popovers = &struct{ filter, more bool }{}
		automationHistoryPopovers[as] = popovers
	}
	failedOnly, unreadOnly := view.failedOnly, view.unreadOnly
	errText, retry := view.err, view.retry
	running := as.runningIDs[selectedID]
	automationMu.Unlock()
	ui.Column().Key("automation-runs-section").Style(ui.Style{Width: style.Fill, Gap: Space3}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if errText != "" {
			ui.Row().Key("automation-runs-action-error").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
				ui.Text(errText).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), Grow: 1})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{Text: locale.T("commonRetry"), Label: locale.T("commonRetry"), OnClick: retry, Variant: ButtonSecondary, Size: ControlXS})
			})
		}
		var selected *AutomationRun
		for i := range runs {
			if runs[i].ID == openRunID && openRunID != "" {
				selected = &runs[i]
				break
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if selected != nil {
			run := *selected
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			// TODO(mygo 1.0): ui.Motion is not in 1.0: see docs/ui/migration.md
			ui.Column().Key("automation-run-detail-" + run.ID).Style(ui.Style{Width: style.Fill, Gap: Space3}).Transition(motionTransition(ui.ElementTransition{Duration: DurBase, Enter: &ui.Motion{Opacity: 0}})).Children(func() {
				ui.Row().Key("run-detail-header").Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).Children(func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("swmAutoBackToRuns"), Label: locale.T("swmAutoBackToRunsA11y"), OnClick: func() { automationMu.Lock(); as.openRunID = ""; automationMu.Unlock(); s.invalidate() }, Variant: ButtonGhost, Size: ControlXS})
					status, kind := automationRunStatus(run.Status)
					ui.Text(status).Style(ui.Style{TextColor: automationCardStatusColor(kind), Grow: 1})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("swmAutoRunAgain"), Disabled: running, OnClick: func() { s.requestAutomationRun(selectedID) }, Variant: ButtonSecondary, Size: ControlXS})
					if run.ThreadID != "" {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{Text: locale.T("swmOpenThread"), Label: "run-open-thread-" + run.ID, OnClick: func() { s.revealThread(run.ThreadID) }, Variant: ButtonSecondary, Size: ControlXS})
					}
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunDetailMoreA11y"), Variant: ButtonGhost, Size: ControlXS}).Menu(func(m *ui.Menu) {
						if m.Item(locale.T("swmAutoCopyRunID")).Chosen() {
							c.WriteClipboard(run.ID)
						}
					})
				})
				end := locale.T("swmAutoRunStatusRunning")
				if !run.FinishedAt.IsZero() {
					end = run.FinishedAt.Local().Format("2006-01-02 15:04:05")
				} else if run.Status != "running" {
					end = "—"
				}
				ui.Text(run.StartedAt.Local().Format("2006-01-02 15:04:05") + " → " + end + " · " + automationRunDuration(run)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				if badge := automationRunTriggerBadge(run); badge != "" {
					ui.Text(badge).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				} else if run.Trigger == "scheduled" {
					ui.Text(locale.T("swmAutoSectionSchedule")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				}
				for _, part := range []struct{ key, label, text string }{{"summary", locale.T("swmAutoRunSummary"), run.Summary}, {"error", locale.T("swmAutoRunError"), run.Error}} {
					if part.text == "" {
						continue
					}
					part := part
					ui.Column().Key("run-detail-" + part.key).Style(ui.Style{Width: style.Fill, Gap: Space1}).Children(func() {
						ui.Row().Style(ui.Style{Width: style.Fill, Align: style.Center}).Children(func() {
							if part.key == "error" {
								ui.Icon(IconCircleX()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeDanger()})
							}
							ui.Text(part.label).Style(ui.Style{Grow: 1, FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
							CopyButton(CopyButtonProps{Key: "run-copy-" + part.key, Label: locale.T("swmAutoCopyPartA11y", "part", part.label), Text: locale.T("commonCopy"), Value: func() string { return part.text }})
						})
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Text(part.text).Style(ui.Style{Width: style.Fill, FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()}).Shrink(1).Selectable()
					})
				}
			})
			return
		}
		ui.Row().Key("automation-runs-header").Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).Children(func() {
			filterLabel := locale.T("swmAll")
			if failedOnly {
				filterLabel = locale.T("swmAutoRunStatusFailed")
			}
			if unreadOnly || includeArchived {
				filterLabel += " •"
			}
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			filter := Button(ButtonOpts{Text: filterLabel + " ▾", Label: locale.T("swmAutoFilterRunsA11y"), Variant: ButtonSecondary, Size: ControlXS, OnClick: func() { popovers.filter = true }})
			// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
			appPopover(filter, &popovers.filter, nil, func() {
				popoverCard(ui.Column().Key("automation-runs-filters")).Style(ui.Style{Padding: style.Pad(Space2), Gap: Space1}).Children(func() {
					for _, f := range []struct {
						keySuffix, label string
						active           bool
						click            func()
					}{
						{"全部", locale.T("swmAll"), !failedOnly, func() { view.failedOnly = false }}, {"失败", locale.T("swmAutoRunStatusFailed"), failedOnly, func() { view.failedOnly = true }}, {"未读", locale.T("swmAutoUnread"), unreadOnly, func() { view.unreadOnly = !view.unreadOnly }},
					} {
						f := f
						variant := ButtonGhost
						if f.active {
							variant = ButtonSecondary
						}
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{Text: f.label, Label: locale.T("swmAutoFilterOptionA11y", "label", f.label), OnClick: func() { automationMu.Lock(); f.click(); automationMu.Unlock(); s.invalidate() }, Variant: variant, Size: ControlXS})
					}
					value := includeArchived
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
					ui.Switch(&value).Key("automation-runs-include-archived").Label(locale.T("swmAutoShowArchived"))
					ui.Text(locale.T("swmAutoShowArchived")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					if value != includeArchived {
						automationMu.Lock()
						as.includeArchived = value
						as.openRunID = ""
						automationMu.Unlock()
						s.invalidate()
						s.loadAutomationRuns(selectedID)
					}
				})
			})
			ui.Box().Style(ui.Style{Grow: 1})
			// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
			more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunsMoreA11y"), Variant: ButtonGhost, Size: ControlXS, OnClick: func() { popovers.more = true }})
			// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
			appPopover(more, &popovers.more, nil, func() {
				popoverCard(ui.Column().Key("automation-runs-more-menu")).Style(ui.Style{Padding: style.Pad(Space2), Gap: Space1}).Children(func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("swmAutoMarkAllRead"), Label: locale.T("swmAutoMarkAllRead"), Disabled: selectedUnread == 0, OnClick: func() { popovers.more = false; s.markAllAutomationRunsRead(selectedID) }, Variant: ButtonGhost, Size: ControlXS})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("swmAutoRefreshRuns"), Label: locale.T("swmAutoRefreshRuns"), Loading: runsLoading, OnClick: func() { popovers.more = false; s.loadAutomationRuns(selectedID) }, Variant: ButtonGhost, Size: ControlXS})
				})
			})
		})
		if runsLoading && len(runs) == 0 {
			LoadingIndicator(nil, locale.T("swmAutoLoadingRuns"), IconSM)
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if runsErr != "" {
			ui.Text(locale.T("swmAutoLoadRunsFailed", "err", runsErr)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger()})
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("commonRetry"), OnClick: func() { s.loadAutomationRuns(selectedID) }, Variant: ButtonSecondary, Size: ControlXS})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(runs) == 0 {
			ui.Text(locale.T("swmAutoNoRuns")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
			return
		}
		ordered := sortedAutomationRuns(selectedID, runs)
		shown, lastDay := 0, ""
		ui.Column().Key("runs-list-col").Style(ui.Style{Width: style.Fill, Gap: Space0}).Transition(motionTransition(ui.ElementTransition{Duration: DurBase, Enter: &ui.Motion{Opacity: 0}})).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, run := range ordered {
				run := run
				unread := automationRunUnread(runRead, run.ID)
				archived := runArchived[run.ID]
				_, kind := automationRunStatus(run.Status)
				if (failedOnly && kind != "failed") || (unreadOnly && !unread) || (archived && !includeArchived) {
					continue
				}
				shown++
				day := automationRunDate(run.StartedAt, time.Now())
				if day != lastDay {
					ui.Text(day).Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: style.Weight(weightFor(500)), TextColor: ThemeSecondaryText(), Margin: style.Pad(Space5, 0, Space2, 0)})
					lastDay = day
				}
				open := func() {
					automationMu.Lock()
					openAutomationRun(as, run.ID)
					automationMu.Unlock()
					s.invalidate()
					if unread {
						s.markAutomationRunRead(selectedID, run.ID)
					}
				}
				row := ui.Column().Key("run-item-" + run.ID).Focusable().Label(locale.T("swmAutoRunItemA11y", "id", run.ID)).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, Space3), Radius: RadiusSM, Gap: Space1}).Transition(motionListItem())
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					row.Background(ThemeHover())
				}
				row.OnClick(func() {
					open()
				})
				row.Children(func() {
					summary := run.Summary
					if kind == "failed" && run.Error != "" {
						summary = run.Error
					}
					narrow := row.Bounds().W < 700
					renderSummary := func() {
						if summary != "" {
							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text(summary).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}).Shrink(1)
						}
					}
					ui.Row().Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).Children(func() {
						status, kind := automationRunStatus(run.Status)
						ui.Row().Key("run-status-" + run.ID).Style(ui.Style{NoShrink: true, Align: style.Center, Gap: Space2}).Children(func() {
							if unread {
								StatusDot("run-unread-dot-"+run.ID, StatusAttention, locale.T("swmAutoUnreadRunA11y"))
							}
							icon := IconCircleSmall()
							switch kind {
							case "running":
								icon = IconLoader()
							case "succeeded":
								icon = IconCircleCheck()
							case "failed":
								icon = IconCircleX()
							case "stopped":
								icon = IconCircleStop()
							}
							ui.Icon(icon).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: automationCardStatusColor(kind)})
							weight := 400
							if unread {
								weight = weightFor(500)
							}
							ui.Text(status).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: style.Weight(weight), TextColor: ThemePrimaryText(), MaxLines: 1})
						})
						ui.Row().Key("run-start-" + run.ID).Style(ui.Style{NoShrink: true}).Children(func() {
							ui.Text(run.StartedAt.Local().Format("15:04")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						})
						duration := automationRunDuration(run)
						if run.FinishedAt.IsZero() && run.Status == "running" {
							duration = "—"
						}
						ui.Row().Key("run-duration-" + run.ID).Style(ui.Style{NoShrink: true}).Children(func() {
							ui.Text(duration).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						})
						if narrow || summary == "" {
							ui.Box().Style(ui.Style{Grow: 1})
						} else {
							renderSummary()
						}
						// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
						IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunMoreItemA11y", "id", run.ID), Variant: ButtonGhost, Size: ControlXS}).Menu(func(m *ui.Menu) {
							if m.Item(locale.T("swmViewDetails")).Chosen() {
								open()
							}
							if m.Item(locale.T("swmArchive")).Disabled(archived).Chosen() {
								s.setAutomationRunArchived(run.ID, true)
							}
							if m.Item(locale.T("swmUnarchive")).Disabled(!archived).Chosen() {
								s.setAutomationRunArchived(run.ID, false)
							}
						})
					})
					if narrow && summary != "" {
						ui.Row().Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space5)}).Children(renderSummary)
					}
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if shown == 0 {
				ui.Text(locale.T("swmAutoNoMatchingRuns")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(runs) >= 100 {
				ui.Text(locale.T("swmAutoRecentLimitHint")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
			}
		})
	})
}
