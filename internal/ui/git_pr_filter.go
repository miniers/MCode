package mcodeui

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// gitPRFilter 描述 PR 列表的本地过滤条件。
type gitPRFilter struct {
	Query     string
	Author    string
	Label     string
	Base      string
	HideDraft bool
}

var gitPRViewOptions = []string{
	git.PRViewMine,
	git.PRViewReview,
	git.PRViewAll,
}

func gitPRViewOptionLabel(view string) string {
	switch view {
	case git.PRViewMine:
		return locale.T("gitPRViewMine")
	case git.PRViewReview:
		return locale.T("gitPRViewReview")
	default:
		return locale.T("gitPRViewAll")
	}
}

var gitPRStateOptions = []string{
	"open",
	"merged",
	"closed",
}

func gitPRStateOptionLabel(state string) string {
	switch state {
	case "merged":
		return locale.T("gitPRMerged")
	case "closed":
		return locale.T("gitPRClosed")
	default:
		return locale.T("gitPROpen")
	}
}

// gitPRNormalizedState 把空状态归一化为 "open"。
func gitPRNormalizedState(state string) string {
	s := strings.ToLower(strings.TrimSpace(state))
	if s == "" {
		return "open"
	}
	return s
}

// gitPRActiveFilterCount 统计当前生效的二级筛选数量：
// 状态非 open 算 1 项，作者、标签、目标分支非空与隐藏草稿各算 1 项。
func gitPRActiveFilterCount(prState, author, label, base string, hideDraft bool) int {
	count := 0
	if gitPRNormalizedState(prState) != "open" {
		count++
	}
	if strings.TrimSpace(author) != "" {
		count++
	}
	if strings.TrimSpace(label) != "" {
		count++
	}
	if strings.TrimSpace(base) != "" {
		count++
	}
	if hideDraft {
		count++
	}
	return count
}

// collectGitPRFilterOptions 从列表摘要提取去重并排序后的作者、标签与目标分支选项。
func collectGitPRFilterOptions(prs []git.PRSummary) (authors, labels, bases []string) {
	authorSet := make(map[string]struct{})
	labelSet := make(map[string]struct{})
	baseSet := make(map[string]struct{})
	for _, pr := range prs {
		if a := strings.TrimSpace(pr.Author); a != "" {
			authorSet[a] = struct{}{}
		}
		for _, l := range pr.Labels {
			if lt := strings.TrimSpace(l); lt != "" {
				labelSet[lt] = struct{}{}
			}
		}
		if b := strings.TrimSpace(pr.BaseBranch); b != "" {
			baseSet[b] = struct{}{}
		}
	}
	authors = sortedMapKeys(authorSet)
	labels = sortedMapKeys(labelSet)
	bases = sortedMapKeys(baseSet)
	return authors, labels, bases
}

func sortedMapKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// filterGitPRs 按搜索词与二级条件在本地过滤 PR 列表。
func filterGitPRs(prs []git.PRSummary, f gitPRFilter) []git.PRSummary {
	q := strings.ToLower(strings.TrimSpace(f.Query))
	author := strings.TrimSpace(f.Author)
	label := strings.TrimSpace(f.Label)
	base := strings.TrimSpace(f.Base)
	if q == "" && author == "" && label == "" && base == "" && !f.HideDraft {
		return prs
	}
	var out []git.PRSummary
	for _, pr := range prs {
		if author != "" && pr.Author != author {
			continue
		}
		if label != "" && !slices.Contains(pr.Labels, label) {
			continue
		}
		if base != "" && pr.BaseBranch != base {
			continue
		}
		if f.HideDraft && pr.IsDraft {
			continue
		}
		if q != "" && !gitPRMatchesQuery(pr, q) {
			continue
		}
		out = append(out, pr)
	}
	return out
}

func gitPRMatchesQuery(pr git.PRSummary, q string) bool {
	return strings.Contains(strings.ToLower(pr.Title), q) ||
		strings.Contains(fmt.Sprintf("#%d", pr.Number), q) ||
		strings.Contains(strings.ToLower(pr.Author), q) ||
		strings.Contains(strings.ToLower(pr.HeadBranch), q) ||
		strings.Contains(strings.ToLower(pr.BaseBranch), q)
}

func gitPRViewIndex(view string) int {
	for i, v := range gitPRViewOptions {
		if v == view {
			return i
		}
	}
	return -1
}

