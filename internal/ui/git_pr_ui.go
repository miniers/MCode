package mcodeui

import (
	"context"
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

// PR 只读查看弹窗：左列是当前仓库开放的 PR/MR 列表，右侧是选中项的详情。
// 浏览之外支持批准、要求修改和合并。

const (
	// gitPRListLimit 是一次读取的 PR/MR 条数上限。
	gitPRListLimit = 30
	// gitPRDialogWidth 是弹窗卡片的宽度；窗口更窄时按窗口宽度收缩。
	gitPRDialogWidth float32 = 1040
	// gitPRListPaneWidth 是左侧列表列宽度。
	gitPRListPaneWidth float32 = 280
	// gitPRConflictFilesShown 是详情里最多展开的冲突文件数，其余折叠成一行。
	gitPRConflictFilesShown = 8
)

// gitPRClient 是 PR 只读弹窗需要的后端能力，由 app.Client 实现。
// 这里用小接口加类型断言接入，不往 ui/client.go 的大接口上加方法。
type gitPRClient interface {
	// GitPRList 按查询条件列出会话所在仓库的 PR/MR。
	GitPRList(ctx context.Context, threadID string, q git.PRListQuery) ([]git.PRSummary, error)
	// GitPRDetail 读取单条 PR/MR 的详情。
	GitPRDetail(ctx context.Context, threadID string, number int) (git.PRDetail, error)
}

type gitPRActionClient interface {
	GitPRMerge(ctx context.Context, threadID string, number int, method string) error
}

// gitPRConflictClient 是预演冲突文件与创建冲突解决 worktree 需要的后端能力。
type gitPRConflictClient interface {
	GitPRConflicts(ctx context.Context, threadID string, number int, base string) ([]string, error)
	GitPRResolveWorktree(ctx context.Context, threadID string, number int, head, base string) (string, error)
	GitPRCleanupWorktree(ctx context.Context, threadID string, number int) (string, error)
}

// gitPRCheckoutClient 检出 PR 分支到独立 worktree。
type gitPRCheckoutClient interface {
	GitPRCheckoutWorktree(ctx context.Context, threadID string, number int, head string, crossRepo bool) (string, error)
}

// gitPRDefaultViewClient 按当前账号在仓库中的角色返回 PR 列表默认视图。
type gitPRDefaultViewClient interface {
	GitPRDefaultView(ctx context.Context, threadID string) string
}

// gitPRDialogState 是 PR 弹窗的状态，按 chatState 附加（与 chatFindStates 的做法一致）。
type gitPRDialogState struct {
	mu sync.Mutex

	open     bool
	threadID string // 列表所属会话，切换会话后弹窗作废

	listLoading  bool
	listErr      string
	prs          []git.PRSummary
	query        string
	view         string // 空值表示还没决定，拉取列表前由默认视图接口决定
	prState      string // 空值或 "open" 表示开放，另有 "merged" / "closed"
	filterAuthor string
	filterLabel  string
	filterBase   string
	hideDraft    bool
	filterOpen   bool
	authorOpts   []string
	labelOpts    []string
	baseOpts     []string

	selected          int    // 选中项编号，0 表示还没选
	tab               string // "" 表示概览，"changes" 表示改动
	detailLoading     bool
	detailErr         string
	detail            *git.PRDetail
	actionBusy        string
	actionErr         string
	mergeConfirm      string
	mergeMethod       string
	mergeMenuOpen     bool
	moreMenuOpen      bool
	statusDetailsOpen bool
	checksOpen        bool

	conflictNumber  int // 冲突结果对应的 PR 编号，0 表示没有结果
	conflictFiles   []string
	conflictLoading bool
	conflictErr     string

	listSeq     uint64 // 递增序号，丢弃过期的异步结果
	detailSeq   uint64
	conflictSeq uint64
}

func (st *gitPRDialogState) resetActions() {
	st.actionBusy, st.actionErr, st.mergeConfirm = "", "", ""
	st.mergeMenuOpen = false
	st.moreMenuOpen = false
}

// resetConflictsLocked 作废旧冲突结果；调用方需持有 st.mu。
func (st *gitPRDialogState) resetConflictsLocked() {
	st.conflictNumber = 0
	st.conflictFiles = nil
	st.conflictLoading = false
	st.conflictErr = ""
	st.conflictSeq++
}

var (
	gitPRDialogMu     sync.Mutex
	gitPRDialogStates = make(map[*chatState]*gitPRDialogState)
)

// getGitPRDialogState 取得或初始化指定会话的 PR 弹窗状态。
func getGitPRDialogState(s *chatState) *gitPRDialogState {
	gitPRDialogMu.Lock()
	defer gitPRDialogMu.Unlock()
	st, ok := gitPRDialogStates[s]
	if !ok {
		st = &gitPRDialogState{}
		gitPRDialogStates[s] = st
	}
	return st
}

// gitPRThreadID 返回当前选中的会话 ID。
func (s *chatState) gitPRThreadID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedThreadID
}

// prClient 从当前会话客户端里取出 PR 读取能力，客户端不支持时返回 false。
func (s *chatState) prClient() (gitPRClient, bool) {
	if s == nil || s.client == nil {
		return nil, false
	}
	client, ok := s.client.(gitPRClient)
	return client, ok
}

// openGitPRDialog 打开弹窗并异步读取开放 PR 列表。
func (s *chatState) openGitPRDialog() {
	if s == nil {
		return
	}
	st := getGitPRDialogState(s)
	threadID := s.gitPRThreadID()
	st.mu.Lock()
	st.open = true
	st.threadID = threadID
	st.prs = nil
	st.query = ""
	st.view = ""
	st.prState = ""
	st.filterAuthor = ""
	st.filterLabel = ""
	st.filterBase = ""
	st.hideDraft = false
	st.filterOpen = false
	st.authorOpts = nil
	st.labelOpts = nil
	st.baseOpts = nil
	st.selected = 0
	st.tab = ""
	st.detail = nil
	st.detailErr = ""
	st.detailLoading = false
	st.mergeMethod = "squash"
	st.statusDetailsOpen = false
	st.checksOpen = false
	st.resetActions()
	st.resetConflictsLocked()
	st.listErr = ""
	st.listSeq++
	st.detailSeq++
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")
	s.fetchGitPRList()
	openGitPRWindow(s)
}

// closeGitPRDialog 关闭 PR 独立窗口与状态，并丢弃在途请求的结果。
func (s *chatState) closeGitPRDialog() {
	if s == nil {
		return
	}
	s.resetGitPRDialogState()
	closeGitPRWindow()
	invalidateGitPaneArea(s, "pr")
}

