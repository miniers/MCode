package mcodeui

import (
	"context"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 文件面板写操作弹窗的动作类型。
const (
	fileManagerOpsNewFile = "new-file"
	fileManagerOpsNewDir  = "new-dir"
	fileManagerOpsTrash   = "trash"
)

// fileManagerOpsCardWidth 是写操作弹窗卡片宽度。
const fileManagerOpsCardWidth float32 = 360
const fileManagerOpsCardHeight float32 = 240
const modalDragFileManagerOp = "modal-drag-file-manager-op"

// fileManagerOpsTargets 保存不可变的多路径目标列表指针，保持 fileManagerOpsDialog 可比较。
type fileManagerOpsTargets struct {
	paths []string
}

// fileManagerOpsDialog 是文件面板唯一的写操作弹窗状态：同一时刻只开一个，
// kind 决定标题、输入框与提交动作。
type fileManagerOpsDialog struct {
	open bool
	kind string
	// targetPath 在新建时是父目录（空串表示工作区根目录），删除时是首个目标路径。
	targetPath string
	targets    *fileManagerOpsTargets
	// threadID 是打开弹窗时的会话：请求回来时会话已经换掉就不再回填结果。
	threadID string
	err      string
	busy     bool
	// gen 是提交代数：再次提交或关闭弹窗后，旧请求的结果直接丢弃。
	gen int
}

func (d fileManagerOpsDialog) targetList() []string {
	if d.targets != nil && len(d.targets.paths) > 0 {
		return d.targets.paths
	}
	if d.targetPath != "" {
		return []string{d.targetPath}
	}
	return nil
}

// fileManagerInlineRename 维护文件树/搜索列表行内重命名的状态。
type fileManagerInlineRename struct {
	active     bool
	path       string
	threadID   string
	err        string
	busy       bool
	hadFocus   bool
	needSelect bool
	gen        int
}

func resetFileManagerOpsOnThreadChange(s *chatState, st *fileManagerState) {
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	st.opsSeq++
	seq := st.opsSeq
	opsSig := st.opsSig
	fileManagerMu.Unlock()
	if opsSig == nil {
		return
	}
	postFileManagerUI(s, s.uiContext(), func() {
		fileManagerMu.Lock()
		stale := st.opsSeq != seq
		fileManagerMu.Unlock()
		if stale {
			return
		}
		opsSig.Set(fileManagerOpsDialog{})
	})
}

// fileManagerOpsOpen 返回写操作弹窗当前是否打开。
func fileManagerOpsOpen(s *chatState) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	return st.opsSignal().Peek().open
}

// closeFileManagerOpsDialog 关闭弹窗；进行中的请求回来时会因代数不符被丢弃。
func (s *chatState) closeFileManagerOpsDialog() {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	st.opsSeq++
	fileManagerMu.Unlock()
	modalDragReset(modalDragFileManagerOp)
	st.opsSignal().Set(fileManagerOpsDialog{})
}

// openFileManagerOpsDialog 打开写操作弹窗，重置输入框、错误与忙碌状态。
func (s *chatState) openFileManagerOpsDialog(kind, targetPath, name string) {
	s.openFileManagerOpsDialogTargets(kind, targetPath, nil, name)
}

func (s *chatState) openFileManagerOpsDialogTargets(kind, targetPath string, targetPaths []string, name string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	var targets *fileManagerOpsTargets
	if len(targetPaths) > 0 {
		targets = &fileManagerOpsTargets{paths: append([]string(nil), targetPaths...)}
	}
	fileManagerMu.Lock()
	// 代数只增不减：关掉再开时旧请求不会撞上新的弹窗。
	st.opsSeq++
	op := fileManagerOpsDialog{
		open:       true,
		kind:       kind,
		targetPath: targetPath,
		targets:    targets,
		threadID:   st.threadID,
		gen:        st.opsSeq,
	}
	fileManagerMu.Unlock()
	st.opsNameDraftSignal().Set(name)
	st.opsSignal().Set(op)
}

