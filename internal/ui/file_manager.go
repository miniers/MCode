package mcodeui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/locale"
)

// 文件管理面板的一次性尺寸：令牌刻度覆盖不到的档位，集中在这里避免散落成字面量。
const (
	fileManagerHeaderHeight  float32 = 40  // 列表头与文件头的高度
	fileManagerErrorMaxWidth float32 = 300 // 错误文案的最大宽度
	fileManagerIconTiny      float32 = 8   // 清除搜索的叉号
	fileManagerIconLock      float32 = 12  // 受保护文件锁图标
	fileManagerIconAlert     float32 = 24  // 错误占位图标
)

// 文件预览的分块大小与上限：文本首块 64 KiB、累计 512 KiB；图片按 256 KiB 拼接、上限 8 MiB。
// 面板是只读预览，超限后停止加载并提示，避免一次点开超大文件把整段内容灌进内存。
const (
	fileManagerTextChunkSize  int64 = 65536
	fileManagerTextMaxBytes         = 512 * 1024
	fileManagerImageChunkSize int64 = 262144
	fileManagerImageMaxBytes        = 8 * 1024 * 1024
	// fileManagerSearchDebounce 是搜索框输入后的防抖间隔。
	fileManagerSearchDebounce = 200 * time.Millisecond
)

var (
	fileManagerMu     sync.Mutex
	fileManagerStates = make(map[*chatState]*fileManagerState)
)

type fileManagerSearchView struct {
	searching bool
	results   []FileMatch
	truncated bool
	err       string
}

func fileManagerSearchViewEqual(a, b fileManagerSearchView) bool {
	return a.searching == b.searching &&
		a.truncated == b.truncated &&
		a.err == b.err &&
		slices.Equal(a.results, b.results)
}

type fileManagerSearchShape struct {
	kind   string
	errMsg string
}

// fileManagerState 维护文件管理面板的状态。
// 树导航（tree）与文件预览共用一个面板：tabs 里是按打开顺序排列的预览 tab，
// active 是当前 tab 的路径，showList 为 true 时窄栏显示树而不是内容。
// gen 是会话代数，异步结果回来时代数不符即丢弃；tab 的内容请求各有自己的代数。
type fileManagerState struct {
	threadID string
	dir      string // 树的当前目录：新建入口与目录菜单使用
	err      string // 根目录读取错误

	querySig          *ui.Signal[string]
	searchFocusSig    *ui.Signal[bool]
	searchSig         *ui.Signal[fileManagerSearchView]
	searchSelectedSig *ui.Signal[int]
	searchRevealSig   *ui.Signal[bool]
	searchGen         int
	panelFocused      bool
	panel             ui.Element

	// 预览 tab 与拆分状态：拆分时第一栏固定为 splitAnchor，第二栏为 splitSide；
	// splitVertical 为 true 表示上下分栏，false（默认）表示左右分栏，取消拆分后保留这个偏好。
	tabs               []*fileManagerTab
	tabsScroll         *ui.ScrollState
	active             string
	showList           bool
	splitAnchor        string
	splitSide          string
	splitVertical      bool
	focusedPane        int    // 拆分模式下最近激活/交互的栏位下标（0 或 1）
	previewFocusPath   string // 当前拥有键盘焦点的可搜索预览栏 tab 路径
	previewFocusPrefix string // 当前拥有键盘焦点的可搜索预览栏 keyPrefix
	pendingFindKey     string // 切回源码或等待编辑器状态建立后待打开的查找栏 keyPrefix+path
	pendingPaneFocus   bool   // 快捷键切标签后把焦点保持在内容栏

	// tree 是文件树导航状态；宽栏并排时与内容共用右栏，窄栏与内容二选一。
	tree *fileTreeState
	// treeNavOpen 记录用户是否主动展开宽栏导航；窄栏不改变它。
	treeNavOpen bool

	// codeViews 是本窗口代码预览的编辑器状态缓存，key 为「栏位前缀 + 路径」。
	// 它只在这个窗口的 UI 渲染线程读写（渲染与 prune 都在每帧渲染里执行），不受 fileManagerMu 保护，
	// 也不进入面板快照；按窗口隔离，避免多窗口共用一个状态或被别的窗口的 prune 删掉。
	codeViews map[string]*fileManagerCodePreview

	// 新建 / 移到废纸篓的弹窗；同一时刻只开一个。
	opsSig *ui.Signal[fileManagerOpsDialog]
	// opsNameDraftSig 是写操作弹窗输入框绑定的草稿文字，只在 UI 线程读写、后台不碰。
	opsNameDraftSig *ui.Signal[string]
	// opsSeq 是弹窗的代数计数器，只增不减：关掉再开时旧请求不会撞上新弹窗。
	opsSeq int

	// renameSig / renameDraftSig 是文件树与搜索列表的行内重命名状态。
	renameSig      *ui.Signal[fileManagerInlineRename]
	renameDraftSig *ui.Signal[string]
	renameSeq      int

	// discardConfirmSig 是关闭未保存标签页时的丢弃确认弹窗状态。
	discardConfirmSig *ui.Signal[fileManagerDiscardConfirm]

	tabsRev  *ui.Signal[uint64]
	width    float32 // 内容的实际布局宽度；偏好宽度只存于 Inspector。
	widthSig *ui.Signal[float32]
	gen      int
}

func initFileManagerSignalsLocked(st *fileManagerState) {
	if st == nil {
		return
	}
	if st.querySig == nil {
		st.querySig = ui.NewSignal("")
	}
	if st.searchFocusSig == nil {
		st.searchFocusSig = ui.NewSignal(false)
	}
	if st.searchSig == nil {
		st.searchSig = ui.NewSignalFunc(fileManagerSearchView{}, fileManagerSearchViewEqual)
	}
	if st.searchSelectedSig == nil {
		st.searchSelectedSig = ui.NewSignal(0)
	}
	if st.searchRevealSig == nil {
		st.searchRevealSig = ui.NewSignal(false)
	}
	if st.opsSig == nil {
		st.opsSig = ui.NewSignal(fileManagerOpsDialog{})
	}
	if st.opsNameDraftSig == nil {
		st.opsNameDraftSig = ui.NewSignal("")
	}
	if st.renameSig == nil {
		st.renameSig = ui.NewSignal(fileManagerInlineRename{})
	}
	if st.renameDraftSig == nil {
		st.renameDraftSig = ui.NewSignal("")
	}
	if st.discardConfirmSig == nil {
		st.discardConfirmSig = ui.NewSignal(fileManagerDiscardConfirm{})
	}
	if st.tabsRev == nil {
		st.tabsRev = ui.NewSignal(uint64(0))
	}
	if st.widthSig == nil {
		st.widthSig = ui.NewSignal(st.width)
	}
}

