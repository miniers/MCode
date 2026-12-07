package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/git"
	"mcode/internal/locale"
)

// archiveWorktreeItem 描述归档页「Worktree 清理」区块中的一条扫描结果。
type archiveWorktreeItem struct {
	Path      string
	Branch    string
	RepoRoot  string
	SizeBytes int64
	Merged    bool
	Clean     bool
	Orphan    bool
	InUse     bool
}

// archiveWorktreeState 维护「Worktree 清理」区块的运行时会话状态。
type archiveWorktreeState struct {
	mu       sync.Mutex
	loaded   bool
	scanning bool
	scanErr  string
	items    []archiveWorktreeItem
	selected map[string]bool // worktree 路径 -> 勾选状态

	purging       bool
	resultText    string
	resultRemoved int
	resultFailed  []string

	confirmOpen  bool
	confirmDirty bool // 「我确认丢弃未提交改动」
}

var globalArchiveWorktreeState archiveWorktreeState

// resetArchiveWorktreeStateForTest 重置清理区块状态，供单元测试隔离使用。
func resetArchiveWorktreeStateForTest() {
	globalArchiveWorktreeState.mu.Lock()
	defer globalArchiveWorktreeState.mu.Unlock()
	globalArchiveWorktreeState.loaded = false
	globalArchiveWorktreeState.scanning = false
	globalArchiveWorktreeState.scanErr = ""
	globalArchiveWorktreeState.items = nil
	globalArchiveWorktreeState.selected = nil
	globalArchiveWorktreeState.purging = false
	globalArchiveWorktreeState.resultText = ""
	globalArchiveWorktreeState.resultRemoved = 0
	globalArchiveWorktreeState.resultFailed = nil
	globalArchiveWorktreeState.confirmOpen = false
	globalArchiveWorktreeState.confirmDirty = false
}

// archiveWtItemDirty 判断该项是否存在未提交改动；孤立项（目录已不存在）按无改动处理。
func archiveWtItemDirty(it archiveWorktreeItem) bool {
	return !it.Orphan && !it.Clean
}

// archiveWtSelectable 判断该项是否可被勾选；正在被会话使用的 worktree 不可选。
func archiveWtSelectable(it archiveWorktreeItem) bool {
	return !it.InUse
}

// archiveWtSelectedItems 返回当前选中且仍可选的项，保持扫描顺序。
func archiveWtSelectedItems(items []archiveWorktreeItem, selected map[string]bool) []archiveWorktreeItem {
	var out []archiveWorktreeItem
	for _, it := range items {
		if selected[it.Path] && archiveWtSelectable(it) {
			out = append(out, it)
		}
	}
	return out
}

// archiveWtTotalSize 汇总待清理项占用的磁盘空间。
func archiveWtTotalSize(items []archiveWorktreeItem) int64 {
	var total int64
	for _, it := range items {
		total += it.SizeBytes
	}
	return total
}

// archiveWtDirtyItems 过滤出存在未提交改动的项。
func archiveWtDirtyItems(items []archiveWorktreeItem) []archiveWorktreeItem {
	var out []archiveWorktreeItem
	for _, it := range items {
		if archiveWtItemDirty(it) {
			out = append(out, it)
		}
	}
	return out
}

// archiveWtNeedsDirtyConfirm 判断清理这批项是否需要额外的脏改动确认。
func archiveWtNeedsDirtyConfirm(items []archiveWorktreeItem) bool {
	return len(archiveWtDirtyItems(items)) > 0
}

// archiveWtCanConfirm 判断确认按钮是否可用：含未提交改动时必须先勾选确认丢弃。
func archiveWtCanConfirm(items []archiveWorktreeItem, dirtyConfirmed bool) bool {
	if len(items) == 0 {
		return false
	}
	return !archiveWtNeedsDirtyConfirm(items) || dirtyConfirmed
}

// archiveWorktreeScanTimeout 是归档页 Worktree 扫描的总时长上限。
// git 卡在仓库锁或慢盘上时必须让「扫描中」结束，否则 scanning 永久为 true，
// 扫描与清理按钮会一直禁用（S-116）。
const archiveWorktreeScanTimeout = 90 * time.Second

// archiveSettingsDataDir 读取设置面板的数据目录（构造后不再变化）。
func archiveSettingsDataDir(st *SettingsState) string {
	if st == nil {
		return ""
	}
	return st.dataDir
}

