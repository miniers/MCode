package mcodeui

import (
	"context"
	"math"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 文件树与内容并排所需的最小右栏宽度，以及树导航的默认宽度与调整范围。
// 窄于阈值时树与内容二选一，由返回按钮切换。
const (
	fileTreeSplitMinWidth      float32 = 560
	fileTreeNavWidth           float32 = 200
	fileTreeNavMinWidth        float32 = 160
	fileTreeNavMaxWidth        float32 = 360
	fileTreeNavContentMinWidth float32 = 320
	fileTreeNavHandleKey               = "file-manager-nav-handle"
	fileTreeNavHandleLabel             = "调整文件导航宽度"
	fileTreeSelectionBarHeight float32 = 34
	fileTreeSelectionBottomPad float32 = 48
	fileTreeEnterWindow                = 2 * DurBase
	fileTreeDoubleClickWindow          = 500 * time.Millisecond
)

// fileTreeState 是文件面板的树导航状态，只由 UI 线程读写；
// 字段的读写统一用 fileManagerMu 保护，后台加载结果不能在锁外回填。
type fileTreeState struct {
	open        *ui.Set[string]
	outlineGen  uint64
	selected    int
	selectedKey *ui.Signal[string]
	selection   *ui.Set[string]

	// children 按目录缓存过滤后可见且排好序的子路径；rawChildren 保留过滤前全量路径，
	// 便于切换「显示忽略的文件」时不重新读盘；nil 表示未加载，空切片表示空目录。
	children    map[string][]string
	rawChildren map[string][]string
	entries     map[string]FileEntry
	loading     map[string]bool
	stale       map[string]bool
	dirGen      map[string]int
	gen         int

	// 恢复偏好：展开路径在目录真正加载并确认存在后才写入 open。
	restoreExpanded map[string]bool
	restoreActive   string
	restoreAnchor   string

	// pendingOpen 是恢复时发现的活动文件，等下一帧由 UI 线程打开。
	pendingOpen string
	// anchor 是树当前首行路径，用于会话切换后恢复滚动位置（不保存像素）。
	anchor string

	rootTruncated bool
	// rowBuilds 只用于测试：一帧里 Tree 实际构建的行数。
	rowBuilds int

	// 入场窗口：记录刚展开的目录路径与时刻，只给窗口内首次挂载的直接子行播放展开动效。
	enterDir     string
	enterAt      time.Time
	enterMounted map[string]struct{}

	// git 是路径到 Git 改动状态的缓存，只显示文件行，不汇总到目录。
	git         map[string]GitChangedFile
	gitLoaded   bool
	gitTried    bool
	gitErr      string
	gitTriedGen uint64
	gitSeq      int
	gitRev      uint64

	// onlyChanged 打开时用 Git 改动列表生成独立树；changedOpen 与完整树状态互不影响。
	onlyChanged             bool
	changedOpen             *ui.Set[string]
	changedOpenPendingReset bool
	changedOpenPendingDirs  []string
	changedSig              string
	changedSelected         int
	changedSelectedKey      *ui.Signal[string]
	changedSelection        *ui.Set[string]
	changedCacheRev         uint64
	changedCacheSort        fileTreeSort
	changedCacheHideIgnored bool
	changedCacheOK          bool
	changedRoots            []string
	changedChildren         map[string][]string
	changedEntries          map[string]FileEntry

	focusPending     bool
	wasFocused       bool
	selectAllPending bool
	lastTreeOnlyInit bool
	lastTreeOnly     bool

	sort        fileTreeSort
	navWidth    float32
	hideIgnored bool
	revealPath  string

	dragHoverDir     string
	dragHoverStarted time.Time
	dragHoverCancel  func()
	dragInvalidPaths map[string]bool

	pointerActivating bool
	skipNextClickPath string
	lastClickDirPath  string
	lastClickDirAt    time.Time

	uiCtx           *ui.Context
	treeEl          *ui.TreeElement[string, string]
	changedTreeEl   *ui.TreeElement[string, string]
	navRev          *ui.Signal[uint64]
	treeRev         *ui.Signal[uint64]
	onlyChangedSig  *ui.Signal[bool]
	sortSig         *ui.Signal[fileTreeSort]
	hideIgnoredSig  *ui.Signal[bool]
	focusPendingSig *ui.Signal[bool]
	navWidthSig     *ui.Signal[float32]
}

// ensureFileTreeLocked 初始化树状态；调用方持 fileManagerMu。
func ensureFileTreeLocked(st *fileManagerState) *fileTreeState {
	if st.tree != nil {
		return st.tree
	}
	tree := &fileTreeState{
		open:               ui.NewSet[string](),
		outlineGen:         1,
		selectedKey:        ui.NewSignal(""),
		selection:          ui.NewSet[string](),
		changedOpen:        ui.NewSet[string](),
		changedSelectedKey: ui.NewSignal(""),
		changedSelection:   ui.NewSet[string](),
		children:           make(map[string][]string),
		rawChildren:        make(map[string][]string),
		entries:            make(map[string]FileEntry),
		loading:            make(map[string]bool),
		stale:              make(map[string]bool),
		dirGen:             make(map[string]int),
		restoreExpanded:    make(map[string]bool),
		navRev:             ui.NewSignal[uint64](1),
		treeRev:            ui.NewSignal[uint64](1),
		onlyChangedSig:     ui.NewSignal(false),
		sortSig:            ui.NewSignal(fileTreeSort{}),
		hideIgnoredSig:     ui.NewSignal(false),
		focusPendingSig:    ui.NewSignal(false),
		navWidthSig:        ui.NewSignal(float32(0)),
	}
	st.tree = tree
	return tree
}

// fileTreeBumpOutlineGenLocked 递增树代次；调用方持 fileManagerMu。
func fileTreeBumpOutlineGenLocked(tree *fileTreeState) {
	if tree == nil {
		return
	}
	tree.outlineGen++
	if tree.outlineGen == 0 {
		tree.outlineGen = 1
	}
}

// fileTreeFlushChangedOpen 将延后记录的「只看改动」默认展开目录同步到 changedOpen。
func fileTreeFlushChangedOpen(tree *fileTreeState) {
	if tree == nil {
		return
	}
	fileManagerMu.Lock()
	reset := tree.changedOpenPendingReset
	openDirs := tree.changedOpenPendingDirs
	tree.changedOpenPendingReset = false
	tree.changedOpenPendingDirs = nil
	openSet := tree.changedOpen
	if reset && openSet == nil {
		openSet = ui.NewSet[string]()
		tree.changedOpen = openSet
	}
	fileManagerMu.Unlock()
	if !reset || openSet == nil {
		return
	}
	openSet.Clear()
	for _, dir := range openDirs {
		openSet.Add(dir)
	}
}

// fileTreeBindContextLocked 首次绑定窗口上下文时设置 tree.uiCtx，并将未绑定期间累积的状态变化投递到主线程。
// 调用方持 fileManagerMu。
func fileTreeBindContextLocked(tree *fileTreeState, c *ui.Context) {
	if tree == nil || c == nil {
		return
	}
	prev := tree.uiCtx
	tree.uiCtx = c
	if prev == c {
		return
	}
	stale := (tree.treeRev != nil && tree.treeRev.Peek() != tree.outlineGen) ||
		(tree.navRev != nil && tree.navRev.Peek() != tree.outlineGen) ||
		(tree.onlyChangedSig != nil && tree.onlyChangedSig.Peek() != tree.onlyChanged) ||
		(tree.sortSig != nil && tree.sortSig.Peek() != tree.sort) ||
		(tree.hideIgnoredSig != nil && tree.hideIgnoredSig.Peek() != tree.hideIgnored) ||
		(tree.focusPending && tree.focusPendingSig != nil && !tree.focusPendingSig.Peek()) ||
		(tree.navWidthSig != nil && tree.navWidthSig.Peek() != tree.navWidth)
	if stale {
		fileTreePrepareNotifyLocked(tree)()
	}
}

// fileTreePrepareNotifyLocked 返回解锁后在 UI 线程同步响应式信号的回调；调用方持 fileManagerMu。
// 未绑定窗口上下文时跳过信号写入，避免后台 goroutine 并发写响应式图；视图挂载绑定上下文后会补同步。
func fileTreePrepareNotifyLocked(tree *fileTreeState) func() {
	if tree == nil {
		return func() {}
	}
	c := tree.uiCtx
	if c == nil {
		return func() {}
	}
	gen := tree.outlineGen
	onlyChanged := tree.onlyChanged
	sortCfg := tree.sort
	hideIgnored := tree.hideIgnored
	focusPending := tree.focusPending
	navWidth := tree.navWidth
	apply := func() {
		if onlyChanged {
			fileManagerMu.Lock()
			if tree.onlyChanged {
				fileTreeChangedRowsLocked(tree)
			}
			fileManagerMu.Unlock()
		}
		fileTreeFlushChangedOpen(tree)
		if tree.treeRev != nil {
			tree.treeRev.Set(gen)
		}
		if tree.navRev != nil {
			tree.navRev.Set(gen)
		}
		if tree.onlyChangedSig != nil {
			tree.onlyChangedSig.Set(onlyChanged)
		}
		if tree.sortSig != nil {
			tree.sortSig.Set(sortCfg)
		}
		if tree.hideIgnoredSig != nil {
			tree.hideIgnoredSig.Set(hideIgnored)
		}
		if focusPending && tree.focusPendingSig != nil {
			tree.focusPendingSig.Set(true)
		}
		if tree.navWidthSig != nil {
			tree.navWidthSig.Set(navWidth)
		}
	}
	return func() {
		c.Post(apply)
	}
}

// fileTreeActiveOpenLocked 返回当前视图（普通树或只看改动）的展开集合；调用方持 fileManagerMu。
func fileTreeActiveOpenLocked(tree *fileTreeState) *ui.Set[string] {
	if tree.onlyChanged {
		if tree.changedOpen == nil {
			tree.changedOpen = ui.NewSet[string]()
		}
		return tree.changedOpen
	}
	if tree.open == nil {
		tree.open = ui.NewSet[string]()
	}
	return tree.open
}

// fileTreeActiveSelectionLocked 返回当前视图的选区集合、焦点路径信号与焦点下标；调用方持 fileManagerMu。
func fileTreeActiveSelectionLocked(tree *fileTreeState) (*ui.Set[string], *ui.Signal[string], *int) {
	if tree.onlyChanged {
		if tree.changedSelection == nil {
			tree.changedSelection = ui.NewSet[string]()
		}
		if tree.changedSelectedKey == nil {
			tree.changedSelectedKey = ui.NewSignal("")
		}
		return tree.changedSelection, tree.changedSelectedKey, &tree.changedSelected
	}
	if tree.selection == nil {
		tree.selection = ui.NewSet[string]()
	}
	if tree.selectedKey == nil {
		tree.selectedKey = ui.NewSignal("")
	}
	return tree.selection, tree.selectedKey, &tree.selected
}

// fileTreeVisiblePathsLocked 按显示顺序返回当前视图的所有可见行路径；调用方持 fileManagerMu。
func fileTreeVisiblePathsLocked(tree *fileTreeState) []string {
	if tree == nil {
		return nil
	}
	open := fileTreeActiveOpenLocked(tree)
	var roots []string
	var childrenMap map[string][]string
	if tree.onlyChanged {
		roots, childrenMap, _ = fileTreeChangedRowsLocked(tree)
	} else {
		roots = tree.children[""]
		childrenMap = tree.children
	}
	var out []string
	var walk func(items []string)
	walk = func(items []string) {
		for _, p := range items {
			out = append(out, p)
			if open.PeekHas(p) {
				if kids := childrenMap[p]; len(kids) > 0 {
					walk(kids)
				}
			}
		}
	}
	walk(roots)
	return out
}

// fileTreeDragPayloadFromRows 根据可见行路径切片与行号构造拖拽载荷。
func fileTreeDragPayloadFromRows(s *chatState, threadID string, visible []string, rows []int) (fileTreeDragPayload, bool) {
	if s == nil || threadID == "" || len(rows) == 0 {
		return fileTreeDragPayload{}, false
	}
	ref := inspectorFileReference(s, threadID, "", 0, 0)
	payload := fileTreeDragPayload{ThreadID: threadID, Identity: ref.Identity}
	st := getFileManagerState(s)
	if st == nil {
		return payload, false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.threadID != threadID || st.tree == nil {
		return payload, false
	}
	tree := st.tree
	for _, row := range rows {
		if row < 0 || row >= len(visible) {
			continue
		}
		path := visible[row]
		if path == "" || !fileTreePathAllowedLocked(tree, path) {
			continue
		}
		payload.Paths = append(payload.Paths, path)
	}
	return payload, len(payload.Paths) > 0
}

// fileTreeDragLabelFromRows 返回拖拽行的浮标文案：单项为文件名，多项为数量。
func fileTreeDragLabelFromRows(s *chatState, threadID string, visible []string, rows []int) string {
	payload, ok := fileTreeDragPayloadFromRows(s, threadID, visible, rows)
	if !ok || len(payload.Paths) == 0 {
		return ""
	}
	if len(payload.Paths) == 1 {
		return fileManagerTabName(payload.Paths[0])
	}
	return locale.T("sideFileDragItemsCount", "count", len(payload.Paths))
}

// fileTreeSeedPreference 把持久化偏好挂到树状态上。目录是否仍存在要等加载后确认，
// 所以这里只记录，不直接写 outline.Open。
func fileTreeSeedPreference(st *fileManagerState, pref InspectorPreference) {
	if st == nil {
		return
	}
	tree := ensureFileTreeLocked(st)
	if len(pref.FileExpanded) > 0 {
		tree.restoreExpanded = make(map[string]bool, len(pref.FileExpanded))
		for _, path := range pref.FileExpanded {
			tree.restoreExpanded[path] = true
		}
	}
	tree.restoreActive = pref.FileActive
	tree.restoreAnchor = pref.FileAnchor
	tree.anchor = pref.FileAnchor
	tree.sort = fileTreeSort{
		Field:     normalizeFileSortField(pref.FileSort),
		Desc:      pref.FileSortDesc,
		DirsMixed: pref.FileDirsMixed,
	}
	tree.navWidth = pref.FileNavWidth
	tree.hideIgnored = pref.FileHideIgnored
}

// fileTreeAncestors 返回从根到 dir 的所有目录路径，根为空串。
func fileTreeAncestors(dir string) []string {
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if dir == "" {
		return []string{""}
	}
	parts := strings.Split(dir, "/")
	paths := make([]string, 0, len(parts)+1)
	paths = append(paths, "")
	current := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
		paths = append(paths, current)
	}
	return paths
}

// fileTreeLoadDir 异步加载一个目录；同一目录正在加载时不重复请求，
// 回包按会话与目录代次校验，旧结果直接丢弃。
func (s *chatState) fileTreeLoadDir(threadID, dir string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	if threadID == "" || st.threadID != threadID {
		fileManagerMu.Unlock()
		return
	}
	if tree.loading[dir] || (tree.children[dir] != nil && !tree.stale[dir]) {
		fileManagerMu.Unlock()
		return
	}
	delete(tree.stale, dir)
	tree.dirGen[dir]++
	dirGen := tree.dirGen[dir]
	sessionGen := tree.gen
	tree.loading[dir] = true
	fileTreeBumpOutlineGenLocked(tree)
	uiCtx := tree.uiCtx
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	notify()

	go func(tid, sub string, gen int, dirRequest int) {
		listing, err := s.client.FilesList(context.Background(), tid, sub)

		apply := func() {
			fileManagerMu.Lock()
			if tree.gen != gen || st.threadID != tid || tree.dirGen[sub] != dirRequest {
				fileManagerMu.Unlock()
				return
			}
			delete(tree.loading, sub)
			if err != nil {
				var deleteOpen string
				var openSet *ui.Set[string]
				if sub == "" {
					st.err = err.Error()
				} else {
					// 恢复偏好里的目录已不存在：静默丢弃展开状态。
					if tree.open != nil && tree.open.PeekHas(sub) {
						deleteOpen = sub
						openSet = tree.open
					}
					delete(tree.restoreExpanded, sub)
				}
				fileTreeBumpOutlineGenLocked(tree)
				notify := fileTreePrepareNotifyLocked(tree)
				fileManagerMu.Unlock()
				if openSet != nil && deleteOpen != "" {
					openSet.Delete(deleteOpen)
				}
				notify()
				if sub != "" {
					s.setToast(err.Error())
				}
				s.invalidate()
				return
			}
			opened, openFile, openAdd, openDel := fileTreeApplyListingPlanLocked(st, tree, sub, listing)
			openSet := tree.open
			notify := fileTreePrepareNotifyLocked(tree)
			fileManagerMu.Unlock()
			if openSet != nil {
				for _, p := range openDel {
					openSet.Delete(p)
				}
				for _, p := range openAdd {
					openSet.Add(p)
				}
			}
			notify()

			for _, path := range opened {
				s.fileTreeLoadDir(tid, path)
			}
			if openFile != "" {
				s.invalidate()
			}
			s.invalidate()
		}
		if uiCtx != nil {
			uiCtx.Post(apply)
			return
		}
		apply()
	}(threadID, dir, sessionGen, dirGen)
}

// fileTreeApplyListingLocked 用新目录结果替换缓存，并返回需要继续加载的新展开目录。
// 旧子项按路径清理，展开、选中与滚动锚点只保留仍然存在的路径。
func fileTreeApplyListingLocked(st *fileManagerState, tree *fileTreeState, dir string, listing FileListing) (opened []string, openFile string) {
	opened, openFile, openAdd, openDel := fileTreeApplyListingPlanLocked(st, tree, dir, listing)
	if tree != nil && tree.open != nil {
		for _, p := range openDel {
			tree.open.Delete(p)
		}
		for _, p := range openAdd {
			tree.open.Add(p)
		}
	}
	return opened, openFile
}

// fileTreeApplyListingPlanLocked 计算新目录结果与需要解锁后更新的 open 变更。调用方持 fileManagerMu。
func fileTreeApplyListingPlanLocked(st *fileManagerState, tree *fileTreeState, dir string, listing FileListing) (opened []string, openFile string, openAdd []string, openDel []string) {
	if tree.rawChildren == nil {
		tree.rawChildren = make(map[string][]string)
	}
	previous := tree.rawChildren[dir]
	if previous == nil {
		previous = tree.children[dir]
	}
	entries := make([]FileEntry, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		if entry.Path == "" {
			entry.Path = fileManagerJoinPath(dir, entry.Name)
		}
		entries = append(entries, entry)
	}
	fileTreeSortEntries(entries, tree.sort)

	allKids, visibleKids := fileTreeBuildKidsLocked(tree, entries)
	next := make(map[string]bool, len(entries))
	for _, entry := range entries {
		next[entry.Path] = true
		tree.entries[entry.Path] = entry
		hidden := tree.hideIgnored && entry.Ignored
		if entry.IsDir && !hidden {
			restored := false
			if tree.restoreExpanded[entry.Path] {
				if tree.open != nil && !tree.open.PeekHas(entry.Path) {
					openAdd = append(openAdd, entry.Path)
				}
				delete(tree.restoreExpanded, entry.Path)
				restored = true
			}
			if (restored || tree.open.PeekHas(entry.Path)) && tree.children[entry.Path] == nil && !tree.loading[entry.Path] {
				opened = append(opened, entry.Path)
			}
		} else if !entry.IsDir && tree.restoreActive == entry.Path {
			tree.restoreActive = ""
			tree.pendingOpen = entry.Path
			openFile = entry.Path
		}
	}

	for _, old := range previous {
		if next[old] {
			continue
		}
		openDel = append(openDel, fileTreeForgetPlanLocked(st, tree, old)...)
	}
	// 恢复偏好里属于本目录、但已经不存在的直接子项直接丢弃。
	for p := range tree.restoreExpanded {
		if fileManagerParentPath(p) == dir && !next[p] {
			delete(tree.restoreExpanded, p)
		}
	}

	tree.rawChildren[dir] = allKids
	tree.children[dir] = visibleKids
	if tree.hideIgnored {
		fileTreePruneIgnoredSelectionLocked(tree)
	}
	if dir == "" {
		tree.rootTruncated = listing.Truncated
		st.err = ""
	}
	fileTreeBumpOutlineGenLocked(tree)
	return opened, openFile, openAdd, openDel
}

// fileTreeForgetLocked 从树状态中移除 path 及其子树。调用方持 fileManagerMu。
func fileTreeForgetLocked(st *fileManagerState, tree *fileTreeState, path string) {
	openDel := fileTreeForgetPlanLocked(st, tree, path)
	if tree != nil && tree.open != nil {
		for _, key := range openDel {
			tree.open.Delete(key)
		}
	}
}

// fileTreeForgetPlanLocked 移除 path 及其子树，并返回需在解锁后从 tree.open 删除的路径。调用方持 fileManagerMu。
func fileTreeForgetPlanLocked(st *fileManagerState, tree *fileTreeState, path string) (openDel []string) {
	if path == "" {
		return nil
	}
	prefix := path + "/"
	for key := range tree.entries {
		if key == path || strings.HasPrefix(key, prefix) {
			delete(tree.entries, key)
		}
	}
	for key := range tree.children {
		if key == path || strings.HasPrefix(key, prefix) {
			delete(tree.children, key)
		}
	}
	for key := range tree.rawChildren {
		if key == path || strings.HasPrefix(key, prefix) {
			delete(tree.rawChildren, key)
		}
	}
	for key := range tree.loading {
		if key == path || strings.HasPrefix(key, prefix) {
			delete(tree.loading, key)
			tree.dirGen[key]++
		}
	}
	for _, key := range tree.open.PeekKeys() {
		if key == path || strings.HasPrefix(key, prefix) {
			openDel = append(openDel, key)
		}
	}
	for _, key := range tree.selection.PeekKeys() {
		if key == path || strings.HasPrefix(key, prefix) {
			tree.selection.Delete(key)
		}
	}
	for _, key := range tree.changedSelection.PeekKeys() {
		if key == path || strings.HasPrefix(key, prefix) {
			tree.changedSelection.Delete(key)
		}
	}
	if tree.anchor == path || strings.HasPrefix(tree.anchor, prefix) {
		tree.anchor = ""
	}
	if tree.restoreActive == path || strings.HasPrefix(tree.restoreActive, prefix) {
		tree.restoreActive = ""
	}
	if tree.pendingOpen == path || strings.HasPrefix(tree.pendingOpen, prefix) {
		tree.pendingOpen = ""
	}
	if tree.restoreAnchor == path || strings.HasPrefix(tree.restoreAnchor, prefix) {
		tree.restoreAnchor = ""
	}
	if tree.revealPath == path || strings.HasPrefix(tree.revealPath, prefix) {
		tree.revealPath = ""
	}
	if tree.enterDir == path || strings.HasPrefix(tree.enterDir, prefix) {
		tree.enterDir = ""
		tree.enterAt = time.Time{}
		tree.enterMounted = nil
	}
	return openDel
}

// fileTreeRenamePaths 在重命名目录后同步树里的展开、选中与锚点路径。
// 子项缓存直接丢弃，由父目录刷新按新路径重新加载。
func (s *chatState) fileTreeRenamePaths(oldPath, newPath string) {
	if oldPath == "" || oldPath == newPath {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	rename := func(p string) string {
		if p == oldPath {
			return newPath
		}
		if strings.HasPrefix(p, oldPath+"/") {
			return newPath + p[len(oldPath):]
		}
		return p
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	var openAdd []string
	for _, key := range tree.open.PeekKeys() {
		if key == oldPath || strings.HasPrefix(key, oldPath+"/") {
			openAdd = append(openAdd, rename(key))
		}
	}
	for _, key := range tree.selection.PeekKeys() {
		if key == oldPath || strings.HasPrefix(key, oldPath+"/") {
			tree.selection.Delete(key)
			tree.selection.Add(rename(key))
		}
	}
	anchor := rename(tree.anchor)
	restoreActive := rename(tree.restoreActive)
	pendingOpen := rename(tree.pendingOpen)
	restoreAnchor := rename(tree.restoreAnchor)
	restoreExpanded := make(map[string]bool, len(tree.restoreExpanded))
	for path := range tree.restoreExpanded {
		restoreExpanded[rename(path)] = true
	}
	openDel := fileTreeForgetPlanLocked(st, tree, oldPath)
	if tree.anchor == "" {
		tree.anchor = anchor
	}
	tree.restoreActive = restoreActive
	tree.pendingOpen = pendingOpen
	tree.restoreAnchor = restoreAnchor
	if len(restoreExpanded) > 0 {
		tree.restoreExpanded = restoreExpanded
	}
	openSet := tree.open
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	if openSet != nil {
		for _, key := range openDel {
			openSet.Delete(key)
		}
		for _, key := range openAdd {
			openSet.Add(key)
		}
	}
	notify()
}

// fileTreeTrashPath 移除被移到废纸篓的路径及其缓存与锚点。
func (s *chatState) fileTreeTrashPath(path string) {
	if path == "" {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	openDel := fileTreeForgetPlanLocked(st, tree, path)
	if st.dir == path || strings.HasPrefix(st.dir, path+"/") {
		st.dir = fileManagerParentPath(path)
	}
	openSet := tree.open
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	if openSet != nil {
		for _, key := range openDel {
			openSet.Delete(key)
		}
	}
	notify()
}

// fileTreeInvalidate 是 P1.2 监听刷新的接入点：把指定目录标记为过期并重新加载，
// 空切片表示全部已加载目录。旧 children 在新结果到达前继续显示，
// 展开状态、选中项与滚动位置都不重置。
func fileTreeInvalidate(s *chatState, threadID string, dirs []string) {
	if s == nil {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	if threadID == "" {
		threadID = st.threadID
	}
	if threadID == "" || st.threadID != threadID {
		fileManagerMu.Unlock()
		return
	}
	var targets []string
	if len(dirs) == 0 {
		targets = append(targets, "")
		for dir := range tree.children {
			if dir != "" {
				targets = append(targets, dir)
			}
		}
	} else {
		seen := make(map[string]bool, len(dirs))
		for _, dir := range dirs {
			dir = strings.Trim(strings.TrimSpace(dir), "/")
			if seen[dir] {
				continue
			}
			seen[dir] = true
			targets = append(targets, dir)
		}
	}
	// 让在途的旧请求失效，并允许这次重新请求同一个目录。
	navChanged := false
	for _, dir := range targets {
		tree.dirGen[dir]++
		if tree.loading[dir] {
			delete(tree.loading, dir)
			navChanged = true
		}
		tree.stale[dir] = true
		if dir == "" && st.err != "" {
			st.err = ""
			navChanged = true
		}
	}
	if navChanged {
		fileTreeBumpOutlineGenLocked(tree)
	}
	notify := fileTreePrepareNotifyLocked(tree)
	sort.Strings(targets)
	fileManagerMu.Unlock()
	notify()

	for _, dir := range targets {
		s.fileTreeLoadDir(threadID, dir)
	}
	s.invalidate()
}

// fileTreeDirsToLoadLocked 返回当前需要懒加载的目录：根目录、已展开但未加载的目录。
// 根目录出错后等用户重试，避免每帧重复请求。
func fileTreeDirsToLoadLocked(st *fileManagerState) []string {
	tree := st.tree
	var dirs []string
	if tree.children[""] == nil && !tree.loading[""] && st.err == "" {
		dirs = append(dirs, "")
	}
	for _, p := range tree.open.PeekKeys() {
		if tree.children[p] == nil && !tree.loading[p] {
			dirs = append(dirs, p)
		}
	}
	sort.Strings(dirs)
	return dirs
}

// fileTreeRowIndexLocked 返回路径在当前可见行里的下标。
func fileTreeRowIndexLocked(tree *fileTreeState, path string) int {
	visible := fileTreeVisiblePathsLocked(tree)
	for i, item := range visible {
		if item == path {
			return i
		}
	}
	return -1
}

// fileTreeSelect 更新树的单选/多选，不改展开状态与滚动位置。
func (s *chatState) fileTreeSelect(path string, mods ui.Modifiers) {
	inspectorFollowPause(s, "")
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	visible := fileTreeVisiblePathsLocked(tree)
	idx := -1
	for i, item := range visible {
		if item == path {
			idx = i
			break
		}
	}
	if idx < 0 {
		fileManagerMu.Unlock()
		return
	}
	selection, selectedKey, selected := fileTreeActiveSelectionLocked(tree)
	switch {
	case mods&ui.Shift != 0 && *selected >= 0:
		lo, hi := min(*selected, idx), max(*selected, idx)
		selection.Clear()
		for i := lo; i <= hi && i < len(visible); i++ {
			selection.Add(visible[i])
		}
	case mods&ui.Cmd != 0:
		if selection.PeekHas(path) {
			selection.Delete(path)
		} else {
			selection.Add(path)
		}
	default:
		selection.Clear()
		selection.Add(path)
	}
	*selected = idx
	selectedKey.Set(path)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	notify()
}

// fileTreeToggleDir 展开或收起一个目录；展开时异步加载子项。
func (s *chatState) fileTreeToggleDir(threadID, path string) {
	inspectorFollowPause(s, threadID)
	st := getFileManagerState(s)
	if st == nil || path == "" {
		return
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	openSet := fileTreeActiveOpenLocked(tree)
	open := !openSet.PeekHas(path)
	st.dir = path
	if open {
		tree.enterDir = path
		tree.enterAt = time.Now()
		tree.enterMounted = nil
	} else if tree.enterDir == path || strings.HasPrefix(tree.enterDir, path+"/") {
		tree.enterDir = ""
		tree.enterAt = time.Time{}
		tree.enterMounted = nil
	}
	needLoad := !tree.onlyChanged && open && tree.children[path] == nil && !tree.loading[path]
	onlyChanged := tree.onlyChanged
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	if open {
		openSet.Add(path)
	} else {
		openSet.Delete(path)
	}
	notify()

	if needLoad {
		s.fileTreeLoadDir(threadID, path)
	}
	if !onlyChanged {
		inspectorRemember(s)
	}
	s.invalidate()
}

// fileTreeRevealDir 清空搜索并在树里展开目标目录及其祖先。
func (s *chatState) fileTreeRevealDir(threadID, dir string) {
	inspectorFollowPause(s, threadID)
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	ancestors := fileTreeAncestors(dir)
	var toOpen []string
	for _, path := range ancestors {
		if path != "" && !tree.open.PeekHas(path) {
			toOpen = append(toOpen, path)
		}
	}
	openSet := tree.open
	st.dir = dir
	st.showList = true
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	if openSet != nil {
		for _, path := range toOpen {
			openSet.Add(path)
		}
	}
	notify()

	s.fileManagerSearch(threadID, "")
	for _, path := range ancestors {
		s.fileTreeLoadDir(threadID, path)
	}
	inspectorRemember(s)
	fileManagerTabsChanged(s)
	s.invalidate()
}

// fileTreeClickEntry 是树行单击/双击的统一入口：先更新选择，再展开目录或打开文件。
func (s *chatState) fileTreeClickEntry(threadID string, entry FileEntry, pin bool, mods ui.Modifiers) {
	if entry.Protected {
		return
	}
	s.fileTreeSelect(entry.Path, mods)
	if st := getFileManagerState(s); st != nil {
		fileManagerMu.Lock()
		var notify func()
		if st.tree != nil {
			st.tree.focusPending = true
			notify = fileTreePrepareNotifyLocked(st.tree)
		}
		fileManagerMu.Unlock()
		if notify != nil {
			notify()
		}
	}
	// 修饰键多选只更新选区，不打开文件也不切换目录展开状态。
	if mods&(ui.Shift|ui.Cmd) != 0 {
		return
	}
	if entry.IsDir {
		// 双击目录时第一击已经切换过展开状态，第二击不再反向切换。
		if !pin {
			s.fileTreeToggleDir(threadID, entry.Path)
		}
		return
	}
	s.openFileManagerFile(threadID, entry.Path, pin)
}

// fileTreeOpenSnapshot 复制当前展开集合，用于检测展开变化。
func fileTreeOpenSnapshot(tree *fileTreeState) map[string]struct{} {
	result := make(map[string]struct{}, tree.open.PeekLen())
	for _, path := range tree.open.PeekKeys() {
		result[path] = struct{}{}
	}
	return result
}

// fileTreeOpenChanged 报告展开集合是否变化，并返回新展开的目录。
func fileTreeOpenChanged(before map[string]struct{}, tree *fileTreeState) (bool, []string) {
	changed := len(before) != tree.open.PeekLen()
	var opened []string
	for _, path := range tree.open.PeekKeys() {
		if _, ok := before[path]; !ok {
			changed = true
			opened = append(opened, path)
		}
	}
	if !changed {
		for path := range before {
			if !tree.open.PeekHas(path) {
				changed = true
				break
			}
		}
	}
	sort.Strings(opened)
	return changed, opened
}

// fileTreePreferenceLocked 汇总需要落盘的树状态：展开路径、活动文件、滚动锚点与排序设置。
// 还没加载的恢复展开路径也一并保留，避免首次切换会话时被空集合覆盖。
func fileTreePreferenceLocked(st *fileManagerState) (expanded []string, active, anchor, fileSort string, fileSortDesc, fileDirsMixed bool) {
	if st == nil {
		return nil, "", "", "", false, false
	}
	active = st.active
	if st.tree == nil {
		return nil, active, "", "", false, false
	}
	fileSort = string(st.tree.sort.Field)
	fileSortDesc = st.tree.sort.Desc
	fileDirsMixed = st.tree.sort.DirsMixed
	anchor = st.tree.restoreAnchor
	seen := make(map[string]bool, st.tree.open.PeekLen()+len(st.tree.restoreExpanded))
	for _, path := range st.tree.open.PeekKeys() {
		seen[path] = true
	}
	for path := range st.tree.restoreExpanded {
		seen[path] = true
	}
	if active == "" {
		active = st.tree.restoreActive
	}
	if st.tree.anchor != "" {
		anchor = st.tree.anchor
	}
	if len(seen) > 0 {
		expanded = make([]string, 0, len(seen))
		for path := range seen {
			expanded = append(expanded, path)
		}
	}
	return expanded, active, anchor, fileSort, fileSortDesc, fileDirsMixed
}

// fileTreeViewPreferenceLocked 返回树导航宽度与忽略文件开关偏好。调用方持 fileManagerMu。
func fileTreeViewPreferenceLocked(st *fileManagerState) (navWidth float32, hideIgnored bool) {
	if st == nil || st.tree == nil {
		return 0, false
	}
	return st.tree.navWidth, st.tree.hideIgnored
}

// fileTreeClampNavWidth 计算当前面板宽度下有效的导航栏宽度：
// 默认 200，最小 160，最大取 360 和（面板宽度 - 320 - 手柄宽度）的较小值。
func fileTreeClampNavWidth(navWidth, panelWidth float32) float32 {
	if navWidth <= 0 || math.IsNaN(float64(navWidth)) || math.IsInf(float64(navWidth), 0) {
		navWidth = fileTreeNavWidth
	}
	maxWidth := fileTreeNavMaxWidth
	if panelWidth > 0 {
		maxWidth = min(maxWidth, panelWidth-fileTreeNavContentMinWidth-sidePaneHandleWidth)
	}
	if maxWidth < fileTreeNavMinWidth {
		maxWidth = fileTreeNavMinWidth
	}
	return min(max(navWidth, fileTreeNavMinWidth), maxWidth)
}

// fileTreeBuildKidsLocked 根据隐藏忽略文件开关生成全量与可见子路径列表。调用方持 fileManagerMu。
func fileTreeBuildKidsLocked(tree *fileTreeState, entries []FileEntry) (allKids, visibleKids []string) {
	allKids = make([]string, 0, len(entries))
	visibleKids = make([]string, 0, len(entries))
	for _, entry := range entries {
		allKids = append(allKids, entry.Path)
		if !tree.hideIgnored || !entry.Ignored {
			visibleKids = append(visibleKids, entry.Path)
		}
	}
	return allKids, visibleKids
}

// fileTreeRebuildAllDirsLocked 按当前排序与忽略文件开关重建所有已加载目录的 children；
// resort 为 true 时重新按 tree.sort 排序。调用方持 fileManagerMu。
func fileTreeRebuildAllDirsLocked(tree *fileTreeState, resort bool) {
	if tree == nil {
		return
	}
	if tree.rawChildren == nil {
		tree.rawChildren = make(map[string][]string)
	}
	for dir, kids := range tree.children {
		if _, ok := tree.rawChildren[dir]; !ok && kids != nil {
			tree.rawChildren[dir] = append([]string(nil), kids...)
		}
	}
	for dir, raw := range tree.rawChildren {
		entries := make([]FileEntry, 0, len(raw))
		for _, p := range raw {
			entry, ok := tree.entries[p]
			if !ok {
				entry = FileEntry{Name: path.Base(p), Path: p}
			}
			entries = append(entries, entry)
		}
		if resort {
			fileTreeSortEntries(entries, tree.sort)
		}
		allKids, visibleKids := fileTreeBuildKidsLocked(tree, entries)
		tree.rawChildren[dir] = allKids
		tree.children[dir] = visibleKids
	}
}

// fileTreePathIgnoredLocked 判断路径本身或其任一已知祖先目录是否被 .gitignore 忽略。调用方持 fileManagerMu。
func fileTreePathIgnoredLocked(tree *fileTreeState, p string) bool {
	if tree == nil || p == "" {
		return false
	}
	for cur := p; cur != ""; cur = fileManagerParentPath(cur) {
		if tree.entries[cur].Ignored {
			return true
		}
	}
	return false
}

// fileTreePruneIgnoredSelectionLocked 把当前被隐藏的忽略条目移出普通树与只看改动选区。调用方持 fileManagerMu。
func fileTreePruneIgnoredSelectionLocked(tree *fileTreeState) {
	if tree == nil {
		return
	}
	for _, sel := range []*ui.Set[string]{tree.selection, tree.changedSelection} {
		if sel == nil {
			continue
		}
		for _, p := range sel.PeekKeys() {
			if fileTreePathIgnoredLocked(tree, p) {
				sel.Delete(p)
			}
		}
	}
}

// fileTreeCollapseAll 折叠当前视图里所有已展开目录，并保存偏好。
func (s *chatState) fileTreeCollapseAll() {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	openSet := fileTreeActiveOpenLocked(tree)
	if openSet.PeekLen() == 0 {
		fileManagerMu.Unlock()
		return
	}
	tree.enterDir = ""
	tree.enterAt = time.Time{}
	tree.enterMounted = nil
	if !tree.onlyChanged {
		clear(tree.restoreExpanded)
	}
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	openSet.Clear()
	notify()

	inspectorRemember(s)
	s.invalidate()
}

// fileTreeRevealActiveFile 在文件树里展开并定位到当前激活标签页对应的文件。
func (s *chatState) fileTreeRevealActiveFile(threadID string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	active := st.active
	if active == "" || st.findTabLocked(active) == nil {
		fileManagerMu.Unlock()
		return
	}
	if threadID == "" {
		threadID = st.threadID
	}
	narrow := st.width < fileTreeSplitMinWidth
	tree := ensureFileTreeLocked(st)
	if tree.onlyChanged {
		_, inChanged := tree.git[active]
		if !inChanged || (tree.hideIgnored && fileTreePathIgnoredLocked(tree, active)) {
			tree.onlyChanged = false
		}
	}
	parent := fileManagerParentPath(active)
	ancestors := fileTreeAncestors(parent)
	openSet := fileTreeActiveOpenLocked(tree)
	var toOpen []string
	for _, p := range ancestors {
		if p != "" && !openSet.PeekHas(p) {
			toOpen = append(toOpen, p)
		}
	}
	if !tree.onlyChanged {
		st.dir = parent
	}
	sel, selKey, selectedIdx := fileTreeActiveSelectionLocked(tree)
	sel.Clear()
	sel.Add(active)
	selKey.Set(active)
	if idx := fileTreeRowIndexLocked(tree, active); idx >= 0 {
		*selectedIdx = idx
	} else {
		*selectedIdx = -1
	}
	tree.revealPath = active
	onlyChanged := tree.onlyChanged
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	for _, p := range toOpen {
		openSet.Add(p)
	}
	notify()

	inspectorFollowPause(s, threadID)
	if narrow {
		s.showFileManagerList()
	}
	s.fileManagerSearch(threadID, "")
	if !onlyChanged && threadID != "" {
		for _, p := range ancestors {
			s.fileTreeLoadDir(threadID, p)
		}
	}
	inspectorRemember(s)
	s.invalidate()
}

// setFileTreeHideIgnored 切换是否隐藏 .gitignore 忽略的条目，不重新读盘并保存偏好。
func (s *chatState) setFileTreeHideIgnored(hide bool) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	if tree.hideIgnored == hide {
		fileManagerMu.Unlock()
		return
	}
	tree.hideIgnored = hide
	fileTreeRebuildAllDirsLocked(tree, false)
	if hide {
		fileTreePruneIgnoredSelectionLocked(tree)
	}
	tree.changedCacheOK = false
	fileTreeBumpOutlineGenLocked(tree)
	notify := fileTreePrepareNotifyLocked(tree)
	fileManagerMu.Unlock()
	notify()

	inspectorRemember(s)
	s.invalidate()
}

// fileManagerMoreMenu 构建树顶部的「···」更多操作菜单。
func fileManagerMoreMenu(s *chatState, threadID string, hasActive, hasOpen, hideIgnored bool) func(*ui.Menu) {
	return func(m *ui.Menu) {
		m.Item(locale.T("sideFileRevealCurrent")).Disabled(!hasActive).OnClick(func() {
			s.fileTreeRevealActiveFile(threadID)
		})
		m.Item(locale.T("sideFileCollapseAll")).Disabled(!hasOpen).OnClick(func() {
			s.fileTreeCollapseAll()
		})
		m.Separator()
		m.Item(locale.T("sideFileShowIgnored")).Checked(!hideIgnored).OnClick(func() {
			s.setFileTreeHideIgnored(!hideIgnored)
		})
	}
}

// renderFileManagerNavHandle 渲染文件导航栏与正文之间的拖拽调宽手柄，
// 复用侧栏手柄的悬停高亮、拖动与左右方向键语义，并在拖动结束或按键调整时持久化。
func renderFileManagerNavHandle(s *chatState, panelWidth float32) {
	handle := ui.Box().Key(fileTreeNavHandleKey).
		Style(style.Width(sidePaneHandleWidth), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Focusable().
		Role(ui.RoleSplitter).
		Label(locale.T("sideFileNavResizeHandle"))

	hovered := ui.NewSignal(false)
	held := ui.NewSignal(false)
	handle.OnHover(func(in bool) { hovered.Set(in) })

	currentPanelWidth := func() float32 {
		st := getFileManagerState(s)
		if st == nil {
			return panelWidth
		}
		fileManagerMu.Lock()
		w := st.width
		wSig := st.widthSig
		fileManagerMu.Unlock()
		if wSig != nil {
			if sw := wSig.Peek(); sw > 0 {
				w = sw
			}
		}
		if w > 0 {
			return w
		}
		return panelWidth
	}

	updateWidth := func(delta float32, persist bool) {
		st := getFileManagerState(s)
		if st == nil {
			return
		}
		pw := currentPanelWidth()
		fileManagerMu.Lock()
		tree := ensureFileTreeLocked(st)
		cur := fileTreeClampNavWidth(tree.navWidth, pw)
		next := fileTreeClampNavWidth(cur+delta, pw)
		tree.navWidth = next
		notify := fileTreePrepareNotifyLocked(tree)
		fileManagerMu.Unlock()
		notify()
		if persist {
			inspectorRemember(s)
		}
		s.invalidate()
	}

	var lastWinX float32
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				held.Set(true)
				lastWinX = ev.Window.X
			}
		case ui.PointerMove:
			if held.Peek() && ev.Button == 0 {
				delta := ev.Window.X - lastWinX
				lastWinX = ev.Window.X
				if delta != 0 {
					updateWidth(delta, false)
				}
			}
		case ui.PointerRelease, ui.PointerCancel:
			if held.Peek() {
				held.Set(false)
				st := getFileManagerState(s)
				if st != nil {
					pw := currentPanelWidth()
					fileManagerMu.Lock()
					tree := ensureFileTreeLocked(st)
					if tree.navWidth > 0 {
						tree.navWidth = fileTreeClampNavWidth(tree.navWidth, pw)
					}
					notify := fileTreePrepareNotifyLocked(tree)
					fileManagerMu.Unlock()
					notify()
					inspectorRemember(s)
				}
			}
		}
	})
	handle.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyLeft:
			updateWidth(-sidePaneHandleStep, true)
			return true
		case ui.KeyRight:
			updateWidth(sidePaneHandleStep, true)
			return true
		}
		return false
	})
	renderSplitterHandleLines(handle, fileTreeNavHandleKey, hovered, held, 0, "")
}

