package mcodeui

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	inspectorMinWidth     float32 = 320
	inspectorDefaultWidth float32 = 480
	inspectorChatMinWidth float32 = 360
)

// inspectorState 的槽表由 chatState.mu 保护；布局、页面及编辑器由 UI 线程拥有。
type inspectorState struct {
	Sessions    map[string]*inspectorSessionState
	Temporary   *inspectorSessionState
	Preferences map[string]InspectorPreference
	// 空会话不触发回调；nil 状态表示显式删除偏好。
	Persist       func(string, *inspectorSessionState)
	tabsSig       *ui.Signal[inspectorTabsSnapshot]
	tabsPubSeq    uint64
	followTickSig *ui.Signal[uint64]
}

type inspectorTabsSnapshot struct {
	active string
	panes  []string
	badges []int
	open   bool
	width  float32
}

func inspectorTabsSnapshotEqual(a, b inspectorTabsSnapshot) bool {
	return a.active == b.active && a.open == b.open && a.width == b.width && slices.Equal(a.panes, b.panes) && slices.Equal(a.badges, b.badges)
}

func (snap inspectorTabsSnapshot) indexOf(id string) int {
	for i, p := range snap.panes {
		if p == id {
			return i
		}
	}
	return 0
}

func (snap inspectorTabsSnapshot) badge(id string) int {
	for i, p := range snap.panes {
		if p == id && i < len(snap.badges) {
			return snap.badges[i]
		}
	}
	return 0
}

func inspectorTabsSnapshotLocked(s *chatState, st *inspectorSessionState, oaEnabled bool) inspectorTabsSnapshot {
	active := sidePaneFileID
	if st == nil {
		st = inspectorExistingSessionLocked(s, s.selectedThreadID)
	}
	if st != nil {
		active = st.Active
	} else if s.selectedThreadID != "" {
		if pref, ok := s.inspector.Preferences[s.selectedThreadID]; ok {
			active = normalizeInspectorPreference(pref).Active
		}
	}
	if !oaEnabled && active == sidePaneArtifactsID {
		active = sidePaneFileID
	}
	panes := make([]string, 0, len(sidePanes))
	badges := make([]int, 0, len(sidePanes))
	for i := range sidePanes {
		p := &sidePanes[i]
		if oaEnabled || !p.requiresOpenArtifact {
			panes = append(panes, p.id)
			b := 0
			if st != nil && st.follow != nil {
				b = st.follow.badges[p.id]
			}
			badges = append(badges, b)
		}
	}
	var open bool
	var width float32
	if st != nil {
		open = st.Open
		width = st.Width
	} else if s.selectedThreadID != "" {
		if pref, ok := s.inspector.Preferences[s.selectedThreadID]; ok {
			norm := normalizeInspectorPreference(pref)
			open = norm.Open
			width = norm.Width
		}
	}
	return inspectorTabsSnapshot{active: active, panes: panes, badges: badges, open: open, width: width}
}

func readInspectorTabsSnapshot(s *chatState, st *inspectorSessionState) inspectorTabsSnapshot {
	if s == nil {
		return inspectorTabsSnapshot{}
	}
	oaEnabled := s.openArtifactEnabled()
	s.mu.Lock()
	defer s.mu.Unlock()
	return inspectorTabsSnapshotLocked(s, st, oaEnabled)
}

func (s *chatState) inspectorTabsSignal(initSnap inspectorTabsSnapshot) (*ui.Signal[inspectorTabsSnapshot], bool) {
	s.mu.Lock()
	sig := s.inspector.tabsSig
	created := sig == nil
	if created {
		sig = ui.NewSignalFunc(initSnap, inspectorTabsSnapshotEqual)
		s.inspector.tabsSig = sig
	}
	s.mu.Unlock()
	return sig, created
}

func (s *chatState) inspectorFollowTickSignal() *ui.Signal[uint64] {
	s.mu.Lock()
	sig := s.inspector.followTickSig
	if sig == nil {
		sig = ui.NewSignal(uint64(0))
		s.inspector.followTickSig = sig
	}
	s.mu.Unlock()
	return sig
}