// archiveWorktreeGitRunner 创建清理区块使用的 git 执行器，
// 并把受管 worktree 基目录指向真实数据目录，供孤立目录的兜底校验使用。
func archiveWorktreeGitRunner(dataDir string) *git.Runner {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		git.SetWorktreePurgeRoots(
			filepath.Join(dir, "worktrees"),
			filepath.Join(dir, "swarm-worktrees"),
			filepath.Join(dir, "hydra-worktrees"),
		)
	}
	return git.NewRunner("", 4)
}

// loadArchiveWorktrees 异步扫描各项目遗留的 worktree。
func loadArchiveWorktrees(st *SettingsState) {
	client := archiveClient(st)
	if client == nil {
		return
	}

	globalArchiveWorktreeState.mu.Lock()
	if globalArchiveWorktreeState.scanning {
		globalArchiveWorktreeState.mu.Unlock()
		return
	}
	globalArchiveWorktreeState.scanning = true
	globalArchiveWorktreeState.scanErr = ""
	globalArchiveWorktreeState.mu.Unlock()

	go fetchArchiveWorktreesWorker(st, client)
}

func fetchArchiveWorktreesWorker(st *SettingsState, client Client) {
	items, err := scanProjectWorktrees(client, archiveSettingsDataDir(st))

	globalArchiveWorktreeState.mu.Lock()
	globalArchiveWorktreeState.scanning = false
	globalArchiveWorktreeState.loaded = true
	if err != nil {
		globalArchiveWorktreeState.scanErr = err.Error()
		globalArchiveWorktreeState.items = nil
	} else {
		globalArchiveWorktreeState.scanErr = ""
		globalArchiveWorktreeState.items = items
		// 保留仍然存在且可选的勾选状态。
		next := make(map[string]bool)
		for _, it := range items {
			if globalArchiveWorktreeState.selected[it.Path] && archiveWtSelectable(it) {
				next[it.Path] = true
			}
		}
		globalArchiveWorktreeState.selected = next
	}
	globalArchiveWorktreeState.mu.Unlock()

	if st != nil {
		st.publish(settingsDomainPage)
	}
}

// scanProjectWorktrees 扫描所有项目仓库下除主 worktree 以外的全部 worktree。
// 目录状态（未提交改动、孤立、大小）与使用中标记都来自 Client.ScanWorktrees 的一次全量扫描
// （后端对每个仓库只做一遍 git 扫描），这里不再逐项目重复扫描。
func scanProjectWorktrees(client Client, dataDir string) ([]archiveWorktreeItem, error) {
	if client == nil {
		return nil, fmt.Errorf("%s", locale.T("setExtClientUnavailable"))
	}
	// 扫描本身不再需要 git 执行器，但清理逻辑依赖这里设置的受管 worktree 基目录。
	_ = archiveWorktreeGitRunner(dataDir)

	ctx, cancel := context.WithTimeout(context.Background(), archiveWorktreeScanTimeout)
	defer cancel()
	infos, err := client.ScanWorktrees(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s", locale.T("setExtWorktreeScanTimeout", "seconds", int(archiveWorktreeScanTimeout.Seconds())))
		}
		return nil, fmt.Errorf("%s: %w", locale.T("setExtWorktreeScanErrPrefix"), err)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s", locale.T("setExtWorktreeScanTimeout", "seconds", int(archiveWorktreeScanTimeout.Seconds())))
	}
	items := make([]archiveWorktreeItem, 0, len(infos))
	seen := make(map[string]bool, len(infos))
	for _, it := range infos {
		clean := filepath.Clean(it.Path)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		items = append(items, archiveWorktreeItem{
			Path:      it.Path,
			Branch:    it.Branch,
			RepoRoot:  it.ProjectPath,
			SizeBytes: it.SizeBytes,
			Merged:    it.Merged,
			Clean:     it.Clean,
			Orphan:    it.Orphan,
			InUse:     it.Active,
		})
	}
	return items, nil
}

// archiveWorktreePathInUse 判断路径是否命中使用中集合（含符号链接解析）。
func archiveWorktreePathInUse(inUse map[string]bool, path string) bool {
	if len(inUse) == 0 || strings.TrimSpace(path) == "" {
		return false
	}
	clean := filepath.Clean(path)
	if inUse[clean] {
		return true
	}
	if real, err := filepath.EvalSymlinks(clean); err == nil && real != clean && inUse[real] {
		return true
	}
	return false
}