// resetGitPRDialogState 清空 PR 窗口的会话状态与在途请求序号，不直接操作窗口句柄。
func (s *chatState) resetGitPRDialogState() {
	if s == nil {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	st.open = false
	st.listLoading = false
	st.detailLoading = false
	st.listErr = ""
	st.detailErr = ""
	st.query = ""
	st.view = ""
	st.prState = ""
	st.filterAuthor = ""
	st.filterLabel = ""
	st.filterBase = ""
	st.hideDraft = false
	st.filterOpen = false
	st.authorOpts = nil
	st.labelOpts = nil
	st.baseOpts = nil
	st.selected = 0
	st.tab = ""
	st.detail = nil
	st.statusDetailsOpen = false
	st.checksOpen = false
	st.resetActions()
	st.resetConflictsLocked()
	st.listSeq++
	st.detailSeq++
	st.mu.Unlock()
}

// refreshGitPRList 重新读取列表；弹窗没打开时什么也不做。
func (s *chatState) refreshGitPRList() {
	st := getGitPRDialogState(s)
	st.mu.Lock()
	open := st.open
	st.mu.Unlock()
	if !open {
		return
	}
	s.fetchGitPRList()
}

// fetchGitPRList 在后台读取开放 PR 列表；只保留最后一次请求的结果。
func (s *chatState) fetchGitPRList() {
	st := getGitPRDialogState(s)
	client, ok := s.prClient()
	if !ok {
		st.mu.Lock()
		st.listLoading = false
		st.listErr = locale.T("gitPRListUnsupported")
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
		return
	}

	threadID := s.gitPRThreadID()
	st.mu.Lock()
	st.listLoading = true
	st.listSeq++
	seq := st.listSeq
	view := st.view
	prState := st.prState
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")

	go func() {
		if view == "" {
			if dvc, ok := s.client.(gitPRDefaultViewClient); ok {
				view = dvc.GitPRDefaultView(context.Background(), threadID)
			}
			if view == "" {
				view = git.PRViewAll
			}
			st.mu.Lock()
			if st.listSeq != seq {
				// 弹窗已关闭或有更新的请求：丢弃这次结果。
				st.mu.Unlock()
				return
			}
			if st.view == "" {
				st.view = view
			} else {
				view = st.view
			}
			st.mu.Unlock()
		}

		prs, err := client.GitPRList(context.Background(), threadID, git.PRListQuery{
			View:  view,
			State: prState,
			Limit: gitPRListLimit,
		})
		st.mu.Lock()
		if st.listSeq != seq {
			// 弹窗已关闭或有更新的请求：丢弃这次结果。
			st.mu.Unlock()
			return
		}
		st.listLoading = false
		autoSelect := 0
		if err != nil {
			st.listErr = locale.T("gitPRListFailed", "err", err.Error())
		} else {
			st.prs = prs
			st.listErr = ""
			st.authorOpts, st.labelOpts, st.baseOpts = collectGitPRFilterOptions(prs)
			// 刷新后选中项已不在列表里，清掉右侧详情。
			found := false
			for _, pr := range prs {
				if pr.Number == st.selected {
					found = true
					break
				}
			}
			if !found {
				st.selected = 0
				st.tab = ""
				st.detail = nil
				st.detailErr = ""
				st.detailLoading = false
				st.statusDetailsOpen = false
				st.checksOpen = false
				st.detailSeq++
				st.resetActions()
				st.resetConflictsLocked()
			}
			// 列表加载完成时没有选中项就自动选中第一条，只在这里做一次。
			if st.selected == 0 && len(prs) > 0 {
				autoSelect = prs[0].Number
			}
		}
		st.mu.Unlock()
		if autoSelect > 0 {
			s.selectGitPR(autoSelect)
			return
		}
		invalidateGitPaneArea(s, "pr")
	}()
}

// selectGitPR 选中一条 PR 并异步读取详情。
func (s *chatState) selectGitPR(number int) {
	if s == nil || number <= 0 {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	if !st.open {
		st.mu.Unlock()
		return
	}
	st.selected = number
	st.tab = ""
	st.detail = nil
	st.detailErr = ""
	st.detailLoading = true
	st.statusDetailsOpen = false
	st.checksOpen = false
	st.resetActions()
	st.resetConflictsLocked()
	st.detailSeq++
	seq := st.detailSeq
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")
	s.fetchGitPRDetail(number, seq)
}

func gitPRActionsVisible(detail git.PRDetail) bool {
	state := strings.ToLower(strings.TrimSpace(detail.State))
	return state == "open" || state == "opened" || state == "draft"
}

func gitPRMergeBlocked(detail git.PRDetail) bool {
	return strings.EqualFold(strings.TrimSpace(detail.Mergeable), "CONFLICTING")
}

func gitPRSuccessToast(kind string) string {
	switch kind {
	case "approve":
		return locale.T("gitPRApproved")
	case "comment":
		return locale.T("gitPRCommentSubmitted")
	case "request-changes":
		return locale.T("gitPRChangesRequestedDone")
	case "merge":
		return locale.T("gitPRMerged")
	default:
		return ""
	}
}

func (s *chatState) runGitPRAction(kind, method string) {
	client, ok := s.client.(gitPRActionClient)
	if !ok {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	if !st.open || st.selected == 0 || st.detail == nil || st.actionBusy != "" || !gitPRActionsVisible(*st.detail) || kind != "merge" || method == "" || gitPRMergeBlocked(*st.detail) {
		st.mu.Unlock()
		return
	}
	number, threadID, seq := st.selected, st.threadID, st.detailSeq
	st.actionBusy, st.actionErr = kind, ""
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")
	go func() {
		var cleanupCh chan struct{}
		err := client.GitPRMerge(context.Background(), threadID, number, method)
		if cleanup, ok := s.client.(gitPRConflictClient); err == nil && ok {
			cleanupCh = make(chan struct{})
			go func() {
				<-cleanupCh
				reason, err := cleanup.GitPRCleanupWorktree(context.Background(), threadID, number)
				if err != nil {
					s.setToast(err.Error())
				} else if reason != "" {
					s.setToast(locale.T("gitPRWorktreeKept", "number", number, "reason", reason))
				}
			}()
		}
		st.mu.Lock()
		if !st.open || st.detailSeq != seq || st.selected != number {
			st.mu.Unlock()
			if cleanupCh != nil {
				close(cleanupCh)
			}
			return
		}
		st.actionBusy = ""
		if err != nil {
			st.actionErr = err.Error()
			st.mu.Unlock()
			if cleanupCh != nil {
				close(cleanupCh)
			}
			invalidateGitPaneArea(s, "pr")
			return
		}
		st.resetActions()
		st.detailLoading = true
		st.detailSeq++
		seq = st.detailSeq
		st.mu.Unlock()
		if msg := gitPRSuccessToast(kind); msg != "" {
			s.setToast(msg)
		}
		if cleanupCh != nil {
			close(cleanupCh)
		}
		invalidateGitPaneArea(s, "pr")
		s.fetchGitPRDetail(number, seq)
		s.fetchGitPRList()
		s.gitChanged(threadID)
	}()
}

// runGitPRResolve 在独立 worktree 里解决冲突，并切到新建的会话。
func (s *chatState) runGitPRResolve() {
	client, ok := s.client.(gitPRConflictClient)
	if !ok {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	if !st.open || st.selected == 0 || st.detail == nil || st.actionBusy != "" || !gitPRActionsVisible(*st.detail) || !gitPRMergeBlocked(*st.detail) || st.detail.CrossRepo {
		st.mu.Unlock()
		return
	}
	detail := *st.detail
	number, threadID, seq := st.selected, st.threadID, st.detailSeq
	st.actionBusy, st.actionErr = "resolve", ""
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")
	go func() {
		path, err := client.GitPRResolveWorktree(context.Background(), threadID, number, detail.HeadBranch, detail.BaseBranch)
		newID := ""
		if err == nil {
			prompt := fmt.Sprintf("这个 worktree 正在把 origin/%s 合并进 PR #%d 的分支 %s，出现了冲突。请逐个解决冲突文件，保持双方意图，跑相关测试，然后完成合并提交。不要推送。", detail.BaseBranch, number, detail.HeadBranch)
			newID, err = s.createGitPRThread(threadID, number, path, locale.T("gitPRResolveThreadTitle", "number", number), prompt)
		}
		s.finishGitPRThreadAction(st, seq, number, newID, err)
	}()
}

// runGitPRCheckout 把 PR 分支检出到独立 worktree，并切到新建的会话。
func (s *chatState) runGitPRCheckout() { s.runGitPRCheckoutThread("checkout") }

// GitPRAIReviewPrompt 是审查会话的首条消息，参数依次为 PR 编号、标题与三处 base 分支。
const GitPRAIReviewPrompt = `请审查 PR #%d「%s」。这个 worktree 已检出 PR 分支，base 是 origin/%s（需要时先 git fetch origin %s），用 git diff origin/%s...HEAD 查看改动，按需阅读相关代码。审查回答三件事：1）这个 PR 是否有必要（解决什么问题，是否已有实现或重复）；2）改动有什么真实问题（缺陷、安全、数据丢失、逻辑错误，不报风格）；3）能否合并。不要修改文件、不要提交、不要推送，也不要用 gh 或 glab 发表评论。最后输出一个 ` + "```" + `pr-review 代码块，内容是 JSON 对象：{"verdict":"merge|fix|comment|close","reason":"一句话：能否合并及理由","comments":[{"path":"仓库相对路径","line":新文件行号,"severity":"blocking|suggestion","headline":"一句话问题","impact":"不改的后果","fix":"具体改法","patch":"可选，unified diff 片段，最多 8 行"}]}。其中 merge=有必要、没有问题、可直接合并；fix=有必要，但有明确问题，应由我们让 agent 修好、复审后再合并；comment=问题涉及设计取舍或改动较大，需要作者修改；close=没有必要，不建议合并。severity=blocking 表示合并前必须解决，suggestion 表示可以不改。要求 headline 不超过 30 字，impact 和 fix 各一两句；line 必须落在 diff 改动范围内；最多 10 条；没有问题时 comments 输出 []。`

// runGitPRAIReview 检出 PR 分支，在新会话里让 agent 直接开始审查。
func (s *chatState) runGitPRAIReview() { s.runGitPRCheckoutThread("ai-review") }

// runGitPRCheckoutThread 检出 PR 分支到独立 worktree 并切到新会话；ai-review 额外发送审查指令。
func (s *chatState) runGitPRCheckoutThread(kind string) {
	client, ok := s.client.(gitPRCheckoutClient)
	if !ok {
		return
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	if !st.open || st.selected == 0 || st.detail == nil || st.actionBusy != "" || !gitPRActionsVisible(*st.detail) {
		st.mu.Unlock()
		return
	}
	detail := *st.detail
	number, threadID, seq := st.selected, st.threadID, st.detailSeq
	st.actionBusy, st.actionErr = kind, ""
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")
	go func() {
		path, err := client.GitPRCheckoutWorktree(context.Background(), threadID, number, detail.HeadBranch, detail.CrossRepo)
		newID := ""
		if err == nil {
			title, prompt := fmt.Sprintf("PR #%d", number), ""
			if kind == "ai-review" {
				title = locale.T("gitPRReviewThreadTitle", "number", number)
				prompt = fmt.Sprintf(GitPRAIReviewPrompt, number, detail.Title, detail.BaseBranch, detail.BaseBranch, detail.BaseBranch)
			}
			newID, err = s.createGitPRThread(threadID, number, path, title, prompt)
		}
		if !s.finishGitPRThreadAction(st, seq, number, newID, err) {
			return
		}
		// AI 审查会话建好后直接停在该 PR 的改动视图，回合结束时自动导入审查意见。
		if kind == "ai-review" && s.gitPRThreadID() == newID {
			openReviewPR(s, number)
			if dp := getDiffPanelState(s); dp != nil {
				diffPanelMu.Lock()
				dp.prAIAuto = true
				diffPanelMu.Unlock()
			}
		}
	}()
}

// finishGitPRThreadAction 处理 PR 新建会话后的弹窗收尾；只要 newID 非空就会保留会话并切入，错误改以 Toast 提示。
func (s *chatState) finishGitPRThreadAction(st *gitPRDialogState, seq uint64, number int, newID string, err error) bool {
	st.mu.Lock()
	if !st.open || st.detailSeq != seq || st.selected != number {
		open := st.open
		st.mu.Unlock()
		if newID != "" {
			s.notifyStaleGitPRThread(open, number, newID)
			if err != nil {
				s.setToast(err.Error())
			}
		}
		return false
	}
	st.actionBusy = ""
	if err != nil && newID == "" {
		st.actionErr = err.Error()
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
		return false
	}
	st.mu.Unlock()
	if newID != "" {
		s.closeGitPRDialog()
		s.selectThread(newID)
	}
	if err != nil {
		s.setToast(err.Error())
	}
	return newID != ""
}

// notifyStaleGitPRThread 处理新建 PR 会话完成时弹窗已关闭或切到别的 PR 的情况。
func (s *chatState) notifyStaleGitPRThread(open bool, number int, newID string) {
	if newID == "" {
		return
	}
	if !open {
		s.selectThread(newID)
		return
	}
	s.setToast(locale.T("gitPRChatCreated", "number", number))
}

// createGitPRThread 在 PR 所属项目新建普通会话，命名后切到 worktree，并按需发送首条消息。
func (s *chatState) createGitPRThread(threadID string, number int, path, title, prompt string) (string, error) {
	s.mu.Lock()
	th, ok := s.threadSnapshotLocked(threadID)
	s.mu.Unlock()
	if !ok || th.ProjectID == "" {
		return "", fmt.Errorf("%s", locale.T("gitPRProjectNotFound"))
	}
	opts := s.newThreadOptions(th.ProjectID)
	opts.Provisional = false
	id, err := s.client.CreateThreadWithOptions(context.Background(), th.ProjectID, opts)
	if err != nil {
		return "", err
	}
	if err := s.client.RenameThread(id, title); err != nil {
		_ = s.client.DeleteThread(id)
		return "", err
	}
	if err := s.client.GitSwitchWorktree(context.Background(), id, path); err != nil {
		_ = s.client.DeleteThread(id)
		return "", err
	}
	if prompt != "" {
		if _, err := s.client.Send(context.Background(), id, prompt); err != nil {
			// 会话已切入 PR worktree，删除会连带清理可能复用的 PR worktree 及其本地改动。
			_ = s.refreshProjectThreads(context.Background(), th.ProjectID)
			return id, fmt.Errorf("%s", locale.T("gitPRChatSendFailed", "err", err.Error()))
		}
	}
	// 让新会话出现在侧栏；列表刷新失败不影响已经切过去的会话。
	_ = s.refreshProjectThreads(context.Background(), th.ProjectID)
	return id, nil
}

// fetchGitPRDetail 在后台读取详情；序号变化后旧结果直接丢弃。
func (s *chatState) fetchGitPRDetail(number int, seq uint64) {
	st := getGitPRDialogState(s)
	client, ok := s.prClient()
	if !ok {
		st.mu.Lock()
		if st.detailSeq == seq {
			st.detailLoading = false
			st.detailErr = locale.T("gitPRDetailUnsupported")
		}
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
		return
	}

	threadID := s.gitPRThreadID()
	go func() {
		detail, err := client.GitPRDetail(context.Background(), threadID, number)
		st.mu.Lock()
		if st.detailSeq != seq {
			st.mu.Unlock()
			return
		}
		st.detailLoading = false
		needConflicts := false
		conflictBase := ""
		if err != nil {
			st.detailErr = locale.T("gitPRDetailFailed", "err", err.Error())
			st.resetConflictsLocked()
		} else {
			loaded := detail
			st.detail = &loaded
			st.detailErr = ""
			st.resetConflictsLocked()
			if gitPRMergeBlocked(loaded) {
				needConflicts = true
				conflictBase = loaded.BaseBranch
			}
		}
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
		if needConflicts {
			s.fetchGitPRConflicts(number, conflictBase, seq)
		}
	}()
}

// fetchGitPRConflicts 在后台预演合并冲突；编号或序号变化后旧结果直接丢弃。
func (s *chatState) fetchGitPRConflicts(number int, base string, detailSeq uint64) {
	st := getGitPRDialogState(s)
	client, ok := s.client.(gitPRConflictClient)
	if !ok {
		st.mu.Lock()
		if st.detailSeq == detailSeq && st.selected == number {
			st.conflictNumber = number
			st.conflictLoading = false
			st.conflictErr = locale.T("gitPRConflictsUnsupported")
		}
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
		return
	}

	threadID := s.gitPRThreadID()
	st.mu.Lock()
	if st.detailSeq != detailSeq || st.selected != number {
		st.mu.Unlock()
		return
	}
	st.conflictNumber = number
	st.conflictLoading = true
	st.conflictErr = ""
	st.conflictFiles = nil
	st.conflictSeq++
	seq := st.conflictSeq
	st.mu.Unlock()
	invalidateGitPaneArea(s, "pr")

	go func() {
		files, err := client.GitPRConflicts(context.Background(), threadID, number, base)
		st.mu.Lock()
		if st.conflictSeq != seq || st.detailSeq != detailSeq || st.selected != number || st.conflictNumber != number {
			st.mu.Unlock()
			return
		}
		st.conflictLoading = false
		if err != nil {
			st.conflictErr = err.Error()
		} else {
			st.conflictFiles = files
		}
		st.mu.Unlock()
		invalidateGitPaneArea(s, "pr")
	}()
}

// renderGitPRWindow 渲染 PR 独立窗口的内容。
func renderGitPRWindow(s *chatState) {
	if s == nil {
		return
	}
	c := ui.Current()
	s.bindUIContext(c)
	applyAppTheme()
	st := getGitPRDialogState(s)
	size := c.Size()
	contentH := func() float32 {
		return max(0, size.Get().Height-beeWindowStripHeight-2*Space5)
	}
	render := func() {
		ui.Column().Key("git-pr-window-root").
			Label(locale.T("gitPRWindow")).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.Height(style.Fill), style.Background(ThemeWindowBg()), style.Overflow(style.Clip))
			})).
			Children(func() {
				titleBar := c.TitleBar()
				ui.Row().Key("git-pr-window-strip").
					DragWindow().
					Style(style.Dynamic(func() style.Attr {
						stripLeading, stripTrailing := beeWindowStripInsets(titleBarGOOS, titleBar.Get())
						return style.Of(
							style.Width(style.Fill), style.Height(beeWindowStripHeight), style.Align(style.Center),
							style.Padding(0, stripTrailing, 0, stripLeading), style.Gap(Space2), style.BorderColor(ThemeBorder()),
							style.BorderWidth(0, 0, Hairline, 0),
						)
					})).
					Children(func() {
						ui.Text("Pull Request").
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
							}))
						ui.Spacer()
						IconButton(IconButtonProps{
							Key:     "modal-git-pr-refresh",
							Icon:    IconRefreshCw(),
							Label:   locale.T("gitRefresh"),
							Variant: ButtonGhost,
							Loading: func() bool {
								gitPaneAreaSignal(s, "pr").Get()
								st.mu.Lock()
								loading := st.listLoading
								st.mu.Unlock()
								return loading
							},
							OnClick: func() { s.refreshGitPRList() },
						})
					})

				ui.Column().Key("git-pr-window-body").
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space5)).
					Children(func() {
						ui.Row().Key("modal-git-pr-body").
							Label(locale.T("gitPRContentArea")).
							Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Start)).
							Children(func() {
								renderGitPRListPaneLive(s, st, contentH)
								ui.Column().Key("modal-git-pr-divider").
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.Width(Hairline), style.Height(contentH()), style.NoShrink(true), style.Background(ThemeHairline()))
									}))
								renderGitPRDetailPaneLive(s, st, contentH)
							})
					})
			})
	}
	ui.Show(func() bool {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		on := st.open
		st.mu.Unlock()
		return on
	}, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			s.closeGitPRDialog()
		})
		themedRoot(render)
	})
}

