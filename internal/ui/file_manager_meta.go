package mcodeui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// fileManagerMetaSegments 把标签快照转换为元信息细行的文本分段列表。
// 正在加载或加载出错的标签返回 nil；缺失的项不生成分段。
func fileManagerMetaSegments(tab fileManagerTabSnapshot) []string {
	return fileManagerMetaSegmentsAt(tab, time.Now())
}

// fileManagerMetaSegmentsAt 以指定时刻作为相对时间基准，便于测试确定输出。
func fileManagerMetaSegmentsAt(tab fileManagerTabSnapshot, now time.Time) []string {
	if tab.fileLoading || tab.fileErr != "" {
		return nil
	}
	var segments []string
	if tab.totalSize > 0 || (tab.kind != "" && tab.totalSize >= 0) {
		segments = append(segments, formatFileSize(tab.totalSize))
	}
	if !tab.modTime.IsZero() {
		if rel := formatRelativeTimeAt(tab.modTime, now); rel != "" {
			segments = append(segments, rel)
		}
	}
	if tab.kind == "image" {
		if tab.imageBmp != nil {
			if w, h := tab.imageBmp.Size(); w > 0 && h > 0 {
				segments = append(segments, fmt.Sprintf("%d×%d", w, h))
			}
		}
	} else if !tab.hasMore && !tab.limitReached && tab.lineCount > 0 {
		segments = append(segments, locale.T("sideFileLinesCount", "count", tab.lineCount))
	}
	return segments
}

// renderFileManagerMetaBar 在文件预览正文上方渲染 24px 高的元信息细行。
// 正在加载、加载出错或没有任何可显示项时不渲染。
func renderFileManagerMetaBar(tab fileManagerTabSnapshot, keyPrefix string) {
	if tab.fileLoading || tab.fileErr != "" {
		return
	}
	segments := fileManagerMetaSegments(tab)
	if len(segments) == 0 && !tab.hasGit {
		return
	}
	ui.Row().Key(keyPrefix + "meta-bar").
		Style(ui.Style{Width: s.Fill, Height: s.Px(
			RowHeightCompact), Padding: s.Pad(

			0, Space3), Borders: s.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder(), Align: s.Center, Gap: Space2, Overflow: s.Clip, NoShrink: true}).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(segments) > 0 {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(strings.Join(segments, " · ")).
					Style(ui.Style{FontSize: uiFont(TypeCaption), FontFeatures: "tnum", TextColor: ThemeSecondaryText(), MaxLines: 1, MinWidth: s.Px(

						0)}).
					Shrink(1)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tab.hasGit {
				if len(segments) > 0 {
					ui.Text("·").
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
				}
				renderFileTreeGitTag(keyPrefix+"meta-git-"+tab.path, tab.git)
			}
		})
}