// purgeArchiveWorktrees 按勾选清理选中的 worktree；完成后重新扫描刷新列表。
func purgeArchiveWorktrees(st *SettingsState, targets []archiveWorktreeItem, allowDirty bool) {
	globalArchiveWorktreeState.mu.Lock()
	if globalArchiveWorktreeState.purging || len(targets) == 0 {
		globalArchiveWorktreeState.mu.Unlock()
		return
	}
	globalArchiveWorktreeState.purging = true
	globalArchiveWorktreeState.resultText = ""
	globalArchiveWorktreeState.resultRemoved = 0
	globalArchiveWorktreeState.resultFailed = nil
	globalArchiveWorktreeState.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainPage)
	}

	go func() {
		runner := archiveWorktreeGitRunner(archiveSettingsDataDir(st))
		ctx := context.Background()

		var removed int
		var freed int64
		var failed []string
		for _, it := range targets {
			err := runner.PurgeWorktree(ctx, it.RepoRoot, git.WorktreeScanItem{
				Path:      it.Path,
				Branch:    it.Branch,
				RepoRoot:  it.RepoRoot,
				SizeBytes: it.SizeBytes,
				Merged:    it.Merged,
				Clean:     it.Clean,
				Orphan:    it.Orphan,
			}, allowDirty && archiveWtItemDirty(it))
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s：%s", it.Path, err.Error()))
				continue
			}
			removed++
			freed += it.SizeBytes
		}

		globalArchiveWorktreeState.mu.Lock()
		globalArchiveWorktreeState.purging = false
		globalArchiveWorktreeState.resultRemoved = removed
		globalArchiveWorktreeState.resultFailed = failed
		switch {
		case len(failed) == 0:
			globalArchiveWorktreeState.resultText = locale.T("setExtWorktreePurgeOk", "count", removed, "size", formatFileSize(freed))
		case removed == 0:
			globalArchiveWorktreeState.resultText = locale.T("setExtWorktreePurgeFail", "count", len(failed))
		default:
			globalArchiveWorktreeState.resultText = locale.T("setExtWorktreePurgePartial", "removed", removed, "size", formatFileSize(freed), "failed", len(failed))
		}
		globalArchiveWorktreeState.mu.Unlock()
		if st != nil {
			st.publish(settingsDomainPage)
		}

		loadArchiveWorktrees(st)
	}()
}

// closeArchiveWorktreeConfirm 关闭清理确认弹窗并复位脏改动确认勾选。
func closeArchiveWorktreeConfirm(st *SettingsState) {
	globalArchiveWorktreeState.mu.Lock()
	globalArchiveWorktreeState.confirmOpen = false
	globalArchiveWorktreeState.confirmDirty = false
	globalArchiveWorktreeState.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainPage)
	}
}

// renderArchiveWorktreeSection 渲染归档页「Worktree 清理」区块：
// 列出各项目遗留的 worktree（含孤立目录、已合入、有未提交改动），勾选后确认清理。
func renderArchiveWorktreeSection(st *SettingsState) {
	renderArchiveWorktreeSectionWithTitle(st, locale.T("setExtWorktreeCleanup"))
}

type archiveWorktreeViewSnap struct {
	loaded        bool
	scanning      bool
	scanErr       string
	items         []archiveWorktreeItem
	selected      map[string]bool
	selectedItems []archiveWorktreeItem
	purging       bool
	resultText    string
	resultRemoved int
	resultFailed  []string
	confirmOpen   bool
	clientNil     bool
}