// renderGitPREmptyState 渲染没有开放 PR 时的空状态：图标、标题与创建入口。
func renderGitPREmptyState(s *chatState, threadID string) {
	repoURL := gitPRRemoteURL(s, threadID)
	tip := ""
	if repoURL == "" {
		tip = locale.T("gitNoRemoteURL")
	}
	ui.Column().Key("modal-git-pr-empty").Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		EmptyState(EmptyStateProps{
			Icon:  IconGitPullRequestCreate(),
			Title: locale.T("gitPRNoneOpen"),
			Action: func() {
				Button(ButtonOpts{
					Key:      "modal-git-pr-empty-create",
					Text:     locale.T("gitCreatePR"),
					Variant:  ButtonPrimary,
					Disabled: func() bool { return repoURL == "" },
					Tooltip:  tip,
					OnClick: func() {
						s.closeGitPRDialog()
						openGitPRCreateDialog(s, threadID)
					},
				})
			},
		})
	})
}

// gitPRRemoteURL 返回创建 PR 可用的远端仓库地址；优先用 Git 面板缓存的状态。
func gitPRRemoteURL(s *chatState, threadID string) string {
	if s == nil || threadID == "" {
		return ""
	}
	state := s.headerGitState(threadID)
	if ps := getGitPaneState(s); ps != nil && ps.threadID == threadID {
		ps.mu.Lock()
		if ps.state.WorkDir != "" {
			state = ps.state
		}
		ps.mu.Unlock()
	}
	return normalizeGitRemoteURL(state.RemoteURL)
}

type gitPRListSnap struct {
	prs          []git.PRSummary
	loading      bool
	errText      string
	threadID     string
	view         string
	prState      string
	filterAuthor string
	filterLabel  string
	filterBase   string
	hideDraft    bool
}

func gitPRListSnapEqual(a, b gitPRListSnap) bool {
	if a.loading != b.loading || a.errText != b.errText || a.threadID != b.threadID ||
		a.view != b.view || a.prState != b.prState || a.filterAuthor != b.filterAuthor ||
		a.filterLabel != b.filterLabel || a.filterBase != b.filterBase || a.hideDraft != b.hideDraft {
		return false
	}
	return slices.EqualFunc(a.prs, b.prs, func(x, y git.PRSummary) bool {
		return x.Number == y.Number &&
			x.Title == y.Title &&
			x.State == y.State &&
			x.IsDraft == y.IsDraft &&
			x.Author == y.Author &&
			x.HeadBranch == y.HeadBranch &&
			x.BaseBranch == y.BaseBranch &&
			x.URL == y.URL &&
			x.UpdatedAt.Equal(y.UpdatedAt) &&
			x.ReviewDecision == y.ReviewDecision &&
			x.ChecksState == y.ChecksState &&
			slices.Equal(x.Labels, y.Labels)
	})
}

type gitPRRowSpec struct {
	number         int
	title          string
	state          string
	isDraft        bool
	author         string
	updatedLabel   string
	checksState    string
	reviewDecision string
}

func makeGitPRRowSpec(pr git.PRSummary) gitPRRowSpec {
	return gitPRRowSpec{
		number:         pr.Number,
		title:          pr.Title,
		state:          pr.State,
		isDraft:        pr.IsDraft,
		author:         pr.Author,
		updatedLabel:   gitPRUpdatedLabel(pr.UpdatedAt),
		checksState:    pr.ChecksState,
		reviewDecision: pr.ReviewDecision,
	}
}

