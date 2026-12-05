package mcodeui

import (
	"context"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func buildTasksRoot(client Client, opts ...Option) (*chatState, func()) {
	s := newChatState(client)
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, tasksRootView(s)
}

func tasksRootView(s *chatState) func() {
	ks := getKanbanState(s)
	ks.persistTasksDetailWidth = true
	ks.detailWidth = loadTasksDetailWidth()
	return func() {
		c := ui.Current()
		applyAppTheme()
		s.bindUIContext(c)
		if s.tasksWindowView != "" && !kanbanModalOpen(s) {
			s.openWorkspace("tasks")
		}
		if s.client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
				projects, err := s.client.Projects(ctx)
				cancel()
				s.updateWorkspace(func() {
					if err != nil {
						s.setToast(locale.T("sideTasksGetProjectsFailed", "err", err.Error()))
						return
					}
					s.mu.Lock()
					if !s.closed {
						s.projects = projects
					}
					s.mu.Unlock()
					s.publishCatalog()
				})
			}()
			go func() {
				if providers, ok := s.reloadProviderCatalog(); ok {
					s.initNewThreadProvider(providers)
					s.invalidateKanban()
				}
			}()
			if _, ok := s.attentionClient(); ok {
				s.refreshAttentionInbox()
				s.ensureAttentionWatch()
			}
			if _, ok := s.client.(stewardDecisionListClient); ok {
				refreshStewardOpenDecisions(s)
			}
			kanbanMu.Lock()
			scopeID := ks.scopeID
			kanbanMu.Unlock()
			as := getAutomationState(s)
			automationMu.Lock()
			needAuto := as != nil && !as.initialized && !as.loading
			if needAuto {
				as.projectID = scopeID
			}
			automationMu.Unlock()
			if needAuto {
				s.startAutomationWatch(scopeID)
				s.loadAutomations(scopeID)
			}
		}
		type tasksRootSyncKey struct {
			kanban uint64
			toast  uint64
		}
		ui.Watch(func() tasksRootSyncKey {
			return tasksRootSyncKey{
				kanban: kanbanStateSignal(s).Get(),
				toast:  s.revisionSignal(&s.rootActionsPub).Get(),
			}
		}, func(_, _ tasksRootSyncKey) {
			s.applyWorkspaceUpdates()
			s.mu.Lock()
			msg := s.toastMessage
			s.toastMessage = ""
			s.mu.Unlock()
			if msg != "" {
				c.Toast(msg)
			}
		})
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			kanbanKeyboardSearchFocus(s, true)
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			kanbanMu.Lock()
			automations := ks.destination == "automations"
			hasModal := ks.newMenuOpen || ks.showNewTask || ks.showNewGoal || ks.quickAddOpen
			hasOtherDetail := ks.goalDetailOpen || ks.detailTaskID != "" || ks.planReviewGoalID != "" || ks.outputsGoalID != ""
			hasDecision := ks.detailDecisionID != ""
			kanbanMu.Unlock()
			if automations && handleAutomationEscape(s) {
				// handled by automation escape chain
			} else if !automations && !hasModal && !hasOtherDetail && hasDecision {
				if kanbanKeyboardClearSelection(s) {
					s.invalidateKanban()
				} else {
					kanbanMu.Lock()
					ks.detailDecisionID = ""
					kanbanMu.Unlock()
					s.invalidateKanban()
				}
			} else if consumeKanbanEscape(s) {
				s.invalidateKanban()
			}
		})
		themedRoot(func() {
			ui.Column().Key("root-shell").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				renderTasksShell(s)
				renderKanbanNewTaskSheet(s)
				renderKanbanNewGoalSheet(s)
			})
		})
	}
}
