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
	ui.Row().Key(keyPrefix+"meta-bar").
		Style(s.Width(s.Fill), s.Height(RowHeightCompact), s.Padding(0, Space3), s.BorderColor(s.Palette.Border), s.Align(s.Center), s.Gap(Space2), s.Overflow(s.Clip), s.NoShrink(true), s.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			if len(segments) > 0 {
				ui.Text(strings.Join(segments, " · ")).
					Style(s.FontSize(uiFontBind(TypeCaption)), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0))
			}
			if tab.hasGit {
				if len(segments) > 0 {
					ui.Text("·").
						Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
				}
				renderFileTreeGitTag(keyPrefix+"meta-git-"+tab.path, tab.git)
			}
		})
}