type fileTreeNavMode struct {
	searchMode  bool
	onlyChanged bool
	kind        string
	errMsg      string
}

// renderFileManagerNavigation 渲染树导航：顶部搜索与新建，下面按模式显示树或搜索结果。
func renderFileManagerNavigation(s *chatState, threadID, workDir string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	fileTreeBindContextLocked(tree, c)
	fileManagerMu.Unlock()
	querySig := st.querySignal()
	searchFocusSig := st.searchFocusSignal()

	navModeMemo := ui.NewMemo(func() fileTreeNavMode {
		if querySig.Get() != "" {
			return fileTreeNavMode{searchMode: true}
		}
		tree.navRev.Get()
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		rootCount := len(tree.children[""])
		if tree.onlyChanged {
			rootCount = fileTreeChangedRootCountLocked(tree)
		}
		switch {
		case tree.onlyChanged && rootCount == 0 && !tree.gitLoaded && !tree.gitTried:
			return fileTreeNavMode{kind: "git-loading", onlyChanged: true}
		case tree.onlyChanged && tree.gitErr != "":
			return fileTreeNavMode{kind: "git-err", onlyChanged: true, errMsg: tree.gitErr}
		case tree.onlyChanged && rootCount == 0:
			return fileTreeNavMode{kind: "no-changes", onlyChanged: true}
		case !tree.onlyChanged && st.err != "" && rootCount == 0:
			return fileTreeNavMode{kind: "root-err", errMsg: st.err}
		case !tree.onlyChanged && tree.loading[""] && rootCount == 0:
			return fileTreeNavMode{kind: "root-loading"}
		case rootCount == 0:
			return fileTreeNavMode{kind: "empty", onlyChanged: tree.onlyChanged}
		default:
			return fileTreeNavMode{kind: "tree", onlyChanged: tree.onlyChanged}
		}
	})

	ui.Column().Key("file-manager-nav").
		Style(style.Width(style.Fill), style.Height(style.Fill)).
		Children(func() {
			renderFileManagerTreeHeader(s, querySig, searchFocusSig, threadID)

			if workDir == "" {
				EmptyState(EmptyStateProps{Icon: IconFolder(), Title: locale.T("sideFileNoWorkspace")}).Style(style.Margin(style.AutoMargin))
				return
			}
			ui.Show(func() bool { return navModeMemo.Get().searchMode }, func() {
				ui.ScrollView().Key("file-manager-search-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.Padding(Space3, Space3)).
					Children(func() { renderFileManagerSearchResults(s, st, threadID) })
			})
			ui.For(func() []fileTreeNavMode {
				mode := navModeMemo.Get()
				if mode.searchMode {
					return nil
				}
				return []fileTreeNavMode{mode}
			}, func(fileTreeNavMode) int { return 0 }, func(mode fileTreeNavMode) {
				switch mode.kind {
				case "git-loading":
					LoadingIndicator("file-manager-only-changed-loading", locale.T("sideFileLoadingChanges"), IconSM).Style(style.Margin(style.AutoMargin))
				case "git-err":
					renderFileManagerError(s, "", mode.errMsg, func() { fileTreeRefreshGit(s, threadID) })
				case "no-changes":
					EmptyState(EmptyStateProps{Icon: IconFileDiff(), Title: locale.T("sideFileNoChanges"), Compact: true}).Style(style.Margin(style.AutoMargin))
				case "root-err":
					renderFileManagerError(s, "", mode.errMsg, func() {
						fileTreeInvalidate(s, threadID, []string{""})
					})
				case "root-loading":
					LoadingIndicator("file-manager-loading", locale.T("sideFileLoadingDir"), IconSM).Style(style.Margin(style.AutoMargin))
				case "empty":
					EmptyState(EmptyStateProps{Icon: IconFolder(), Title: locale.T("sideFileEmptyDir"), Compact: true}).Style(style.Margin(style.AutoMargin))
				default:
					renderFileManagerTree(s, threadID)
				}
			})
			ui.Show(func() bool {
				if querySig.Get() != "" {
					return false
				}
				tree.navRev.Get()
				fileManagerMu.Lock()
				show := !tree.onlyChanged && tree.rootTruncated && st.err == ""
				fileManagerMu.Unlock()
				return show
			}, func() {
				ui.Text(locale.T("sideFileDirTruncated")).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeWarning()), style.Padding(Space2, Space3, Space3, Space3))
			})
		})
}