// renderArchiveWorktreeSectionWithTitle 渲染「Worktree 清理」区块，允许按入口控制是否显示卡片外小标题。
func renderArchiveWorktreeSectionWithTitle(st *SettingsState, title string) {
	st.bindUI(ui.Current())
	// 首次进入自动扫描
	globalArchiveWorktreeState.mu.Lock()
	needAutoScan := !globalArchiveWorktreeState.loaded && !globalArchiveWorktreeState.scanning && archiveClient(st) != nil
	globalArchiveWorktreeState.mu.Unlock()
	if needAutoScan {
		loadArchiveWorktrees(st)
	}

	snap := ui.NewMemoFunc(func() archiveWorktreeViewSnap {
		st.domainSignal(settingsDomainPage).Get()
		globalArchiveWorktreeState.mu.Lock()
		loaded := globalArchiveWorktreeState.loaded
		scanning := globalArchiveWorktreeState.scanning
		scanErr := globalArchiveWorktreeState.scanErr
		items := make([]archiveWorktreeItem, len(globalArchiveWorktreeState.items))
		copy(items, globalArchiveWorktreeState.items)
		selected := make(map[string]bool, len(globalArchiveWorktreeState.selected))
		for k, v := range globalArchiveWorktreeState.selected {
			selected[k] = v
		}
		purging := globalArchiveWorktreeState.purging
		resultText := globalArchiveWorktreeState.resultText
		resultRemoved := globalArchiveWorktreeState.resultRemoved
		resultFailed := append([]string(nil), globalArchiveWorktreeState.resultFailed...)
		confirmOpen := globalArchiveWorktreeState.confirmOpen
		globalArchiveWorktreeState.mu.Unlock()
		return archiveWorktreeViewSnap{
			loaded:        loaded,
			scanning:      scanning,
			scanErr:       scanErr,
			items:         items,
			selected:      selected,
			selectedItems: archiveWtSelectedItems(items, selected),
			purging:       purging,
			resultText:    resultText,
			resultRemoved: resultRemoved,
			resultFailed:  resultFailed,
			confirmOpen:   confirmOpen,
			clientNil:     archiveClient(st) == nil,
		}
	}, nil)

	renderSettingsSection("sec-archive-worktrees", title, func() {
		ui.Row().Key("archive-wt-header").
			Style(s.Padding(settingsCardPad, Space5), s.Gap(Space4), s.Justify(s.End), s.Align(s.Center)).
			Children(func() {
				Button(ButtonOpts{
					Key:      "btn-archive-wt-scan",
					Icon:     IconRefreshCw(),
					Text:     locale.T("setExtScan"),
					Variant:  ButtonSecondary,
					Size:     ControlMD,
					Disabled: func() bool { v := snap.Get(); return v.scanning || v.purging },
					OnClick:  func() { loadArchiveWorktrees(st) },
				})
				Button(ButtonOpts{
					Key:      "btn-archive-wt-purge",
					Icon:     IconTrash2(),
					Text:     locale.T("setExtWorktreePurgeSelected"),
					Variant:  ButtonDanger,
					Size:     ControlMD,
					Disabled: func() bool { v := snap.Get(); return v.scanning || v.purging || len(v.selectedItems) == 0 },
					OnClick: func() {
						globalArchiveWorktreeState.mu.Lock()
						globalArchiveWorktreeState.confirmDirty = false
						globalArchiveWorktreeState.confirmOpen = true
						globalArchiveWorktreeState.mu.Unlock()
						if st != nil {
							st.publish(settingsDomainPage)
						}
					},
				})
			})

		renderSettingsDivider("div-archive-wt")

		bodyKey := ui.NewMemo(func() string {
			v := snap.Get()
			switch {
			case v.clientNil:
				return "no_client"
			case v.scanning:
				return "scanning"
			case v.scanErr != "":
				return "err:" + v.scanErr
			case len(v.items) == 0:
				return "empty"
			default:
				var b strings.Builder
				b.WriteString("list")
				for _, it := range v.items {
					b.WriteByte('|')
					b.WriteString(filepath.Clean(it.Path))
					if v.selected[it.Path] {
						b.WriteString(":1")
					}
				}
				return b.String()
			}
		})
		ui.DynamicOn(bodyKey.Get, func(_ string) {
			v := snap.Peek()
			switch {
			case v.clientNil:
				ui.Text(locale.T("setExtWorktreeClientUnavailable")).
					Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted), s.Padding(settingsCompactPadX, Space5))
			case v.scanning:
				ui.Row().Key("archive-wt-scanning").
					Style(s.Padding(settingsCompactPadX, Space5), s.Gap(Space2), s.Align(s.Center)).
					Children(func() {
						LoadingIndicator(nil, locale.T("setExtWorktreeScanning"), IconSM)
					})
			case v.scanErr != "":
				ui.Row().Key("archive-wt-scan-error").
					Style(s.Padding(settingsCompactPadX, Space5), s.Gap(Space3), s.Align(s.Center)).
					Children(func() {
						ui.Text(locale.T("setExtWorktreeScanFailed", "err", v.scanErr)).
							Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.Danger), s.Grow(1))
						Button(ButtonOpts{
							Key:     "btn-archive-wt-retry",
							Text:    locale.T("commonRetry"),
							Variant: ButtonSecondary,
							Size:    ControlMD,
							OnClick: func() { loadArchiveWorktrees(st) },
						})
					})
			case len(v.items) == 0:
				ui.Text(locale.T("setExtWorktreeEmpty")).
					Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted), s.Padding(settingsCompactPadX, Space5))
			default:
				ui.Column().Key("archive-wt-list").Style(s.Gap(Space0), s.Padding(0, 0, Space2, 0)).Children(func() {
					rendered := make(map[string]bool, len(v.items))
					rowIdx := 0
					for _, it := range v.items {
						cleanPath := filepath.Clean(it.Path)
						if rendered[cleanPath] {
							continue
						}
						rendered[cleanPath] = true
						if rowIdx > 0 {
							renderSettingsDivider("div-archive-wt-" + cleanPath)
						}
						rowIdx++
						renderArchiveWorktreeRow(st, it, v.selected[it.Path])
					}
				})
			}
		})

		ui.Show(func() bool { return snap.Get().purging }, func() {
			ui.Row().Key("archive-wt-purging").
				Style(s.Padding(0, Space5, Space4, Space5), s.Gap(Space2), s.Align(s.Center)).
				Children(func() {
					LoadingIndicator(nil, locale.T("setExtWorktreePurging"), IconSM)
				})
		})

		resultKey := ui.NewMemo(func() string {
			v := snap.Get()
			if v.resultText == "" {
				return ""
			}
			return fmt.Sprintf("%s|%d|%d", v.resultText, v.resultRemoved, len(v.resultFailed))
		})
		ui.DynamicOn(resultKey.Get, func(k string) {
			if k == "" {
				return
			}
			v := snap.Peek()
			renderSettingsDivider("div-archive-wt-result")
			ui.Column().Key("archive-wt-result").
				Style(s.Padding(0, Space5, settingsCardPad, Space5), s.Gap(Space1)).
				Children(func() {
					color := ThemeSuccess()
					switch {
					case v.resultRemoved == 0 && len(v.resultFailed) > 0:
						color = ThemeDanger()
					case len(v.resultFailed) > 0:
						color = ThemeWarning()
					}
					ui.Text(v.resultText).
						Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(500), s.TextColor(color))
					for _, line := range v.resultFailed {
						ui.Text(line).
							Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.Danger))
					}
				})
		})

		ui.Show(func() bool { v := snap.Get(); return v.confirmOpen && len(v.selectedItems) > 0 }, func() {
			renderArchiveWorktreeConfirmModal(st, snap.Peek().selectedItems, &globalArchiveWorktreeState.confirmDirty, &globalArchiveWorktreeState.confirmOpen)
		})
	})
}

