package mcodeui

import (
	"fmt"
	"hash/maphash"
	"math"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/git"
	"mcode/internal/locale"
)

const (
	changeReviewSplitMinWidth     float32 = 520
	changeReviewDefaultMaxExpand          = 3
	changeReviewFitMaxLines               = 300
	changeReviewMaxViewportHeight float32 = 420
)

var changeReviewHashSeed = maphash.MakeSeed()

// changeReviewState 维护统一变更审查组件的视图与展开/已查看/DiffView 缓存状态。
// 所有字段受 mu 保护，可在渲染帧间安全复用 *editor.DiffState。
type changeReviewState struct {
	mu                sync.Mutex
	revision          uint64
	uiSignal          *ui.Signal[uint64]
	uiContext         *ui.Context
	scopeKey          string
	split             bool
	width             float32
	collapsed         map[string]bool
	viewed            map[string]bool
	diffKey           string
	views             map[string]*editor.DiffState
	expandedDeferred  map[string]git.FileDiff
	expandingDeferred map[string]bool
}

func (st *changeReviewState) bind(c *ui.Context) {
	if st == nil {
		return
	}
	st.mu.Lock()
	if st.uiSignal == nil {
		st.uiSignal = ui.NewSignal(st.revision)
	}
	st.uiContext = c
	st.mu.Unlock()
}

func (st *changeReviewState) publish() {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.revision++
	revision, sig, c := st.revision, st.uiSignal, st.uiContext
	st.mu.Unlock()
	if sig == nil || c == nil {
		return
	}
	c.Post(func() { sig.Set(revision) })
}

func newChangeReviewState() *changeReviewState {
	return &changeReviewState{
		collapsed: make(map[string]bool),
		viewed:    make(map[string]bool),
		views:     make(map[string]*editor.DiffState),
	}
}

// reset 在切换 Bee / 切换 Task / 重载审查数据时重置逐文件状态与 DiffView 缓存。
func (st *changeReviewState) reset() {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.resetLocked()
	st.mu.Unlock()
}

func (st *changeReviewState) resetLocked() {
	st.scopeKey = ""
	st.collapsed = make(map[string]bool)
	st.viewed = make(map[string]bool)
	st.diffKey = ""
	st.views = make(map[string]*editor.DiffState)
	st.expandedDeferred = nil
	st.expandingDeferred = nil
}