func (st *fileManagerState) querySignal() *ui.Signal[string] {
	if st.querySig == nil {
		st.querySig = ui.NewSignal("")
	}
	return st.querySig
}

func (st *fileManagerState) searchFocusSignal() *ui.Signal[bool] {
	if st.searchFocusSig == nil {
		st.searchFocusSig = ui.NewSignal(false)
	}
	return st.searchFocusSig
}

func (st *fileManagerState) searchSignal() *ui.Signal[fileManagerSearchView] {
	if st.searchSig == nil {
		st.searchSig = ui.NewSignalFunc(fileManagerSearchView{}, fileManagerSearchViewEqual)
	}
	return st.searchSig
}

func (st *fileManagerState) searchSelectedSignal() *ui.Signal[int] {
	if st.searchSelectedSig == nil {
		st.searchSelectedSig = ui.NewSignal(0)
	}
	return st.searchSelectedSig
}

func (st *fileManagerState) searchRevealSignal() *ui.Signal[bool] {
	if st.searchRevealSig == nil {
		st.searchRevealSig = ui.NewSignal(false)
	}
	return st.searchRevealSig
}

func (st *fileManagerState) opsSignal() *ui.Signal[fileManagerOpsDialog] {
	if st.opsSig == nil {
		st.opsSig = ui.NewSignal(fileManagerOpsDialog{})
	}
	return st.opsSig
}

func (st *fileManagerState) opsNameDraftSignal() *ui.Signal[string] {
	if st.opsNameDraftSig == nil {
		st.opsNameDraftSig = ui.NewSignal("")
	}
	return st.opsNameDraftSig
}

func (st *fileManagerState) renameSignal() *ui.Signal[fileManagerInlineRename] {
	if st.renameSig == nil {
		st.renameSig = ui.NewSignal(fileManagerInlineRename{})
	}
	return st.renameSig
}

func (st *fileManagerState) renameDraftSignal() *ui.Signal[string] {
	if st.renameDraftSig == nil {
		st.renameDraftSig = ui.NewSignal("")
	}
	return st.renameDraftSig
}

func (st *fileManagerState) discardConfirmSignal() *ui.Signal[fileManagerDiscardConfirm] {
	if st.discardConfirmSig == nil {
		st.discardConfirmSig = ui.NewSignal(fileManagerDiscardConfirm{})
	}
	return st.discardConfirmSig
}

func (st *fileManagerState) widthSignal() *ui.Signal[float32] {
	if st.widthSig == nil {
		st.widthSig = ui.NewSignal(st.width)
	}
	return st.widthSig
}

func (st *fileManagerState) tabsRevSignal() *ui.Signal[uint64] {
	if st.tabsRev == nil {
		st.tabsRev = ui.NewSignal(uint64(0))
	}
	return st.tabsRev
}

func fileManagerTabsChanged(s *chatState) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	postFileManagerUI(s, s.uiContext(), func() {
		sig := st.tabsRevSignal()
		sig.Set(sig.Peek() + 1)
	})
}

func postFileManagerUI(s *chatState, c *ui.Context, fn func()) {
	if c != nil {
		c.Post(fn)
		return
	}
	if s == nil {
		fn()
		return
	}
	hostCtx, flyCtx := s.uiContexts()
	if hostCtx == nil && flyCtx == nil {
		fn()
		return
	}
	if flyCtx == nil || flyCtx == hostCtx {
		hostCtx.Post(fn)
		return
	}
	if hostCtx == nil {
		flyCtx.Post(fn)
		return
	}
	var ran atomic.Bool
	runOnce := func() {
		if ran.CompareAndSwap(false, true) {
			fn()
		}
	}
	hostCtx.Post(runOnce)
	flyCtx.Post(runOnce)
}

func fileManagerResetSignals(st *fileManagerState) {
	if st == nil {
		return
	}
	st.querySignal().Set("")
	st.searchFocusSignal().Set(false)
	st.searchSignal().Set(fileManagerSearchView{})
	st.searchSelectedSignal().Set(0)
	st.searchRevealSignal().Set(false)
	st.opsSignal().Set(fileManagerOpsDialog{})
	st.opsNameDraftSignal().Set("")
	st.renameSignal().Set(fileManagerInlineRename{})
	st.renameDraftSignal().Set("")
	st.discardConfirmSignal().Set(fileManagerDiscardConfirm{})
}

