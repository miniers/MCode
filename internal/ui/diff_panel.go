package mcodeui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

const (
	DiffPanelDefaultWidth float32 = 440
	DiffPanelMinWidth     float32 = 320
	DiffPanelMaxWidth     float32 = 720
)

// 改动面板空态与非 Git 状态标题（仅供已有中文测试引用；界面渲染改用 locale.T）。
const (
	diffEmptyTitle  = "暂无改动"
	diffNotGitTitle = "当前工作区不是 Git 仓库"
)

// 改动面板的固定尺寸：标题栏高度、状态卡片图标与副标题宽度、轮次菜单尺寸。
const (
	diffHeaderHeight           float32 = 40
	diffStatusIconSize         float32 = 32
	diffStatusSubtitleMaxWidth float32 = 320
	diffTurnChevronSize        float32 = 10
	diffTurnMenuMinWidth       float32 = 120
)

// iconFileSearch 是空态卡片使用的「文档 + 放大镜」图标（Lucide file-search），
// SF Symbol doc.text.magnifyingglass。
var iconFileSearch = parseLucideSVG(`<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"/><path d="M14 2v5a1 1 0 0 0 1 1h5"/><circle cx="11.5" cy="14.5" r="2.5"/><path d="M13.3 16.3 15 18"/>`)

var (
	diffPanelMu     sync.Mutex
	diffPanelStates = make(map[*chatState]*diffPanelState)
)

// diffPanelState 维护改动面板的状态。
type diffPanelState struct {
	// 审阅正文与编辑器均有上限；编辑器只在 UI 线程创建和使用。
	scope         string
	prNumber      int
	snapshot      ReviewSnapshot
	selectedPath  string
	comments      []*reviewComment
	commentDraft  *reviewCommentDraft
	commentDrafts map[reviewCommentDraftKey]string
	commentSerial uint64
	commentBatch  bool
	draggingLines map[reviewDiffKey]bool
	readKeys      []string
	prefLoaded    bool
	pendingPath   string
	preferSplit   bool
	reviewWidth   float32
	contents      map[reviewDiffKey]*reviewContentEntry
	contentOrder  []reviewDiffKey
	views         map[reviewDiffKey]*reviewDiffView
	viewOrder     []reviewDiffKey
	// 已挂载的卡片正文不参与缓存淘汰。
	mountedBodies map[reviewDiffKey]int
	owner         *chatState
	requestGen    uint64
	threadID      string
	turnID        string
	loading       bool
	err           string
	data          ThreadDiff
	files         []git.FileDiff
	collapsed     map[string]bool
	// expandedDeferred 缓存大文件延迟补丁点开后的展开结果，键为文件路径（见 expandDeferredDiffFile）。
	expandedDeferred map[string]git.FileDiff
	// expandingDeferred 记录正在后台展开的大文件，重复点开只排队一次解析。
	expandingDeferred map[string]bool
	// expandedLarge 记录用户显式展开过的大文件（超过 diffLargeFileLineThreshold 行），跨轮次保留。
	expandedLarge map[string]bool
	turnMenuOpen  bool
	// worktreePath 是加载这批改动时识别到的 AI 自建 worktree；
	// 非空表示改动取自那个 worktree（见 ai_worktree.go）。
	worktreePath string
	// worktreeResolved 表示当前这批改动已确认过自建 worktree 的归属：
	// 首次从「没有 worktree」变成「有 worktree」时只重取一次改动，
	// 之后只认非空路径之间的切换，识别短暂返回空串不触发重取。
	worktreeResolved bool

	prReviewEvent    string
	prReviewNumber   int
	prReviewErr      string
	prReviewBody     string
	prApproveConfirm int

	// prAIBusy 是正在生成 AI 审查草稿的 PR 编号，0 表示空闲。
	prAIBusy int
	// prAIErr 与 prAIErrNumber 是最近一次 AI 审查的错误及所属 PR。
	prAIErr       string
	prAIErrNumber int
	// prAIAuto 表示本会话是该 PR 的 AI 审查会话，回合结束时自动导入。
	prAIAuto bool

	// cardOpen 记录用户显式开合过的改动卡片，键为文件路径；未记录的默认折叠。
	cardOpen map[string]bool
	// scrolledPath 是卡片列表最近一次滚到的选中文件，选中文件从外部变化时据此滚动。
	scrolledPath string
	// gitDetail 非空时「未提交」范围改为显示该文件的逐行暂存或冲突解决。
	gitDetail string
	// gitSig 是最近一次看到的 Git 改动路径签名（见 reviewGitSyncPaths）。
	gitSig     string
	gitSigSeen bool
	// sessionFiles 缓存当前线程「会话」范围的改动文件路径集合，供「全部」视图标记本线程圆点。
	sessionFiles map[string]bool
}

