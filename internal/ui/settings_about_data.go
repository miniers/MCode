package mcodeui

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type appUpdateInstallClient interface {
	InstallUpdate(ctx context.Context, progress func(float64)) error
}

// runAppUpdateInstall 同步安装更新并刷新进度。
func runAppUpdateInstall(st *SettingsState, client appUpdateInstallClient) {
	err := client.InstallUpdate(context.Background(), func(progress float64) {
		globalAboutState.mu.Lock()
		globalAboutState.progress = progress
		globalAboutState.mu.Unlock()
		if st != nil {
			st.publish(settingsDomainPage)
		}
	})
	globalAboutState.mu.Lock()
	globalAboutState.installing = false
	if err != nil {
		globalAboutState.errMsg = err.Error()
	}
	globalAboutState.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainPage)
	}
}

// aboutDataDirTarget 在选取目录后计算实际迁移目标：目录已有内容时追加 MCode 子目录。
func aboutDataDirTarget(path string) string {
	path = strings.TrimSpace(path)
	entries, err := os.ReadDir(path)
	if err == nil && len(entries) > 0 {
		return filepath.Join(path, "MCode")
	}
	return path
}

// startAppUpdateInstall 在后台安装更新。
func startAppUpdateInstall(st *SettingsState, client appUpdateInstallClient) {
	globalAboutState.mu.Lock()
	if globalAboutState.installing {
		globalAboutState.mu.Unlock()
		return
	}
	globalAboutState.installing = true
	globalAboutState.progress = 0
	globalAboutState.errMsg = ""
	globalAboutState.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainPage)
	}
	go runAppUpdateInstall(st, client)
}

type appUpdateBusyCounts struct {
	sessions  int
	approvals int
	bees      int
}

func (c appUpdateBusyCounts) any() bool {
	return c.sessions > 0 || c.approvals > 0 || c.bees > 0
}

type appUpdateConfirmState struct {
	open      bool
	counts    appUpdateBusyCounts
	st        *SettingsState
	installer appUpdateInstallClient
}

// countRunningWorkForUpdate 从已有内存状态统计运行中普通会话、待处理审批/提问与运行中 Swarm bee。
// 仅在点击安装更新时调用，不在渲染函数里执行。
func countRunningWorkForUpdate(s *chatState) appUpdateBusyCounts {
	if s == nil {
		return appUpdateBusyCounts{}
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	approvals := slices.Clone(s.approvals)
	threads := slices.Clone(s.threads)
	optimistic := maps.Clone(s.optimisticRunning)
	s.mu.Unlock()

	var counts appUpdateBusyCounts
	approvalThreads := make(map[string]bool)
	for _, a := range approvals {
		counts.approvals++
		tid := a.ThreadID
		if tid == "" {
			tid = selectedID
		}
		if tid != "" {
			approvalThreads[tid] = true
		}
	}

	embeddedMu.Lock()
	var embeddedKeys []embeddedBeeKey
	var embeddedStates []*chatState
	for key, entry := range embeddedBees {
		if key.parent == s && entry != nil && entry.state != nil {
			embeddedKeys = append(embeddedKeys, key)
			embeddedStates = append(embeddedStates, entry.state)
		}
	}
	embeddedMu.Unlock()
	for i, key := range embeddedKeys {
		child := embeddedStates[i]
		child.mu.Lock()
		n := len(child.approvals)
		child.mu.Unlock()
		if n > 0 && !approvalThreads[key.threadID] {
			counts.approvals += n
			if key.threadID != "" {
				approvalThreads[key.threadID] = true
			}
		}
	}

	view := swarmStateViewFor(s)
	countedSessions := make(map[string]bool)
	countedBees := make(map[string]bool)
	for _, th := range threads {
		if th.HasPendingRequest && (th.ID == "" || !approvalThreads[th.ID]) {
			counts.approvals++
			if th.ID != "" {
				approvalThreads[th.ID] = true
			}
		}
		if th.IsHelper {
			if resolveBeeStatusFromView(view, th.ParentThreadID, th) == swarmStatusRunning {
				if th.ID == "" || !countedBees[th.ID] {
					counts.bees++
					if th.ID != "" {
						countedBees[th.ID] = true
					}
				}
			}
			continue
		}
		if th.IsRunning || optimistic[th.ID] {
			if th.ID == "" || !countedSessions[th.ID] {
				counts.sessions++
				if th.ID != "" {
					countedSessions[th.ID] = true
				}
			}
		}
	}

	if view != nil {
		for _, id := range view.runningIDs {
			if !countedBees[id] && view.statusByThread[id] == swarmStatusRunning {
				counts.bees++
				countedBees[id] = true
			}
		}
	}
	return counts
}

func appUpdateConfirmBody(counts appUpdateBusyCounts) string {
	parts := make([]string, 0, 3)
	if counts.sessions > 0 {
		parts = append(parts, locale.T("setExtUpdateConfirmSessions", "count", counts.sessions))
	}
	if counts.approvals > 0 {
		parts = append(parts, locale.T("setExtUpdateConfirmApprovals", "count", counts.approvals))
	}
	if counts.bees > 0 {
		parts = append(parts, locale.T("setExtUpdateConfirmBees", "count", counts.bees))
	}
	return locale.T("setExtUpdateConfirmBody", "items", strings.Join(parts, locale.T("setExtUpdateConfirmSep")))
}

func requestAppUpdateInstallFromAbout(st *SettingsState, installer appUpdateInstallClient) {
	if installer == nil {
		return
	}
	var chat *chatState
	if st != nil {
		st.mu.Lock()
		chat = st.chat
		st.mu.Unlock()
	}
	counts := countRunningWorkForUpdate(chat)
	if !counts.any() {
		startAppUpdateInstall(st, installer)
		return
	}
	globalAboutState.mu.Lock()
	globalAboutState.updateConfirm = appUpdateConfirmState{
		open:      true,
		counts:    counts,
		st:        st,
		installer: installer,
	}
	globalAboutState.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainPage)
	}
}