// getFileManagerState 获取或初始化当前 chatState 的文件管理面板状态。
func getFileManagerState(s *chatState) *fileManagerState {
	if s == nil {
		return nil
	}
	slot := inspectorSession(s)
	if slot == nil {
		return nil
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	initFileManagerSignalsLocked(slot.Files)
	fileManagerStates[s] = slot.Files
	return slot.Files
}

// isFileManagerOpen 返回文件管理面板当前是否展开。
func isFileManagerOpen(s *chatState) bool {
	return inspectorPaneOpen(s, sidePaneFileID)
}

// toggleFileManager 切换文件管理面板；打开时关闭改动面板与网页预览，三者互斥。
func toggleFileManager(s *chatState) {
	if s == nil {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	if inspectorSelect(s, sidePaneFileID, true) {
		threadID, workDir := getSelectedThreadWorkDir(s)
		if workDir == "" || threadID == "" {
			threadID = ""
		}
		if threadID != "" {
			s.prepareFileManagerTree(threadID)
		}
	}
	s.invalidate()
}

// closeFileManager 关闭文件管理面板；已打开的 tab 保留，再次打开面板时仍在。
func closeFileManager(s *chatState) {
	if s == nil {
		return
	}
	if inspectorPaneOpen(s, sidePaneFileID) {
		inspectorClose(s)
	}
}

// loadFileManagerDir 兼容旧的目录入口：切换会话时重置面板，否则展开并刷新该目录。
// 树导航取代了平铺目录，目录打开不再替换内容，只影响树的展开状态。
func (s *chatState) loadFileManagerDir(threadID, dir string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	dir = strings.Trim(strings.TrimSpace(dir), "/")

	fileManagerMu.Lock()
	if threadID == "" {
		reset := fileManagerResetForThreadLocked(st, "")
		st.loadingResetLocked()
		if st.tree != nil && st.tree.uiCtx == nil {
			st.tree.uiCtx = s.uiContext()
		}
		notify := fileTreePrepareNotifyLocked(st.tree)
		fileManagerMu.Unlock()
		notify()
		if reset {
			fileManagerResetSignals(st)
			fileManagerTabsChanged(s)
		}
		s.invalidate()
		return
	}
	reset := false
	if st.threadID != threadID {
		reset = fileManagerResetForThreadLocked(st, threadID)
	}
	tree := ensureFileTreeLocked(st)
	if tree.uiCtx == nil {
		tree.uiCtx = s.uiContext()
	}
	if tree.open == nil {
		tree.open = ui.NewSet[string]()
	}
	var toOpen []string
	var openSet *ui.Set[string]
	for _, path := range fileTreeAncestors(dir) {
		if path != "" && !tree.open.PeekHas(path) {
			toOpen = append(toOpen, path)
		}
	}
	var notify func()
	if len(toOpen) > 0 {
		openSet = tree.open
		fileTreeBumpOutlineGenLocked(tree)
		notify = fileTreePrepareNotifyLocked(tree)
	}
	st.dir = dir
	fileManagerMu.Unlock()
	if reset {
		fileManagerResetSignals(st)
		fileManagerTabsChanged(s)
	}
	if openSet != nil {
		for _, path := range toOpen {
			openSet.Add(path)
		}
	}
	if notify != nil {
		notify()
	}

	// 兼容旧入口的刷新语义：目标目录标记过期后重新读取，其它已加载目录不受影响。
	fileTreeInvalidate(s, threadID, []string{dir})
	s.invalidate()
}

// prepareFileManagerTree 在右栏显示前对齐会话与树状态，并在根目录未加载时发起读取。
func (s *chatState) prepareFileManagerTree(threadID string) {
	st := getFileManagerState(s)
	if st == nil || threadID == "" {
		return
	}
	fileManagerMu.Lock()
	reset := false
	if st.threadID != threadID {
		reset = fileManagerResetForThreadLocked(st, threadID)
	}
	tree := ensureFileTreeLocked(st)
	if tree.uiCtx == nil {
		tree.uiCtx = s.uiContext()
	}
	needRoot := tree.children[""] == nil && !tree.loading[""]
	fileManagerMu.Unlock()
	if reset {
		fileManagerResetSignals(st)
		fileManagerTabsChanged(s)
	}
	if needRoot {
		s.fileTreeLoadDir(threadID, "")
	}
}

// fileManagerResetForThreadLocked 清空上一个会话的 tab 与树缓存，保留当前会话的恢复偏好。
// 调用方持 fileManagerMu。
func fileManagerResetForThreadLocked(st *fileManagerState, threadID string) bool {
	prev := st.threadID
	if prev == threadID {
		return false
	}
	st.gen++
	st.searchGen++
	st.opsSeq++
	st.renameSeq++
	st.threadID = threadID
	st.dir = ""
	st.showList = true
	st.err = ""
	st.tabs = nil
	st.tabsScroll = ui.NewScrollState()
	st.active = ""
	st.splitAnchor = ""
	st.splitSide = ""
	st.focusedPane = 0
	st.previewFocusPath = ""
	st.previewFocusPrefix = ""
	st.pendingFindKey = ""
	st.pendingPaneFocus = false
	st.panelFocused = false
	// 新会话的树从空缓存开始；若刚由会话偏好初始化且未加载数据，保留其恢复字段与排序设置。
	var seeded *fileTreeState
	if prev == "" && threadID != "" {
		seeded = st.tree
	}
	st.tree = nil
	tree := ensureFileTreeLocked(st)
	if seeded != nil {
		tree.restoreExpanded = seeded.restoreExpanded
		tree.restoreActive = seeded.restoreActive
		tree.restoreAnchor = seeded.restoreAnchor
		tree.anchor = seeded.anchor
		tree.sort = seeded.sort
		tree.navWidth = seeded.navWidth
		tree.hideIgnored = seeded.hideIgnored
	}
	modalDragReset(modalDragFileManagerOp)
	return true
}

// loadingResetLocked 清除根目录加载状态，用于没有工作区的空会话。
func (st *fileManagerState) loadingResetLocked() {
	if st.tree != nil {
		if st.tree.loading[""] || st.err != "" {
			delete(st.tree.loading, "")
			fileTreeBumpOutlineGenLocked(st.tree)
		}
	}
	st.err = ""
}

// fileManagerSearch 按防抖间隔在后台搜索文件；过期结果用 searchGen 丢弃。
func (s *chatState) fileManagerSearch(threadID, query string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	fileManagerMu.Lock()
	st.searchGen++
	gen := st.searchGen
	dirGen := st.gen
	fileManagerMu.Unlock()

	st.querySignal().Set(query)
	st.searchSelectedSignal().Set(0)
	st.searchRevealSignal().Set(false)
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		st.searchSignal().Set(fileManagerSearchView{})
		return
	}
	st.searchSignal().Set(fileManagerSearchView{searching: true})

	c := s.uiContext()
	go func(tid, q string) {
		time.Sleep(fileManagerSearchDebounce)
		fileManagerMu.Lock()
		if st.searchGen != gen || st.gen != dirGen || st.threadID != tid {
			fileManagerMu.Unlock()
			return
		}
		fileManagerMu.Unlock()

		var result FileSearchResult
		var err error
		if searcher, ok := s.client.(FileEntrySearcher); ok {
			result, err = searcher.SearchFileEntries(context.Background(), tid, q)
		} else {
			result.Entries, err = s.client.SearchFiles(context.Background(), tid, q)
		}

		nextView := fileManagerSearchView{}
		if err != nil {
			nextView.err = err.Error()
		} else {
			nextView.results = append([]FileMatch(nil), result.Entries...)
			nextView.truncated = result.Truncated
		}

		postFileManagerUI(s, c, func() {
			fileManagerMu.Lock()
			stale := st.searchGen != gen || st.gen != dirGen || st.threadID != tid
			fileManagerMu.Unlock()
			if stale || strings.TrimSpace(st.querySignal().Peek()) != q {
				return
			}
			st.searchRevealSignal().Set(false)
			st.searchSelectedSignal().Set(0)
			st.searchSignal().Set(nextView)
		})
	}(threadID, trimmed)
}

// renderFileManagerPanel 渲染右侧只读文件管理面板。
// 宽于 560 DIP 且用户展开导航时，树与内容并排；窄栏两者二选一，由内容头部的返回按钮切换。
func renderFileManagerPanel(s *chatState) {
	if s == nil {
		return
	}
	c := ui.Current()
	s.bindUIContext(c)
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	if st.tree != nil {
		fileTreeBindContextLocked(st.tree, c)
	}
	fileManagerMu.Unlock()

	type fileManagerThreadDir struct {
		threadID string
		workDir  string
	}
	threadDirMemo := ui.NewMemo(func() fileManagerThreadDir {
		s.selectionSignal().Get()
		s.catalogSignal().Get()
		getChatHeaderState(s).gitSignal().Get()
		tid, wdir := getSelectedThreadWorkDir(s)
		return fileManagerThreadDir{threadID: tid, workDir: wdir}
	})

	type fileManagerLayoutKey struct {
		treeOnly bool
		narrow   bool
		navOpen  bool
		threadID string
		workDir  string
	}
	widthSig := st.widthSignal()
	tabsRevSig := st.tabsRevSignal()
	readLayout := func() (fileManagerLayoutKey, fileManagerPanelSnapshot, float32, float32) {
		tabsRevSig.Get()
		sigWidth := widthSig.Get()
		td := threadDirMemo.Get()
		tid, wdir := td.threadID, td.workDir
		fileManagerMu.Lock()
		syncFileManagerDirtyLocked(st)
		width := st.width
		if sigWidth > 0 {
			width = sigWidth
		}
		navOpen := st.treeNavOpen
		rawNavWidth := float32(0)
		if st.tree != nil {
			rawNavWidth = st.tree.navWidth
		}
		snap := fileManagerSnapshotLocked(st)
		hasActive := false
		if _, ok := snap.activeTab(); ok {
			hasActive = true
		}
		narrow := width < fileTreeSplitMinWidth
		treeOnly := !hasActive
		if narrow {
			treeOnly = !hasActive || snap.showList
		}
		if st.tree != nil {
			if st.tree.lastTreeOnlyInit && st.tree.lastTreeOnly != treeOnly && st.tree.wasFocused {
				st.tree.focusPending = true
			}
			st.tree.lastTreeOnlyInit = true
			st.tree.lastTreeOnly = treeOnly
		}
		if treeOnly {
			st.previewFocusPath = ""
			st.previewFocusPrefix = ""
		}
		fileManagerMu.Unlock()
		return fileManagerLayoutKey{
			treeOnly: treeOnly,
			narrow:   narrow,
			navOpen:  navOpen,
			threadID: tid,
			workDir:  wdir,
		}, snap, width, rawNavWidth
	}

	if ins := inspectorSession(s); ins != nil {
		tabsSig, _ := s.inspectorTabsSignal(readInspectorTabsSnapshot(s, ins))
		type fileManagerActiveWatch struct {
			threadID string
			workDir  string
			visible  bool
		}
		ui.Watch(func() fileManagerActiveWatch {
			tabsSig.Get()
			td := threadDirMemo.Get()
			curIns := inspectorSession(s)
			visible := false
			if curIns != nil {
				s.mu.Lock()
				visible = curIns.Open && curIns.Active == sidePaneFileID
				s.mu.Unlock()
			}
			return fileManagerActiveWatch{
				threadID: td.threadID,
				workDir:  td.workDir,
				visible:  visible,
			}
		}, func(cur, _ fileManagerActiveWatch) {
			if cur.threadID == "" || cur.workDir == "" {
				return
			}
			s.prepareFileManagerTree(cur.threadID)
			if cur.visible {
				if curIns := inspectorSession(s); curIns != nil {
					s.mu.Lock()
					files := curIns.Files
					s.mu.Unlock()
					fileTreeWatchTick(s, files, cur.threadID)
				}
			}
		})
	} else {
		ui.Watch(threadDirMemo.Get, func(td, _ fileManagerThreadDir) {
			if td.threadID != "" && td.workDir != "" {
				s.prepareFileManagerTree(td.threadID)
			}
		})
	}

	layoutMemo := ui.NewMemo(func() fileManagerLayoutKey {
		k, _, _, _ := readLayout()
		return k
	})

	initThreadID, _ := getSelectedThreadWorkDir(s)
	panel := inspectorFollowSurface(s, initThreadID, "file-manager-panel").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 0, Hairline))
	fileManagerMu.Lock()
	st.panel = panel
	fileManagerMu.Unlock()
	ui.OnCleanup(func() {
		fileManagerMu.Lock()
		if st.panel == panel {
			st.panel = ui.Element{}
			st.panelFocused = false
		}
		fileManagerMu.Unlock()
	})
	ui.Watch(panel.FocusWithin, func(on, _ bool) {
		fileManagerMu.Lock()
		if st.panel == panel {
			st.panelFocused = on
		}
		fileManagerMu.Unlock()
	})
	panel.OnKey(func(k ui.KeyEvent) bool {
		if fileManagerOpsOpen(s) {
			return false
		}
		switch {
		case k.Mods == ui.Cmd && k.Key == ui.KeyF:
			return fileManagerFocusSearch(s)
		case k.Mods == ui.Cmd && k.Key == ui.KeyR:
			return fileManagerRefresh(s)
		case k.Mods == (ui.Cmd|ui.Shift) && k.Key == ui.KeyBracketLeft:
			return fileManagerStepTab(s, -1)
		case k.Mods == (ui.Cmd|ui.Shift) && k.Key == ui.KeyBracketRight:
			return fileManagerStepTab(s, 1)
		}
		return false
	})

	peekSnap := func() fileManagerPanelSnapshot {
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		return fileManagerSnapshotLocked(st)
	}

	type fileManagerContentKey struct {
		narrow bool
	}
	navVisible := func() bool {
		lk := layoutMemo.Get()
		return lk.treeOnly || (!lk.narrow && lk.navOpen)
	}
	showNavHandle := func() bool {
		lk := layoutMemo.Get()
		return !lk.treeOnly && !lk.narrow && lk.navOpen
	}
	showContent := func() bool {
		return !layoutMemo.Get().treeOnly
	}

	panel.Children(func() {
		ui.DynamicOn(threadDirMemo.Get, func(td fileManagerThreadDir) {
			ui.Row().Key("file-manager-split-nav").
				Style(style.Width(style.Fill), style.Height(style.Fill)).
				Children(func() {
					ui.Show(navVisible, func() {
						navCol := ui.Column().Key("file-manager-nav-column").
							Label(locale.T("sideFileNavLabel"))
						if !layoutMemo.Peek().treeOnly {
							navCol.Style(motionCollapse())
						}
						isTreeOnly := func() bool {
							lk, _, _, _ := readLayout()
							return lk.treeOnly
						}
						navWidth := func() float32 {
							_, _, curW, curNavW := readLayout()
							if st.tree != nil && st.tree.navWidthSig != nil {
								if sigNavW := st.tree.navWidthSig.Get(); sigNavW > 0 {
									curNavW = sigNavW
								}
							}
							return fileTreeClampNavWidth(curNavW, curW)
						}
						navCol.Style(
							style.Height(style.Fill),
							style.Width(func() style.Length {
								if isTreeOnly() {
									return style.Fill
								}
								return style.Length(navWidth())
							}),
							style.NoShrink(func() bool { return !isTreeOnly() }),
							style.When(func() bool { return !isTreeOnly() }, style.Overflow(style.Clip)),
						).
							Children(func() {
								renderFileManagerNavigation(s, td.threadID, td.workDir)
							})
					})
					ui.Show(showNavHandle, func() {
						fileManagerMu.Lock()
						initWidth := st.width
						fileManagerMu.Unlock()
						renderFileManagerNavHandle(s, initWidth)
					})
					ui.Show(showContent, func() {
						ui.Column().Key("file-manager-content-column").
							Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).
							Children(func() {
								ui.DynamicOn(func() fileManagerContentKey {
									lk := layoutMemo.Get()
									return fileManagerContentKey{narrow: lk.narrow}
								}, func(ck fileManagerContentKey) {
									renderFileManagerContent(s, peekSnap(), ck.narrow, layoutMemo.Peek().navOpen)
								})
							})
					})
				})
		})
	})

	// 写操作弹窗与未保存丢弃确认弹窗挂在面板末尾：DialogBase 自己挂到 overlay root，不受面板裁剪影响。
	renderFileManagerOpsDialog(s)
	renderFileManagerDiscardDialog(s)
}