// renderFileManagerTreeHeader 渲染导航顶部：搜索框与新建入口。
func renderFileManagerTreeHeader(s *chatState, querySig *ui.Signal[string], searchFocusSig *ui.Signal[bool], threadID string) {
	st := getFileManagerState(s)
	var tree *fileTreeState
	if st != nil {
		fileManagerMu.Lock()
		tree = ensureFileTreeLocked(st)
		fileManagerMu.Unlock()
	}
	var focusedFn func() bool
	if searchFocusSig != nil {
		focusedFn = searchFocusSig.Get
	}
	ui.Row().Key("file-manager-tree-header").
		Style(
			style.Width(style.Fill),
			style.Height(fileManagerHeaderHeight),
			style.NoShrink(true),
			style.Padding(Space2, Space3),
			style.BorderColor(ThemeBorder()),
			style.Align(style.Center),
			style.Gap(Space1),
			style.BorderWidth(0, 0, Hairline, 0),
		).
		Children(func() {
			renderFileManagerTreeSearchField(
				querySig,
				locale.T("sideFileSearchLabel"),
				locale.T("sideFileSearchPlaceholder"),
				locale.T("sideFileClearSearch"),
				focusedFn,
				func(focused bool) {
					if !focused && searchFocusSig != nil && searchFocusSig.Peek() {
						searchFocusSig.Set(false)
					}
				},
				func(value string) {
					s.fileManagerSearch(threadID, value)
				},
				func(k ui.TextKey) bool {
					return handleFileManagerSearchKey(s, threadID, k)
				},
			)
			if _, ok := fileOpsClient(s); ok {
				newBtn := ui.ButtonBase().Key("file-manager-new-btn").
					Label(locale.T("sideFileNewA11y")).
					Tooltip(locale.T("sideFileNewTooltip")).
					Style(
						style.Width(ControlSM),
						style.Height(ControlSM),
						style.Radius(RadiusSM),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.NoShrink(true),
						style.Hover(style.Background(ThemeHover())),
						style.Pressed(style.Scale(0.975)), motionPressScale(false),
					)
				focusRing(newBtn)
				newBtn.Menu(fileManagerDirMenu(s))
				newBtn.Children(func() {
					ui.Icon(IconPlus()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
				})
			}
			if threadID != "" {
				onlyBtn := ui.ButtonBase().Key("file-manager-only-changed").
					Label(locale.T("sideFileOnlyChanged")).
					Tooltip(locale.T("sideFileOnlyChanged")).
					Style(style.Dynamic(func() style.Attr {
						onlyChanged := false
						if tree != nil && tree.onlyChangedSig != nil {
							onlyChanged = tree.onlyChangedSig.Get()
						}
						st := style.Of(
							style.Width(ControlSM),
							style.Height(ControlSM),
							style.Radius(RadiusSM),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.NoShrink(true),
							style.Pressed(style.Scale(0.975)), motionPressScale(false),
						)
						if onlyChanged {
							st = style.Of(st, style.Background(ThemeSelected()))
						} else {
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						}
						return st
					}))
				focusRing(onlyBtn)
				onlyBtn.OnClick(func() {
					s.fileTreeToggleOnlyChanged(threadID)
					if tree != nil {
						fileManagerMu.Lock()
						notify := fileTreePrepareNotifyLocked(tree)
						fileManagerMu.Unlock()
						notify()
					}
				})
				onlyBtn.Children(func() {
					ui.Icon(IconFileDiff()).Style(style.Dynamic(func() style.Attr {
						color := ThemeSecondaryText()
						if tree != nil && tree.onlyChangedSig != nil && tree.onlyChangedSig.Get() {
							color = ThemeAccent()
						}
						return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(color))
					}))
				})

				sortBtn := ui.ButtonBase().Key("file-manager-sort").
					Label(locale.T("sideFileSort")).
					Tooltip(locale.T("sideFileSort")).
					Style(style.Dynamic(func() style.Attr {
						sortActive := false
						if tree != nil && tree.sortSig != nil {
							sortCfg := tree.sortSig.Get()
							sortActive = !sortCfg.isDefault()
						}
						st := style.Of(
							style.Width(ControlSM),
							style.Height(ControlSM),
							style.Radius(RadiusSM),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.NoShrink(true),
							style.Pressed(style.Scale(0.975)), motionPressScale(false),
						)
						if sortActive {
							st = style.Of(st, style.Background(ThemeSelected()))
						} else {
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						}
						return st
					}))
				focusRing(sortBtn)
				sortBtn.Menu(func(m *ui.Menu) {
					fileManagerSortMenu(s, fileTreeCurrentSort(getFileManagerState(s)))(m)
				})
				sortBtn.Children(func() {
					ui.Icon(IconSort()).Style(style.Dynamic(func() style.Attr {
						color := ThemeSecondaryText()
						if tree != nil && tree.sortSig != nil {
							sortCfg := tree.sortSig.Get()
							if !sortCfg.isDefault() {
								color = ThemeAccent()
							}
						}
						return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(color))
					}))
				})

				moreBtn := ui.ButtonBase().Key("file-manager-more").
					Label(locale.T("commonMore")).
					Tooltip(locale.T("commonMore")).
					Style(style.Dynamic(func() style.Attr {
						moreActive := false
						if tree != nil && tree.hideIgnoredSig != nil {
							moreActive = tree.hideIgnoredSig.Get()
						}
						st := style.Of(
							style.Width(ControlSM),
							style.Height(ControlSM),
							style.Radius(RadiusSM),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.NoShrink(true),
							style.Pressed(style.Scale(0.975)), motionPressScale(false),
						)
						if moreActive {
							st = style.Of(st, style.Background(ThemeSelected()))
						} else {
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						}
						return st
					}))
				focusRing(moreBtn)
				moreBtn.Menu(func(m *ui.Menu) {
					hasActive := false
					hasOpen := false
					hideIgnored := false
					if curSt := getFileManagerState(s); curSt != nil {
						fileManagerMu.Lock()
						hasActive = curSt.active != "" && curSt.findTabLocked(curSt.active) != nil
						if curSt.tree != nil {
							hasOpen = fileTreeActiveOpenLocked(curSt.tree).PeekLen() > 0
							hideIgnored = curSt.tree.hideIgnored
						}
						fileManagerMu.Unlock()
					}
					fileManagerMoreMenu(s, threadID, hasActive, hasOpen, hideIgnored)(m)
				})
				moreBtn.Children(func() {
					ui.Icon(IconMoreHorizontal()).Style(style.Dynamic(func() style.Attr {
						color := ThemeSecondaryText()
						if tree != nil && tree.hideIgnoredSig != nil && tree.hideIgnoredSig.Get() {
							color = ThemeAccent()
						}
						return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(color))
					}))
				})
			}
		})
}

