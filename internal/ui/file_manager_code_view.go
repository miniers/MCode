package mcodeui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/locale"
)

const (
	fileManagerRevealMaxRetries = 3
	fileManagerSaveTimeout      = 30 * time.Second
)

// fileManagerCodePreview 是某一栏代码预览缓存的编辑器状态：state 跨帧保留选区与滚动位置，
// content / fontSize 记录上次同步进去的文本与字号，用来判断这一帧是否需要更新；
// revealSeq / revealRetryCount 限制视口高度为 0 时的重绘重试次数，防止逐帧重绘。
type fileManagerCodePreview struct {
	state            *editor.State
	el               ui.Element
	mounted          bool
	content          string
	fontSize         float32
	revealSeq        int
	revealRetryCount int
}

// fileManagerTabEditable 报告该 tab 是否允许就地编辑：仅完整加载的文本文件可编辑。
func fileManagerTabEditable(tab fileManagerTabSnapshot) bool {
	return tab.kind == "text" && !tab.hasMore && !tab.limitReached && tab.fileErr == ""
}

// fileManagerCodePreviewTab 报告该 tab 的预览是否由代码编辑器直接占满一栏。
// 代码编辑器自带滚动，这种预览不能再套外层 ui.Scroll，否则会出现两层滚动；
// 图片、错误、加载中、未加载内容和 Markdown 预览仍走原来的滚动容器。
func fileManagerCodePreviewTab(tab fileManagerTabSnapshot) bool {
	if tab.fileErr != "" || tab.kind == "image" || tab.kind == "binary" {
		return false
	}
	if (tab.fileLoading || tab.kind == "") && tab.content == "" {
		return false
	}
	return !(tab.mdPreview && isMarkdownPath(tab.path))
}

// renderFileManagerEditorFindBar 渲染代码预览内嵌查找条：复用 FindBar 控制，
// 在输入框获焦时自动全选现有查询文本，便于再次点击「搜索」或按 ⌘F 时直接替换。
func renderFileManagerEditorFindBar(bar ui.Element, f *editor.FindBar) {
	bar.Style(style.Gap(4), style.Padding(Space2), style.Background(style.Palette.Inverse), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusMD))
	bar = applyElevation(bar, ElevPopover)
	size := f.Size()
	fieldStyle := style.Of(
		style.Width(220),
		style.MinWidth(0),
		style.MinHeight(24),
		style.Padding(settingsBadgePadY, Space2),
		style.FontSize(uiFontBind(TypeFootnote)),
		style.BorderColor(style.Palette.Border),
		style.When(f.Invalid().Get, style.BorderColor(style.Palette.Danger)),
	)
	btnStyle := style.Of(style.Padding(Space0, Space2), style.MinHeight(22), style.FontSize(uiFontBind(TypeFootnote)))
	button := func(label, tip string, fn func()) ui.Element {
		return ui.Button(label).Label(tip).Tooltip(tip).Style(btnStyle).OnClick(fn)
	}
	toggle := func(on *ui.Signal[bool], label, tip string) {
		ui.Button(label).Label(tip).Tooltip(tip).Style(style.Padding(Space0, settingsPillPadX), style.MinHeight(22), style.FontSize(uiFontBind(TypeCaption)), style.Checked(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText))).Checked(on).OnClick(func() { on.Set(!on.Peek()) })
	}
	ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		in := f.QueryInput(ui.TextInput(f.Query()).Placeholder(locale.T("commonSearch")))
		in.Label(locale.T("commonSearch")).Style(fieldStyle).AutoFocus().OnFocus(func(on bool) {
			if on {
				in.SetTextSelection(0, utf8.RuneCountInString(f.Query().Peek()))
			}
		})
		ui.Show(func() bool { return size.Get() > 0 }, func() {
			toggle(f.CaseSensitive(), "Aa", "Match Case")
			toggle(f.WholeWord(), "ab", "Match Whole Word")
			toggle(f.Regexp(), ".*", "Use Regular Expression")
			toggle(f.InSelection(), "[ ]", "Find in Selection")
		})
		ui.Show(func() bool { return size.Get() > 1 }, func() {
			ui.Text(f.Status()).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.MinWidth(64)).Role(ui.RoleStatus)
		})
		ui.Show(func() bool { return size.Get() > 0 }, func() {
			button("↑", "Previous Match", f.Previous)
			button("↓", "Next Match", f.Next)
		})
		if f.CanReplace() {
			r := f.Replacing()
			button("⇄", "Replace", func() { r.Set(!r.Peek()) })
		}
		button("✕", locale.T("commonClose"), f.Close)
	})
	ui.Show(f.Replacing(), func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			f.ReplacementInput(ui.TextInput(f.Replacement()).Placeholder("Replace")).Label("Replace").Style(fieldStyle)
			ui.Show(func() bool { return size.Get() > 0 }, func() {
				button("Replace", "Replace", f.Replace)
				button("Replace All", "Replace All", f.ReplaceAll)
			})
		})
	})
}

