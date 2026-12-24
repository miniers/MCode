package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/procattr"
)

// 脚本编辑弹窗：一份可增删、可手风琴展开、可拖拽排序的脚本列表，
// 逐行编辑名称、命令、环境变量与「新建 worktree 时运行」开关，保存后刷新标题栏「执行命令」菜单及项目设置预览。
//
// 这里编辑的是 mcode 自己的项目级存储（remote.ProjectScript，按项目 ID 保存在数据目录），
// 不再读写工作区 package.json；package.json 的 scripts 仍在执行命令菜单里只读展示。

const (
	// scriptsSheetDefaultWidth 是脚本弹窗的默认宽度。
	scriptsSheetDefaultWidth float32 = 560
	// scriptsSheetMinHeight 是脚本弹窗贴合内容时的最小高度。
	scriptsSheetMinHeight float32 = 220
	// scriptsSheetMaxHeight 是脚本弹窗随内容增高时的高度上限。
	scriptsSheetMaxHeight float32 = 620
	// scriptsSheetWindowHeightInset 是脚本弹窗高度相对窗口高度保留的边距。
	scriptsSheetWindowHeightInset float32 = 48
	// scriptsSheetEmptyIconBoxSize 是空态图标盒的固定尺寸。
	scriptsSheetEmptyIconBoxSize float32 = 38
	// scriptsSheetDragHandleRestOpacity 是拖动把手平时静止态的透明度。
	scriptsSheetDragHandleRestOpacity float32 = 0.55
	// scriptsSheetRowMinHeight 是收起态脚本行的最小高度。
	scriptsSheetRowMinHeight float32 = 48
	// scriptsSheetAddRowHeight 是列表末尾「添加脚本」行的高度。
	scriptsSheetAddRowHeight float32 = 40
	// scriptsSheetDragHandleWidth 是行首拖拽把手的固定宽度。
	scriptsSheetDragHandleWidth float32 = 18
)

// scriptsSheetRow 是弹窗里的一行脚本；用指针存行，编辑中的输入框绑定不会因增删排序失效。
type scriptsSheetRow struct {
	localID     string
	id          string
	name        string
	command     string
	symbol      string
	runOnCreate bool
	env         string
}

type scriptsSheetRowErr struct {
	name    string
	command string
	env     string
}

type projectScriptsPreview struct {
	threadID string
	loading  bool
	loaded   bool
	err      string
	scripts  []ProjectScript
	onUpdate func()
}

// scriptsSheetRowRenderHook 在渲染脚本行时供测试统计重建次数，正式运行始终为 nil。
var scriptsSheetRowRenderHook func()

type scriptsSheetContentMode uint8

const (
	scriptsSheetModeLoading scriptsSheetContentMode = iota
	scriptsSheetModeEmpty
	scriptsSheetModeList
)

type scriptsSheetStatusKind uint8

const (
	scriptsSheetStatusNormal scriptsSheetStatusKind = iota
	scriptsSheetStatusErr
	scriptsSheetStatusDirty
)

type scriptsSheetSnapshot struct {
	openMain        bool
	openSettings    bool
	loading         bool
	saving          bool
	confirmDiscard  bool
	err             string
	projectName     string
	dirty           bool
	rowErrs         []scriptsSheetRowErr
	errSummary      string
	expandedLocalID string
	rowIDs          []string
	rows            []scriptsSheetRow
}

type scriptsSheetRowSnap struct {
	row      scriptsSheetRow
	err      scriptsSheetRowErr
	expanded bool
	notFirst bool
	found    bool
}

type scriptsSheetFooterView struct {
	statusText   string
	statusKind   scriptsSheetStatusKind
	saveDisabled bool
}

func scriptsSheetSnapshotEqual(a, b scriptsSheetSnapshot) bool {
	return a.openMain == b.openMain &&
		a.openSettings == b.openSettings &&
		a.loading == b.loading &&
		a.saving == b.saving &&
		a.confirmDiscard == b.confirmDiscard &&
		a.err == b.err &&
		a.projectName == b.projectName &&
		a.dirty == b.dirty &&
		a.errSummary == b.errSummary &&
		a.expandedLocalID == b.expandedLocalID &&
		slices.Equal(a.rowIDs, b.rowIDs) &&
		slices.Equal(a.rowErrs, b.rowErrs) &&
		slices.Equal(a.rows, b.rows)
}

func scriptsSheetSnapIsOpen(snap scriptsSheetSnapshot, inSettings bool) bool {
	if inSettings {
		return snap.openSettings
	}
	return snap.openMain
}

func scriptsSheetRowFromSnap(snap scriptsSheetSnapshot, localID string) (row scriptsSheetRow, err scriptsSheetRowErr, notFirst bool, found bool) {
	for i := range snap.rows {
		if snap.rows[i].localID == localID {
			if i < len(snap.rowErrs) {
				err = snap.rowErrs[i]
			}
			return snap.rows[i], err, i > 0, true
		}
	}
	return scriptsSheetRow{}, scriptsSheetRowErr{}, false, false
}

// scriptsSheetState 维护脚本编辑弹窗和项目设置页脚本预览/项目选择器的状态，按 chatState 附加。
type scriptsSheetState struct {
	mu                sync.Mutex
	open              bool
	inSettings        bool
	loading           bool
	threadID          string
	projectID         string
	dir               string
	rows              []*scriptsSheetRow
	initial           []scriptsSheetRow
	nextRowSeq        uint64
	expandedLocalID   string
	focusNameLocalID  string
	draggingLocalID   string
	dropBeforeLocalID string
	confirmDiscard    bool
	saving            bool
	err               string

	snapSig           *ui.Signal[scriptsSheetSnapshot]
	projectPickerOpen *ui.Signal[bool]
	previewByProject  map[string]*projectScriptsPreview
}

var (
	scriptsSheetMu     sync.Mutex
	scriptsSheetStates = make(map[*chatState]*scriptsSheetState)
)

// getScriptsSheetState 获取或初始化当前 chatState 的脚本编辑弹窗状态。
func getScriptsSheetState(s *chatState) *scriptsSheetState {
	scriptsSheetMu.Lock()
	defer scriptsSheetMu.Unlock()
	st, ok := scriptsSheetStates[s]
	if !ok {
		st = &scriptsSheetState{projectPickerOpen: ui.NewSignal(false)}
		scriptsSheetStates[s] = st
	}
	return st
}

func (st *scriptsSheetState) nextLocalIDLocked() string {
	st.nextRowSeq++
	return fmt.Sprintf("script-row-%d", st.nextRowSeq)
}

func ensureScriptsRowLocalIDLocked(st *scriptsSheetState, r *scriptsSheetRow) string {
	if r == nil {
		return ""
	}
	if r.localID == "" {
		r.localID = st.nextLocalIDLocked()
	}
	return r.localID
}