func getDiffPanelState(s *chatState) *diffPanelState {
	if s == nil {
		return nil
	}
	slot := inspectorSession(s)
	if slot == nil {
		return nil
	}
	diffPanelMu.Lock()
	defer diffPanelMu.Unlock()
	diffPanelStates[s] = slot.Review
	return slot.Review
}

// IsOpen 返回改动视图（已合并入 Git Tab）当前是否展开。
func (st *diffPanelState) IsOpen() bool {
	if st == nil {
		return false
	}
	return inspectorPaneOpen(st.owner, sidePaneGitID)
}

func gitPaneCurrentScopeLocked(dp *diffPanelState) string {
	if dp == nil || dp.scope == "" {
		return "all"
	}
	return reviewScope(dp.scope)
}

func gitPaneCurrentScope(dp *diffPanelState) string {
	if dp == nil {
		return "all"
	}
	diffPanelMu.Lock()
	scope := gitPaneCurrentScopeLocked(dp)
	diffPanelMu.Unlock()
	return scope
}

// toggleDiffPanel 切换 Git Tab 到「本轮」范围；已在 Git Tab 且范围为本轮时关闭右栏。
func (s *chatState) toggleDiffPanel() {
	s.toggleGitTabScope("turn")
}

func (s *chatState) toggleGitTabScope(targetScope string) {
	if s == nil {
		return
	}
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}
	targetScope = reviewScope(targetScope)
	if inspectorPaneOpen(s, sidePaneGitID) && gitPaneCurrentScope(dp) == targetScope {
		inspectorClose(s)
		invalidateGitPaneArea(s, "pane")
		return
	}
	diffPanelMu.Lock()
	scopeChanged := gitPaneCurrentScopeLocked(dp) != targetScope
	dp.scope = targetScope
	diffPanelMu.Unlock()
	if inspectorSelect(s, sidePaneGitID, false) {
		s.mu.Lock()
		tid := s.selectedThreadID
		s.mu.Unlock()
		diffPanelMu.Lock()
		needLoad := scopeChanged || dp.threadID != tid || dp.requestGen == 0
		diffPanelMu.Unlock()
		if needLoad {
			s.loadDiff(tid, "")
		}
	}
	invalidateGitPaneArea(s, "pane")
}

// cancelDiffLoad 让进行中的差异/审阅加载失效并复位 loading 状态；过期回包到达时会因 requestGen 不匹配而丢弃。
func (s *chatState) cancelDiffLoad(dp *diffPanelState) {
	if dp == nil {
		return
	}
	diffPanelMu.Lock()
	dp.requestGen++
	dp.loading = false
	diffPanelMu.Unlock()
	if s != nil {
		invalidateGitPaneArea(s, "pane")
	}
}