// newFileManagerCodeState 按预览内容新建一份只读编辑器状态。
func newFileManagerCodeState(filePath, content string, size float32) *editor.State {
	buffer := editor.NewBuffer(content)
	buffer.SetLanguage(editor.LanguageFor(filePath))
	return &editor.State{
		Buffer:        buffer,
		Font:          editor.Font{Size: size},
		LineNumbers:   editor.LineNumbersOn,
		ReadOnly:      true,
		NoActiveLine:  true,
		SoftWrap:      false,
		Label:         path.Base(filePath),
		Bindings:      []editor.Binding{{Mods: ui.Cmd, Key: ui.KeyF, Command: editor.NoCommand}},
		RenderFindBar: renderFileManagerEditorFindBar,
	}
}

// fileManagerCodeViewFor 返回 st 窗口里 key 对应的编辑器状态，并把文本与字号同步到最新。
// st 为 nil 时退化为每帧新建一个临时状态，不缓存。
// 文本变化时：新内容以旧内容为前缀（「加载更多」追加新块）就只把多出来的部分插到末尾，
// 这样编辑器的滚动位置与已有选区都不会跳回开头；否则用 Buffer.Reset 整体换文本。
func fileManagerCodeViewFor(st *fileManagerState, key, filePath, content string, size float32) *editor.State {
	if st == nil {
		return newFileManagerCodeState(filePath, content, size)
	}
	if st.codeViews == nil {
		st.codeViews = make(map[string]*fileManagerCodePreview)
	}
	view := st.codeViews[key]
	if view == nil {
		view = &fileManagerCodePreview{
			state:     newFileManagerCodeState(filePath, content, size),
			content:   content,
			fontSize:  size,
			revealSeq: -1,
		}
		st.codeViews[key] = view
		return view.state
	}
	if view.content != content {
		if !view.state.Buffer.Modified() {
			if strings.HasPrefix(content, view.content) {
				// Buffer.Edit 的坐标是编辑前文本的字节偏移，追加就是「末尾到末尾」插入。
				buffer := view.state.Buffer
				if rest := content[len(view.content):]; rest != "" {
					end := buffer.Len()
					buffer.Edit(editor.Edit{Start: end, End: end, Text: rest})
					// 预览是只读快照，追加不该把缓冲区标成「已修改」。
					// 撤销历史会留下一步（Buffer 没有单独清历史的公开方法），
					// 但只读编辑器不响应 Undo，用户碰不到。
					buffer.MarkSaved()
				}
			} else {
				view.state.Buffer.Reset(content)
			}
			view.content = content
		}
	}
	if view.fontSize != size {
		// Theme 留空：DefaultTheme 会跟随当前窗口的浅色 / 深色主题。
		view.state.Font.Size = size
		view.fontSize = size
	}
	return view.state
}