func projectPickerOpenSignal(s *chatState) *ui.Signal[bool] {
	st := getScriptsSheetState(s)
	if st.projectPickerOpen == nil {
		st.projectPickerOpen = ui.NewSignal(false)
	}
	return st.projectPickerOpen
}

func (st *scriptsSheetState) takeSnapshot(s *chatState) scriptsSheetSnapshot {
	st.mu.Lock()
	rowIDs := make([]string, 0, len(st.rows))
	rowsCopy := make([]scriptsSheetRow, 0, len(st.rows))
	for _, r := range st.rows {
		if r == nil {
			continue
		}
		id := ensureScriptsRowLocalIDLocked(st, r)
		rowIDs = append(rowIDs, id)
		rowsCopy = append(rowsCopy, *r)
	}
	rowErrs, errSummary := scriptsSheetRowValidation(st.rows)
	snap := scriptsSheetSnapshot{
		openMain:        st.open && !st.inSettings,
		openSettings:    st.open && st.inSettings,
		loading:         st.loading,
		saving:          st.saving,
		confirmDiscard:  st.confirmDiscard,
		err:             st.err,
		dirty:           scriptsSheetDirtyLocked(st),
		rowErrs:         rowErrs,
		errSummary:      errSummary,
		expandedLocalID: st.expandedLocalID,
		rowIDs:          rowIDs,
		rows:            rowsCopy,
	}
	projectID := st.projectID
	dir := st.dir
	st.mu.Unlock()
	if snap.openMain || snap.openSettings {
		snap.projectName = scriptsSheetProjectName(s, projectID, dir)
	}
	return snap
}

func (st *scriptsSheetState) ensureSnapSig(s *chatState) *ui.Signal[scriptsSheetSnapshot] {
	st.mu.Lock()
	sig := st.snapSig
	st.mu.Unlock()
	if sig != nil {
		return sig
	}
	snap := st.takeSnapshot(s)
	st.mu.Lock()
	if st.snapSig == nil {
		st.snapSig = ui.NewSignalFunc(snap, scriptsSheetSnapshotEqual)
	}
	sig = st.snapSig
	st.mu.Unlock()
	return sig
}

func (st *scriptsSheetState) publish(s *chatState) {
	if st == nil {
		return
	}
	snap := st.takeSnapshot(s)
	st.mu.Lock()
	sig := st.snapSig
	st.mu.Unlock()
	if sig == nil && (s == nil || s.uiContext() == nil) {
		return
	}
	postFileManagerUI(s, nil, func() {
		st.ensureSnapSig(s).Set(snap)
	})
}

func invalidateScriptsSheet(s *chatState, inSettings bool) {
	if s == nil {
		return
	}
	getScriptsSheetState(s).publish(s)
	s.invalidate()
	if inSettings {
		if cs := currentSettingsWindowState(); cs != nil {
			invalidateSettingsWindow(cs)
		}
	}
}

// syncScriptsSheetSelectedThread 在主窗口会话切换或被清空时关闭非设置页的脚本编辑弹窗。
func syncScriptsSheetSelectedThread(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	selected := s.selectedThreadID
	s.mu.Unlock()
	st := getScriptsSheetState(s)
	st.mu.Lock()
	shouldClose := st.open && !st.inSettings && st.threadID != selected
	st.mu.Unlock()
	if shouldClose {
		forceCloseScriptsSheet(s)
	}
}

// latestProjectThreadID 返回指定项目最近更新的会话 ID；找不到时返回空串。
func latestProjectThreadID(s *chatState, projectID string) string {
	if s == nil || projectID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Thread
	consider := func(th *Thread) {
		if th == nil || th.ID == "" {
			return
		}
		if best == nil || th.UpdatedAt.After(best.UpdatedAt) {
			best = th
		}
	}
	for i := range s.threadsByProj[projectID] {
		consider(&s.threadsByProj[projectID][i])
	}
	for i := range s.threads {
		th := &s.threads[i]
		if th.ProjectID == projectID {
			consider(th)
		}
	}
	if best == nil {
		return ""
	}
	return best.ID
}

// projectIDForThread 查找给定会话所属的项目 ID。
func projectIDForThread(s *chatState, threadID string) string {
	if s == nil || threadID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for pid, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				return pid
			}
		}
	}
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			return s.threads[i].ProjectID
		}
	}
	return ""
}

