package mcodeui

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// fileManagerHasClosableTab 报告文件面板当前是否有可关闭的预览标签页。
// 面板没打开或没有激活的 tab 时没有可关的内容。
func fileManagerHasClosableTab(s *chatState) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	// 打开状态由右栏容器判断，需在拿 fileManagerMu 之前查询。
	open := isFileManagerOpen(s)
	if !open {
		return false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	return st.active != ""
}

// fileManagerCloseActiveTab 关闭文件面板里当前激活的标签页，并切到相邻标签页。
// 关完最后一个标签页时回到文件树，面板本身仍然打开。
// 没有可关闭的标签页时返回 false，关闭成功返回 true。
//
// 调用方（关闭菜单项与 root.go 的动作分发）不需要改动。
func fileManagerCloseActiveTab(s *chatState) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	// 打开状态由右栏容器判断，需在拿 fileManagerMu 之前查询。
	if !isFileManagerOpen(s) {
		return false
	}
	fileManagerMu.Lock()
	if st.active == "" {
		fileManagerMu.Unlock()
		return false
	}
	path := st.active
	fileManagerMu.Unlock()

	s.closeFileManagerTab(path)
	return true
}

// fileManagerQuickLookSelected 在 macOS 上对文件树当前选中的本地文件触发系统快速查看。
func fileManagerQuickLookSelected(s *chatState) bool {
	if fileManagerGOOS != "darwin" || s == nil || !isFileManagerOpen(s) {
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
	threadID := st.threadID
	tree := st.tree
	if tree == nil {
		fileManagerMu.Unlock()
		return false
	}
	selection, selectedKey, selectedPtr := fileTreeActiveSelectionLocked(tree)
	selected := *selectedPtr
	visible := fileTreeVisiblePathsLocked(tree)
	var entry FileEntry
	var found bool
	if selectedKey != nil {
		if path := selectedKey.Peek(); path != "" && selection.PeekHas(path) {
			entry, found = tree.entries[path]
		}
	}
	if !found && selected >= 0 && selected < len(visible) {
		path := visible[selected]
		if selection.PeekHas(path) {
			entry, found = tree.entries[path]
		}
	}
	if !found && selection.PeekLen() == 1 {
		for _, path := range selection.PeekKeys() {
			entry, found = tree.entries[path]
			break
		}
	}
	deleted := found && tree.onlyChanged && tree.git[entry.Path].Status == "D"
	fileManagerMu.Unlock()

	if !found || entry.IsDir || entry.Protected || deleted {
		return false
	}
	abs := fileManagerWorkspacePath(s, threadID, entry.Path)
	if !fileManagerLocalPath(abs) {
		return false
	}
	_ = fileManagerPreviewItem(abs)
	return true
}

// fileManagerFocusSearch 请求聚焦文件面板搜索框；搜索栏被隐藏时先展开导航。
func fileManagerFocusSearch(s *chatState) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	hasActive := st.active != "" && st.findTabLocked(st.active) != nil
	if hasActive {
		if st.width < fileTreeSplitMinWidth {
			st.showList = true
		} else {
			st.treeNavOpen = true
		}
	}
	fileManagerMu.Unlock()
	st.searchFocusSignal().Set(true)
	if hasActive {
		fileManagerTabsChanged(s)
		s.invalidate()
	}
	return true
}

// fileManagerRefresh 刷新文件树当前目录，与目录菜单「刷新」共用同一逻辑。
func fileManagerRefresh(s *chatState) bool {
	if s == nil || getFileManagerState(s) == nil {
		return false
	}
	threadID, dir := fileManagerLocation(s)
	s.loadFileManagerDir(threadID, dir)
	return true
}

