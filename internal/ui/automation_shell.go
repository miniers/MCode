package mcodeui

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

var automationShellMorePopoverBuildHook func()

type automationWorkspaceProps struct {
	ScopeID          string
	SearchText       string
	SearchTextGetter func() string
	AvailableWidth   float32
	AvailWidthGetter func() float32
	ClearSearch      func()
}

func renderAutomationSidebarSection(s *chatState) {
	if s == nil {
		return
	}
	as := getAutomationState(s)
	sidebarRow := func(key, label, a11yLabel string, active func() bool, onSelect func()) {
		row := ui.Row().Key(key).Style(
			style.Width(style.Fill),
			style.Height(RowHeight),
			style.Radius(RowCornerRadius),
			style.Padding(0, Space3),
			style.Align(style.Center),
			style.When(active, style.Background(style.Palette.Text.Alpha(0.12))),
			style.When(func() bool { return !active() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
		).Focusable().Label(a11yLabel).
			OnClick(func() {
				onSelect()
				s.invalidateKanban()
			}).
			OnKey(func(ev ui.KeyEvent) bool {
				if ev.Key == ui.KeyEnter && ev.Mods == 0 {
					onSelect()
					s.invalidateKanban()
					return true
				}
				return false
			})
		row.Children(func() {
			ui.Text(label).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text))
		})
	}
	ui.Column().Key("automation-sidebar-section").Style(style.Width(style.Fill)).Children(func() {
		automationMu.Lock()
		initialUnread := as.unreadOnly
		automationMu.Unlock()
		unreadSig := ui.NewSignal(initialUnread)
		watchChange(unreadSig.Get, func(v, _ bool) {
			automationMu.Lock()
			as.unreadOnly = v
			automationMu.Unlock()
			s.invalidateKanban()
		})
		ui.Watch(func() bool {
			kanbanStateSignal(s).Get()
			automationMu.Lock()
			u := as.unreadOnly
			automationMu.Unlock()
			return u
		}, func(u, _ bool) {
			if unreadSig.Peek() != u {
				unreadSig.Set(u)
			}
		})
		for i, item := range []struct{ keySuffix, label string }{
			{"全部", locale.T("swmAll")},
			{"失败", locale.T("swmAutoRunStatusFailed")},
			{"已暂停", locale.T("swmAutoStatusPaused")},
		} {
			i := i
			sidebarRow("automation-sidebar-"+item.keySuffix, item.label, item.label, func() bool {
				kanbanStateSignal(s).Get()
				automationMu.Lock()
				f := as.filter
				automationMu.Unlock()
				return f == i
			}, func() {
				automationMu.Lock()
				as.filter = i
				automationMu.Unlock()
			})
		}
		ui.Column().Key("automation-sidebar-origin").Style(style.Width(style.Fill), style.Padding(Space2, 0, Space2, 0)).Children(func() {
			for _, opt := range []struct {
				key, label, value string
			}{
				{key: "automation-origin-all", label: locale.T("swmAutoOriginAll"), value: ""},
				{key: "automation-origin-steward", label: locale.T("swmSteward"), value: "steward"},
			} {
				opt := opt
				sidebarRow(opt.key, opt.label, opt.key, func() bool {
					kanbanStateSignal(s).Get()
					automationMu.Lock()
					of := as.originFilter
					automationMu.Unlock()
					return of == opt.value
				}, func() {
					automationMu.Lock()
					as.originFilter = opt.value
					automationMu.Unlock()
				})
			}
		})
		ui.Switch(unreadSig, locale.T("swmAutoUnread")).Key("automation-unread-filter")
	})
}

func renderAutomationWorkspaceInScope(s *chatState, p automationWorkspaceProps) {
	s.bindUIContext(ui.Current())
	renderAutomationScopedBody(s, p)
}

func automationCanCreate(s *chatState) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.projects) > 0
}

func watchAutomationProjectPicker(s *chatState, as *automationState, open *ui.Signal[bool]) {
	watchChange(open.Get, func(v, _ bool) {
		if !v {
			automationMu.Lock()
			as.chooseProjectOpen = false
			as.pendingProjectChoice = nil
			automationMu.Unlock()
		}
	})
	ui.WatchFunc(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		defer automationMu.Unlock()
		return as.chooseProjectOpen
	}, func(v, _ bool) {
		if !v && open.Peek() {
			open.Set(false)
		}
	}, nil)
}