// cachedProjectBranch 返回 chatState 已缓存的指定项目当前 Git 分支名；不发起 git 调用。
func cachedProjectBranch(s *chatState, projectID string) string {
	if s == nil || projectID == "" {
		return ""
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	selectedProjID := chatCurrentThreadProjectIDLocked(s)
	s.mu.Unlock()
	if selectedID != "" && selectedProjID == projectID {
		if branch := strings.TrimSpace(s.headerGitState(selectedID).Branch); branch != "" {
			return branch
		}
	}
	if tid := latestProjectThreadID(s, projectID); tid != "" {
		if branch := strings.TrimSpace(s.headerGitState(tid).Branch); branch != "" {
			return branch
		}
	}
	return ""
}

// ensureProjectScriptsPreview 按项目异步拉取脚本预览并缓存；只在打开、切换或强制刷新时发起一次请求。
func ensureProjectScriptsPreview(s *chatState, projectID string, force bool, onUpdate func()) (scripts []ProjectScript, loading bool, errText string) {
	if s == nil || projectID == "" {
		return nil, false, ""
	}
	threadID := latestProjectThreadID(s, projectID)
	if threadID == "" {
		return nil, false, ""
	}

	st := getScriptsSheetState(s)
	st.mu.Lock()
	if st.previewByProject == nil {
		st.previewByProject = make(map[string]*projectScriptsPreview)
	}
	prev := st.previewByProject[projectID]
	if prev == nil {
		prev = &projectScriptsPreview{}
		st.previewByProject[projectID] = prev
	}
	if onUpdate != nil {
		prev.onUpdate = onUpdate
	}
	needFetch := force || prev.threadID != threadID || (!prev.loaded && !prev.loading)
	if !needFetch || s.client == nil {
		scripts = append([]ProjectScript(nil), prev.scripts...)
		loading = prev.loading
		errText = prev.err
		st.mu.Unlock()
		return scripts, loading, errText
	}
	if prev.loading && prev.threadID == threadID && !force {
		scripts = append([]ProjectScript(nil), prev.scripts...)
		loading = prev.loading
		errText = prev.err
		st.mu.Unlock()
		return scripts, loading, errText
	}
	prev.threadID = threadID
	prev.loading = true
	prev.err = ""
	loading = true
	scripts = append([]ProjectScript(nil), prev.scripts...)
	st.mu.Unlock()

	go func(tid string) {
		fetched, err := s.client.ProjectScripts(context.Background(), tid)
		st.mu.Lock()
		cur := st.previewByProject[projectID]
		var cb func()
		if cur != nil && cur.threadID == tid {
			cur.loading = false
			cur.loaded = true
			if err != nil {
				cur.err = locale.T("sideScriptsLoadFailed", "err", err.Error())
			} else {
				cur.err = ""
				cur.scripts = append([]ProjectScript(nil), fetched...)
			}
			cb = cur.onUpdate
		}
		st.mu.Unlock()
		if cb != nil {
			cb()
		}
		invalidateScriptsSheet(s, true)
	}(threadID)

	return scripts, loading, ""
}

func refreshProjectScriptsPreviewAfterSave(s *chatState, projectID, threadID string) {
	if s == nil {
		return
	}
	if projectID == "" {
		projectID = projectIDForThread(s, threadID)
	}
	if projectID == "" {
		return
	}
	ensureProjectScriptsPreview(s, projectID, true, nil)
}

// openScriptsSheet 打开脚本编辑弹窗，并在后台加载当前会话所属项目的项目级脚本。
func openScriptsSheet(s *chatState, threadID string) {
	openScriptsSheetTarget(s, threadID, projectIDForThread(s, threadID), false)
}

// openScriptsSheetForProject 从设置页按项目打开脚本编辑弹窗；找不到该项目的会话时返回 false。
func openScriptsSheetForProject(s *chatState, projectID string) bool {
	if s == nil || projectID == "" {
		return false
	}
	threadID := latestProjectThreadID(s, projectID)
	if threadID == "" {
		return false
	}
	return openScriptsSheetTarget(s, threadID, projectID, true)
}

func openScriptsSheetTarget(s *chatState, threadID, projectID string, inSettings bool) bool {
	if s == nil || threadID == "" {
		return false
	}
	if s.client == nil {
		s.setToast(locale.T("sideScriptsUnavailable"))
		return false
	}
	dir := s.headerProjectDir(threadID)

	st := getScriptsSheetState(s)
	st.mu.Lock()
	st.open = true
	st.inSettings = inSettings
	st.loading = true
	st.threadID = threadID
	st.projectID = projectID
	st.dir = dir
	st.rows = nil
	st.initial = nil
	st.expandedLocalID = ""
	st.focusNameLocalID = ""
	st.draggingLocalID = ""
	st.dropBeforeLocalID = ""
	st.confirmDiscard = false
	st.saving = false
	st.err = ""
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)

	go func() {
		scripts, err := s.client.ProjectScripts(context.Background(), threadID)
		st.mu.Lock()
		// 加载期间可能已关闭弹窗、切换会话或切换了打开入口，此时丢弃结果。
		if !st.open || st.threadID != threadID || st.inSettings != inSettings {
			st.mu.Unlock()
			return
		}
		st.loading = false
		if err != nil {
			st.err = locale.T("sideScriptsLoadFailed", "err", err.Error())
			st.mu.Unlock()
			invalidateScriptsSheet(s, inSettings)
			return
		}
		rows := make([]*scriptsSheetRow, len(scripts))
		for i, p := range scripts {
			rows[i] = &scriptsSheetRow{
				localID:     st.nextLocalIDLocked(),
				id:          p.ID,
				name:        p.Name,
				command:     p.Command,
				symbol:      p.Symbol,
				runOnCreate: p.RunOnWorktreeCreate,
				env:         p.Env,
			}
		}
		st.rows = rows
		st.initial = snapshotScriptsSheetRows(rows)
		st.mu.Unlock()
		invalidateScriptsSheet(s, inSettings)
	}()
	return true
}

func snapshotScriptsSheetRows(rows []*scriptsSheetRow) []scriptsSheetRow {
	if len(rows) == 0 {
		return nil
	}
	snap := make([]scriptsSheetRow, len(rows))
	for i, r := range rows {
		if r != nil {
			snap[i] = *r
			snap[i].localID = ""
		}
	}
	return snap
}

func scriptsSheetRowEquals(a, b scriptsSheetRow) bool {
	return a.id == b.id &&
		a.name == b.name &&
		a.command == b.command &&
		a.symbol == b.symbol &&
		a.runOnCreate == b.runOnCreate &&
		a.env == b.env
}

func scriptsSheetDirtyLocked(st *scriptsSheetState) bool {
	if len(st.rows) != len(st.initial) {
		return true
	}
	for i, r := range st.rows {
		if r == nil || !scriptsSheetRowEquals(*r, st.initial[i]) {
			return true
		}
	}
	return false
}

// forceCloseScriptsSheet 立即关闭脚本编辑弹窗并清空状态。
func forceCloseScriptsSheet(s *chatState) {
	if s == nil {
		return
	}
	st := getScriptsSheetState(s)
	st.mu.Lock()
	inSettings := st.inSettings
	st.open = false
	st.inSettings = false
	st.loading = false
	st.projectID = ""
	st.rows = nil
	st.initial = nil
	st.expandedLocalID = ""
	st.focusNameLocalID = ""
	st.draggingLocalID = ""
	st.dropBeforeLocalID = ""
	st.confirmDiscard = false
	st.saving = false
	st.err = ""
	st.mu.Unlock()
	modalDragReset(modalDragScriptsSheet)
	invalidateScriptsSheet(s, inSettings)
}

// closeScriptsSheet 关闭脚本编辑弹窗；若有未保存修改则先弹出确认框。
func closeScriptsSheet(s *chatState) {
	if s == nil {
		return
	}
	st := getScriptsSheetState(s)
	st.mu.Lock()
	if !st.open {
		st.mu.Unlock()
		return
	}
	if scriptsSheetDirtyLocked(st) {
		st.confirmDiscard = true
		inSettings := st.inSettings
		st.mu.Unlock()
		invalidateScriptsSheet(s, inSettings)
		return
	}
	st.mu.Unlock()
	forceCloseScriptsSheet(s)
}

// addScriptsSheetRow 在列表末尾追加一行新脚本并自动展开、聚焦名称输入框。
func addScriptsSheetRow(s *chatState) {
	st := getScriptsSheetState(s)
	st.mu.Lock()
	localID := st.nextLocalIDLocked()
	st.rows = append(st.rows, &scriptsSheetRow{localID: localID, name: locale.T("sideScriptsNew")})
	st.expandedLocalID = localID
	st.focusNameLocalID = localID
	inSettings := st.inSettings
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)
}

// removeScriptsSheetRow 从列表里删掉指定行。
func removeScriptsSheetRow(s *chatState, localID string) {
	st := getScriptsSheetState(s)
	st.mu.Lock()
	kept := make([]*scriptsSheetRow, 0, len(st.rows))
	for _, r := range st.rows {
		if r == nil || ensureScriptsRowLocalIDLocked(st, r) != localID {
			kept = append(kept, r)
		}
	}
	st.rows = kept
	if st.expandedLocalID == localID {
		st.expandedLocalID = ""
	}
	if st.focusNameLocalID == localID {
		st.focusNameLocalID = ""
	}
	inSettings := st.inSettings
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)
}

