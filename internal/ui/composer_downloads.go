package mcodeui

import (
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
				s.publishComposerDownloads()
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
	s.bindUIContext(ui.Current())
	panel := ui.Column().Key("composer-downloads-panel").
		Style(style.Width(style.Fill), style.Gap(Space1))

	initExpanded := true
	if s != nil {
		initExpanded = downloadsExpandedFor(s)
	}
	expandedSig := ui.NewSignal(initExpanded)
	toggleExpanded := func() {
		if s != nil {
			toggleDownloadsExpanded(s)
			expandedSig.Set(downloadsExpandedFor(s))
			s.invalidate()
			return
		}
		expandedSig.Set(!expandedSig.Peek())
	}

	rotAnim := motionAnimateTo(func() float32 {
		if expandedSig.Get() {
			return 0
		}
		return -90
	}, motionUnfold, motionEaseStandard)

	panel.Children(func() {
		// 可折叠分组标题栏：带箭头，点击展开/收起列表。
		hdrBtn := ui.ButtonBase().Key("composer-downloads-header-btn").
			Label(locale.T("cmpDownloadsRecent")).
			Expanded(expandedSig.Get).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill),
					style.Height(ControlSM),
					style.Radius(RadiusXS),
					style.Padding(0, Space2),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween), composerHoverBgStyle(false, false),
				)
			})).
			OnClick(toggleExpanded)
		focusRing(hdrBtn)
		hdrBtn.Children(func() {
			ui.Text(locale.T("cmpDownloadsRecent")).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.FontSize(uiFont(TypeCaption)),
						style.FontWeight(style.Weight(weightFor(500))),
						style.TextColor(ThemeSecondaryText()),
					)
				}))

			ui.Icon(IconChevronDown()).Key("composer-downloads-chevron").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(IconSM),
						style.Height(IconSM),
						style.TextColor(ThemeSecondaryText()),
						style.NoShrink(true),
						style.Rotate(rotAnim.Get()),
					)
				}))
		})

		type downloadsSnap struct {
			items   []downloadEntry
			errText string
		}
		snapMemo := ui.NewMemoFunc(func() downloadsSnap {
			if s != nil {
				_ = s.composerDownloadsSignal().Get()
			}
			items, err := getCachedDownloads(s)
			errText := ""
			if err != nil {
				errText = locale.T("cmpDownloadsReadFailed", "err", err.Error())
			}
			return downloadsSnap{items: items, errText: errText}
		}, func(a, b downloadsSnap) bool {
			if a.errText != b.errText || len(a.items) != len(b.items) {
				return false
			}
			for i := range a.items {
				if a.items[i] != b.items[i] {
					return false
				}
			}
			return true
		})
		itemsMemo := ui.NewMemoFunc(func() []downloadEntry {
			return snapMemo.Get().items
		}, func(a, b []downloadEntry) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i] != b[i] {
					return false
				}
			}
			return true
		})

		list := func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				ui.Show(func() bool { return snapMemo.Get().errText != "" }, func() {
					ui.Text(func() string { return snapMemo.Get().errText }).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.FontSize(uiFont(TypeFootnote)),
								style.TextColor(ThemeDanger()),
								style.Padding(Space2, Space2, Space2, Space2),
							)
						}))
				})
				ui.Show(func() bool {
					st := snapMemo.Get()
					return st.errText == "" && len(st.items) == 0
				}, func() {
					ui.Text(locale.T("cmpDownloadsEmpty")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.FontSize(uiFont(TypeFootnote)),
								style.TextColor(ThemeSecondaryText()),
								style.Padding(Space2, Space2, Space2, Space2),
							)
						}))
				})
				ui.Show(func() bool {
					st := snapMemo.Get()
					return st.errText == "" && len(st.items) > 0
				}, func() {
					ui.ScrollView().Key("composer-downloads-scroll").
						Label("composer-downloads-scroll").
						Style(style.Width(style.Fill), style.MaxHeight(composerDownloadsScrollMaxHeight)).
						Children(func() {
							ui.Column().Key("composer-downloads-list").
								Style(style.Width(style.Fill), style.Gap(Space0)).
								Children(func() {
									ui.For(itemsMemo, func(entry downloadEntry) string { return entry.Path }, func(item downloadEntry) {
										rowKey := "composer-download-row-" + item.Path

										rowBtn := ui.ButtonBase().Key(rowKey).
											Style(style.Dynamic(func() style.Attr {
												return style.Of(
													style.Width(style.Fill),
													style.Height(RowHeight),
													style.Radius(RadiusSM),
													style.Padding(0, Space3), composerHoverBgStyle(false, false),
												)
											})).
											OnClick(func() {
												if s != nil {
													s.addAttachmentFiles([]string{item.Path})
												}
												if onDone != nil {
													onDone()
												}
											})

										rowBtn.Children(func() {
											ui.Row().Key(rowKey+"-content").
												Style(style.Width(style.Fill), style.Height(RowHeight), style.Align(style.Center), style.Gap(Space2)).
												Children(func() {
													ui.Icon(IconFile()).
														Style(style.Dynamic(func() style.Attr {
															return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()), style.NoShrink(true))
														}))

													ui.Text(item.Name).
														Style(style.Dynamic(func() style.Attr {
															return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
														})).TruncateMiddle()

													ui.Text(formatFileSize(item.Size)).
														Style(style.Dynamic(func() style.Attr {
															return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.NoShrink(true))
														}))
												})
										})
									})
								})
						})
				})
			})
		}
		ui.Show(expandedSig, func() {
			ui.Column().Key("composer-downloads-body").Style(style.Width(style.Fill), style.NoShrink(true), style.Dynamic(func() style.Attr {
				if reduceMotion() {
					return style.Attr{}
				}
				return motionUnfoldStyle
			})).Children(list)
		})
	})
}
