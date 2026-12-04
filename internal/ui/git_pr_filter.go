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
	s.invalidate()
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
	s.invalidate()
}

// renderGitPRListControls 渲染左列顶部的三段视图切换、搜索栏、筛选按钮与创建入口。
func renderGitPRListControls(s *chatState, st *gitPRDialogState, threadID, view, query string, activeCount int) {
	viewIdx := gitPRViewIndex(view)
	segments := make([]Segment, len(gitPRViewOptions))
	for i, v := range gitPRViewOptions {
		segments[i] = Segment{Label: gitPRViewOptionLabel(v), Disabled: s == nil}
	}
	SegmentedFill("modal-git-pr-view-seg", &viewIdx, segments, func(next int) {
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

	ui.Row().Key("modal-git-pr-list-toolbar").
		Style(ui.Style{Width: style.Fill, Gap: Space1, Align: style.Center}).
		Children(func() {
			SearchField(TextFieldProps{
				Key:         "modal-git-pr-search",
				Value:       &query,
				Placeholder: locale.T("commonSearch"),
				Label:       locale.T("commonSearch"),
				MinWidth:    64,
				Grow:        true,
				Clearable:   true,
				Disabled:    s == nil,
				OnChange: func(v string) {
					if s == nil || st == nil {
						return
					}
					st.mu.Lock()
					st.query = v
					st.mu.Unlock()
					s.invalidate()
				},
			})

			filterTrigger := renderGitPRFilterTrigger(s, st, activeCount)
			if s != nil && st != nil {
				// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
				appPopover(filterTrigger, &st.filterOpen, func() {
					s.invalidate()
				}, func() {
					renderGitPRFilterPopover(s, st)
				})
			}

			if activeCount > 0 && s != nil && st != nil {
				IconButton(IconButtonProps{
					Key:     "modal-git-pr-filter-clear",
					Icon:    IconX(),
					Label:   locale.T("gitPRClearFiltersAria"),
					Tooltip: locale.T("gitPRClearFilters"),
					Variant: ButtonGhost,
					Size:    ControlMD,
					OnClick: func() { clearGitPRSecondaryFilters(s, st) },
				})
			}

			repoURL := gitPRRemoteURL(s, threadID)
			tip := ""
			if s != nil && repoURL == "" {
				tip = locale.T("gitNoRemoteURL")
			}
			IconButton(IconButtonProps{
				Key:      "modal-git-pr-list-create",
				Icon:     IconPlus(),
				Label:    locale.T("gitCreatePR"),
				Variant:  ButtonGhost,
				Size:     ControlMD,
				Disabled: s == nil || repoURL == "",
				Tooltip:  tip,
				OnClick: func() {
					if s == nil {
						return
					}
					s.closeGitPRDialog()
					openGitPRCreateDialog(s, threadID)
				},
			})
		})
}

func renderGitPRFilterTrigger(s *chatState, st *gitPRDialogState, activeCount int) ui.Element {
	disabled := s == nil || st == nil
	open := false
	if st != nil {
		st.mu.Lock()
		open = st.filterOpen
		st.mu.Unlock()
	}
	btn := ui.ButtonBase().Key("modal-git-pr-filter").
		Style(ui.Style{Height: style.Px(ControlMD), Radius: RadiusMD, Padding: style.Pad(

			0, Space2), Gap: Space1, NoShrink: true}).
		Label(locale.T("gitFilter")).
		Tooltip(locale.T("gitFilterPR")).
		Disabled(disabled)
	if !disabled {
		btn.OnClick(func() {
			togglePopoverOpen(&st.filterOpen)
			s.invalidate()
		})
	}
	hoverTarget, pressTarget := float32(0), float32(0)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if !disabled && btn.Hovered() {
		hoverTarget = 1
	}
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	if !disabled && btn.Pressed() {
		pressTarget = 1
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	hover := btn.AnimateTo("button-hover", hoverTarget, ui.Animation{Duration: animateDuration(DurSnap), Ease: EaseSnap})
	press := btn.AnimateTo("button-press", pressTarget, ui.Animation{Duration: animateDuration(DurFast), Ease: EaseSnap})

	fg := ThemePrimaryText()
	border := ThemeBorder()
	bg := buttonBackground(ButtonSecondary, open, windowActiveFor(), hover, press, buttonColors{
		accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
		tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
		overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
	})
	if activeCount > 0 {
		fg = ThemeAccent()
		border = ThemeAccent().Alpha(0.4)
		bg = inactiveAccentFor(windowActiveFor(), ThemeAccentSubtle(), ThemeTertiaryText())
		if !disabled {
			bg = bg.Mix(ThemeAccent().Alpha(0.14), hover).Mix(ThemeAccent().Alpha(0.20), press)
		}
	} else if disabled {
		fg = ThemeTertiaryText()
	}
	// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	btn.Background(bg).Border(1, border)
	focusRing(btn)
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(btn, "button-press-scale", !disabled && btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(scale, scale).Children(func() {
		ui.Icon(IconFilter()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: fg})
		ui.Text(locale.T("gitFilter")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: fg, MaxLines: 1})
		if activeCount > 0 {
			Badge("modal-git-pr-filter-badge", strconv.Itoa(activeCount), ToneAccent)
		}
	})
	return btn
}

func renderGitPRFilterPopover(s *chatState, st *gitPRDialogState) {
	st.mu.Lock()
	prState := st.prState
	author := st.filterAuthor
	label := st.filterLabel
	base := st.filterBase
	hideDraft := st.hideDraft
	authorOpts := append([]string(nil), st.authorOpts...)
	labelOpts := append([]string(nil), st.labelOpts...)
	baseOpts := append([]string(nil), st.baseOpts...)
	st.mu.Unlock()

	activeCount := gitPRActiveFilterCount(prState, author, label, base, hideDraft)

	popoverCard(ui.Column().Key("modal-git-pr-filter-card")).
		Style(ui.Style{Width: 264, MaxHeight: 420, Padding: style.Pad(

			Space2), Gap: Space2}).
		FocusGroup(ui.Vertical).
		Children(func() {
			ui.Row().Key("modal-git-pr-filter-head").
				Style(ui.Style{Width: style.Fill, Align: style.Center, Padding: style.Pad(

					0, Space1, Space1, Space1), Borders: style.Pad(

					0, 0, Hairline, 0), BorderColor: ThemeHairline()}).
				Children(func() {
					ui.Text(locale.T("gitFilters")).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
					ui.Spacer()
					Button(ButtonOpts{
						Key:      "modal-git-pr-filter-popover-clear",
						Text:     locale.T("gitPRClearFilters"),
						Label:    locale.T("gitClearFilterCriteria"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: activeCount == 0,
						OnClick:  func() { clearGitPRSecondaryFilters(s, st) },
					})
				})

			ui.ScrollView().Key("modal-git-pr-filter-scroll").
				Style(ui.Style{Width: style.Fill, MaxHeight: 360}).
				Children(func() {
					ui.Column().Key("modal-git-pr-filter-body").
						Style(ui.Style{Width: style.Fill, Gap: Space2}).
						Children(func() {
							renderGitPRFilterSectionLabel(locale.T("gitStatus"))
							stateIdx := gitPRStateIndex(prState)
							stateSegs := make([]Segment, len(gitPRStateOptions))
							for i, v := range gitPRStateOptions {
								stateSegs[i] = Segment{Label: gitPRStateOptionLabel(v)}
							}
							SegmentedFill("modal-git-pr-filter-state", &stateIdx, stateSegs, func(next int) {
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

							renderGitPRFilterMenuSection(locale.T("gitAuthor"), "author", author, authorOpts, func(val string) {
								st.mu.Lock()
								st.filterAuthor = val
								st.mu.Unlock()
								s.invalidate()
							})

							renderGitPRFilterMenuSection(locale.T("gitPRLabel"), "label", label, labelOpts, func(val string) {
								st.mu.Lock()
								st.filterLabel = val
								st.mu.Unlock()
								s.invalidate()
							})

							renderGitPRFilterMenuSection(locale.T("gitTargetBranch"), "base", base, baseOpts, func(val string) {
								st.mu.Lock()
								st.filterBase = val
								st.mu.Unlock()
								s.invalidate()
							})

							ui.Row().Key("modal-git-pr-filter-draft-row").
								Style(ui.Style{Width: style.Fill, Align: style.Center, Padding: style.Pad(

									Space1, Space2, 0, Space2), Borders: style.Pad(

									Hairline, 0, 0, 0), BorderColor: ThemeHairline()}).
								Children(func() {
									ui.Text(locale.T("gitHideDrafts")).
										Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 1})
									on := hideDraft
									Switch("modal-git-pr-filter-hide-draft", &on, locale.T("gitToggleHideDrafts"), func(next bool) {
										st.mu.Lock()
										st.hideDraft = next
										st.mu.Unlock()
										s.invalidate()
									})
								})
						})
				})
		})
}

func renderGitPRFilterSectionLabel(title string) {
	ui.Text(title).
		Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText(), Padding: style.Pad(

			0, Space1), MaxLines: 1})
}

func renderGitPRFilterMenuSection(title, prefix, current string, opts []string, onSelect func(string)) {
	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Column().Key("modal-git-pr-filter-sec-" + prefix).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(

			Space1, 0, 0, 0), Borders: style.Pad(

			Hairline, 0, 0, 0), BorderColor: ThemeHairline()}).
		Children(func() {
			renderGitPRFilterSectionLabel(title)
			menuRow(menuRowProps{
				Key:         "modal-git-pr-filter-" + prefix + "-all",
				Label:       locale.T("gitPRFilterAllAria", "title", title),
				Title:       locale.T("gitAll"),
				Checked:     current == "",
				Highlighted: current == "",
				OnClick:     func() { onSelect("") },
			})
			for _, opt := range opts {
				val := opt
				selected := current == val
				menuRow(menuRowProps{
					Key:         "modal-git-pr-filter-" + prefix + "-" + val,
					Label:       title + "：" + val,
					Title:       val,
					Checked:     selected,
					Highlighted: selected,
					OnClick:     func() { onSelect(val) },
				})
			}
		})
}