// renderFileManagerTreeSearchField 渲染树导航头部的紧凑搜索框：
// 与共用 SearchField 视觉一致，但允许内部输入框窄于 80 DIP，避免在 200 DIP 导航栏里把清除按钮挤出裁剪区。
func renderFileManagerTreeSearchField(
	value *ui.Signal[string],
	label, placeholder, clearLabel string,
	focusedFn func() bool,
	onFocusChange func(bool),
	onChange func(string),
	onKeyDown func(ui.TextKey) bool,
) {
	focused := ui.NewSignal(false)
	winActive := ui.Current().WindowActive()
	var in *ui.TextInputElement
	overAccessory := false
	row := ui.Row().Key("file-manager-search-input").Style(style.Dynamic(func() style.Attr {
		active := winActive.Get()
		colors := inputColors{border: ThemeBorder(), strong: ThemeOverlay(inputBorderStrongOpacity), accent: ThemeAccent()}
		return style.Of(
			style.Height(ControlMD),
			style.Radius(RadiusPill),
			style.Padding(0, Space2),
			style.Gap(Space1),
			style.Align(style.Center),
			style.Background(ThemeSurfaceRaised()),
			style.BorderWidth(1),
			style.BorderColor(inputBorderColor(focused.Get(), false, false, active, colors)),
			style.Hover(style.BorderColor(inputBorderColor(focused.Get(), true, false, active, colors))),
			style.Grow(1),
			style.MinWidth(0),
		)
	}))
	row.Children(func() {
		ui.Icon(IconSearch()).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(ThemeSecondaryText()))
		}))
		in = ui.TextInputBase(value).Placeholder(placeholder)
		if onKeyDown != nil {
			in.OnTextKey(onKeyDown)
		}
		in.OnFocus(func(on bool) {
			focused.Set(on)
			if onFocusChange != nil {
				onFocusChange(on)
			}
		}).Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.PlaceholderColor(ThemeTertiaryText()),
				style.FontSize(uiFont(TypeFootnote)),
				style.TextColor(ThemePrimaryText()),
				style.Grow(1),
				style.MinWidth(0),
				style.Overflow(style.Clip),
			)
		}))
		if label != "" {
			in.Label(label)
		}
		in.Key("input")
		watchFocusRequest(focusedFn, func() { in.AutoFocus() }, func() { in.Focus() })
		watchValue(value, onChange)
		ui.Show(func() bool { return value.Get() != "" }, func() {
			IconButton(IconButtonProps{
				Key: "clear", Icon: IconX(), Label: clearLabel, Size: ControlXS,
				Variant: ButtonGhost,
				OnClick: func() { value.Set("") },
			}).OnHover(func(over bool) { overAccessory = over })
			ui.OnCleanup(func() { overAccessory = false })
		})
	})
	row.OnClick(func() {
		if !overAccessory {
			in.Focus()
		}
	})
}