// renderFileManagerCodePreview 渲染代码编辑器：按文件名识别语言做语法高亮，显示行号，
// 完整加载的文本文件可直接编辑并按 Cmd/Ctrl+S 保存，未完整加载或非文本保持只读。
func renderFileManagerCodePreview(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) ui.Element {
	manager := getFileManagerState(s)
	key := keyPrefix + tab.path
	st := fileManagerCodeViewFor(manager, key, tab.path, tab.content, ui.Untrack(func() float32 { return fileManagerPreviewFontSize(s) }))
	var preview *fileManagerCodePreview
	if manager != nil && manager.codeViews != nil {
		preview = manager.codeViews[key]
	}
	if preview != nil && preview.mounted && preview.state == st {
		// mygo ui.Dynamic 先建新树再清理旧树；若直接复用同一 State，旧树 OnCleanup 会把新视图的 ed.c 置 nil。
		old := preview.state
		next := &editor.State{
			Buffer:        old.Buffer,
			Font:          old.Font,
			LineNumbers:   old.LineNumbers,
			ReadOnly:      old.ReadOnly,
			NoActiveLine:  old.NoActiveLine,
			SoftWrap:      old.SoftWrap,
			Label:         old.Label,
			Bindings:      old.Bindings,
			RenderFindBar: old.RenderFindBar,
		}
		ui.Untrack(func() struct{} {
			if sels := old.Selections(); len(sels) > 0 {
				next.SetSelections(sels...)
			}
			if y := old.ScrollY(); y != 0 {
				next.SetScrollY(y)
			}
			if x := old.ScrollX(); x != 0 {
				next.SetScrollX(x)
			}
			return struct{}{}
		})
		preview.state = next
		st = next
	}
	if preview != nil {
		preview.mounted = true
		mountedState := st
		ui.OnCleanup(func() {
			if preview.state == mountedState {
				preview.mounted = false
			}
		})
	}

	readLatestTab := func() fileManagerTabSnapshot {
		if manager == nil {
			return tab
		}
		manager.tabsRevSignal().Get()
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		if live := manager.findTabLocked(tab.path); live != nil {
			snap := fileManagerSnapshotLocked(manager)
			if found, ok := snap.tabByPath(tab.path); ok {
				return found
			}
		}
		return tab
	}

	highlightAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: DurBase, Ease: EaseSnap})
	var edEl ui.Element
	prevHlFirst, prevHlLast := -1, -1

	syncEditor := func(cur fileManagerTabSnapshot) (changed, relayout bool) {
		var oldContent string
		var oldFontSize float32
		if preview != nil {
			oldContent = preview.content
			oldFontSize = preview.fontSize
		}
		fileManagerCodeViewFor(manager, key, cur.path, cur.content, ui.Untrack(func() float32 { return fileManagerPreviewFontSize(s) }))
		if preview != nil {
			if preview.content != oldContent || preview.fontSize != oldFontSize {
				changed = true
			}
		} else {
			changed = true
		}
		editable := fileManagerTabEditable(cur)
		if st.ReadOnly != !editable {
			st.ReadOnly = !editable
			changed = true
		}
		if st.NoActiveLine != !editable {
			st.NoActiveLine = !editable
			changed = true
		}
		pendingFind := false
		if manager != nil {
			fileManagerMu.Lock()
			if manager.pendingFindKey == key {
				manager.pendingFindKey = ""
				pendingFind = true
			}
			fileManagerMu.Unlock()
			if pendingFind {
				st.Run(editor.Find)
				changed = true
				relayout = true
			}
		}
		jumped := false
		if cur.reveal {
			lineCount := st.Buffer.LineCount()
			switch {
			case cur.hlFirst > lineCount && cur.hasMore && !cur.limitReached:
				s.loadMoreFileManagerTab(cur.path)
			case st.ViewportHeight() <= 0:
				if manager != nil {
					if p := manager.codeViews[key]; p != nil {
						if p.revealSeq != cur.revealSeq {
							p.revealSeq = cur.revealSeq
							p.revealRetryCount = 0
						}
						if p.revealRetryCount < fileManagerRevealMaxRetries {
							p.revealRetryCount++
							s.invalidate()
						}
					}
				}
			case lineCount > 0:
				st.GoTo(editor.Pos{Line: min(cur.hlFirst, lineCount) - 1})
				highlightAnim.Jump(0)
				jumped = true
				changed = true
				fileManagerMu.Lock()
				if live := manager.findTabLocked(cur.path); live != nil && live.revealSeq == cur.revealSeq {
					live.reveal = false
				}
				fileManagerMu.Unlock()
			}
		}
		if jumped || cur.hlFirst != prevHlFirst || cur.hlLast != prevHlLast {
			prevHlFirst, prevHlLast = cur.hlFirst, cur.hlLast
			changed = true
			if cur.hlFirst > 0 && cur.hlLast >= cur.hlFirst {
				if reduceMotionPeek() {
					highlightAnim.Jump(1)
				} else {
					highlightAnim.Set(1)
				}
				st.LineBackgrounds = []editor.LineBackground{{First: cur.hlFirst - 1, Last: cur.hlLast - 1, Color: fileManagerLineHighlightColor(ui.Untrack(ThemeAccentSubtle), highlightAnim.Peek())}}
			} else {
				st.LineBackgrounds = nil
			}
		}
		return changed, relayout
	}

	ui.Untrack(func() struct{} {
		syncEditor(tab)
		return struct{}{}
	})

	e := ui.Column().Key(keyPrefix+"code-view-container").
		Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
	e.Children(func() {
		edEl = editor.View(st).Key(keyPrefix+"code-view").
			Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).
			OnKey(func(k ui.KeyEvent) bool {
				cur := readLatestTab()
				if fileManagerTabEditable(cur) && k.Mods == ui.Cmd && k.Key == ui.KeyS {
					s.saveFileManagerTab(cur.path, keyPrefix)
					return true
				}
				return false
			})
	})
	if manager != nil && manager.codeViews != nil {
		if preview := manager.codeViews[key]; preview != nil {
			preview.el = edEl
		}
	}
	if manager != nil && edEl.Valid() {
		wantFocus := false
		fileManagerMu.Lock()
		if manager.pendingPaneFocus && manager.active == tab.path && keyPrefix != "" {
			manager.pendingPaneFocus = false
			wantFocus = true
		}
		fileManagerMu.Unlock()
		if wantFocus {
			edEl.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
	}

	if s != nil {
		type editorSync struct {
			tabsRev  uint64
			fontSize float32
		}
		watchChange(func() editorSync {
			var rev uint64
			if manager != nil {
				rev = manager.tabsRevSignal().Get()
			}
			return editorSync{rev, fileManagerPreviewFontSize(s)}
		}, func(_, _ editorSync) {
			cur := ui.Untrack(readLatestTab)
			changed, relayout := syncEditor(cur)
			if !changed && !relayout {
				return
			}
			st.Refresh()
			if edEl.Valid() {
				if relayout {
					edEl.Relayout()
				} else {
					edEl.Repaint()
				}
			}
		})
		watchChange(func() bool {
			_ = st.Version()
			return st.Buffer != nil && st.Buffer.Modified()
		}, func(_, _ bool) {
			if manager != nil {
				fileManagerMu.Lock()
				syncFileManagerDirtyLocked(manager)
				fileManagerMu.Unlock()
			}
			fileManagerTabsChanged(s)
		})
	}
	type hlSync struct {
		progress float32
		color    style.Color
		first    int
		last     int
	}
	watchChange(func() hlSync {
		first, last := tab.hlFirst, tab.hlLast
		if manager != nil {
			manager.tabsRevSignal().Get()
			fileManagerMu.Lock()
			if live := manager.findTabLocked(tab.path); live != nil {
				first, last = live.hlFirst, live.hlLast
			}
			fileManagerMu.Unlock()
		}
		return hlSync{
			progress: highlightAnim.Get(),
			color:    ThemeAccentSubtle(),
			first:    first,
			last:     last,
		}
	}, func(v, _ hlSync) {
		if v.first > 0 && v.last >= v.first {
			st.LineBackgrounds = []editor.LineBackground{{First: v.first - 1, Last: v.last - 1, Color: fileManagerLineHighlightColor(v.color, v.progress)}}
		} else {
			st.LineBackgrounds = nil
		}
		st.Refresh()
		if edEl.Valid() {
			edEl.Repaint()
		}
	})
	return e
}