// renderGitPRListPaneLive 渲染响应式的 PR 左列，保持搜索框与筛选按钮锚点不随状态更新重建。
func renderGitPRListPaneLive(s *chatState, st *gitPRDialogState, contentHFn func() float32) {
	querySig := ui.NewSignal("")
	filterOpenSig := ui.NewSignal(false)
	if s != nil && st != nil {
		ui.Watch(func() uint64 {
			gitPaneAreaSignal(s, "pr").Get()
			return s.invalidateGen.Load()
		}, func(_, _ uint64) {
			st.mu.Lock()
			q, fOpen := st.query, st.filterOpen
			st.mu.Unlock()
			if querySig.Peek() != q {
				querySig.Set(q)
			}
			filterOpenSig.Set(fOpen)
		})
	}
	snapMemo := ui.NewMemoFunc(func() gitPRListSnap {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		snap := gitPRListSnap{
			prs:          append([]git.PRSummary(nil), st.prs...),
			loading:      st.listLoading,
			errText:      st.listErr,
			threadID:     st.threadID,
			view:         st.view,
			prState:      st.prState,
			filterAuthor: st.filterAuthor,
			filterLabel:  st.filterLabel,
			filterBase:   st.filterBase,
			hideDraft:    st.hideDraft,
		}
		st.mu.Unlock()
		return snap
	}, gitPRListSnapEqual)
	selectedMemo := ui.NewMemo(func() int {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		sel := st.selected
		st.mu.Unlock()
		return sel
	})
	isSelected := ui.NewSelector(selectedMemo)
	filteredSpecsMemo := ui.NewMemoFunc(func() []gitPRRowSpec {
		snap := snapMemo.Get()
		filtered := filterGitPRs(snap.prs, gitPRFilter{
			Query:     querySig.Get(),
			Author:    snap.filterAuthor,
			Label:     snap.filterLabel,
			Base:      snap.filterBase,
			HideDraft: snap.hideDraft,
		})
		specs := make([]gitPRRowSpec, len(filtered))
		for i, pr := range filtered {
			specs[i] = makeGitPRRowSpec(pr)
		}
		return specs
	}, slices.Equal)
	listHMemo := ui.NewMemo(func() float32 {
		snap := snapMemo.Get()
		listH := max(0, contentHFn()-2*ControlMD-2*Space2)
		if snap.errText != "" && len(snap.prs) > 0 {
			listH = max(0, listH-ControlSM-Space2)
		}
		return listH
	})
	listModeMemo := ui.NewMemo(func() string {
		snap := snapMemo.Get()
		if snap.loading && len(snap.prs) == 0 {
			return "loading"
		}
		if snap.errText != "" && len(snap.prs) == 0 {
			return "error"
		}
		if len(filteredSpecsMemo.Get()) == 0 {
			return "empty"
		}
		return "list"
	})

	ui.Column().Key("modal-git-pr-list-pane").
		Style(style.Width(gitPRListPaneWidth), style.NoShrink(true), style.Gap(Space2)).
		Children(func() {
			renderGitPRListControls(s, st, querySig, filterOpenSig)
			ui.Show(func() bool { return listModeMemo.Get() == "list" }, func() {
				ui.ScrollView().Key("modal-git-pr-list-scroll").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(style.Fill), style.MaxHeight(listHMemo.Get()))
					})).
					Children(func() {
						ui.Column().Key("modal-git-pr-list").
							Style(style.Width(style.Fill), style.Gap(Space1)).
							Children(func() {
								ui.For(filteredSpecsMemo, func(it gitPRRowSpec) int { return it.number }, func(spec gitPRRowSpec) {
									renderGitPRListRowSpec(s, spec, func() bool { return isSelected.Is(spec.number) })
								})
							})
					})
			}, func() {
				type listEmptyKey struct {
					mode             string
					errText          string
					threadID         string
					view             string
					hasFilterOrQuery bool
				}
				emptyKeyMemo := ui.NewMemo(func() listEmptyKey {
					snap := snapMemo.Get()
					mode := listModeMemo.Get()
					activeCount := gitPRActiveFilterCount(snap.prState, snap.filterAuthor, snap.filterLabel, snap.filterBase, snap.hideDraft)
					return listEmptyKey{
						mode:             mode,
						errText:          snap.errText,
						threadID:         snap.threadID,
						view:             snap.view,
						hasFilterOrQuery: activeCount > 0 || strings.TrimSpace(querySig.Get()) != "",
					}
				})
				ui.DynamicOn(emptyKeyMemo.Get, func(k listEmptyKey) {
					switch k.mode {
					case "loading":
						ui.Column().Key("modal-git-pr-list-loading").Style(style.Width(style.Fill)).Label(locale.T("gitPRLoadingList")).Children(func() {
							renderSkeletonRows("modal-git-pr-list-skeleton", 6, uiFont(TypeBody)+Space2, Space2)
						})
					case "error":
						renderGitPRListError(s, k.errText)
					default:
						renderGitPRListEmptyState(s, k.threadID, k.view, k.hasFilterOrQuery, ui.Untrack(listHMemo.Get))
					}
				})
			})
			ui.Show(func() bool {
				snap := snapMemo.Get()
				return snap.errText != "" && len(snap.prs) > 0
			}, func() {
				ui.DynamicOn(func() string { return snapMemo.Get().errText }, func(errText string) {
					if errText != "" {
						renderGitPRListError(s, errText)
					}
				})
			})
		})
}

// renderGitPRListPane 渲染左列：三段视图切换、搜索与筛选工具栏、加载骨架/出错提示与 PR 列表。
func renderGitPRListPane(s *chatState, prs []git.PRSummary, selected int, loading bool, errText string, contentH float32) {
	query, threadID, view, prState, filterAuthor, filterLabel, filterBase, hideDraft := "", "", "", "", "", "", "", false
	var st *gitPRDialogState
	if s != nil {
		st = getGitPRDialogState(s)
		st.mu.Lock()
		query = st.query
		threadID = st.threadID
		view = st.view
		prState = st.prState
		filterAuthor = st.filterAuthor
		filterLabel = st.filterLabel
		filterBase = st.filterBase
		hideDraft = st.hideDraft
		st.mu.Unlock()
	}
	activeCount := gitPRActiveFilterCount(prState, filterAuthor, filterLabel, filterBase, hideDraft)
	hasFilterOrQuery := activeCount > 0 || strings.TrimSpace(query) != ""
	// 顶部占两行控件（三段切换条 + 搜索筛选栏）及各自间距。
	listH := max(0, contentH-2*ControlMD-2*Space2)
	if errText != "" && len(prs) > 0 {
		// 底部留出错误行的高度，避免撑出卡片。
		listH = max(0, listH-ControlSM-Space2)
	}
	ui.Column().Key("modal-git-pr-list-pane").
		Style(style.Width(gitPRListPaneWidth), style.NoShrink(true), style.Gap(Space2)).
		Children(func() {
			renderGitPRListControls(s, st, ui.NewSignal(query), ui.NewSignal(false))

			switch {
			case loading && len(prs) == 0:
				ui.Column().Key("modal-git-pr-list-loading").Style(style.Width(style.Fill)).Label(locale.T("gitPRLoadingList")).Children(func() {
					renderSkeletonRows("modal-git-pr-list-skeleton", 6, uiFont(TypeBody)+Space2, Space2)
				})
			case errText != "" && len(prs) == 0:
				renderGitPRListError(s, errText)
			default:
				filtered := filterGitPRs(prs, gitPRFilter{
					Query:     query,
					Author:    filterAuthor,
					Label:     filterLabel,
					Base:      filterBase,
					HideDraft: hideDraft,
				})
				if len(filtered) == 0 {
					renderGitPRListEmptyState(s, threadID, view, hasFilterOrQuery, listH)
					break
				}
				ui.ScrollView().Key("modal-git-pr-list-scroll").
					Style(style.Width(style.Fill), style.MaxHeight(listH)).
					Children(func() {
						ui.Column().Key("modal-git-pr-list").
							Style(style.Width(style.Fill), style.Gap(Space1)).
							Children(func() {
								ui.For(filtered, func(pr git.PRSummary) int { return pr.Number }, func(pr git.PRSummary) {
									renderGitPRListRow(s, pr, pr.Number == selected)
								})
							})
					})
			}

			// 列表已有内容时，错误只作为底部提示，不顶掉列表。
			if errText != "" && len(prs) > 0 {
				renderGitPRListError(s, errText)
			}
		})
}

// renderGitPRListError 渲染列表错误：一行灰字加「重试」。
func renderGitPRListError(s *chatState, errText string) {
	ui.Row().Key("modal-git-pr-list-error").
		Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
		Children(func() {
			ui.Text(errText).
				Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Grow(1)).Tooltip(errText)

			Button(ButtonOpts{
				Key:     "modal-git-pr-list-retry",
				Text:    locale.T("commonRetry"),
				Variant: ButtonGhost,
				Size:    ControlXS,
				OnClick: func() { s.refreshGitPRList() },
			})
		})
}

func gitPRCIIcon(checksState string) (*ui.SVG, style.Color, string) {
	switch gitPRCheckState(checksState) {
	case "success":
		return IconCircleCheck(), ThemeSuccess(), locale.T("gitPRChecksPassed")
	case "failure":
		return IconCircleX(), ThemeDanger(), locale.T("gitPRChecksFailed")
	case "pending":
		return IconClock(), ThemeWarning(), locale.T("gitPRChecksPending")
	default:
		return nil, style.Transparent, ""
	}
}

func gitPRListSecondLine(pr git.PRSummary) string {
	return gitPRListSecondLineParts(pr.Number, pr.Author, gitPRUpdatedLabel(pr.UpdatedAt))
}

func gitPRListSecondLineParts(number int, author, updatedLabel string) string {
	parts := []string{fmt.Sprintf("#%d", number)}
	if trimmed := strings.TrimSpace(author); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if updatedLabel != "" {
		parts = append(parts, updatedLabel)
	}
	return strings.Join(parts, " · ")
}

// renderGitPRListRow 渲染列表中的一条：第一行状态点+标题+CI图标，第二行#号·作者·相对时间+评审图标。
func renderGitPRListRow(s *chatState, pr git.PRSummary, active bool) {
	renderGitPRListRowSpec(s, makeGitPRRowSpec(pr), func() bool { return active })
}

func renderGitPRListRowSpec(s *chatState, spec gitPRRowSpec, activeFn func() bool) {
	key := fmt.Sprintf("modal-git-pr-row-%d", spec.number)
	row := ui.ButtonBase().Key(key).
		Label(locale.T("gitPRViewItemAria", "number", spec.number, "title", spec.title)).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(style.Padding(Space2, Space3), style.Radius(RadiusMD), style.Width(style.Fill), style.Justify(style.Start), style.Align(style.Start))
			if activeFn() {
				st = style.Of(st, style.Background(ThemeSelected()))
			} else {
				st = style.Of(st, style.Hover(style.Background(ThemeHover())))
			}
			if !reduceMotion() {
				st = style.Of(st, motionStyle(buttonMotionStyle))
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
				st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
			}
			return st
		})).
		OnClick(func() {
			s.selectGitPR(spec.number)
		})

	dotColor := func() style.Color {
		stateLower := strings.ToLower(strings.TrimSpace(spec.state))
		if stateLower == "merged" {
			return ThemePlan()
		}
		if spec.isDraft || stateLower == "closed" {
			return ThemeSecondaryText()
		}
		return ThemeSuccess()
	}

	row.Children(func() {
		ui.Column().Key(key+"-content").
			Style(style.Width(style.Fill), style.Gap(Space1)).
			Children(func() {
				ui.Row().Key(key+"-line1").
					Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						ui.Box().Key(key + "-dot").
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.NoShrink(true), style.Background(dotColor()))
							}))
						ui.Text(spec.title).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.MaxLines(1), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							}))

						if icon, colorFn, tip := gitPRCIIconFn(spec.checksState); icon != nil {
							ui.Icon(icon).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(colorFn()))
							})).Tooltip(tip)
						}
					})
				ui.Row().Key(key+"-line2").
					Style(style.Width(style.Fill), style.Gap(Space2), style.Padding(0, 0, 0, Space4), style.Align(style.Center)).
					Children(func() {
						ui.Text(gitPRListSecondLineParts(spec.number, spec.author, spec.updatedLabel)).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							}))

						switch strings.ToUpper(strings.TrimSpace(spec.reviewDecision)) {
						case "APPROVED":
							ui.Icon(IconUserRoundCheck()).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSuccess()))
							})).Tooltip(locale.T("gitPRApproved"))
						case "CHANGES_REQUESTED":
							ui.Icon(IconPencilLine()).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeWarning()))
							})).Tooltip(locale.T("gitPRChangesRequested"))
						}
					})
			})
	})
}

func gitPRCIIconFn(checksState string) (*ui.SVG, func() style.Color, string) {
	switch gitPRCheckState(checksState) {
	case "success":
		return IconCircleCheck(), ThemeSuccess, locale.T("gitPRChecksPassed")
	case "failure":
		return IconCircleX(), ThemeDanger, locale.T("gitPRChecksFailed")
	case "pending":
		return IconClock(), ThemeWarning, locale.T("gitPRChecksPending")
	default:
		return nil, nil, ""
	}
}