func publishInspectorTabs(s *chatState) {
	if s == nil {
		return
	}
	publishHeaderInspector(s)
	oaEnabled := s.openArtifactEnabled()
	s.mu.Lock()
	if s.closed || s.inspector.tabsSig == nil {
		s.mu.Unlock()
		return
	}
	snap := inspectorTabsSnapshotLocked(s, nil, oaEnabled)
	sig := s.inspector.tabsSig
	s.inspector.tabsPubSeq++
	seq := s.inspector.tabsPubSeq
	s.mu.Unlock()
	postFileManagerUI(s, nil, func() {
		s.mu.Lock()
		stale := s.closed || s.inspector.tabsSig != sig || s.inspector.tabsPubSeq != seq
		s.mu.Unlock()
		if stale {
			return
		}
		sig.Set(snap)
	})
}

func publishInspectorFollowTick(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed || s.inspector.followTickSig == nil {
		s.mu.Unlock()
		return
	}
	sig := s.inspector.followTickSig
	s.mu.Unlock()
	if s.uiContext() == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		if s.isClosed() {
			return
		}
		sig.Set(sig.Peek() + 1)
	})
}

type inspectorSessionState struct {
	owner                  *chatState
	Open                   bool
	Active                 string
	generation             uint64
	Width                  float32
	Files                  *fileManagerState
	Review                 *diffPanelState
	Git                    *gitPaneState
	Browser                *previewState
	follow                 *inspectorFollowState
	workspace              string
	workspaceKnown         bool
	pendingPreview         string
	pendingPreviewThreadID string
}

func inspectorSession(s *chatState) *inspectorSessionState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return inspectorSessionLocked(s, s.selectedThreadID)
}

func inspectorSessionLocked(s *chatState, threadID string) *inspectorSessionState {
	var slot **inspectorSessionState
	if threadID == "" {
		slot = &s.inspector.Temporary
	} else {
		if s.inspector.Sessions == nil {
			s.inspector.Sessions = make(map[string]*inspectorSessionState)
		}
		if st := s.inspector.Sessions[threadID]; st != nil {
			return st
		}
	}
	st := &inspectorSessionState{
		owner:  s,
		Active: sidePaneFileID, generation: 1, Width: inspectorInitialWidth(s),
		Files:   &fileManagerState{},
		Review:  &diffPanelState{owner: s, collapsed: make(map[string]bool)},
		Browser: &previewState{lastUsed: time.Now()},
	}
	if pref, ok := s.inspector.Preferences[threadID]; threadID != "" && ok {
		pref = normalizeInspectorPreference(pref)
		st.Open, st.Active, st.Width = pref.Open, pref.Active, pref.Width
		fileTreeSeedPreference(st.Files, pref)
	}
	if slot != nil {
		if *slot != nil {
			return *slot
		}
		*slot = st
	} else {
		s.inspector.Sessions[threadID] = st
	}
	return st
}

func inspectorInitialWidth(s *chatState) float32 {
	sidePanePrefsMu.Lock()
	defer sidePanePrefsMu.Unlock()
	for _, id := range []string{sidePanePreviewID, sidePaneFileID, sidePaneGitID, sidePaneArtifactsID, legacySidePaneDiffID} {
		if w := sidePanePrefs[s][id]; w > 0 && !math.IsNaN(float64(w)) && !math.IsInf(float64(w), 0) {
			return max(w, inspectorMinWidth)
		}
	}
	return inspectorDefaultWidth
}

func inspectorPaneOpen(s *chatState, id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := inspectorExistingSessionLocked(s, s.selectedThreadID)
	return st != nil && st.Open && st.Active == id
}

func inspectorExistingSessionLocked(s *chatState, threadID string) *inspectorSessionState {
	if threadID == "" {
		return s.inspector.Temporary
	}
	return s.inspector.Sessions[threadID]
}