// loadDiff 在后台异步加载指定会话或轮次的代码差异。
func (s *chatState) loadDiff(threadID, turnID string) {
	if s == nil {
		return
	}
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}

	if client, ok := s.client.(reviewClient); ok {
		s.loadReview(dp, client, threadID, turnID)
		return
	}

	diffPanelMu.Lock()
	dp.requestGen++
	gen := dp.requestGen
	dp.threadID = threadID
	dp.turnID = turnID
	if threadID == "" {
		dp.loading = false
		dp.err = ""
		dp.data = ThreadDiff{}
		dp.files = nil
		dp.worktreePath = ""
		dp.worktreeResolved = false
		dp.sessionFiles = nil
		diffPanelMu.Unlock()
		invalidateGitPaneArea(s, "pane")
		return
	}
	dp.loading = true
	dp.err = ""
	diffPanelMu.Unlock()
	invalidateGitPaneArea(s, "pane")

	go func(tid, turn string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		data, err := s.client.Diff(ctx, tid, turn)
		// 会话实际在 AI 自建的 worktree 里干活时，整个会话的改动改从那个 worktree 的根目录取。
		worktreePath := s.aiWorktreeFor(ctx, tid).Path
		if worktreePath != "" && turn == "" {
			if text, worktreeErr := aiWorktreeWorkingDiff(ctx, worktreePath); worktreeErr == nil {
				data.Diff = text
				data.FailureReason = ""
				data.Truncated = false
				err = nil
			}
		}

		var files []git.FileDiff
		var parseErr error
		if err == nil && data.Diff != "" {
			files, parseErr = git.ParseUnifiedDiff([]byte(data.Diff))
		}

		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		if dp.requestGen != gen || dp.threadID != tid || dp.turnID != turn {
			return
		}
		dp.loading = false
		dp.worktreePath = worktreePath
		// 识别出非空路径才意味着改动归属已确认；空串可能只是识别暂时给不出结论，
		// 留 false 让下一帧再看一次，但最多只看一次（见 diffWorktreeReloadNeeded）。
		dp.worktreeResolved = worktreePath != ""
		// 新一批改动到货，之前点开的大文件展开结果可能已过期，一并作废
		dp.expandedDeferred = nil
		dp.expandingDeferred = nil
		if err != nil {
			dp.err = err.Error()
			dp.data = ThreadDiff{}
			dp.files = nil
		} else if parseErr != nil {
			dp.err = locale.T("gitDiffParseFailed", "err", parseErr.Error())
			dp.data = data
			dp.files = nil
		} else {
			dp.err = ""
			dp.data = data
			// 加载阶段补齐增删统计。
			prefillDiffStats(files)
			dp.files = files
		}
		invalidateGitPaneArea(s, "pane")
	}(threadID, turnID)
}

// diffWorktreeReloadNeeded 判断识别出的 AI 自建 worktree 是否值得重取一次改动。
// 识别可能短暂给出空串（后台识别还没结论），此时沿用上次的加载结果；
// 只有从「已知非空」变成另一个非空路径才重取；首次从空变成非空时重取一次并记已确认，
// 避免空串与同一路径交替时反复取数。
func diffWorktreeReloadNeeded(loadedWorktree string, resolved bool, current string) (reload, nextResolved bool) {
	if current == "" {
		return false, resolved
	}
	if loadedWorktree == "" {
		if resolved {
			// 已经为这次识别重取过，不再重复取数
			return false, true
		}
		return true, true
	}
	if current != loadedWorktree {
		return true, true
	}
	return false, true
}

// renderDiffPanel 渲染右侧代码改动面板。
func renderDiffPanel(s *chatState) {
	renderDiffPanelWithHeader(s, true)
}

// renderDiffPanelBody 渲染供 Git Tab 复用的改动正文（modern 客户端不含外层范围选择器，由 Git Tab 过滤条承载）。
func renderDiffPanelBody(s *chatState) {
	renderDiffPanelWithHeader(s, false)
}

