package mcodeui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const fileTreeHoverExpandDelay = 600 * time.Millisecond

// fileTreeDragPayload 的切片独立于树缓存，拖动开始后不再修改。
type fileTreeDragPayload struct {
	ThreadID string
	Identity string
	Paths    []string
}

// fileTreePathAllowedLocked 判断路径是否可参与拖拽（非受保护及其子项、非只看改动中的已删除项）。
// 调用方持 fileManagerMu。
func fileTreePathAllowedLocked(tree *fileTreeState, path string) bool {
	if tree.onlyChanged && tree.git[path].Status == "D" {
		return false
	}
	for ancestor := path; ancestor != ""; ancestor = fileManagerParentPath(ancestor) {
		if tree.entries[ancestor].Protected {
			return false
		}
	}
	return true
}

func fileTreeDragReference(s *chatState, threadID string, entry FileEntry) (fileTreeDragPayload, bool) {
	ref := inspectorFileReference(s, threadID, entry.Path, 0, 0)
	payload := fileTreeDragPayload{ThreadID: threadID, Identity: ref.Identity}
	st := getFileManagerState(s)
	if st == nil || entry.Protected {
		return payload, false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.threadID != threadID {
		return payload, false
	}
	tree := ensureFileTreeLocked(st)
	selection, _, _ := fileTreeActiveSelectionLocked(tree)
	if !fileTreePathAllowedLocked(tree, entry.Path) {
		return payload, false
	}
	if selection.PeekHas(entry.Path) {
		for _, path := range fileTreeVisiblePathsLocked(tree) {
			if selection.PeekHas(path) && fileTreePathAllowedLocked(tree, path) {
				payload.Paths = append(payload.Paths, path)
			}
		}
	} else {
		payload.Paths = []string{entry.Path}
	}
	return payload, len(payload.Paths) > 0
}

func (p fileTreeDragPayload) refs() []inspectorFileRef {
	refs := make([]inspectorFileRef, 0, len(p.Paths))
	for _, path := range p.Paths {
		refs = append(refs, inspectorFileRef{ThreadID: p.ThreadID, Identity: p.Identity, Path: path})
	}
	return refs
}

func composerInspectorDrop(s *chatState, target ui.Element) bool {
	target.OnDragOver(func(payload fileTreeDragPayload, over bool) {
		if over {
			threadID, root, main := getSelectedThreadDirs(s)
			over = payload.ThreadID == threadID && payload.Identity == root+"\x00"+main
		}
		setComposerFileDragOver(s, over)
	})
	target.OnDrop(func(payload fileTreeDragPayload, _ ui.Point) {
		threadID, root, main := getSelectedThreadDirs(s)
		if payload.ThreadID == threadID && payload.Identity == root+"\x00"+main {
			s.addInspectorFileRefs(payload.refs())
		}
		setComposerFileDragOver(s, false)
	})
	return false
}

// fileTreeDragPayloadMatchesTree 校验拖拽载荷的会话与工作区身份是否与当前树一致。
func fileTreeDragPayloadMatchesTree(s *chatState, threadID string, payload fileTreeDragPayload) bool {
	if s == nil || threadID == "" {
		return false
	}
	curThreadID, root, main := getSelectedThreadDirs(s)
	return payload.ThreadID == threadID &&
		payload.ThreadID == curThreadID &&
		payload.Identity == root+"\x00"+main
}

// fileTreePlanMove 纯函数校验并计算树内拖放移动计划：
// 返回最终要移动的路径列表；若不合法，返回空切片与原因；
// 若所有路径的父目录都已是目标目录，则返回空切片与空原因（不移动、不高亮、不提示）。
func fileTreePlanMove(paths []string, targetDir string, entries map[string]FileEntry, children map[string][]string) ([]string, string) {
	targetDir = strings.Trim(strings.TrimSpace(targetDir), "/")
	normalized := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.Trim(strings.TrimSpace(p), "/")
		if p != "" {
			normalized = append(normalized, p)
		}
	}
	collapsed := fileManagerCollapseNestedPaths(normalized)
	if len(collapsed) == 0 {
		return nil, ""
	}

	for anc := targetDir; anc != ""; anc = fileManagerParentPath(anc) {
		if entries[anc].Protected {
			return nil, locale.T("sideFileDragProtected")
		}
	}
	if targetDir != "" {
		if entry, ok := entries[targetDir]; ok && !entry.IsDir {
			return nil, locale.T("sideFileDragNotFolder")
		}
	}

	for _, p := range collapsed {
		if fileManagerPathUnder(targetDir, p) {
			return nil, locale.T("sideFileDragIntoSelf")
		}
	}

	movePaths := make([]string, 0, len(collapsed))
	for _, p := range collapsed {
		if fileManagerParentPath(p) == targetDir {
			continue
		}
		movePaths = append(movePaths, p)
	}
	if len(movePaths) == 0 {
		return nil, ""
	}

	existing := make(map[string]bool, len(children[targetDir]))
	for _, child := range children[targetDir] {
		existing[fileManagerTabName(child)] = true
	}
	seenNames := make(map[string]bool, len(movePaths))
	for _, p := range movePaths {
		name := fileManagerTabName(p)
		if existing[name] || seenNames[name] {
			return nil, locale.T("sideFileDragExists", "name", name)
		}
		seenNames[name] = true
	}
	return movePaths, ""
}