// inspectorSelect 的 toggle 只用于旧入口；顶部标签始终只选择。
func inspectorSelect(s *chatState, id string, toggle bool) bool {
	st := inspectorSession(s)
	if st == nil {
		return false
	}
	s.mu.Lock()
	wasBrowser := st.Open && st.Active == sidePanePreviewID
	wasOpen, wasActive := st.Open, st.Active
	st.Open = !(toggle && st.Open && st.Active == id)
	st.Active = id
	if st.Open != wasOpen || st.Active != wasActive {
		st.generation++
	}
	open := st.Open
	needFollowTick := open && (!wasOpen || wasActive != id) && st.follow != nil && st.follow.pending[id]
	s.mu.Unlock()
	if open && id == sidePaneGitID && (!wasOpen || wasActive != id) {
		diffPanelMu.Lock()
		if dp := st.Review; dp.scope == "pr" {
			dp.scope, dp.threadID = "turn", ""
			dp.requestGen++
			dp.snapshot = ReviewSnapshot{}
			dp.selectedPath, dp.pendingPath = "", ""
		}
		diffPanelMu.Unlock()
	}
	if wasBrowser && (!open || id != sidePanePreviewID) {
		hidePreviewState(s, st.Browser)
		browserServerDiscoveryStop(s)
	}
	inspectorSyncVisibility(st)
	inspectorRemember(s)
	publishInspectorTabs(s)
	if needFollowTick {
		publishInspectorFollowTick(s)
	}
	s.invalidate()
	return open
}

func inspectorClose(s *chatState) {
	st := inspectorSession(s)
	if st == nil {
		return
	}
	s.mu.Lock()
	if st.Open {
		st.generation++
	}
	st.Open = false
	s.mu.Unlock()
	hidePreviewState(s, st.Browser)
	browserServerDiscoveryStop(s)
	inspectorSyncVisibility(st)
	inspectorRemember(s)
	publishInspectorTabs(s)
	s.invalidate()
}

// 旧聊天头部仍读取 visible；它只作容器可见性的兼容镜像。
func inspectorSyncVisibility(st *inspectorSessionState) {
	if st == nil {
		return
	}
	var open bool
	var active string
	var browser *previewState
	var gitPane *gitPaneState
	if st.owner != nil {
		st.owner.mu.Lock()
		open, active, browser, gitPane = st.Open, st.Active, st.Browser, st.Git
		st.owner.mu.Unlock()
	} else {
		open, active, browser, gitPane = st.Open, st.Active, st.Browser, st.Git
	}
	previewMu.Lock()
	browser.visible = open && active == sidePanePreviewID
	browserActiveTabLocked(browser).visible = browser.visible
	previewMu.Unlock()
	fileManagerMu.Lock()
	files := st.Files
	fileManagerMu.Unlock()
	fileTreeWatchSetVisible(files, open && active == sidePaneFileID)
	if gitPane != nil {
		gitPane.setVisible(open && active == sidePaneGitID)
	}
}

func inspectorRemember(s *chatState) {
	s.mu.Lock()
	tid, save := s.selectedThreadID, s.inspector.Persist
	st := inspectorExistingSessionLocked(s, tid)
	s.mu.Unlock()
	if tid != "" && save != nil && st != nil {
		save(tid, st)
	}
}

func inspectorPersistSession(s *chatState, tid string, st *inspectorSessionState) {
	if tid == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	var fileExpanded []string
	var fileActive, fileAnchor, fileSort string
	var fileSortDesc, fileDirsMixed, fileHideIgnored bool
	var fileNavWidth float32
	if st != nil {
		fileManagerMu.Lock()
		fileExpanded, fileActive, fileAnchor, fileSort, fileSortDesc, fileDirsMixed = fileTreePreferenceLocked(st.Files)
		fileNavWidth, fileHideIgnored = fileTreeViewPreferenceLocked(st.Files)
		fileManagerMu.Unlock()
	}
	change := pendingInspectorPreference{Delete: st == nil}
	if st == nil {
		delete(s.inspector.Preferences, tid)
	} else {
		// 删除后到达的旧槽回调不得重新创建偏好。
		if s.inspector.Sessions[tid] != st {
			return
		}
		change.Preference = normalizeInspectorPreference(InspectorPreference{
			Open: st.Open, Active: st.Active, Width: st.Width,
			FileExpanded: fileExpanded, FileActive: fileActive, FileAnchor: fileAnchor,
			FileSort: fileSort, FileSortDesc: fileSortDesc, FileDirsMixed: fileDirsMixed,
			FileNavWidth: fileNavWidth, FileHideIgnored: fileHideIgnored,
		})
		if s.inspector.Preferences == nil {
			s.inspector.Preferences = make(map[string]InspectorPreference)
		}
		s.inspector.Preferences[tid] = change.Preference
	}
	if uiStatePersistenceEnabled(s) {
		persistInspectorPreference(tid, change)
	}
}