// gitPRListMeta 拼出列表第二行：作者与分支。
func gitPRListMeta(pr git.PRSummary) string {
	var parts []string
	if author := strings.TrimSpace(pr.Author); author != "" {
		parts = append(parts, author)
	}
	head := strings.TrimSpace(pr.HeadBranch)
	base := strings.TrimSpace(pr.BaseBranch)
	switch {
	case head != "" && base != "":
		parts = append(parts, head+" → "+base)
	case head != "":
		parts = append(parts, head)
	case base != "":
		parts = append(parts, "→ "+base)
	}
	return strings.Join(parts, " · ")
}

// renderGitPRTag 渲染一个小号状态标签。
func renderGitPRTag(key, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	Badge(key, text, ToneNeutral)
}

// renderGitPRDetailPaneLive 渲染响应式的右侧详情列，仅在选中编号或加载态/错误态切换时重建详情主体。
func renderGitPRDetailPaneLive(s *chatState, st *gitPRDialogState, contentHFn func() float32) {
	type detailKey struct {
		mode      string
		selected  int
		errText   string
		detailNum int
	}
	keyMemo := ui.NewMemo(func() detailKey {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		selected := st.selected
		loading := st.detailLoading
		errText := st.detailErr
		hasDetail := st.detail != nil
		detailNum := 0
		if st.detail != nil {
			detailNum = st.detail.Number
		}
		st.mu.Unlock()
		switch {
		case selected == 0:
			return detailKey{mode: "empty"}
		case loading && !hasDetail:
			return detailKey{mode: "loading", selected: selected}
		case errText != "" && !hasDetail:
			return detailKey{mode: "err", selected: selected, errText: errText}
		case !hasDetail:
			return detailKey{mode: "nil", selected: selected}
		default:
			return detailKey{mode: "detail", selected: selected, detailNum: detailNum}
		}
	})
	detailErrMemo := ui.NewMemo(func() string {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		hasDetail := st.detail != nil
		errText := st.detailErr
		st.mu.Unlock()
		if !hasDetail {
			return ""
		}
		return errText
	})
	ui.Column().Key("modal-git-pr-detail-pane").
		Style(style.Grow(1), style.MinWidth(0), style.Gap(Space3)).
		Children(func() {
			ui.DynamicOn(keyMemo.Get, func(k detailKey) {
				switch k.mode {
				case "empty", "nil":
				case "loading":
					ui.Column().Key("modal-git-pr-detail-loading").Style(style.Width(style.Fill)).Label(locale.T("gitPRLoadingDetail")).Children(func() {
						renderSkeletonRows("modal-git-pr-detail-skeleton", 5, uiFont(TypeBody)+Space2, Space3)
					})
				case "err":
					ui.Text(k.errText).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.MaxLines(4))
						}))
				case "detail":
					st.mu.Lock()
					var detailCopy git.PRDetail
					has := st.detail != nil
					if has {
						detailCopy = *st.detail
					}
					st.mu.Unlock()
					if has {
						renderGitPRDetailLive(s, st, detailCopy, contentHFn)
					}
				}
			})
			ui.DynamicOn(detailErrMemo.Get, func(errText string) {
				if errText != "" {
					ui.Text(errText).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.MaxLines(1))
						})).
						Tooltip(errText)
				}
			})
		})
}

// renderGitPRDetailPane 渲染右列：加载骨架/出错提示，或选中项的详情。
func renderGitPRDetailPane(s *chatState, detail *git.PRDetail, selected int, loading bool, errText string, contentH float32) {
	detailH := contentH
	if errText != "" && detail != nil {
		// 底部留出错误行的高度，避免撑出卡片。
		detailH = max(0, contentH-ControlSM-Space3)
	}
	ui.Column().Key("modal-git-pr-detail-pane").
		Style(style.Grow(1), style.MinWidth(0), style.Gap(Space3)).
		Children(func() {
			switch {
			case selected == 0:
				// 列表加载完成后会自动选中第一条；这里只在极短的过渡帧里留空。
			case loading && detail == nil:
				ui.Column().Key("modal-git-pr-detail-loading").Style(style.Width(style.Fill)).Label(locale.T("gitPRLoadingDetail")).Children(func() {
					renderSkeletonRows("modal-git-pr-detail-skeleton", 5, uiFont(TypeBody)+Space2, Space3)
				})
			case errText != "" && detail == nil:
				ui.Text(errText).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.MaxLines(4))
					}))
			case detail == nil:
				// 没有可显示的详情：保持空白，不占用位文字。
			default:
				renderGitPRDetail(s, *detail, detailH)
			}

			if errText != "" && detail != nil {
				ui.Text(errText).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.SingleLine(true))
					})).
					Tooltip(errText)
			}
		})
}

func gitPRCheckState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success":
		return "success"
	case "failure":
		return "failure"
	case "pending":
		return "pending"
	case "none":
		return "none"
	default:
		return ""
	}
}

func gitPRStatusKind(detail git.PRDetail, conflictFiles []string) (kind, tone, text string) {
	state := strings.ToLower(strings.TrimSpace(detail.State))
	switch {
	case state == "merged":
		base := strings.TrimSpace(detail.BaseBranch)
		if base == "" {
			return "merged", "plan", locale.T("gitPRMerged")
		}
		return "merged", "plan", locale.T("gitPRMergedInto", "base", base)
	case state == "closed":
		return "closed", "neutral", locale.T("gitPRClosed")
	case detail.IsDraft:
		return "draft", "neutral", locale.T("gitPRDraft")
	case gitPRMergeBlocked(detail) || len(conflictFiles) > 0:
		if len(conflictFiles) > 0 {
			return "conflict", "danger", locale.T("gitPRConflictFilesCount", "count", len(conflictFiles))
		}
		return "conflict", "danger", locale.T("gitPRHasConflicts")
	}

	failedCount, pendingCount := 0, 0
	for _, ch := range detail.Checks {
		switch gitPRCheckState(ch.State) {
		case "failure":
			failedCount++
		case "pending":
			pendingCount++
		}
	}
	if failedCount > 0 {
		return "checks-failure", "danger", locale.T("gitPRChecksFailedCount", "count", failedCount)
	}
	if pendingCount > 0 {
		return "checks-pending", "neutral", locale.T("gitPRChecksPendingCount", "count", pendingCount)
	}

	switch strings.ToUpper(strings.TrimSpace(detail.ReviewDecision)) {
	case "CHANGES_REQUESTED":
		return "changes-requested", "danger", locale.T("gitPRChangesRequested")
	case "REVIEW_REQUIRED":
		return "review-required", "neutral", locale.T("gitPRReviewRequired")
	default:
		return "ready", "success", locale.T("gitPRReadyToMerge")
	}
}

// gitPRStatusStrip 根据详情与冲突文件判定状态条语气与文案。
func gitPRStatusStrip(detail git.PRDetail, conflictFiles []string) (tone, text string) {
	_, tone, text = gitPRStatusKind(detail, conflictFiles)
	return tone, text
}

func gitPRStatusColor(tone string) style.Color {
	switch tone {
	case "success":
		return ThemeSuccess()
	case "danger":
		return ThemeDanger()
	case "plan":
		return ThemePlan()
	default:
		return ThemeSecondaryText()
	}
}

func gitPRCurrentMergeMethod(method string) string {
	switch method {
	case "squash", "merge", "rebase":
		return method
	default:
		return "squash"
	}
}

func gitPRMergeMethodShortLabel(method string) string {
	switch gitPRCurrentMergeMethod(method) {
	case "merge":
		return locale.T("gitPRMergeCommit")
	case "rebase":
		return locale.T("gitPRRebaseMerge")
	default:
		return locale.T("gitPRSquashMerge")
	}
}

// renderGitPRDetail 渲染详情：头部、状态条、标签页与概览正文/检查/评论/评审操作。
func renderGitPRDetail(s *chatState, detail git.PRDetail, contentH float32) {
	if s == nil {
		return
	}
	st := getGitPRDialogState(s)
	renderGitPRDetailLive(s, st, detail, func() float32 { return contentH })
}