// handleFileManagerSearchKey 处理搜索框聚焦时的 ↑/↓/Enter/⌘Enter 键盘导航。
func handleFileManagerSearchKey(s *chatState, threadID string, k ui.TextKey) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	switch k.Key {
	case ui.KeyUp, ui.KeyDown:
		if k.Mods != 0 {
			return false
		}
		results := st.searchSignal().Peek().results
		active := strings.TrimSpace(st.querySignal().Peek()) != "" && len(results) > 0
		if active {
			idx := st.searchSelectedSignal().Peek()
			if k.Key == ui.KeyUp && idx > 0 {
				st.searchSelectedSignal().Set(idx - 1)
				st.searchRevealSignal().Set(true)
			} else if k.Key == ui.KeyDown && idx+1 < len(results) {
				st.searchSelectedSignal().Set(idx + 1)
				st.searchRevealSignal().Set(true)
			}
		}
		return active
	case ui.KeyEnter:
		if k.Mods&^ui.Cmd != 0 {
			return false
		}
		results := st.searchSignal().Peek().results
		active := strings.TrimSpace(st.querySignal().Peek()) != "" && len(results) > 0
		if !active {
			return false
		}
		idx := st.searchSelectedSignal().Peek()
		if idx < 0 {
			idx = 0
		} else if idx >= len(results) {
			idx = len(results) - 1
		}
		match := results[idx]
		fileManagerMu.Lock()
		tid := st.threadID
		fileManagerMu.Unlock()
		if tid == "" {
			tid = threadID
		}
		if match.IsDir {
			s.fileTreeRevealDir(tid, match.Path)
		} else {
			s.openFileManagerFile(tid, match.Path, k.Mods&ui.Cmd != 0)
		}
		return true
	}
	return false
}

