package mcodeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// fileManagerMetaBarRenderHook 在挂载元信息细行时供测试统计重建次数，正式运行始终为 nil。
var fileManagerMetaBarRenderHook func()

type fileManagerMetaView struct {
	visible bool
	text    string
	hasGit  bool
	git     GitChangedFile
}

type fileManagerMetaGitKey struct {
	hasGit  bool
	hasText bool
	git     GitChangedFile
}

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
// 正在加载、加载出错或没有任何可显示项时不渲染；大小、时间等文本原地更新，不重建整行。
func renderFileManagerMetaBar(s *chatState, tab fileManagerTabSnapshot, keyPrefix string, readSnap func() fileManagerPanelSnapshot) {
	var treeRevSig *ui.Signal[uint64]
	if st := getFileManagerState(s); st != nil {
		fileManagerMu.Lock()
		treeRevSig = ensureFileTreeLocked(st).treeRev
		fileManagerMu.Unlock()
	}
	metaMemo := ui.NewMemo(func() fileManagerMetaView {
		if treeRevSig != nil {
			treeRevSig.Get()
		}
		cur := tab
		if readSnap != nil {
			if latest, ok := readSnap().tabByPath(tab.path); ok {
				cur = latest
			}
		}
		if cur.fileLoading || cur.fileErr != "" {
			return fileManagerMetaView{}
		}
		segments := fileManagerMetaSegments(cur)
		if len(segments) == 0 && !cur.hasGit {
			return fileManagerMetaView{}
		}
		return fileManagerMetaView{
			visible: true,
			text:    strings.Join(segments, " · "),
			hasGit:  cur.hasGit,
			git:     cur.git,
		}
	})

	ui.Show(func() bool { return metaMemo.Get().visible }, func() {
		if fileManagerMetaBarRenderHook != nil {
			fileManagerMetaBarRenderHook()
		}
		ui.Row().Key(keyPrefix+"meta-bar").
			Style(style.Width(style.Fill), style.Height(RowHeightCompact), style.Padding(0, Space3), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Gap(Space2), style.Overflow(style.Clip), style.NoShrink(true), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				ui.Show(func() bool { return metaMemo.Get().text != "" }, func() {
					ui.Text(func() string { return metaMemo.Get().text }).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				})
				ui.DynamicOn(func() fileManagerMetaGitKey {
					m := metaMemo.Get()
					return fileManagerMetaGitKey{
						hasGit:  m.hasGit,
						hasText: m.text != "",
						git:     m.git,
					}
				}, func(gk fileManagerMetaGitKey) {
					if !gk.hasGit {
						return
					}
					if gk.hasText {
						ui.Text("·").
							Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.NoShrink(true))
					}
					renderFileTreeGitTag(keyPrefix+"meta-git-"+tab.path, gk.git)
				})
			})
	})
}
