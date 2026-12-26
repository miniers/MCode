package mcodeui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mcode/internal/toolview"
)

var inspectorFollowInterval = 300 * time.Millisecond

type inspectorFollowTarget struct {
	path, messageID, workspace string
	first, last                int
	write                      bool
}

// 跟随状态由 chatState.mu 保护；计时器只请求重绘，定位只在 UI 帧中执行。
type inspectorFollowState struct {
	paused       bool
	badges       map[string]int
	latest       map[string]inspectorFollowTarget
	pending      map[string]bool
	seen         map[string]bool
	seenOrder    []string
	timer        *time.Timer
	timerSeq     uint64
	due          time.Time
	ignoreScroll bool
	scroll       map[string]float64
}

func inspectorFollowLocked(st *inspectorSessionState) *inspectorFollowState {
	if st.follow == nil {
		st.follow = &inspectorFollowState{
			badges: make(map[string]int), latest: make(map[string]inspectorFollowTarget),
			pending: make(map[string]bool), seen: make(map[string]bool),
		}
	}
	return st.follow
}

func inspectorFollowStopLocked(st *inspectorSessionState) {
	if st.follow != nil {
		st.follow.timerSeq++
		if st.follow.timer != nil {
			st.follow.timer.Stop()
			st.follow.timer = nil
		}
	}
}

func inspectorFollowReset(s *chatState, st *inspectorSessionState) {
	s.mu.Lock()
	inspectorFollowStopLocked(st)
	hadBadges := st.follow != nil && len(st.follow.badges) > 0
	st.follow = nil
	s.mu.Unlock()
	if hadBadges {
		publishInspectorTabs(s)
	}
}

func inspectorFollowPause(s *chatState, threadID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if threadID == "" {
		threadID = s.selectedThreadID
	}
	paused := false
	if st := inspectorExistingSessionLocked(s, threadID); st != nil {
		f := inspectorFollowLocked(st)
		paused = !f.paused
		f.paused = true
		inspectorFollowStopLocked(st)
	}
	s.mu.Unlock()
	if paused {
		publishInspectorFollowTick(s)
	}
}

func inspectorFollowClear(s *chatState, tid, purpose string) {
	s.mu.Lock()
	cleared := false
	if st := inspectorExistingSessionLocked(s, tid); st != nil && st.follow != nil {
		if st.follow.badges[purpose] > 0 {
			cleared = true
		}
		delete(st.follow.badges, purpose)
		delete(st.follow.pending, purpose)
		if len(st.follow.pending) == 0 {
			inspectorFollowStopLocked(st)
		}
	}
	s.mu.Unlock()
	if cleared {
		publishInspectorTabs(s)
		publishInspectorFollowTick(s)
	}
}

// 不信任文本回退字段；只给现有提取函数传入完整的结构化输入。
func inspectorFollowTargets(m Message, root string) []inspectorFollowTarget {
	name := toolview.NameKey(m.ToolName)
	category := toolview.Classify(m.ToolName)
	write := category == toolview.Edit
	if m.Role != "tool" || m.ID == "" || (!write && category != toolview.Read) {
		return nil
	}
	structured := m
	structured.Text = ""
	var paths []string
	valid := json.Valid([]byte(m.ToolInput))
	if write {
		if valid || (name == "applypatch" && strings.HasSuffix(strings.TrimSpace(m.ToolInput), "*** End Patch")) {
			paths = toolEditedPaths(structured)
		}
	} else if valid {
		paths = []string{toolCallPath(structured)}
	}
	if len(paths) == 0 {
		paths = []string{""}
	}
	fields := toolInputFields(structured)
	first, hasFirst := toolFieldInt(fields, "start_line", "startline", "start")
	last, hasLast := toolFieldInt(fields, "end_line", "endline", "end")
	if !hasFirst {
		first, hasFirst = toolFieldInt(fields, "offset")
	}
	if hasFirst && !hasLast {
		last = first
		if limit, ok := toolFieldInt(fields, "limit"); ok && limit > 0 && limit < 1000000 {
			last += limit - 1
		}
	}
	if first <= 0 || last <= 0 || first > 1000000 || last > 1000000 {
		first, last = 0, 0
	}
	var targets []inspectorFollowTarget
	for _, path := range paths {
		path = inspectorFollowPath(root, path)
		if m.ToolStatus == "failed" || m.ToolStatus == "blocked" || (write && m.ToolStatus != "completed") {
			path = ""
		}
		targets = append(targets, inspectorFollowTarget{path: path, messageID: m.ID, first: first, last: last, write: write})
	}
	return targets
}