// openFileManagerNewDialog 打开「新建文件 / 新建文件夹」弹窗；parentDir 为空表示工作区根目录。
func openFileManagerNewDialog(s *chatState, parentDir string, dir bool) {
	kind := fileManagerOpsNewFile
	if dir {
		kind = fileManagerOpsNewDir
	}
	s.openFileManagerOpsDialog(kind, parentDir, "")
}

// fileManagerCollapseNestedPaths 去重并折叠嵌套路径：同时包含目录及其内部条目时只保留目录。
func fileManagerCollapseNestedPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p != "" {
			set[p] = true
		}
	}
	collapsed := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		covered := false
		for anc := fileManagerParentPath(p); anc != ""; anc = fileManagerParentPath(anc) {
			if set[anc] {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		seen[p] = true
		collapsed = append(collapsed, p)
	}
	return collapsed
}

// fileManagerCollapseTrashPaths 去重并折叠待删路径：同时包含目录及其内部条目时只保留目录。
func fileManagerCollapseTrashPaths(paths []string) []string {
	return fileManagerCollapseNestedPaths(paths)
}

// openFileManagerTrashDialog 打开单个条目的「移到废纸篓」确认弹窗。
func openFileManagerTrashDialog(s *chatState, path string) {
	openFileManagerBatchTrashDialog(s, []string{path})
}

// openFileManagerBatchTrashDialog 打开单个或多个条目的「移到废纸篓」确认弹窗。
func openFileManagerBatchTrashDialog(s *chatState, paths []string) {
	targets := fileManagerCollapseTrashPaths(paths)
	if len(targets) == 0 {
		return
	}
	s.openFileManagerOpsDialogTargets(fileManagerOpsTrash, targets[0], targets, "")
}

// fileManagerValidateName 校验新建 / 重命名的名字，返回给用户看的错误（空串表示合法）。
func fileManagerValidateName(name string) string {
	switch {
	case name == "":
		return locale.T("sideFileNameEmpty")
	case strings.Contains(name, "/"):
		return locale.T("sideFileNameSlash")
	case name == "." || name == "..":
		return locale.T("sideFileNameDot")
	}
	return ""
}