func requestNewAutomation(s *chatState, scopeID string, chooseProject func(onChosen func(projectID string))) {
	if !automationCanCreate(s) {
		return
	}
	chosen := false
	open := func(id string) {
		if chosen || id == "" {
			return
		}
		s.mu.Lock()
		projects := slices.Clone(s.projects)
		s.mu.Unlock()
		valid := false
		for _, p := range projects {
			if p.ID == id {
				valid = true
				break
			}
		}
		if !valid {
			return
		}
		chosen = true
		as := getAutomationState(s)
		as.resetToNewAutomation(s)
		automationMu.Lock()
		as.editorProjectID = id
		automationMu.Unlock()
		s.invalidateKanban()
	}
	if scopeID != "" {
		open(scopeID)
	} else if chooseProject != nil {
		chooseProject(open)
	}
}

func prepareAutomationLeave(s *chatState, next func()) bool {
	if s == nil {
		return true
	}
	as := getAutomationState(s)
	automationMu.Lock()
	if !as.editorOpen || !as.dirty() {
		automationMu.Unlock()
		return true
	}
	as.pendingLeave = next
	as.confirmDiscard = true
	automationMu.Unlock()
	s.invalidateKanban()
	return false
}

func handleAutomationEscape(s *chatState) bool {
	if s == nil {
		return false
	}
	as := getAutomationState(s)
	automationMu.Lock()
	switch {
	case as.chooseProjectOpen:
		as.chooseProjectOpen = false
		as.pendingProjectChoice = nil
	case as.confirmDiscard:
		as.confirmDiscard = false
		as.pendingLeave = nil
	case as.confirmRun:
		as.confirmRun = false
	case as.editorOpen:
		as.closeEditor()
	case as.confirmDelete:
		as.confirmDelete = false
	case as.openRunID != "":
		as.openRunID = ""
	case as.narrowDetail:
		as.narrowDetail = false
	default:
		automationMu.Unlock()
		return false
	}
	automationMu.Unlock()
	s.invalidateKanban()
	return true
}

func automationScopeUnread(s *chatState) (count int, known bool) {
	if s == nil {
		return 0, false
	}
	automationMu.Lock()
	defer automationMu.Unlock()
	as := automationStates[s]
	if as == nil || !as.initialized || !as.unreadKnown {
		return 0, false
	}
	for _, n := range as.unread {
		count += n
	}
	return count, true
}

type automationViewSnapshot struct {
	autos           []Automation
	visible         []Automation
	selected        Automation
	unread          map[string]int
	runningIDs      map[string]bool
	busyIDs         map[string]bool
	schedulerStatus AutomationSchedulerStatus
	loading         bool
	errMsg          string
	narrowDetail    bool
	confirmDelete   bool
	editorOpen      bool
	detailTab       int
	runs            []AutomationRun
	runRead         map[string]time.Time
	runArchived     map[string]bool
	includeArchived bool
	runsLoading     bool
	runsErr         string
	openRunID       string
	isNew           bool
	formErr         string
	saving          bool
	discardOpen     bool
	filter          int
	originFilter    string
	unreadOnly      bool
	selectedID      string
}

func snapshotAutomationView(as *automationState, searchText string) automationViewSnapshot {
	automationMu.Lock()
	snap := automationViewSnapshot{
		autos:           slices.Clone(as.autos),
		unread:          maps.Clone(as.unread),
		filter:          as.filter,
		originFilter:    as.originFilter,
		unreadOnly:      as.unreadOnly,
		selectedID:      as.selectedID,
		runningIDs:      maps.Clone(as.runningIDs),
		busyIDs:         maps.Clone(as.busyIDs),
		schedulerStatus: as.schedulerStatus,
		loading:         as.loading,
		errMsg:          as.err,
		narrowDetail:    as.narrowDetail,
		confirmDelete:   as.confirmDelete,
		editorOpen:      as.editorOpen,
		detailTab:       as.detailTab,
		runs:            slices.Clone(as.runs),
		runRead:         maps.Clone(as.runRead),
		runArchived:     maps.Clone(as.runArchived),
		includeArchived: as.includeArchived,
		runsLoading:     as.runsLoading,
		runsErr:         as.runsErr,
		openRunID:       as.openRunID,
		isNew:           as.isNew,
		formErr:         as.formErr,
		saving:          as.saving,
		discardOpen:     as.confirmDiscard,
	}
	automationMu.Unlock()
	if snap.runningIDs == nil {
		snap.runningIDs = make(map[string]bool)
	}
	if snap.busyIDs == nil {
		snap.busyIDs = make(map[string]bool)
	}
	snap.visible = filterAutomationStatusWithOrigin(snap.autos, searchText, snap.filter, snap.originFilter, snap.unreadOnly, snap.unread)
	for _, a := range snap.visible {
		if a.ID == snap.selectedID {
			snap.selected = a
			break
		}
	}
	return snap
}

