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
	c := ui.Current()
	path := diffRowFilePath(file)
	diffPanelMu.Lock()
	if expanded, ok := dp.expandedDeferred[path]; ok {
		file = expanded
	}
	collapsed, expanded := dp.collapsed[path], dp.expandedLarge[path]
	diffPanelMu.Unlock()
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Column().Key("diff-file-" + path).Style(ui.Style{Width: style.Fill}).Transition(motionListItem()).Children(func() {
		btn := ui.ButtonBase().Key("diff-file-header-" + path).Label(path).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, Space3)})
		// TODO(mygo 1.0): this handler changes dp.collapsed, dp.collapsed[path], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		btn.OnClick(func() {
			diffPanelMu.Lock()
			if dp.collapsed == nil {
				dp.collapsed = map[string]bool{}
			}
			dp.collapsed[path] = !collapsed
			diffPanelMu.Unlock()
			// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
			c.Invalidate()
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
		if collapsed {
			return
		}
		ui.Column().Key("diff-file-body-" + path).Style(ui.Style{Width: style.Fill}).Transition(motionCollapse()).Children(func() {
			if file.IsDeferred || diffFileLineCount(file) > diffLargeFileLineThreshold && !expanded {
				Button(ButtonOpts{Key: "diff-expand-" + path, Text: locale.T("gitDiffExpand"), Variant: ButtonSecondary, OnClick: func() {
					if file.IsDeferred {
						expandDeferredDiffFile(s, dp, path, file)
					} else {
						diffPanelMu.Lock()
						if dp.expandedLarge == nil {
							dp.expandedLarge = map[string]bool{}
						}
						dp.expandedLarge[path] = true
						diffPanelMu.Unlock()
						c.Invalidate()
					}
				}})
				return
			}
			renderLegacyPatch(dp, path, file)
		})
	})
}

// 直接索引解析器已有的 hunk 和行，不复制或摊平整批项目代码。
func renderLegacyPatch(dp *diffPanelState, path string, file git.FileDiff) {
	if file.Binary {
		renderDiffStatusState("legacy-binary-"+path, IconFile(), locale.T("gitBinaryFile"), "", nil)
		return
	}
	if dp.patchLists == nil {
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		dp.patchLists = map[string]*ui.ListState{}
	}
	list := dp.patchLists[path]
	if list == nil {
		list = &ui.ListState{}
		dp.patchLists[path] = list
		dp.patchOrder = append(dp.patchOrder, path)
		for len(dp.patchOrder) > reviewDiffCacheLimit {
			delete(dp.patchLists, dp.patchOrder[0])
			dp.patchOrder = dp.patchOrder[1:]
		}
	}
	total := diffFileLineCount(file) + len(file.Hunks)
	ui.List(list, total, func(index int) {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, hunk := range file.Hunks {
			if index == 0 {
				ui.Text(hunk.Header).Style(ui.Style{Font: "monospace", FontSize: codeFontSize(), MaxLines: 1})
				return
			}
			index--
			if index < len(hunk.Lines) {
				renderPatchLine(hunk.Lines[index])
				return
			}
			index -= len(hunk.Lines)
		}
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
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for hi, hunk := range file.Hunks {
		if shown >= toolDiffMaxLines {
			break
		}
		ui.Text(hunk.Header).Key(fmt.Sprintf("%s-hunk-%d", key, hi)).Style(ui.Style{Font: "monospace", FontSize: codeFontSize(), MaxLines: 1, TextColor: ThemeSecondaryText()})
		for li, line := range hunk.Lines {
			if shown >= toolDiffMaxLines {
				break
			}
			shown++
			// TODO(mygo 1.0): renderPatchLine no longer takes a context: give the key to the element it makes with .Key
			renderPatchLine(line)
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if remaining := diffFileLineCount(file) - shown; remaining > 0 {
		ui.Text(locale.T("gitDiffLinesTruncated", "count", remaining)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning()})
	}
}