// fileManagerJoinPath 拼接相对路径，父目录为空时就是名字本身。
func fileManagerJoinPath(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

// fileManagerParentPath 返回相对路径的父目录（不含最后的文件名），根目录下返回空串。
func fileManagerParentPath(path string) string {
	idx := strings.LastIndex(path, "/")
	if idx <= 0 {
		return ""
	}
	return path[:idx]
}

// submitFileManagerOpsDialog 校验输入并在后台提交当前弹窗的写操作。
func (s *chatState) submitFileManagerOpsDialog() {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	client, ok := fileOpsClient(s)
	if !ok {
		return
	}

	name := strings.TrimSpace(st.opsNameDraftSignal().Peek())
	op := st.opsSignal().Peek()
	if !op.open || op.busy {
		return
	}
	// 新建要先校验名字；删除不读输入框。
	if op.kind == fileManagerOpsNewFile || op.kind == fileManagerOpsNewDir {
		if msg := fileManagerValidateName(name); msg != "" {
			st.opsNameDraftSignal().Set(name)
			op.err = msg
			st.opsSignal().Set(op)
			return
		}
	}
	op.busy = true
	op.err = ""
	st.opsSignal().Set(op)

	target := op.targetPath
	newPath := ""
	switch op.kind {
	case fileManagerOpsNewFile, fileManagerOpsNewDir:
		newPath = fileManagerJoinPath(target, name)
	}

	c := s.uiContext()
	go func(op fileManagerOpsDialog, newPath string) {
		ctx := context.Background()
		switch op.kind {
		case fileManagerOpsNewFile:
			_, err := client.FilesCreate(ctx, op.threadID, newPath, false)
			postFileManagerUI(s, c, func() { s.finishFileManagerOps(op, newPath, err) })
		case fileManagerOpsNewDir:
			_, err := client.FilesCreate(ctx, op.threadID, newPath, true)
			postFileManagerUI(s, c, func() { s.finishFileManagerOps(op, newPath, err) })
		case fileManagerOpsTrash:
			targets := op.targetList()
			var succeeded []string
			var failedPath string
			var err error
			for _, p := range targets {
				if e := client.FilesTrash(ctx, op.threadID, p); e != nil {
					failedPath = p
					err = e
					break
				}
				succeeded = append(succeeded, p)
			}
			postFileManagerUI(s, c, func() { s.finishFileManagerTrashOps(op, targets, succeeded, failedPath, err) })
		}
	}(op, newPath)
}

func fileManagerUniqueDirs(paths ...string) []string {
	seen := make(map[string]bool, len(paths))
	dirs := make([]string, 0, len(paths))
	for _, dir := range paths {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	return dirs
}

// finishFileManagerOps 处理新建操作的结果：成功则关弹窗、刷新列表并按需打开新文件；
// 失败留在弹窗里显示错误。
func (s *chatState) finishFileManagerOps(op fileManagerOpsDialog, newPath string, err error) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	cur := st.opsSignal().Peek()
	fileManagerMu.Lock()
	curSeq := st.opsSeq
	curThreadID := st.threadID
	fileManagerMu.Unlock()

	if !cur.open || cur.gen != op.gen || curSeq != op.gen {
		return
	}
	if err != nil {
		cur.busy = false
		cur.err = err.Error()
		st.opsSignal().Set(cur)
		return
	}
	// 请求期间切走了会话：列表与 tab 都已经换过一轮，结果不再回填。
	if curThreadID != op.threadID {
		fileManagerMu.Lock()
		if st.opsSeq == op.gen {
			st.opsSeq++
		}
		fileManagerMu.Unlock()
		modalDragReset(modalDragFileManagerOp)
		st.opsSignal().Set(fileManagerOpsDialog{})
		return
	}
	fileManagerMu.Lock()
	if st.opsSeq == op.gen {
		st.opsSeq++
	}
	fileManagerMu.Unlock()
	modalDragReset(modalDragFileManagerOp)
	st.opsSignal().Set(fileManagerOpsDialog{})

	dirs := fileManagerUniqueDirs(op.targetPath)
	fileTreeInvalidate(s, curThreadID, dirs)
	if op.kind == fileManagerOpsNewFile {
		s.openFileManagerFile(op.threadID, newPath, true)
	}
}

// finishFileManagerTrashOps 处理单个或批量移到废纸篓的结果：
// 已成功的条目立即更新树与标签，任意一项失败就停在弹窗并展示失败项与已完成数量。
func (s *chatState) finishFileManagerTrashOps(op fileManagerOpsDialog, targets, succeeded []string, failedPath string, err error) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}

	cur := st.opsSignal().Peek()
	fileManagerMu.Lock()
	curSeq := st.opsSeq
	curThreadID := st.threadID
	fileManagerMu.Unlock()

	if !cur.open || cur.gen != op.gen || curSeq != op.gen {
		return
	}
	if curThreadID != op.threadID {
		fileManagerMu.Lock()
		if st.opsSeq == op.gen {
			st.opsSeq++
		}
		fileManagerMu.Unlock()
		modalDragReset(modalDragFileManagerOp)
		st.opsSignal().Set(fileManagerOpsDialog{})
		return
	}
	if err != nil {
		cur.busy = false
		if len(targets) > 1 {
			remaining := append([]string(nil), targets[len(succeeded):]...)
			cur.targets = &fileManagerOpsTargets{paths: remaining}
			if len(remaining) > 0 {
				cur.targetPath = remaining[0]
			}
			cur.err = locale.T("sideFileDeletePartial", "done", len(succeeded), "path", failedPath, "err", err.Error())
		} else {
			cur.err = err.Error()
		}
		st.opsSignal().Set(cur)
		if len(succeeded) > 0 {
			s.applyFileManagerTrashedPaths(curThreadID, append([]string(nil), succeeded...))
		}
		return
	}
	fileManagerMu.Lock()
	if st.opsSeq == op.gen {
		st.opsSeq++
	}
	fileManagerMu.Unlock()
	modalDragReset(modalDragFileManagerOp)
	st.opsSignal().Set(fileManagerOpsDialog{})

	if len(succeeded) > 0 {
		s.applyFileManagerTrashedPaths(curThreadID, append([]string(nil), succeeded...))
	}
}