// fileManagerThreadID 返回面板当前绑定的会话 ID（面包屑跳转等即时操作使用）。
func fileManagerThreadID(s *chatState) string {
	st := getFileManagerState(s)
	if st == nil {
		return ""
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	return st.threadID
}

// renderFileManagerSearchResults 渲染搜索结果列表：结果与目录列表共用同一套行渲染。
func renderFileManagerSearchResults(s *chatState, st *fileManagerState, threadID string) {
	if st == nil {
		return
	}
	searchSig := st.searchSignal()
	selectedSig := st.searchSelectedSignal()
	revealSig := st.searchRevealSignal()

	shapeMemo := ui.NewMemo(func() fileManagerSearchShape {
		v := searchSig.Get()
		switch {
		case v.err != "":
			return fileManagerSearchShape{kind: "err", errMsg: v.err}
		case v.searching && len(v.results) == 0:
			return fileManagerSearchShape{kind: "loading"}
		case len(v.results) == 0 && v.truncated:
			return fileManagerSearchShape{kind: "truncated-empty"}
		case len(v.results) == 0:
			return fileManagerSearchShape{kind: "empty"}
		default:
			return fileManagerSearchShape{kind: "results"}
		}
	})

	selectedPathMemo := ui.NewMemo(func() string {
		res := searchSig.Get().results
		if len(res) == 0 {
			return ""
		}
		idx := selectedSig.Get()
		if idx < 0 {
			idx = 0
		} else if idx >= len(res) {
			idx = len(res) - 1
		}
		return res[idx].Path
	})

	ui.Dynamic(func() {
		shape := shapeMemo.Get()
		switch shape.kind {
		case "err":
			renderFileManagerError(s, "", shape.errMsg, nil)
		case "loading":
			LoadingIndicator("file-manager-search-loading", locale.T("sideFileSearching"), IconSM).Style(style.Margin(style.AutoMargin))
		case "truncated-empty":
			ui.Text(locale.T("sideFileSearchTruncated")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning), style.Margin(style.AutoMargin))
		case "empty":
			EmptyState(EmptyStateProps{Icon: iconFileSearch, Title: locale.T("sideFileNoMatchingFiles"), Compact: true}).Style(style.Margin(style.AutoMargin))
		case "results":
			ui.Column().Key("file-manager-search-results").
				Style(style.Gap(Hairline), style.Width(style.Fill)).
				Children(func() {
					ui.For(func() []FileMatch { return searchSig.Get().results }, func(item FileMatch) string {
						return item.Path
					}, func(item FileMatch) {
						icon := IconFile()
						if item.IsDir {
							icon = IconFolder()
						}
						row := renderFileManagerRow(s, fileManagerRowProps{
							key:          "file-manager-search-item-" + item.Path,
							icon:         icon,
							name:         item.Path,
							isDir:        item.IsDir,
							selectedFn:   func() bool { return selectedPathMemo.Get() == item.Path },
							threadID:     threadID,
							entry:        FileEntry{Name: item.Name, Path: item.Path, IsDir: item.IsDir},
							dblClickPins: true,
							onOpen: func(pin bool, _ ui.Modifiers) {
								res := searchSig.Peek().results
								for i, m := range res {
									if m.Path == item.Path {
										selectedSig.Set(i)
										break
									}
								}
								revealSig.Set(false)
								if item.IsDir {
									s.fileTreeRevealDir(threadID, item.Path)
									return
								}
								s.openFileManagerFile(threadID, item.Path, pin)
							},
						})
						if row.Valid() {
							mountedReveal := false
							ui.Watch(func() bool {
								return selectedPathMemo.Get() == item.Path && revealSig.Get()
							}, func(on, _ bool) {
								if mountedReveal && on && row.Valid() {
									row.ScrollIntoView(ui.ScrollIntoViewOptions{})
								}
								mountedReveal = true
							})
						}
					})
					ui.Show(func() bool { return searchSig.Get().truncated }, func() {
						ui.Text(locale.T("sideFileSearchTruncated")).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning), style.Padding(Space2, Space1, 0, Space1))
					})
				})
		}
	})
}