func inspectorFollowPath(root, path string) string {
	if root == "" || path == "" || path != strings.TrimSpace(path) || strings.ContainsAny(path, "\x00\r\n") || strings.Contains(path, "…") || strings.Contains(path, "...") {
		return ""
	}
	if filepath.Separator != '\\' && strings.Contains(path, "\\") {
		return ""
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return ""
		}
	}
	// Windows 上前导 / 不算 filepath.IsAbs，必须一并按绝对路径交由 Rel 校验。
	if filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") {
		var err error
		path, err = filepath.Rel(root, path)
		if err != nil {
			return ""
		}
	}
	path = filepath.ToSlash(filepath.Clean(path))
	if path == "." || path == ".." || strings.HasPrefix(path, "../") || strings.Contains(path, "://") {
		return ""
	}
	return path
}

func inspectorFollowWorkspace(s *chatState, tid string) string {
	s.mu.Lock()
	main := ""
	for _, th := range s.threads {
		if th.ID == tid {
			for _, project := range s.projects {
				if project.ID == th.ProjectID {
					main = project.Path
					break
				}
			}
			break
		}
	}
	s.mu.Unlock()
	root := main
	if s.client != nil {
		if dir, ok := s.client.ThreadWorkDir(tid); ok && dir != "" {
			root = dir
		}
	}
	return root + "\x00" + main
}

func inspectorFollowObserve(s *chatState, update ThreadUpdate) {
	if s == nil || update.ThreadID == "" || len(update.Messages) == 0 {
		return
	}
	workspace := inspectorFollowWorkspace(s, update.ThreadID)
	root, _, _ := strings.Cut(workspace, "\x00")
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	known := false
	for _, th := range s.threads {
		known = known || th.ID == update.ThreadID
	}
	if !known {
		s.mu.Unlock()
		return
	}
	var st *inspectorSessionState
	var f *inspectorFollowState
	badgesChanged := false
	for _, m := range update.Messages {
		for _, target := range inspectorFollowTargets(m, root) {
			if target.path == "" {
				continue
			}
			if st == nil {
				st = inspectorSessionLocked(s, update.ThreadID)
				f = inspectorFollowLocked(st)
			}
			key := m.ID + "\x00" + target.path
			if f.seen[key] {
				continue
			}
			f.seen[key] = true
			f.seenOrder = append(f.seenOrder, key)
			if len(f.seenOrder) > 4096 {
				delete(f.seen, f.seenOrder[0])
				f.seenOrder = f.seenOrder[1:]
			}
			target.workspace = workspace
			purposes := []string{sidePaneFileID}
			if target.write {
				purposes = append(purposes, sidePaneGitID)
			}
			for _, id := range purposes {
				f.badges[id]++
				f.latest[id] = target
				f.pending[id] = true
			}
			if update.ThreadID == s.selectedThreadID {
				badgesChanged = true
			}
			if f.timer == nil {
				f.timerSeq++
				seq := f.timerSeq
				f.due = time.Now().Add(inspectorFollowInterval)
				f.timer = time.AfterFunc(inspectorFollowInterval, func() {
					s.mu.Lock()
					live := !s.closed && inspectorExistingSessionLocked(s, update.ThreadID) == st && st.follow == f && f.timerSeq == seq
					if live {
						f.timer = nil
					}
					s.mu.Unlock()
					if live {
						publishInspectorFollowTick(s)
						s.invalidate()
					}
				})
			}
		}
	}
	s.mu.Unlock()
	if badgesChanged {
		publishInspectorTabs(s)
		publishInspectorFollowTick(s)
	}
}