func (s *chatState) applyFileManagerTrashedPaths(threadID string, paths []string) {
	if len(paths) == 0 {
		return
	}
	parents := make([]string, 0, len(paths))
	for _, p := range paths {
		s.fileTreeTrashPath(p)
		s.closeFileManagerTabsUnder(p)
		parents = append(parents, fileManagerParentPath(p))
	}
	fileTreeInvalidate(s, threadID, fileManagerUniqueDirs(parents...))
	if fileTreeOnlyChangedActive(getFileManagerState(s)) {
		fileTreeRefreshGit(s, threadID)
	}
}

// performFileManagerRename 调用后端接口执行重命名并返回实际新路径。
func performFileManagerRename(ctx context.Context, client FileOpsClient, threadID, oldPath, newPath string) (string, error) {
	renamed, err := client.FilesRename(ctx, threadID, oldPath, newPath)
	if err != nil {
		return "", err
	}
	if renamed == "" {
		renamed = newPath
	}
	return renamed, nil
}

// applyFileManagerRename 在重命名成功后同步标签、树路径并刷新受影响目录。
func (s *chatState) applyFileManagerRename(threadID, oldPath, newPath string) {
	s.renameFileManagerTabPaths(oldPath, newPath)
	dirs := fileManagerUniqueDirs(fileManagerParentPath(oldPath), fileManagerParentPath(newPath))
	fileTreeInvalidate(s, threadID, dirs)
	if fileTreeOnlyChangedActive(getFileManagerState(s)) {
		fileTreeRefreshGit(s, threadID)
	}
}

// fileManagerRenameSelectEnd 返回行内重命名时默认选中的 rune 结尾下标（不含文件扩展名）。
func fileManagerRenameSelectEnd(name string, isDir bool) int {
	if !isDir {
		if dot := strings.LastIndex(name, "."); dot > 0 {
			return len([]rune(name[:dot]))
		}
	}
	return len([]rune(name))
}

// fileManagerRenameValidate 校验重命名新名称与同目录已加载 children 的重名冲突。
func (s *chatState) fileManagerRenameValidate(oldPath, name string) string {
	if msg := fileManagerValidateName(name); msg != "" {
		return msg
	}
	st := getFileManagerState(s)
	if st == nil {
		return ""
	}
	parentDir := fileManagerParentPath(oldPath)
	newPath := fileManagerJoinPath(parentDir, name)
	if newPath == oldPath {
		return ""
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.tree == nil {
		return ""
	}
	for _, sibling := range st.tree.children[parentDir] {
		if sibling == newPath && sibling != oldPath {
			return locale.T("sideFileNameConflict")
		}
	}
	if st.tree.onlyChanged {
		for _, sibling := range st.tree.changedChildren[parentDir] {
			if sibling == newPath && sibling != oldPath {
				return locale.T("sideFileNameConflict")
			}
		}
	}
	return ""
}

// startFileManagerInlineRename 进入指定条目的行内重命名。
func (s *chatState) startFileManagerInlineRename(path string) {
	st := getFileManagerState(s)
	if st == nil || path == "" {
		return
	}
	if _, ok := fileOpsClient(s); !ok {
		return
	}
	cur := st.renameSignal().Peek()
	if cur.active && cur.busy {
		return
	}
	fileManagerMu.Lock()
	if st.threadID == "" {
		fileManagerMu.Unlock()
		return
	}
	if st.tree != nil {
		if fileTreeEntryProtectedLocked(st.tree, st.tree.entries, path) {
			fileManagerMu.Unlock()
			return
		}
	}
	st.renameSeq++
	rn := fileManagerInlineRename{
		active:     true,
		path:       path,
		threadID:   st.threadID,
		needSelect: true,
		gen:        st.renameSeq,
	}
	fileManagerMu.Unlock()
	st.renameDraftSignal().Set(fileManagerTabName(path))
	st.renameSignal().Set(rn)
}

// cancelFileManagerInlineRename 退出行内重命名；restoreFocus 为 true 时把焦点还给文件树。
func (s *chatState) cancelFileManagerInlineRename(restoreFocus bool) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	if !st.renameSignal().Peek().active {
		return
	}
	fileManagerMu.Lock()
	st.renameSeq++
	var notify func()
	if restoreFocus && st.tree != nil {
		st.tree.focusPending = true
		notify = fileTreePrepareNotifyLocked(st.tree)
	}
	fileManagerMu.Unlock()
	st.renameSignal().Set(fileManagerInlineRename{})
	if notify != nil {
		notify()
	}
}