// toggleScriptsSheetRow 切换手风琴展开行：同一时间只展开一行。
func toggleScriptsSheetRow(s *chatState, localID string) {
	if s == nil || localID == "" {
		return
	}
	st := getScriptsSheetState(s)
	st.mu.Lock()
	if st.expandedLocalID == localID {
		st.expandedLocalID = ""
	} else {
		st.expandedLocalID = localID
	}
	inSettings := st.inSettings
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)
}

// moveScriptsSheetRow 把 draggedID 移动到 targetID 所在位置。
func moveScriptsSheetRow(s *chatState, draggedID, targetID string) {
	if s == nil || draggedID == "" || targetID == "" || draggedID == targetID {
		return
	}
	st := getScriptsSheetState(s)
	st.mu.Lock()
	from, to := -1, -1
	for i, r := range st.rows {
		id := ensureScriptsRowLocalIDLocked(st, r)
		if id == draggedID {
			from = i
		}
		if id == targetID {
			to = i
		}
	}
	if from < 0 || to < 0 || from == to {
		st.mu.Unlock()
		return
	}
	moved := st.rows[from]
	without := make([]*scriptsSheetRow, 0, len(st.rows)-1)
	without = append(without, st.rows[:from]...)
	without = append(without, st.rows[from+1:]...)
	next := make([]*scriptsSheetRow, 0, len(st.rows))
	next = append(next, without[:to]...)
	next = append(next, moved)
	next = append(next, without[to:]...)
	st.rows = next
	inSettings := st.inSettings
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)
}

func scriptsSheetRowIndexByLocalIDLocked(st *scriptsSheetState, localID string) int {
	for i, r := range st.rows {
		if r != nil && r.localID == localID {
			return i
		}
	}
	return -1
}

// scriptsSheetRowValidation 返回逐行校验错误和汇总提示。
func scriptsSheetRowValidation(rows []*scriptsSheetRow) ([]scriptsSheetRowErr, string) {
	errs := make([]scriptsSheetRowErr, len(rows))
	seen := make(map[string]bool, len(rows))
	summary := ""
	for i, r := range rows {
		if r == nil {
			continue
		}
		name := strings.TrimSpace(r.name)
		if name == "" {
			errs[i].name = locale.T("sideScriptsNameEmpty")
			if summary == "" {
				summary = locale.T("sideScriptsNameEmpty")
			}
		} else if seen[name] {
			errs[i].name = locale.T("sideScriptsNameDup")
			if summary == "" {
				summary = locale.T("sideScriptsNameDup")
			}
		} else {
			seen[name] = true
		}
		if strings.TrimSpace(r.command) == "" {
			errs[i].command = locale.T("sideScriptsCommandEmpty")
			if summary == "" {
				summary = locale.T("sideScriptsCommandRequired")
			}
		}
		if _, ok := procattr.ParseEnv(r.env); !ok {
			errs[i].env = locale.T("sideScriptsEnvInvalid")
			if summary == "" {
				summary = locale.T("sideScriptsEnvInvalid")
			}
		}
	}
	return errs, summary
}

// scriptsSheetValidation 返回不能保存的原因：名称与命令都不能为空、名称不能重复、环境变量格式须正确。
func scriptsSheetValidation(rows []*scriptsSheetRow) string {
	_, summary := scriptsSheetRowValidation(rows)
	return summary
}

// saveScriptsSheet 把弹窗里的列表写回 mcode 的项目级存储，并刷新标题栏菜单与项目页脚本预览。
func saveScriptsSheet(s *chatState) {
	st := getScriptsSheetState(s)
	st.mu.Lock()
	if !st.open || st.saving || st.loading {
		st.mu.Unlock()
		return
	}
	inSettings := st.inSettings
	if note := scriptsSheetValidation(st.rows); note != "" {
		st.err = note
		st.mu.Unlock()
		invalidateScriptsSheet(s, inSettings)
		return
	}
	// 拷贝一份值快照，避免保存期间继续输入与写盘并发读写同一批行。
	scripts := make([]ProjectScript, len(st.rows))
	for i, r := range st.rows {
		scripts[i] = ProjectScript{
			ID:                  r.id,
			Name:                strings.TrimSpace(r.name),
			Command:             strings.TrimSpace(r.command),
			Symbol:              r.symbol,
			RunOnWorktreeCreate: r.runOnCreate,
			Env:                 r.env,
		}
	}
	threadID := st.threadID
	projectID := st.projectID
	st.saving = true
	st.err = ""
	st.mu.Unlock()
	invalidateScriptsSheet(s, inSettings)

	go func() {
		err := s.client.SetProjectScripts(context.Background(), threadID, scripts)
		st.mu.Lock()
		st.saving = false
		curInSettings := st.inSettings
		if err != nil {
			st.err = locale.T("sideFileSaveFailed", "err", err.Error())
			st.mu.Unlock()
			invalidateScriptsSheet(s, curInSettings)
			return
		}
		st.open = false
		st.inSettings = false
		st.projectID = ""
		st.rows = nil
		st.initial = nil
		st.expandedLocalID = ""
		st.focusNameLocalID = ""
		st.draggingLocalID = ""
		st.dropBeforeLocalID = ""
		st.confirmDiscard = false
		st.mu.Unlock()
		modalDragReset(modalDragScriptsSheet)
		st.publish(s)
		s.setToast(locale.T("sideScriptsSavedToast", "count", len(scripts)))
		if curInSettings {
			if cs := currentSettingsWindowState(); cs != nil {
				invalidateSettingsWindow(cs)
			}
		}
		// 复用标题栏脚本的加载入口刷新菜单里的脚本列表，并同步刷新设置页脚本预览。
		s.loadHeaderScripts(threadID)
		refreshProjectScriptsPreviewAfterSave(s, projectID, threadID)
	}()
}

// renderScriptsSheet 渲染脚本编辑弹窗，由标题栏执行命令按钮调用（菜单关闭时也渲染）。
func renderScriptsSheet(s *chatState) {
	if s == nil {
		return
	}
	st := getScriptsSheetState(s)
	renderScriptsSheetBody(s, st, false)
}

// renderSettingsScriptsSheet 在设置窗口中渲染按项目打开的脚本编辑弹窗。
func renderSettingsScriptsSheet(s *chatState) {
	if s == nil {
		return
	}
	st := getScriptsSheetState(s)
	renderScriptsSheetBody(s, st, true)
}