func renderGitPRDetailLive(s *chatState, st *gitPRDialogState, initialDetail git.PRDetail, contentHFn func() float32) {
	c := ui.Current()
	bindGitPaneUIContext(s, c)
	watchChatMarkdownTheme(s)

	tabSig := ui.NewSignal("")
	moreOpenSig := ui.NewSignal(false)
	mergeOpenSig := ui.NewSignal(false)
	statusDetailsOpenSig := ui.NewSignal(false)
	checksOpenSig := ui.NewSignal(false)
	busySig := ui.NewSignal("")
	actionErrSig := ui.NewSignal("")
	mergeConfirmSig := ui.NewSignal("")
	mergeMethodSig := ui.NewSignal("squash")

	ui.Watch(func() uint64 {
		gitPaneAreaSignal(s, "pr").Get()
		return s.invalidateGen.Load()
	}, func(_, _ uint64) {
		st.mu.Lock()
		tabSig.Set(st.tab)
		moreOpenSig.Set(st.moreMenuOpen)
		mergeOpenSig.Set(st.mergeMenuOpen)
		statusDetailsOpenSig.Set(st.statusDetailsOpen)
		checksOpenSig.Set(st.checksOpen)
		busySig.Set(st.actionBusy)
		actionErrSig.Set(st.actionErr)
		mergeConfirmSig.Set(st.mergeConfirm)
		mergeMethodSig.Set(gitPRCurrentMergeMethod(st.mergeMethod))
		st.mu.Unlock()
	})

	detailNow := func() git.PRDetail {
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		d := initialDetail
		if st.detail != nil && st.detail.Number == initialDetail.Number {
			d = *st.detail
		}
		st.mu.Unlock()
		return d
	}

	_, canCheckout := s.client.(gitPRCheckoutClient)
	_, canAction := s.client.(gitPRActionClient)
	_, canReview := s.client.(reviewPRClient)
	_, canResolve := s.client.(gitPRConflictClient)

	detail := initialDetail
	title := strings.TrimSpace(detail.Title)
	if title == "" {
		title = fmt.Sprintf("#%d", detail.Number)
	}

	ui.Column().Key("modal-git-pr-detail").
		Style(style.Dynamic(func() style.Attr {
			h := contentHFn()
			gitPaneAreaSignal(s, "pr").Get()
			st.mu.Lock()
			hasErr := st.detailErr != "" && st.detail != nil
			st.mu.Unlock()
			if hasErr {
				h = max(0, h-ControlSM-Space3)
			}
			return style.Of(style.Width(style.Fill), style.Height(h), style.Gap(Space3))
		})).
		Children(func() {
			// 头部：标题、元信息与右上操作。
			ui.Column().Key("modal-git-pr-detail-head").
				Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(Space2)).
				Children(func() {
					ui.Row().Key("modal-git-pr-detail-title-row").
						Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Start)).
						Children(func() {
							ui.Text(func() string {
								d := detailNow()
								t := strings.TrimSpace(d.Title)
								if t == "" {
									return fmt.Sprintf("#%d", d.Number)
								}
								return t
							}).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypePageTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
								}))

							ui.Row().Key("modal-git-pr-head-actions").
								Style(style.Gap(Space1), style.NoShrink(true), style.Align(style.Center)).
								Children(func() {
									Button(ButtonOpts{
										Key:      "modal-git-pr-ai-review",
										Text:     locale.T("gitPRAIReview"),
										Icon:     IconSparkles(),
										Variant:  ButtonSecondary,
										Size:     ControlMD,
										Disabled: func() bool { return busySig.Get() != "" || !canCheckout || !gitPRActionsVisible(detailNow()) },
										Tooltip:  gitPRActionTip(busySig.Peek(), "ai-review", ""),
										OnClick: func() {
											st.mu.Lock()
											st.moreMenuOpen = false
											st.mergeMenuOpen = false
											st.mu.Unlock()
											s.runGitPRAIReview()
										},
									})
									IconButton(IconButtonProps{
										Key:      "modal-git-pr-open-browser",
										Icon:     IconExternalLink(),
										Label:    locale.T("gitOpenInBrowser"),
										Tooltip:  locale.T("gitOpenInBrowser"),
										Variant:  ButtonGhost,
										Size:     ControlMD,
										Disabled: func() bool { return detailNow().URL == "" },
										OnClick:  func() { c.OpenURL(detailNow().URL) },
									})
									moreTrigger := IconButton(IconButtonProps{
										Key:     "modal-git-pr-more",
										Icon:    IconMoreHorizontal(),
										Label:   locale.T("gitMoreOps"),
										Tooltip: locale.T("gitMoreOps"),
										Variant: ButtonGhost,
										Size:    ControlMD,
										Active:  moreOpenSig.Get,
										OnClick: func() {
											next := togglePopoverOpen(moreOpenSig)
											st.mu.Lock()
											st.moreMenuOpen = next
											st.mergeMenuOpen = false
											st.mu.Unlock()
											invalidateGitPaneArea(s, "pr")
										},
									})
									appPopover(moreTrigger, moreOpenSig, func() {
										st.mu.Lock()
										st.moreMenuOpen = false
										st.mu.Unlock()
										invalidateGitPaneArea(s, "pr")
									}, func() {
										popoverCard(ui.Column().Key("modal-git-pr-more-menu").Style(style.Width(216))).Style(style.Padding(Space1), style.Gap(Space0)).Children(func() {
											type moreMenuKey struct {
												checkoutDisabled bool
												checkoutTip      string
												url              string
											}
											moreKeyMemo := ui.NewMemo(func() moreMenuKey {
												d := detailNow()
												busy := busySig.Get()
												return moreMenuKey{
													checkoutDisabled: busy != "" || !canCheckout || !gitPRActionsVisible(d),
													checkoutTip:      gitPRActionTip(busy, "checkout", ""),
													url:              d.URL,
												}
											})
											ui.DynamicOn(moreKeyMemo.Get, func(mk moreMenuKey) {
												elCheckout := menuRow(menuRowProps{
													Key:      "modal-git-pr-more-checkout",
													Icon:     IconGitBranch(),
													Title:    locale.T("gitPRCheckoutWorktree"),
													Disabled: mk.checkoutDisabled,
													OnClick: func() {
														st.mu.Lock()
														st.moreMenuOpen = false
														st.mu.Unlock()
														moreOpenSig.Set(false)
														s.runGitPRCheckout()
													},
												})
												if mk.checkoutTip != "" {
													elCheckout.Tooltip(mk.checkoutTip)
												}

												menuRow(menuRowProps{
													Key:      "modal-git-pr-more-copy",
													Icon:     IconCopy(),
													Title:    locale.T("gitCopyLink"),
													Disabled: mk.url == "",
													OnClick: func() {
														st.mu.Lock()
														st.moreMenuOpen = false
														st.mu.Unlock()
														moreOpenSig.Set(false)
														c.WriteClipboard(mk.url)
														s.setToast(locale.T("gitCopiedLink"))
														invalidateGitPaneArea(s, "pr")
													},
												})
											})
										})
									})
								})
						})

					type detailMetaKey struct {
						author    string
						head      string
						base      string
						additions int
						deletions int
					}
					metaKeyMemo := ui.NewMemo(func() detailMetaKey {
						d := detailNow()
						return detailMetaKey{
							author:    d.Author,
							head:      d.HeadBranch,
							base:      d.BaseBranch,
							additions: d.Additions,
							deletions: d.Deletions,
						}
					})
					ui.DynamicOn(metaKeyMemo.Get, func(_ detailMetaKey) {
						renderGitPRDetailMetaRow(ui.Untrack(detailNow))
					})

					renderGitPRStatusStripLive(s, st, detailNow, busySig, mergeMethodSig, mergeConfirmSig, mergeOpenSig, statusDetailsOpenSig, canAction, canReview, canResolve)
					ui.Show(func() bool { return actionErrSig.Get() != "" }, func() {
						ui.Text(actionErrSig).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.MaxLines(3))
							}))
					})
				})

			// Tab 栏：概览与改动。
			changesLabel := locale.T("gitPRTabChanges")
			if detail.ChangedFiles > 0 {
				changesLabel = locale.T("gitPRTabChangesCount", "count", detail.ChangedFiles)
			}
			ui.Row().Key("modal-git-pr-tabs").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(style.Fill), style.NoShrink(true), style.Gap(Space3),
						style.Padding(0, 0, Space2, 0),
						style.BorderColor(ThemeHairline()), style.Align(style.Center),
						style.BorderWidth(0, 0, Hairline, 0),
					)
				})).
				Children(func() {
					TabButton(TabButtonProps{
						Key:    "modal-git-pr-tab-overview",
						Label:  locale.T("gitPROverview"),
						Active: func() bool { return tabSig.Get() == "" },
					}, nil).OnClick(func() {
						st.mu.Lock()
						st.tab = ""
						st.mu.Unlock()
						invalidateGitPaneArea(s, "pr")
					})
					TabButton(TabButtonProps{
						Key:    "modal-git-pr-tab-changes",
						Label:  changesLabel,
						Active: func() bool { return tabSig.Get() == "changes" },
					}, nil).OnClick(func() {
						st.mu.Lock()
						st.tab = "changes"
						st.mu.Unlock()
						preparePRReview(s, detail.Number)
						invalidateGitPaneArea(s, "pr")
					})
				})

			ui.Show(func() bool { return tabSig.Get() == "changes" }, func() {
				dp := getDiffPanelState(s)
				tid := s.gitPRThreadID()
				changesPane := ui.Column().Key("modal-git-pr-changes").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(Space3))
				changesPane.Draw(func(_ *ui.Painter, r ui.Rect) {
					if updateReviewPanelWidth(dp, r.W) {
						c.Post(s.invalidate)
					}
				})
				changesPane.Children(func() {
					if dp == nil {
						return
					}
					ui.Dynamic(func() {
						gitPaneAreaSignal(s, "pr").Get()
						// 审查数据由 loadReview 发布在 pane 区域。
						gitPaneAreaSignal(s, "pane").Get()
						renderReviewBody(s, dp, changesPane, tid, reviewHost{dialog: true})
					})
					ui.Column().Key("modal-git-pr-review-bar").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Width(style.Fill), style.NoShrink(true),
								style.Padding(Space3, 0, 0, 0),
								style.BorderColor(ThemeHairline()),
								style.BorderWidth(Hairline, 0, 0, 0),
							)
						})).
						Children(func() {
							ui.Dynamic(func() {
								gitPaneAreaSignal(s, "pr").Get()
								renderReviewPRAction(s, dp, tid)
							})
						})
				})
			}, func() {
				// 概览滚动正文。
				type overviewBodyKey struct {
					number int
					body   string
				}
				bodyKeyMemo := ui.NewMemo(func() overviewBodyKey {
					d := detailNow()
					return overviewBodyKey{number: d.Number, body: d.Body}
				})
				checksSig := ui.NewMemoFunc(func() []git.PRCheck {
					return detailNow().Checks
				}, slices.Equal)
				type overviewCommentItem struct {
					idx     int
					comment git.PRComment
				}
				commentsMemo := ui.NewMemoFunc(func() []overviewCommentItem {
					d := detailNow()
					out := make([]overviewCommentItem, len(d.Comments))
					for i, c := range d.Comments {
						out[i] = overviewCommentItem{idx: i, comment: c}
					}
					return out
				}, slices.Equal)
				ui.ScrollView().Key("modal-git-pr-detail-scroll").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
					Children(func() {
						ui.Column().Key("modal-git-pr-overview").
							Style(style.Width(style.Fill), style.Gap(Space4)).
							Children(func() {
								ui.Show(func() bool { return strings.TrimSpace(bodyKeyMemo.Get().body) != "" }, func() {
									ui.DynamicOn(bodyKeyMemo.Get, func(bk overviewBodyKey) {
										if strings.TrimSpace(bk.body) != "" {
											themedMarkdownBlock(func() {
												ensureChatMarkdown(s)
												markdown.View(bk.body, &s.mdStaticOpts).Key(fmt.Sprintf("modal-git-pr-body-%d", bk.number))
											})
										}
									})
								})
								ui.Show(func() bool { return len(checksSig.Get()) > 0 }, func() {
									ui.DynamicOn(func() int { return len(checksSig.Get()) }, func(_ int) {
										d := ui.Untrack(detailNow)
										if len(d.Checks) > 0 {
											renderGitPRChecksCardLive(s, st, d, checksOpenSig)
										}
									})
								})
								ui.Show(func() bool { return len(commentsMemo.Get()) > 0 }, func() {
									ui.Column().Key("modal-git-pr-detail-comments").
										Style(style.Width(style.Fill), style.Gap(Space3)).
										Children(func() {
											ui.For(commentsMemo, func(it overviewCommentItem) int { return it.idx }, func(it overviewCommentItem) {
												renderGitPRCommentRow(s, fmt.Sprintf("modal-git-pr-detail-comment-%d", it.idx), it.comment)
											})
										})
								})
							})
					})
			})
		})
}

func renderGitPRDetailMetaRow(detail git.PRDetail) {
	ui.Row().Key("modal-git-pr-detail-meta").
		Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).
		Children(func() {
			hasPrev := false
			if author := strings.TrimSpace(detail.Author); author != "" {
				ui.Text(author).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
					}))
				hasPrev = true
			}
			head := strings.TrimSpace(detail.HeadBranch)
			base := strings.TrimSpace(detail.BaseBranch)
			if head != "" || base != "" {
				if hasPrev {
					ui.Text("·").Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
					}))
				}
				if head != "" {
					ui.Text(head).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemePrimaryText()), style.Background(ThemeHover()), style.Padding(0, Space1), style.Radius(RadiusXS), style.SingleLine(true))
						}))
				}
				ui.Text("→").Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				}))
				if base != "" {
					ui.Text(base).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemePrimaryText()), style.Background(ThemeHover()), style.Padding(0, Space1), style.Radius(RadiusXS), style.SingleLine(true))
						}))
				}
				hasPrev = true
			}
			if hasPrev {
				ui.Text("·").Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				}))
			}
			ui.Textf("+%d", detail.Additions).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemeSuccess()), style.SingleLine(true))
				}))
			ui.Textf("−%d", detail.Deletions).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemeDanger()), style.SingleLine(true))
				}))
		})
}