func changeReviewFilesFingerprint(files []git.FileDiff) string {
	if len(files) == 0 {
		return ""
	}
	var h maphash.Hash
	h.SetSeed(changeReviewHashSeed)
	var buf [32]byte
	writeInt := func(v int) {
		b := strconv.AppendInt(buf[:0], int64(v), 10)
		h.Write(b)
		h.WriteByte('|')
	}
	writeInt(len(files))
	for _, f := range files {
		h.WriteString(f.Status)
		h.WriteByte(0)
		h.WriteString(f.OldPath)
		h.WriteByte(0)
		h.WriteString(f.NewPath)
		h.WriteByte(0)
		if f.Binary {
			h.WriteByte('B')
		}
		if f.IsDeferred {
			h.WriteByte('D')
		}
		writeInt(f.Additions)
		writeInt(f.Deletions)
		writeInt(len(f.Hunks))
		for _, hk := range f.Hunks {
			writeInt(hk.OldStart)
			writeInt(hk.OldLines)
			writeInt(hk.NewStart)
			writeInt(hk.NewLines)
			h.WriteString(hk.Header)
			h.WriteByte(0)
			writeInt(len(hk.Lines))
			if len(hk.Lines) > 0 {
				h.WriteByte(hk.Lines[0].Kind)
				h.WriteString(hk.Lines[0].Text)
				h.WriteByte(0)
				last := hk.Lines[len(hk.Lines)-1]
				h.WriteByte(last.Kind)
				h.WriteString(last.Text)
				h.WriteByte(0)
			}
		}
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

func (st *changeReviewState) syncFilesLocked(files []git.FileDiff, maxExpandedDefault int) {
	fp := changeReviewFilesFingerprint(files)
	if st.diffKey == fp {
		if st.collapsed == nil {
			st.collapsed = make(map[string]bool)
		}
		if st.viewed == nil {
			st.viewed = make(map[string]bool)
		}
		if st.views == nil {
			st.views = make(map[string]*editor.DiffState)
		}
		return
	}
	st.diffKey = fp
	st.views = make(map[string]*editor.DiffState)
	st.collapsed = make(map[string]bool, len(files))
	st.viewed = make(map[string]bool, len(files))
	st.expandedDeferred = nil
	st.expandingDeferred = nil
	if maxExpandedDefault <= 0 {
		maxExpandedDefault = changeReviewDefaultMaxExpand
	}
	expandAll := len(files) <= maxExpandedDefault
	for i, f := range files {
		path := diffRowFilePath(f)
		st.collapsed[path] = !expandAll && i > 0
	}
}

func (st *changeReviewState) viewForLocked(path string, file git.FileDiff) *editor.DiffState {
	if file.Binary || file.IsDeferred || len(file.Hunks) == 0 {
		return nil
	}
	if st.views == nil {
		st.views = make(map[string]*editor.DiffState)
	}
	if existing, ok := st.views[path]; ok && existing != nil {
		return existing
	}
	view := &editor.DiffState{
		Layout:     editor.DiffUnified,
		Inline:     editor.DiffInlineWordAlt,
		Indicators: editor.DiffClassic,
		Font:       editor.Font{Size: codeFontSize()},
	}
	view.SetPatch(gitFilePatch(file))
	lang := editor.LanguageFor(path)
	if view.Old != nil {
		view.Old.SetLanguage(lang)
	}
	if view.New != nil {
		view.New.SetLanguage(lang)
	}
	st.views[path] = view
	return view
}

func changeReviewFileStats(f git.FileDiff) (adds, dels int) {
	if f.Additions > 0 || f.Deletions > 0 || f.IsDeferred {
		return f.Additions, f.Deletions
	}
	stats := toolDiffFileStatsFor(f)
	return stats.adds, stats.dels
}

func changeReviewTotalStats(files []git.FileDiff) (adds, dels int) {
	for _, f := range files {
		if f.Binary {
			continue
		}
		a, d := changeReviewFileStats(f)
		adds += a
		dels += d
	}
	return adds, dels
}

func changeReviewStatusBadge(status string) (string, s.Color) {
	switch status {
	case "added", "A":
		return locale.T("gitStatusAdded"), ThemeSuccess()
	case "deleted", "D":
		return locale.T("gitStatusDeleted"), ThemeDanger()
	case "renamed", "R":
		return locale.T("gitStatusRenamed"), ThemeAccent()
	case "copied", "C":
		return locale.T("gitStatusCopied"), ThemeAccent()
	case "modified", "M":
		return locale.T("gitStatusModified"), ThemeWarning()
	default:
		return "", ThemeSecondaryText()
	}
}

type changeReviewDiffOpts struct {
	Files              []git.FileDiff
	Loading            bool
	LoadingText        string
	Err                string
	ErrPrefix          string
	Truncated          bool
	EmptyText          string
	OnRetry            func()
	RetryKey           string
	RetryLabel         string
	MaxExpandedDefault int
	ShowReadToggle     bool
	ScopeKey           string
	Invalidate         func()
}

func expandChangeReviewDeferredFile(st *changeReviewState, path string, file git.FileDiff, invalidate func()) {
	if st == nil || path == "" || !file.IsDeferred {
		return
	}
	st.mu.Lock()
	if _, ok := st.expandedDeferred[path]; ok {
		st.mu.Unlock()
		return
	}
	if st.expandingDeferred == nil {
		st.expandingDeferred = make(map[string]bool)
	}
	if st.expandingDeferred[path] {
		st.mu.Unlock()
		return
	}
	st.expandingDeferred[path] = true
	diffKey := st.diffKey
	st.mu.Unlock()

	if invalidate != nil {
		invalidate()
	}
	st.publish()

	go func() {
		expanded, err := git.ExpandDeferred(file)
		st.mu.Lock()
		if st.diffKey != diffKey {
			st.mu.Unlock()
			return
		}
		delete(st.expandingDeferred, path)
		if err == nil {
			if st.expandedDeferred == nil {
				st.expandedDeferred = make(map[string]git.FileDiff)
			}
			st.expandedDeferred[path] = expanded
		}
		st.mu.Unlock()
		if invalidate != nil {
			invalidate()
		}
		st.publish()
	}()
}

// renderChangeReviewDiff 渲染共享的现代 DiffView 变更审查列表，支持加载、错误重试、空态、
// 截断横幅、统一/并排切换、全展开/全收起与单文件「已查看」计数。
func renderChangeReviewDiff(keyPrefix string, st *changeReviewState, opts changeReviewDiffOpts) {
	c := ui.Current()
	if st == nil {
		st = newChangeReviewState()
	}
	st.bind(c)
	triggerInvalidate := func() {
		st.publish()
		if opts.Invalidate != nil {
			opts.Invalidate()
		}
	}

	if opts.Loading {
		loadingText := opts.LoadingText
		if loadingText == "" {
			loadingText = locale.T("gitLoadingChanges")
		}
		ui.Row().Key(keyPrefix + "-loading-row").Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space3, 0)}).Children(func() {
			LoadingIndicator(keyPrefix+"-loading", loadingText, IconSM)
		})
		return
	}

	if opts.Err != "" {
		errText := opts.ErrPrefix + opts.Err
		ui.Row().Key(keyPrefix + "-err").
			Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Wrap: true, Gap: Space3, Align: s.Center, Padding: s.Pad(Space3, Space3), Radius: RadiusSM, Background: ThemeDanger().Alpha(0.12)}).
			Children(func() {
				ui.Text(errText).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: s.Px(0)})
				if opts.OnRetry != nil {
					retryKey := opts.RetryKey
					if retryKey == "" {
						retryKey = keyPrefix + "-retry"
					}
					retryLabel := opts.RetryLabel
					if retryLabel == "" {
						retryLabel = locale.T("commonRetry")
					}
					Button(ButtonOpts{
						Key:     retryKey,
						Text:    locale.T("commonRetry"),
						Label:   retryLabel,
						Variant: ButtonSecondary,
						Size:    ControlSM,
						OnClick: opts.OnRetry,
					})
				}
			})
		return
	}

	if len(opts.Files) == 0 {
		emptyText := opts.EmptyText
		if emptyText == "" {
			emptyText = locale.T("gitNoDiffChanges")
		}
		ui.Row().Key(keyPrefix + "-empty").
			Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space4, 0)}).
			Children(func() {
				ui.Text(emptyText).
					Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
			})
		return
	}

	root := ui.Column().Key(keyPrefix + "-root").Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Gap: Space2})
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		w := float32(math.Round(float64(r.W)))
		if w <= 0 {
			return
		}
		st.mu.Lock()
		oldW := st.width
		changed := oldW != w
		if changed {
			st.width = w
		}
		splitPref := st.split
		st.mu.Unlock()
		if changed && splitPref && ((oldW < changeReviewSplitMinWidth) != (w < changeReviewSplitMinWidth)) {
			c.Post(st.publish)
		}
	})

	root.Children(func() {
		ui.Dynamic(func() {
			st.uiSignal.Get()
			st.mu.Lock()
			if opts.ScopeKey != "" && st.scopeKey != "" && st.scopeKey != opts.ScopeKey {
				st.resetLocked()
			}
			if opts.ScopeKey != "" {
				st.scopeKey = opts.ScopeKey
			}
			st.syncFilesLocked(opts.Files, opts.MaxExpandedDefault)
			split := st.split
			cachedWidth := st.width
			collapsed := make([]bool, len(opts.Files))
			viewed := make([]bool, len(opts.Files))
			resolved := make([]git.FileDiff, len(opts.Files))
			expanding := make([]bool, len(opts.Files))
			viewedCount := 0
			allExpanded := true
			allCollapsed := true
			for i, f := range opts.Files {
				path := diffRowFilePath(f)
				if exp, ok := st.expandedDeferred[path]; ok {
					resolved[i] = exp
				} else {
					resolved[i] = f
				}
				expanding[i] = st.expandingDeferred[path]
				collapsed[i] = st.collapsed[path]
				if collapsed[i] {
					allExpanded = false
				} else {
					allCollapsed = false
				}
				viewed[i] = st.viewed[path]
				if viewed[i] {
					viewedCount++
				}
			}
			st.mu.Unlock()

			availWidth := cachedWidth
			if availWidth <= 0 {
				availWidth = root.Bounds().W
			}
			if availWidth <= 0 {
				availWidth = c.Size().Peek().Width
			}
			useSplit := split && availWidth >= changeReviewSplitMinWidth
			totalAdds, totalDels := changeReviewTotalStats(resolved)

			if opts.Truncated {
				ui.Row().Key(keyPrefix + "-truncated").
					Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Gap: Space2, Align: s.Center, Padding: s.Pad(Space2, Space3), Radius: RadiusSM, Background: ThemeWarning().Alpha(0.12)}).
					Children(func() {
						ui.Icon(IconOctagonAlert()).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeWarning(), NoShrink: true})
						ui.Text(locale.T("gitDiffTruncated")).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeWarning(), MinWidth: s.Px(0)})
					})
			}

			// 紧凑共享工具条
			ui.Row().Key(keyPrefix + "-toolbar").
				Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Wrap: true, Align: s.Center, Gap: Space2, Padding: s.Pad(Space1, 0)}).
				Children(func() {
					ui.Text(locale.T("gitFilesCount", "count", len(opts.Files))).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1, NoShrink: true})
					if totalAdds > 0 {
						ui.Textf("+%d", totalAdds).
							Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeSuccess(), MaxLines: 1, NoShrink: true})
					}
					if totalDels > 0 {
						ui.Textf("-%d", totalDels).
							Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeDanger(), MaxLines: 1, NoShrink: true})
					}
					if opts.ShowReadToggle {
						ui.Text(locale.T("gitViewedCount", "viewed", viewedCount, "total", len(opts.Files))).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
					}

					ui.Spacer()

					unifiedVariant, splitVariant := ButtonSecondary, ButtonGhost
					if split {
						unifiedVariant, splitVariant = ButtonGhost, ButtonSecondary
					}
					Button(ButtonOpts{
						Key:     keyPrefix + "-mode-unified",
						Text:    locale.T("gitDiffUnified"),
						Label:   locale.T("gitDiffUnified"),
						Tooltip: locale.T("gitDiffUnifiedTooltip"),
						Variant: unifiedVariant,
						Size:    ControlXS,
						OnClick: func() {
							st.mu.Lock()
							st.split = false
							st.mu.Unlock()
							triggerInvalidate()
						},
					})
					splitTooltip := locale.T("gitDiffSplitTooltip")
					if availWidth < changeReviewSplitMinWidth {
						splitTooltip = locale.T("gitDiffSplitNarrowTooltip")
					}
					Button(ButtonOpts{
						Key:     keyPrefix + "-mode-split",
						Text:    locale.T("gitDiffSplit"),
						Label:   locale.T("gitDiffSplit"),
						Tooltip: splitTooltip,
						Variant: splitVariant,
						Size:    ControlXS,
						OnClick: func() {
							st.mu.Lock()
							st.split = true
							st.mu.Unlock()
							triggerInvalidate()
						},
					})

					Button(ButtonOpts{
						Key:      keyPrefix + "-expand-all",
						Text:     locale.T("gitExpandAll"),
						Label:    locale.T("gitExpandAll"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: func() bool { return allExpanded },
						OnClick: func() {
							st.mu.Lock()
							if st.collapsed == nil {
								st.collapsed = make(map[string]bool)
							}
							for _, f := range opts.Files {
								st.collapsed[diffRowFilePath(f)] = false
							}
							st.mu.Unlock()
							triggerInvalidate()
						},
					})
					Button(ButtonOpts{
						Key:      keyPrefix + "-collapse-all",
						Text:     locale.T("gitCollapseAll"),
						Label:    locale.T("gitCollapseAll"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: func() bool { return allCollapsed },
						OnClick: func() {
							st.mu.Lock()
							if st.collapsed == nil {
								st.collapsed = make(map[string]bool)
							}
							for _, f := range opts.Files {
								st.collapsed[diffRowFilePath(f)] = true
							}
							st.mu.Unlock()
							triggerInvalidate()
						},
					})
				})

			// 逐文件现代 DiffView 卡片
			for i, file := range resolved {
				i := i
				file := file
				path := diffRowFilePath(file)
				isOpen := !collapsed[i]
				isRead := viewed[i]
				isExpanding := expanding[i]
				adds, dels := changeReviewFileStats(file)
				cardKey := fmt.Sprintf("%s-card-%d-%s", keyPrefix, i, path)

				ui.Column().Key(cardKey).
					Style(ui.Style{Width: s.Fill, MinWidth: s.Px(0), Radius: RadiusMD, Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Overflow: s.Clip}).
					Children(func() {
						hoveredSig := ui.NewSignal(false)
						headStyle := ui.Style{
							Width:    s.Fill,
							MinWidth: s.Px(0),
							Height:   s.Px(reviewCardHeadHeight),
							Padding:  s.Pad(0, Space2, 0, Space2),
							Gap:      Space2,
							Align:    s.Center,
							Hover:    &ui.Style{Background: ThemeSurface().Mix(ThemePrimaryText(), 0.04)},
						}
						if isOpen {
							headStyle.Borders = s.Pad(0, 0, Hairline, 0)
							headStyle.BorderColor = ThemeBorder()
						}
						head := ui.Row().Key(cardKey + "-head").
							Label(path).
							Tooltip(path).
							Style(headStyle).
							OnHover(hoveredSig.Set).
							Focusable()
						focusRing(head)
						head.OnClick(func() {
							st.mu.Lock()
							if st.collapsed == nil {
								st.collapsed = make(map[string]bool)
							}
							st.collapsed[path] = isOpen
							st.mu.Unlock()
							triggerInvalidate()
						})

						deg := float32(0)
						if isOpen {
							deg = 90
						}
						chevStyle := ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeTertiaryText(), NoShrink: true, Pose: s.Pose{Rotate: deg}}
						if !reduceMotion() {
							chevStyle.Transition = &ui.Transition{Animation: ui.Animation{Duration: animateDuration(motionFast), Ease: motionEaseStandard}, Pose: true}
						}

						head.Children(func() {
							ui.Icon(IconChevronRight()).Style(chevStyle)

							if statusText, statusColor := changeReviewStatusBadge(file.Status); statusText != "" {
								ui.Text(statusText).
									Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: statusColor, MaxLines: 1, NoShrink: true})
							}

							pathColor := ThemePrimaryText()
							if isRead {
								pathColor = ThemeTertiaryText()
							}
							ui.Text(path).
								Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeFootnote), TextColor: pathColor, MaxLines: 1, MinWidth: s.Px(0), Grow: 1, Ellipsis: "…"}).
								Tooltip(path)

							if adds > 0 {
								ui.Textf("+%d", adds).
									Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess(), MaxLines: 1, NoShrink: true})
							}
							if dels > 0 {
								ui.Textf("-%d", dels).
									Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), MaxLines: 1, NoShrink: true})
							}

							if opts.ShowReadToggle {
								renderReviewReadButton(path, func() bool { return isRead }, hoveredSig.Get, func() {
									st.mu.Lock()
									if st.viewed == nil {
										st.viewed = make(map[string]bool)
									}
									st.viewed[path] = !isRead
									st.mu.Unlock()
									triggerInvalidate()
								})
							}
						})

						motionUnfoldBody(cardKey+"-body", isOpen, func() {
							switch {
							case file.Binary:
								ui.Row().Key(cardKey + "-binary").Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space3, Space4)}).Children(func() {
									ui.Text(locale.T("gitBinaryFile")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
								})
							case file.IsDeferred:
								ui.Row().Key(cardKey + "-deferred").Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space3, Space4), Gap: Space2, Align: s.Center}).Children(func() {
									if isExpanding {
										LoadingIndicator(cardKey+"-expanding", locale.T("gitExpandingChanges"), IconSM)
										return
									}
									ui.Text(locale.T("gitLargeDiffDeferred")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Grow: 1, MinWidth: s.Px(0)})
									Button(ButtonOpts{
										Key:     cardKey + "-expand-btn",
										Text:    locale.T("gitDiffExpand"),
										Label:   locale.T("gitDiffExpand"),
										Variant: ButtonSecondary,
										Size:    ControlSM,
										OnClick: func() {
											expandChangeReviewDeferredFile(st, path, file, opts.Invalidate)
										},
									})
								})
							case len(file.Hunks) == 0:
								ui.Row().Key(cardKey + "-no-hunks").Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space3, Space4)}).Children(func() {
									ui.Text(locale.T("gitNoContentChanges")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
								})
							default:
								st.mu.Lock()
								view := st.viewForLocked(path, file)
								st.mu.Unlock()
								if view == nil {
									return
								}
								layout := editor.DiffUnified
								if useSplit {
									layout = editor.DiffSplit
								}
								changedLayout := view.Layout != layout
								view.Layout = layout
								view.Font.Size = codeFontSize()
								fit := diffFileLineCount(file) <= changeReviewFitMaxLines
								view.FitContent = fit
								diffStyle := ui.Style{Width: s.Fill}
								if !fit {
									diffStyle.Height = s.Px(changeReviewMaxViewportHeight)
								}
								editor.DiffView(view).Key(cardKey + "-diffview").Style(diffStyle)
								if changedLayout {
									view.Refresh()
								}
							}
						})
					})
			}
		})
	})
}

