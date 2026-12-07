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

var automationRunHistoryPopoverBuildHook func(kind string)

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
	if s != nil {
		if s.uiContext() == nil {
			s.bindUIContext(c)
		}
		ui.Watch(kanbanStateSignal(s).Get, func(_, _ uint64) {
			s.applyWorkspaceUpdates()
		})
	}
	if isNew || selectedID == "" {
		return
	}
	useStateOpen := false
	if s != nil && as != nil {
		automationMu.Lock()
		useStateOpen = openRunID == as.openRunID
		automationMu.Unlock()
	}
	filterOpenSig := ui.NewSignal(false)
	moreOpenSig := ui.NewSignal(false)
	includeArchivedSig := ui.NewSignal(includeArchived)
	watchChange(includeArchivedSig.Get, func(v, _ bool) {
		automationMu.Lock()
		as.includeArchived = v
		as.openRunID = ""
		automationMu.Unlock()
		s.invalidateKanban()
		s.loadAutomationRuns(selectedID)
	})
	type runsSnapshot struct {
		failedOnly, unreadOnly bool
		includeArchived        bool
		runsLoading            bool
		runsErr                string
		runs                   []AutomationRun
		runRead                map[string]time.Time
		runArchived            map[string]bool
		openRunID              string
		selectedUnread         int
		running                bool
		errText                string
		retry                  func()
		selectedRun            *AutomationRun
	}
	readHistory := func() runsSnapshot {
		if s != nil {
			kanbanStateSignal(s).Get()
		}
		automationMu.Lock()
		view := automationRunsViewFor(as, selectedID)
		curIncludeArchived := includeArchived
		curRunsLoading := runsLoading
		curRunsErr := runsErr
		curRuns := runs
		curRunRead := runRead
		curRunArchived := runArchived
		curUnread := selectedUnread
		var running bool
		if as != nil {
			running = as.runningIDs[selectedID]
			if as.selectedID == selectedID {
				curIncludeArchived = as.includeArchived
				curRunsLoading = as.runsLoading
				curRunsErr = as.runsErr
				curRuns = as.runs
				curRunRead = as.runRead
				curRunArchived = as.runArchived
				curUnread = 0
				for _, r := range curRuns {
					if automationRunUnread(curRunRead, r.ID) {
						curUnread++
					}
				}
			}
		}
		curOpenRunID := openRunID
		if useStateOpen && as != nil {
			curOpenRunID = as.openRunID
		}
		automationMu.Unlock()
		var selected *AutomationRun
		for i := range curRuns {
			if curRuns[i].ID == curOpenRunID && curOpenRunID != "" {
				r := curRuns[i]
				selected = &r
				break
			}
		}
		return runsSnapshot{
			failedOnly:      view.failedOnly,
			unreadOnly:      view.unreadOnly,
			includeArchived: curIncludeArchived,
			runsLoading:     curRunsLoading,
			runsErr:         curRunsErr,
			runs:            curRuns,
			runRead:         curRunRead,
			runArchived:     curRunArchived,
			openRunID:       curOpenRunID,
			selectedUnread:  curUnread,
			running:         running,
			errText:         view.err,
			retry:           view.retry,
			selectedRun:     selected,
		}
	}
	ui.Column().Key("automation-runs-section").Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
		ui.Show(func() bool {
			return readHistory().selectedRun != nil
		}, func() {
			ui.Dynamic(func() {
				snap := readHistory()
				if snap.errText != "" {
					ui.Row().Key("automation-runs-action-error").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
						ui.Text(snap.errText).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.Grow(1))
						Button(ButtonOpts{Text: locale.T("commonRetry"), Label: locale.T("commonRetry"), OnClick: snap.retry, Variant: ButtonSecondary, Size: ControlXS})
					})
				}
				if snap.selectedRun == nil {
					return
				}
				run := *snap.selectedRun
				running := snap.running
				fadeEnter := motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Opacity: true}, style.Opacity(0), style.Attr{})
				ui.Column().Key("automation-run-detail-"+run.ID).Style(style.Width(style.Fill), style.Gap(Space3), fadeEnter).Children(func() {
					ui.Row().Key("run-detail-header").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
						Button(ButtonOpts{Text: locale.T("swmAutoBackToRuns"), Label: locale.T("swmAutoBackToRunsA11y"), OnClick: func() { automationMu.Lock(); as.openRunID = ""; automationMu.Unlock(); s.invalidateKanban() }, Variant: ButtonGhost, Size: ControlXS})
						status, kind := automationRunStatus(run.Status)
						ui.Text(status).Style(style.TextColor(automationCardStatusColor(kind)), style.Grow(1))
						Button(ButtonOpts{Text: locale.T("swmAutoRunAgain"), Disabled: func() bool { return running }, OnClick: func() { s.requestAutomationRun(selectedID) }, Variant: ButtonSecondary, Size: ControlXS})
						if run.ThreadID != "" {
							Button(ButtonOpts{Text: locale.T("swmOpenThread"), Label: "run-open-thread-" + run.ID, OnClick: func() { s.revealThread(run.ThreadID) }, Variant: ButtonSecondary, Size: ControlXS})
						}
						IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunDetailMoreA11y"), Variant: ButtonGhost, Size: ControlXS}).Menu(func(m *ui.Menu) {
							m.Item(locale.T("swmAutoCopyRunID")).OnClick(func() {
								c.WriteClipboard(run.ID)
							})
						})
					})
					end := locale.T("swmAutoRunStatusRunning")
					if !run.FinishedAt.IsZero() {
						end = run.FinishedAt.Local().Format("2006-01-02 15:04:05")
					} else if run.Status != "running" {
						end = "—"
					}
					ui.Text(run.StartedAt.Local().Format("2006-01-02 15:04:05")+" → "+end+" · "+automationRunDuration(run)).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					if badge := automationRunTriggerBadge(run); badge != "" {
						ui.Text(badge).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					} else if run.Trigger == "scheduled" {
						ui.Text(locale.T("swmAutoSectionSchedule")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					}
					for _, part := range []struct{ key, label, text string }{{"summary", locale.T("swmAutoRunSummary"), run.Summary}, {"error", locale.T("swmAutoRunError"), run.Error}} {
						if part.text == "" {
							continue
						}
						part := part
						ui.Column().Key("run-detail-"+part.key).Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
								if part.key == "error" {
									ui.Icon(IconCircleX()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Danger))
								}
								ui.Text(part.label).Style(style.Grow(1), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
								CopyButton(CopyButtonProps{Key: "run-copy-" + part.key, Label: locale.T("swmAutoCopyPartA11y", "part", part.label), Text: locale.T("commonCopy"), Value: func() string { return part.text }})
							})
							ui.Text(part.text).Style(style.Width(style.Fill), style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text)).Selectable()
						})
					}
				})
			})
		})
		ui.Show(func() bool {
			return readHistory().selectedRun == nil
		}, func() {
			ui.Dynamic(func() {
				snap := readHistory()
				if snap.errText == "" {
					return
				}
				ui.Row().Key("automation-runs-action-error").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
					ui.Text(snap.errText).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.Grow(1))
					Button(ButtonOpts{Text: locale.T("commonRetry"), Label: locale.T("commonRetry"), OnClick: snap.retry, Variant: ButtonSecondary, Size: ControlXS})
				})
			})
			ui.Row().Key("automation-runs-header").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
				filter := Button(ButtonOpts{Label: locale.T("swmAutoFilterRunsA11y"), Variant: ButtonSecondary, Size: ControlXS, OnClick: func() {
					togglePopoverOpen(filterOpenSig)
				}})
				filter.Children(func() {
					ui.Text(func() string {
						snap := readHistory()
						filterLabel := locale.T("swmAll")
						if snap.failedOnly {
							filterLabel = locale.T("swmAutoRunStatusFailed")
						}
						if snap.unreadOnly || snap.includeArchived {
							filterLabel += " •"
						}
						return filterLabel + " ▾"
					}).Style(style.FontSize(uiFontBind(TypeCaption)))
				})
				appPopover(filter, filterOpenSig, nil, func() {
					if automationRunHistoryPopoverBuildHook != nil {
						automationRunHistoryPopoverBuildHook("filter")
					}
					popoverCard(ui.Column().Key("automation-runs-filters")).Style(style.Padding(Space2), style.Gap(Space1)).Children(func() {
						ui.Dynamic(func() {
							snap := readHistory()
							automationMu.Lock()
							view := automationRunsViewFor(as, selectedID)
							automationMu.Unlock()
							for _, f := range []struct {
								keySuffix, label string
								active           bool
								click            func()
							}{
								{"全部", locale.T("swmAll"), !snap.failedOnly, func() { view.failedOnly = false }}, {"失败", locale.T("swmAutoRunStatusFailed"), snap.failedOnly, func() { view.failedOnly = true }}, {"未读", locale.T("swmAutoUnread"), snap.unreadOnly, func() { view.unreadOnly = !view.unreadOnly }},
							} {
								f := f
								variant := ButtonGhost
								if f.active {
									variant = ButtonSecondary
								}
								Button(ButtonOpts{Text: f.label, Label: locale.T("swmAutoFilterOptionA11y", "label", f.label), OnClick: func() { automationMu.Lock(); f.click(); automationMu.Unlock(); s.invalidateKanban() }, Variant: variant, Size: ControlXS})
							}
						})
						ui.Switch(includeArchivedSig, locale.T("swmAutoShowArchived")).Key("automation-runs-include-archived")
						ui.Text(locale.T("swmAutoShowArchived")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
					})
				})
				ui.Box().Style(style.Grow(1))
				more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunsMoreA11y"), Variant: ButtonGhost, Size: ControlXS, OnClick: func() {
					togglePopoverOpen(moreOpenSig)
				}})
				appPopover(more, moreOpenSig, nil, func() {
					if automationRunHistoryPopoverBuildHook != nil {
						automationRunHistoryPopoverBuildHook("more")
					}
					popoverCard(ui.Column().Key("automation-runs-more-menu")).Style(style.Padding(Space2), style.Gap(Space1)).Children(func() {
						Button(ButtonOpts{Text: locale.T("swmAutoMarkAllRead"), Label: locale.T("swmAutoMarkAllRead"), Disabled: func() bool { return readHistory().selectedUnread == 0 }, OnClick: func() {
							moreOpenSig.Set(false)
							s.markAllAutomationRunsRead(selectedID)
						}, Variant: ButtonGhost, Size: ControlXS})
						Button(ButtonOpts{Text: locale.T("swmAutoRefreshRuns"), Label: locale.T("swmAutoRefreshRuns"), Loading: func() bool { return readHistory().runsLoading }, OnClick: func() {
							moreOpenSig.Set(false)
							s.loadAutomationRuns(selectedID)
						}, Variant: ButtonGhost, Size: ControlXS})
					})
				})
			})
			ui.Dynamic(func() {
				snap := readHistory()
				if snap.selectedRun != nil {
					return
				}
				if snap.runsLoading && len(snap.runs) == 0 {
					LoadingIndicator(nil, locale.T("swmAutoLoadingRuns"), IconSM)
					return
				}
				if snap.runsErr != "" {
					ui.Text(locale.T("swmAutoLoadRunsFailed", "err", snap.runsErr)).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
					Button(ButtonOpts{Text: locale.T("commonRetry"), OnClick: func() { s.loadAutomationRuns(selectedID) }, Variant: ButtonSecondary, Size: ControlXS})
					return
				}
				if len(snap.runs) == 0 {
					ui.Text(locale.T("swmAutoNoRuns")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					return
				}
				ordered := sortedAutomationRuns(selectedID, snap.runs)
				shown, lastDay := 0, ""
				listFadeEnter := motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Opacity: true}, style.Opacity(0), style.Attr{})
				winSize := c.Size()
				ui.Column().Key("runs-list-col").Style(style.Width(style.Fill), style.Gap(Space0), listFadeEnter).Children(func() {
					for _, run := range ordered {
						run := run
						unread := automationRunUnread(snap.runRead, run.ID)
						archived := snap.runArchived[run.ID]
						_, kind := automationRunStatus(run.Status)
						if (snap.failedOnly && kind != "failed") || (snap.unreadOnly && !unread) || (archived && !snap.includeArchived) {
							continue
						}
						shown++
						day := automationRunDate(run.StartedAt, time.Now())
						if day != lastDay {
							ui.Text(day).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.TextMuted), style.Margin(Space5, 0, Space2, 0))
							lastDay = day
						}
						open := func() {
							automationMu.Lock()
							openAutomationRun(as, run.ID)
							automationMu.Unlock()
							s.invalidateKanban()
							if unread {
								s.markAutomationRunRead(selectedID, run.ID)
							}
						}
						row := ui.Column().Key("run-item-"+run.ID).Focusable().Label(locale.T("swmAutoRunItemA11y", "id", run.ID)).
							Style(
								style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Gap(Space1),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionListItem(),
							)
						rowSize := row.Size()
						row.OnClick(func() {
							open()
						})
						row.Children(func() {
							summary := run.Summary
							if kind == "failed" && run.Error != "" {
								summary = run.Error
							}
							isNarrow := func() bool {
								if w := rowSize.Get().Width; w > 0 {
									return w < 700
								}
								return winSize.Get().Width < 1100
							}
							renderSummary := func() {
								if summary != "" {
									ui.Text(summary).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								}
							}
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
								status, kind := automationRunStatus(run.Status)
								ui.Row().Key("run-status-"+run.ID).Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space2)).Children(func() {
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
									ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(automationCardStatusColor(kind)))
									weight := 400
									if unread {
										weight = weightFor(500)
									}
									ui.Text(status).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(style.Weight(weight)), style.TextColor(style.Palette.Text), style.SingleLine(true))
								})
								ui.Row().Key("run-start-" + run.ID).Style(style.NoShrink(true)).Children(func() {
									ui.Text(run.StartedAt.Local().Format("15:04")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
								})
								duration := automationRunDuration(run)
								if run.FinishedAt.IsZero() && run.Status == "running" {
									duration = "—"
								}
								ui.Row().Key("run-duration-" + run.ID).Style(style.NoShrink(true)).Children(func() {
									ui.Text(duration).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
								})
								ui.Show(func() bool { return isNarrow() || summary == "" }, func() {
									ui.Box().Style(style.Grow(1))
								})
								ui.Show(func() bool { return !isNarrow() && summary != "" }, renderSummary)
								IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoRunMoreItemA11y", "id", run.ID), Variant: ButtonGhost, Size: ControlXS}).Menu(func(m *ui.Menu) {
									m.Item(locale.T("swmViewDetails")).OnClick(func() {
										open()
									})
									m.Item(locale.T("swmArchive")).Disabled(archived).OnClick(func() {
										s.setAutomationRunArchived(run.ID, true)
									})
									m.Item(locale.T("swmUnarchive")).Disabled(!archived).OnClick(func() {
										s.setAutomationRunArchived(run.ID, false)
									})
								})
							})
							ui.Show(func() bool { return isNarrow() && summary != "" }, func() {
								ui.Row().Style(style.Width(style.Fill), style.Padding(0, Space5)).Children(renderSummary)
							})
						})
					}
					if shown == 0 {
						ui.Text(locale.T("swmAutoNoMatchingRuns")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					}
					if len(snap.runs) >= 100 {
						ui.Text(locale.T("swmAutoRecentLimitHint")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					}
				})
			})
		})
	})
}
