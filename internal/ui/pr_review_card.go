// PR 审查卡片渲染（```pr-review 围栏代码块）。
package mcodeui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// prReviewItem 表示 pr-review 代码块中的单条审查意见。
type prReviewItem struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Body     string `json:"body"`
	Severity string `json:"severity"`
	Headline string `json:"headline"`
	Impact   string `json:"impact"`
	Fix      string `json:"fix"`
	Patch    string `json:"patch"`
}

// prReviewResult 表示 pr-review 代码块的审查结论与意见列表。
type prReviewResult struct {
	Verdict  string         `json:"verdict"`
	Reason   string         `json:"reason"`
	Summary  string         `json:"summary"`
	Comments []prReviewItem `json:"comments"`
}

type prReviewStatus int

const (
	prReviewStatusPending prReviewStatus = iota
	prReviewStatusAgent
	prReviewStatusSent
	prReviewStatusIgnored
)

type prReviewCardStateKey struct {
	chat       *chatState
	threadID   string
	blockIndex int
}

// shortcut: 状态只在内存，重启后复原为待处理，需要时再持久化。
type prReviewItemStateKey struct {
	chat       *chatState
	threadID   string
	blockIndex int
	itemIndex  int
}

type prReviewItemUIState struct {
	status   prReviewStatus
	open     bool
	openSet  bool
	diffOpen bool
	selected bool
}

const maxPRReviewContexts = 8

var (
	prReviewStateMu     sync.Mutex
	prReviewStates      = make(map[prReviewItemStateKey]prReviewItemUIState)
	prReviewBusy        = make(map[prReviewCardStateKey]bool)
	prReviewStateVer    uint64
	prReviewContexts    []*ui.Context
	prReviewContextRefs = make(map[*ui.Context]int)
	prReviewStateSig    = ui.NewSignal(uint64(0))
)

type prReviewItemStateSnap struct {
	state prReviewItemUIState
	open  bool
}

type prReviewFooterChatKey struct {
	threadID string
	dirty    bool
	merging  bool
}

func bindPRReviewContext(c *ui.Context) {
	if c == nil {
		return
	}
	prReviewStateMu.Lock()
	prReviewContextRefs[c]++
	if i := slices.Index(prReviewContexts, c); i >= 0 {
		prReviewContexts = slices.Delete(prReviewContexts, i, i+1)
	}
	prReviewContexts = append(prReviewContexts, c)
	if len(prReviewContexts) > maxPRReviewContexts {
		dropped := prReviewContexts[0]
		prReviewContexts = prReviewContexts[1:]
		delete(prReviewContextRefs, dropped)
	}
	prReviewStateMu.Unlock()
}

func unbindPRReviewContext(c *ui.Context) {
	if c == nil {
		return
	}
	prReviewStateMu.Lock()
	if n := prReviewContextRefs[c] - 1; n > 0 {
		prReviewContextRefs[c] = n
	} else {
		delete(prReviewContextRefs, c)
		if i := slices.Index(prReviewContexts, c); i >= 0 {
			prReviewContexts = slices.Delete(prReviewContexts, i, i+1)
		}
	}
	prReviewStateMu.Unlock()
}

func postPRReviewUI(s *chatState, c *ui.Context, fn func()) {
	if c == nil && s != nil {
		c = s.uiContext()
	}
	if c != nil {
		c.Post(fn)
		return
	}
	fn()
}

func bumpPRReviewState(s *chatState) {
	prReviewStateMu.Lock()
	prReviewStateVer++
	ver := prReviewStateVer
	ctxs := slices.Clone(prReviewContexts)
	prReviewStateMu.Unlock()

	if s != nil {
		if c := s.uiContext(); c != nil && !slices.Contains(ctxs, c) {
			ctxs = append(ctxs, c)
		}
	}
	flush := func() {
		prReviewStateMu.Lock()
		latest := prReviewStateVer
		prReviewStateMu.Unlock()
		prReviewStateSig.Set(latest)
	}
	if len(ctxs) == 0 {
		prReviewStateSig.Set(ver)
		return
	}
	for _, c := range ctxs {
		c.Post(flush)
	}
}

func setPRReviewCardBusy(s *chatState, key prReviewCardStateKey, busy bool) {
	prReviewStateMu.Lock()
	if busy {
		prReviewBusy[key] = true
	} else {
		delete(prReviewBusy, key)
	}
	prReviewStateMu.Unlock()
	bumpPRReviewState(s)
}

type indexedPRReviewItem struct {
	index int
	item  prReviewItem
}

func getPRReviewItemState(key prReviewItemStateKey, defaultOpen bool) (prReviewItemUIState, bool) {
	prReviewStateMu.Lock()
	st := prReviewStates[key]
	prReviewStateMu.Unlock()
	open := defaultOpen
	if st.openSet {
		open = st.open
	}
	return st, open
}

func updatePRReviewItemState(key prReviewItemStateKey, fn func(*prReviewItemUIState)) {
	prReviewStateMu.Lock()
	st := prReviewStates[key]
	fn(&st)
	prReviewStates[key] = st
	prReviewStateMu.Unlock()
}

func isPRReviewCardBusy(key prReviewCardStateKey) bool {
	prReviewStateMu.Lock()
	busy := prReviewBusy[key]
	prReviewStateMu.Unlock()
	return busy
}

// prReviewVerdictLabel 返回审查结论对应的胶囊文案；未知结论返回空字符串。
func prReviewVerdictLabel(verdict string) string {
	switch verdict {
	case "merge":
		return locale.T("gitPRVerdictMerge")
	case "fix":
		return locale.T("gitPRVerdictFix")
	case "comment":
		return locale.T("gitPRVerdictComment")
	case "close":
		return locale.T("gitPRVerdictClose")
	default:
		return ""
	}
}