func renderAutomationScopedBody(s *chatState, p automationWorkspaceProps) {
	c := ui.Current()
	if s == nil {
		return
	}
	ui.Watch(kanbanStateSignal(s).Get, func(_, _ uint64) {
		s.applyWorkspaceUpdates()
	})
	as := getAutomationState(s)
	automationMu.Lock()
	needLoad := as.projectID != p.ScopeID || !as.initialized
	if as.projectID != p.ScopeID {
		as.stopSchedulePreview()
		*as = automationState{loadID: as.loadID, runsLoadID: as.runsLoadID, saveID: as.saveID, previewEpoch: as.previewEpoch, runRequest: as.runRequest + 1, selectionVersion: as.selectionVersion + 1, editSession: as.editSession + 1, watchStop: as.watchStop, runningIDs: make(map[string]bool), busyIDs: make(map[string]bool), projectID: p.ScopeID, filter: as.filter, originFilter: as.originFilter, unreadOnly: as.unreadOnly, detailWidth: as.detailWidth}
	}
	automationMu.Unlock()
	if needLoad && s.client != nil {
		s.startAutomationWatch(p.ScopeID)
		s.loadAutomations(p.ScopeID)
	}
	searchText := func() string {
		if p.SearchTextGetter != nil {
			return p.SearchTextGetter()
		}
		return p.SearchText
	}
	readSnap := func() automationViewSnapshot {
		kanbanStateSignal(s).Get()
		return snapshotAutomationView(as, searchText())
	}
	initial := ui.Untrack(func() automationViewSnapshot { return snapshotAutomationView(as, searchText()) })
	winSize := c.Size()
	root := ui.Column().Key("automation-workspace-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Surface))
	type automationLayout struct {
		availWidth float32
		narrow     bool
	}
	layoutMemo := ui.NewMemo(func() automationLayout {
		sz := winSize.Get()
		width := sz.Width
		availWidth := p.AvailableWidth
		if p.AvailWidthGetter != nil {
			availWidth = p.AvailWidthGetter()
		}
		if availWidth <= 0 {
			availWidth = width
			if s.tasksWindowView != "" && availWidth > TasksSidebarWidth {
				availWidth -= TasksSidebarWidth
			}
		}
		narrow := width < automationNarrowWidth || availWidth < KanbanBoardPaneMinWidth+sidePaneHandleWidth+KanbanDetailMinWidth
		return automationLayout{availWidth: availWidth, narrow: narrow}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		handleAutomationEscape(s)
	})
	closeNarrow := func() {
		automationMu.Lock()
		as.narrowDetail = false
		automationMu.Unlock()
		s.invalidateKanban()
	}
	renderList := func() {
		ui.Column().Key("automation-list-col").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			renderAutomationList(automationListProps{
				ScopeID:         p.ScopeID,
				Scroll:          ensureScrollState(&as.listScroll),
				KeyboardFocusID: &as.keyboardFocusID,
				Now:             time.Now(),
				Snapshot: func() automationListSnapshot {
					snap := readSnap()
					s.mu.Lock()
					projects := slices.Clone(s.projects)
					s.mu.Unlock()
					names := make(map[string]string, len(projects))
					for _, project := range projects {
						names[project.ID] = project.Name
					}
					return automationListSnapshot{
						Visible:      snap.visible,
						SelectedID:   snap.selectedID,
						Unread:       snap.unread,
						RunningIDs:   snap.runningIDs,
						ProjectNames: names,
						EditorOpen:   snap.editorOpen,
					}
				},
				OnSelect: func(a Automation) { as.selectAutomation(a, s) },
				OnEdit: func(a Automation) {
					automationMu.Lock()
					as.fillAutomation(a)
					as.editorOpen = true
					automationMu.Unlock()
					s.invalidateKanban()
				},
			})
		})
	}
	renderDetail := func() {
		ui.Column().Key("automation-detail-col").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			ui.Show(func() bool {
				return readSnap().selected.ID == ""
			}, func() {
				ui.Column().Key("automation-select-prompt-wrap").Label("automation-select-prompt").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space5)).Children(func() {
					renderTaskDetailDrawerEmpty("automation-select-prompt", locale.T("swmAutoNoneSelected"))
				})
			})
			ui.DynamicOn(func() string {
				return readSnap().selected.ID
			}, func(selectedID string) {
				if selectedID == "" {
					return
				}
				initialSnap := ui.Untrack(func() automationViewSnapshot { return snapshotAutomationView(as, searchText()) })
				moreOpenSig := ui.NewSignal(false)
				enabledSig := ui.NewSignal(initialSnap.selected.Enabled)
				detailTabSig := ui.NewSignal(initialSnap.detailTab)
				ui.Watch(func() bool { return readSnap().selected.Enabled }, func(v, _ bool) {
					if enabledSig.Peek() != v {
						enabledSig.Set(v)
					}
				})
				ui.Watch(func() int { return readSnap().detailTab }, func(v, _ int) {
					if detailTabSig.Peek() != v {
						detailTabSig.Set(v)
					}
				})
				watchChange(enabledSig.Get, func(v, _ bool) {
					cur := ui.Untrack(func() Automation { return snapshotAutomationView(as, "").selected })
					if cur.ID == selectedID && cur.Enabled != v {
						s.setAutomationEnabled(cur, v)
					}
				})
				renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
					Key: "automation-selected-header",
					Dynamic: func() taskDetailDrawerHeaderOpts {
						snap := readSnap()
						selected := snap.selected
						var leading func()
						var onClose func()
						if layoutMemo.Get().narrow {
							leading = func() {
								Button(ButtonOpts{Text: locale.T("swmAutoBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: closeNarrow})
							}
							onClose = closeNarrow
						}
						statusText, statusKind := automationLocalizedCardStatus(selected, snap.runningIDs[selected.ID])
						var statusColor style.Color
						if statusText != "" {
							statusColor = automationCardStatusColor(statusKind)
						}
						projectName := ""
						if p.ScopeID == "" {
							projectName = projectNameFor(s, selected.ProjectID)
						}
						return taskDetailDrawerHeaderOpts{
							Leading:       leading,
							OriginSteward: isStewardAutomationOrigin(selected.Origin),
							StatusLabel:   statusText,
							StatusColor:   statusColor,
							Title:         selected.Name,
							ProjectName:   projectName,
							OnClose:       onClose,
						}
					},
					ExtraActions: func() {
						ui.Switch(enabledSig, locale.T("swmAutoEnableA11y")).Key("automation-detail-toggle").Disabled(func() bool { return readSnap().busyIDs[selectedID] })
						Button(ButtonOpts{Text: locale.T("swmAutoRunNow"), Label: locale.T("swmAutoRunNow"), Disabled: func() bool {
							snap := readSnap()
							return snap.runningIDs[selectedID] || snap.busyIDs[selectedID]
						}, Variant: ButtonSecondary, Size: ControlSM, OnClick: func() { s.requestAutomationRun(selectedID) }})
						more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoMoreA11y"), Variant: ButtonGhost, OnClick: func() {
							togglePopoverOpen(moreOpenSig)
						}})
						appPopover(more, moreOpenSig, nil, func() {
							if automationShellMorePopoverBuildHook != nil {
								automationShellMorePopoverBuildHook()
							}
							popoverCard(ui.Column().Key("automation-more-menu")).Style(style.Padding(Space2, Space2)).Children(func() {
								Button(ButtonOpts{Text: locale.T("commonCopy"), Label: locale.T("swmAutoCopyA11y"), Variant: ButtonGhost, OnClick: func() {
									moreOpenSig.Set(false)
									cur := ui.Untrack(func() Automation { return snapshotAutomationView(as, "").selected })
									s.duplicateAutomation(cur)
								}})
								Button(ButtonOpts{Text: locale.T("commonDelete"), Variant: ButtonDanger, OnClick: func() {
									automationMu.Lock()
									as.confirmDelete = true
									automationMu.Unlock()
									moreOpenSig.Set(false)
									s.invalidateKanban()
								}})
							})
						})
					},
					CloseKey:     "automation-detail-close",
					CloseLabel:   locale.T("swmAutoCloseDetailA11y"),
					CloseTooltip: locale.T("commonClose"),
				})
				ui.Column().Key("automation-detail-body").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(0, Space5, Space5, Space5), style.Gap(Space3)).Children(func() {
					ui.Text(func() string { return automationScheduleText(readSnap().selected.Schedule) }).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
					Segmented("automation-detail-tabs", detailTabSig, []Segment{{Label: locale.T("swmAutoTabRuns")}, {Label: locale.T("swmAutoTabConfig")}}, func(i int) {
						automationMu.Lock()
						as.detailTab = i
						automationMu.Unlock()
						s.invalidateKanban()
					})
					ui.Show(func() bool { return readSnap().detailTab == 0 }, func() {
						snap := ui.Untrack(func() automationViewSnapshot { return snapshotAutomationView(as, searchText()) })
						unreadCount := 0
						for _, r := range snap.runs {
							if automationRunUnread(snap.runRead, r.ID) {
								unreadCount++
							}
						}
						scroll := ui.ScrollView().Key("automation-history-scroll").Style(style.Grow(1), style.Width(style.Fill))
						if snap.openRunID == "" {
							scroll.TrackScroll(ensureScrollState(&as.historyScroll))
						}
						scroll.Children(func() {
							renderAutomationRunHistory(s, as, false, selectedID, unreadCount, snap.includeArchived, snap.runsLoading, snap.runsErr, snap.runs, snap.runRead, snap.runArchived, snap.openRunID)
						})
					})
					ui.Show(func() bool { return readSnap().detailTab != 0 }, func() {
						ui.Dynamic(func() {
							snap := readSnap()
							selected := snap.selected
							Button(ButtonOpts{Text: locale.T("commonEdit"), Variant: ButtonSecondary, OnClick: func() {
								automationMu.Lock()
								if !as.dirty() {
									as.fillAutomation(selected)
								}
								as.editorOpen = true
								automationMu.Unlock()
								s.invalidateKanban()
							}})
							view := selected
							view.Provider = s.providerDisplayName(selected.Provider)
							renderAutomationConfig(view)
						})
					})
				})
			})
		})
	}
	type automationBodyMode int
	const (
		bodyLoading automationBodyMode = iota
		bodyError
		bodyEmpty
		bodyList
	)
	type automationBodyKey struct {
		mode       automationBodyMode
		errMsg     string
		filtered   bool
		narrow     bool
		availWidth float32
	}
	bodyKeyMemo := ui.NewMemo(func() automationBodyKey {
		snap := readSnap()
		if snap.loading && len(snap.autos) == 0 {
			return automationBodyKey{mode: bodyLoading}
		}
		if snap.errMsg != "" && len(snap.autos) == 0 {
			return automationBodyKey{mode: bodyError, errMsg: snap.errMsg}
		}
		if len(snap.visible) == 0 {
			filtered := strings.TrimSpace(searchText()) != "" || snap.filter != 0 || snap.originFilter != "" || snap.unreadOnly
			return automationBodyKey{mode: bodyEmpty, filtered: filtered}
		}
		l := layoutMemo.Get()
		var splitW float32
		if !l.narrow {
			splitW = l.availWidth
		}
		return automationBodyKey{mode: bodyList, narrow: l.narrow, availWidth: splitW}
	})
	root.Children(func() {
		ui.Dynamic(func() {
			snap := readSnap()
			if hint := automationSchedulerHint(snap.schedulerStatus); hint != "" {
				ui.Text(hint).Key("automation-scheduler-hint").Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning))
			}
			if snap.errMsg != "" && len(snap.autos) > 0 {
				ui.Text(locale.T("swmRefreshFailed", "err", snap.errMsg)).Style(style.TextColor(style.Palette.Danger))
			}
		})
		ui.DynamicOn(bodyKeyMemo.Get, func(k automationBodyKey) {
			switch k.mode {
			case bodyLoading:
				ui.Column().Key("automation-loading-box").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { LoadingIndicator(nil, locale.T("swmAutoLoading"), IconMD) })
			case bodyError:
				ui.Column().Key("automation-error-box").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space2)).Children(func() {
					ui.Text(k.errMsg).Style(style.TextColor(style.Palette.Danger))
					Button(ButtonOpts{Text: locale.T("commonRetry"), OnClick: func() { s.loadAutomations(p.ScopeID) }, Variant: ButtonSecondary})
				})
			case bodyEmpty:
				if k.filtered {
					EmptyState(EmptyStateProps{
						Key:   "automation-empty-full",
						Icon:  IconSearch(),
						Title: locale.T("swmNoMatches"),
						Action: func() {
							Button(ButtonOpts{Text: locale.T("swmClearFilters"), Variant: ButtonSecondary, OnClick: func() {
								automationMu.Lock()
								as.filter = 0
								as.originFilter = ""
								as.unreadOnly = false
								automationMu.Unlock()
								if p.ClearSearch != nil {
									p.ClearSearch()
								}
								s.invalidateKanban()
							}})
						},
					}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center))
				} else {
					label := locale.T("swmAutoEmptyAll")
					if p.ScopeID != "" {
						label = locale.T("swmAutoEmptyProject")
					}
					EmptyState(EmptyStateProps{
						Key:   "automation-empty-full",
						Icon:  IconCalendarClock(),
						Title: label,
						Action: func() {
							chooseOpenSig := ui.NewSignal(false)
							watchAutomationProjectPicker(s, as, chooseOpenSig)
							button := Button(ButtonOpts{Text: locale.T("swmAutoNew"), Disabled: func() bool { kanbanStateSignal(s).Get(); return !automationCanCreate(s) }, Variant: ButtonPrimary, OnClick: func() {
								requestNewAutomation(s, p.ScopeID, func(onChosen func(string)) {
									automationMu.Lock()
									as.pendingProjectChoice = onChosen
									as.chooseProjectOpen = true
									automationMu.Unlock()
									chooseOpenSig.Set(true)
									as.projectListState().reset()
								})
							}})
							background := ThemeSurfacePopover()
							native := isAppFlyoutServices(c)
							appFlyoutPopover("automation-empty-choose-project", button, chooseOpenSig, nil, appFlyoutProps{Width: 320, Background: &background}, func() {
								s.mu.Lock()
								projects := slices.Clone(s.projects)
								s.mu.Unlock()
								items := make([]searchListItem, 0, len(projects))
								for _, project := range projects {
									items = append(items, searchListItem{ID: project.ID, Title: project.Name})
								}
								card := ui.Column().Key("automation-project-menu")
								if !native {
									card = popoverCard(card)
								}
								card.Style(style.Width(320), style.Padding(Space2), style.Gap(Space1)).
									Children(func() {
										searchList(searchListProps{
											Key:         "automation-choose-project",
											Label:       locale.T("swmSearchProjects"),
											Placeholder: locale.T("swmSelectProjectPlaceholder"),
											Empty:       locale.T("swmNoMatchingProjects"),
											Items:       items,
											State:       as.projectListState(),
											OnSelect: func(id string) {
												automationMu.Lock()
												choose := as.pendingProjectChoice
												as.pendingProjectChoice = nil
												as.chooseProjectOpen = false
												automationMu.Unlock()
												chooseOpenSig.Set(false)
												s.invalidateKanban()
												if choose != nil {
													choose(id)
												}
											},
											OnDismiss: func() {
												chooseOpenSig.Set(false)
											},
										})
									})
							})
						},
					}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center))
				}
			case bodyList:
				if !k.narrow {
					automationMu.Lock()
					preferredWidth := as.detailWidth
					automationMu.Unlock()
					renderTaskDetailDrawerSplit(taskDetailDrawerSplitOpts{
						AvailableWidth: k.availWidth,
						PreferredWidth: preferredWidth,
						SplitKey:       "automation-main-row",
						BoardKey:       "automation-split-list",
						HandleKey:      "automation-split-handle",
						PaneKey:        "automation-split-detail",
						OnWidthChange: func(w float32) {
							automationMu.Lock()
							as.detailWidth = w
							automationMu.Unlock()
							s.invalidateKanban()
						},
						OnWidthCommit: func(w float32) {
							automationMu.Lock()
							as.detailWidth = w
							automationMu.Unlock()
							s.invalidateKanban()
						},
						Board:  func(float32) { renderList() },
						Detail: renderDetail,
					})
				} else {
					ui.Row().Key("automation-main-row").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(renderList)
				}
			}
		})
	})
	ui.Show(func() bool {
		if !layoutMemo.Get().narrow {
			return false
		}
		snap := readSnap()
		return snap.narrowDetail && snap.selected.ID != ""
	}, func() {
		renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
			SheetKey: "automation-detail-sheet",
			OnClose: func() {
				automationMu.Lock()
				blocked := as.editorOpen || as.confirmDelete || as.confirmRun || as.confirmDiscard || as.chooseProjectOpen || as.openRunID != ""
				automationMu.Unlock()
				if !blocked {
					closeNarrow()
				}
			},
			Content: renderDetail,
		})
	})
	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		open := as.editorOpen
		automationMu.Unlock()
		return open
	}, func() {
		snap := ui.Untrack(func() automationViewSnapshot { return snapshotAutomationView(as, searchText()) })
		editorOpenSig := ui.NewSignal(true)
		ui.Watch(editorOpenSig.Get, func(v, prev bool) {
			if !v && prev {
				automationMu.Lock()
				dirty := as.dirty()
				if dirty {
					as.confirmDiscard = true
				} else {
					as.closeEditor()
				}
				automationMu.Unlock()
				if dirty {
					// 放弃确认期间保持弹窗信号开启，避免后续按 Esc 穿透到工作区关闭。
					editorOpenSig.Set(true)
				}
				s.invalidateKanban()
			}
		})
		modalDragModal("automation-editor-modal", editorOpenSig, func() {
			ui.Column().Key("automation-editor-card").Style(
				style.MaxWidth(func() float32 {
					return min(automationEditorMaxWidth, max(0, winSize.Get().Width-modalDragPanelInset))
				}),
				style.MaxHeight(func() float32 {
					return max(0, winSize.Get().Height-modalDragPanelInset)
				}),
				style.Background(style.Palette.Surface),
				style.Radius(RadiusLG),
				style.Padding(Space5, Space5),
				style.Gap(Space4),
			).Children(func() {
				renderAutomationEditor(s, as, snap.isNew, snap.selectedID, snap.formErr, snap.saving, snap.confirmDelete, snap.runningIDs, snap.busyIDs, 0, snap.includeArchived, snap.runsLoading, snap.runsErr, snap.runs, snap.runRead, snap.runArchived, snap.openRunID)
			})
		})
	})
	discardOpenSig := ui.NewSignal(initial.discardOpen)
	ui.Watch(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		d := as.confirmDiscard
		automationMu.Unlock()
		return d
	}, func(d, _ bool) {
		if discardOpenSig.Peek() != d {
			discardOpenSig.Set(d)
		}
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:             "automation-discard-confirm",
		Open:            discardOpenSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("swmAutoDiscardTitle"),
		ConfirmLabel:    locale.T("swmDiscard"),
		CancelLabel:     locale.T("swmContinueEditing"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			automationMu.Lock()
			as.confirmDiscard = false
			as.draftBaseline = as.draft()
			as.closeEditor()
			next := as.pendingLeave
			as.pendingLeave = nil
			automationMu.Unlock()
			s.invalidateKanban()
			if next != nil {
				next()
			}
		},
		OnCancel: func() {
			automationMu.Lock()
			as.confirmDiscard = false
			as.pendingLeave = nil
			automationMu.Unlock()
			s.invalidateKanban()
		},
	})
	deleteOpenSig := ui.NewSignal(initial.confirmDelete && initial.selected.ID != "")
	ui.Watch(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		cd := as.confirmDelete && as.selectedID != ""
		automationMu.Unlock()
		return cd
	}, func(cd, _ bool) {
		if deleteOpenSig.Peek() != cd {
			deleteOpenSig.Set(cd)
		}
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          "automation-delete-confirm",
		Open:         deleteOpenSig,
		Tone:         ConfirmDanger,
		Title:        locale.T("swmAutoDeleteTitle"),
		Body:         locale.T("swmActionIrreversible"),
		ConfirmLabel: locale.T("commonDelete"),
		CancelLabel:  locale.T("commonCancel"),
		OnConfirm: func() {
			automationMu.Lock()
			as.confirmDelete = false
			targetID := as.selectedID
			automationMu.Unlock()
			s.deleteAutomation(targetID)
			s.invalidateKanban()
		},
		OnCancel: func() {
			automationMu.Lock()
			as.confirmDelete = false
			automationMu.Unlock()
			s.invalidateKanban()
		},
	})
}
