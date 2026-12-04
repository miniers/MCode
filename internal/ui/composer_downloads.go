package mcodeui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// downloadEntry 表示 ~/Downloads 目录中的单个文件条目。
type downloadEntry struct {
	Path    string
	Name    string
	Size    int64
	ModTime time.Time
	IsDir   bool
}

// incompleteDownloadSuffixes 定义未完成下载的临时文件后缀（浏览器/下载器写入过程中）。
var incompleteDownloadSuffixes = []string{".crdownload", ".download", ".part"}

// isIncompleteDownload 判断文件名是否为未完成下载的临时文件。
func isIncompleteDownload(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range incompleteDownloadSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// recentDownloads 读取 dir 目录项，跳过以 '.' 开头的隐藏文件、目录以及未完成下载的临时文件，
// 按修改时间降序排序，最多返回 limit 项。
func recentDownloads(dir string, limit int) ([]downloadEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var results []downloadEntry
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.IsDir() || isIncompleteDownload(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		results = append(results, downloadEntry{
			Path:    filepath.Join(dir, name),
			Name:    name,
			Size:    info.Size(),
			ModTime: info.ModTime(),
			IsDir:   false,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].ModTime.After(results[j].ModTime)
	})

	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// downloadsDir 返回当前用户 ~/Downloads 目录路径。
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Downloads")
}

const downloadsCacheTTL = 5 * time.Second

var downloadsScanFn = func(dir string) ([]downloadEntry, error) {
	return recentDownloads(dir, 15)
}

type downloadsCacheEntry struct {
	dir      string
	items    []downloadEntry
	err      error
	lastScan time.Time
	scanning bool
}

var (
	downloadsCacheMu  sync.Mutex
	downloadsCache    = make(map[string]downloadsCacheEntry)
	downloadsCacheGen uint64
)

func clearDownloadsCache() {
	downloadsCacheMu.Lock()
	defer downloadsCacheMu.Unlock()
	downloadsCache = make(map[string]downloadsCacheEntry)
	downloadsCacheGen++
}

// getCachedDownloads 只读当前内存缓存的最近下载文件列表；缓存为空或超过 5 秒 TTL 时
// 仅派发一次后台 goroutine 扫描磁盘并在完成后调用 s.invalidate()，不在渲染路径同步调 os.ReadDir。
func getCachedDownloads(s *chatState) ([]downloadEntry, error) {
	dir := downloadsDir()
	now := time.Now()

	downloadsCacheMu.Lock()
	entry, ok := downloadsCache[dir]
	fresh := ok && entry.dir == dir && !entry.lastScan.IsZero() && now.Sub(entry.lastScan) < downloadsCacheTTL
	var items []downloadEntry
	var err error
	if ok && entry.dir == dir && !entry.lastScan.IsZero() {
		items = append([]downloadEntry(nil), entry.items...)
		err = entry.err
	}
	if !fresh && !entry.scanning {
		entry.dir = dir
		entry.scanning = true
		downloadsCache[dir] = entry
		gen := downloadsCacheGen
		scanFn := downloadsScanFn
		go func() {
			scanned, scanErr := scanFn(dir)
			downloadsCacheMu.Lock()
			if downloadsCacheGen == gen {
				cur := downloadsCache[dir]
				cur.dir = dir
				cur.items = scanned
				cur.err = scanErr
				cur.lastScan = time.Now()
				cur.scanning = false
				downloadsCache[dir] = cur
			}
			downloadsCacheMu.Unlock()
			if s != nil {
				s.invalidate()
			}
		}()
	}
	downloadsCacheMu.Unlock()
	return items, err
}

var pickFilesDialog func() ([]string, bool, error) = defaultPickFiles

func defaultPickFiles() ([]string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    locale.T("cmpDownloadsSelectFile"),
		Multiple: true,
	})
	if err != nil {
		return nil, false, err
	}
	if len(paths) == 0 {
		return nil, false, nil
	}
	return paths, true, nil
}

// promptChooseFiles 唤起系统原生文件选择对话框并在选取后作为附件添加。
func promptChooseFiles(s *chatState) {
	if s == nil {
		return
	}
	picker := pickFilesDialog
	if picker == nil {
		picker = defaultPickFiles
	}
	go func() {
		var (
			paths []string
			ok    bool
			err   error
		)
		paths, ok, err = picker()
		if err != nil {
			s.setToast(locale.T("cmpDownloadsSelectFailed", "err", err.Error()))
			return
		}
		if !ok || len(paths) == 0 {
			return
		}
		s.addAttachmentFiles(paths)
	}()
}