// scriptsSheetInSettingsOpen 返回设置窗口内是否正打开着脚本编辑弹窗。
func scriptsSheetInSettingsOpen(s *chatState) bool {
	if s == nil {
		return false
	}
	st := getScriptsSheetState(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.open && st.inSettings
}

func scriptsSheetMonoFont(s *chatState) string {
	return branchPopoverMonoFont(s)
}

func scriptsSheetProjectName(s *chatState, projectID, dir string) string {
	if s != nil && projectID != "" {
		s.mu.Lock()
		for _, p := range s.projects {
			if p.ID == projectID {
				name := strings.TrimSpace(p.Name)
				if name == "" && p.Path != "" {
					name = filepath.Base(p.Path)
				}
				s.mu.Unlock()
				return name
			}
		}
		s.mu.Unlock()
	}
	if dir != "" {
		return filepath.Base(dir)
	}
	return ""
}

func renderScriptsSheetBody(s *chatState, st *scriptsSheetState, inSettings bool) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	snapSig := st.ensureSnapSig(s)
	initSnap := snapSig.Peek()
	initOpen := scriptsSheetSnapIsOpen(initSnap, inSettings)
	openSig := ui.NewSignal(initOpen)

	watchChange(func() bool {
		return scriptsSheetSnapIsOpen(snapSig.Get(), inSettings)
	}, func(on, _ bool) {
		if !on {
			modalDragReset(modalDragScriptsSheet)
		}
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	watchChange(openSig.Get, func(on, prev bool) {
		if prev && !on {
			st.mu.Lock()
			stillOpen := st.open && st.inSettings == inSettings
			confirmDiscard := st.confirmDiscard
			st.mu.Unlock()
			if stillOpen && !confirmDiscard {
				closeScriptsSheet(s)
				st.mu.Lock()
				keepOpen := st.open && st.inSettings == inSettings
				st.mu.Unlock()
				if keepOpen {
					openSig.Set(true)
				}
			}
		}
	})

	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragScriptsSheet, PanelKey: "scripts-sheet", PanelLabel: "scripts-sheet", CardKey: "scripts-sheet-card", Label: "scripts-sheet-card", Open: openSig}, func() {
		projectNameMemo := ui.NewMemo(func() string {
			return snapSig.Get().projectName
		})
		contentModeMemo := ui.NewMemo(func() scriptsSheetContentMode {
			snap := snapSig.Get()
			if snap.loading {
				return scriptsSheetModeLoading
			}
			if len(snap.rowIDs) == 0 {
				return scriptsSheetModeEmpty
			}
			return scriptsSheetModeList
		})
		rowIDsMemo := ui.NewMemoFunc(func() []string {
			return snapSig.Get().rowIDs
		}, slices.Equal[[]string])
		footerMemo := ui.NewMemo(func() scriptsSheetFooterView {
			snap := snapSig.Get()
			statusText := locale.T("sideScriptsCount", "count", len(snap.rows))
			statusKind := scriptsSheetStatusNormal
			switch {
			case snap.err != "":
				statusText = snap.err
				statusKind = scriptsSheetStatusErr
			case snap.errSummary != "":
				statusText = snap.errSummary
				statusKind = scriptsSheetStatusErr
			case snap.dirty:
				statusText = locale.T("sideScriptsUnsaved")
				statusKind = scriptsSheetStatusDirty
			}
			saveDisabled := snap.saving || snap.loading || (len(snap.rows) > 0 && snap.errSummary != "")
			return scriptsSheetFooterView{
				statusText:   statusText,
				statusKind:   statusKind,
				saveDisabled: saveDisabled,
			}
		})
		sortableScope := fmt.Sprintf("scripts-sheet-%p", st)

		sheetDim := func() (w, h, minH, maxH float32) {
			sz := winSize.Get()
			maxH = min(scriptsSheetMaxHeight, max(scriptsSheetMinHeight, sz.Height-scriptsSheetWindowHeightInset))
			minH = min(scriptsSheetMinHeight, maxH)
			w, h = modalResizeSize(modalDragScriptsSheet, scriptsSheetDefaultWidth, minH, 360, scriptsSheetMinHeight, sz.Width, sz.Height)
			return w, h, minH, maxH
		}
		ui.Column().Style(
			style.Width(func() float32 { w, _, _, _ := sheetDim(); return w }),
			style.MinHeight(func() float32 { _, _, minH, _ := sheetDim(); return minH }),
			style.MaxHeight(func() float32 { _, _, _, maxH := sheetDim(); return maxH }),
			style.Height(func() style.Length {
				_, h, _, _ := sheetDim()
				if modalResizeUserHeight(modalDragScriptsSheet) {
					return style.Length(h)
				}
				return style.Auto
			}),
		).Children(func() {
			// 标题行同时是弹窗的拖拽把手。
			modalDragHandle(modalDragScriptsSheet, ui.Row().Key("scripts-sheet-header").
				Style(style.Width(style.Fill), style.Padding(Space4, Space5), style.Align(style.Center), style.Gap(Space3), style.NoShrink(true)).
				Children(func() {
					ui.Row().Key("scripts-sheet-header-left").
						Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							ui.Text(locale.T("sideScriptsTitle")).
								Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true))
							ui.Dynamic(func() {
								if projectName := projectNameMemo.Get(); projectName != "" {
									Badge("scripts-sheet-project-badge", projectName, ToneNeutral)
								}
							})
						})
					IconButton(IconButtonProps{
						Key:     "scripts-sheet-close",
						Icon:    IconX(),
						Label:   locale.T("commonClose"),
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: func() {
							closeScriptsSheet(s)
						},
					}).Style(style.NoShrink(true))
				}))
			ui.Box().Key("scripts-sheet-head-rule").Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.NoShrink(true))

			ui.ScrollView().Key("scripts-sheet-scroll").
				Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
				Children(func() {
					ui.Column().Key("scripts-sheet-content").
						Style(style.Width(style.Fill), style.Padding(Space4, Space5), style.Gap(Space3)).
						Children(func() {
							ui.Dynamic(func() {
								switch contentModeMemo.Get() {
								case scriptsSheetModeLoading:
									ui.Row().Key("scripts-sheet-loading-wrap").
										Style(style.Width(style.Fill), style.Padding(Space4, 0), style.Align(style.Center)).
										Children(func() {
											LoadingIndicator("scripts-sheet-loading", locale.T("sideScriptsLoading"), IconSM, ThemeSecondaryText())
										})
								case scriptsSheetModeEmpty:
									ui.Column().Key("scripts-sheet-empty-card").
										Style(style.Width(style.Fill), style.Padding(Space7, Space5), style.Radius(RadiusMD), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.BorderStyle(style.Dashed), style.Align(style.Center), style.Gap(Space3)).
										Children(func() {
											ui.Row().Key("scripts-sheet-empty-icon").
												Style(style.Width(scriptsSheetEmptyIconBoxSize), style.Height(scriptsSheetEmptyIconBoxSize), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08)), style.Justify(style.Center), style.Align(style.Center)).
												Children(func() {
													ui.Icon(IconTerminal()).Style(style.Width(IconLG), style.Height(IconLG), style.TextColor(ThemeTertiaryText))
												})
											ui.Text(locale.T("sideScriptsEmpty")).
												Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
											Button(ButtonOpts{
												Icon:    IconPlus(),
												Text:    locale.T("sideScriptsAdd"),
												Label:   locale.T("sideScriptsAdd"),
												Variant: ButtonSecondary,
												Size:    ControlSM,
												OnClick: func() {
													addScriptsSheetRow(s)
												},
											}).Key("scripts-sheet-empty-add")
										})
								case scriptsSheetModeList:
									listBox := ui.Column().Key("scripts-sheet-list").
										Style(style.Width(style.Fill), style.Radius(RadiusMD), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Overflow(style.Clip))
									SortableTarget(listBox, sortableScope, "", nil, func(draggedID string) {
										st.mu.Lock()
										before := st.dropBeforeLocalID
										st.dropBeforeLocalID = ""
										st.draggingLocalID = ""
										st.mu.Unlock()
										st.publish(s)
										if before != "" && before != draggedID {
											moveScriptsSheetRow(s, draggedID, before)
										}
									})
									listBox.Children(func() {
										ui.For(rowIDsMemo, func(localID string) string { return localID }, func(localID string) {
											renderScriptsSheetRow(s, st, snapSig, sortableScope, localID)
										})
										ui.Box().Key("scripts-sheet-add-divider").
											Style(style.Height(Hairline), style.Width(style.Fill), style.Background(style.Palette.Text.Alpha(0.10)))
										addRow := ui.ButtonBase().Key("scripts-sheet-add").
											Group().
											Style(
												style.Width(style.Fill),
												style.Height(scriptsSheetAddRowHeight),
												style.Padding(0, Space4),
												style.Gap(Space2),
												style.Align(style.Center),
												style.Justify(style.Start),
												style.Cursor(style.CursorPointer),
												style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
											).Label(locale.T("sideScriptsAdd"))
										focusRing(addRow)
										addRow.OnClick(func() {
											addScriptsSheetRow(s)
										})
										addRow.Children(func() {
											ui.Icon(IconPlus()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.GroupHover(style.TextColor(style.Palette.Accent)))
											ui.Text(locale.T("sideScriptsAdd")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.GroupHover(style.TextColor(style.Palette.Accent)))
										})
									})
								}
							})
						})
				})

			ui.Box().Key("scripts-sheet-footer-rule").Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.NoShrink(true))
			ui.Row().Key("scripts-sheet-footer").
				Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Align(style.Center), style.Gap(Space3), style.NoShrink(true)).
				Children(func() {
					ui.Text(func() string {
						return footerMemo.Get().statusText
					}).Style(
						style.FontSize(uiFontBind(TypeFootnote)),
						style.TextColor(func() style.Color {
							switch footerMemo.Get().statusKind {
							case scriptsSheetStatusErr:
								return ThemeDanger()
							case scriptsSheetStatusDirty:
								return ThemeWarning()
							default:
								return ThemeTertiaryText()
							}
						}),
						style.Grow(1),
						style.MinWidth(0),
						style.SingleLine(true),
					)

					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Label:   locale.T("sideScriptsCancelEdit"),
						Variant: ButtonSecondary,
						OnClick: func() {
							closeScriptsSheet(s)
						},
					}).Key("scripts-sheet-cancel")
					Button(ButtonOpts{
						Text:     locale.T("commonSave"),
						Label:    locale.T("sideScriptsSaveLabel"),
						Disabled: func() bool { return footerMemo.Get().saveDisabled },
						Variant:  ButtonPrimary,
						OnClick: func() {
							saveScriptsSheet(s)
						},
					}).Key("scripts-sheet-save")
				})
		})
		modalResizeGripsMin(modalDragScriptsSheet, scriptsSheetDefaultWidth, scriptsSheetMinHeight, 360, scriptsSheetMinHeight)
	})

	confirmDiscardSig := ui.NewSignal(initOpen && initSnap.confirmDiscard)
	watchChange(func() bool {
		snap := snapSig.Get()
		return scriptsSheetSnapIsOpen(snap, inSettings) && snap.confirmDiscard
	}, func(on, _ bool) {
		if confirmDiscardSig.Peek() != on {
			confirmDiscardSig.Set(on)
		}
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:             "scripts-sheet-discard-confirm",
		Open:            confirmDiscardSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("sideScriptsDiscardTitle"),
		Body:            locale.T("sideScriptsDiscardBody"),
		ConfirmLabel:    locale.T("sideScriptsDiscardConfirm"),
		CancelLabel:     locale.T("sideScriptsContinueEdit"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			forceCloseScriptsSheet(s)
		},
		OnCancel: func() {
			st.mu.Lock()
			st.confirmDiscard = false
			curInSettings := st.inSettings
			st.mu.Unlock()
			invalidateScriptsSheet(s, curInSettings)
		},
	})
}