func renderGitPRStatusStripLive(
	s *chatState,
	st *gitPRDialogState,
	detailNow func() git.PRDetail,
	busySig, mergeMethodSig, mergeConfirmSig *ui.Signal[string],
	mergeOpenSig, statusDetailsOpenSig *ui.Signal[bool],
	canAction, canReview, canResolve bool,
) {
	bindGitPaneUIContext(s, ui.Current())
	statusInfo := func() (kind, tone, text string) {
		detail := detailNow()
		gitPaneAreaSignal(s, "pr").Get()
		st.mu.Lock()
		var conflictFiles []string
		if st.conflictNumber == detail.Number {
			conflictFiles = append([]string(nil), st.conflictFiles...)
		}
		st.mu.Unlock()
		return gitPRStatusKind(detail, conflictFiles)
	}

	ui.Column().Key("modal-git-pr-status-bar").
		Style(style.Dynamic(func() style.Attr {
			_, tone, _ := statusInfo()
			fg := gitPRStatusColor(tone)
			return style.Of(
				style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusMD),
				style.Background(fg.Alpha(0.12)), motionFeedback(),
			)
		})).
		Children(func() {
			ui.Row().Key("modal-git-pr-status-main").
				Style(style.Width(style.Fill), style.MinHeight(ControlMD), style.Gap(Space3), style.Justify(style.SpaceBetween), style.Align(style.Center)).
				Children(func() {
					type statusKey struct {
						kind string
						tone string
						text string
					}
					statusKeyMemo := ui.NewMemo(func() statusKey {
						kind, tone, text := statusInfo()
						return statusKey{kind: kind, tone: tone, text: text}
					})
					ui.DynamicOn(statusKeyMemo.Get, func(sk statusKey) {
						fg := gitPRStatusColor(sk.tone)
						expandable := sk.kind == "conflict" || sk.kind == "checks-failure"
						var statusIcon *ui.SVG
						switch sk.kind {
						case "ready", "merged":
							statusIcon = IconCircleCheck()
						case "checks-pending":
							statusIcon = IconClock()
						case "conflict":
							statusIcon = IconAlertTriangle()
						case "checks-failure", "changes-requested", "closed":
							statusIcon = IconCircleX()
						case "review-required":
							statusIcon = IconPencilLine()
						}
						renderLabel := func() {
							if statusIcon != nil {
								ui.Icon(statusIcon).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(fg))
							} else {
								ui.Box().Key("modal-git-pr-status-dot").Style(style.Width(Space3), style.Height(Space3), style.Radius(RadiusPill), style.NoShrink(true), style.Background(fg))
							}
							ui.Text(sk.text).
								Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
							if expandable {
								ui.Show(statusDetailsOpenSig, func() {
									ui.Icon(IconChevronDown()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(fg))
								}, func() {
									ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(fg))
								})
							}
						}
						if expandable {
							ui.ButtonBase().Key("modal-git-pr-status-toggle").
								Label(sk.text).
								Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Gap(Space2), style.Align(style.Center)).
								OnClick(func() {
									st.mu.Lock()
									st.statusDetailsOpen = !st.statusDetailsOpen
									st.mu.Unlock()
									invalidateGitPaneArea(s, "pr")
								}).
								Children(renderLabel)
						} else {
							ui.Row().Key("modal-git-pr-status-msg").
								Style(style.Gap(Space2), style.Align(style.Center)).
								Children(renderLabel)
						}
					})

					type actionsKey struct {
						visible      bool
						kind         string
						busy         string
						mergeConfirm string
						mergeMethod  string
						crossRepo    bool
					}
					actionsKeyMemo := ui.NewMemo(func() actionsKey {
						detail := detailNow()
						kind, _, _ := statusInfo()
						return actionsKey{
							visible:      gitPRActionsVisible(detail) && !detail.IsDraft,
							kind:         kind,
							busy:         busySig.Get(),
							mergeConfirm: mergeConfirmSig.Get(),
							mergeMethod:  mergeMethodSig.Get(),
							crossRepo:    detail.CrossRepo,
						}
					})
					ui.DynamicOn(actionsKeyMemo.Get, func(ak actionsKey) {
						if !ak.visible {
							return
						}
						busy := ak.busy
						mergeConfirm := ak.mergeConfirm
						mergeMethod := ak.mergeMethod
						ui.Row().Key("modal-git-pr-status-actions").
							Style(style.Gap(Space2), style.NoShrink(true), style.Align(style.Center)).
							Children(func() {
								switch ak.kind {
								case "ready", "checks-pending", "checks-failure", "changes-requested":
									if !canAction {
										return
									}
									if mergeConfirm != "" {
										Button(ButtonOpts{
											Key:      "modal-git-pr-merge-confirm",
											Text:     locale.T("gitPRConfirmMerge"),
											Variant:  ButtonPrimary,
											Size:     ControlSM,
											Loading:  func() bool { return busySig.Get() == "merge" },
											Disabled: func() bool { b := busySig.Get(); return b != "" && b != "merge" },
											Tooltip:  gitPRActionTip(busy, "merge", ""),
											OnClick:  func() { s.runGitPRAction("merge", mergeConfirm) },
										})
										Button(ButtonOpts{
											Key:      "modal-git-pr-merge-cancel",
											Text:     locale.T("commonCancel"),
											Variant:  ButtonSecondary,
											Size:     ControlSM,
											Disabled: func() bool { return busySig.Get() != "" },
											Tooltip:  gitPRActionTip(busy, "", ""),
											OnClick: func() {
												st.mu.Lock()
												st.mergeConfirm = ""
												st.mu.Unlock()
												invalidateGitPaneArea(s, "pr")
											},
										})
										return
									}
									mergeVariant := ButtonSecondary
									if ak.kind == "ready" {
										mergeVariant = ButtonPrimary
									}
									pendingChecks := ak.kind == "checks-pending"
									pendingTip := ""
									if pendingChecks {
										pendingTip = locale.T("gitPRChecksPending")
									}
									ui.Row().Key("modal-git-pr-merge-split").Style(style.Align(style.Center), style.Gap(1)).Children(func() {
										Button(ButtonOpts{
											Key:      "modal-git-pr-merge",
											Text:     gitPRMergeMethodShortLabel(mergeMethod),
											Variant:  mergeVariant,
											Size:     ControlSM,
											Disabled: func() bool { return busySig.Get() != "" || pendingChecks },
											Tooltip:  gitPRActionTip(busy, "", pendingTip),
											OnClick: func() {
												st.mu.Lock()
												st.mergeMenuOpen = false
												st.mergeConfirm = mergeMethodSig.Peek()
												st.mu.Unlock()
												mergeOpenSig.Set(false)
												invalidateGitPaneArea(s, "pr")
											},
										})
										caret := IconButton(IconButtonProps{
											Key:      "modal-git-pr-merge-caret",
											Icon:     IconChevronDown(),
											Label:    locale.T("gitPRSelectMergeMethod"),
											Tooltip:  locale.T("gitPRSelectMergeMethod"),
											Variant:  mergeVariant,
											Size:     ControlSM,
											Active:   mergeOpenSig.Get,
											Disabled: func() bool { return busySig.Get() != "" },
											OnClick: func() {
												next := togglePopoverOpen(mergeOpenSig)
												st.mu.Lock()
												st.mergeMenuOpen = next
												st.moreMenuOpen = false
												st.mu.Unlock()
												invalidateGitPaneArea(s, "pr")
											},
										})
										appPopover(caret, mergeOpenSig, func() {
											st.mu.Lock()
											st.mergeMenuOpen = false
											st.mu.Unlock()
											invalidateGitPaneArea(s, "pr")
										}, func() {
											popoverCard(ui.Column().Key("modal-git-pr-merge-menu").Style(style.Width(176))).Style(style.Padding(Space1), style.Gap(Space0)).Children(func() {
												cur := mergeMethodSig.Peek()
												for _, item := range []struct{ label, method string }{{locale.T("gitPRSquashMerge"), "squash"}, {locale.T("gitPRMergeCommit"), "merge"}, {locale.T("gitPRRebaseMerge"), "rebase"}} {
													methodVal := item.method
													menuRow(menuRowProps{
														Key:     "modal-git-pr-merge-" + methodVal,
														Title:   item.label,
														Checked: cur == methodVal,
														OnClick: func() {
															st.mu.Lock()
															st.mergeMethod = methodVal
															st.mergeMenuOpen = false
															st.mu.Unlock()
															mergeOpenSig.Set(false)
															invalidateGitPaneArea(s, "pr")
														},
													})
												}
											})
										})
									})
								case "review-required":
									if !canReview {
										return
									}
									Button(ButtonOpts{
										Key:      "modal-git-pr-start-review",
										Text:     locale.T("gitPRStartReview"),
										Variant:  ButtonPrimary,
										Size:     ControlSM,
										Disabled: func() bool { return busySig.Get() != "" },
										Tooltip:  gitPRActionTip(busy, "", ""),
										OnClick: func() {
											st.mu.Lock()
											st.tab = "changes"
											st.mu.Unlock()
											preparePRReview(s, ui.Untrack(detailNow).Number)
											invalidateGitPaneArea(s, "pr")
										},
									})
								case "conflict":
									if !canResolve {
										return
									}
									resolveTip := ""
									if ak.crossRepo {
										resolveTip = locale.T("gitPRForkConflictTip")
									}
									Button(ButtonOpts{
										Key:      "modal-git-pr-resolve",
										Text:     locale.T("gitResolveConflicts"),
										Variant:  ButtonPrimary,
										Size:     ControlSM,
										Loading:  func() bool { return busySig.Get() == "resolve" },
										Disabled: func() bool { b := busySig.Get(); return (b != "" && b != "resolve") || ak.crossRepo },
										Tooltip:  gitPRActionTip(busy, "resolve", resolveTip),
										OnClick:  func() { s.runGitPRResolve() },
									})
								}
							})
					})
				})

			isExpandable := func() bool {
				kind, _, _ := statusInfo()
				return kind == "conflict" || kind == "checks-failure"
			}
			ui.Show(isExpandable, func() {
				motionUnfoldBody("modal-git-pr-status-unfold", statusDetailsOpenSig, func() {
					ui.Dynamic(func() {
						detail := detailNow()
						kind, _, _ := statusInfo()
						ui.Column().Key("modal-git-pr-status-expand").Style(style.Width(style.Fill), style.Padding(Space2, 0, 0, 0), style.Gap(Space1)).Children(func() {
							if kind == "conflict" {
								renderGitPRConflicts(s, detail)
								return
							}
							for i, check := range detail.Checks {
								if gitPRCheckState(check.State) == "failure" {
									renderGitPRCheckRow(fmt.Sprintf("modal-git-pr-status-failed-check-%d", i), check)
								}
							}
						})
					})
				})
			})
		})
}