// applyQuietChosen 为列表选中行设置安静的主题选中底色与主文字色，替代默认强调色。
func applyQuietChosen[T any, K comparable](list *ui.ListElement[T, K], background style.Color) *ui.ListElement[T, K] {
	if list == nil {
		return nil
	}
	return list.SelectionColor(background).SelectionTextColor(ThemePrimaryText())
}

type fileTreeSelBarProps struct {
	show         bool
	count        int
	totalSize    int64
	hasDir       bool
	hasProtected bool
	canEdit      bool
}

// renderFileManagerTree 渲染虚拟文件树。children 回调只读缓存，目录加载在构建前触发。
func renderFileManagerTree(s *chatState, threadID string) {
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	fileTreeBindContextLocked(tree, c)
	if tree.outlineGen == 0 {
		tree.outlineGen = 1
	}
	onlyChanged := tree.onlyChanged
	var loads []string
	if !onlyChanged {
		loads = fileTreeDirsToLoadLocked(st)
	}
	tree.rowBuilds = 0
	fileManagerMu.Unlock()

	for _, dir := range loads {
		s.fileTreeLoadDir(threadID, dir)
	}

	var activeTreeEl *ui.TreeElement[string, string]
	fileManagerMu.Lock()
	activeOpenSet := fileTreeActiveOpenLocked(tree)
	activeSelSet, activeSelKey, _ := fileTreeActiveSelectionLocked(tree)
	fileManagerMu.Unlock()

	computeSelBar := func() fileTreeSelBarProps {
		fileManagerMu.Lock()
		selCount, selTotalSize, selHasDir, selHasProtected := fileTreeSelectionBarStatsLocked(tree)
		fileManagerMu.Unlock()
		_, canEdit := fileOpsClient(s)
		return fileTreeSelBarProps{
			show:         selCount >= 2,
			count:        selCount,
			totalSize:    selTotalSize,
			hasDir:       selHasDir,
			hasProtected: selHasProtected,
			canEdit:      canEdit,
		}
	}
	selBar := ui.NewSignal(computeSelBar())
	recompute := func() {
		selBar.Set(computeSelBar())
	}
	// 选区集合会在持有 fileManagerMu 时修改，因此必须在同步 flush 之外计算统计信息以避免死锁。
	selBarMounted := false
	ui.Effect(func() {
		tree.treeRev.Get()
		activeSelSet.Len()
		if !selBarMounted {
			selBarMounted = true
			return
		}
		if c != nil {
			c.Post(recompute)
		}
	})

	wrap := ui.Column().Key("file-manager-tree-wrap").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyA && ev.Mods == ui.Cmd {
				fileManagerMu.Lock()
				focusedNow := st.tree != nil && st.tree.wasFocused
				fileManagerMu.Unlock()
				allowed := focusedNow && !st.renameSignal().Peek().active && !st.opsSignal().Peek().open
				if allowed {
					c.Post(func() { s.fileTreeSelectAll() })
				}
			}
		}).
		OnKey(func(k ui.KeyEvent) bool {
			fileManagerMu.Lock()
			focusedNow := st.tree != nil && st.tree.wasFocused
			fileManagerMu.Unlock()
			renaming := st.renameSignal().Peek().active
			if renaming || fileManagerOpsOpen(s) || !focusedNow {
				return false
			}
			switch {
			case fileManagerGOOS == "darwin" && k.Mods == 0 && k.Key == ui.KeySpace:
				return fileManagerQuickLookSelected(s)
			case k.Mods == 0 && k.Key == ui.KeyEscape:
				if selBar.Peek().show {
					s.fileTreeCollapseSelection()
					return true
				}
			case k.Mods == ui.Cmd && k.Key == ui.KeyBackspace:
				return s.fileTreeTrashSelection()
			case k.Mods == 0 && k.Key == ui.KeyF2:
				return s.fileTreeStartInlineRenameFocused()
			case k.Mods == (ui.Cmd|ui.Alt) && k.Key == ui.KeyC:
				fileManagerCopyTreeSelectedPaths(s, false)
				return true
			case k.Mods == (ui.Cmd|ui.Alt|ui.Shift) && k.Key == ui.KeyC:
				fileManagerCopyTreeSelectedPaths(s, true)
				return true
			}
			return false
		})

	wrap.Children(func() {
		openSet := activeOpenSet
		selSet := activeSelSet
		selKey := activeSelKey

		ui.Watch(tree.treeRev.Get, func(_, _ uint64) {
			fileTreeFlushChangedOpen(tree)
		})

		rootsFn := func() []string {
			tree.treeRev.Get()
			fileManagerMu.Lock()
			if onlyChanged {
				roots, _, _ := fileTreeChangedRowsLocked(tree)
				pending := tree.changedOpenPendingReset
				out := append([]string(nil), roots...)
				fileManagerMu.Unlock()
				if pending && c != nil {
					c.Post(func() { fileTreeFlushChangedOpen(tree) })
				}
				return out
			}
			out := append([]string(nil), tree.children[""]...)
			fileManagerMu.Unlock()
			return out
		}
		childrenFn := func(path string) []string {
			fileManagerMu.Lock()
			defer fileManagerMu.Unlock()
			if onlyChanged {
				_, changedChildren, _ := fileTreeChangedRowsLocked(tree)
				return append([]string(nil), changedChildren[path]...)
			}
			kids := tree.children[path]
			if kids == nil && tree.entries[path].IsDir {
				return []string{}
			}
			return append([]string(nil), kids...)
		}

		rootDropValid := ui.NewSignal(false)
		rootDropInvalid := ui.NewSignal(false)
		treeFocusedSig := ui.NewSignal(false)

		treeEl := ui.TreeBase(rootsFn, func(p string) string { return p }, childrenFn, func(path string, r ui.TreeRow) {
			fileManagerMu.Lock()
			entry, ok := tree.entries[path]
			var changedEntries map[string]FileEntry
			if onlyChanged {
				_, _, changedEntries = fileTreeChangedRowsLocked(tree)
				entry, ok = changedEntries[path]
			}
			sortField := tree.sort.Field
			status, hasStatus := fileTreeStatusLocked(tree, path, entry.IsDir)
			deleted := onlyChanged && hasStatus && status.Status == "D"
			tree.rowBuilds++
			enterAnim := false
			needJump := false
			if ok && tree.enterDir != "" && !tree.enterAt.IsZero() && time.Since(tree.enterAt) < fileTreeEnterWindow {
				if fileManagerParentPath(path) == tree.enterDir {
					enterAnim = true
					if tree.enterMounted == nil {
						tree.enterMounted = make(map[string]struct{})
					}
					if _, mounted := tree.enterMounted[path]; !mounted {
						tree.enterMounted[path] = struct{}{}
						needJump = true
					}
				}
			} else if tree.enterDir != "" && (tree.enterAt.IsZero() || time.Since(tree.enterAt) >= fileTreeEnterWindow) {
				tree.enterDir = ""
				tree.enterAt = time.Time{}
				tree.enterMounted = nil
			}
			fileManagerMu.Unlock()
			if !ok {
				return
			}

			dropValidSig := ui.NewSignal(false)
			dropInvalidSig := ui.NewSignal(false)

			canDropRow := func() bool {
				_, canEdit := fileOpsClient(s)
				renaming := st.renameSignal().Peek().active
				return !onlyChanged && !renaming && canEdit
			}

			clipStyle := style.Of(style.Grow(1), style.MinWidth(0), style.NoShrink(true))
			if enterAnim && needJump && !reduceMotionPeek() {
				clipStyle = style.Of(clipStyle, motionUnfoldStyle)
			}
			clip := ui.Column().Key("file-tree-row-clip-" + path).
				Style(style.Dynamic(func() style.Attr {
					tree.treeRev.Get()
					fileManagerMu.Lock()
					rowDragInvalid := tree.dragInvalidPaths[path]
					fileManagerMu.Unlock()
					st := clipStyle
					if !deleted && (rowDragInvalid || dropInvalidSig.Get()) {
						st = style.Of(st, style.Cursor(style.CursorNotAllowed))
					}
					return st
				}))

			if entry.IsDir {
				clip.OnDragOver(func(payload fileTreeDragPayload, over bool) {
					if !over || !canDropRow() {
						dropValidSig.Set(false)
						dropInvalidSig.Set(false)
						fileManagerMu.Lock()
						if tree.dragHoverDir == path {
							if tree.dragHoverCancel != nil {
								tree.dragHoverCancel()
								tree.dragHoverCancel = nil
							}
							tree.dragHoverDir = ""
							tree.dragHoverStarted = time.Time{}
						}
						changed := fileTreeUpdateDragInvalidPathsLocked(tree, false, nil)
						notify := fileTreePrepareNotifyLocked(tree)
						fileManagerMu.Unlock()
						if changed {
							notify()
						}
						return
					}
					if _, reason, valid, matched := fileTreeEvaluateDrop(s, threadID, payload, path); matched {
						dropValidSig.Set(valid)
						dropInvalidSig.Set(!valid && reason != "")
						fileManagerMu.Lock()
						changed := fileTreeUpdateDragInvalidPathsLocked(tree, !valid && reason != "", payload.Paths)
						if valid && !openSet.PeekHas(path) {
							if tree.dragHoverDir != path {
								if tree.dragHoverCancel != nil {
									tree.dragHoverCancel()
								}
								tree.dragHoverDir = path
								tree.dragHoverStarted = c.Now()
								targetDir := path
								tree.dragHoverCancel = c.After(fileTreeHoverExpandDelay, func() {
									fileManagerMu.Lock()
									shouldToggle := st.tree != nil && st.tree.dragHoverDir == targetDir && !openSet.PeekHas(targetDir)
									if st.tree != nil {
										st.tree.dragHoverDir = ""
										st.tree.dragHoverStarted = time.Time{}
										st.tree.dragHoverCancel = nil
									}
									fileManagerMu.Unlock()
									if shouldToggle {
										s.fileTreeToggleDir(threadID, targetDir)
									}
								})
							}
						} else if tree.dragHoverDir == path {
							if tree.dragHoverCancel != nil {
								tree.dragHoverCancel()
								tree.dragHoverCancel = nil
							}
							tree.dragHoverDir = ""
							tree.dragHoverStarted = time.Time{}
						}
						notify := fileTreePrepareNotifyLocked(tree)
						fileManagerMu.Unlock()
						if changed {
							notify()
						}
					}
				})
				clip.OnDrop(func(payload fileTreeDragPayload, _ ui.Point) {
					dropValidSig.Set(false)
					dropInvalidSig.Set(false)
					fileManagerMu.Lock()
					if tree.dragHoverCancel != nil {
						tree.dragHoverCancel()
						tree.dragHoverCancel = nil
					}
					tree.dragHoverDir = ""
					tree.dragHoverStarted = time.Time{}
					changed := fileTreeUpdateDragInvalidPathsLocked(tree, false, nil)
					notify := fileTreePrepareNotifyLocked(tree)
					fileManagerMu.Unlock()
					if changed {
						notify()
					}
					if !canDropRow() {
						return
					}
					if movePaths, reason, valid, matched := fileTreeEvaluateDrop(s, threadID, payload, path); matched {
						if valid {
							s.moveFileTreePaths(threadID, movePaths, path)
						} else if reason != "" {
							s.setToast(reason)
						}
					}
				})
			} else {
				// 普通文件行不是目标：拦截文件行上的拖放事件，避免落到外层根目录空白区。
				clip.OnDragOver(func(_ fileTreeDragPayload, _ bool) {})
				clip.OnDrop(func(_ fileTreeDragPayload, _ ui.Point) {})
			}

			clip.Children(func() {
				inner := ui.Row().Key("file-tree-row-inner-"+path).
					Style(style.Width(style.Fill), style.Align(style.Center), style.NoShrink(true))
				inner.Children(func() {
					if depth := strings.Count(path, "/"); depth > 0 {
						ui.Box().Style(style.Width(float32(depth)*Space3), style.NoShrink(true))
					}
					arrow := ui.Box().Key("file-tree-arrow-box-" + path).
						Style(style.Dynamic(func() style.Attr {
							tree.treeRev.Get()
							fileManagerMu.Lock()
							dirLoading := !onlyChanged && entry.IsDir && tree.loading[path]
							rowDragInvalid := tree.dragInvalidPaths[path]
							fileManagerMu.Unlock()
							st := style.Of(
								style.Width(IconSM),
								style.Height(IconSM),
								style.NoShrink(true),
								style.Align(style.Center),
								style.Justify(style.Center),
							)
							if !deleted && (rowDragInvalid || dropInvalidSig.Get()) {
								st = style.Of(st, style.Cursor(style.CursorNotAllowed))
							} else if entry.IsDir && !dirLoading {
								st = style.Of(st, style.Cursor(style.CursorPointer))
							}
							return st
						}))
					if entry.IsDir {
						arrow.OnClick(func() {
							fileManagerMu.Lock()
							dirLoading := !onlyChanged && tree.loading[path]
							fileManagerMu.Unlock()
							if !dirLoading {
								s.fileTreeToggleDir(threadID, path)
							}
						})
						arrow.Children(func() {
							ui.Show(func() bool {
								tree.treeRev.Get()
								fileManagerMu.Lock()
								dirLoading := !onlyChanged && tree.loading[path]
								fileManagerMu.Unlock()
								return dirLoading
							}, func() {
								LoadingIndicator("file-tree-loading-"+path, "", IconSM, ThemeAccent())
							}, func() {
								ui.Icon(IconChevronRight()).
									Style(style.Dynamic(func() style.Attr {
										angle := float32(0)
										if r.Expanded() {
											angle = 90
										}
										st := style.Of(
											style.Width(IconSM),
											style.Height(IconSM),
											style.TextColor(ThemeSecondaryText()),
											style.Rotate(angle),
										)
										if !reduceMotion() {
											st = style.Of(st, motionPressStyle)
										}
										return st
									}))
							})
						})
					}
					ui.Box().Style(style.Width(Space1), style.NoShrink(true))

					var contentRow ui.Element
					row := ui.Row().Key("file-tree-content-"+path).
						Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center))
					rowFocusedMemo := ui.NewMemo(func() bool {
						return treeFocusedSig.Get() && selKey.Get() == path
					})
					row.Children(func() {
						props := fileManagerRowProps{
							key:         "file-tree-row-" + path,
							icon:        fileManagerEntryIcon(entry),
							name:        entry.Name,
							ignored:     entry.Ignored || deleted,
							protected:   entry.Protected,
							isDir:       entry.IsDir,
							inTree:      true,
							deleted:     deleted,
							dropValidFn: dropValidSig.Get,
							sortField:   sortField,
							selectedFn:  r.Selected,
							focusedFn:   rowFocusedMemo.Get,
							hasGit:      hasStatus,
							git:         status,
							threadID:    threadID,
							entry:       entry,
						}
						contentRow = renderFileManagerRow(s, props)
						if !deleted && contentRow.Valid() {
							contentRow.Style(style.Dynamic(func() style.Attr {
								tree.treeRev.Get()
								fileManagerMu.Lock()
								rowDragInvalid := tree.dragInvalidPaths[path]
								fileManagerMu.Unlock()
								if rowDragInvalid || dropInvalidSig.Get() {
									return style.Cursor(style.CursorNotAllowed)
								}
								return style.Attr{}
							}))
						}
					})
					if !entry.Protected && !deleted {
						// 行点击挂在 TreeBase 行节点而非子内容行，避免拦截双击触发的 OnActivate。
						r.Element().OnPress(func(down bool) {
							fileManagerMu.Lock()
							if down {
								tree.skipNextClickPath = ""
							}
							tree.pointerActivating = down
							fileManagerMu.Unlock()
						}).OnClick(func() {
							mods := c.Modifiers()
							now := time.Now()
							if c != nil {
								now = c.Now()
							}
							fileManagerMu.Lock()
							skip := tree.skipNextClickPath == entry.Path
							if skip {
								tree.skipNextClickPath = ""
							} else if mods&(ui.Shift|ui.Cmd) == 0 && entry.IsDir {
								tree.lastClickDirPath = entry.Path
								tree.lastClickDirAt = now
							} else {
								tree.lastClickDirPath = ""
								tree.lastClickDirAt = time.Time{}
							}
							fileManagerMu.Unlock()
							if skip {
								return
							}
							// TreeBase 的 OnPointer 已在按下时处理 Cmd 多选，这里只同步索引与焦点，避免再次翻转选区。
							if mods&ui.Cmd != 0 && mods&ui.Shift == 0 {
								inspectorFollowPause(s, "")
								fileManagerMu.Lock()
								if idx := fileTreeRowIndexLocked(tree, entry.Path); idx >= 0 {
									_, _, selected := fileTreeActiveSelectionLocked(tree)
									*selected = idx
								}
								tree.focusPending = true
								notify := fileTreePrepareNotifyLocked(tree)
								fileManagerMu.Unlock()
								notify()
								return
							}
							s.fileTreeClickEntry(threadID, entry, false, mods)
						})
					}
				})
			})
		}).
			Expanded(openSet).
			SelectMany(selSet).
			Select(selKey).
			OnActivate(func(_ string) {
				fileTreeOpenSelected(s, threadID)
			}).
			Style(style.Dynamic(func() style.Attr {
				bottomPad := Space2
				if selBar.Get().show {
					bottomPad = fileTreeSelectionBottomPad
				}
				st := style.Of(
					style.Overflow(style.Scroll),
					style.MinHeight(0),
					style.Grow(1),
					style.Width(style.Fill),
					style.Padding(Space2, Space2, bottomPad, Space2),
				)
				if !onlyChanged {
					st = style.Of(st, style.Radius(RadiusXS))
					st = style.Of(st, style.BorderWidth(1.5))
					st = style.Of(st, style.BorderColor(style.Transparent))
					st = style.Of(st, motionFeedback())
					if rootDropValid.Get() {
						st = style.Of(st, style.BorderColor(ThemeAccent()))
						st = style.Of(st, style.Background(ThemeAccent().Alpha(OverlayFaint)))
					}
					if rootDropInvalid.Get() {
						st = style.Of(st, style.Cursor(style.CursorNotAllowed))
					}
				}
				return st
			}))
		treeEl.Key("file-manager-tree")
		treeEl.DragRows(func(rows []int) any {
			fileManagerMu.Lock()
			visible := fileTreeVisiblePathsLocked(tree)
			fileManagerMu.Unlock()
			payload, ok := fileTreeDragPayloadFromRows(s, threadID, visible, rows)
			if !ok {
				return nil
			}
			return payload
		}).DragLabel(func(rows []int) string {
			fileManagerMu.Lock()
			visible := fileTreeVisiblePathsLocked(tree)
			fileManagerMu.Unlock()
			return fileTreeDragLabelFromRows(s, threadID, visible, rows)
		})
		applyQuietChosen(treeEl.ListElement, ThemeSelected())
		treeEl.ContextMenu(fileManagerDirMenu(s))
		treeEl.OnFocus(func(on bool) {
			treeFocusedSig.Set(on)
			fileManagerMu.Lock()
			if st.tree != nil {
				st.tree.wasFocused = on
			}
			fileManagerMu.Unlock()
		})
		activeTreeEl = treeEl

		fileManagerMu.Lock()
		if onlyChanged {
			tree.changedTreeEl = treeEl
		} else {
			tree.treeEl = treeEl
		}
		fileManagerMu.Unlock()

		treeEl.OnDragOver(func(payload fileTreeDragPayload, over bool) {
			if onlyChanged || !over {
				rootDropValid.Set(false)
				rootDropInvalid.Set(false)
				return
			}
			_, canEdit := fileOpsClient(s)
			renaming := st.renameSignal().Peek().active
			if renaming || !canEdit {
				rootDropValid.Set(false)
				rootDropInvalid.Set(false)
				return
			}
			if _, reason, valid, matched := fileTreeEvaluateDrop(s, threadID, payload, ""); matched {
				rootDropValid.Set(valid)
				rootDropInvalid.Set(!valid && reason != "")
				fileManagerMu.Lock()
				changed := fileTreeUpdateDragInvalidPathsLocked(tree, !valid && reason != "", payload.Paths)
				notify := fileTreePrepareNotifyLocked(tree)
				fileManagerMu.Unlock()
				if changed {
					notify()
				}
			}
		})
		treeEl.OnDrop(func(payload fileTreeDragPayload, _ ui.Point) {
			rootDropValid.Set(false)
			rootDropInvalid.Set(false)
			fileManagerMu.Lock()
			changed := fileTreeUpdateDragInvalidPathsLocked(tree, false, nil)
			notify := fileTreePrepareNotifyLocked(tree)
			fileManagerMu.Unlock()
			if changed {
				notify()
			}
			if onlyChanged {
				return
			}
			_, canEdit := fileOpsClient(s)
			renaming := st.renameSignal().Peek().active
			if renaming || !canEdit {
				return
			}
			if movePaths, reason, valid, matched := fileTreeEvaluateDrop(s, threadID, payload, ""); matched {
				if valid {
					s.moveFileTreePaths(threadID, movePaths, "")
				} else if reason != "" {
					s.setToast(reason)
				}
			}
		})

		if !onlyChanged {
			// 箭头与键盘操作由 ui.Tree 内部直接修改 openSet，监听 Keys 变化即可接上懒加载与落盘。
			prevOpen := fileTreeOpenSnapshot(tree)
			ui.WatchFunc(openSet.Keys, func(keys, _ []string) {
				var opened []string
				nextMap := make(map[string]struct{}, len(keys))
				for _, k := range keys {
					nextMap[k] = struct{}{}
					if _, ok := prevOpen[k]; !ok {
						opened = append(opened, k)
					}
				}
				changed := len(opened) > 0 || len(nextMap) != len(prevOpen)
				prevOpen = nextMap
				sort.Strings(opened)

				// 展开集合会在持有 fileManagerMu 时修改，因此必须在同步 flush 之外加锁处理。
				applyOpen := func() {
					fileManagerMu.Lock()
					if changed {
						fileTreeBumpOutlineGenLocked(tree)
					}
					if len(opened) > 0 {
						st.dir = opened[len(opened)-1]
					}
					var needLoad []string
					for _, dir := range opened {
						if tree.children[dir] == nil && !tree.loading[dir] {
							needLoad = append(needLoad, dir)
						}
					}
					notify := fileTreePrepareNotifyLocked(tree)
					fileManagerMu.Unlock()
					notify()

					for _, dir := range needLoad {
						s.fileTreeLoadDir(threadID, dir)
					}
					if changed {
						inspectorFollowPause(s, threadID)
						inspectorRemember(s)
					}
				}
				if c != nil {
					c.Post(applyOpen)
				} else {
					applyOpen()
				}
			}, nil)
		}

		ui.Watch(tree.focusPendingSig.Get, func(pending, _ bool) {
			if !pending {
				return
			}
			fileManagerMu.Lock()
			tree.focusPending = false
			fileManagerMu.Unlock()
			tree.focusPendingSig.Set(false)
			if activeTreeEl != nil && activeTreeEl.Valid() {
				activeTreeEl.Focus()
			}
		})

		syncTreeEffects := func() {
			fileManagerMu.Lock()
			reveal := tree.revealPath
			restoreAnc := tree.restoreAnchor
			pendingOpen := tree.pendingOpen
			tree.pendingOpen = ""
			focusPending := tree.focusPending
			tree.focusPending = false

			revealIdx := -1
			if reveal != "" {
				if idx := fileTreeRowIndexLocked(tree, reveal); idx >= 0 {
					revealIdx = idx
					sel, selKey, selectedIdx := fileTreeActiveSelectionLocked(tree)
					sel.Clear()
					sel.Add(reveal)
					*selectedIdx = idx
					selKey.Set(reveal)
					tree.revealPath = ""
					focusPending = true
				} else if onlyChanged || (tree.children[""] != nil && len(tree.loading) == 0) {
					tree.revealPath = ""
				}
			}

			restoreIdx := -1
			if !onlyChanged && restoreAnc != "" {
				if idx := fileTreeRowIndexLocked(tree, restoreAnc); idx >= 0 {
					restoreIdx = idx
					tree.restoreAnchor = ""
				} else if tree.children[""] != nil && len(tree.loading) == 0 {
					tree.restoreAnchor = ""
				}
			}
			visible := fileTreeVisiblePathsLocked(tree)
			if !onlyChanged && activeTreeEl != nil && activeTreeEl.Valid() {
				if first, _ := activeTreeEl.Visible(); first >= 0 && first < len(visible) {
					tree.anchor = visible[first]
				}
			}
			fileManagerMu.Unlock()

			if tree.focusPendingSig.Peek() {
				if c != nil {
					c.Post(func() { tree.focusPendingSig.Set(false) })
				} else {
					tree.focusPendingSig.Set(false)
				}
			}
			if revealIdx >= 0 && activeTreeEl != nil && activeTreeEl.Valid() {
				activeTreeEl.ScrollTo(revealIdx, 0)
			}
			if restoreIdx >= 0 && activeTreeEl != nil && activeTreeEl.Valid() {
				activeTreeEl.ScrollTo(restoreIdx, style.Start)
			}
			if focusPending && activeTreeEl != nil && activeTreeEl.Valid() {
				activeTreeEl.Focus()
			}
			if pendingOpen != "" {
				s.openFileManagerFile(threadID, pendingOpen, true)
			}
		}
		syncTreeEffects()
		ui.Watch(tree.treeRev.Get, func(_, _ uint64) {
			syncTreeEffects()
		})

		ui.OnCleanup(func() {
			fileManagerMu.Lock()
			if tree.dragHoverCancel != nil {
				tree.dragHoverCancel()
				tree.dragHoverCancel = nil
			}
			tree.dragHoverDir = ""
			tree.dragHoverStarted = time.Time{}
			if !onlyChanged && activeTreeEl != nil {
				visible := fileTreeVisiblePathsLocked(tree)
				if first, _ := activeTreeEl.Visible(); first >= 0 && first < len(visible) {
					tree.anchor = visible[first]
					tree.restoreAnchor = visible[first]
				}
			}
			fileManagerMu.Unlock()
		})

		ui.Dynamic(func() {
			sb := selBar.Get()
			if sb.show {
				renderFileTreeSelectionBar(s, threadID, sb.count, sb.totalSize, sb.hasDir, sb.hasProtected, sb.canEdit)
			}
		})
	})
}

