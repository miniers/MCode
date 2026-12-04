package mcodeui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

const diffLargeFileLineThreshold = 2000
const toolDiffLineNumberWidth float32 = 40

func diffRowFilePath(file git.FileDiff) string {
	if file.Status == "deleted" || file.NewPath == "" {
		return file.OldPath
	}
	return file.NewPath
}

func diffFileLineCount(file git.FileDiff) int {
	total := 0
	for _, hunk := range file.Hunks {
		total += len(hunk.Lines)
	}
	return total
}

func prefillDiffStats(files []git.FileDiff) {
	for i := range files {
		file := &files[i]
		if file.Binary || file.IsDeferred || file.Additions != 0 || file.Deletions != 0 {
			continue
		}
		stats := toolDiffFileStatsFor(*file)
		file.Additions, file.Deletions = stats.adds, stats.dels
	}
}

// 旧接口仅有 patch，保留有限摘要与显式延迟展开，不伪装成整文件 Buffer。
func renderLegacyDiffFile(s *chatState, dp *diffPanelState, file git.FileDiff) {
	path := diffRowFilePath(file)
	collapsedSig := ui.NewSignal(false)
	syncLegacy := func() {
		diffPanelMu.Lock()
		c := dp.collapsed[path]
		diffPanelMu.Unlock()
		collapsedSig.Set(c)
	}
	syncLegacy()
	if s != nil {
		ui.Watch(gitPaneAreaSignal(s, "pane").Get, func(_, _ uint64) { syncLegacy() })
	}

	ui.Column().Key("diff-file-" + path).Style(ui.Style{Width: style.Fill}.With(motionListItem())).Children(func() {
		btn := ui.ButtonBase().Key("diff-file-header-" + path).Label(path).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, Space3)})
		btn.OnClick(func() {
			diffPanelMu.Lock()
			if dp.collapsed == nil {
				dp.collapsed = map[string]bool{}
			}
			next := !dp.collapsed[path]
			dp.collapsed[path] = next
			diffPanelMu.Unlock()
			collapsedSig.Set(next)
			if s != nil {
				invalidateGitPaneArea(s, "pane")
			}
		})
		btn.Children(func() {
			ui.Text(path).Style(ui.Style{MaxLines: 1, FontSize: uiFont(TypeFootnote)})
			adds, dels := file.Additions, file.Deletions
			if adds == 0 && dels == 0 {
				stats := toolDiffFileStatsFor(file)
				adds, dels = stats.adds, stats.dels
			}
			ui.Textf("+%d", adds).Style(ui.Style{TextColor: ThemeSuccess(), FontSize: uiFont(TypeFootnote)})
			ui.Textf("-%d", dels).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
		})
		ui.Show(func() bool { return !collapsedSig.Get() }, func() {
			ui.Column().Key("diff-file-body-" + path).Style(ui.Style{Width: style.Fill}.With(motionCollapse())).Children(func() {
				ui.Dynamic(func() {
					if s != nil {
						gitPaneAreaSignal(s, "pane").Get()
					}
					curFile := file
					diffPanelMu.Lock()
					if expandedFile, ok := dp.expandedDeferred[path]; ok {
						curFile = expandedFile
					}
					expanded := dp.expandedLarge[path]
					diffPanelMu.Unlock()
					if curFile.IsDeferred || diffFileLineCount(curFile) > diffLargeFileLineThreshold && !expanded {
						Button(ButtonOpts{Key: "diff-expand-" + path, Text: locale.T("gitDiffExpand"), Variant: ButtonSecondary, OnClick: func() {
							if curFile.IsDeferred {
								expandDeferredDiffFile(s, dp, path, curFile)
							} else {
								diffPanelMu.Lock()
								if dp.expandedLarge == nil {
									dp.expandedLarge = map[string]bool{}
								}
								dp.expandedLarge[path] = true
								diffPanelMu.Unlock()
								if s != nil {
									invalidateGitPaneArea(s, "pane")
								}
							}
						}})
						return
					}
					renderLegacyPatch(dp, path, curFile)
				})
			})
		})
	})
}