func prReviewVerdictTone(verdict string) Tone {
	switch verdict {
	case "merge":
		return ToneSuccess
	case "fix", "comment":
		return ToneWarning
	case "close":
		return ToneDanger
	default:
		return ToneNeutral
	}
}

func prReviewVerdictHeaderBg(verdict string) style.Color {
	switch verdict {
	case "merge":
		return ThemeSurfaceCard().Mix(ThemeSuccess(), 0.08)
	case "fix", "comment":
		return ThemeSurfaceCard().Mix(ThemeWarning(), 0.08)
	case "close":
		return ThemeSurfaceCard().Mix(ThemeDanger(), 0.08)
	default:
		return ThemeHover()
	}
}

func normalizePRReviewItem(item prReviewItem) prReviewItem {
	sev := strings.ToLower(strings.TrimSpace(item.Severity))
	if sev != "blocking" {
		sev = "suggestion"
	}
	item.Severity = sev
	item.Path = strings.TrimSpace(item.Path)
	item.Body = strings.TrimSpace(item.Body)
	item.Headline = strings.TrimSpace(item.Headline)
	if item.Headline == "" {
		item.Headline = item.Body
	}
	item.Impact = strings.TrimSpace(item.Impact)
	item.Fix = strings.TrimSpace(item.Fix)
	item.Patch = strings.Trim(item.Patch, "\r\n")
	if strings.TrimSpace(item.Patch) == "" {
		item.Patch = ""
	}
	return item
}

// parsePRReview 解析 pr-review 代码块中的 JSON 对象或旧版 JSON 数组；非法输入返回 false。
func parsePRReview(raw string) (prReviewResult, bool) {
	trimmed := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(trimmed, "["):
		var items []prReviewItem
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil || items == nil {
			return prReviewResult{}, false
		}
		for i := range items {
			items[i] = normalizePRReviewItem(items[i])
		}
		return prReviewResult{Comments: items}, true
	case strings.HasPrefix(trimmed, "{"):
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &fields); err != nil || fields == nil {
			return prReviewResult{}, false
		}
		_, hasVerdict := fields["verdict"]
		_, hasReason := fields["reason"]
		_, hasSummary := fields["summary"]
		_, hasComments := fields["comments"]
		if !hasVerdict && !hasReason && !hasSummary && !hasComments {
			return prReviewResult{}, false
		}
		var res prReviewResult
		if err := json.Unmarshal([]byte(trimmed), &res); err != nil {
			return prReviewResult{}, false
		}
		res.Verdict = strings.TrimSpace(res.Verdict)
		if prReviewVerdictLabel(res.Verdict) == "" {
			res.Verdict = ""
		}
		res.Summary = strings.TrimSpace(res.Summary)
		res.Reason = strings.TrimSpace(res.Reason)
		if res.Reason == "" {
			res.Reason = res.Summary
		}
		for i := range res.Comments {
			res.Comments[i] = normalizePRReviewItem(res.Comments[i])
		}
		return res, true
	default:
		return prReviewResult{}, false
	}
}

func prReviewCountText(blockingCount, suggestionCount int) string {
	switch {
	case blockingCount > 0 && suggestionCount > 0:
		return locale.T("gitPRReviewCountsBoth", "blocking", blockingCount, "suggestion", suggestionCount)
	case blockingCount > 0:
		return locale.T("gitPRReviewCountsBlocking", "count", blockingCount)
	case suggestionCount > 0:
		return locale.T("gitPRReviewCountsSuggestion", "count", suggestionCount)
	default:
		return ""
	}
}

// prReviewLocationText 格式化文件定位文案；line <= 0 时只显示路径。
func prReviewLocationText(path string, line int) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if line > 0 {
		return fmt.Sprintf("%s:%d", p, line)
	}
	return p
}

// openPRReviewLocation 在点击文件定位行时解析路径并跳转到文件面板对应行。
func openPRReviewLocation(s *chatState, path string, line int) {
	p := strings.TrimSpace(path)
	if s == nil || p == "" {
		return
	}
	threadID := selectedThreadIDSnapshot(s)
	if threadID == "" {
		return
	}
	workDir := turnFilesWorkDir(s, threadID)
	abs := resolveTurnFilePath(workDir, p)
	if abs == "" {
		return
	}
	first, last := 0, 0
	if line > 0 {
		first, last = line, line
	}
	openTurnFileAt(s, threadID, workDir, turnEditedFile{path: p, abs: abs}, first, last)
}

func formatPRReviewCommentBody(item prReviewItem) string {
	headline := strings.TrimSpace(item.Headline)
	impact := strings.TrimSpace(item.Impact)
	fix := strings.TrimSpace(item.Fix)
	legacyBody := strings.TrimSpace(item.Body)
	if headline == "" && impact == "" && fix == "" && legacyBody != "" {
		return legacyBody
	}
	if impact == "" && fix == "" && legacyBody != "" && headline == legacyBody && item.Severity != "blocking" {
		return legacyBody
	}
	var parts []string
	if headline != "" {
		if item.Severity == "blocking" {
			headline = locale.T("gitPRReviewBlockingPrefix", "headline", headline)
		}
		parts = append(parts, headline)
	}
	if impact != "" {
		parts = append(parts, locale.T("gitPRReviewImpactPrefix", "impact", impact))
	}
	if fix != "" {
		parts = append(parts, locale.T("gitPRReviewFixPrefix", "fix", fix))
	}
	return strings.Join(parts, "\n\n")
}