func renderScriptsDropIndicator(key string) {
	ui.Box().Key(key).
		Style(style.Width(style.Fill), style.Height(Space0), style.Background(style.Palette.Accent))
}

func renderScriptsSheetTextInput(key string, sig *ui.Signal[string], label, placeholder, monoFont string, autoFocus bool) ui.Element {
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	winActive := ui.Current().WindowActive()
	row := ui.Row().Key(key+"-wrap").
		Style(style.Width(style.Fill), style.Height(ControlMD), style.Radius(RadiusMD), style.Padding(0, Space3), style.Align(style.Center), style.Background(ThemeSurfaceRaised), style.BorderWidth(Hairline), style.BorderColor(func() style.Color {
			return inputBorderColor(focused.Get(), hovered.Get(), false, winActive.Get(), inputColors{
				border: ThemeBorder(),
				strong: ThemeOverlay(0.22),
				accent: ThemeAccent(),
			})
		})).OnHover(hovered.Set)

	var in *ui.TextInputElement
	var inEl ui.Element
	row.Children(func() {
		in = ui.TextInput(sig)
		in.Placeholder(placeholder)
		if autoFocus {
			in.AutoFocus()
		}
		inEl = in.Key(key)
		inAttrs := []style.Attr{
			style.PlaceholderColor(ThemeTertiaryText),
			style.TextColor(style.Palette.Text),
			style.Background(style.Transparent),
			style.BorderColor(style.Transparent),
			style.Padding(0),
			style.Grow(1),
			style.FontSize(uiFontBind(TypeBody)),
		}
		if monoFont != "" {
			inAttrs = append(inAttrs, style.Font(monoFont), style.FontSize(uiFontBind(TypeCode)))
		}
		inEl.Style(inAttrs...)
		if label != "" {
			inEl.Label(label)
		}
		in.OnFocus(focused.Set)
	})
	row.OnClick(func() {
		if in != nil {
			in.Focus()
		}
	})
	return inEl
}