// fileTreeEvaluateDrop 校验树内放置载荷并返回移动计划；matched 为 false 表示不属于当前树。
func fileTreeEvaluateDrop(s *chatState, threadID string, payload fileTreeDragPayload, targetDir string) (movePaths []string, reason string, valid bool, matched bool) {
	if !fileTreeDragPayloadMatchesTree(s, threadID, payload) {
		return nil, "", false, false
	}
	st := getFileManagerState(s)
	if st == nil {
		return nil, "", false, false
	}
	if st.renameSignal().Peek().active {
		return nil, "", false, false
	}
	fileManagerMu.Lock()
	if st.threadID != threadID || st.tree == nil || st.tree.onlyChanged {
		fileManagerMu.Unlock()
		return nil, "", false, false
	}
	kids := st.tree.rawChildren[targetDir]
	if kids == nil {
		kids = st.tree.children[targetDir]
	}
	targetChildren := map[string][]string{targetDir: kids}
	movePaths, reason = fileTreePlanMove(payload.Paths, targetDir, st.tree.entries, targetChildren)
	fileManagerMu.Unlock()
	return movePaths, reason, len(movePaths) > 0 && reason == "", true
}

// moveFileTreePaths 在后台按顺序把 paths 移动到 targetDir，复用重命名后处理并同步展开与选区。
func (s *chatState) moveFileTreePaths(threadID string, paths []string, targetDir string) {
	if s == nil || threadID == "" || len(paths) == 0 {
		return
	}
	client, ok := fileOpsClient(s)
	if !ok {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	fileManagerMu.Lock()
	if st.threadID != threadID {
		fileManagerMu.Unlock()
		return
	}
	sessionGen := st.gen
	fileManagerMu.Unlock()

	moveList := append([]string(nil), paths...)
	go func(tid string, gen int, items []string, dst string) {
		ctx := context.Background()
		moved := make([]string, 0, len(items))
		for _, oldPath := range items {
			newPath := fileManagerJoinPath(dst, fileManagerTabName(oldPath))
			renamed, err := performFileManagerRename(ctx, client, tid, oldPath, newPath)
			if err != nil {
				s.setToast(locale.T("sideFileDragPartialFailed", "moved", len(moved), "path", oldPath, "err", err.Error()))
				return
			}
			fileManagerMu.Lock()
			sameSession := st.threadID == tid && st.gen == gen
			fileManagerMu.Unlock()
			if !sameSession {
				return
			}
			moved = append(moved, renamed)
			old := oldPath
			next := renamed
			s.updateFileManager(func() {
				fileManagerMu.Lock()
				stillSame := st.threadID == tid && st.gen == gen
				fileManagerMu.Unlock()
				if !stillSame {
					return
				}
				s.applyFileManagerRename(tid, old, next)
			})
		}

		movedCopy := append([]string(nil), moved...)
		s.updateFileManager(func() {
			needLoadTarget := false
			var notify func()
			fileManagerMu.Lock()
			if st.threadID == tid && st.gen == gen {
				tree := ensureFileTreeLocked(st)
				if dst != "" {
					if tree.open == nil {
						tree.open = ui.NewSet[string]()
					}
					for _, anc := range fileTreeAncestors(dst) {
						if anc != "" {
							tree.open.Add(anc)
						}
					}
					st.dir = dst
					needLoadTarget = tree.children[dst] == nil && !tree.loading[dst]
				}
				if tree.selection == nil {
					tree.selection = ui.NewSet[string]()
				}
				tree.selection.Clear()
				for _, p := range movedCopy {
					tree.selection.Add(p)
				}
				if len(movedCopy) > 0 {
					tree.selected = fileTreeRowIndexLocked(tree, movedCopy[0])
					if tree.selectedKey != nil {
						tree.selectedKey.Set(movedCopy[0])
					}
					if len(movedCopy) == 1 {
						tree.revealPath = movedCopy[0]
					}
				}
				fileTreeBumpOutlineGenLocked(tree)
				notify = fileTreePrepareNotifyLocked(tree)
			}
			fileManagerMu.Unlock()
			if notify != nil {
				notify()
			}

			if needLoadTarget {
				s.fileTreeLoadDir(tid, dst)
			}
			inspectorRemember(s)
		})
	}(threadID, sessionGen, moveList, targetDir)
}