func gitPRStateIndex(state string) int {
	norm := gitPRNormalizedState(state)
	for i, v := range gitPRStateOptions {
		if v == norm {
			return i
		}
	}
	return 0
}

// clearGitPRSecondaryFilters 清空状态之外与包含状态在内的二级筛选；状态原本不是 open 时重拉列表。
func clearGitPRSecondaryFilters(s *chatState, st *gitPRDialogState) {
	if s == nil || st == nil {
		return
	}
	st.mu.Lock()
	needReload := gitPRNormalizedState(st.prState) != "open"
	st.prState = ""
	st.filterAuthor = ""
	st.filterLabel = ""
	st.filterBase = ""
	st.hideDraft = false
	st.mu.Unlock()
	if needReload {
		s.fetchGitPRList()
		return
	}
	invalidateGitPaneArea(s, "pr")
}

// clearGitPRAllFilters 清空搜索词与全部二级筛选；状态原本不是 open 时重拉列表。
func clearGitPRAllFilters(s *chatState) {
	if s == nil {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	needReload := gitPRNormalizedState(st.prState) != "open"
	st.query = ""
	st.prState = ""
	st.filterAuthor = ""
	st.filterLabel = ""
	st.filterBase = ""
	st.hideDraft = false
	st.mu.Unlock()
	if needReload {
		s.fetchGitPRList()
		return
	}
	invalidateGitPaneArea(s, "pr")
}

// renderGitPRListControls 渲染左列顶部的三段视图切换、搜索栏、筛选按钮与创建入口。
func renderGitPRListControls(s *chatState, st *gitPRDialogState, querySig *ui.Signal[string], filterOpenSig *ui.Signal[bool]) {
	bindGitPaneUIContext(s, ui.Current())
	if querySig == nil {
		querySig = ui.NewSignal("")
	}
	if filterOpenSig == nil {
		filterOpenSig = ui.NewSignal(false)
	}
	viewIdxSig := ui.NewSignal(-1)
	if s != nil && st != nil {
		ui.Watch(func() int {
			gitPaneAreaSignal(s, "pr").Get()
			st.mu.Lock()
			idx := gitPRViewIndex(st.view)
			st.mu.Unlock()
			return idx
		}, func(idx, _ int) {
			viewIdxSig.Set(idx)
		})
	}
	segments := make([]Segment, len(gitPRViewOptions))
	for i, v := range gitPRViewOptions {
		segments[i] = Segment{Label: gitPRViewOptionLabel(v), Disabled: s == nil}
	}
	SegmentedFill("modal-git-pr-view-seg", viewIdxSig, segments, func(next int) {
		if s == nil || st == nil || next < 0 || next >= len(gitPRViewOptions) {
			return
		}
		nextView := gitPRViewOptions[next]
		st.mu.Lock()
		changed := st.view != nextView
		st.view = nextView
		st.mu.Unlock()
		if changed {
			s.fetchGitPRList()
		}
	})

	activeCountFn := func() int {
		if s == nil || st == nil {
			return 0
		}
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		c := gitPRActiveFilterCount(st.prState, st.filterAuthor, st.filterLabel, st.filterBase, st.hideDraft)
		st.mu.Unlock()
		return c
	}
	threadIDFn := func() string {
		if st == nil {
			return ""
		}
		st.mu.Lock()
		tid := st.threadID
		st.mu.Unlock()
		return tid
	}

	ui.Row().Key("modal-git-pr-list-toolbar").
		Style(style.Width(style.Fill), style.Gap(Space1), style.Align(style.Center)).
		Children(func() {
			SearchField(TextFieldProps{
				Key:         "modal-git-pr-search",
				Value:       querySig,
				Placeholder: locale.T("commonSearch"),
				Label:       locale.T("commonSearch"),
				MinWidth:    64,
				Grow:        true,
				Clearable:   true,
				Disabled:    func() bool { return s == nil },
				OnChange: func(v string) {
					if s == nil || st == nil {
						return
					}
					st.mu.Lock()
					changed := st.query != v
					st.query = v
					st.mu.Unlock()
					if changed {
						invalidateGitPaneArea(s, "pr")
					}
				},
			})

			filterTrigger := renderGitPRFilterTrigger(s, st, filterOpenSig, activeCountFn)
			if s != nil && st != nil {
				appPopover(filterTrigger, filterOpenSig, func() {
					st.mu.Lock()
					st.filterOpen = false
					st.mu.Unlock()
					invalidateGitPaneArea(s, "pr")
				}, func() {
					renderGitPRFilterPopover(s, st)
				})
			}

			ui.Show(func() bool { return s != nil && st != nil && activeCountFn() > 0 }, func() {
				IconButton(IconButtonProps{
					Key:     "modal-git-pr-filter-clear",
					Icon:    IconX(),
					Label:   locale.T("gitPRClearFiltersAria"),
					Tooltip: locale.T("gitPRClearFilters"),
					Variant: ButtonGhost,
					Size:    ControlMD,
					OnClick: func() { clearGitPRSecondaryFilters(s, st) },
				})
			})

			repoURLMemo := ui.NewMemo(func() string {
				if s != nil {
					gitPaneAreaSignal(s, "pr").Get()
				}
				return gitPRRemoteURL(s, threadIDFn())
			})
			noRemoteMemo := ui.NewMemo(func() bool {
				return s != nil && repoURLMemo.Get() == ""
			})
			ui.DynamicOn(noRemoteMemo.Get, func(noRemote bool) {
				tip := ""
				if noRemote {
					tip = locale.T("gitNoRemoteURL")
				}
				IconButton(IconButtonProps{
					Key:      "modal-git-pr-list-create",
					Icon:     IconPlus(),
					Label:    locale.T("gitCreatePR"),
					Variant:  ButtonGhost,
					Size:     ControlMD,
					Disabled: func() bool { return s == nil || repoURLMemo.Get() == "" },
					Tooltip:  tip,
					OnClick: func() {
						if s == nil {
							return
						}
						s.closeGitPRDialog()
						openGitPRCreateDialog(s, threadIDFn())
					},
				})
			})
		})
}

func renderGitPRFilterTrigger(s *chatState, st *gitPRDialogState, filterOpenSig *ui.Signal[bool], activeCountFn func() int) ui.Element {
	disabled := s == nil || st == nil
	winActive := ui.Current().WindowActive()
	btn := ui.ButtonBase().Key("modal-git-pr-filter").
		Style(style.Dynamic(func() style.Attr {
			open := !disabled && filterOpenSig != nil && filterOpenSig.Get()
			activeCount := activeCountFn()
			colors := buttonColors{
				accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
				tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
				overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
			}
			win := winActive.Get()
			fg := ThemePrimaryText()
			border := ThemeBorder()
			bg := buttonBackground(ButtonSecondary, open, win, 0, 0, colors)
			hoverBg := buttonBackground(ButtonSecondary, open, win, 1, 0, colors)
			pressBg := buttonBackground(ButtonSecondary, open, win, 1, 1, colors)
			if activeCount > 0 {
				fg = ThemeAccent()
				border = ThemeAccent().Alpha(0.4)
				bg = inactiveAccentFor(win, ThemeAccentSubtle(), ThemeTertiaryText())
				hoverBg = bg.Mix(ThemeAccent().Alpha(0.14), 1)
				pressBg = bg.Mix(ThemeAccent().Alpha(0.20), 1)
			} else if disabled {
				fg = ThemeTertiaryText()
			}
			out := style.Of(
				style.Height(ControlMD), style.Radius(RadiusMD), style.Padding(0, Space2),
				style.Gap(Space1), style.NoShrink(true), style.TextColor(fg),
				style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
			)
			still := reduceMotion()
			if !still {
				out = style.Of(out, motionStyle(buttonMotionStyle))
				out = style.Of(out, style.Pose(style.Transform{Scale: 1}))
			}
			if !disabled {
				out = style.Of(out, style.Hover(style.Background(hoverBg)))
				if !still {
					out = style.Of(out, style.Pressed(style.Background(pressBg), style.Scale(buttonPressScale)))
				} else {
					out = style.Of(out, style.Pressed(style.Background(pressBg)))
				}
			}
			return out
		})).
		Label(locale.T("gitFilter")).
		Tooltip(locale.T("gitFilterPR")).
		Disabled(disabled)
	if !disabled {
		btn.OnClick(func() {
			next := togglePopoverOpen(filterOpenSig)
			st.mu.Lock()
			st.filterOpen = next
			st.mu.Unlock()
			invalidateGitPaneArea(s, "pr")
		})
	}
	focusRing(btn)
	btn.Children(func() {
		fg := func() style.Color {
			if activeCountFn() > 0 {
				return ThemeAccent()
			}
			if disabled {
				return ThemeTertiaryText()
			}
			return ThemePrimaryText()
		}
		ui.Icon(IconFilter()).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(fg()))
		}))
		ui.Text(locale.T("gitFilter")).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(fg()), style.SingleLine(true))
		}))
		ui.DynamicOn(activeCountFn, func(n int) {
			if n > 0 {
				Badge("modal-git-pr-filter-badge", strconv.Itoa(n), ToneAccent)
			}
		})
	})
	return btn
}