// submitFileManagerInlineRename 校验并提交行内重命名。名称未变时直接退出。
func (s *chatState) submitFileManagerInlineRename(restoreFocus bool) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	client, ok := fileOpsClient(s)
	if !ok {
		return
	}

	rn := st.renameSignal().Peek()
	if !rn.active || rn.busy {
		return
	}
	name := strings.TrimSpace(st.renameDraftSignal().Peek())
	origName := fileManagerTabName(rn.path)
	if name == origName {
		fileManagerMu.Lock()
		st.renameSeq++
		var notify func()
		if restoreFocus && st.tree != nil {
			st.tree.focusPending = true
			notify = fileTreePrepareNotifyLocked(st.tree)
		}
		fileManagerMu.Unlock()
		st.renameSignal().Set(fileManagerInlineRename{})
		if notify != nil {
			notify()
		}
		return
	}

	if msg := s.fileManagerRenameValidate(rn.path, name); msg != "" {
		st.renameDraftSignal().Set(name)
		rn.err = msg
		st.renameSignal().Set(rn)
		return
	}

	newPath := fileManagerJoinPath(fileManagerParentPath(rn.path), name)
	fileManagerMu.Lock()
	stale := st.renameSeq != rn.gen
	fileManagerMu.Unlock()
	if stale {
		return
	}
	rn.busy = true
	rn.err = ""
	st.renameDraftSignal().Set(name)
	st.renameSignal().Set(rn)

	c := s.uiContext()
	go func(rn fileManagerInlineRename, newPath string, restoreFocus bool) {
		renamed, err := performFileManagerRename(context.Background(), client, rn.threadID, rn.path, newPath)
		postFileManagerUI(s, c, func() {
			cur := st.renameSignal().Peek()
			fileManagerMu.Lock()
			seqMatch := st.renameSeq == rn.gen
			curThreadID := st.threadID
			fileManagerMu.Unlock()
			if !seqMatch || !cur.active || cur.gen != rn.gen {
				return
			}
			if curThreadID != rn.threadID {
				fileManagerMu.Lock()
				if st.renameSeq == rn.gen {
					st.renameSeq++
				}
				fileManagerMu.Unlock()
				st.renameSignal().Set(fileManagerInlineRename{})
				return
			}
			if err != nil {
				cur.busy = false
				cur.err = err.Error()
				st.renameSignal().Set(cur)
				return
			}
			fileManagerMu.Lock()
			if st.renameSeq == rn.gen {
				st.renameSeq++
			}
			var notify func()
			if restoreFocus && st.tree != nil {
				st.tree.focusPending = true
				notify = fileTreePrepareNotifyLocked(st.tree)
			}
			fileManagerMu.Unlock()
			st.renameSignal().Set(fileManagerInlineRename{})
			if notify != nil {
				notify()
			}
			s.applyFileManagerRename(curThreadID, rn.path, renamed)
		})
	}(rn, newPath, restoreFocus)
}

