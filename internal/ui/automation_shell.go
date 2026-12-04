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

type automationWorkspaceProps struct {
	ScopeID     string
	SearchText  string
	ClearSearch func()
}

func renderAutomationSidebarSection(s *chatState) {
	if s == nil {
		return
	}
	as := getAutomationState(s)
	sidebarRow := func(key, label, a11yLabel string, active func() bool, onSelect func()) {
		row := ui.Row().Key(key).Style(func() ui.Style {
			st := ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Radius: RowCornerRadius, Padding: style.Pad(0, Space3), Align: style.Center}
			if active() {
				st.Background = ThemeSelected()
			} else {
				st.Hover = &ui.Style{Background: ThemeHover()}
			}
			return st
		}).Focusable().Label(a11yLabel).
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
		row.Children(func() { ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()}) })
	}
	ui.Column().Key("automation-sidebar-section").Style(ui.Style{Width: style.Fill}).Children(func() {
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
		ui.Column().Key("automation-sidebar-origin").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, 0, Space2, 0)}).Children(func() {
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
	case as.moreOpen:
		as.moreOpen = false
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

func renderAutomationScopedBody(s *chatState, p automationWorkspaceProps) {
	c := ui.Current()
	if s == nil {
		return
	}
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
	automationMu.Lock()
	autos := slices.Clone(as.autos)
	unread := maps.Clone(as.unread)
	filter := as.filter
	originFilter := as.originFilter
	unreadOnly := as.unreadOnly
	selectedID := as.selectedID
	runningIDs := maps.Clone(as.runningIDs)
	busyIDs := maps.Clone(as.busyIDs)
	schedulerStatus := as.schedulerStatus
	loading := as.loading
	errMsg := as.err
	narrowDetail := as.narrowDetail
	confirmDelete := as.confirmDelete
	editorOpen := as.editorOpen
	detailTab := as.detailTab
	runs := slices.Clone(as.runs)
	runRead := maps.Clone(as.runRead)
	runArchived := maps.Clone(as.runArchived)
	includeArchived := as.includeArchived
	runsLoading := as.runsLoading
	runsErr := as.runsErr
	openRunID := as.openRunID
	isNew := as.isNew
	formErr := as.formErr
	saving := as.saving
	discardOpen := as.confirmDiscard
	automationMu.Unlock()
	if runningIDs == nil {
		runningIDs = make(map[string]bool)
	}
	if busyIDs == nil {
		busyIDs = make(map[string]bool)
	}
	visible := filterAutomationStatusWithOrigin(autos, p.SearchText, filter, originFilter, unreadOnly, unread)
	var selected Automation
	for _, a := range visible {
		if a.ID == selectedID {
			selected = a
			break
		}
	}
	winSize := c.Size()
	root := ui.Column().Key("automation-workspace-root").Style(ui.Style{Width: style.Fill, Height: style.Fill, Background: ThemeSurface()})
	type automationLayout struct {
		availWidth float32
		narrow     bool
	}
	layoutMemo := ui.NewMemo(func() automationLayout {
		sz := winSize.Get()
		width := sz.Width
		availWidth := root.LayoutBounds().W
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
		ui.Column().Key("automation-list-col").Style(ui.Style{Width: style.Fill, Height: style.Fill}).Children(func() {
			s.mu.Lock()
			projects := slices.Clone(s.projects)
			s.mu.Unlock()
			names := make(map[string]string, len(projects))
			for _, project := range projects {
				names[project.ID] = project.Name
			}
			renderAutomationList(automationListProps{Visible: visible, SelectedID: selectedID, Unread: unread, RunningIDs: runningIDs, ScopeID: p.ScopeID, ProjectNames: names, Scroll: ensureScrollState(&as.listScroll), KeyboardFocusID: &as.keyboardFocusID, EditorOpen: editorOpen, Now: time.Now(), OnSelect: func(a Automation) { as.selectAutomation(a, s) }, OnEdit: func(a Automation) {
				automationMu.Lock()
				as.fillAutomation(a)
				as.editorOpen = true
				automationMu.Unlock()
				s.invalidateKanban()
			}})
		})
	}
	renderDetail := func() {
		ui.Column().Key("automation-detail-col").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0)}).Children(func() {
			if selected.ID == "" {
				ui.Column().Key("automation-select-prompt-wrap").Label("automation-select-prompt").Style(ui.Style{Grow: 1, Width: style.Fill, Align: style.Center, Justify: style.Center, Padding: style.Pad(Space5)}).Children(func() {
					renderTaskDetailDrawerEmpty("automation-select-prompt", locale.T("swmAutoNoneSelected"))
				})
				return
			}
			var leading func()
			var onClose func()
			if layoutMemo.Peek().narrow {
				leading = func() {
					Button(ButtonOpts{Text: locale.T("swmAutoBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: closeNarrow})
				}
				onClose = closeNarrow
			}
			statusText, statusKind := automationLocalizedCardStatus(selected, runningIDs[selected.ID])
			var statusColor style.Color
			if statusText != "" {
				statusColor = automationCardStatusColor(statusKind)
			}
			projectName := ""
			if p.ScopeID == "" {
				projectName = projectNameFor(s, selected.ProjectID)
			}
			enabledSig := ui.NewSignal(selected.Enabled)
			selCopy := selected
			watchChange(enabledSig.Get, func(v, _ bool) {
				s.setAutomationEnabled(selCopy, v)
			})
			moreOpenSig := ui.NewSignal(as.moreOpen)
			ui.Watch(moreOpenSig.Get, func(v, _ bool) {
				automationMu.Lock()
				as.moreOpen = v
				automationMu.Unlock()
			})
			renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
				Key:           "automation-selected-header",
				Leading:       leading,
				OriginSteward: isStewardAutomationOrigin(selected.Origin),
				StatusLabel:   statusText,
				StatusColor:   statusColor,
				Title:         selected.Name,
				ProjectName:   projectName,
				ExtraActions: func() {
					ui.Switch(enabledSig, locale.T("swmAutoEnableA11y")).Key("automation-detail-toggle").Disabled(func() bool { return busyIDs[selCopy.ID] })
					Button(ButtonOpts{Text: locale.T("swmAutoRunNow"), Label: locale.T("swmAutoRunNow"), Disabled: func() bool { return runningIDs[selCopy.ID] || busyIDs[selCopy.ID] }, Variant: ButtonSecondary, Size: ControlSM, OnClick: func() { s.requestAutomationRun(selCopy.ID) }})
					more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoMoreA11y"), Variant: ButtonGhost, OnClick: func() {
						automationMu.Lock()
						as.moreOpen = true
						automationMu.Unlock()
						moreOpenSig.Set(true)
					}})
					appPopover(more, moreOpenSig, nil, func() {
						popoverCard(ui.Column().Key("automation-more-menu")).Style(ui.Style{Padding: style.Pad(Space2, Space2)}).Children(func() {
							Button(ButtonOpts{Text: locale.T("commonCopy"), Label: locale.T("swmAutoCopyA11y"), Variant: ButtonGhost, OnClick: func() {
								automationMu.Lock()
								as.moreOpen = false
								automationMu.Unlock()
								moreOpenSig.Set(false)
								s.duplicateAutomation(selCopy)
							}})
							Button(ButtonOpts{Text: locale.T("commonDelete"), Variant: ButtonDanger, OnClick: func() {
								automationMu.Lock()
								as.moreOpen = false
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
				OnClose:      onClose,
			})
			ui.Column().Key("automation-detail-body").Style(ui.Style{Grow: 1, Width: style.Fill, MinHeight: style.Px(0), Padding: style.Pad(0, Space5, Space5, Space5), Gap: Space3}).Children(func() {
				ui.Text(automationScheduleText(selected.Schedule)).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				detailTabSig := ui.NewSignal(detailTab)
				Segmented("automation-detail-tabs", detailTabSig, []Segment{{Label: locale.T("swmAutoTabRuns")}, {Label: locale.T("swmAutoTabConfig")}}, func(i int) {
					automationMu.Lock()
					as.detailTab = i
					automationMu.Unlock()
					s.invalidateKanban()
				})
				if detailTab == 0 {
					unreadCount := 0
					for _, r := range runs {
						if automationRunUnread(runRead, r.ID) {
							unreadCount++
						}
					}
					scroll := ui.ScrollView().Key("automation-history-scroll").Style(ui.Style{Grow: 1, Width: style.Fill})
					if openRunID == "" {
						scroll.TrackScroll(ensureScrollState(&as.historyScroll))
					}
					scroll.Children(func() {
						renderAutomationRunHistory(s, as, false, selected.ID, unreadCount, includeArchived, runsLoading, runsErr, runs, runRead, runArchived, openRunID)
					})
				} else {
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
				}
			})
		})
	}
	root.Children(func() {
		if hint := automationSchedulerHint(schedulerStatus); hint != "" {
			ui.Text(hint).Key("automation-scheduler-hint").Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeWarning()})
		}
		if loading && len(autos) == 0 {
			ui.Column().Key("automation-loading-box").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center}).Children(func() { LoadingIndicator(nil, locale.T("swmAutoLoading"), IconMD) })
			return
		}
		if errMsg != "" && len(autos) == 0 {
			ui.Column().Key("automation-error-box").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space2}).Children(func() {
				ui.Text(errMsg).Style(ui.Style{TextColor: ThemeDanger()})
				Button(ButtonOpts{Text: locale.T("commonRetry"), OnClick: func() { s.loadAutomations(p.ScopeID) }, Variant: ButtonSecondary})
			})
			return
		}
		if errMsg != "" {
			ui.Text(locale.T("swmRefreshFailed", "err", errMsg)).Style(ui.Style{TextColor: ThemeDanger()})
		}
		if len(visible) == 0 {
			filtered := strings.TrimSpace(p.SearchText) != "" || filter != 0 || originFilter != "" || unreadOnly
			if filtered {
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
				}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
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
						chooseOpenSig := ui.NewSignal(as.chooseProjectOpen)
						ui.Watch(chooseOpenSig.Get, func(v, _ bool) {
							as.chooseProjectOpen = v
							if !v {
								as.pendingProjectChoice = nil
							}
						})
						button := Button(ButtonOpts{Text: locale.T("swmAutoNew"), Disabled: func() bool { kanbanStateSignal(s).Get(); return !automationCanCreate(s) }, Variant: ButtonPrimary, OnClick: func() {
							requestNewAutomation(s, p.ScopeID, func(onChosen func(string)) {
								as.pendingProjectChoice = onChosen
								as.chooseProjectOpen = true
								chooseOpenSig.Set(true)
								as.projectListState().reset()
							})
						}})
						background := ThemeSurfacePopover()
						native := isAppFlyoutServices(c)
						appFlyoutPopover("automation-choose-project", button, chooseOpenSig, nil, appFlyoutProps{Width: 320, Background: &background}, func() {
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
							card.Style(ui.Style{Width: style.Px(320), Padding: style.Pad(Space2), Gap: Space1}).
								Children(func() {
									searchList(searchListProps{
										Key:         "automation-choose-project",
										Label:       locale.T("swmSearchProjects"),
										Placeholder: locale.T("swmSelectProjectPlaceholder"),
										Empty:       locale.T("swmNoMatchingProjects"),
										Items:       items,
										State:       as.projectListState(),
										OnSelect: func(id string) {
											choose := as.pendingProjectChoice
											as.pendingProjectChoice = nil
											as.chooseProjectOpen = false
											chooseOpenSig.Set(false)
											s.invalidateKanban()
											if choose != nil {
												choose(id)
											}
										},
										OnDismiss: func() {
											as.chooseProjectOpen = false
											as.pendingProjectChoice = nil
											chooseOpenSig.Set(false)
											s.invalidateKanban()
										},
									})
								})
						})
					},
				}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
			}
			return
		}
		ui.Dynamic(func() {
			l := layoutMemo.Get()
			if !l.narrow {
				automationMu.Lock()
				preferredWidth := as.detailWidth
				automationMu.Unlock()
				renderTaskDetailDrawerSplit(taskDetailDrawerSplitOpts{
					AvailableWidth: l.availWidth,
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
				ui.Row().Key("automation-main-row").Style(ui.Style{Width: style.Fill, Height: style.Fill}).Children(renderList)
			}
		})
	})
	ui.Show(func() bool {
		return layoutMemo.Get().narrow && narrowDetail && selected.ID != ""
	}, func() {
		renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
			SheetKey: "automation-detail-sheet",
			OnClose: func() {
				automationMu.Lock()
				blocked := as.editorOpen || as.confirmDelete || as.confirmRun || as.confirmDiscard || as.chooseProjectOpen || as.moreOpen || as.openRunID != ""
				automationMu.Unlock()
				if !blocked {
					closeNarrow()
				}
			},
			Content: renderDetail,
		})
	})
	if editorOpen {
		editorOpenSig := ui.NewSignal(true)
		ui.Watch(editorOpenSig.Get, func(v, prev bool) {
			if !v && prev {
				automationMu.Lock()
				if as.dirty() {
					as.confirmDiscard = true
				} else {
					as.closeEditor()
				}
				automationMu.Unlock()
				s.invalidateKanban()
			}
		})
		modalDragModal("automation-editor-modal", editorOpenSig, func() {
			ui.Column().Key("automation-editor-card").Style(func() ui.Style {
				sz := winSize.Get()
				return ui.Style{MaxWidth: style.Px(min(automationEditorMaxWidth, max(0, sz.Width-modalDragPanelInset))), MaxHeight: style.Px(max(0, sz.Height-modalDragPanelInset)), Background: ThemeSurface(), Radius: RadiusLG, Padding: style.Pad(Space5, Space5), Gap: Space4}
			}).Children(func() {
				renderAutomationEditor(s, as, isNew, selectedID, formErr, saving, confirmDelete, runningIDs, busyIDs, 0, includeArchived, runsLoading, runsErr, runs, runRead, runArchived, openRunID)
			})
		})
	}
	discardOpenSig := ui.NewSignal(discardOpen)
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
	deleteOpenSig := ui.NewSignal(confirmDelete && selected.ID != "")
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
			automationMu.Unlock()
			s.deleteAutomation(selected.ID)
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