func requestAppUpdateInstallFromPopover(s *chatState, st *SettingsState, installer appUpdateInstallClient) {
	if installer == nil {
		return
	}
	counts := countRunningWorkForUpdate(s)
	if !counts.any() || s == nil {
		startAppUpdateInstall(st, installer)
		return
	}
	fs := getSidebarFooterState(s)
	sidebarFooterMu.Lock()
	fs.updateConfirm = appUpdateConfirmState{
		open:      true,
		counts:    counts,
		st:        st,
		installer: installer,
	}
	sidebarFooterMu.Unlock()
	fs.updateOpen.Set(false)
	s.invalidate()
	if st != nil {
		st.publish(settingsDomainPage)
	}
}

func renderAppUpdateConfirmDialog(key string, openSig *ui.Signal[bool], state appUpdateConfirmState, onClear, onConfirm func()) {
	body := appUpdateConfirmBody(state.counts)
	RenderConfirmDialog(ConfirmDialog{
		Key:             key,
		Open:            openSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("setExtUpdateConfirmTitle"),
		Body:            body,
		ConfirmLabel:    locale.T("setExtUpdateConfirmBtn"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		OnConfirm:       onConfirm,
		OnCancel:        onClear,
	})
}

func renderAboutUpdateConfirmDialog(st *SettingsState) {
	c := ui.Current()
	readConfirm := func() appUpdateConfirmState {
		if st != nil {
			st.bindUI(c)
			st.domainSignal(settingsDomainPage).Get()
		}
		globalAboutState.mu.Lock()
		confirm := globalAboutState.updateConfirm
		globalAboutState.mu.Unlock()
		return confirm
	}
	ui.Show(func() bool {
		return readConfirm().open
	}, func() {
		confirm := ui.Untrack(readConfirm)
		openSig := ui.NewSignal(true)
		clear := func() {
			openSig.Set(false)
			globalAboutState.mu.Lock()
			globalAboutState.updateConfirm = appUpdateConfirmState{}
			globalAboutState.mu.Unlock()
			if st != nil {
				st.publish(settingsDomainPage)
			}
		}
		renderAppUpdateConfirmDialog("about-update-confirm", openSig, confirm, clear, func() {
			targetSt := confirm.st
			if targetSt == nil {
				targetSt = st
			}
			targetInstaller := confirm.installer
			clear()
			if targetInstaller != nil {
				startAppUpdateInstall(targetSt, targetInstaller)
			}
		})
	}, func() {
		modalDragReset("about-update-confirm")
	})
}

func renderSidebarUpdateConfirmModal(s *chatState) {
	if s == nil {
		return
	}
	c := ui.Current()
	readConfirm := func() appUpdateConfirmState {
		if st := getChatSettings(s); st != nil {
			st.bindUI(c)
			st.domainSignal(settingsDomainPage).Get()
		}
		sidebarFooterMu.Lock()
		fs := sidebarFooterStates[s]
		var confirm appUpdateConfirmState
		if fs != nil {
			confirm = fs.updateConfirm
		}
		sidebarFooterMu.Unlock()
		return confirm
	}
	ui.Show(func() bool {
		return readConfirm().open
	}, func() {
		confirm := ui.Untrack(readConfirm)
		openSig := ui.NewSignal(true)
		clear := func() {
			openSig.Set(false)
			sidebarFooterMu.Lock()
			if fs := sidebarFooterStates[s]; fs != nil {
				fs.updateConfirm = appUpdateConfirmState{}
			}
			sidebarFooterMu.Unlock()
			if st := getChatSettings(s); st != nil {
				st.publish(settingsDomainPage)
			} else {
				s.invalidate()
			}
		}
		renderAppUpdateConfirmDialog("sidebar-update-confirm", openSig, confirm, clear, func() {
			targetSt := confirm.st
			targetInstaller := confirm.installer
			clear()
			if targetInstaller != nil {
				startAppUpdateInstall(targetSt, targetInstaller)
			}
		})
	}, func() {
		modalDragReset("sidebar-update-confirm")
	})
}