// fileManagerRowProps 是列表行需要的展示与回调字段。
type fileManagerRowProps struct {
	key            string
	icon           *ui.SVG
	name           string
	ignored        bool
	protected      bool
	isDir          bool
	inTree         bool
	deleted        bool
	dropValid      bool
	sortField      fileSortField
	selected       bool
	focused        bool
	selectedFn     func() bool
	focusedFn      func() bool
	dropValidFn    func() bool
	scrollIntoView bool
	hasGit         bool
	git            GitChangedFile
	// threadID 与 entry 供右键菜单使用：菜单里的打开、复制路径与写操作都按它们做。
	threadID     string
	entry        FileEntry
	dblClickPins bool
	// onOpen 打开文件：pin 为 false 表示单击（临时预览），true 表示双击（固定 tab）。
	onOpen func(pin bool, mods ui.Modifiers)
}

// renderFileManagerRow 渲染单行条目：图标、名称（或行内重命名输入框）、可选锁图标、Git 标记与悬停「更多操作」按钮。
// Protected 条目点击无效（次要文字色、不绑定打开回调）。
func renderFileManagerRow(s *chatState, props fileManagerRowProps) ui.Element {
	st := getFileManagerState(s)
	var isRenaming func() bool
	var renameErr func() string
	var renameBusy func() bool
	var renameSig *ui.Signal[fileManagerInlineRename]
	var renameDraftSig *ui.Signal[string]
	if st != nil {
		renameSig = st.renameSignal()
		renameDraftSig = st.renameDraftSignal()
		isRenamingMemo := ui.NewMemo(func() bool {
			rn := renameSig.Get()
			return rn.active && rn.path == props.entry.Path && rn.threadID == props.threadID
		})
		renameErrMemo := ui.NewMemo(func() string {
			rn := renameSig.Get()
			if rn.active && rn.path == props.entry.Path && rn.threadID == props.threadID {
				return rn.err
			}
			return ""
		})
		isRenaming = isRenamingMemo.Get
		renameErr = renameErrMemo.Get
		renameBusy = func() bool {
			rn := renameSig.Get()
			return rn.active && rn.path == props.entry.Path && rn.threadID == props.threadID && rn.busy
		}
	} else {
		isRenaming = func() bool { return false }
		renameErr = func() string { return "" }
		renameBusy = func() bool { return false }
	}
	isSelected := func() bool {
		if props.selectedFn != nil {
			return props.selectedFn()
		}
		return props.selected
	}
	isFocused := func() bool {
		if props.focusedFn != nil {
			return props.focusedFn()
		}
		return props.focused
	}
	isDropValid := func() bool {
		if props.dropValidFn != nil {
			return props.dropValidFn()
		}
		return props.dropValid
	}

	buildRow := func() ui.Element {
		rowHovered := ui.NewSignal(false)
		morePressed := false
		var row ui.Element
		hasRenameErr := func() bool { return isRenaming() && renameErr() != "" }
		canRowHover := func() bool { return !isDropValid() && !isSelected() && !props.protected && !isRenaming() }
		rowAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Radius(RadiusXS),
			style.Gap(Space2),
			style.Height(func() style.Length {
				if hasRenameErr() {
					return style.Auto
				}
				return style.Length(RowHeightCompact)
			}),
			style.When(hasRenameErr, style.Of(
				style.MinHeight(RowHeightCompact),
				style.Padding(Space0, Space2),
				style.Align(style.Start),
			)),
			style.When(func() bool { return !hasRenameErr() }, style.Of(
				style.Padding(0, Space2),
				style.Align(style.Center),
			)),
			style.Background(func() style.Color {
				if isDropValid() {
					return ThemeAccentSubtle()
				}
				if isSelected() && !props.inTree {
					return ThemeSelected()
				}
				return style.Transparent
			}),
			style.When(canRowHover, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
		}
		if props.inTree && !props.deleted {
			rowAttrs = append(rowAttrs,
				style.BorderWidth(1.5),
				style.BorderColor(func() style.Color {
					if isDropValid() {
						return ThemeAccent()
					}
					return style.Transparent
				}),
				motionFeedback(),
			)
		}
		row = ui.Row().Key(props.key).
			Style(rowAttrs...).
			OnHover(rowHovered.Set)
		if props.scrollIntoView {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}

		nameColor := func() style.Color {
			if props.ignored || props.protected {
				return ThemeSecondaryText()
			}
			return ThemePrimaryText()
		}

		var more ui.Element
		moreFocused := ui.NewSignal(false)
		showMore := func() bool {
			_ = moreFocused.Get()
			return !isRenaming() && (rowHovered.Get() || isSelected() || isFocused() || (more.Valid() && more.FocusVisible()))
		}

		// 右键菜单与行尾「更多操作」按钮共用同一套菜单项；重命名编辑中不抢右键。
		row.ContextMenu(func(m *ui.Menu) {
			if isRenaming() {
				return
			}
			fileManagerEntryMenu(s, props.threadID, props.entry)(m)
		})
		if !props.protected && props.onOpen != nil {
			if props.dblClickPins {
				row.OnPointer(func(ev ui.PointerEvent) {
					if isRenaming() {
						return
					}
					if ev.Kind == ui.PointerRelease && ev.Button == 0 && !morePressed {
						if ev.Clicks >= 2 {
							props.onOpen(true, ev.Mods)
						} else if ev.Clicks == 1 {
							props.onOpen(false, ev.Mods)
						}
					}
				})
			} else {
				c := ui.Current()
				row.OnClick(func() {
					if isRenaming() {
						return
					}
					props.onOpen(false, c.Modifiers())
				})
			}
		}

		row.Children(func() {
			iconColor := style.Palette.TextMuted
			if props.isDir {
				iconColor = style.Palette.Accent
			}
			ui.Icon(props.icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(iconColor), style.NoShrink(true))

			ui.Show(isRenaming, func() {
				if st == nil {
					return
				}
				ui.Column().Key(props.key+"-rename-box").
					Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
					Children(func() {
						var in *ui.TextInputElement
						in = ui.TextInput(renameDraftSig).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEnter && k.Mods == 0 {
									renameDraftSig.Set(k.Text())
									s.submitFileManagerInlineRename(true)
									return true
								}
								if k.Key == ui.KeyEscape {
									s.cancelFileManagerInlineRename(true)
									return true
								}
								return false
							})
						in.Key(props.key+"-rename-input").
							Label(locale.T("commonRename")).
							Style(
								style.FontSize(uiFontBind(TypeFootnote)),
								style.TextColor(style.Palette.Text),
								style.Background(style.Palette.Surface),
								style.BorderWidth(1.5),
								style.BorderColor(func() style.Color {
									if renameErr() != "" {
										return ThemeDanger()
									}
									return ThemeAccent()
								}),
								style.Radius(RadiusXS),
								style.Padding(0, Space1),
								style.Height(ControlXS),
								style.Width(style.Fill),
								style.MinWidth(0),
							).
							Disabled(renameBusy).
							AutoFocus().
							OnFocus(func(focused bool) {
								rn := renameSig.Peek()
								stillRenaming := rn.active && rn.path == props.entry.Path && rn.threadID == props.threadID
								blurred := stillRenaming && !rn.busy && rn.hadFocus && !focused
								if stillRenaming {
									if focused {
										if !rn.hadFocus && rn.needSelect {
											in.SetTextSelection(0, fileManagerRenameSelectEnd(renameDraftSig.Peek(), props.isDir))
											rn.needSelect = false
										}
										rn.hadFocus = true
									} else {
										rn.hadFocus = false
									}
									renameSig.Set(rn)
								}
								if blurred {
									s.submitFileManagerInlineRename(false)
								}
							})
						watchValue(renameDraftSig, func(_ string) {
							rn := renameSig.Peek()
							if rn.active && rn.path == props.entry.Path && rn.threadID == props.threadID && rn.err != "" {
								rn.err = ""
								renameSig.Set(rn)
							}
						})
						ui.Show(func() bool {
							return renameErr() != ""
						}, func() {
							ui.Row().Key(props.key+"-rename-error").
								Style(
									style.Width(style.Fill),
									style.Padding(Space0, Space2),
									style.Radius(RadiusXS),
									style.Background(style.Palette.Danger.Alpha(0.10)),
									style.BorderWidth(Hairline),
									style.BorderColor(style.Palette.Danger.Alpha(0.28)),
								).
								Children(func() {
									ui.Text(renameErr).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
								})
						})
					})
			}, func() {
				renderName := func(grow bool) {
					var growAttr style.Attr
					if grow {
						growAttr = style.Grow(1)
					}
					nameText := ui.Text(props.name).
						Style(
							style.FontSize(uiFontBind(TypeFootnote)),
							style.TextColor(nameColor),
							style.SingleLine(true),
							style.MinWidth(0),
							growAttr,
						).TruncateMiddle()
					if props.entry.Path != "" {
						trunc := nameText.Truncated()
						nameText.Tooltip(func() string {
							if trunc.Get() {
								return props.entry.Path
							}
							return ""
						})
					}
				}
				if props.protected {
					ui.Row().Key(props.key+"-name-wrap").
						Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(Space1)).
						Children(func() {
							renderName(false)
							ui.Icon(IconLock()).
								Style(style.Width(fileManagerIconLock), style.Height(fileManagerIconLock), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
						})
				} else {
					renderName(true)
				}
			})

			ui.Dynamic(func() {
				entry := props.entry
				sortField := props.sortField
				hasGit := props.hasGit
				git := props.git
				deleted := props.deleted
				if props.inTree && st != nil {
					fileManagerMu.Lock()
					tree := st.tree
					fileManagerMu.Unlock()
					if tree != nil {
						if tree.treeRev != nil {
							tree.treeRev.Get()
						}
						if tree.sortSig != nil {
							tree.sortSig.Get()
						}
						fileManagerMu.Lock()
						sortField = tree.sort.Field
						if tree.onlyChanged {
							_, _, changedEntries := fileTreeChangedRowsLocked(tree)
							if ce, ok := changedEntries[props.entry.Path]; ok {
								entry = ce
							}
						} else if te, ok := tree.entries[props.entry.Path]; ok {
							entry = te
						}
						git, hasGit = fileTreeStatusLocked(tree, entry.Path, entry.IsDir)
						deleted = tree.onlyChanged && hasGit && git.Status == "D"
						fileManagerMu.Unlock()
					}
				}
				metaText := ""
				if props.inTree && !props.isDir && !entry.IsSymlink && !deleted {
					if sortField == fileSortModTime {
						if !entry.ModTime.IsZero() {
							metaText = formatRelativeTime(entry.ModTime)
						}
					} else {
						metaText = formatFileSize(entry.Size)
					}
				}
				if metaText != "" || hasGit {
					ui.Row().Key(props.key+"-trailing").
						Style(
							style.NoShrink(true),
							style.Align(style.Center),
							style.Gap(Space1),
							style.Opacity(func() float32 {
								if showMore() {
									return 0
								}
								return 1
							}),
						).
						Hidden(isRenaming).
						Children(func() {
							if metaText != "" {
								ui.Text(metaText).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
							}
							if hasGit {
								renderFileTreeGitTag("file-tree-git-"+entry.Path, git)
							}
						})
				}
			})

			// 菜单选中项只交给下一帧仍构建的按钮，指针移进菜单后行不再悬停，所以常驻构建并用 Hidden 隐藏。
			// 按钮叠在行尾，避免悬停时行宽与文件名截断位置跳动。
			moreWrap := ui.Row().Key(props.key+"-more-wrap").
				Style(style.Position(style.Absolute), style.Right(Space2), style.Top(0), style.Bottom(0), style.Align(style.Center)).
				Hidden(func() bool { return !showMore() })
			moreWrap.Children(func() {
				more = ui.ButtonBase().Key(props.key+"-more").
					Label(locale.T("sideSidebarMoreActions")).
					Tooltip(locale.T("sideSidebarMoreActions")).
					Style(
						style.Radius(RadiusXS),
						style.Padding(Hairline, Space1),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.12))),
						composerPressStyle(true),
					).
					OnFocus(moreFocused.Set).
					OnPointer(func(ev ui.PointerEvent) {
						switch ev.Kind {
						case ui.PointerPress:
							if ev.Button == 0 {
								morePressed = true
							}
						case ui.PointerRelease, ui.PointerCancel:
							morePressed = false
						}
					})
				focusRing(more)
				more.Menu(fileManagerEntryMenu(s, props.threadID, props.entry))
				more.Children(func() {
					ui.Icon(IconMoreHorizontal()).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
				})
			})
		})
		return row
	}

	return buildRow()
}