func (s *chatState) updateFileManager(fn func()) {
	if getFileManagerState(s) == nil || fn == nil {
		return
	}
	postFileManagerUI(s, s.uiContext(), func() {
		fn()
		s.invalidate()
	})
}

func syncFileManagerDirtyLocked(st *fileManagerState) {
	if st == nil || st.codeViews == nil {
		return
	}
	for _, tab := range st.tabs {
		hasView := false
		dirty := false
		for _, prefix := range []string{"file-manager-pane-0-", "file-manager-pane-1-"} {
			if preview := st.codeViews[prefix+tab.path]; preview != nil && preview.state != nil && preview.state.Buffer != nil {
				hasView = true
				if preview.state.Buffer.Modified() {
					dirty = true
					break
				}
			}
		}
		if hasView {
			tab.dirty = dirty
		}
	}
}

func fileManagerSHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func isFileWriteVersionConflict(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrFileVersionConflict) || strings.Contains(err.Error(), "-32009")
}

func (s *chatState) saveFileManagerTab(filePath, keyPrefix string) {
	if s == nil || filePath == "" {
		return
	}
	st := getFileManagerState(s)
	if st == nil {
		return
	}
	client, ok := fileOpsClient(s)
	if !ok {
		return
	}

	viewKey := keyPrefix + filePath
	var preview *fileManagerCodePreview
	if st.codeViews != nil {
		preview = st.codeViews[viewKey]
	}
	if preview == nil || preview.state == nil || preview.state.Buffer == nil {
		return
	}

	var buf strings.Builder
	_, _ = preview.state.Buffer.WriteTo(&buf)
	newContent := buf.String()
	savedVersion := preview.state.Buffer.Version()
	expectedContent := preview.content

	fileManagerMu.Lock()
	tab := st.findTabLocked(filePath)
	if tab == nil || tab.saving || tab.kind != "text" || tab.hasMore || tab.limitReached || tab.fileErr != "" {
		fileManagerMu.Unlock()
		return
	}
	if expectedContent == "" {
		expectedContent = tab.content
	}
	threadID := st.threadID
	if threadID == "" {
		fileManagerMu.Unlock()
		return
	}
	tab.saving = true
	tab.saveGen++
	saveGen := tab.saveGen
	tabGen := tab.gen
	fileManagerMu.Unlock()
	fileManagerTabsChanged(s)

	expectedHash := fileManagerSHA256Hex(expectedContent)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), fileManagerSaveTimeout)
		defer cancel()
		_, err := client.FilesWrite(ctx, threadID, filePath, newContent, expectedHash)
		s.updateFileManager(func() {
			s.finishFileManagerSave(st, tab, threadID, filePath, viewKey, newContent, savedVersion, tabGen, saveGen, err)
		})
	}()
}