func formatPRReviewSingleFixPrompt(item prReviewItem) string {
	var b strings.Builder
	b.WriteString("请只修复以下这处 PR 审查问题，完成后运行相关测试：\n")
	if loc := prReviewLocationText(item.Path, item.Line); loc != "" {
		fmt.Fprintf(&b, "- 位置：%s\n", loc)
	}
	if item.Headline != "" {
		fmt.Fprintf(&b, "- 问题：%s\n", item.Headline)
	}
	if item.Fix != "" {
		fmt.Fprintf(&b, "- 建议改法：%s\n", item.Fix)
	}
	return strings.TrimSpace(b.String())
}

const (
	prReviewFixBlockingIntro = "请修复以下阻塞合并的 PR 审查问题，完成后运行相关测试："
	prReviewFixAllIntro      = "请修复以下 PR 审查问题，完成后运行相关测试："
	prReviewFixSelectedIntro = "请修复以下选中的 PR 审查问题，完成后运行相关测试："
)

func formatPRReviewFixPrompt(intro string, entries []indexedPRReviewItem) string {
	var b strings.Builder
	b.WriteString(intro)
	b.WriteByte('\n')
	for n, entry := range entries {
		fmt.Fprintf(&b, "%d. ", n+1)
		if loc := prReviewLocationText(entry.item.Path, entry.item.Line); loc != "" {
			fmt.Fprintf(&b, "%s：", loc)
		}
		b.WriteString(entry.item.Headline)
		if entry.item.Fix != "" {
			fmt.Fprintf(&b, "（建议改法：%s）", entry.item.Fix)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func fixPRReviewEntries(s *chatState, cardKey prReviewCardStateKey, intro string, entries []indexedPRReviewItem) {
	if len(entries) == 0 {
		return
	}
	if s != nil {
		s.sendTextOnly(formatPRReviewFixPrompt(intro, entries))
	}
	prReviewStateMu.Lock()
	for _, entry := range entries {
		k := prReviewItemStateKey{
			chat:       cardKey.chat,
			threadID:   cardKey.threadID,
			blockIndex: cardKey.blockIndex,
			itemIndex:  entry.index,
		}
		st := prReviewStates[k]
		st.status = prReviewStatusAgent
		st.selected = false
		prReviewStates[k] = st
	}
	prReviewStateMu.Unlock()
	bumpPRReviewState(s)
	if s != nil {
		s.invalidate()
	}
}

func mergePRFromReviewCard(s *chatState, threadID string, prNumber int) {
	snap := snapshotComposerPRThread(s, threadID)
	startComposerPRMergeFlow(s, threadID, prNumber, snap.mergeMethod, "")
	bumpPRReviewState(s)
}

// 调用方持有 diffPanelMu。
func deleteMatchingPRReviewDraftsLocked(dp *diffPanelState, targets []prReviewItem) {
	if dp == nil || len(targets) == 0 || len(dp.comments) == 0 {
		return
	}
	dp.comments = slices.DeleteFunc(dp.comments, func(comment *reviewComment) bool {
		if comment == nil {
			return false
		}
		for _, target := range targets {
			p := strings.TrimSpace(target.Path)
			if p != "" && target.Line > 0 && comment.key.path == p && comment.lines.Start == target.Line-1 {
				return true
			}
		}
		return false
	})
}

func submitPRReviewCardComments(s *chatState, dp *diffPanelState, tid string, prNumber int, cardKey prReviewCardStateKey, targets []indexedPRReviewItem) {
	if s == nil || dp == nil || tid == "" || prNumber <= 0 {
		return
	}
	client, ok := s.client.(reviewPRClient)
	if !ok {
		s.setToast(locale.T("gitPRReviewUnavailable"))
		return
	}
	prComments := make([]git.PRReviewComment, 0, len(targets))
	validTargets := make([]indexedPRReviewItem, 0, len(targets))
	for _, entry := range targets {
		p := strings.TrimSpace(entry.item.Path)
		body := formatPRReviewCommentBody(entry.item)
		if p == "" || entry.item.Line <= 0 || body == "" {
			continue
		}
		prComments = append(prComments, git.PRReviewComment{
			Path: p,
			Line: entry.item.Line,
			Side: "RIGHT",
			Body: body,
		})
		validTargets = append(validTargets, entry)
	}
	if len(prComments) == 0 {
		s.setToast(locale.T("gitPRReviewMissingLocation"))
		return
	}

	prReviewStateMu.Lock()
	if prReviewBusy[cardKey] {
		prReviewStateMu.Unlock()
		return
	}
	prReviewBusy[cardKey] = true
	prReviewStateMu.Unlock()
	bumpPRReviewState(s)
	s.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := client.GitPRSubmitReview(ctx, tid, prNumber, "COMMENT", "", prComments)
		prReviewStateMu.Lock()
		delete(prReviewBusy, cardKey)
		if err == nil {
			for _, entry := range validTargets {
				k := prReviewItemStateKey{
					chat:       cardKey.chat,
					threadID:   cardKey.threadID,
					blockIndex: cardKey.blockIndex,
					itemIndex:  entry.index,
				}
				st := prReviewStates[k]
				st.status = prReviewStatusSent
				prReviewStates[k] = st
			}
		}
		prReviewStateMu.Unlock()
		if err != nil {
			s.setToast(locale.T("gitPRReviewPublishFailed", "err", err.Error()))
			bumpPRReviewState(s)
			s.invalidate()
			return
		}
		rawItems := make([]prReviewItem, 0, len(validTargets))
		for _, entry := range validTargets {
			rawItems = append(rawItems, entry.item)
		}
		diffPanelMu.Lock()
		deleteMatchingPRReviewDraftsLocked(dp, rawItems)
		diffPanelMu.Unlock()
		s.setToast(locale.T("gitPRReviewSent"))
		bumpPRReviewState(s)
		s.invalidate()
	}()
}

func renderPRReviewStatusCapsule(key string, status prReviewStatus) {
	switch status {
	case prReviewStatusAgent:
		Capsule(CapsuleProps{Key: key, Text: locale.T("gitPRReviewAssignedAgent"), Tone: ToneAccent, Size: ControlXS})
	case prReviewStatusSent:
		Capsule(CapsuleProps{Key: key, Text: locale.T("gitPRReviewSent"), Icon: IconCheck(), Tone: ToneSuccess, Size: ControlXS})
	case prReviewStatusIgnored:
		Capsule(CapsuleProps{Key: key, Text: locale.T("gitPRReviewIgnored"), Tone: ToneNeutral, Size: ControlXS})
	}
}

func renderPRReviewPatchBlock(itemKey, patch, codeFont string, diffOpen func() bool, onToggle func()) {
	ui.Column().Key(itemKey + "-patch").
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(style.Fill), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain()), style.Overflow(style.Clip))
		})).
		Children(func() {
			toggleText := func() string {
				if diffOpen() {
					return locale.T("gitCollapse")
				}
				return locale.T("gitExpand")
			}
			toggleBtn := ui.ButtonBase().Key(itemKey + "-patch-toggle").
				Label(locale.T("gitPRReviewSuggestedFix")).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(style.Fill), style.MinHeight(ControlSM), style.Padding(Space1, Space3),
						style.Align(style.Center), style.Cursor(style.CursorPointer),
						style.Hover(style.Background(ThemeOverlayHover())), motionFeedback(),
					)
				})).
				OnClick(onToggle)
			toggleBtn.Children(func() {
				ui.Text(locale.T("gitPRReviewSuggestedFix")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
					})).
					Unselectable()
				ui.Spacer()
				ui.Text(toggleText).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeTertiaryText()))
					})).
					Unselectable()
			})
			ui.Show(diffOpen, func() {
				ui.Column().Key(itemKey + "-patch-lines").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill),
							style.BorderColor(ThemeHairline()), style.Padding(Space1, 0), style.BorderWidth(Hairline, 0, 0, 0), motionCollapse(),
						)
					})).
					Children(func() {
						for li, line := range strings.Split(patch, "\n") {
							line = strings.TrimSuffix(line, "\r")
							fgFn := ThemeTertiaryText
							bgFn := func() style.Color { return style.Transparent }
							switch {
							case strings.HasPrefix(line, "+"):
								fgFn = ThemeSuccess
								bgFn = func() style.Color { return ThemeSuccess().Alpha(0.12) }
							case strings.HasPrefix(line, "-"):
								fgFn = ThemeDanger
								bgFn = func() style.Color { return ThemeDanger().Alpha(0.12) }
							}
							ui.Box().Key(fmt.Sprintf("%s-patch-line-%d", itemKey, li)).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(style.Fill), style.Padding(Hairline, Space3), style.Background(bgFn()))
								})).
								Children(func() {
									ui.Text(line).
										Style(style.Dynamic(func() style.Attr {
											return style.Of(style.Font(codeFont), style.FontSize(scaledFont(TypeCode)), style.LineHeight(1.5), style.TextColor(fgFn()), style.Width(style.Fill), style.MinWidth(0))
										})).
										Selectable()
								})
						}
					})
			})
		})
}