func renderDiffPanelWithHeader(s *chatState, showHeader bool) {
	if s == nil {
		return
	}
	bindGitPaneUIContext(s, ui.Current())
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}
	paneSig := gitPaneAreaSignal(s, "pane")
	if _, ok := s.client.(reviewClient); ok {
		if showHeader {
			inspectorFollowSurface(s, fileManagerThreadID(s), "review-follow-surface").Children(func() { renderReviewPanel(s, dp) })
			return
		}
		renderReviewPanelBody(s, dp)
		return
	}

	s.mu.Lock()
	initTid := s.selectedThreadID
	s.mu.Unlock()
	syncLegacyDiff := func() (threadID, turnID string, loading bool, errMsg string, data ThreadDiff, worktreePath string, files []git.FileDiff) {
		s.mu.Lock()
		selectedTid := s.selectedThreadID
		s.mu.Unlock()

		diffPanelMu.Lock()
		panelTid := dp.threadID
		loadedWorktree := dp.worktreePath
		worktreeResolved := dp.worktreeResolved
		panelTurn := dp.turnID
		needReload := selectedTid != "" && selectedTid != panelTid && !dp.loading
		if selectedTid == "" && panelTid != "" {
			dp.threadID = ""
			dp.turnID = ""
			dp.worktreePath = ""
			dp.worktreeResolved = false
			dp.data = ThreadDiff{}
			dp.files = nil
		}
		panelLoading := dp.loading
		diffPanelMu.Unlock()

		if needReload {
			s.loadDiff(selectedTid, "")
		} else if !panelLoading && panelTid != "" {
			reloadWorktree, resolvedWorktree := diffWorktreeReloadNeeded(loadedWorktree, worktreeResolved, s.aiWorktreePath(panelTid))
			if reloadWorktree {
				diffPanelMu.Lock()
				stillCurrent := !dp.loading && dp.threadID == panelTid && dp.turnID == panelTurn
				if stillCurrent {
					dp.worktreeResolved = resolvedWorktree
				}
				diffPanelMu.Unlock()
				if stillCurrent {
					s.loadDiff(panelTid, panelTurn)
				}
			}
		}

		diffPanelMu.Lock()
		threadID = dp.threadID
		turnID = dp.turnID
		loading = dp.loading
		errMsg = dp.err
		data = dp.data
		worktreePath = dp.worktreePath
		files = dp.files
		diffPanelMu.Unlock()
		return
	}

	inspectorFollowSurface(s, initTid, "diff-panel-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(ThemeWindowBg()), style.BorderColor(ThemeBorder()), style.BorderWidth(0, 0, 0, Hairline)).
		Children(func() {
			threadID, turnID, _, _, data, _, _ := syncLegacyDiff()
			renderDiffHeader(s, dp, threadID, turnID, data, false)

			ui.Dynamic(func() {
				paneSig.Get()
				threadID, turnID, loading, errMsg, data, worktreePath, files := syncLegacyDiff()
				viewState := diffPanelViewState(loading, errMsg, len(files))
				showStatus := threadID == "" || viewState != "files" || data.FailureReason != ""

				renderDiffWorktreeNotice(worktreePath, turnID)

				if showStatus {
					ui.ScrollView().Key("diff-scroll").
						Style(style.Grow(1), style.Width(style.Fill), style.Padding(Space4, Space4)).
						Children(func() {
							if threadID == "" {
								renderDiffEmptyState()
								return
							}
							switch viewState {
							case "loading":
								LoadingIndicator("diff-loading-row", locale.T("gitDiffLoading"), IconSM).Style(style.Margin(style.AutoMargin))
								return
							case "error":
								renderDiffStatusState("diff-error-state", IconOctagonAlert(),
									locale.T("gitDiffLoadError"), errMsg, func() {
										s.loadDiff(threadID, turnID)
									})
								return
							case "not-git":
								renderDiffStatusState("diff-not-git-state", IconGitBranch(),
									locale.T("gitNotGitRepo"), locale.T("gitDiffInitHint"), nil)
								return
							}
							if data.FailureReason != "" {
								ui.Row().Key("diff-failure-row").
									Style(style.Padding(Space3, Space4), style.Radius(RadiusMD), style.Background(ThemeHover())).
									Children(func() {
										ui.Text(data.FailureReason).
											Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
									})
								return
							}
							renderDiffEmptyState()
						})
					return
				}

				ui.List(files, diffRowFilePath, func(f git.FileDiff, _ ui.ListRow) {
					renderLegacyDiffFile(s, dp, f)
				}).Key("diff-rows").
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space4, Space4))

				if data.Truncated {
					ui.Row().Key("diff-truncated-banner").
						Style(style.Padding(Space3, Space4), style.Radius(RadiusSM), style.Background(ThemeWarning().Alpha(0.12)), style.Margin(0, Space4, Space3, Space4)).
						Children(func() {
							ui.Text(locale.T("gitDiffTruncated")).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeWarning()))
						})
				}
			})
		})
}

// diffPanelViewState 把加载状态、错误文本与文件数量归约为面板的主视图状态。
// 错误文本里带 “not a git repository” 或 “不是 Git 仓库 / 非 Git” 时视为非 Git 工作区，
// 与真实的读取失败区分开，避免把“没有改动”和“无法读取改动”混为一谈。
func diffPanelViewState(loading bool, err string, fileCount int) string {
	if err != "" {
		lower := strings.ToLower(err)
		if strings.Contains(lower, "not a git repository") ||
			strings.Contains(err, "不是 Git 仓库") ||
			strings.Contains(err, "非 Git") {
			return "not-git"
		}
		return "error"
	}
	if fileCount == 0 {
		if loading {
			return "loading"
		}
		return "empty"
	}
	return "files"
}