// renderGitPRListEmptyState 根据当前视图与筛选条件渲染左侧列表空状态。
func renderGitPRListEmptyState(s *chatState, threadID, view string, hasFilterOrQuery bool, listH float32) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if hasFilterOrQuery {
		ui.Column().Key("modal-git-pr-empty-filtered").
			Style(ui.Style{Width: style.Fill, Height: style.Px(
				listH), Align: style.Center, Justify: style.Center, Gap: Space3}).
			Children(func() {
				ui.Text(locale.T("gitPRNoFilterMatches")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
				Button(ButtonOpts{
					Key:      "modal-git-pr-empty-clear",
					Text:     locale.T("gitPRClearFilters"),
					Variant:  ButtonSecondary,
					Size:     ControlSM,
					Disabled: s == nil,
					OnClick:  func() { clearGitPRAllFilters(s) },
				})
			})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if view == git.PRViewReview {
		ui.Column().Key("modal-git-pr-empty-review").
			Style(ui.Style{Width: style.Fill, Height: style.Px(
				listH), Align: style.Center, Justify: style.Center}).
			Children(func() {
				ui.Text(locale.T("gitPRNoPendingReviews")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
			})
		return
	}
	ui.Column().Key("modal-git-pr-empty-wrap").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			listH)}).
		Children(func() {
			renderGitPREmptyState(s, threadID)
		})
}