func renderPRReviewIssueRow(
	s *chatState,
	dp *diffPanelState,
	cardKey prReviewCardStateKey,
	itemKey string,
	entry indexedPRReviewItem,
	defaultOpen bool,
	firstInGroup bool,
	inPRScope bool,
	prNumber int,
	codeFont string,
	busyFn func() bool,
) {
	item := entry.item
	stateKey := prReviewItemStateKey{
		chat:       cardKey.chat,
		threadID:   cardKey.threadID,
		blockIndex: cardKey.blockIndex,
		itemIndex:  entry.index,
	}
	stateMemo := ui.NewMemo(func() prReviewItemStateSnap {
		_ = prReviewStateSig.Get()
		st, open := getPRReviewItemState(stateKey, defaultOpen)
		return prReviewItemStateSnap{state: st, open: open}
	})
	statusMemo := ui.NewMemo(func() prReviewStatus {
		return stateMemo.Get().state.status
	})
	readState := func() (prReviewItemUIState, bool) {
		snap := stateMemo.Get()
		return snap.state, snap.open
	}
	notifyChanged := func() {
		bumpPRReviewState(s)
		if s != nil {
			s.invalidate()
		}
	}

	row := ui.Column().Key(itemKey).Style(style.Dynamic(func() style.Attr {
		st := style.Width(style.Fill)
		if !firstInGroup {
			st = style.Of(st, style.BorderWidth(Hairline, 0, 0, 0))
			st = style.Of(st, style.BorderColor(ThemeHairline()))
		}
		return st
	}))
	row.Children(func() {
		ui.Column().Key(itemKey+"-head").
			Style(style.Width(style.Fill), style.Padding(Space2, Space4), style.Gap(Space1)).
			Children(func() {
				headline := item.Headline
				if headline == "" {
					headline = prReviewLocationText(item.Path, item.Line)
				}
				ui.Row().Key(itemKey+"-title-row").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space1)).
					Children(func() {
						isPending := func() bool {
							st, _ := readState()
							return st.status == prReviewStatusPending
						}
						ui.Show(isPending, func() {
							initSt, _ := getPRReviewItemState(stateKey, defaultOpen)
							checkedSig := ui.NewSignal(initSt.selected)
							ui.Watch(func() bool {
								st, _ := readState()
								return st.selected
							}, func(sel, _ bool) {
								if checkedSig.Peek() != sel {
									checkedSig.Set(sel)
								}
							})
							ui.Watch(checkedSig.Get, func(on, _ bool) {
								cur, _ := getPRReviewItemState(stateKey, defaultOpen)
								if cur.selected == on {
									return
								}
								updatePRReviewItemState(stateKey, func(u *prReviewItemUIState) {
									u.selected = on
								})
								notifyChanged()
							})
							ui.Checkbox(checkedSig, "").Key(itemKey + "-select").
								Label(locale.T("gitPRReviewSelectItem", "n", entry.index+1))
						})
						toggleBtn := ui.ButtonBase().Key(itemKey + "-toggle").
							Label(headline).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(
									style.Grow(1), style.MinWidth(0), style.MinHeight(ControlSM),
									style.Padding(Space0, Space1), style.Radius(RadiusSM),
									style.Justify(style.Start), style.Align(style.Center), style.Gap(Space2),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(ThemeOverlayHover())), motionFeedback(),
								)
							})).
							OnClick(func() {
								_, curOpen := getPRReviewItemState(stateKey, defaultOpen)
								updatePRReviewItemState(stateKey, func(cur *prReviewItemUIState) {
									cur.open = !curOpen
									cur.openSet = true
								})
								notifyChanged()
							})
						toggleBtn.Children(func() {
							itemOpenFn := func() bool {
								_, open := readState()
								return open
							}
							ui.Show(itemOpenFn, func() {
								ui.Icon(IconChevronDown()).Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()), style.NoShrink(true))
								}))
							}, func() {
								ui.Icon(IconChevronRight()).Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()), style.NoShrink(true))
								}))
							})
							ui.Text(headline).
								Style(style.Dynamic(func() style.Attr {
									st, _ := readState()
									headlineColor := ThemePrimaryText()
									if st.status == prReviewStatusIgnored || st.status == prReviewStatusSent {
										headlineColor = ThemeSecondaryText()
									}
									return style.Of(style.FontSize(scaledFont(TypeBody)), style.LineHeight(1.45), style.TextColor(headlineColor), style.Grow(1), style.MinWidth(0))
								}))
							ui.Dynamic(func() {
								status := statusMemo.Get()
								if status != prReviewStatusPending {
									renderPRReviewStatusCapsule(itemKey+"-status", status)
								}
							})
						})
					})

				if loc := prReviewLocationText(item.Path, item.Line); loc != "" {
					ui.Row().Key(itemKey+"-loc-row").
						Style(style.Width(style.Fill), style.Padding(0, 0, 0, Space6)).
						Children(func() {
							locBtn := ui.ButtonBase().Key(itemKey + "-loc").
								Label(loc).
								Tooltip(loc).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(
										style.MinHeight(ControlXS), style.Padding(Space0, Space2),
										style.Radius(RadiusSM), style.Justify(style.Start), style.Align(style.Center),
										style.Gap(Space1), style.Cursor(style.CursorPointer),
										style.Hover(style.Background(ThemeOverlayHover())), motionFeedback(),
									)
								}))
							itemPath, itemLine := item.Path, item.Line
							locBtn.OnClick(func() {
								openPRReviewLocation(s, itemPath, itemLine)
							})
							locBtn.Children(func() {
								ui.Icon(IconFile()).Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(Space4), style.Height(Space4), style.TextColor(ThemeTertiaryText()), style.NoShrink(true))
								}))
								ui.Text(loc).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.Font(codeFont), style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
									}))
							})
						})
				}
			})

		ui.Show(func() bool {
			_, open := readState()
			return open
		}, func() {
			ui.Column().Key(itemKey + "-detail").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(style.Fill), style.Padding(0, Space4, Space3, Space8), style.Gap(Space2), motionCollapse())
				})).
				Children(func() {
					if item.Impact != "" {
						ui.Row().Key(itemKey+"-impact").
							Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space3)).
							Children(func() {
								ui.Text(locale.T("gitPRReviewImpactLabel")).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(scaledFont(TypeFootnote)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true), style.NoShrink(true))
									})).
									Unselectable()
								ui.Text(item.Impact).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(scaledFont(TypeBody)), style.LineHeight(1.45), style.TextColor(ThemeSecondaryText()), style.Grow(1), style.MinWidth(0))
									})).
									Selectable()
							})
					}
					if item.Fix != "" {
						ui.Row().Key(itemKey+"-fix").
							Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space3)).
							Children(func() {
								ui.Text(locale.T("gitPRReviewSuggestionLabel")).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(scaledFont(TypeFootnote)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true), style.NoShrink(true))
									})).
									Unselectable()
								ui.Text(item.Fix).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(scaledFont(TypeBody)), style.LineHeight(1.45), style.TextColor(ThemeSecondaryText()), style.Grow(1), style.MinWidth(0))
									})).
									Selectable()
							})
					}
					if item.Patch != "" {
						renderPRReviewPatchBlock(itemKey, item.Patch, codeFont, func() bool {
							st, _ := readState()
							return st.diffOpen
						}, func() {
							updatePRReviewItemState(stateKey, func(cur *prReviewItemUIState) {
								cur.diffOpen = !cur.diffOpen
							})
							notifyChanged()
						})
					}
					ui.Row().Key(itemKey+"-actions").
						Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(Space2), style.Padding(Space1, 0, 0, 0)).
						Children(func() {
							ui.Dynamic(func() {
								if statusMemo.Get() != prReviewStatusPending {
									Button(ButtonOpts{
										Key:     itemKey + "-restore",
										Text:    locale.T("gitRestore"),
										Label:   locale.T("gitPRReviewRestoreItem", "n", entry.index+1),
										Variant: ButtonGhost,
										Size:    ControlSM,
										OnClick: func() {
											updatePRReviewItemState(stateKey, func(cur *prReviewItemUIState) {
												cur.status = prReviewStatusPending
											})
											notifyChanged()
										},
									})
									return
								}
								Button(ButtonOpts{
									Key:     itemKey + "-agent-fix",
									Text:    locale.T("gitPRReviewFixWithAgent"),
									Label:   locale.T("gitPRReviewFixItemWithAgent", "n", entry.index+1),
									Icon:    IconSparkles(),
									Variant: ButtonSecondary,
									Size:    ControlSM,
									OnClick: func() {
										if s != nil {
											s.sendTextOnly(formatPRReviewSingleFixPrompt(item))
										}
										updatePRReviewItemState(stateKey, func(cur *prReviewItemUIState) {
											cur.status = prReviewStatusAgent
											cur.selected = false
										})
										notifyChanged()
									},
								})
								if inPRScope {
									Button(ButtonOpts{
										Key:      itemKey + "-send-pr",
										Text:     locale.T("gitPRReviewSendToPR"),
										Label:    locale.T("gitPRReviewSendItemToPR", "n", entry.index+1),
										Icon:     IconSend(),
										Variant:  ButtonGhost,
										Size:     ControlSM,
										Disabled: busyFn,
										OnClick: func() {
											submitPRReviewCardComments(s, dp, cardKey.threadID, prNumber, cardKey, []indexedPRReviewItem{entry})
										},
									})
								}
								Button(ButtonOpts{
									Key:     itemKey + "-ignore",
									Text:    locale.T("gitPRReviewIgnore"),
									Label:   locale.T("gitPRReviewIgnoreItem", "n", entry.index+1),
									Variant: ButtonGhost,
									Size:    ControlSM,
									OnClick: func() {
										updatePRReviewItemState(stateKey, func(cur *prReviewItemUIState) {
											cur.status = prReviewStatusIgnored
											cur.selected = false
										})
										if dp != nil {
											diffPanelMu.Lock()
											deleteMatchingPRReviewDraftsLocked(dp, []prReviewItem{item})
											diffPanelMu.Unlock()
										}
										notifyChanged()
									},
								})
							})
						})
				})
		})
	})
}