// 仅在完整会话列表加载成功后清理，部分加载失败时不能判定会话已删除。
func inspectorPrunePreferences(s *chatState) {
	s.mu.Lock()
	existing := make(map[string]bool, len(s.threads))
	for _, th := range s.threads {
		existing[th.ID] = true
	}
	var stale []string
	for tid := range s.inspector.Preferences {
		if !existing[tid] {
			stale = append(stale, tid)
		}
	}
	s.mu.Unlock()
	for _, tid := range stale {
		inspectorDeleteSession(s, tid)
	}
}

// hidePreviewState 保留页面与已选标注；换代后旧轮询不能回写。
func hidePreviewState(s *chatState, st *previewState) {
	if st == nil {
		return
	}
	previewMu.Lock()
	st.visible = false
	st.focused = false
	tab := browserActiveTabLocked(st)
	previewMu.Unlock()
	hideBrowserTab(s, tab)
}

func hideBrowserTab(s *chatState, st *browserTab) {
	if st == nil {
		return
	}
	previewMu.Lock()
	page, off, picking := st.page, st.pageOff, st.annotating
	annotations := st.annotations
	errors, consoleOpen := st.consoleErrors, st.consoleOpen
	findOpen, findQuery, findIndex, findTotal := st.findOpen, st.findQuery, st.findIndex, st.findTotal
	previewAdvanceGenerationLocked(st)
	st.annotations = annotations
	st.consoleErrors, st.consoleOpen = errors, consoleOpen
	st.findOpen, st.findQuery, st.findIndex, st.findTotal = findOpen, findQuery, findIndex, findTotal
	st.visible = false
	st.pageOff = nil
	st.consoleLastPoll = time.Time{}
	token := previewPageTokenLocked(st)
	previewMu.Unlock()
	if off != nil {
		off()
	}
	if page != nil && picking {
		_, _ = page.Eval(previewAnnotateStopScript)
	}
	if events, ok := page.(previewPageEvents); ok {
		previewBindPageCallbacks(s, token, events)
	}
}

func inspectorSwitchThread(s *chatState, oldID string) {
	s.mu.Lock()
	newID := s.selectedThreadID
	old := inspectorExistingSessionLocked(s, oldID)
	current := inspectorExistingSessionLocked(s, newID)
	if old != nil {
		old.generation++
		inspectorFollowStopLocked(old)
	}
	if current != nil && current != old {
		current.generation++
	}
	s.mu.Unlock()
	if old != nil {
		browserServerDiscoveryStop(s)
		if old.Git != nil {
			old.Git.setVisible(false)
		}
		fileTreeWatchSetVisible(old.Files, false)
		resetFileManagerOpsOnThreadChange(s, old.Files)
		if s.window != nil {
			mygo.RunOnMain(func() { hidePreviewState(s, old.Browser) })
		} else {
			hidePreviewState(s, old.Browser)
		}
	}
	if current != nil {
		inspectorSyncVisibility(current)
		previewMu.Lock()
		current.Browser.lastUsed = time.Now()
		previewMu.Unlock()
	}
	if s.window != nil {
		mygo.RunOnMain(func() { browserEnforceSessionLimit(s) })
	} else {
		browserEnforceSessionLimit(s)
	}
	inspectorValidateWorkspace(s)
	if newID != "" {
		if s.window != nil {
			mygo.RunOnMain(func() { consumePendingPreview(s, newID) })
		} else {
			consumePendingPreview(s, newID)
		}
	}
	publishInspectorTabs(s)
	publishInspectorFollowTick(s)
}