// composerDownloadsScrollMaxHeight 限制浮层内「最近下载」列表的最大滚动高度。
const composerDownloadsScrollMaxHeight float32 = 240

// renderDownloadsPanel 渲染可折叠的“最近下载”分组（默认展开，点击标题切换折叠状态）。
func renderDownloadsPanel(s *chatState, onDone func()) {
	panel := ui.Column().Key("composer-downloads-panel").
		Style(ui.Style{Width: style.Fill, Gap: Space1})

	var expanded bool
	var toggleExpanded func()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s != nil {
		expanded = downloadsExpandedFor(s)
		toggleExpanded = func() {
			toggleDownloadsExpanded(s)
			s.invalidate()
		}
	} else {
		// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
		localExpanded := ui.Local(panel, "composer-downloads-expanded", func() bool { return true })
		expanded = *localExpanded
		toggleExpanded = func() {
			*localExpanded = !*localExpanded
		}
	}

	panel.Children(func() {
		// 可折叠分组标题栏：带箭头，点击展开/收起列表。
		hdrBtn := ui.ButtonBase().Key("composer-downloads-header-btn").
			Label(locale.T("cmpDownloadsRecent")).
			Expanded(expanded).
			Style(ui.Style{Width: style.Fill, Height: style.Px(
				ControlSM), Radius: RadiusXS, Padding: style.Pad(

				0, Space2), Align: style.Center, Justify: style.SpaceBetween, Background: style.Transparent}).
			OnClick(toggleExpanded)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		composerHoverBg(hdrBtn, hdrBtn.Hovered())
		focusRing(hdrBtn)
		hdrBtn.Children(func() {
			ui.Text(locale.T("cmpDownloadsRecent")).
				Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(
					weightFor(500)), TextColor: ThemeSecondaryText()})

			chevron := ui.Icon(IconChevronDown()).Key("composer-downloads-chevron").
				Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText(), NoShrink: true})
			targetAngle := float32(0)
			if !expanded {
				targetAngle = -90
			}
			if reduceMotion() {
				// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
				chevron.Jump("composer-downloads-chevron", targetAngle)
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				chevron.Rotate(targetAngle)
			} else {
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
				chevron.Rotate(chevron.AnimateTo("composer-downloads-chevron", targetAngle, ui.Animation{
					Duration: animateDuration(motionUnfold),
					Ease:     motionEaseStandard,
				}))
			}
		})

		motionUnfoldBody("composer-downloads-body", expanded, func() {
			items, err := getCachedDownloads(s)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if err != nil {
				ui.Text(locale.T("cmpDownloadsReadFailed", "err", err.Error())).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: style.Pad(

						Space2, Space2, Space2, Space2)})
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(items) == 0 {
				ui.Text(locale.T("cmpDownloadsEmpty")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: style.Pad(

						Space2, Space2, Space2, Space2)})
				return
			}

			ui.ScrollView().Key("composer-downloads-scroll").
				Label("composer-downloads-scroll").
				Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(
					composerDownloadsScrollMaxHeight)}).
				Children(func() {
					ui.Column().Key("composer-downloads-list").
						Style(ui.Style{Width: style.Fill, Gap: Space0}).
						Children(func() {
							// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							for i, entry := range items {
								idx := i
								item := entry
								rowKey := fmt.Sprintf("composer-download-row-%d", idx)

								rowBtn := ui.ButtonBase().Key(rowKey).
									Style(ui.Style{Width: style.Fill, Height: style.Px(
										RowHeight), Radius: RadiusSM, Padding: style.Pad(

										0, Space3), Background: style.Transparent}).
									OnClick(func() {
										if s != nil {
											s.addAttachmentFiles([]string{item.Path})
										}
										if onDone != nil {
											onDone()
										}
									})

								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								if rowBtn.Hovered() {
									composerHoverBg(rowBtn, true)
								}

								rowBtn.Children(func() {
									ui.Row().Key(rowKey + "-content").
										Style(ui.Style{Width: style.Fill, Height: style.Px(
											RowHeight), Align: style.Center, Gap: Space2}).
										Children(func() {
											ui.Icon(IconFile()).
												Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText(), NoShrink: true})

											ui.Text(item.Name).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(

													0)}).TruncateMiddle()

											ui.Text(formatFileSize(item.Size)).
												Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), NoShrink: true})
										})
								})
							}
						})
				})
		})
	})
}