// duplicateFileManagerEntry 复制一份文件或目录，不弹窗；失败走面板内的错误提示。
func (s *chatState) duplicateFileManagerEntry(path string) {
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	client, ok := fileOpsClient(s)
	if !ok {
		return
	}

	fileManagerMu.Lock()
	threadID := st.threadID
	var notify func()
	if st.err != "" {
		st.err = ""
		fileTreeBumpOutlineGenLocked(st.tree)
		notify = fileTreePrepareNotifyLocked(st.tree)
	}
	fileManagerMu.Unlock()
	if notify != nil {
		notify()
	}

	c := s.uiContext()
	go func() {
		if _, err := client.FilesDuplicate(context.Background(), threadID, path); err != nil {
			postFileManagerUI(s, c, func() {
				s.setToast(locale.T("sideFileDuplicateFailed", "err", err.Error()))
			})
			return
		}
		postFileManagerUI(s, c, func() {
			fileTreeInvalidate(s, threadID, []string{fileManagerParentPath(path)})
		})
	}()
}

func trashActionLabel() string {
	if openInGOOS == "windows" {
		return locale.T("sideFileMoveToRecycleBin")
	}
	return locale.T("sideFileMoveToTrash")
}

func trashActionMenuLabel() string {
	if openInGOOS == "windows" {
		return locale.T("sideFileMoveToRecycleBinEllipsis")
	}
	return locale.T("sideFileMoveToTrashEllipsis")
}

type fileManagerTrashView struct {
	open       bool
	targetPath string
	count      int
	err        string
	busy       bool
}

func renderFileManagerOpsError(msg func() string) {
	ui.Row().Key("file-manager-ops-error").
		Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Danger.Alpha(0.12)), style.Gap(Space2), style.Align(style.Center)).
		Children(func() {
			ui.Icon(IconOctagonAlert()).
				Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Danger))
			ui.Text(msg).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))

		})
}