func (s *chatState) finishFileManagerSave(st *fileManagerState, tab *fileManagerTab, threadID, filePath, viewKey, savedContent string, savedVersion uint64, tabGen, saveGen int, err error) {
	fileManagerMu.Lock()
	if st.threadID != threadID || !st.tabLiveLocked(tab, tabGen) || tab.saveGen != saveGen {
		fileManagerMu.Unlock()
		return
	}
	tab.saving = false
	if err != nil {
		fileManagerMu.Unlock()
		fileManagerTabsChanged(s)
		s.invalidate()
		if isFileWriteVersionConflict(err) {
			s.setToast(locale.T("sideFileDiskChangedUnsaved"))
		} else {
			s.setToast(locale.T("sideFileSaveFailed", "err", err.Error()))
		}
		return
	}
	tab.content = savedContent
	tab.totalSize = int64(len(savedContent))
	updateFileManagerTabLineCountLocked(tab)
	tab.temporary = false
	fileManagerMu.Unlock()

	if st.codeViews != nil {
		if preview := st.codeViews[viewKey]; preview != nil && preview.state != nil && preview.state.Buffer != nil {
			preview.content = savedContent
			if preview.state.Buffer.Version() == savedVersion {
				preview.state.Buffer.MarkSaved()
			}
			dirty := preview.state.Buffer.Modified()
			fileManagerMu.Lock()
			if st.tabLiveLocked(tab, tabGen) {
				tab.dirty = dirty
			}
			fileManagerMu.Unlock()
		}
	}
	fileManagerTabsChanged(s)
	s.invalidate()
}