func renderGitPRFilterPopover(s *chatState, st *gitPRDialogState) {
	bindGitPaneUIContext(s, ui.Current())
	stateIdxSig := ui.NewSignal(0)
	hideDraftSig := ui.NewSignal(false)
	ui.Watch(func() uint64 {
		gitPaneAreaSignal(s, "pr").Get()
		return s.invalidateGen.Load()
	}, func(_, _ uint64) {
		st.mu.Lock()
		prState := st.prState
		hideDraft := st.hideDraft
		st.mu.Unlock()
		stateIdxSig.Set(gitPRStateIndex(prState))
		hideDraftSig.Set(hideDraft)
	})

	activeCountFn := func() int {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		n := gitPRActiveFilterCount(st.prState, st.filterAuthor, st.filterLabel, st.filterBase, st.hideDraft)
		st.mu.Unlock()
		return n
	}

	popoverCard(ui.Column().Key("modal-git-pr-filter-card")).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(264), style.MaxHeight(420), style.Padding(Space2), style.Gap(Space2))
		})).
		FocusGroup(ui.Vertical).
		Children(func() {
			ui.Row().Key("modal-git-pr-filter-head").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(style.Fill), style.Align(style.Center),
						style.Padding(0, Space1, Space1, Space1),
						style.BorderColor(ThemeHairline()),
						style.BorderWidth(0, 0, Hairline, 0),
					)
				})).
				Children(func() {
					ui.Text(locale.T("gitFilters")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
						}))
					ui.Spacer()
					Button(ButtonOpts{
						Key:      "modal-git-pr-filter-popover-clear",
						Text:     locale.T("gitPRClearFilters"),
						Label:    locale.T("gitClearFilterCriteria"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: func() bool { return activeCountFn() == 0 },
						OnClick:  func() { clearGitPRSecondaryFilters(s, st) },
					})
				})

			ui.ScrollView().Key("modal-git-pr-filter-scroll").
				Style(style.Width(style.Fill), style.MaxHeight(360)).
				Children(func() {
					ui.Column().Key("modal-git-pr-filter-body").
						Style(style.Width(style.Fill), style.Gap(Space2)).
						Children(func() {
							renderGitPRFilterSectionLabel(locale.T("gitStatus"))
							stateSegs := make([]Segment, len(gitPRStateOptions))
							for i, v := range gitPRStateOptions {
								stateSegs[i] = Segment{Label: gitPRStateOptionLabel(v)}
							}
							SegmentedFill("modal-git-pr-filter-state", stateIdxSig, stateSegs, func(next int) {
								if next < 0 || next >= len(gitPRStateOptions) {
									return
								}
								nextState := gitPRStateOptions[next]
								st.mu.Lock()
								changed := gitPRNormalizedState(st.prState) != nextState
								st.prState = nextState
								st.mu.Unlock()
								if changed {
									s.fetchGitPRList()
								}
							})

							renderGitPRFilterMenuSection(locale.T("gitAuthor"), "author", func() (string, []string) {
								gitPaneAreaSignal(s, "pr").Get()
								st.mu.Lock()
								cur := st.filterAuthor
								opts := append([]string(nil), st.authorOpts...)
								st.mu.Unlock()
								return cur, opts
							}, func(val string) {
								st.mu.Lock()
								st.filterAuthor = val
								st.mu.Unlock()
								invalidateGitPaneArea(s, "pr")
							})

							renderGitPRFilterMenuSection(locale.T("gitPRLabel"), "label", func() (string, []string) {
								gitPaneAreaSignal(s, "pr").Get()
								st.mu.Lock()
								cur := st.filterLabel
								opts := append([]string(nil), st.labelOpts...)
								st.mu.Unlock()
								return cur, opts
							}, func(val string) {
								st.mu.Lock()
								st.filterLabel = val
								st.mu.Unlock()
								invalidateGitPaneArea(s, "pr")
							})

							renderGitPRFilterMenuSection(locale.T("gitTargetBranch"), "base", func() (string, []string) {
								gitPaneAreaSignal(s, "pr").Get()
								st.mu.Lock()
								cur := st.filterBase
								opts := append([]string(nil), st.baseOpts...)
								st.mu.Unlock()
								return cur, opts
							}, func(val string) {
								st.mu.Lock()
								st.filterBase = val
								st.mu.Unlock()
								invalidateGitPaneArea(s, "pr")
							})

							ui.Row().Key("modal-git-pr-filter-draft-row").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(
										style.Width(style.Fill), style.Align(style.Center),
										style.Padding(Space1, Space2, 0, Space2),
										style.BorderColor(ThemeHairline()),
										style.BorderWidth(Hairline, 0, 0, 0),
									)
								})).
								Children(func() {
									ui.Text(locale.T("gitHideDrafts")).
										Style(style.Dynamic(func() style.Attr {
											return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
										}))
									Switch("modal-git-pr-filter-hide-draft", hideDraftSig, locale.T("gitToggleHideDrafts"), func(next bool) {
										st.mu.Lock()
										changed := st.hideDraft != next
										st.hideDraft = next
										st.mu.Unlock()
										if changed {
											invalidateGitPaneArea(s, "pr")
										}
									})
								})
						})
				})
		})
}