// fileTreeUpdateDragInvalidPathsLocked 同步上一帧拖动命中非法目标的源路径集合；调用方持 fileManagerMu。
func fileTreeUpdateDragInvalidPathsLocked(tree *fileTreeState, dragInvalid bool, paths []string) bool {
	if tree == nil {
		return false
	}
	if !dragInvalid || len(paths) == 0 {
		if len(tree.dragInvalidPaths) == 0 {
			return false
		}
		tree.dragInvalidPaths = nil
		return true
	}
	next := make(map[string]bool, len(paths))
	for _, p := range paths {
		next[p] = true
	}
	if len(tree.dragInvalidPaths) == len(next) {
		same := true
		for p := range next {
			if !tree.dragInvalidPaths[p] {
				same = false
				break
			}
		}
		if same {
			return false
		}
	}
	tree.dragInvalidPaths = next
	return true
}

// fileTreeOpenSelected 用 Enter 或双击打开当前选中文件（固定 tab）或切换目录展开状态。
func fileTreeOpenSelected(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	if st.querySignal().Peek() != "" {
		return false
	}
	fileManagerMu.Lock()
	tree := st.tree
	if tree == nil {
		fileManagerMu.Unlock()
		return false
	}
	visible := fileTreeVisiblePathsLocked(tree)
	_, selection, selectedKey, _ := func() (*ui.Set[string], *ui.Set[string], *ui.Signal[string], *int) {
		sel, sk, sIdx := fileTreeActiveSelectionLocked(tree)
		return fileTreeActiveOpenLocked(tree), sel, sk, sIdx
	}()
	selected := tree.selected
	entries := tree.entries
	if tree.onlyChanged {
		selected = tree.changedSelected
		_, _, entries = fileTreeChangedRowsLocked(tree)
	}
	var entry FileEntry
	var found bool
	if curKey := selectedKey.Peek(); curKey != "" && selection.PeekHas(curKey) {
		entry, found = entries[curKey]
	}
	if !found && selected >= 0 && selected < len(visible) {
		path := visible[selected]
		if selection.PeekHas(path) {
			entry, found = entries[path]
		}
	}
	if !found && selection.PeekLen() == 1 {
		for _, path := range selection.PeekKeys() {
			entry, found = entries[path]
			break
		}
	}
	deleted := found && tree.onlyChanged && tree.git[entry.Path].Status == "D"
	if !found || entry.Protected || deleted {
		fileManagerMu.Unlock()
		return false
	}
	now := time.Now()
	if tree.uiCtx != nil {
		now = tree.uiCtx.Now()
	}
	skipDirToggle := false
	if tree.pointerActivating {
		// 双击第二击按下时 OnActivate 先于松开的 OnClick 触发，标记跳过松开时的点击回调。
		tree.skipNextClickPath = entry.Path
		skipDirToggle = entry.IsDir &&
			tree.lastClickDirPath == entry.Path &&
			!tree.lastClickDirAt.IsZero() &&
			now.Sub(tree.lastClickDirAt) >= 0 &&
			now.Sub(tree.lastClickDirAt) <= fileTreeDoubleClickWindow
		if skipDirToggle {
			tree.lastClickDirPath = ""
			tree.lastClickDirAt = time.Time{}
		}
	}
	fileManagerMu.Unlock()
	if skipDirToggle {
		return true
	}
	s.fileTreeClickEntry(threadID, entry, !entry.IsDir, 0)
	return true
}