// fileManagerLineHighlightColor 按淡入进度缩放高亮透明度；base 已是柔和透明色，这里只做线性缩放。
func fileManagerLineHighlightColor(base style.Color, progress float32) style.Color {
	progress = min(max(progress, 0), 1)
	return base.Alpha(progress)
}

// fileManagerTabSearchable 报告标签页是否支持内容查找（文本/代码预览或 Markdown 渲染预览）。
func fileManagerTabSearchable(tab fileManagerTabSnapshot) bool {
	if fileManagerCodePreviewTab(tab) {
		return true
	}
	if tab.fileErr != "" || tab.kind == "image" || tab.kind == "binary" {
		return false
	}
	if (tab.fileLoading || tab.kind == "") && tab.content == "" {
		return false
	}
	return tab.mdPreview && isMarkdownPath(tab.path)
}

// openFileManagerTabFind 打开指定栏位标签的编辑器查找条；若处于 Markdown 渲染预览则先切回源码，
// 等下一帧 renderFileManagerCodePreview 创建编辑器状态后再执行查找。
func (s *chatState) openFileManagerTabFind(tab fileManagerTabSnapshot, keyPrefix string) bool {
	if s == nil || tab.path == "" || !fileManagerTabSearchable(tab) {
		return false
	}
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	key := keyPrefix + tab.path
	if tab.mdPreview && isMarkdownPath(tab.path) {
		fileManagerMu.Lock()
		st.pendingFindKey = key
		fileManagerMu.Unlock()
		s.setFileManagerTabMarkdownPreview(tab.path, false)
		return true
	}
	var preview *fileManagerCodePreview
	if st.codeViews != nil {
		preview = st.codeViews[key]
	}
	if preview != nil && preview.state != nil {
		// mygo FindBar 聚焦不自动全选；无选区且无既有查询时不保留光标词猜测。
		clearGuessed := preview.state.SelectedText() == "" && preview.state.FindQuery().Text == ""
		preview.state.Run(editor.Find)
		if clearGuessed {
			q := preview.state.FindQuery()
			q.Text = ""
			preview.state.SetFindQuery(q)
		}
		if preview.el.Valid() {
			preview.el.Relayout()
		}
		s.invalidate()
		return true
	}
	fileManagerMu.Lock()
	st.pendingFindKey = key
	fileManagerMu.Unlock()
	s.invalidate()
	return true
}

// openFileManagerFindIfFocused 在右栏文件预览或文件面板当前拥有焦点时打开查找：
// 可搜索预览栏优先打开行内查找条，其余焦点位置聚焦文件面板搜索框。
func openFileManagerFindIfFocused(s *chatState) bool {
	if s == nil || !isFileManagerOpen(s) {
		return false
	}
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	path := st.previewFocusPath
	prefix := st.previewFocusPrefix
	panelFocused := st.panelFocused
	snap := fileManagerSnapshotLocked(st)
	fileManagerMu.Unlock()
	if path != "" && prefix != "" {
		if tab, ok := snap.tabByPath(path); ok {
			return s.openFileManagerTabFind(tab, prefix)
		}
	}
	if panelFocused || (st.panel.Valid() && st.panel.FocusWithin()) {
		return fileManagerFocusSearch(s)
	}
	return false
}

// pruneFileManagerCodeViews 删除 st 窗口本帧不再渲染的缓存项：关掉的 tab 与不再显示该 tab 的栏位。
// 只清理本窗口自己的缓存，不影响其他窗口已打开的预览。
func pruneFileManagerCodeViews(st *fileManagerState, live map[string]bool) {
	if st == nil {
		return
	}
	for key := range st.codeViews {
		if !live[key] {
			delete(st.codeViews, key)
		}
	}
}
