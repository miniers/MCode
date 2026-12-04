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
	sidebarRow := func(key, label, a11yLabel string, active bool, onSelect func()) {
		row := ui.Row().Key(key).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Radius: RowCornerRadius, Padding: style.Pad(0, Space3), Align: style.Center}).Focusable().Label(a11yLabel)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if active {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			row.Background(ThemeSelected())
		} else if row.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			row.Background(ThemeHover())
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
		if row.Clicked() || (row.Focused() && row.Shortcut(0, ui.KeyEnter)) {
			onSelect()
			s.invalidate()
		}
		row.Children(func() { ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()}) })
	}
	ui.Column().Key("automation-sidebar-section").Style(ui.Style{Width: style.Fill}).Children(func() {
		automationMu.Lock()
		filter := as.filter
		originFilter := as.originFilter
		value := as.unreadOnly
		automationMu.Unlock()
		for i, item := range []struct{ keySuffix, label string }{
			{"全部", locale.T("swmAll")},
			{"失败", locale.T("swmAutoRunStatusFailed")},
			{"已暂停", locale.T("swmAutoStatusPaused")},
		} {
			i := i
			sidebarRow("automation-sidebar-"+item.keySuffix, item.label, item.label, filter == i, func() {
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
				sidebarRow(opt.key, opt.label, opt.key, originFilter == opt.value, func() {
					automationMu.Lock()
					as.originFilter = opt.value
					automationMu.Unlock()
				})
			}
		})
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Switch(&value).Key("automation-unread-filter").Label(locale.T("swmAutoUnread")).Changed() {
			automationMu.Lock()
			as.unreadOnly = value
			automationMu.Unlock()
			s.invalidate()
		}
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
		s.invalidate()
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
	s.invalidate()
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
	s.invalidate()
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
	width, height := c.Size()
	root := ui.Column().Key("automation-workspace-root").Style(ui.Style{Width: style.Fill, Height: style.Fill, Background: ThemeSurface()})
	availWidth := root.Bounds().W
	if availWidth <= 0 {
		availWidth = width
		if s.tasksWindowView != "" && availWidth > TasksSidebarWidth {
			availWidth -= TasksSidebarWidth
		}
	}
	narrow := width < automationNarrowWidth || availWidth < KanbanBoardPaneMinWidth+sidePaneHandleWidth+KanbanDetailMinWidth
	ui.Shortcut(0, ui.KeyEscape, func() {
		handleAutomationEscape(s)
	})
	closeNarrow := func() {
		automationMu.Lock()
		as.narrowDetail = false
		automationMu.Unlock()
		s.invalidate()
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
			renderAutomationList(automationListProps{Visible: visible, SelectedID: selectedID, Unread: unread, RunningIDs: runningIDs, ScopeID: p.ScopeID, ProjectNames: names, Scroll: &as.listScroll, KeyboardFocusID: &as.keyboardFocusID, EditorOpen: editorOpen, Now: time.Now(), OnSelect: func(a Automation) { as.selectAutomation(a, s) }, OnEdit: func(a Automation) {
				automationMu.Lock()
				as.fillAutomation(a)
				as.editorOpen = true
				automationMu.Unlock()
				s.invalidate()
			}})
		})
	}
	renderDetail := func() {
		// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
		ui.Column().Key("automation-detail-col").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0)}).Children(func() {
			if selected.ID == "" {
				ui.Column().Key("automation-select-prompt-wrap").Label("automation-select-prompt").Style(ui.Style{Grow: 1, Width: style.Fill, Align: style.Center, Justify: style.Center, Padding: style.Pad(Space5)}).Children(func() {
					renderTaskDetailDrawerEmpty("automation-select-prompt", locale.T("swmAutoNoneSelected"))
				})
				return
			}
			var leading func()
			var onClose func()
			if narrow {
				leading = func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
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
			renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
				Key:           "automation-selected-header",
				Leading:       leading,
				OriginSteward: isStewardAutomationOrigin(selected.Origin),
				StatusLabel:   statusText,
				StatusColor:   statusColor,
				Title:         selected.Name,
				ProjectName:   projectName,
				ExtraActions: func() {
					enabled := selected.Enabled
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep enabled in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
					if ui.Switch(&enabled).Key("automation-detail-toggle").Label(locale.T("swmAutoEnableA11y")).Disabled(busyIDs[selected.ID]).Changed() {
						s.setAutomationEnabled(selected, enabled)
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("swmAutoRunNow"), Label: locale.T("swmAutoRunNow"), Disabled: runningIDs[selected.ID] || busyIDs[selected.ID], Variant: ButtonSecondary, Size: ControlSM, OnClick: func() { s.requestAutomationRun(selected.ID) }})
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmAutoMoreA11y"), Variant: ButtonGhost, OnClick: func() { as.moreOpen = true }})
					appPopover(more, &as.moreOpen, nil, func() {
						popoverCard(ui.Column().Key("automation-more-menu")).Style(ui.Style{Padding: style.Pad(Space2, Space2)}).Children(func() {
							// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
							Button(ButtonOpts{Text: locale.T("commonCopy"), Label: locale.T("swmAutoCopyA11y"), Variant: ButtonGhost, OnClick: func() { as.moreOpen = false; s.duplicateAutomation(selected) }})
							// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
							Button(ButtonOpts{Text: locale.T("commonDelete"), Variant: ButtonDanger, OnClick: func() {
								as.moreOpen = false
								automationMu.Lock()
								as.confirmDelete = true
								automationMu.Unlock()
								s.invalidate()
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
				detailTabVal := detailTab
				Segmented("automation-detail-tabs", &detailTabVal, []Segment{{Label: locale.T("swmAutoTabRuns")}, {Label: locale.T("swmAutoTabConfig")}}, func(i int) {
					automationMu.Lock()
					as.detailTab = i
					automationMu.Unlock()
					s.invalidate()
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
						scroll.TrackScroll(&as.historyScroll)
					}
					scroll.Children(func() {
						renderAutomationRunHistory(s, as, false, selected.ID, unreadCount, includeArchived, runsLoading, runsErr, runs, runRead, runArchived, openRunID)
					})
				} else {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: locale.T("commonEdit"), Variant: ButtonSecondary, OnClick: func() {
						automationMu.Lock()
						if !as.dirty() {
							as.fillAutomation(selected)
						}
						as.editorOpen = true
						automationMu.Unlock()
						s.invalidate()
					}})
					view := selected
					view.Provider = s.providerDisplayName(selected.Provider)
					renderAutomationConfig(view)
				}
			})
		})
	}
	root.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hint := automationSchedulerHint(schedulerStatus); hint != "" {
			ui.Text(hint).Key("automation-scheduler-hint").Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeWarning()})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if loading && len(autos) == 0 {
			ui.Column().Key("automation-loading-box").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center}).Children(func() { LoadingIndicator(nil, locale.T("swmAutoLoading"), IconMD) })
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if errMsg != "" && len(autos) == 0 {
			ui.Column().Key("automation-error-box").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space2}).Children(func() {
				ui.Text(errMsg).Style(ui.Style{TextColor: ThemeDanger()})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{Text: locale.T("commonRetry"), OnClick: func() { s.loadAutomations(p.ScopeID) }, Variant: ButtonSecondary})
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if errMsg != "" {
			ui.Text(locale.T("swmRefreshFailed", "err", errMsg)).Style(ui.Style{TextColor: ThemeDanger()})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(visible) == 0 {
			filtered := strings.TrimSpace(p.SearchText) != "" || filter != 0 || originFilter != "" || unreadOnly
			if filtered {
				EmptyState(EmptyStateProps{
					Key:   "automation-empty-full",
					Icon:  IconSearch(),
					Title: locale.T("swmNoMatches"),
					Action: func() {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{Text: locale.T("swmClearFilters"), Variant: ButtonSecondary, OnClick: func() {
							automationMu.Lock()
							as.filter = 0
							as.originFilter = ""
							as.unreadOnly = false
							automationMu.Unlock()
							if p.ClearSearch != nil {
								p.ClearSearch()
							}
							s.invalidate()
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
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						button := Button(ButtonOpts{Text: locale.T("swmAutoNew"), Disabled: !automationCanCreate(s), Variant: ButtonPrimary, OnClick: func() {
							requestNewAutomation(s, p.ScopeID, func(onChosen func(string)) {
								as.pendingProjectChoice = onChosen
								as.chooseProjectOpen = true
								as.projectListState().reset()
							})
						}})
						background := ThemeSurfacePopover()
						// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
						native := flyoutHostWindow(c.Services()) != nil
						host := c.Services()
						appFlyoutPopover("automation-choose-project", button, &as.chooseProjectOpen, nil, appFlyoutProps{Width: 320, Background: &background}, func() {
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
							// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							card.
								Width(320).
								Padding(Space2).
								Gap(Space1).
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
											closeAppFlyoutPopover(host, "automation-choose-project")
											host.Invalidate()
											if choose != nil {
												choose(id)
											}
										},
										OnDismiss: func() {
											as.chooseProjectOpen = false
											as.pendingProjectChoice = nil
											closeAppFlyoutPopover(host, "automation-choose-project")
											host.Invalidate()
										},
										Invalidate: host.Invalidate,
									})
								})
						})
					},
				}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
			}
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !narrow {
			automationMu.Lock()
			preferredWidth := as.detailWidth
			automationMu.Unlock()
			renderTaskDetailDrawerSplit(taskDetailDrawerSplitOpts{
				AvailableWidth: availWidth,
				PreferredWidth: preferredWidth,
				SplitKey:       "automation-main-row",
				BoardKey:       "automation-split-list",
				HandleKey:      "automation-split-handle",
				PaneKey:        "automation-split-detail",
				OnWidthChange: func(w float32) {
					automationMu.Lock()
					as.detailWidth = w
					automationMu.Unlock()
					s.invalidate()
				},
				OnWidthCommit: func(w float32) {
					automationMu.Lock()
					as.detailWidth = w
					automationMu.Unlock()
					s.invalidate()
				},
				Board:  func(float32) { renderList() },
				Detail: renderDetail,
			})
		} else {
			ui.Row().Key("automation-main-row").Style(ui.Style{Width: style.Fill, Height: style.Fill}).Children(renderList)
		}
	})
	if narrow && narrowDetail && selected.ID != "" {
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
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if editorOpen {
		open := true
		modalDragModal("automation-editor-modal", &open, func() {
			ui.Column().Key("automation-editor-card").Style(ui.Style{MaxWidth: style.Px(min(automationEditorMaxWidth, max(0, width-modalDragPanelInset))), MaxHeight: style.Px(max(0, height-modalDragPanelInset)), Background: ThemeSurface(), Radius: RadiusLG, Padding: style.Pad(Space5, Space5), Gap: Space4}).Children(func() {
				renderAutomationEditor(s, as, isNew, selectedID, formErr, saving, confirmDelete, runningIDs, busyIDs, 0, includeArchived, runsLoading, runsErr, runs, runRead, runArchived, openRunID)
			})
		})
		if !open {
			automationMu.Lock()
			if as.dirty() {
				as.confirmDiscard = true
			} else {
				as.closeEditor()
			}
			automationMu.Unlock()
			s.invalidate()
		}
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             "automation-discard-confirm",
		Open:            discardOpen,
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
			s.invalidate()
			if next != nil {
				next()
			}
		},
		OnCancel: func() {
			automationMu.Lock()
			as.confirmDiscard = false
			as.pendingLeave = nil
			automationMu.Unlock()
			s.invalidate()
		},
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          "automation-delete-confirm",
		Open:         confirmDelete && selected.ID != "",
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
			s.invalidate()
		},
		OnCancel: func() {
			automationMu.Lock()
			as.confirmDelete = false
			automationMu.Unlock()
			s.invalidate()
		},
	})
}