// renderFileTreeSelectionBar 渲染文件树底部的浮动多选操作条。
func renderFileTreeSelectionBar(s *chatState, threadID string, count int, totalSize int64, hasDir, hasProtected, canEdit bool) {
	summary := locale.T("sideFileSelSummary", "count", count)
	if !hasDir {
		summary = locale.T("sideFileSelSummarySize", "count", count, "size", formatFileSize(totalSize))
	}

	bar := ui.Row().Key("file-tree-selection-bar").
		Style(
			style.Position(style.Absolute),
			style.Left(Space2),
			style.Right(Space2),
			style.Bottom(Space2),
			style.Height(fileTreeSelectionBarHeight),
			style.Padding(0, Space2, 0, Space3),
			style.Radius(RadiusMD),
			style.Background(ThemeSurfacePopover()),
			style.BorderWidth(Hairline),
			style.BorderColor(ThemeBorder()),
			style.Align(style.Center),
			style.Gap(Space1), motionPopover(motionRiseOffset),
		)
	bar = applyElevation(bar, ElevPopover)

	bar.Children(func() {
		ui.Text(summary).
			Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.MinWidth(0), style.Grow(1))

		renderBarBtn := func(key, label, tooltip string, icon *ui.SVG, danger, disabled bool, onClick func()) {
			st := style.Of(
				style.Width(ControlSM),
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
			)
			if !disabled {
				hoverBg := ThemeHover()
				if danger {
					hoverBg = ThemeDanger().Alpha(0.10)
				}
				st = style.Of(st, motionPressScale(false),
					style.Hover(style.Background(hoverBg)),
					style.Pressed(style.Scale(0.975)))
			}
			btn := ui.ButtonBase().Key(key).
				Label(label).
				Tooltip(tooltip).
				Style(st).
				Disabled(disabled)
			focusRing(btn)
			hovered := ui.NewSignal(false)
			if !disabled {
				if danger {
					btn.OnHover(func(in bool) { hovered.Set(in) })
				}
				btn.OnClick(func() {
					onClick()
				})
			}
			btn.Children(func() {
				ui.Icon(icon).Style(style.Dynamic(func() style.Attr {
					color := ThemeSecondaryText()
					if disabled {
						color = ThemeTertiaryText()
					} else if danger && hovered.Get() {
						color = ThemeDanger()
					}
					return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(color))
				}))
			})
		}

		ui.Row().Key("file-tree-selection-actions").
			Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space0)).
			Children(func() {
				renderBarBtn("file-tree-sel-ref", locale.T("sideFileRefShort"), locale.T("sideFileReferenceToInput"), IconPaperclip(), false, false, func() {
					if payload, ok := fileTreeSelectionDragReference(s, threadID); ok {
						s.addInspectorFileRefs(payload.refs())
					}
				})
				renderBarBtn("file-tree-sel-copy", locale.T("sideFileCopyPath"), locale.T("sideFileCopyPath"), IconCopy(), false, false, func() {
					fileManagerCopyTreeSelectedPaths(s, false)
				})
				trashLabel := trashActionLabel()
				renderBarBtn("file-tree-sel-trash", trashLabel, trashLabel+" ("+shortcutDisplay("⌘⌫")+")", IconTrash2(), true, hasProtected || !canEdit, func() {
					s.fileTreeTrashSelection()
				})
				renderBarBtn("file-tree-sel-clear", locale.T("sideFileClearShort"), locale.T("sideFileClearSelTip"), IconX(), false, false, func() {
					s.fileTreeCollapseSelection()
				})
			})
	})
}