func renderPRReviewIssueGroup(
	s *chatState,
	dp *diffPanelState,
	cardKey prReviewCardStateKey,
	groupKey string,
	title string,
	dotColor func() style.Color,
	entries []indexedPRReviewItem,
	firstBlockingIdx int,
	inPRScope bool,
	prNumber int,
	codeFont string,
	busyFn func() bool,
) {
	if len(entries) == 0 {
		return
	}
	ui.Column().Key(groupKey).Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Key(groupKey + "-header").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.Padding(Space1, Space4), style.Background(ThemeOverlayHover()), style.Align(style.Center), style.Gap(Space2))
			})).
			Children(func() {
				ui.Box().Key(groupKey + "-dot").Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(dotColor()))
				}))
				ui.Text(title).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
					})).
					Unselectable()
				ui.Spacer()
				ui.Textf("%d", len(entries)).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeTertiaryText()))
					})).
					Unselectable()
			})
		for i, entry := range entries {
			itemKey := fmt.Sprintf("%s-item-%d", groupKey, entry.index)
			renderPRReviewIssueRow(
				s, dp, cardKey, itemKey, entry,
				entry.index == firstBlockingIdx, i == 0,
				inPRScope, prNumber, codeFont, busyFn,
			)
		}
	})
}

// renderPRReviewCard 把 ```pr-review 代码块渲染为审查卡片；流式未闭合或 JSON 解析失败时
// 退回通用代码块容器原样显示，避免丢失内容。
func renderPRReviewCard(s *chatState, b *markdown.CodeBlockView) {
	if b == nil {
		return
	}
	cardCtx := ui.Current()
	if s != nil {
		s.bindUIContext(cardCtx)
	}
	bindPRReviewContext(cardCtx)
	ui.OnCleanup(func() {
		unbindPRReviewContext(cardCtx)
	})
	ui.Show(b.Open, func() {
		renderCodeBlockContainer(s, b)
	}, func() {
		res, ok := parsePRReview(b.Code())
		if !ok {
			renderCodeBlockContainer(s, b)
			return
		}

		blockIndex := b.SourceLine()
		threadID := selectedThreadIDSnapshot(s)
		cardKey := prReviewCardStateKey{chat: s, threadID: threadID, blockIndex: blockIndex}

		dp := getDiffPanelState(s)
		inPRScope := false
		prNumber := 0
		if dp != nil {
			diffPanelMu.Lock()
			if dp.scope == "pr" && dp.prNumber > 0 {
				inPRScope = true
				prNumber = dp.prNumber
			}
			diffPanelMu.Unlock()
		}

		var blockingEntries, suggestionEntries []indexedPRReviewItem
		for i, item := range res.Comments {
			entry := indexedPRReviewItem{index: i, item: item}
			if item.Severity == "blocking" {
				blockingEntries = append(blockingEntries, entry)
			} else {
				suggestionEntries = append(suggestionEntries, entry)
			}
		}
		firstBlockingIdx := -1
		if len(blockingEntries) > 0 {
			firstBlockingIdx = blockingEntries[0].index
		}

		key := fmt.Sprintf("code-block-%d", blockIndex)
		codeFont := "monospace"
		if st := getChatSettings(s); st != nil {
			codeFont = codeFontFamily(st.cfg.Appearance)
		}

		ui.Column().Key(key).
			Direction(ui.LeftToRight).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.AlignSelf(style.Stretch), style.Background(ThemeSurfaceCard()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Radius(RadiusLG), style.Overflow(style.Clip))
			})).
			Children(func() {
				ui.Column().Key(key + "-header").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space2),
							style.Background(prReviewVerdictHeaderBg(res.Verdict)), style.BorderColor(ThemeHairline()), style.BorderWidth(0, 0, Hairline, 0),
						)
					})).
					Children(func() {
						ui.Row().Key(key+"-topline").
							Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
							Children(func() {
								ui.Row().Key(key+"-verdict-group").
									Style(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.Gap(Space2)).
									Children(func() {
										if verdictLabel := prReviewVerdictLabel(res.Verdict); verdictLabel != "" {
											Capsule(CapsuleProps{
												Key:  key + "-verdict-pill",
												Text: verdictLabel,
												Tone: prReviewVerdictTone(res.Verdict),
												Size: ControlXS,
											})
										} else if len(res.Comments) == 0 {
											ui.Text(locale.T("gitPRReviewNoIssues")).
												Style(style.Dynamic(func() style.Attr {
													return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
												})).
												Unselectable()
										}
										if countText := prReviewCountText(len(blockingEntries), len(suggestionEntries)); countText != "" {
											ui.Text(countText).
												Style(style.Dynamic(func() style.Attr {
													return style.Of(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
												})).
												Unselectable()
										}
									})
								copyKey := key + "-copy"
								var tlRevMemo *ui.Memo[uint64]
								if s != nil {
									tlSig := s.timelineSignal()
									tlRevMemo = ui.NewMemo(func() uint64 {
										return tlSig.Get().rev
									})
								}
								copiedSig := ui.NewSignal(false)
								var copyTimerMu sync.Mutex
								var copyTimer *time.Timer
								ui.OnCleanup(func() {
									copyTimerMu.Lock()
									if copyTimer != nil {
										copyTimer.Stop()
										copyTimer = nil
									}
									copyTimerMu.Unlock()
								})
								CopyButton(CopyButtonProps{
									Key: copyKey, Label: locale.T("gitCopyCode"), Tooltip: locale.T("gitCopyCode"), Text: locale.T("commonCopy"),
									Copied: func() bool {
										if tlRevMemo != nil {
											_ = tlRevMemo.Get()
										}
										_ = copiedSig.Get()
										return copyFeedbackActive(copyKey, time.Now())
									},
									Disabled: b.Open,
									Value:    b.Code,
									OnCopy: func() {
										markCopyFeedback(s, copyKey)
										copiedSig.Set(true)
										copyTimerMu.Lock()
										if copyTimer != nil {
											copyTimer.Stop()
										}
										copyTimer = time.AfterFunc(copyFeedbackDuration+5*time.Millisecond, func() {
											postPRReviewUI(s, cardCtx, func() {
												copiedSig.Set(false)
											})
										})
										copyTimerMu.Unlock()
										if s != nil {
											s.setToast(locale.T("commonCopied"))
										}
									},
								})
							})

						if res.Reason != "" {
							ui.Text(res.Reason).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(scaledFont(TypeBody)), style.LineHeight(1.45), style.TextColor(ThemePrimaryText()), style.Width(style.Fill), style.MinWidth(0))
								})).
								Selectable()
						}
					})

				busyMemo := ui.NewMemo(func() bool {
					_ = prReviewStateSig.Get()
					return isPRReviewCardBusy(cardKey)
				})
				renderPRReviewIssueGroup(
					s, dp, cardKey, key+"-blocking",
					locale.T("gitPRReviewBlockingGroup"), ThemeDanger, blockingEntries,
					firstBlockingIdx, inPRScope, prNumber, codeFont, busyMemo.Get,
				)
				renderPRReviewIssueGroup(
					s, dp, cardKey, key+"-suggestion",
					locale.T("gitPRReviewSuggestionsGroup"), ThemeWarning, suggestionEntries,
					firstBlockingIdx, inPRScope, prNumber, codeFont, busyMemo.Get,
				)

				footerItemsKeyMemo := ui.NewMemo(func() string {
					_ = prReviewStateSig.Get()
					var kb strings.Builder
					kb.Grow((len(blockingEntries) + len(suggestionEntries)) * 2)
					for _, entry := range blockingEntries {
						stateKey := prReviewItemStateKey{chat: s, threadID: threadID, blockIndex: blockIndex, itemIndex: entry.index}
						st, _ := getPRReviewItemState(stateKey, entry.index == firstBlockingIdx)
						kb.WriteByte('0' + byte(st.status))
						if st.selected {
							kb.WriteByte('1')
						} else {
							kb.WriteByte('0')
						}
					}
					for _, entry := range suggestionEntries {
						stateKey := prReviewItemStateKey{chat: s, threadID: threadID, blockIndex: blockIndex, itemIndex: entry.index}
						st, _ := getPRReviewItemState(stateKey, false)
						kb.WriteByte('0' + byte(st.status))
						if st.selected {
							kb.WriteByte('1')
						} else {
							kb.WriteByte('0')
						}
					}
					return kb.String()
				})
				var footerChatMemo *ui.Memo[prReviewFooterChatKey]
				if s != nil {
					selSig := s.selectionSignal()
					tlSig := s.timelineSignal()
					catSig := s.catalogSignal()
					footerChatMemo = ui.NewMemo(func() prReviewFooterChatKey {
						tid := selSig.Get()
						_ = tlSig.Get().rev
						_ = catSig.Get().rev
						snap := snapshotComposerPRThread(s, cardKey.threadID)
						return prReviewFooterChatKey{
							threadID: tid,
							dirty:    snap.state.Dirty,
							merging:  snap.merging,
						}
					})
				}

				ui.Row().Key(key + "-footer").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(Space2),
							style.Padding(Space2, Space4), style.Background(ThemeSurfaceMain()), style.BorderColor(ThemeHairline()),
							style.BorderWidth(Hairline, 0, 0, 0),
						)
					})).
					Children(func() {
						ui.Dynamic(func() {
							_ = footerItemsKeyMemo.Get()
							var pendingBlocking, pendingAll, pendingSelected []indexedPRReviewItem
							for _, entry := range blockingEntries {
								stateKey := prReviewItemStateKey{chat: s, threadID: threadID, blockIndex: blockIndex, itemIndex: entry.index}
								st, _ := getPRReviewItemState(stateKey, entry.index == firstBlockingIdx)
								if st.status == prReviewStatusPending {
									pendingBlocking = append(pendingBlocking, entry)
									pendingAll = append(pendingAll, entry)
									if st.selected {
										pendingSelected = append(pendingSelected, entry)
									}
								}
							}
							for _, entry := range suggestionEntries {
								stateKey := prReviewItemStateKey{chat: s, threadID: threadID, blockIndex: blockIndex, itemIndex: entry.index}
								st, _ := getPRReviewItemState(stateKey, false)
								if st.status == prReviewStatusPending {
									pendingAll = append(pendingAll, entry)
									if st.selected {
										pendingSelected = append(pendingSelected, entry)
									}
								}
							}

							hasSelected := len(pendingSelected) > 0
							if hasSelected {
								Button(ButtonOpts{
									Key:     key + "-fix-selected",
									Text:    locale.T("gitPRReviewFixSelectedCount", "count", len(pendingSelected)),
									Icon:    IconSparkles(),
									Variant: ButtonPrimary,
									Size:    ControlSM,
									OnClick: func() {
										fixPRReviewEntries(s, cardKey, prReviewFixSelectedIntro, pendingSelected)
									},
								})
							}
							if len(pendingBlocking) > 0 {
								blockingVariant := ButtonPrimary
								if hasSelected {
									blockingVariant = ButtonSecondary
								}
								Button(ButtonOpts{
									Key:     key + "-fix-blocking",
									Text:    locale.T("gitPRReviewFixBlocking"),
									Icon:    IconSparkles(),
									Variant: blockingVariant,
									Size:    ControlSM,
									OnClick: func() {
										fixPRReviewEntries(s, cardKey, prReviewFixBlockingIntro, pendingBlocking)
									},
								})
							}
							if len(pendingAll) > 0 && len(pendingAll) != len(pendingBlocking) {
								allVariant := ButtonSecondary
								if !hasSelected && len(pendingBlocking) == 0 {
									allVariant = ButtonPrimary
								}
								Button(ButtonOpts{
									Key:     key + "-fix-all",
									Text:    locale.T("gitPRReviewFixAll"),
									Icon:    IconSparkles(),
									Variant: allVariant,
									Size:    ControlSM,
									OnClick: func() {
										fixPRReviewEntries(s, cardKey, prReviewFixAllIntro, pendingAll)
									},
								})
							}
							Button(ButtonOpts{
								Key:     key + "-re-review",
								Text:    locale.T("gitPRReviewReReview"),
								Icon:    IconRefreshCw(),
								Variant: ButtonGhost,
								Size:    ControlSM,
								OnClick: func() {
									if dp != nil {
										diffPanelMu.Lock()
										dp.prAIAuto = true
										diffPanelMu.Unlock()
									}
									if s != nil {
										s.sendTextOnly("代码已更新，请按同样的要求和输出格式重新审查当前分支")
									}
								},
							})
							if inPRScope && len(res.Comments) > 0 {
								Button(ButtonOpts{
									Key:      key + "-publish-all",
									Text:     locale.T("gitPRReviewSendToPR"),
									Label:    locale.T("gitPRReviewSendAllToPR"),
									Icon:     IconSend(),
									Variant:  ButtonSecondary,
									Size:     ControlSM,
									Disabled: func() bool { return busyMemo.Get() || len(pendingAll) == 0 },
									OnClick: func() {
										submitPRReviewCardComments(s, dp, cardKey.threadID, prNumber, cardKey, pendingAll)
									},
								})
							}
							if inPRScope {
								mergeVariant := ButtonSecondary
								if len(pendingAll) == 0 {
									mergeVariant = ButtonPrimary
								}
								mergeSnap := func() composerPRThreadSnapshot {
									_ = prReviewStateSig.Get()
									if footerChatMemo != nil {
										_ = footerChatMemo.Get()
									}
									return snapshotComposerPRThread(s, cardKey.threadID)
								}
								Button(ButtonOpts{
									Key:      key + "-merge-pr",
									Text:     locale.T("gitPRReviewMergePR"),
									Icon:     IconCheck(),
									Variant:  mergeVariant,
									Size:     ControlSM,
									Disabled: func() bool { cur := mergeSnap(); return cur.state.Dirty || cur.merging },
									Loading:  func() bool { return mergeSnap().merging },
									OnClick: func() {
										mergePRFromReviewCard(s, cardKey.threadID, prNumber)
									},
								})
							}
						})
					})
			})
	})
}