// tick 和 resume 只由 UI 帧调用，后台增量不得接触编辑器或输入焦点。
func inspectorFollowTick(s *chatState, st *inspectorSessionState) {
	positions := inspectorFollowScrollPositions(st)
	s.mu.Lock()
	tid := s.selectedThreadID
	f := st.follow
	if f != nil && !f.ignoreScroll {
		for key, position := range positions {
			if old, ok := f.scroll[key]; ok && old != position {
				f.paused = true
			}
		}
	}
	if f == nil || f.paused || !st.Open || !f.pending[st.Active] || time.Now().Before(f.due) {
		s.mu.Unlock()
		return
	}
	id, target := st.Active, f.latest[st.Active]
	delete(f.pending, id)
	inspectorFollowStopLocked(st)
	s.mu.Unlock()
	badgeCleared := false
	if inspectorFollowReveal(s, tid, id, target) {
		s.mu.Lock()
		if st.follow == f && f.latest[id] == target {
			badgeCleared = f.badges[id] > 0
			delete(f.badges, id)
			delete(f.pending, id)
		}
		s.mu.Unlock()
	} else {
		s.mu.Lock()
		if st.follow == f && f.latest[id] == target && !f.paused {
			badgeCleared = f.badges[id] > 0
			delete(f.badges, id)
		}
		s.mu.Unlock()
	}
	if badgeCleared {
		publishInspectorTabs(s)
	}
}

func editorScrollYPeek(st *editor.State) float64 {
	if st == nil {
		return 0
	}
	return ui.Untrack(func() float64 { return st.ScrollY() })
}

func inspectorFollowScrollPositions(st *inspectorSessionState) map[string]float64 {
	positions := make(map[string]float64)
	type fileScrollTarget struct {
		key   string
		state *editor.State
	}
	var fileTargets []fileScrollTarget
	fileManagerMu.Lock()
	if st.Files != nil {
		fileTargets = make([]fileScrollTarget, 0, len(st.Files.codeViews))
		for key, view := range st.Files.codeViews {
			if view == nil || view.state == nil {
				continue
			}
			fileTargets = append(fileTargets, fileScrollTarget{key: key, state: view.state})
		}
	}
	fileManagerMu.Unlock()
	for _, target := range fileTargets {
		positions["file:"+target.key] = editorScrollYPeek(target.state)
	}
	diffPanelMu.Lock()
	for key, view := range st.Review.views {
		positions[fmt.Sprint("review:", key)] = view.state.ScrollY()
	}
	diffPanelMu.Unlock()
	return positions
}

func inspectorFollowResume(s *chatState, st *inspectorSessionState, id string) {
	s.mu.Lock()
	tid := s.selectedThreadID
	f := inspectorFollowLocked(st)
	f.paused = false
	target := f.latest[id]
	delete(f.badges, id)
	delete(f.pending, id)
	inspectorFollowStopLocked(st)
	s.mu.Unlock()
	inspectorSelect(s, id, false)
	inspectorFollowReveal(s, tid, id, target)
	publishInspectorFollowTick(s)
}

func inspectorFollowReveal(s *chatState, tid, id string, target inspectorFollowTarget) bool {
	if target.path == "" || target.workspace != inspectorFollowWorkspace(s, tid) {
		return false
	}
	s.mu.Lock()
	st := inspectorExistingSessionLocked(s, tid)
	allowed := !s.closed && s.selectedThreadID == tid && st != nil && st.Open && st.Active == id && !inspectorFollowLocked(st).paused
	if allowed {
		st.follow.ignoreScroll = true
	}
	s.mu.Unlock()
	if !allowed {
		return false
	}
	switch id {
	case sidePaneFileID:
		s.openFileManagerFileFollowing(tid, target.path, target.first, target.last, target.write)
	case sidePaneGitID:
		if !target.write {
			return false
		}
		selectReviewFileFollowing(s, st.Review, tid, target.path)
	default:
		return false
	}
	return true
}

