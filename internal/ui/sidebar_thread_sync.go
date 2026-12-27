package mcodeui

import (
	"slices"
	"strings"
	"time"
)

// startThreadSummaryWatch 订阅所有会话的运行态切换，用于纠正侧栏的运行图标。
func (s *chatState) startThreadSummaryWatch() {
	s.mu.Lock()
	if s.stopSummaryWatch != nil || s.client == nil || s.closed {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	stop := s.client.WatchThreadSummaries(s.applyThreadSummary)

	s.mu.Lock()
	if s.closed {
		if stop != nil {
			stop()
		}
	} else {
		s.stopSummaryWatch = stop
	}
	s.mu.Unlock()
}

// threadListStaleLocked 判断这条推送是否说明侧栏会话列表已过期、需要重新拉取。
// 调用方必须持有 s.mu。返回 projectID 非空表示只需重拉该项目的列表；
// reloadProjects 为 true 表示推送所属项目本地还不认识，只能整表重载。
// 子线程（bee）由 refreshBeeThreads 单独处理，这里一律跳过。
func (s *chatState) threadListStaleLocked(update Thread) (projectID string, reloadProjects bool) {
	if update.IsHelper || update.ParentThreadID != "" || update.ProjectID == "" ||
		s.client == nil || s.closed || !s.initialized {
		return "", false
	}

	// 去重键：列表里没有这个会话时按 ID 去重（标题此时多半还没生成，不能让它反复触发刷新）；
	// 列表里有但标题变了时把新标题也算进去，标题再变才会再刷新一次。
	key := ""
	found := false
	for _, item := range s.threadsByProj[update.ProjectID] {
		if item.ID != update.ID {
			continue
		}
		found = true
		if update.Title != "" && update.Title != item.Title {
			key = update.ID + "\x00" + update.Title
		}
		break
	}
	if !found {
		key = update.ID
	}
	if key == "" {
		return "", false
	}
	if s.summaryRefreshSeen[key] {
		return "", false
	}
	if s.summaryRefreshSeen == nil {
		s.summaryRefreshSeen = make(map[string]bool)
	}
	s.summaryRefreshSeen[key] = true

	for _, p := range s.projects {
		if p.ID == update.ProjectID {
			return update.ProjectID, false
		}
	}
	return "", true
}

// relocateReloadDelay 等一批会话都推送完再重拉，避免先发出的请求带着旧列表后返回。
const relocateReloadDelay = 200 * time.Millisecond

// relocateThreadLocked 把本地列表里的会话挪到新的所属项目；
// 不在列表里或所属项目未变时返回 false。调用方必须持有 s.mu。
func (s *chatState) relocateThreadLocked(id, projectID string) bool {
	if projectID == "" {
		return false
	}
	isThread := func(th Thread) bool { return th.ID == id }
	for pid, list := range s.threadsByProj {
		i := slices.IndexFunc(list, isThread)
		if pid == projectID || i < 0 {
			continue
		}
		moved := list[i]
		moved.ProjectID = projectID
		s.threadsByProj[pid] = slices.Delete(slices.Clone(list), i, i+1)
		if target := s.threadsByProj[projectID]; !slices.ContainsFunc(target, isThread) {
			s.threadsByProj[projectID] = append([]Thread{moved}, target...)
		}
		for j := range s.threads {
			if s.threads[j].ID == id {
				s.threads[j].ProjectID = projectID
			}
		}
		return true
	}
	return false
}

// scheduleRelocateReloadLocked 在一批会话换项目后重拉一次列表；本地还不认识新项目时整表重载。
// 调用方必须持有 s.mu。
func (s *chatState) scheduleRelocateReloadLocked(projectID string) {
	if s.relocateReload != nil {
		s.relocateReload.Stop()
	}
	s.relocateReload = time.AfterFunc(relocateReloadDelay, func() {
		s.mu.Lock()
		if s.closed || s.client == nil {
			s.mu.Unlock()
			return
		}
		unknown := false
		for pid := range s.threadsByProj {
			unknown = unknown || !slices.ContainsFunc(s.projects, func(p Project) bool { return p.ID == pid })
		}
		s.mu.Unlock()
		if unknown {
			s.loadProjects()
		} else {
			s.loadThreads(projectID, false)
		}
	})
}

// applyThreadSummary 用后端推送的会话摘要刷新侧栏里的运行标记。
// 侧栏的 IsRunning 只来自某次会话列表加载的快照，没订阅 Watch 的会话（切走后结束、
// 在 web 端被停止等）收不到结束事件，左侧的动态图标会一直转下去，这里以推送为权威纠正。
// 运行相关字段直接按推送覆盖；标题、时间、休眠等仍以列表加载为准，避免推送乱序覆盖本地修改。
// 列表里没有的会话（例如刚在 web 端新建的）或标题变了的会话，不把推送内容直接写进列表，
// 而是重拉一次列表：这样新会话能立刻出现，标题也能跟上，选中会话不受影响。
func (s *chatState) applyThreadSummary(update Thread) {
	if s == nil || update.ID == "" {
		return
	}
	s.mu.Lock()
	if s.releasedProvisional[update.ID] {
		s.mu.Unlock()
		return
	}
	changed := false
	// wasRunning 记录推送前本地是否“运行中或仍有子线程在跑”：只认真正的“忙 → 空闲”跳变，
	// 否则每次空闲摘要都会把已看过的会话重新点亮完成角标。
	// SwarmBusy 也算忙：主会话回复结束但子任务/子代理还在跑时，这一轮并未结束。
	// 乐观运行中标记也意味着这一轮正在进行：会话列表先刷成空闲时靠它兜底。
	wasRunning := s.optimisticRunning[update.ID]
	prevBusy := s.threadBusySnapshotLocked()
	apply := func(item *Thread) {
		if item.ID != update.ID {
			return
		}
		if item.IsRunning || item.SwarmBusy {
			wasRunning = true
		}
		if item.IsProvisional && !update.IsProvisional {
			item.IsProvisional = false
			changed = true
		}
		if item.IsRunning != update.IsRunning || item.SwarmBusy != update.SwarmBusy || item.BackgroundTasks != update.BackgroundTasks || item.HasPendingRequest != update.HasPendingRequest ||
			(update.LastStatus != "" && item.LastStatus != update.LastStatus) {
			changed = true
		}
		item.IsRunning = update.IsRunning
		item.SwarmBusy = update.SwarmBusy
		item.BackgroundTasks = update.BackgroundTasks
		item.HasPendingRequest = update.HasPendingRequest
		if update.LastStatus != "" {
			item.LastStatus = update.LastStatus
		}
		// Agent 会话 ID 以推送为准（切换 provider、轮转或迁 worktree 后可能清空为空串），
		// provider 只在非空时更新；右键菜单的 Resume 命令依赖两者。
		if item.SessionID != update.SessionID {
			item.SessionID = update.SessionID
			changed = true
		}
		if update.Provider != "" && item.Provider != update.Provider {
			item.Provider = update.Provider
			changed = true
		}
		if item.ContextUsedTokens != update.ContextUsedTokens {
			item.ContextUsedTokens = update.ContextUsedTokens
			changed = true
		}
		if item.ContextWindow != update.ContextWindow {
			item.ContextWindow = update.ContextWindow
			changed = true
		}
		if item.AIDuration != update.AIDuration {
			item.AIDuration = update.AIDuration
			changed = true
		}
		if item.TotalDuration != update.TotalDuration {
			item.TotalDuration = update.TotalDuration
			changed = true
		}
	}
	for i := range s.threads {
		apply(&s.threads[i])
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			apply(&list[i])
		}
	}
	// 会话由 agent 或延后移动换了项目：先从原项目的列表里挪走，再重拉。
	if s.relocateThreadLocked(update.ID, update.ProjectID) {
		changed = true
		s.scheduleRelocateReloadLocked(update.ProjectID)
	}
	s.syncThreadRunStartsLocked(prevBusy, time.Now(), true)
	// 检查当前 Swarm 面板状态中是否有该 bee：若子代理落定，
	// 立即把面板状态里的 bee 置为终态并使派生视图失效，避免界面上头像持续转圈。
	if hp := getSwarmPanelState(s); hp != nil {
		swarmPanelMu.Lock()
		for i := range hp.state.Bees {
			h := &hp.state.Bees[i]
			if h.ThreadID == update.ID {
				if !update.IsRunning && strings.ToLower(h.Status) == "running" {
					if update.LastStatus != "" {
						h.Status = update.LastStatus
					} else {
						h.Status = "completed"
					}
					hp.stateRev++
					hp.view = nil
					changed = true
				}
			}
		}
		swarmPanelMu.Unlock()
	}
	if !update.IsRunning && (update.IsHelper || update.ParentThreadID != "") {
		changed = true
	}
	// 回合结束由后端这一侧确认，乐观运行中标记不必再等 Watch 增量。
	if !update.IsRunning {
		delete(s.optimisticRunning, update.ID)
	}
	// 这一轮真正跑完：主会话与名下子线程都空闲（!IsRunning && !SwarmBusy）时才亮完成角标；
	// 当前没在看的会话才标记，新一轮开始则撤掉。
	switch {
	case update.IsRunning:
		changed = s.clearTurnFinishedLocked(update.ID) || changed
	case wasRunning && !update.SwarmBusy && s.selectedThreadID != update.ID:
		changed = s.markTurnFinishedLocked(update.ID, update.LastStatus) || changed
	}
	var autoReviewDP *diffPanelState
	if !s.closed && wasRunning && !update.IsRunning && !update.SwarmBusy {
		if slot := s.inspector.Sessions[update.ID]; slot != nil {
			autoReviewDP = slot.Review
		}
	}
	// 会话运行态/待处理请求变了，待处理请求集合（见 pendingRequestThreadIDs）需要重算。
	s.bumpThreadsRuntimeLocked()
	// 列表过期（新会话/标题变化）时重拉列表，重拉本身会 invalidate。
	staleProjectID, reloadProjects := s.threadListStaleLocked(update)
	s.mu.Unlock()
	if autoReviewDP != nil {
		diffPanelMu.Lock()
		shouldAutoImport := autoReviewDP.prAIAuto && autoReviewDP.scope == "pr" && autoReviewDP.prNumber > 0
		diffPanelMu.Unlock()
		if shouldAutoImport {
			startReviewPRAI(s, autoReviewDP, update.ID)
		}
	}
	if reloadProjects {
		s.loadProjects()
	}
	if staleProjectID != "" {
		// 不用 refreshProjectThreads：它会把项目强制展开，侧栏会自己跳开。
		s.loadThreads(staleProjectID, false)
	}
	if changed {
		s.publishCatalog()
		s.invalidate()
	}
}