// renderFileManagerTag 渲染行内单字母状态标签。
func renderFileManagerTag(key, label string, color style.Color) {
	ui.Row().Key(key).
		Style(style.Padding(Hairline, Space1), style.Radius(RadiusXS), style.Background(color.Alpha(0.12)), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(color))
		})
}

// fileManagerEntryIcon 返回条目图标：目录用文件夹，文件（含符号链接）用文件图标。
func fileManagerEntryIcon(entry FileEntry) *ui.SVG {
	if entry.IsDir {
		return IconFolder()
	}
	return IconFile()
}

// renderFileManagerError 渲染面板内的错误行（不弹窗），可选重试按钮。
// keyPrefix 用于区分同时渲染的两栏。
func renderFileManagerError(s *chatState, keyPrefix, errMsg string, onRetry func()) {
	ui.Column().Key(keyPrefix+"file-manager-error").
		Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3), style.Margin(style.AutoMargin)).
		Children(func() {
			ui.Icon(IconOctagonAlert()).
				Style(style.Width(fileManagerIconAlert), style.Height(fileManagerIconAlert), style.TextColor(style.Palette.Danger.Alpha(0.6)))
			ui.Text(locale.T("sideFileReadFailed")).
				Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))
			ui.Text(errMsg).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.MaxWidth(fileManagerErrorMaxWidth), style.TextAlign(style.Center), style.TextColor(style.Palette.TextMuted))
			if onRetry != nil {
				Button(ButtonOpts{
					Key:     keyPrefix + "file-manager-error-retry",
					Text:    locale.T("commonRetry"),
					Variant: ButtonSecondary,
					OnClick: onRetry,
				})
			}
		})
}