// renderDiffEmptyState 渲染无改动文件时的图文空态卡片：文档搜索图标 + 标题 + 灰色副标题，
// 颜色与字号复用主题 token。
func renderDiffEmptyState() {
	renderDiffStatusState("diff-empty-box", iconFileSearch, locale.T("gitDiffEmpty"), "", nil)
}

// renderDiffStatusState 渲染居中的状态卡片：图标 + 标题 + 次要色副标题，
// onRetry 非 nil 时在下方追加“重试”按钮，复用标题栏刷新所用的 loadDiff。
// 加载、错误、非 Git 与空态共用同一套布局。
func renderDiffStatusState(key string, icon *ui.SVG, title, subtitle string, onRetry func()) {
	var action func()
	if onRetry != nil {
		action = func() {
			Button(ButtonOpts{Key: key + "-retry", Text: locale.T("commonRetry"), Variant: ButtonSecondary, OnClick: onRetry})
		}
	}
	if onRetry != nil && subtitle != "" {
		title = subtitle
	}
	EmptyState(EmptyStateProps{Key: key, Icon: icon, Title: title, Action: action}).
		Style(style.Align(style.Center), style.Justify(style.Center), style.Margin(style.AutoMargin))
}

// renderDiffHeader 渲染顶部标题栏：左侧范围（或旧接口的轮次），右侧评论、刷新与更多。
func renderDiffHeader(s *chatState, dp *diffPanelState, threadID, turnID string, data ThreadDiff, loading bool) {
	_, modern := s.client.(reviewClient)
	ui.Row().Key("diff-panel-header").
		Style(style.Width(style.Fill), style.Height(diffHeaderHeight), style.NoShrink(true), style.Padding(0, Space2, 0, Space3), style.BorderColor(ThemeBorder()), style.Align(style.Center), style.Gap(Space1), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			if modern {
				renderReviewScope(s, dp)
			} else {
				renderDiffTurnSelector(s, dp, data, turnID)
			}
			ui.Spacer()
			renderDiffHeaderActions(s, dp, threadID, turnID, data, loading, modern)
		})
}

func renderDiffHeaderActions(s *chatState, dp *diffPanelState, threadID, turnID string, data ThreadDiff, loading, modern bool) {
	paneSig := gitPaneAreaSignal(s, "pane")
	if modern {
		ui.Dynamic(func() {
			if s != nil {
				paneSig.Get()
			}
			renderReviewCommentsAction(s, dp, threadID)
		})
	}
	isLoading := func() bool {
		if s != nil {
			paneSig.Get()
		}
		diffPanelMu.Lock()
		ld := dp.loading
		diffPanelMu.Unlock()
		return ld || loading
	}
	refresh := ui.ButtonBase().Key("diff-refresh-btn").
		Label(locale.T("gitRefresh")).
		Tooltip(locale.T("gitRefreshChanges")).
		Disabled(isLoading).
		Style(style.Dynamic(func() style.Attr {
			off := isLoading()
			st := style.Of(
				style.Width(ControlSM),
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Justify(style.Center),
				style.Align(style.Center),
			)
			still := reduceMotion()
			if !still {
				st = style.Of(st, motionStyle(buttonMotionStyle))
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
			}
			if !off {
				st = style.Of(st, style.Hover(style.Background(ThemeHover())))
				if !still {
					st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
				}
			}
			return st
		}))
	refresh.OnClick(func() {
		diffPanelMu.Lock()
		tid, curTurn := dp.threadID, dp.turnID
		diffPanelMu.Unlock()
		if tid == "" {
			tid, curTurn = threadID, turnID
		}
		s.loadDiff(tid, curTurn)
	})
	refresh.Children(func() {
		ui.Dynamic(func() {
			if isLoading() {
				renderGitSyncSpin()
				return
			}
			ui.Icon(IconRefreshCw()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
		})
	})
	if modern {
		IconButton(IconButtonProps{Key: "diff-more-btn", Icon: IconMoreHorizontal(), Label: locale.T("gitDiffMoreActions"), Variant: ButtonGhost, Size: ControlSM}).Menu(func(m *ui.Menu) {
			diffPanelMu.Lock()
			tid, curTurn := dp.threadID, dp.turnID
			d := dp.data
			diffPanelMu.Unlock()
			if tid == "" {
				tid, curTurn, d = threadID, turnID, data
			}
			renderReviewHeaderMenu(m, s, dp, tid, d, curTurn)
		})
	}
}

// renderDiffWorktreeNotice 在会话的 AI 在自建 worktree 里干活时，指明改动取自哪个目录。
// 整个会话的改动直接取自那个 worktree（见 loadDiff）；单轮改动仍来自会话记录的改动，不含该处。
func renderDiffWorktreeNotice(worktreePath, turnID string) {
	if worktreePath == "" {
		return
	}
	text := locale.T("gitDiffWorktreeNotice", "name", filepath.Base(worktreePath))
	if turnID != "" {
		text = locale.T("gitDiffWorktreeTurnNotice", "name", filepath.Base(worktreePath))
	}
	ui.Row().Key("diff-worktree-notice").
		Style(style.Width(style.Fill), style.Padding(0, Space4, Space3, Space4)).
		Children(func() {
			ui.Text(text).
				Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true)).
				Tooltip(worktreePath)
		})
}