type changeReviewBannerOpts struct {
	SummaryRow    func()
	WarningNotice string
	MetaText      string
	ReasonText    string
	ConcernsTitle string
	Concerns      []string
	AcceptanceBee *SwarmBee
	ErrorLines    []string
	FooterAction  func()
}

// renderChangeReviewBanner 渲染结构化的审查摘要横幅：统计与状态行、警告/决定层/审查意见/疑点列表、
// 验收命令进度或结果摘要、以及错误与辅助操作入口。
func renderChangeReviewBanner(key string, opts changeReviewBannerOpts) {
	ui.Column().Key(key).
		Style(ui.Style{Width: s.Fill, MinWidth: s.Px(
			0), Padding: s.Pad(

			Space3, Space3), Radius: RadiusSM, Background: ThemeSurface(), BorderWidth: 1, BorderColor: ThemeBorder(), Gap: Space2}).
		Children(func() {
			if opts.SummaryRow != nil {
				opts.SummaryRow()
			}
			if opts.WarningNotice != "" {
				ui.Text(opts.WarningNotice).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: s.Px(

						0)})
			}
			if opts.MetaText != "" {
				ui.Text(opts.MetaText).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MinWidth: s.Px(

						0)})
			}
			if opts.ReasonText != "" {
				ui.Text(opts.ReasonText).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MinWidth: s.Px(

						0)})
			}
			if len(opts.Concerns) > 0 {
				if opts.ConcernsTitle != "" {
					ui.Text(opts.ConcernsTitle).
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				}
				for _, concern := range opts.Concerns {
					ui.Text("· " + concern).
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MinWidth: s.Px(

							0)})
				}
			}
			if opts.AcceptanceBee != nil && len(opts.AcceptanceBee.Acceptance) > 0 {
				if opts.AcceptanceBee.AcceptanceStep > 0 && opts.AcceptanceBee.AcceptanceStep <= len(opts.AcceptanceBee.Acceptance) {
					renderAcceptanceProgress(*opts.AcceptanceBee)
				} else {
					ui.Row().Key(key + "-acceptance-summary").
						Style(ui.Style{Width: s.Fill, MinWidth: s.Px(
							0), Gap: Space1, Align: s.Center}).
						Children(func() {
							ui.Icon(IconTerminal()).Style(ui.Style{Width: 11, Height: 11, TextColor: ThemeSecondaryText(), NoShrink: true})
							ui.Text(locale.T("gitAcceptanceCommands", "count", len(opts.AcceptanceBee.Acceptance), "commands", strings.Join(opts.AcceptanceBee.Acceptance, " · "))).
								Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MinWidth: s.Px(

									0)})
						})
				}
			}
			if opts.FooterAction != nil {
				opts.FooterAction()
			}
			for _, errLine := range opts.ErrorLines {
				if errLine == "" {
					continue
				}
				ui.Text(errLine).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: s.Px(

						0)})
			}
		})
}