// renderArchiveWorktreeRow 渲染列表中的一行：勾选、路径、分支、大小与状态标签。
func renderArchiveWorktreeRow(st *SettingsState, it archiveWorktreeItem, checked bool) {
	key := "archive-wt-row-" + it.Path
	ui.Row().Key(key).
		Style(s.Padding(settingsCompactPadX, Space5), s.Gap(settingsCompactPadX), s.Align(s.Center)).
		Children(func() {
			selectable := archiveWtSelectable(it)
			checkedSig := ui.NewSignal(checked)
			cb := ui.Checkbox(checkedSig, "").Key("archive-wt-check-" + it.Path).
				Label(filepath.Base(it.Path))
			if !selectable {
				cb.Disabled(true)
			}
			watchChange(checkedSig.Get, func(next, _ bool) {
				if !selectable {
					return
				}
				globalArchiveWorktreeState.mu.Lock()
				if globalArchiveWorktreeState.selected == nil {
					globalArchiveWorktreeState.selected = make(map[string]bool)
				}
				globalArchiveWorktreeState.selected[it.Path] = next
				globalArchiveWorktreeState.mu.Unlock()
				if st != nil {
					st.publish(settingsDomainPage)
				}
			})

			ui.Column().Key(key+"-info").Style(s.Grow(1), s.Gap(Space0)).Children(func() {
				ui.Text(it.Path).
					Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.Text), s.SingleLine(true))
				branch := it.Branch
				if branch == "" {
					branch = locale.T("setExtWorktreeNoBranch")
				}
				ui.Text(branch).
					Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})

			ui.Text(formatFileSize(it.SizeBytes)).
				Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted))

			if it.InUse {
				renderWorktreeTag(key+"-tag-inuse", locale.T("setExtWorktreeInUse"), ThemeDanger())
			}
			if archiveWtItemDirty(it) {
				renderWorktreeTag(key+"-tag-dirty", locale.T("setExtWorktreeDirty"), ThemeWarning())
			}
			if it.Orphan {
				renderWorktreeTag(key+"-tag-orphan", locale.T("setExtWorktreeOrphan"), ThemeSecondaryText())
			}
			if it.Merged {
				renderWorktreeTag(key+"-tag-merged", locale.T("setExtWorktreeMerged"), ThemeAccent())
			}
		})
}