// renderScriptsSheetRow 渲染脚本弹窗里的一行：收起态为把手 + 名称/等宽命令 + hover 删除按钮，点击展开手风琴编辑。
func renderScriptsSheetRow(s *chatState, st *scriptsSheetState, snapSig *ui.Signal[scriptsSheetSnapshot], sortableScope, localID string) {
	if localID == "" {
		return
	}
	if scriptsSheetRowRenderHook != nil {
		scriptsSheetRowRenderHook()
	}
	monoFont := scriptsSheetMonoFont(s)
	initRow, _, _, _ := scriptsSheetRowFromSnap(snapSig.Peek(), localID)

	rowSnapMemo := ui.NewMemo(func() scriptsSheetRowSnap {
		snap := snapSig.Get()
		r, err, notFirst, found := scriptsSheetRowFromSnap(snap, localID)
		return scriptsSheetRowSnap{
			row:      r,
			err:      err,
			expanded: snap.expandedLocalID == localID,
			notFirst: notFirst,
			found:    found,
		}
	})
	expandedFn := func() bool {
		return rowSnapMemo.Get().expanded
	}

	nameSig := ui.NewSignal(initRow.name)
	cmdSig := ui.NewSignal(initRow.command)
	envSig := ui.NewSignal(initRow.env)
	runSig := ui.NewSignal(initRow.runOnCreate)

	watchChange(nameSig.Get, func(v, _ string) {
		st.mu.Lock()
		changed := false
		if idx := scriptsSheetRowIndexByLocalIDLocked(st, localID); idx >= 0 && st.rows[idx].name != v {
			st.rows[idx].name = v
			changed = true
		}
		st.mu.Unlock()
		if changed {
			st.publish(s)
		}
	})
	watchChange(cmdSig.Get, func(v, _ string) {
		st.mu.Lock()
		changed := false
		if idx := scriptsSheetRowIndexByLocalIDLocked(st, localID); idx >= 0 && st.rows[idx].command != v {
			st.rows[idx].command = v
			changed = true
		}
		st.mu.Unlock()
		if changed {
			st.publish(s)
		}
	})
	watchChange(envSig.Get, func(v, _ string) {
		st.mu.Lock()
		changed := false
		if idx := scriptsSheetRowIndexByLocalIDLocked(st, localID); idx >= 0 && st.rows[idx].env != v {
			st.rows[idx].env = v
			changed = true
		}
		st.mu.Unlock()
		if changed {
			st.publish(s)
		}
	})
	watchChange(runSig.Get, func(v, _ bool) {
		st.mu.Lock()
		changed := false
		if idx := scriptsSheetRowIndexByLocalIDLocked(st, localID); idx >= 0 && st.rows[idx].runOnCreate != v {
			st.rows[idx].runOnCreate = v
			changed = true
		}
		curInSettings := st.inSettings
		st.mu.Unlock()
		if changed {
			invalidateScriptsSheet(s, curInSettings)
		}
	})
	watchChange(func() scriptsSheetRow {
		return rowSnapMemo.Get().row
	}, func(r, _ scriptsSheetRow) {
		if r.localID == "" {
			return
		}
		if nameSig.Peek() != r.name {
			nameSig.Set(r.name)
		}
		if cmdSig.Peek() != r.command {
			cmdSig.Set(r.command)
		}
		if envSig.Peek() != r.env {
			envSig.Set(r.env)
		}
		if runSig.Peek() != r.runOnCreate {
			runSig.Set(r.runOnCreate)
		}
	})

	dropTargetSig := ui.NewSignal(false)
	wasDraggingSig := ui.NewSignal(false)
	item := ui.Column().Key("scripts-sheet-row-"+localID).
		Style(
			style.Width(style.Fill),
			style.When(wasDraggingSig.Get, style.Opacity(KanbanDragSourceOpacity)),
		)
	SortableTarget(item, sortableScope, localID, func(draggedID string, over bool) {
		if draggedID == localID {
			dropTargetSig.Set(false)
			return
		}
		dropTargetSig.Set(over)
		if over {
			st.mu.Lock()
			st.dropBeforeLocalID = localID
			st.mu.Unlock()
			st.publish(s)
		}
	}, func(droppedID string) {
		dropTargetSig.Set(false)
		st.mu.Lock()
		st.dropBeforeLocalID = ""
		st.draggingLocalID = ""
		st.mu.Unlock()
		st.publish(s)
		moveScriptsSheetRow(s, droppedID, localID)
	})

	item.Children(func() {
		ui.Show(func() bool {
			return rowSnapMemo.Get().notFirst
		}, func() {
			ui.Box().Key("scripts-sheet-divider-"+localID).
				Style(style.Height(Hairline), style.Width(style.Fill), style.Background(style.Palette.Text.Alpha(0.10)))
		})
		ui.Show(dropTargetSig.Get, func() {
			renderScriptsDropIndicator("scripts-sheet-drop-top-" + localID)
		})

		summaryHovered := ui.NewSignal(false)
		summary := ui.Row().Key("scripts-sheet-row-summary-"+localID).
			Style(
				style.Width(style.Fill),
				style.MinHeight(scriptsSheetRowMinHeight),
				style.Padding(Space3, Space4),
				style.Gap(Space3),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
				style.When(expandedFn, style.Background(style.Palette.Text.Alpha(0.08))),
			).OnHover(summaryHovered.Set)

		gripHovered := ui.NewSignal(false)
		gripDragging := ui.NewSignal(false)
		delHovered := ui.NewSignal(false)
		delPressed := ui.NewSignal(false)

		summary.OnClick(func() {
			if gripHovered.Peek() || gripDragging.Peek() || delHovered.Peek() || delPressed.Peek() {
				return
			}
			toggleScriptsSheetRow(s, localID)
		})

		summary.Children(func() {
			grip := ui.Row().Key("scripts-sheet-grip-"+localID).
				Style(
					style.Width(scriptsSheetDragHandleWidth),
					style.Height(ControlSM),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Cursor(style.CursorGrab),
					style.NoShrink(true),
					style.Opacity(func() float32 {
						if gripHovered.Get() || expandedFn() || summaryHovered.Get() {
							return 1
						}
						return scriptsSheetDragHandleRestOpacity
					}),
				).Label(func() string {
				if name := strings.TrimSpace(nameSig.Get()); name != "" {
					return locale.T("sideScriptsReorderNamed", "name", name)
				}
				return locale.T("sideScriptsReorder")
			}).
				Tooltip(locale.T("sideScriptsReorder")).
				OnHover(gripHovered.Set)

			SortableSource(grip, sortableScope, localID)
			grip.OnDragging(func(dragging bool) {
				gripDragging.Set(dragging)
				wasDraggingSig.Set(dragging)
				st.mu.Lock()
				if dragging {
					st.draggingLocalID = localID
				} else if st.draggingLocalID == localID {
					st.draggingLocalID = ""
				}
				st.mu.Unlock()
				st.publish(s)
			})
			grip.Children(func() {
				ui.Icon(iconQueueGrip).Style(
					style.Width(IconSM),
					style.Height(IconSM),
					style.TextColor(func() style.Color {
						if gripHovered.Get() || expandedFn() || summaryHovered.Get() {
							return ThemeSecondaryText()
						}
						return ThemeTertiaryText()
					}),
				)
			})

			ui.Column().Key("scripts-sheet-row-main-"+localID).
				Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
				Children(func() {
					ui.Row().Key("scripts-sheet-row-top-"+localID).
						Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							ui.Text(func() string {
								if d := strings.TrimSpace(nameSig.Get()); d != "" {
									return d
								}
								return locale.T("sideScriptsUnnamed")
							}).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true))
							ui.Show(runSig.Get, func() {
								Badge("scripts-sheet-wt-"+localID, locale.T("sideScriptsRunOnWorktreeBadge"), ToneAccent)
							})
							ui.Show(func() bool {
								err := rowSnapMemo.Get().err
								return err.name != "" || err.command != "" || err.env != ""
							}, func() {
								Badge("scripts-sheet-err-badge-"+localID, locale.T("sideScriptsIncompleteBadge"), ToneDanger)
							})
						})
					ui.Text(func() string {
						if d := strings.TrimSpace(cmdSig.Get()); d != "" {
							return d
						}
						return locale.T("sideScriptsNoCommand")
					}).Style(
						style.Font(monoFont),
						style.FontSize(uiFontBind(TypeCode)),
						style.TextColor(func() style.Color {
							if strings.TrimSpace(cmdSig.Get()) == "" {
								return ThemeTertiaryText()
							}
							return ThemeSecondaryText()
						}),
						style.SingleLine(true),
					)
				})

			ui.Row().Key("scripts-sheet-row-actions-"+localID).
				Style(style.Align(style.Center), style.Gap(Space1), style.NoShrink(true)).
				Children(func() {
					delWrap := ui.Box().Key("scripts-sheet-remove-wrap-"+localID).
						Style(
							style.Width(ControlSM),
							style.Height(ControlSM),
							style.NoShrink(true),
							style.Opacity(func() float32 {
								if summaryHovered.Get() || (summary.Valid() && summary.FocusWithin()) || expandedFn() {
									return 1
								}
								return 0
							}),
						)
					delWrap.Children(func() {
						delFg := func() style.Color {
							if delPressed.Get() || delHovered.Get() {
								return ThemeDanger()
							}
							return ThemeSecondaryText()
						}
						delBtn := ui.ButtonBase().Key("scripts-sheet-remove-"+localID).
							Style(
								style.Width(ControlSM),
								style.Height(ControlSM),
								style.Radius(RadiusSM),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Background(func() style.Color {
									switch {
									case delPressed.Get():
										return ThemeDanger().Alpha(dangerPressAlpha)
									case delHovered.Get():
										return ThemeDanger().Alpha(dangerHoverAlpha)
									default:
										return style.Transparent
									}
								}),
							).Label(locale.T("sideScriptsDelete")).
							Tooltip(locale.T("sideScriptsDelete")).
							OnHover(delHovered.Set).
							OnPointer(func(ev ui.PointerEvent) {
								switch ev.Kind {
								case ui.PointerPress:
									delPressed.Set(true)
								case ui.PointerRelease, ui.PointerCancel:
									delPressed.Set(false)
								}
							})
						focusRing(delBtn)
						delBtn.OnClick(func() {
							removeScriptsSheetRow(s, localID)
						})
						delBtn.Children(func() {
							ui.Icon(IconTrash2()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(func() style.Color { return delFg() }))
						})
					})
					ui.Show(expandedFn, func() {
						ui.Icon(IconChevronDown()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText))
					}, func() {
						ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText))
					})
				})
		})

		ui.Show(expandedFn, func() {
			st.mu.Lock()
			focusName := st.focusNameLocalID == localID
			if focusName {
				st.focusNameLocalID = ""
			}
			st.mu.Unlock()

			ui.Column().Key("scripts-sheet-editor-"+localID).
				Style(
					style.Width(style.Fill),
					style.Padding(Space3, Space4, Space4, Space4),
					style.Gap(Space3),
					style.Background(ThemeSurfaceCanvas),
					style.BorderColor(ThemeHairline),
					style.BorderWidth(Hairline, 0, 0, 0),
					motionCollapse(),
				).
				Children(func() {
					ui.Column().Key("scripts-sheet-name-group-"+localID).Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
						nameLabel := ui.Text(locale.T("sideScriptsNameLabel")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
						nameIn := renderScriptsSheetTextInput("scripts-sheet-name-"+localID, nameSig, "scripts-sheet-name-input", locale.T("sideScriptsNamePlaceholder"), "", focusName)
						nameIn.LabelledBy(nameLabel)
						ui.Show(func() bool { return rowSnapMemo.Get().err.name != "" }, func() {
							ui.Text(func() string { return rowSnapMemo.Get().err.name }).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
						})
					})
					ui.Column().Key("scripts-sheet-cmd-group-"+localID).Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
						cmdLabel := ui.Text(locale.T("sideScriptsCommandLabel")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
						cmdIn := renderScriptsSheetTextInput("scripts-sheet-command-"+localID, cmdSig, locale.T("sideScriptsCommandA11y"), locale.T("sideScriptsCommandPlaceholder"), monoFont, false)
						cmdIn.LabelledBy(cmdLabel)
						ui.Show(func() bool { return rowSnapMemo.Get().err.command != "" }, func() {
							ui.Text(func() string { return rowSnapMemo.Get().err.command }).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
						})
					})
					ui.Column().Key("scripts-sheet-env-group-"+localID).Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
						envLabel := ui.Text(locale.T("sideScriptsEnvLabel")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
						TextField(TextFieldProps{
							Key:         "scripts-sheet-env-" + localID,
							Value:       envSig,
							Label:       locale.T("sideScriptsEnvA11y"),
							Placeholder: "KEY=VALUE",
							Multiline:   true,
							MinLines:    2,
							MaxLines:    6,
							FillWidth:   true,
						}).Style(style.Font(monoFont), style.FontSize(uiFontBind(TypeCode))).LabelledBy(envLabel)
						ui.Show(func() bool { return rowSnapMemo.Get().err.env != "" }, func() {
							ui.Text(func() string { return rowSnapMemo.Get().err.env }).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
						})
					})
					ui.Row().Key("scripts-sheet-row-flags-"+localID).
						Style(style.Width(style.Fill), style.Padding(Space1, 0, 0, 0), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space3)).
						Children(func() {
							ui.Text(locale.T("sideScriptsRunOnCreate")).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text))
							Switch("scripts-sheet-run-on-create-"+localID, runSig, locale.T("sideScriptsRunOnCreateToggle"), nil)
						})
				})
		})
	})
}