func inspectorFollowCodePreview(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) ui.Element {
	if s != nil {
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	manager := getFileManagerState(s)
	e := renderFileManagerCodePreview(s, tab, keyPrefix)
	if s == nil || manager == nil {
		return e
	}
	type scrollMotion struct {
		active       bool
		from, to, at float64
	}
	var motion scrollMotion
	followAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: DurBase, Ease: EaseSnap})

	step := func() {
		s.mu.Lock()
		slot := inspectorExistingSessionLocked(s, s.selectedThreadID)
		following := slot != nil && slot.follow != nil && !slot.follow.paused
		s.mu.Unlock()
		if !following {
			motion.active = false
			return
		}
		view := manager.codeViews[keyPrefix+tab.path]
		if view == nil {
			return
		}
		state := view.state
		if motion.active && editorScrollYPeek(state) != motion.at {
			inspectorFollowPause(s, "")
			motion.active = false
			return
		}
		fileManagerMu.Lock()
		curTab := tab
		if live := manager.findTabLocked(tab.path); live != nil {
			if found, ok := fileManagerSnapshotLocked(manager).tabByPath(tab.path); ok {
				curTab = found
			}
		}
		fileManagerMu.Unlock()
		reveal := curTab.reveal && state.ViewportHeight() > 0 && (curTab.hlFirst <= state.Buffer.LineCount() || !curTab.hasMore || curTab.limitReached)
		if reveal {
			state.ScrollTo(min(curTab.hlFirst, state.Buffer.LineCount()) - 1)
			motion.to = max(0, state.LineTop(min(curTab.hlFirst, state.Buffer.LineCount())-1)-state.ViewportHeight()/2)
			span := 2 * state.ViewportHeight()
			motion.from = min(max(editorScrollYPeek(state), motion.to-span), motion.to+span)
			motion.active = true
			followAnim.Jump(0)
			if reduceMotionPeek() {
				followAnim.Jump(1)
			} else {
				followAnim.Set(1)
			}
			fileManagerMu.Lock()
			if live := manager.findTabLocked(tab.path); live != nil && live.revealSeq == curTab.revealSeq {
				live.reveal = false
			}
			fileManagerMu.Unlock()
		}
	}
	step()
	fileManagerMu.Lock()
	tabsRevSig := manager.tabsRevSignal()
	fileManagerMu.Unlock()
	followTickSig := s.inspectorFollowTickSignal()
	readySig := ui.NewSignal(false)
	e.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if readySig.Peek() {
			return
		}
		fileManagerMu.Lock()
		view := manager.codeViews[keyPrefix+tab.path]
		fileManagerMu.Unlock()
		if view != nil && view.state.ViewportHeight() > 0 {
			if c := s.uiContext(); c != nil {
				c.Post(func() {
					if !s.isClosed() {
						readySig.Set(true)
					}
				})
			}
		}
	})
	ui.Watch(func() [3]uint64 {
		var ready uint64
		if readySig.Get() {
			ready = 1
		}
		return [3]uint64{tabsRevSig.Get(), followTickSig.Get(), ready}
	}, func(_, _ [3]uint64) {
		step()
	})
	ui.Effect(func() {
		progress := followAnim.Get()
		if !motion.active {
			return
		}
		view := manager.codeViews[keyPrefix+tab.path]
		if view == nil {
			return
		}
		state := view.state
		state.SetScrollY(motion.from + (motion.to-motion.from)*float64(progress))
		motion.at = editorScrollYPeek(state)
		motion.active = progress < 1
		s.mu.Lock()
		slot := inspectorExistingSessionLocked(s, s.selectedThreadID)
		if slot != nil && slot.follow != nil {
			slot.follow.ignoreScroll = true
		}
		s.mu.Unlock()
	})
	return e
}

// 父级输入观察覆盖键盘和拖动；Draw 比较编辑器滚动，避免子编辑器吞掉滚轮后漏掉接管。
func inspectorFollowSurface(s *chatState, tid, key string) ui.Element {
	st := inspectorSession(s)
	if st == nil {
		return ui.Column().Key(key).Style(style.Width(style.Fill), style.Height(style.Fill))
	}
	return ui.Column().Key(key).Style(style.Width(style.Fill), style.Height(style.Fill)).ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown {
			inspectorFollowPause(s, tid)
		}
	}).OnScroll(func(_ ui.ScrollEvent) bool {
		inspectorFollowPause(s, tid)
		return false
	}).Draw(func(_ *ui.Painter, _ ui.Rect) {
		positions := inspectorFollowScrollPositions(st)
		fileManagerMu.Lock()
		revealing := false
		for _, tab := range st.Files.tabs {
			revealing = revealing || tab.reveal
		}
		fileManagerMu.Unlock()
		s.mu.Lock()
		f := inspectorFollowLocked(st)
		if !f.ignoreScroll {
			for key, position := range positions {
				if old, ok := f.scroll[key]; ok && old != position {
					f.paused = true
				}
			}
		}
		f.scroll, f.ignoreScroll = positions, f.ignoreScroll && revealing
		s.mu.Unlock()
	})
}