// renderArchiveWorktreeConfirmModal 渲染清理确认弹窗：
// 逐条列出将删除的路径与大小；含未提交改动时必须勾选「我确认丢弃这些未提交改动」才能执行。
func renderArchiveWorktreeConfirmModal(st *SettingsState, targets []archiveWorktreeItem, dirtyConfirmed *bool, open *bool) {
	if !*open {
		modalDragReset(modalDragArchiveWorktree)
		return
	}
	dirtyItems := archiveWtDirtyItems(targets)
	detail := make([]string, 0, len(targets))
	for _, it := range targets {
		branch := it.Branch
		if branch == "" {
			branch = locale.T("setExtWorktreeNoBranch")
		}
		line := fmt.Sprintf("%s · %s · %s", it.Path, branch, formatFileSize(it.SizeBytes))
		if archiveWtItemDirty(it) {
			line += locale.T("setExtWorktreeDirtyParen")
		}
		detail = append(detail, line)
	}

	dirtySig := ui.NewSignal(*dirtyConfirmed)
	watchChange(dirtySig.Get, func(next, _ bool) {
		*dirtyConfirmed = next
		if st != nil {
			st.publish(settingsDomainPage)
		}
	})

	openSig := ui.NewSignal(true)
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragArchiveWorktree,
		Open:            openSig,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtWorktreeConfirmTitle"),
		Body:            locale.T("setExtWorktreeConfirmBody", "count", len(targets), "size", formatFileSize(archiveWtTotalSize(targets))),
		Detail:          detail,
		ConfirmLabel:    locale.T("setExtConfirmDelete"),
		CancelLabel:     locale.T("commonCancel"),
		ConfirmDisabled: !archiveWtCanConfirm(targets, *dirtyConfirmed),
		// 含未提交改动时必须先勾选确认，否则确认按钮保持禁用。
		Footer: func() {
			if len(dirtyItems) == 0 {
				return
			}
			ui.Column().Key("modal-archive-wt-dirty").
				Style(s.Width(s.Fill), s.Padding(settingsCompactPadX, Space4), s.Radius(RadiusMD), s.Gap(Space2), s.Background(s.Palette.Danger.Alpha(0.12))).
				Children(func() {
					ui.Text(locale.T("setExtWorktreeDirtyCount", "count", len(dirtyItems))).
						Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(600), s.TextColor(s.Palette.Danger))
					for _, it := range dirtyItems {
						ui.Text(it.Path).
							Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.Danger), s.SingleLine(true))
					}
					ui.Row().Key("modal-archive-wt-dirty-confirm-row").
						Style(s.Gap(Space2), s.Align(s.Center)).
						Children(func() {
							ui.Checkbox(dirtySig, locale.T("setExtWorktreeConfirmDirty")).Key("modal-archive-wt-dirty-confirm")
						})
				})
		},
		OnConfirm: func() {
			openSig.Set(false)
			allowDirty := *dirtyConfirmed
			targetsCopy := append([]archiveWorktreeItem(nil), targets...)
			closeArchiveWorktreeConfirm(st)
			purgeArchiveWorktrees(st, targetsCopy, allowDirty)
		},
		OnCancel: func() {
			openSig.Set(false)
			closeArchiveWorktreeConfirm(st)
		},
	})
}