func renderGitPRFilterSectionLabel(title string) {
	ui.Text(title).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(ThemeTertiaryText()), style.Padding(0, Space1), style.SingleLine(true))
		}))
}

func renderGitPRFilterMenuSection(title, prefix string, readFn func() (string, []string), onSelect func(string)) {
	type filterOpt struct {
		val      string
		selected bool
	}
	allSelectedMemo := ui.NewMemo(func() bool {
		cur, _ := readFn()
		return cur == ""
	})
	optsMemo := ui.NewMemoFunc(func() []filterOpt {
		cur, opts := readFn()
		out := make([]filterOpt, len(opts))
		for i, opt := range opts {
			out[i] = filterOpt{val: opt, selected: cur == opt}
		}
		return out
	}, slices.Equal)

	ui.Column().Key("modal-git-pr-filter-sec-" + prefix).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Width(style.Fill),
				style.Padding(Space1, 0, 0, 0),
				style.BorderColor(ThemeHairline()),
				style.BorderWidth(Hairline, 0, 0, 0),
			)
		})).
		Children(func() {
			renderGitPRFilterSectionLabel(title)
			ui.DynamicOn(allSelectedMemo.Get, func(selected bool) {
				menuRow(menuRowProps{
					Key:         "modal-git-pr-filter-" + prefix + "-all",
					Label:       locale.T("gitPRFilterAllAria", "title", title),
					Title:       locale.T("gitAll"),
					Checked:     selected,
					Highlighted: func() bool { return selected },
					OnClick:     func() { onSelect("") },
				})
			})
			ui.For(optsMemo, func(o filterOpt) string { return o.val }, func(o filterOpt) {
				menuRow(menuRowProps{
					Key:         "modal-git-pr-filter-" + prefix + "-" + o.val,
					Label:       title + "：" + o.val,
					Title:       o.val,
					Checked:     o.selected,
					Highlighted: func() bool { return o.selected },
					OnClick:     func() { onSelect(o.val) },
				})
			})
		})
}