// renderFileManagerOpsDialog 渲染新建 / 重命名 / 移到废纸篓的弹窗卡片。
func renderFileManagerOpsDialog(s *chatState) {
	c := ui.Current()
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	opsSig := st.opsSignal()
	opsDraftSig := st.opsNameDraftSignal()

	trashViewMemo := ui.NewMemo(func() fileManagerTrashView {
		ops := opsSig.Get()
		if !ops.open || ops.kind != fileManagerOpsTrash {
			return fileManagerTrashView{}
		}
		return fileManagerTrashView{
			open:       true,
			targetPath: ops.targetPath,
			count:      len(ops.targetList()),
			err:        ops.err,
			busy:       ops.busy,
		}
	})

	ui.Dynamic(func() {
		v := trashViewMemo.Get()
		if !v.open {
			if !opsSig.Peek().open {
				modalDragReset(modalDragFileManagerOp)
			}
			return
		}
		action := trashActionLabel()
		title := locale.T("sideFileTrashSingleTitle", "action", action)
		body := locale.T("sideFileTrashSingleBody", "path", v.targetPath, "action", action)
		if v.count > 1 {
			title = locale.T("sideFileTrashMultiTitle", "count", v.count, "action", action)
			body = locale.T("sideFileTrashMultiBody", "count", v.count, "action", action)
		}
		var footer func()
		if v.err != "" {
			errText := v.err
			footer = func() { renderFileManagerOpsError(func() string { return errText }) }
		}
		trashOpenSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:             modalDragFileManagerOp,
			Open:            trashOpenSig,
			Tone:            ConfirmDanger,
			Title:           title,
			Body:            body,
			ConfirmLabel:    action,
			ConfirmA11y:     locale.T("sideFileTrashConfirmA11y", "action", action),
			CancelLabel:     locale.T("commonCancel"),
			ConfirmDisabled: v.busy,
			Footer:          footer,
			OnConfirm:       func() { s.submitFileManagerOpsDialog() },
			OnCancel: func() {
				trashOpenSig.Set(false)
				s.closeFileManagerOpsDialog()
			},
		})
	})

	inputOpenMemo := ui.NewMemo(func() bool {
		ops := opsSig.Get()
		return ops.open && (ops.kind == fileManagerOpsNewFile || ops.kind == fileManagerOpsNewDir)
	})
	openSig := ui.NewSignal(inputOpenMemo.Peek())
	mountedInputSync := false
	ui.Watch(inputOpenMemo.Get, func(on, _ bool) {
		if !mountedInputSync {
			mountedInputSync = true
			return
		}
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	mountedDialogClose := false
	ui.Watch(openSig.Get, func(on, prev bool) {
		if !mountedDialogClose {
			mountedDialogClose = true
			return
		}
		if prev && !on && inputOpenMemo.Peek() {
			s.closeFileManagerOpsDialog()
		}
	})

	winSize := c.Size()
	Sheet(SheetProps{Key: modalDragFileManagerOp, PanelKey: "file-manager-ops-panel", CardKey: "file-manager-ops-card", Label: "file-manager-ops-card", Open: openSig}, func() {
		initOps := opsSig.Peek()
		title, confirm, inputLabel, placeholder := "", "", "", ""
		switch initOps.kind {
		case fileManagerOpsNewFile:
			title, confirm, inputLabel, placeholder = locale.T("sideFileNewFileTitle"), locale.T("sideFileCreate"), locale.T("sideFileNameLabel"), locale.T("sideFileNewFilePlaceholder")
		case fileManagerOpsNewDir:
			title, confirm, inputLabel, placeholder = locale.T("sideFileNewFolderTitle"), locale.T("sideFileCreate"), locale.T("sideFileFolderNameLabel"), locale.T("sideFileNewFolderPlaceholder")
		}
		errMsgMemo := ui.NewMemo(func() string {
			return opsSig.Get().err
		})
		ui.Column().
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					w, _ := modalResizeSize(modalDragFileManagerOp, fileManagerOpsCardWidth, fileManagerOpsCardHeight, 360, 160, sz.Width, sz.Height)
					return w
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, h := modalResizeSize(modalDragFileManagerOp, fileManagerOpsCardWidth, fileManagerOpsCardHeight, 360, 160, sz.Width, sz.Height)
					return h
				}),
				style.Padding(Space6),
				style.Gap(Space4),
			).
			Children(func() {
				ui.Text(title).
					Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))

				TextField(TextFieldProps{
					Key:         "file-manager-ops-input",
					Value:       opsDraftSig,
					Label:       inputLabel,
					Placeholder: placeholder,
					FillWidth:   true,
					AutoFocus:   true,
					OnKeyDown: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEscape {
							s.closeFileManagerOpsDialog()
							return true
						}
						if k.Key == ui.KeyEnter {
							s.submitFileManagerOpsDialog()
							return true
						}
						return false
					},
				})

				ui.Show(func() bool { return errMsgMemo.Get() != "" }, func() {
					renderFileManagerOpsError(errMsgMemo.Get)
				})

				FormActions("file-manager-ops-actions", func() {
					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Variant: ButtonSecondary,
						OnClick: func() {
							s.closeFileManagerOpsDialog()
						},
					})
					Button(ButtonOpts{
						Text:     confirm,
						Label:    confirm,
						Variant:  ButtonPrimary,
						Disabled: func() bool { return opsSig.Get().busy },
						OnClick: func() {
							s.submitFileManagerOpsDialog()
						},
					})
				})
				modalResizeGripsMin(modalDragFileManagerOp, fileManagerOpsCardWidth, fileManagerOpsCardHeight, 360, 160)
			})
	})
}