type changeReviewApprovalAction struct {
	Key      any
	Text     string
	Label    string
	Variant  ButtonVariant
	Size     float32
	Disabled func() bool
	Loading  func() bool
	Tooltip  string
	OnClick  func()
}

type changeReviewApprovalBarOpts struct {
	ShowFeedback        bool
	FeedbackKey         string
	FeedbackLabel       string
	FeedbackPlaceholder string
	Feedback            *ui.Signal[string]
	ErrorText           string
	Busy                bool
	BusyKey             string
	BusyText            string
	PrimaryFirst        bool
	Primary             *changeReviewApprovalAction
	Secondary           *changeReviewApprovalAction
}

// renderChangeReviewApprovalBar 渲染统一的底部审批动作条：可选反馈输入框、错误行与主/次操作按钮。
func renderChangeReviewApprovalBar(key string, opts changeReviewApprovalBarOpts) {
	ui.Column().Key(key + "-approval-bar").
		Style(ui.Style{Width: s.Fill, MinWidth: s.Px(
			0), Gap: Space3}).
		Children(func() {
			if opts.ShowFeedback && opts.Feedback != nil {
				in := ui.TextInput(opts.Feedback)
				if opts.FeedbackPlaceholder != "" {
					in = in.Placeholder(opts.FeedbackPlaceholder)
				}
				el := in.Key(opts.FeedbackKey).Style(ui.Style{Width: s.Fill})
				if opts.FeedbackLabel != "" {
					el.Label(opts.FeedbackLabel)
				}
			}
			if opts.ErrorText != "" {
				ui.Text(opts.ErrorText).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MinWidth: s.Px(

						0)})
			}
			if opts.Busy {
				busyText := opts.BusyText
				if busyText == "" {
					busyText = locale.T("gitProcessing")
				}
				busyKey := opts.BusyKey
				if busyKey == "" {
					busyKey = key + "-approval-busy"
				}
				ui.Row().Key(key + "-busy-row").
					Style(ui.Style{Gap: Space1, Align: s.Center, NoShrink: true}).
					Children(func() {
						renderRunningGlyph(busyKey, 12, ThemeAccent())
						ui.Text(busyText).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					})
				return
			}
			if opts.Primary != nil || opts.Secondary != nil {
				renderAction := func(a *changeReviewApprovalAction) {
					if a == nil {
						return
					}
					cur := a
					Button(ButtonOpts{
						Key:      cur.Key,
						Text:     cur.Text,
						Label:    cur.Label,
						Variant:  cur.Variant,
						Size:     cur.Size,
						Disabled: cur.Disabled,
						Loading:  cur.Loading,
						Tooltip:  cur.Tooltip,
						OnClick:  cur.OnClick,
					})
				}
				ui.Row().Key(key + "-review-actions").
					Style(ui.Style{Gap: Space3, Align: s.Center, Wrap: true}).
					Children(func() {
						if opts.PrimaryFirst {
							renderAction(opts.Primary)
							renderAction(opts.Secondary)
						} else {
							renderAction(opts.Secondary)
							renderAction(opts.Primary)
						}
					})
			}
		})
}