// fileManagerStepTab 按 delta 切换到上一个或下一个预览标签页（循环）；没有可切标签页时不做任何事。
func fileManagerStepTab(s *chatState, delta int) bool {
	st := getFileManagerState(s)
	if st == nil || delta == 0 {
		return false
	}
	keepContentFocus := false
	if st.panel.Valid() && st.panel.FocusWithin() {
		fileManagerMu.Lock()
		var treeEl, changedTreeEl *ui.TreeElement[string, string]
		if st.tree != nil {
			treeEl = st.tree.treeEl
			changedTreeEl = st.tree.changedTreeEl
		}
		fileManagerMu.Unlock()
		treeFocused := (treeEl != nil && treeEl.Valid() && treeEl.FocusWithin()) ||
			(changedTreeEl != nil && changedTreeEl.Valid() && changedTreeEl.FocusWithin())
		keepContentFocus = !treeFocused
	}
	fileManagerMu.Lock()
	n := len(st.tabs)
	if n == 0 {
		fileManagerMu.Unlock()
		return false
	}
	if n == 1 {
		target := ""
		if st.active == "" {
			target = st.tabs[0].path
		}
		if target != "" && keepContentFocus {
			st.pendingPaneFocus = true
		}
		fileManagerMu.Unlock()
		if target != "" {
			s.activateFileManagerTab(target)
			return true
		}
		return false
	}
	idx := 0
	for i, tab := range st.tabs {
		if tab.path == st.active {
			idx = i
			break
		}
	}
	target := st.tabs[((idx+delta)%n+n)%n].path
	if keepContentFocus {
		st.pendingPaneFocus = true
	}
	fileManagerMu.Unlock()
	s.activateFileManagerTab(target)
	return true
}

// fileTreeCopyPathsTargets 返回文件树当前选中项的相对路径与工作区绝对路径列表（按树显示顺序）。
func fileTreeCopyPathsTargets(s *chatState) (threadID string, relPaths []string, absPaths []string) {
	st := getFileManagerState(s)
	if st == nil {
		return "", nil, nil
	}
	fileManagerMu.Lock()
	threadID = st.threadID
	tree := st.tree
	if tree == nil || st.querySignal().Peek() != "" {
		fileManagerMu.Unlock()
		return threadID, nil, nil
	}
	selection, _, _ := fileTreeActiveSelectionLocked(tree)
	visible := fileTreeVisiblePathsLocked(tree)
	for _, path := range visible {
		if selection.PeekHas(path) {
			relPaths = append(relPaths, path)
		}
	}
	if len(relPaths) == 0 && len(visible) == 0 && selection.PeekLen() > 0 {
		for _, path := range selection.PeekKeys() {
			relPaths = append(relPaths, path)
		}
		slices.Sort(relPaths)
	}
	if len(relPaths) == 0 {
		if path, _, ok := fileTreeFocusedPathLocked(tree); ok {
			relPaths = []string{path}
		}
	}
	fileManagerMu.Unlock()

	absPaths = make([]string, 0, len(relPaths))
	for _, rel := range relPaths {
		if abs := fileManagerWorkspacePath(s, threadID, rel); abs != "" {
			absPaths = append(absPaths, abs)
		}
	}
	return threadID, relPaths, absPaths
}

// fileManagerTreeSelectedCopyPaths 返回文件树当前选中项用于复制的绝对或相对路径列表。
func fileManagerTreeSelectedCopyPaths(s *chatState, relative bool) []string {
	_, relPaths, absPaths := fileTreeCopyPathsTargets(s)
	if relative {
		return relPaths
	}
	return absPaths
}

// fileManagerCopyPathsToClipboard 把一组路径写入剪贴板并弹出与菜单一致的提示。
func fileManagerCopyPathsToClipboard(s *chatState, paths []string, relative bool) bool {
	if s == nil || len(paths) == 0 {
		return false
	}
	c := s.uiContext()
	if c == nil {
		return false
	}
	c.WriteClipboard(fileManagerJoinClipboardPaths(paths))
	if len(paths) == 1 {
		if relative {
			s.setToast(locale.T("sideFileCopiedRelPath"))
		} else {
			s.setToast(locale.T("sideFileCopiedPath"))
		}
		return true
	}
	if relative {
		s.setToast(locale.T("sideFileCopiedRelPathsCount", "count", len(paths)))
	} else {
		s.setToast(locale.T("sideFileCopiedPathsCount", "count", len(paths)))
	}
	return true
}

// fileManagerCopyTreeSelectedPaths 复制文件树当前选中项的绝对或相对路径到剪贴板并提示。
func fileManagerCopyTreeSelectedPaths(s *chatState, relative bool) bool {
	return fileManagerCopyPathsToClipboard(s, fileManagerTreeSelectedCopyPaths(s, relative), relative)
}