// renderDiffTurnSelector 渲染轮次选择 Popover。
func renderDiffTurnSelector(s *chatState, dp *diffPanelState, data ThreadDiff, currentTurnID string) {
	paneSig := gitPaneAreaSignal(s, "pane")
	c := ui.Current()
	_, modern := s.client.(reviewClient)
	turnMenuSig := ui.NewSignal(false)
	curTitleSig := ui.NewSignal(locale.T("gitDiffWholeChat"))
	curTurnSig := ui.NewSignal(currentTurnID)
	type turnListItem struct {
		turnID string
		index  int
	}
	turnsSig := ui.NewSignalFunc([]turnListItem(nil), slices.Equal)

	syncTurnMenu := func() {
		diffPanelMu.Lock()
		d := dp.data
		curTurn := dp.turnID
		open := dp.turnMenuOpen
		diffPanelMu.Unlock()
		if len(d.Turns) == 0 && len(data.Turns) > 0 {
			d = data
		}
		if curTurn == "" {
			curTurn = currentTurnID
		}
		var changed []turnListItem
		for _, t := range d.Turns {
			if t.HasChanges {
				changed = append(changed, turnListItem{turnID: t.TurnID, index: t.Index})
			}
		}
		title := locale.T("gitDiffWholeChat")
		if modern && len(changed) > 0 {
			title = locale.T("gitDiffTurnN", "n", changed[len(changed)-1].index+1)
		}
		if curTurn != "" {
			for _, t := range changed {
				if t.turnID == curTurn {
					title = locale.T("gitDiffTurnN", "n", t.index+1)
					break
				}
			}
		}
		turnsSig.Set(changed)
		curTitleSig.Set(title)
		curTurnSig.Set(curTurn)
		if turnMenuSig.Peek() != open {
			turnMenuSig.Set(open)
		}
	}
	if s != nil {
		ui.Watch(paneSig.Get, func(_, _ uint64) { syncTurnMenu() })
	}
	ui.Watch(turnMenuSig.Get, func(v, _ bool) {
		diffPanelMu.Lock()
		dp.turnMenuOpen = v
		diffPanelMu.Unlock()
	})

	if modern && len(turnsSig.Peek()) == 0 {
		return
	}

	trigger := ui.ButtonBase().Key("diff-turn-trigger").
		Label(curTitleSig.Get).
		Tooltip(locale.T("gitDiffSelectTurn")).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(style.Padding(Space0, Space3), style.Radius(RadiusSM), style.Background(ThemeHover()))
			if !reduceMotion() {
				st = style.Of(st, motionStyle(buttonMotionStyle))
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
				st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
			}
			return st
		})).
		OnClick(func() {
			next := !turnMenuSig.Peek()
			turnMenuSig.Set(next)
			invalidateGitPaneArea(s, "pane")
		})
	trigger.Children(func() {
		ui.Row().Key("diff-turn-trigger-content").
			Style(style.Gap(Space1), style.Align(style.Center)).
			Children(func() {
				ui.Text(curTitleSig.Get).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
				ui.Icon(IconChevronDown()).
					Style(style.Width(diffTurnChevronSize), style.Height(diffTurnChevronSize), style.TextColor(ThemeSecondaryText()))
			})
	})

	background := ThemeSurfacePopover()
	native := flyoutHostWindow(c) != nil
	appFlyoutPopover("diff-turn-popover", trigger, turnMenuSig, func() {
		turnMenuSig.Set(false)
	}, appFlyoutProps{Width: int(diffTurnMenuMinWidth), Background: &background}, func() {
		card := ui.Column().Key("diff-turn-menu")
		if !native {
			card = popoverCard(card)
		}
		card.Style(
			style.Gap(Space0),
			style.Padding(Space1),
			style.MinWidth(diffTurnMenuMinWidth),
		).Children(func() {
			allLabel := locale.T("gitDiffWholeChat")
			if modern {
				allLabel = locale.T("gitScopeTurn")
			}
			allBtn := ui.ButtonBase().Key("diff-turn-opt-all").
				Label(allLabel).
				Style(style.Dynamic(func() style.Attr {
					st := style.Of(style.Padding(Space1, Space3), style.Radius(RadiusXS), style.Width(style.Fill))
					if curTurnSig.Get() == "" {
						st = style.Of(st, style.Background(ThemeSelected()))
					} else {
						st = style.Of(st, style.Hover(style.Background(ThemeHover())))
					}
					return st
				})).
				OnClick(func() {
					inspectorFollowPause(s, "")
					closeAppFlyoutPopover(c, "diff-turn-popover")
					turnMenuSig.Set(false)
					invalidateGitPaneArea(s, "pane")
					s.loadDiff(dp.threadID, "")
				})
			allBtn.Children(func() {
				ui.Text(allLabel).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
			})

			ui.For(turnsSig, func(t turnListItem) string { return t.turnID }, func(t turnListItem) {
				turnItem := t
				turnTitle := locale.T("gitDiffTurnN", "n", turnItem.index+1)
				optBtn := ui.ButtonBase().Key("diff-turn-opt-" + turnItem.turnID).
					Label(turnTitle).
					Style(style.Dynamic(func() style.Attr {
						st := style.Of(style.Padding(Space1, Space3), style.Radius(RadiusXS), style.Width(style.Fill))
						if curTurnSig.Get() == turnItem.turnID {
							st = style.Of(st, style.Background(ThemeSelected()))
						} else {
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						}
						return st
					})).
					OnClick(func() {
						inspectorFollowPause(s, "")
						closeAppFlyoutPopover(c, "diff-turn-popover")
						turnMenuSig.Set(false)
						invalidateGitPaneArea(s, "pane")
						s.loadDiff(dp.threadID, turnItem.turnID)
					})
				optBtn.Children(func() {
					ui.Text(turnTitle).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
				})
			})
		})
	})
}