// fileManagerPreviewFontSize 返回文件预览正文的字号：跟随设置里的编辑器字号，每帧读取以便即时生效。
func fileManagerPreviewFontSize(s *chatState) float32 {
	return editorFontSize()
}

// renderFileManagerPreviewToggle 渲染文件预览区的「预览/源码」分段切换。
func renderFileManagerPreviewToggle(key string, preview bool, onToggle func(bool)) {
	selected := 1
	if preview {
		selected = 0
	}
	selectedSig := ui.NewSignal(selected)
	Segmented(key, selectedSig, []Segment{
		{Label: locale.T("sideFileModePreview")},
		{Label: locale.T("sideFileModeSource")},
	}, func(idx int) {
		onToggle(idx == 0)
	}).Style(style.NoShrink(true))
}

// renderFileManagerMarkdownToggle 渲染 Markdown 文件的「预览/源码」切换。
func renderFileManagerMarkdownToggle(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) {
	renderFileManagerPreviewToggle(keyPrefix+"file-manager-md-toggle", tab.mdPreview, func(preview bool) {
		s.setFileManagerTabMarkdownPreview(tab.path, preview)
	})
}

// renderFileManagerFileBody 渲染某一栏的预览主体：文本（含 Markdown 预览）、图片或二进制提示。
func renderFileManagerFileBody(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) {
	if tab.fileErr != "" {
		renderFileManagerError(s, keyPrefix, tab.fileErr, nil)
		return
	}
	if tab.fileLoading && tab.content == "" && tab.imageBmp == nil {
		ui.Row().Key(keyPrefix+"file-manager-file-loading").
			Style(style.Gap(Space3), style.Align(style.Center), style.Margin(style.AutoMargin)).
			Children(func() {
				LoadingIndicator(nil, locale.T("sideFileReading"), IconSM)
			})
		return
	}

	switch tab.kind {
	case "image":
		if tab.imageBmp == nil {
			LoadingIndicator(keyPrefix+"file-manager-image-loading", "", IconSM, ThemeAccent()).
				Style(style.Margin(style.AutoMargin))
			return
		}
		ui.Column().Key(keyPrefix+"file-manager-image-col").
			Style(style.Align(style.Center), style.Gap(Space3), style.Width(style.Fill)).
			Children(func() {
				stImg := style.Of(style.MaxWidth(style.Percent(100)), style.Radius(RadiusXS))
				if w, h := tab.imageBmp.Size(); w > 0 && h > 0 {
					stImg = style.Of(stImg, style.AspectRatio(float32(w)/float32(h)))
				}
				ui.Image(tab.imageBmp).Key(keyPrefix + "file-manager-image").Style(stImg)
			})
	case "binary":
		abs := fileManagerWorkspacePath(s, fileManagerThreadID(s), tab.path)
		ui.Column().Key(keyPrefix+"file-manager-binary").
			Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3), style.Margin(style.AutoMargin)).
			Children(func() {
				ui.Text(locale.T("sideFileCannotPreview")).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				if tab.binaryLocal {
					Button(ButtonOpts{
						Key:     keyPrefix + "file-manager-binary-open",
						Text:    locale.T("sideFileOpenDefault"),
						Variant: ButtonSecondary,
						Size:    ControlSM,
						OnClick: func() {
							_ = fileManagerOpenDefault(abs)
						},
					})
				}
			})
	default:
		if tab.kind == "" && tab.content == "" {
			return
		}
		if tab.svgPreview && isInspectorSVGPath(tab.path) && tab.svg != nil {
			renderFileManagerSVGPreview(tab, keyPrefix)
			return
		}
		mdPreview := tab.mdPreview && isMarkdownPath(tab.path)
		if mdPreview && tab.content == "" {
			ui.Text(locale.T("sideFileEmptyFile")).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.Margin(style.AutoMargin))
			return
		}
		if mdPreview {
			baseDir := ""
			if abs := fileManagerWorkspacePath(s, fileManagerThreadID(s), tab.path); abs != "" {
				baseDir = filepath.Dir(abs)
			} else if filepath.IsAbs(tab.path) {
				baseDir = filepath.Dir(tab.path)
			}
			themedMarkdownBlock(func() {
				markdown.View(tab.content, markdownDocOptions(s, fileManagerPreviewFontSize(s)+1, baseDir)).
					Key(keyPrefix + "file-manager-md-view").
					Style(style.Width(style.Fill))
			})
		} else {
			inspectorFollowCodePreview(s, tab, keyPrefix)
		}
		type fileManagerFooterKey struct {
			limitReached bool
			hasMore      bool
		}
		st := getFileManagerState(s)
		ui.DynamicOn(func() fileManagerFooterKey {
			cur := tab
			if st != nil {
				st.tabsRevSignal().Get()
				fileManagerMu.Lock()
				if live := st.findTabLocked(tab.path); live != nil {
					cur.limitReached = live.limitReached
					cur.hasMore = live.hasMore
				}
				fileManagerMu.Unlock()
			}
			return fileManagerFooterKey{
				limitReached: cur.limitReached,
				hasMore:      cur.hasMore,
			}
		}, func(k fileManagerFooterKey) {
			if k.limitReached {
				ui.Text(locale.T("sideFilePreviewLimitReached")).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning), style.Padding(Space3, 0, 0, 0))
				return
			}
			if k.hasMore {
				Button(ButtonOpts{
					Key:  keyPrefix + "file-manager-load-more",
					Text: locale.T("sideFileLoadMore"),
					Loading: func() bool {
						if st == nil {
							return tab.fileLoading
						}
						st.tabsRevSignal().Get()
						fileManagerMu.Lock()
						defer fileManagerMu.Unlock()
						if live := st.findTabLocked(tab.path); live != nil {
							return live.fileLoading
						}
						return false
					},
					Variant: ButtonSecondary,
					OnClick: func() { s.loadMoreFileManagerTab(tab.path) },
				})
			}
		})
	}
}

// isMarkdownPath 判断文件是否为 Markdown（决定是否提供源码/预览切换）。
func isMarkdownPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}