// 同一个会话换 root/main 后作废缓存；AI worktree 变化由改动面板自行处理。
func inspectorValidateWorkspace(s *chatState) {
	st := inspectorSession(s)
	if st == nil {
		return
	}
	_, root, main := getSelectedThreadDirs(s)
	identity := root + "\x00" + main
	s.mu.Lock()
	changed := st.workspaceKnown && st.workspace != identity
	s.mu.Unlock()
	if changed {
		s.mu.Lock()
		oldGit := st.Git
		st.Git = nil
		s.mu.Unlock()
		if oldGit != nil {
			oldGit.dispose()
		}
		inspectorFollowReset(s, st)
		fileManagerMu.Lock()
		st.Files.gen++
		st.Files.searchGen++
		for _, tab := range st.Files.tabs {
			tab.gen++
		}
		oldFiles := st.Files
		st.Files = &fileManagerState{}
		fileManagerMu.Unlock()
		fileTreeWatchDispose(oldFiles)
		diffPanelMu.Lock()
		st.Review.requestGen++
		st.Review = &diffPanelState{owner: s, collapsed: make(map[string]bool)}
		diffPanelMu.Unlock()
	}
	s.mu.Lock()
	if !st.workspaceKnown || st.workspace != identity {
		st.generation++
	}
	st.workspace, st.workspaceKnown = identity, true
	s.mu.Unlock()
	inspectorFileWatchTick(s, st)
}

func inspectorDisposeSession(s *chatState, st *inspectorSessionState) {
	if st == nil {
		return
	}
	s.mu.Lock()
	oldGit := st.Git
	st.Git = nil
	st.generation++
	s.mu.Unlock()
	if oldGit != nil {
		oldGit.dispose()
	}
	inspectorFollowReset(s, st)
	browserServerDiscoveryDispose(s)
	fileTreeWatchDispose(st.Files)
	fileManagerMu.Lock()
	st.Files.gen++
	st.Files.searchGen++
	for _, tab := range st.Files.tabs {
		tab.gen++
	}
	fileManagerMu.Unlock()
	diffPanelMu.Lock()
	st.Review.requestGen++
	diffPanelMu.Unlock()
	disposePreviewState(s, st.Browser)
}

func inspectorDeleteSession(s *chatState, tid string) {
	s.mu.Lock()
	st := s.inspector.Sessions[tid]
	delete(s.inspector.Sessions, tid)
	save := s.inspector.Persist
	s.mu.Unlock()
	if tid != "" && save != nil {
		save(tid, nil)
	}
	if s.window != nil {
		mygo.RunOnMain(func() { inspectorDisposeSession(s, st) })
	} else {
		inspectorDisposeSession(s, st)
	}
	publishInspectorTabs(s)
	publishInspectorFollowTick(s)
}

func inspectorSuspend(s *chatState) {
	s.mu.Lock()
	st := inspectorExistingSessionLocked(s, s.selectedThreadID)
	s.mu.Unlock()
	if st == nil {
		return
	}
	if st.Git != nil {
		st.Git.setVisible(false)
	}
	previewMu.Lock()
	visible := st.Browser.visible
	previewMu.Unlock()
	if visible {
		hidePreviewState(s, st.Browser)
	}
}

func inspectorDisposeAllSessions(s *chatState) {
	s.mu.Lock()
	states := s.inspector.Sessions
	temporary := s.inspector.Temporary
	s.inspector = inspectorState{}
	s.mu.Unlock()
	for _, st := range states {
		inspectorDisposeSession(s, st)
	}
	inspectorDisposeSession(s, temporary)
}

func inspectorLayout(available, preferred float32) (overlay bool, width float32) {
	width = max(preferred, inspectorMinWidth)
	if available < inspectorChatMinWidth+sidePaneHandleWidth+inspectorMinWidth {
		return true, max(0, min(width, available))
	}
	return false, min(width, available-inspectorChatMinWidth-sidePaneHandleWidth)
}