// expandDeferredDiffFile 在后台展开延迟解析的大文件补丁，把结果记到面板状态的缓存里，
// 下一帧就能渲染出真实的行内容；解析失败时保留占位行。
// 同一文件重复点开（或事件重放）只排队一次解析。
func expandDeferredDiffFile(s *chatState, dp *diffPanelState, filePath string, file git.FileDiff) {
	if s == nil || dp == nil || filePath == "" {
		return
	}

	diffPanelMu.Lock()
	if _, done := dp.expandedDeferred[filePath]; done {
		diffPanelMu.Unlock()
		return
	}
	if dp.expandingDeferred == nil {
		dp.expandingDeferred = make(map[string]bool)
	}
	if dp.expandingDeferred[filePath] {
		diffPanelMu.Unlock()
		return
	}
	dp.expandingDeferred[filePath] = true
	gen := dp.requestGen
	diffPanelMu.Unlock()

	go func() {
		expanded, err := git.ExpandDeferred(file)
		diffPanelMu.Lock()
		if dp.requestGen != gen {
			diffPanelMu.Unlock()
			return
		}
		delete(dp.expandingDeferred, filePath)
		if err != nil {
			diffPanelMu.Unlock()
			return
		}
		if dp.expandedDeferred == nil {
			dp.expandedDeferred = make(map[string]git.FileDiff)
		}
		dp.expandedDeferred[filePath] = expanded
		if len(dp.expandedDeferred) > reviewDiffCacheLimit {
			for path := range dp.expandedDeferred {
				if path != filePath {
					delete(dp.expandedDeferred, path)
					break
				}
			}
		}
		// 用户是主动点开这个文件的：记进显式展开集合，
		// 免得展开后立刻又被「大文件默认折叠」收起来
		if dp.expandedLarge == nil {
			dp.expandedLarge = make(map[string]bool)
		}
		dp.expandedLarge[filePath] = true
		diffPanelMu.Unlock()
		invalidateGitPaneArea(s, "pane")
	}()
}