func renderGitPRChecksCardLive(s *chatState, st *gitPRDialogState, detail git.PRDetail, checksOpenSig *ui.Signal[bool]) {
	passed := 0
	for _, check := range detail.Checks {
		if gitPRCheckState(check.State) == "success" {
			passed++
		}
	}
	summaryText := locale.T("gitPRChecksRatio", "passed", passed, "total", len(detail.Checks))
	ui.Column().Key("modal-git-pr-checks-card").
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(style.Fill), style.Radius(RadiusMD), style.BorderWidth(Hairline), style.BorderColor(ThemeHairline()))
		})).
		Children(func() {
			ui.ButtonBase().Key("modal-git-pr-checks-toggle").
				Label(summaryText).
				Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Justify(style.SpaceBetween), style.Align(style.Center)).
				OnClick(func() {
					st.mu.Lock()
					st.checksOpen = !st.checksOpen
					st.mu.Unlock()
					invalidateGitPaneArea(s, "pr")
				}).
				Children(func() {
					ui.Row().Key("modal-git-pr-checks-summary-left").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
						if icon, colorFn, _ := gitPRCIIconFn(detail.ChecksState); icon != nil {
							ui.Icon(icon).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(colorFn()))
							}))
						}
						ui.Text(summaryText).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
							}))
					})
					ui.Show(checksOpenSig, func() {
						ui.Icon(IconChevronDown()).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()))
						}))
					}, func() {
						ui.Icon(IconChevronRight()).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()))
						}))
					})
				})

			motionUnfoldBody("modal-git-pr-checks-unfold", checksOpenSig, func() {
				ui.Column().Key("modal-git-pr-detail-checks").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill), style.Padding(Space2, Space3, Space3, Space3),
							style.Gap(Space0), style.BorderColor(ThemeHairline()), style.BorderWidth(Hairline, 0, 0, 0),
						)
					})).
					Children(func() {
						for i, check := range detail.Checks {
							renderGitPRCheckRow(fmt.Sprintf("modal-git-pr-detail-check-%d", i), check)
						}
					})
			})
		})
}

func preparePRReview(s *chatState, number int) {
	if s == nil {
		return
	}
	if _, ok := s.client.(reviewPRClient); !ok {
		return
	}
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}
	tid := s.gitPRThreadID()
	diffPanelMu.Lock()
	changed := dp.scope != "pr" || dp.prNumber != number
	dp.scope, dp.prNumber = "pr", number
	dp.selectedPath, dp.pendingPath = "", ""
	if changed {
		dp.snapshot = ReviewSnapshot{}
		dp.prReviewBody = ""
		dp.prReviewErr = ""
		dp.prApproveConfirm = 0
	}
	diffPanelMu.Unlock()
	s.loadDiff(tid, "")
}

func openReviewPR(s *chatState, number int) {
	if s == nil {
		return
	}
	if _, ok := s.client.(reviewPRClient); !ok {
		return
	}
	s.closeGitPRDialog()
	inspectorSelect(s, sidePaneGitID, false)
	inspectorFollowPause(s, s.gitPRThreadID())
	preparePRReview(s, number)
}

func gitPRActionTip(busy, self, reason string) string {
	if busy != "" && busy != self {
		return locale.T("gitActionBusyWait")
	}
	return reason
}

func gitPRMergeMethodLabel(method string) string {
	switch method {
	case "squash":
		return locale.T("gitPRSquashMergeDetail")
	case "merge":
		return locale.T("gitPRMergeCommitDetail")
	case "rebase":
		return locale.T("gitPRRebaseMergeDetail")
	default:
		return method
	}
}

// renderGitPRConflicts 渲染冲突文件数量与路径列表。
func renderGitPRConflicts(s *chatState, detail git.PRDetail) {
	st := getGitPRDialogState(s)
	st.mu.Lock()
	number := st.conflictNumber
	loading := st.conflictLoading
	errText := st.conflictErr
	files := append([]string(nil), st.conflictFiles...)
	st.mu.Unlock()
	if number != detail.Number {
		loading = true
	}
	ui.Column().Key("modal-git-pr-detail-conflicts").
		Style(style.Width(style.Fill), style.Gap(Space1)).
		Children(func() {
			switch {
			case loading:
				LoadingIndicator(nil, "", IconSM)
			case errText != "":
				ui.Text(errText).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.MaxLines(3))
					}))
			default:
				ui.Text(locale.T("gitPRConflictFilesCount", "count", len(files))).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(600), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
					}))
				shown := files
				if len(shown) > gitPRConflictFilesShown {
					shown = shown[:gitPRConflictFilesShown]
				}
				for _, path := range shown {
					ui.Text(path).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
						})).
						Tooltip(path)
				}
				if rest := len(files) - len(shown); rest > 0 {
					ui.Text(locale.T("gitMoreCount", "count", rest)).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
						}))
				}
			}
		})
}

// renderGitPRSectionTitle 渲染小节标题。
func renderGitPRSectionTitle(text string) {
	ui.Text(text).
		Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(600), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
}

// gitPRCheckURLSafe 判断 CI 检查链接是否允许在浏览器中打开。
func gitPRCheckURLSafe(raw string) (string, bool) {
	url := strings.TrimSpace(raw)
	if url == "" || !ui.SafeToOpen(url) {
		return "", false
	}
	return url, true
}

// renderGitPRCheckRow 渲染一条 CI 检查：左侧名称，右侧状态文案；有安全链接时整行可点。
func renderGitPRCheckRow(key string, check git.PRCheck) {
	c := ui.Current()
	name := strings.TrimSpace(check.Name)
	if name == "" {
		name = locale.T("gitPRUnnamedCheck")
	}
	row := ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(style.Width(style.Fill), style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(ThemeHover().Alpha(0.4)), style.Gap(Space3), style.Align(style.Center))
			if _, ok := gitPRCheckURLSafe(check.URL); ok {
				st = style.Of(st, style.Hover(style.Background(ThemeHover())))
			}
			return st
		}))
	if url, ok := gitPRCheckURLSafe(check.URL); ok {
		row.Label(locale.T("gitPROpenCheck", "name", name))
		row.OnClick(func() {
			c.OpenURL(url)
		})
	}
	row.Children(func() {
		ui.Text(name).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
			}))
		ui.Text(gitPRChecksLabel(check.State)).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
			}))
	})
}

// renderGitPRCommentRow 渲染一条评论：时间线头像、作者、相对时间与 Markdown 正文。
func renderGitPRCommentRow(s *chatState, key string, comment git.PRComment) {
	author := strings.TrimSpace(comment.Author)
	if author == "" {
		author = locale.T("gitAnonymous")
	}
	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Start)).
		Children(func() {
			Avatar(AvatarProps{
				Key:        key + "-avatar",
				Name:       author,
				Size:       ControlSM,
				FontSize:   uiFont(TypeCaption),
				Foreground: ThemeSecondaryText(),
				Background: ThemeSelected(),
			})
			ui.Column().Key(key+"-content").
				Style(style.Grow(1), style.MinWidth(0), style.Gap(Space1)).
				Children(func() {
					ui.Row().Key(key+"-head").
						Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
						Children(func() {
							ui.Text(author).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
								}))
							if rel := gitPRUpdatedLabel(comment.CreatedAt); rel != "" {
								ui.Text(rel).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
									}))
							}
						})
					if s != nil {
						themedMarkdownBlock(func() {
							ensureChatMarkdown(s)
							markdown.View(comment.Body, &s.mdStaticOpts).Key(key + "-body")
						})
					} else {
						ui.Text(comment.Body).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
							}))
					}
				})
		})
}

// gitPRStateLabel 返回状态标签文案：草稿优先，其次按归一化状态显示中文。
func gitPRStateLabel(state string, draft bool) string {
	if draft {
		return locale.T("gitPRDraft")
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "open":
		return locale.T("gitPROpen")
	case "closed":
		return locale.T("gitPRClosed")
	case "merged":
		return locale.T("gitPRMerged")
	case "locked":
		return locale.T("gitPRLocked")
	case "":
		return locale.T("gitPRUnknownState")
	}
	return strings.TrimSpace(state)
}

// gitPRChecksLabel 返回 CI 汇总状态的文案。
func gitPRChecksLabel(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success":
		return locale.T("gitPRChecksPassed")
	case "failure":
		return locale.T("gitPRChecksFailed")
	case "pending":
		return locale.T("gitPRChecksPending")
	case "none":
		return locale.T("gitPRChecksNone")
	}
	return locale.T("gitPRChecksUnknown")
}

// gitPRReviewLabel 返回评审结论的文案。
func gitPRReviewLabel(decision string) string {
	switch strings.ToUpper(strings.TrimSpace(decision)) {
	case "APPROVED":
		return locale.T("gitPRReviewApproved")
	case "CHANGES_REQUESTED":
		return locale.T("gitPRReviewChangesRequested")
	case "REVIEW_REQUIRED":
		return locale.T("gitPRReviewRequired")
	case "":
		return locale.T("gitPRNoReviews")
	}
	return locale.T("gitPRReviewPending")
}

// gitPRChangeStats 拼出改动统计：「+120 · -8 · 5 个文件」。
func gitPRChangeStats(additions, deletions, changedFiles int) string {
	parts := []string{fmt.Sprintf("+%d", additions), fmt.Sprintf("-%d", deletions)}
	if changedFiles > 0 {
		parts = append(parts, locale.T("gitFilesCount", "count", changedFiles))
	}
	return strings.Join(parts, " · ")
}

// gitPRUpdatedLabel 把时间格式化成中文短格式；零值返回空字符串。
func gitPRUpdatedLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatRelativeTime(t.Local())
}

// gitPRMetaLine 拼出详情里的元信息行：作者、分支、更新时间。
func gitPRMetaLine(summary git.PRSummary) string {
	var parts []string
	if author := strings.TrimSpace(summary.Author); author != "" {
		parts = append(parts, locale.T("gitPRAuthorBy", "author", author))
	}
	head := strings.TrimSpace(summary.HeadBranch)
	base := strings.TrimSpace(summary.BaseBranch)
	switch {
	case head != "" && base != "":
		parts = append(parts, head+" → "+base)
	case head != "":
		parts = append(parts, head)
	case base != "":
		parts = append(parts, "→ "+base)
	}
	if rel := gitPRUpdatedLabel(summary.UpdatedAt); rel != "" {
		parts = append(parts, locale.T("gitPRUpdatedAt", "time", rel))
	}
	return strings.Join(parts, " · ")
}