type legacyPatchRow struct {
	key    string
	header string
	line   *git.Line
}

// 直接索引解析器已有的 hunk 和行，不复制或摊平整批项目代码。
func renderLegacyPatch(_ *diffPanelState, path string, file git.FileDiff) {
	if file.Binary {
		renderDiffStatusState("legacy-binary-"+path, IconFile(), locale.T("gitBinaryFile"), "", nil)
		return
	}
	total := diffFileLineCount(file) + len(file.Hunks)
	rows := make([]legacyPatchRow, 0, total)
	for hi, hunk := range file.Hunks {
		rows = append(rows, legacyPatchRow{
			key:    fmt.Sprintf("h-%d", hi),
			header: hunk.Header,
		})
		for li := range hunk.Lines {
			rows = append(rows, legacyPatchRow{
				key:  fmt.Sprintf("l-%d-%d", hi, li),
				line: &hunk.Lines[li],
			})
		}
	}
	ui.List(rows, func(r legacyPatchRow) string { return r.key }, func(r legacyPatchRow, _ ui.ListRow) {
		if r.line == nil {
			ui.Text(r.header).Style(ui.Style{Font: "monospace", FontSize: codeFontSize(), MaxLines: 1})
			return
		}
		renderPatchLine(*r.line)
	}).Key("legacy-patch-" + path).
		Style(ui.Style{Width: style.Fill, Height: style.Px(min(float32(total)*ControlMD, 320))})
}

func renderPatchLine(line git.Line) {
	bg := style.Transparent
	if line.Kind == '+' {
		bg = ThemeSuccess().Alpha(.12)
	}
	if line.Kind == '-' {
		bg = ThemeDanger().Alpha(.12)
	}
	ui.Row().Style(ui.Style{Width: style.Fill, Background: bg}).Children(func() {
		for _, no := range []int{line.OldNo, line.NewNo} {
			text := ""
			if no > 0 {
				text = strconv.Itoa(no)
			}
			ui.Text(text).Style(ui.Style{Width: style.Px(toolDiffLineNumberWidth), Font: "monospace", FontSize: codeFontSize(), MaxLines: 1, TextColor: ThemeSecondaryText()})
		}
		ui.Text(string(line.Kind)).Style(ui.Style{Width: style.Px(Space4), Font: "monospace", FontSize: codeFontSize()})
		ui.Text(line.Text).Style(ui.Style{Font: "monospace", FontSize: codeFontSize(), MaxLines: 1, TextColor: ThemePrimaryText()}).Selectable()
	})
}

// 摘要直接使用 patch 自带的真实坐标；不再维护第二套折叠行模型。
func renderPatchSummary(key string, file git.FileDiff) {
	if file.Binary {
		renderDiffStatusState(key+"-binary", IconFile(), locale.T("gitBinaryFile"), "", nil)
		return
	}
	if file.IsDeferred {
		renderDiffStatusState(key+"-deferred", IconFile(), locale.T("gitDiffTooLarge"), "", nil)
		return
	}
	shown := 0
	for hi, hunk := range file.Hunks {
		if shown >= toolDiffMaxLines {
			break
		}
		ui.Text(hunk.Header).Key(fmt.Sprintf("%s-hunk-%d", key, hi)).Style(ui.Style{Font: "monospace", FontSize: codeFontSize(), MaxLines: 1, TextColor: ThemeSecondaryText()})
		for _, line := range hunk.Lines {
			if shown >= toolDiffMaxLines {
				break
			}
			shown++
			renderPatchLine(line)
		}
	}
	if remaining := diffFileLineCount(file) - shown; remaining > 0 {
		ui.Text(locale.T("gitDiffLinesTruncated", "count", remaining)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning()})
	}
}