// renderGitPRListEmptyState 根据当前视图与筛选条件渲染左侧列表空状态。
func renderGitPRListEmptyState(s *chatState, threadID, view string, hasFilterOrQuery bool, listH float32) {
	if hasFilterOrQuery {
		ui.Column().Key("modal-git-pr-empty-filtered").
			Style(style.Width(style.Fill), style.Height(listH), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).
			Children(func() {
				ui.Text(locale.T("gitPRNoFilterMatches")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
					}))
				Button(ButtonOpts{
					Key:      "modal-git-pr-empty-clear",
					Text:     locale.T("gitPRClearFilters"),
					Variant:  ButtonSecondary,
					Size:     ControlSM,
					Disabled: func() bool { return s == nil },
					OnClick:  func() { clearGitPRAllFilters(s) },
				})
			})
		return
	}
	if view == git.PRViewReview {
		ui.Column().Key("modal-git-pr-empty-review").
			Style(style.Width(style.Fill), style.Height(listH), style.Align(style.Center), style.Justify(style.Center)).
			Children(func() {
				ui.Text(locale.T("gitPRNoPendingReviews")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
					}))
			})
		return
	}
	ui.Column().Key("modal-git-pr-empty-wrap").
		Style(style.Width(style.Fill), style.Height(listH)).
		Children(func() {
			renderGitPREmptyState(s, threadID)
		})
}
