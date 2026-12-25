package remote

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mcode/internal/git"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
)

const (
	autoCommitMessageKind       = "auto_commit"
	autoCommitUndoneMessageKind = "auto_commit_undone"
	autoLandConflictMessageKind = "auto_land_conflict"
	autoCommitDescribeTimeout   = 15 * time.Second
	autoCommitGitTimeout        = 30 * time.Second
)

type autoCommitRecord struct {
	SHA        string
	TargetRoot string
	Subject    string
	Folded     bool
}

type persistedAutoWorktreeMeta struct {
	TargetRoot string   `json:"target_root,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	LandedSHA  string   `json:"landed_sha,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
}

func encodeAutoWorktreeMetaLocked(td *memoryThread) string {
	if td == nil || !td.autoWorktree || td.autoWorktreeTargetRoot == "" {
		return ""
	}
	meta := persistedAutoWorktreeMeta{
		TargetRoot: td.autoWorktreeTargetRoot,
		Branch:     td.autoWorktreeBranch,
		LandedSHA:  td.autoWorktreeLandedSHA,
		Artifacts:  append([]string(nil), td.autoWorktreeArtifacts...),
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return ""
	}
	return string(data)
}

func decodeAutoWorktreeMeta(raw string) (persistedAutoWorktreeMeta, bool) {
	if strings.TrimSpace(raw) == "" {
		return persistedAutoWorktreeMeta{}, false
	}
	var meta persistedAutoWorktreeMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil || strings.TrimSpace(meta.TargetRoot) == "" {
		return persistedAutoWorktreeMeta{}, false
	}
	return meta, true
}

func clearAutoWorktreeLocked(td *memoryThread) {
	if td == nil {
		return
	}
	td.autoWorktree = false
	td.autoWorktreeTargetRoot = ""
	td.autoWorktreeBranch = ""
	td.autoWorktreeLandedSHA = ""
	td.autoWorktreeArtifacts = nil
	td.liveCommitSHA = ""
	td.liveCommitMsgID = ""
}

func (b *MemoryBackend) persistAutoWorktreeUpgrade(threadID, wtPath, metaJSON string) {
	b.mu.Lock()
	s := b.store
	b.mu.Unlock()
	if s == nil {
		return
	}
	ctx, cancel := persistCtx()
	defer cancel()
	if err := s.UpdateThreadAutoWorktree(ctx, threadID, wtPath, true, metaJSON); err != nil {
		log.Printf("store update thread auto worktree error (thread %s): %v", threadID, err)
	}
}

func (b *MemoryBackend) persistAutoWorktreeMeta(threadID, metaJSON string) {
	b.mu.Lock()
	s := b.store
	b.mu.Unlock()
	if s == nil {
		return
	}
	ctx, cancel := persistCtx()
	defer cancel()
	if err := s.UpdateThreadAutoWorktreeMeta(ctx, threadID, metaJSON); err != nil {
		log.Printf("store update thread auto worktree meta error (thread %s): %v", threadID, err)
	}
}

// SetAutoLandHook 设置自动 worktree 合回结果的回调：有改动没能合回时 detail 为提示正文，全部合回后为空。
func (b *MemoryBackend) SetAutoLandHook(fn func(thread wire.ThreadSummary, detail string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.autoLandHook = fn
}

// threadsInWorktreeLocked 返回工作目录是 wtPath 的全部会话；转发出的会话会与原会话共用自动 worktree。
func (b *MemoryBackend) threadsInWorktreeLocked(wtPath string) []*memoryThread {
	var out []*memoryThread
	if wtPath == "" {
		return nil
	}
	for _, td := range b.threads {
		if td != nil && td.workDir != "" && samePath(td.workDir, wtPath) {
			out = append(out, td)
		}
	}
	return out
}

// WorktreeInUse 判断是否还有会话使用该 worktree。
func (b *MemoryBackend) WorktreeInUse(wtPath string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.threadsInWorktreeLocked(wtPath)) > 0
}

// autoWorktreeSharedRunning 判断共用同一 worktree 的其他会话是否正在运行。
func (b *MemoryBackend) autoWorktreeSharedRunning(threadID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	td := b.threads[threadID]
	if td == nil {
		return false
	}
	for _, peer := range b.threadsInWorktreeLocked(td.workDir) {
		if peer != td && (peer.summary.IsRunning || peer.runTurnID != "") {
			return true
		}
	}
	return false
}

// hasUnlandedAutoWorktree 判断会话的自动 worktree 里是否还有没合回主分支的内容。
func (b *MemoryBackend) hasUnlandedAutoWorktree(ctx context.Context, threadID string) (bool, error) {
	b.mu.Lock()
	runner := b.git
	td := b.threads[threadID]
	if runner == nil || td == nil || !td.autoWorktree || td.workDir == "" {
		b.mu.Unlock()
		return false, nil
	}
	wtPath, mainRoot, landedSHA := td.workDir, td.autoWorktreeTargetRoot, td.autoWorktreeLandedSHA
	b.mu.Unlock()

	if _, err := os.Stat(wtPath); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	gitCtx, cancel := context.WithTimeout(ctx, autoCommitGitTimeout)
	defer cancel()
	head, err := runner.RevParse(gitCtx, wtPath, "HEAD")
	if err != nil {
		return false, err
	}
	if head != landedSHA {
		// 用户可能已手动把分支合进主分支，此时合回位置没有更新。
		if merged, err := runner.IsBranchMerged(gitCtx, mainRoot, head, "HEAD"); err != nil || !merged {
			return err == nil, err
		}
	}
	entries, err := runner.Status(gitCtx, wtPath)
	if err != nil || len(entries) == 0 {
		return false, err
	}
	// 改动可能已由用户或其他会话直接提交到主分支，worktree 里只剩内容相同的未提交副本。
	landed, err := runner.WorkingTreeLanded(gitCtx, mainRoot, wtPath)
	return err == nil && !landed, err
}

// refreshUnlandedReminder 核对会话的自动 worktree：没有未合回的内容时撤下提醒；
// remind 为 true 且仍有未合回的内容时发出提醒。只提醒，不提交，避免把写到一半的代码合进主分支。
func (b *MemoryBackend) refreshUnlandedReminder(ctx context.Context, threadID string, remind bool) {
	unlanded, err := b.hasUnlandedAutoWorktree(ctx, threadID)
	if err != nil {
		log.Printf("auto-worktree unlanded check error (thread %s): %v", threadID, err)
		return
	}
	// 自己或共用 worktree 的会话又开始运行时，由那一回合结束时再核对。
	if b.autoWorktreeSharedRunning(threadID) {
		return
	}
	summary, branch := wire.ThreadSummary{ID: threadID}, ""
	b.mu.Lock()
	hook := b.autoLandHook
	if td := b.threads[threadID]; td != nil {
		if td.summary.IsRunning || td.runTurnID != "" {
			b.mu.Unlock()
			return
		}
		summary, branch = td.summary, td.autoWorktreeBranch
	}
	b.mu.Unlock()
	switch {
	case hook == nil:
	case !unlanded:
		hook(summary, "")
	case remind:
		hook(summary, locale.T("rpcNoticeAutoWorktreeUnlanded", "branch", branch))
	}
}

// CheckUnlandedWorktrees 在启动时核对全部自动 worktree，补上重启或崩溃时没能发出的提醒。
// reported 是已有提醒的会话，它们的 worktree 不再重复提醒；共用 worktree 的会话只提醒最近使用的一个。
// dismissed 是用户已手动解决提醒的会话及解决时刻，之后没有新活动的 worktree 不再提醒。
func (b *MemoryBackend) CheckUnlandedWorktrees(reported []string, dismissed map[string]time.Time) {
	ids := slices.Clone(reported)
	covered := make(map[string]bool)
	latest := make(map[string]*memoryThread)
	b.mu.Lock()
	for _, id := range reported {
		if td := b.threads[id]; td != nil {
			covered[td.workDir] = true
		}
	}
	for _, td := range b.threads {
		if td == nil || !td.autoWorktree || covered[td.workDir] {
			continue
		}
		if cur := latest[td.workDir]; cur == nil || td.summary.UpdatedAt > cur.summary.UpdatedAt {
			latest[td.workDir] = td
		}
	}
	dismissedAt := make(map[string]time.Time)
	for id, at := range dismissed {
		if td := b.threads[id]; td != nil && at.After(dismissedAt[td.workDir]) {
			dismissedAt[td.workDir] = at
		}
	}
	for workDir, td := range latest {
		if at, ok := dismissedAt[workDir]; ok {
			if updated, err := time.Parse(time.RFC3339Nano, td.summary.UpdatedAt); err == nil && !updated.After(at) {
				continue
			}
		}
		ids = append(ids, td.summary.ID)
	}
	b.mu.Unlock()
	b.spawnAutoCommitTask(func(ctx context.Context) {
		for _, id := range ids {
			b.refreshUnlandedReminder(ctx, id, true)
		}
	})
}

// retireLandConflictLocked 把会话里的合回冲突提示降为普通提示，去掉「让 AI 解决冲突」入口。
func (b *MemoryBackend) retireLandConflictLocked(td *memoryThread) []wire.ThreadMessage {
	b.ensureMessagesLoadedLocked(td)
	var out []wire.ThreadMessage
	for i := range td.messages {
		if td.messages[i].Kind != nil && *td.messages[i].Kind == autoLandConflictMessageKind {
			k := "info"
			td.messages[i].Kind = &k
			out = append(out, td.messages[i])
		}
	}
	return out
}

func (b *MemoryBackend) publishUpdatedMessages(threadID string, msgs []wire.ThreadMessage, summary wire.ThreadSummary) {
	if len(msgs) == 0 {
		return
	}
	b.persistMessages(threadID, msgs)
	b.hub.Publish(threadID, msgs, nil, summary)
}

// reportAutoLandBlocked 提示自动 worktree 的改动没能合回主分支。
// resolvable 为 true 表示分支内容冲突，可以让会话把主分支合进来解决；否则是主工作区自身的状态挡住了合回。
func (b *MemoryBackend) reportAutoLandBlocked(threadID, branch string, files []string, resolvable bool) {
	b.mu.Lock()
	td := b.threads[threadID]
	if td == nil {
		b.mu.Unlock()
		return
	}
	retired := b.retireLandConflictLocked(td)
	summary := b.summaryForPublishLocked(td)
	hook := b.autoLandHook
	b.mu.Unlock()
	b.publishUpdatedMessages(threadID, retired, summary)

	key, kind := "rpcNoticeAutoWorktreeLandBlocked", "info"
	if resolvable {
		key, kind = "rpcNoticeAutoWorktreeLandConflict", autoLandConflictMessageKind
	}
	text := locale.T(key, "branch", branch, "files", strings.Join(files, "、"))
	_ = b.appendSystemMessage(threadID, kind, text)
	if hook != nil {
		hook(summary, text)
	}
}

// markAutoWorktreeLanded 记录合回位置并撤下冲突提示；共用该 worktree 的会话一起更新，否则它们会从旧位置重复合回。
func (b *MemoryBackend) markAutoWorktreeLanded(threadID, wtHead string) {
	type landedThread struct {
		id, metaJSON string
		retired      []wire.ThreadMessage
		summary      wire.ThreadSummary
	}
	var landed []landedThread
	b.mu.Lock()
	hook := b.autoLandHook
	if cur := b.threads[threadID]; cur != nil {
		for _, td := range b.threadsInWorktreeLocked(cur.workDir) {
			if !td.autoWorktree {
				continue
			}
			td.autoWorktreeLandedSHA = wtHead
			retired := b.retireLandConflictLocked(td)
			landed = append(landed, landedThread{td.summary.ID, encodeAutoWorktreeMetaLocked(td), retired, b.summaryForPublishLocked(td)})
		}
	}
	b.mu.Unlock()
	for _, l := range landed {
		b.persistAutoWorktreeMeta(l.id, l.metaJSON)
		b.publishUpdatedMessages(l.id, l.retired, l.summary)
		if hook != nil {
			hook(l.summary, "")
		}
	}
}

// ResolveAutoLandConflict 让会话把主分支合进自己的 worktree 分支并解决冲突，回合结束后会再次自动合回。
func (b *MemoryBackend) ResolveAutoLandConflict(ctx context.Context, threadID string) error {
	b.mu.Lock()
	runner := b.git
	td := b.threads[threadID]
	if td == nil || runner == nil || !td.autoWorktree {
		b.mu.Unlock()
		return errors.New(locale.T("rpcAutoLandNoWorktree"))
	}
	if td.summary.IsRunning || td.runTurnID != "" {
		b.mu.Unlock()
		return errors.New(locale.T("rpcAutoLandThreadRunning"))
	}
	mainRoot, branch := td.autoWorktreeTargetRoot, td.autoWorktreeBranch
	b.mu.Unlock()

	target, err := runner.CurrentBranch(ctx, mainRoot)
	if err == nil && target == "" {
		target, err = runner.RevParse(ctx, mainRoot, "HEAD")
	}
	if err != nil {
		return err
	}
	_, err = b.dispatchMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		ActionID: newUUID(),
		Text:     locale.T("rpcPromptResolveAutoLandConflict", "target", target, "branch", branch),
	})
	return err
}

func (b *MemoryBackend) hasAutoWorktreesForMain(mainRoot string) bool {
	if mainRoot == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, td := range b.threads {
		if td != nil && td.autoWorktree && td.autoWorktreeTargetRoot != "" && samePath(td.autoWorktreeTargetRoot, mainRoot) {
			return true
		}
	}
	return false
}

func isWithinOrEqualPath(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	if samePath(cleanRoot, cleanTarget) {
		return true
	}
	if realRoot, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		cleanRoot = realRoot
	}
	if realTarget, err := filepath.EvalSymlinks(cleanTarget); err == nil {
		cleanTarget = realTarget
	}
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func isStrictSubPath(base, target string) bool {
	if base == "" || target == "" || !filepath.IsAbs(base) || !filepath.IsAbs(target) {
		return false
	}
	cleanBase := filepath.Clean(base)
	cleanTarget := filepath.Clean(target)
	if realBase, err := filepath.EvalSymlinks(cleanBase); err == nil {
		cleanBase = realBase
	}
	if realTarget, err := filepath.EvalSymlinks(cleanTarget); err == nil {
		cleanTarget = realTarget
	}
	if cleanBase == cleanTarget {
		return false
	}
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (b *MemoryBackend) isManagedAutoWorktreePathLocked(wtPath, mainRoot string) bool {
	if wtPath == "" || !filepath.IsAbs(wtPath) {
		return false
	}
	if mainRoot != "" && isWithinOrEqualPath(wtPath, mainRoot) {
		return false
	}
	if b.dataDir != "" && isStrictSubPath(filepath.Join(b.dataDir, "worktrees"), wtPath) {
		return true
	}
	if mainRoot != "" && isStrictSubPath(filepath.Join(mainRoot, ".mcode", "worktrees"), wtPath) {
		return true
	}
	return git.IsManagedWorktreePath(wtPath)
}

func (b *MemoryBackend) isManagedAutoWorktreePath(wtPath, mainRoot string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.isManagedAutoWorktreePathLocked(wtPath, mainRoot)
}

func normalizeSafeArtifactRelPath(relPath string) (string, bool) {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return "", false
	}
	native := filepath.FromSlash(relPath)
	if filepath.IsAbs(relPath) || filepath.IsAbs(native) || filepath.VolumeName(native) != "" ||
		strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") {
		return "", false
	}
	cleaned := filepath.ToSlash(filepath.Clean(native))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", false
	}
	return cleaned, true
}

func appendUniqueAutoArtifacts(dst []string, add ...string) ([]string, bool) {
	changed := false
	for _, raw := range add {
		rel, ok := normalizeSafeArtifactRelPath(raw)
		if !ok {
			continue
		}
		if !slices.Contains(dst, rel) {
			dst = append(dst, rel)
			changed = true
		}
	}
	return dst, changed
}

// RecordAutoWorktreeArtifact 记录处于自动 worktree 中的会话产出的工作区内相对路径（如预览打开的设计稿），
// 供回合结束与自动清理时同步回主仓库，防止被 .gitignore 忽略的产出随 worktree 删除而丢失。
func (b *MemoryBackend) RecordAutoWorktreeArtifact(threadID, relPath string) {
	rel, ok := normalizeSafeArtifactRelPath(relPath)
	if !ok || threadID == "" {
		return
	}
	b.mu.Lock()
	td := b.threads[threadID]
	if td == nil || !td.autoWorktree {
		b.mu.Unlock()
		return
	}
	var changed bool
	td.autoWorktreeArtifacts, changed = appendUniqueAutoArtifacts(td.autoWorktreeArtifacts, rel)
	metaJSON := ""
	if changed {
		metaJSON = encodeAutoWorktreeMetaLocked(td)
	}
	b.mu.Unlock()
	if changed && metaJSON != "" {
		b.persistAutoWorktreeMeta(threadID, metaJSON)
	}
}

func (b *MemoryBackend) spawnAutoCommitTask(fn func(ctx context.Context)) {
	if b.ctx == nil || b.ctx.Err() != nil {
		return
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		fn(b.ctx)
	}()
}

// releaseCheckoutClaim 清除当前线程在主检出上的活跃占位，并在需要时异步清理空闲的自动 worktree。
func (b *MemoryBackend) releaseCheckoutClaim(threadID, mainRoot string) {
	if mainRoot == "" {
		return
	}
	b.mu.Lock()
	if td := b.threads[threadID]; td != nil && td.activeCheckoutRoot != "" && samePath(td.activeCheckoutRoot, mainRoot) {
		td.activeCheckoutRoot = ""
	}
	b.mu.Unlock()
	b.spawnAutoCommitTask(func(ctx context.Context) {
		b.tryCleanupAutoWorktrees(ctx, mainRoot)
	})
}

// SetAutoCommit 启用或停用单代理回合自动提交与异步提交说明生成回调。
func (b *MemoryBackend) SetAutoCommit(available bool, describe func(ctx context.Context, diff string) (string, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.autoCommitAvailable = available
	b.autoCommitDescribe = describe
}

func shortCommitSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func firstLineText(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// autoCommitPrompt 附在会自动提交的回合末尾：提交发生在模型汇报之后，模型自己查 git status 会误报「未提交」。
const (
	autoCommitPrompt   = "[自动提交] 本轮正常结束后，mcode 会把本轮改动和此前中断回合留下的改动自动提交到本地分支，不会推送。汇报时不要把这些改动说成「未提交」或「已提交」，结果以会话里的提交提示为准。除非用户或项目规范要求，不要自行 git commit。"
	autoCommitPromptEn = "[Auto-commit] After this turn finishes normally, mcode commits this turn's changes, plus any left by earlier interrupted turns, to the local branch; it does not push. In your report, do not describe these changes as uncommitted or committed; the commit notice in the chat shows the result. Do not run git commit yourself unless the user or project rules ask for it."
)

// isSingleAgentAutoCommitEligible 判断会话当前是否满足单代理自动提交条件。
// 不得在持有 b.mu 时调用。
func (b *MemoryBackend) isSingleAgentAutoCommitEligible(ctx context.Context, threadID, interactionMode string, turnMode harness.PermissionMode, compactOnly bool) bool {
	if compactOnly || interactionMode == "plan" || turnMode == harness.ModeReadOnly {
		return false
	}
	if !b.generalSettings().SourceControl.AutoCommitEnabled() {
		return false
	}

	b.mu.Lock()
	available := b.autoCommitAvailable
	gitRunner := b.git
	td, ok := b.threads[threadID]
	helper := ok && isHelperThread(td.summary)
	desk := b.stewardDesk
	swarmEnabledFn := b.swarmEnabledFor
	st := b.store
	b.mu.Unlock()

	if !available || gitRunner == nil || !ok || helper {
		return false
	}
	if desk != nil && desk.IsFeed(threadID) {
		return false
	}
	if swarmEnabledFn != nil && swarmEnabledFn(threadID) {
		return false
	}
	if st != nil {
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := st.TaskByThreadID(qCtx, threadID)
		cancel()
		if err == nil {
			return false
		}
	}
	return true
}

// prepareSingleAgentWorkspace 为即将执行的单代理轮次准备隔离状态：
// 若同仓库主检出尚无活跃单代理，占位并留在原地（方案 1）；
// 若已有其他活跃单代理占用主检出，则自动新建独立 worktree 并切换过去（方案 2）。
func (b *MemoryBackend) prepareSingleAgentWorkspace(
	runCtx context.Context,
	threadID, turnID string,
	recordedEpoch int,
	workDir string,
	priorHistoryLen int,
	userText string,
) (newWorkDir string, newEpoch int, sessionID string, needsHandoff bool, reinjectGuidance bool, claimedMainRoot string, upgraded bool) {
	newWorkDir = workDir
	newEpoch = recordedEpoch

	b.mu.Lock()
	gitRunner := b.git
	td, ok := b.threads[threadID]
	if ok {
		sessionID = td.sessionID
		needsHandoff = td.needsHandoff
		reinjectGuidance = td.reinjectGuidance
	}
	b.mu.Unlock()
	if !ok || gitRunner == nil || workDir == "" {
		return
	}

	repoRoot, err := gitRunner.RepoRoot(runCtx, workDir)
	if err != nil || repoRoot == "" {
		return
	}
	mainRoot, err := gitRunner.MainRepoRoot(runCtx, workDir)
	if err != nil || mainRoot == "" {
		mainRoot = repoRoot
	}

	b.mu.Lock()
	td, ok = b.threads[threadID]
	if !ok || td.runTurnID != turnID || td.sessionEpoch != recordedEpoch {
		b.mu.Unlock()
		return
	}
	// 已经运行在独立 worktree 中（手动选择或之前已自动升级），不占主检出槽位，也不重复套娃建 worktree。
	if !samePath(repoRoot, mainRoot) || td.summary.WorktreeRequested || td.autoWorktree {
		b.mu.Unlock()
		return
	}

	occupied := false
	for otherID, other := range b.threads {
		if otherID == threadID || other == nil {
			continue
		}
		if other.activeCheckoutRoot != "" && samePath(other.activeCheckoutRoot, mainRoot) {
			occupied = true
			break
		}
		if (other.summary.IsRunning || other.runTurnID != "") && !other.autoWorktree {
			if otherDir, hasDir := b.threadWorkDirLocked(otherID); hasDir && otherDir != "" && samePath(otherDir, mainRoot) {
				occupied = true
				break
			}
		}
	}
	if !occupied {
		td.activeCheckoutRoot = mainRoot
		claimedMainRoot = mainRoot
		b.mu.Unlock()
		return
	}
	projectID := td.summary.ProjectID
	projectName := b.projects[projectID].Name
	b.mu.Unlock()

	headSHA, err := gitRunner.RevParse(runCtx, mainRoot, "HEAD")
	if err != nil || headSHA == "" {
		_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoWorktreeFailed", "err", locale.T("coreGitNoCommitForWorktreeMove")))
		return
	}

	wtPath, branch, err := b.createConcurrentAutoWorktree(runCtx, gitRunner, projectName, mainRoot, threadID, userText)
	if err != nil {
		_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoWorktreeFailed", "err", err.Error()))
		return
	}

	b.startWorktreeSetupScripts(context.WithoutCancel(runCtx), projectID, mainRoot, wtPath)

	b.mu.Lock()
	td, ok = b.threads[threadID]
	if !ok || td.runTurnID != turnID || td.sessionEpoch != recordedEpoch {
		b.mu.Unlock()
		cleanCtx, cancel := context.WithTimeout(context.Background(), autoCommitGitTimeout)
		if rmErr := gitRunner.WorktreeRemove(cleanCtx, mainRoot, wtPath, true); rmErr == nil {
			_ = gitRunner.BranchDelete(cleanCtx, mainRoot, branch, true)
			_ = os.RemoveAll(wtPath)
		} else {
			log.Printf("auto-worktree rollback WorktreeRemove failed (%s): %v", wtPath, rmErr)
		}
		cancel()
		return
	}

	td.workDir = wtPath
	td.summary.WorktreeRequested = true
	td.autoWorktree = true
	td.autoWorktreeTargetRoot = mainRoot
	td.autoWorktreeBranch = branch
	td.autoWorktreeLandedSHA = headSHA
	td.autoWorktreeArtifacts = nil
	td.liveCommitSHA = ""
	td.liveCommitMsgID = ""
	if td.sessionID != "" {
		td.sessionID = ""
		td.sessionEpoch++
		td.continuationSent = false
		td.needsHandoff = priorHistoryLen > 0
		td.reinjectGuidance = true
	}
	newEpoch = td.sessionEpoch
	sessionID = td.sessionID
	needsHandoff = td.needsHandoff
	reinjectGuidance = td.reinjectGuidance
	metaJSON := encodeAutoWorktreeMetaLocked(td)
	td.summary.UpdatedAt = b.nowLocked().Format(time.RFC3339Nano)
	summary := b.summaryForPublishLocked(td)
	hook := b.threadsChangedHook
	b.mu.Unlock()

	b.persistAutoWorktreeUpgrade(threadID, wtPath, metaJSON)
	b.RevokeInspectorPreviews(threadID)
	b.hub.Publish(threadID, nil, nil, summary)
	if hook != nil {
		hook(wire.ThreadsChanged{Threads: []wire.ThreadSummary{summary}})
	}
	_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoWorktreeUpgraded", "branch", branch))

	newWorkDir = wtPath
	upgraded = true
	return
}

func (b *MemoryBackend) createConcurrentAutoWorktree(ctx context.Context, runner *git.Runner, projectName, mainRoot, threadID, userText string) (wtPath, branch string, err error) {
	basePath, err := b.worktreeMovePath(ctx, projectName, mainRoot, threadID)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(basePath) {
		return "", "", errors.New(locale.T("rpcWorktreeMoveDataDirUninit"))
	}
	if err := os.MkdirAll(filepath.Dir(basePath), 0o755); err != nil {
		return "", "", err
	}

	existingWTs, _ := runner.WorktreeList(ctx, mainRoot)
	shortID := worktreeMoveShortID(threadID)
	baseBranch := "mcode/auto-" + shortID

	pathBusy := func(p string) bool {
		if _, statErr := os.Lstat(p); statErr == nil {
			return true
		}
		for _, wt := range existingWTs {
			if samePath(wt.Path, p) {
				return true
			}
		}
		return false
	}

	for attempt := 0; attempt < 16; attempt++ {
		candPath := basePath
		candBranch := baseBranch
		if attempt > 0 {
			suffix := fmt.Sprintf("-%d", attempt+1)
			candPath = basePath + suffix
			candBranch = baseBranch + suffix
		}
		if pathBusy(candPath) {
			continue
		}
		if _, refErr := runner.RevParse(ctx, mainRoot, "refs/heads/"+candBranch); refErr == nil {
			continue
		}
		if addErr := runner.WorktreeAdd(ctx, mainRoot, candPath, candBranch, "HEAD", git.WithCloneReferenced(userText)); addErr != nil {
			err = addErr
			continue
		}
		return candPath, candBranch, nil
	}
	if err != nil {
		return "", "", err
	}
	return "", "", errors.New("unable to allocate concurrent worktree path or branch")
}

func isSyncCandidateSkipped(relSlash string) bool {
	if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") ||
		relSlash == ".DS_Store" || strings.HasSuffix(relSlash, "/.DS_Store") ||
		strings.HasSuffix(relSlash, ".test") ||
		relSlash == "node_modules" || strings.HasPrefix(relSlash, "node_modules/") ||
		strings.Contains(relSlash, "/node_modules/") {
		return true
	}
	return false
}

// regenerableDirs 是可以重新生成的缓存与依赖目录，随 worktree 删除不算丢失产出。
var regenerableDirs = []string{"node_modules", ".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".gradle", ".next", ".turbo", "target"}

// unsyncedIgnoredFiles 返回只存在于 worktree 里的被忽略文件。命令生成的文件没有工具事件可追踪，
// 不会被 syncAutoWorktreeIgnoredFiles 带回主仓库，直接删目录就会丢失。
func unsyncedIgnoredFiles(ctx context.Context, runner *git.Runner, wtPath, mainRoot string) ([]string, error) {
	files, err := runner.IgnoredFiles(ctx, wtPath)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, rel := range files {
		if isSyncCandidateSkipped(rel) || slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool { return slices.Contains(regenerableDirs, dir) }) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(mainRoot, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, rel)
		}
	}
	return missing, nil
}

// noticeAutoWorktreeKept 提示 worktree 因为有未同步的文件而保留；同样的提示已在共用该 worktree 的会话里时不再重复。
func (b *MemoryBackend) noticeAutoWorktreeKept(threadID, wtPath string, files []string) {
	const maxListed = 5
	listed := strings.Join(files[:min(len(files), maxListed)], "、")
	text := locale.T("rpcNoticeAutoWorktreeKept", "path", wtPath, "count", len(files), "files", listed)
	b.mu.Lock()
	for _, td := range b.threadsInWorktreeLocked(wtPath) {
		b.ensureMessagesLoadedLocked(td)
		if slices.ContainsFunc(td.messages, func(m wire.ThreadMessage) bool { return m.Text == text }) {
			b.mu.Unlock()
			return
		}
	}
	td := b.threads[threadID]
	if td == nil {
		b.mu.Unlock()
		return
	}
	// 查重与追加在同一次加锁内完成：多个清理任务可能同时执行到这里。
	now := time.Now().UTC()
	msg, summary := b.appendSystemMessageLocked(td, "info", text, now)
	b.mu.Unlock()
	b.publishSystemMessage(threadID, msg, summary, now)
}

// syncAutoWorktreeIgnoredFiles 把自动 worktree 内产出的受忽略文件（如 .mcode/design 下的设计稿
// 与工具触碰/预览过的被忽略文件）安全同步回主仓库，保证目录清理后产出不丢失。
func syncAutoWorktreeIgnoredFiles(ctx context.Context, runner *git.Runner, wtPath, mainRoot string, extraRelPaths []string) (int, error) {
	if wtPath == "" || mainRoot == "" || samePath(wtPath, mainRoot) {
		return 0, nil
	}
	realWT, err := filepath.EvalSymlinks(wtPath)
	if err != nil {
		return 0, fmt.Errorf("resolve worktree root %s: %w", wtPath, err)
	}
	realMain, err := filepath.EvalSymlinks(mainRoot)
	if err != nil {
		return 0, fmt.Errorf("resolve main root %s: %w", mainRoot, err)
	}

	candidates := make([]string, 0, len(extraRelPaths))
	seen := make(map[string]bool)
	addCand := func(rel string) {
		norm, ok := normalizeSafeArtifactRelPath(rel)
		if !ok || seen[norm] || isSyncCandidateSkipped(norm) {
			return
		}
		seen[norm] = true
		candidates = append(candidates, norm)
	}

	designRoot := filepath.Join(realWT, ".mcode", "design")
	if info, statErr := os.Lstat(designRoot); statErr == nil && info.IsDir() {
		walkErr := filepath.WalkDir(designRoot, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(realWT, p)
			if rerr == nil {
				addCand(filepath.ToSlash(rel))
			}
			return nil
		})
		if walkErr != nil {
			return 0, fmt.Errorf("walk .mcode/design in %s: %w", wtPath, walkErr)
		}
	}

	for _, raw := range extraRelPaths {
		norm, ok := normalizeSafeArtifactRelPath(raw)
		if !ok || seen[norm] || isSyncCandidateSkipped(norm) {
			continue
		}
		src := filepath.Join(realWT, filepath.FromSlash(norm))
		info, lerr := os.Lstat(src)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				continue
			}
			return 0, lerr
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		if runner != nil {
			ignored, ierr := runner.IsIgnored(ctx, realWT, norm)
			if ierr != nil {
				return 0, fmt.Errorf("check-ignore %s: %w", norm, ierr)
			}
			if !ignored {
				continue
			}
		}
		addCand(norm)
	}

	synced := 0
	for _, rel := range candidates {
		src := filepath.Join(realWT, filepath.FromSlash(rel))
		info, lerr := os.Lstat(src)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				continue
			}
			return synced, lerr
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		realSrc, rerr := filepath.EvalSymlinks(src)
		if rerr != nil || !isStrictSubPath(realWT, realSrc) {
			continue
		}
		data, rerr := os.ReadFile(realSrc)
		if rerr != nil {
			return synced, fmt.Errorf("read %s: %w", rel, rerr)
		}

		dst := filepath.Join(realMain, filepath.FromSlash(rel))
		dstDir := filepath.Dir(dst)
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return synced, fmt.Errorf("mkdir for %s: %w", rel, err)
		}
		realDstDir, derr := filepath.EvalSymlinks(dstDir)
		if derr != nil || !isWithinOrEqualPath(realMain, realDstDir) {
			return synced, fmt.Errorf("destination escapes main root: %s", rel)
		}
		if dstLstat, lerr := os.Lstat(dst); lerr == nil {
			if dstLstat.Mode()&os.ModeSymlink != 0 {
				return synced, fmt.Errorf("destination is symlink: %s", rel)
			}
			if existing, rerr := os.ReadFile(dst); rerr == nil && bytes.Equal(existing, data) {
				continue
			}
		} else if !errors.Is(lerr, os.ErrNotExist) {
			return synced, lerr
		}

		tmp, terr := os.CreateTemp(realDstDir, ".mcode-sync-*")
		if terr != nil {
			return synced, fmt.Errorf("create temp for %s: %w", rel, terr)
		}
		tmpName := tmp.Name()
		writeErr := func() error {
			if _, werr := tmp.Write(data); werr != nil {
				return werr
			}
			if cerr := tmp.Chmod(info.Mode().Perm()); cerr != nil {
				return cerr
			}
			return tmp.Close()
		}()
		if writeErr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return synced, fmt.Errorf("write temp for %s: %w", rel, writeErr)
		}
		if rerr := os.Rename(tmpName, filepath.Join(realDstDir, filepath.Base(dst))); rerr != nil {
			_ = os.Remove(tmpName)
			return synced, fmt.Errorf("rename %s: %w", rel, rerr)
		}
		synced++
	}
	return synced, nil
}

// interruptedTurnBases 从 turnID 往前找连续中断或失败的回合，返回它们留在工作区、至今没提交的文件及各自的差异起点。
// 之后又被改动或丢弃的文件不算，避免把用户自己的编辑或已放弃的内容带进提交。
func (b *MemoryBackend) interruptedTurnBases(ctx context.Context, runner *git.Runner, repoRoot, threadID, turnID, startSHA, head string) map[string]string {
	b.mu.Lock()
	st := b.store
	b.mu.Unlock()
	if st == nil {
		return nil
	}
	turns, err := st.ListTurns(ctx, threadID)
	if err != nil {
		log.Printf("auto-commit list turns error (thread %s): %v", threadID, err)
		return nil
	}
	bases, stale := make(map[string]string), make(map[string]bool)
	next := startSHA
	i := slices.IndexFunc(turns, func(t store.Turn) bool { return t.ID == turnID })
	for i--; i >= 0 && (turns[i].Status == "interrupted" || turns[i].Status == "failed"); i-- {
		ref := git.CheckpointRef(threadID, turns[i].ID)
		// 没有完整检查点（例如运行中崩溃）时无法分清改动来源，到此为止。
		start, startErr := runner.RevParse(ctx, repoRoot, ref+"/start")
		end, endErr := runner.RevParse(ctx, repoRoot, ref+"/end")
		if startErr != nil || endErr != nil {
			break
		}
		later, laterErr := runner.DiffNames(ctx, repoRoot, end, next, nil)
		names, namesErr := runner.DiffNames(ctx, repoRoot, start, end, nil)
		if laterErr != nil || namesErr != nil {
			break
		}
		for _, p := range later {
			stale[p] = true
		}
		if len(names) > 0 {
			uncommitted, err := runner.DiffNames(ctx, repoRoot, head, end, names)
			if err != nil {
				break
			}
			for _, p := range names {
				if !slices.Contains(uncommitted, p) {
					stale[p] = true
				}
				if !stale[p] {
					bases[p] = start
				}
			}
		}
		next = start
	}
	return bases
}

// autoCommitSingleAgentTurn 在单代理正常完成回合后，将本轮改动自动提交到本地分支（并在需要时折叠活提交或合回主分支）。
// 主工作区里还会一并提交此前中断回合留下的改动；turnID 为空时只提交本轮。
func (b *MemoryBackend) autoCommitSingleAgentTurn(ctx context.Context, threadID, turnID, repoRoot, startRef, endRef, userPrompt string, touchedPaths []string) bool {
	if repoRoot == "" {
		return false
	}
	gitCtx, cancel := context.WithTimeout(ctx, autoCommitGitTimeout)
	defer cancel()

	b.mu.Lock()
	gitRunner := b.git
	describeFn := b.autoCommitDescribe
	td, ok := b.threads[threadID]
	var (
		isAutoWT       bool
		targetMainRoot string
		wtBranch       string
		wtBaseSHA      string
		liveSHA        string
		liveMsgID      string
	)
	if ok {
		isAutoWT = td.autoWorktree
		targetMainRoot = td.autoWorktreeTargetRoot
		wtBranch = td.autoWorktreeBranch
		wtBaseSHA = td.autoWorktreeLandedSHA
		liveSHA = td.liveCommitSHA
		liveMsgID = td.liveCommitMsgID
	}
	b.mu.Unlock()
	if !ok || gitRunner == nil {
		return false
	}

	if op, err := gitRunner.OpState(gitCtx, repoRoot); err == nil && op.Kind != "" {
		if isAutoWT {
			b.reportAutoLandBlocked(threadID, wtBranch, []string{string(op.Kind)}, true)
		} else if names, err := gitRunner.DiffNames(gitCtx, repoRoot, startRef, endRef, nil); err == nil && len(names) > 0 {
			// 代理可能已自己提交，仍有未提交的本轮改动才提示。
			if remaining, err := gitRunner.DiffNames(gitCtx, repoRoot, "HEAD", endRef, names); err == nil && len(remaining) > 0 {
				_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoCommitGitBusy", "op", string(op.Kind)))
			}
		}
		return false
	}

	// 本轮确有改动时才提示失败，纯问答回合只写日志。
	changed := len(touchedPaths) > 0
	fail := func(step string, err error) bool {
		log.Printf("auto-commit %s error (thread %s): %v", step, threadID, err)
		if changed {
			_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoCommitFailed", "err", firstLineText(fmt.Sprint(err))))
		}
		return false
	}

	startSHA, err := gitRunner.RevParse(gitCtx, repoRoot, startRef)
	if err != nil || startSHA == "" {
		return fail("start checkpoint", err)
	}
	endSHA, err := gitRunner.RevParse(gitCtx, repoRoot, endRef)
	if err != nil || endSHA == "" {
		return fail("end checkpoint", err)
	}
	// 中断或失败的回合不提交，改动会留在 worktree 里：改从 HEAD 算起，把它们一并提交。
	// 有别的会话正在同一 worktree 里运行时只提交本回合的改动，避免带走对方写到一半的内容。
	if isAutoWT && !b.autoWorktreeSharedRunning(threadID) {
		head, err := gitRunner.RevParse(gitCtx, repoRoot, "HEAD")
		if err != nil || head == "" {
			return fail("worktree HEAD", err)
		}
		snapRef := fmt.Sprintf("refs/mcode/single-turn/%s", worktreeMoveShortID(threadID))
		snap, err := gitRunner.CheckpointNormalized(gitCtx, repoRoot, snapRef, "mcode single-agent turn checkpoint")
		if err != nil {
			return fail("worktree checkpoint", err)
		}
		defer func() {
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = gitRunner.DeleteRefsWithPrefix(delCtx, repoRoot, snapRef)
			cancel()
		}()
		startSHA, endSHA = head, snap
	}

	var (
		commitSHA    string
		commitParent string
		commitRoot   = repoRoot
		subject      string
		commitMsg    string
		folded       bool
		landedWT     bool
	)

	curHead, headErr := gitRunner.RevParse(gitCtx, repoRoot, "HEAD")
	hasHead := headErr == nil && curHead != ""
	var bases map[string]string
	if !isAutoWT && hasHead && turnID != "" {
		bases = b.interruptedTurnBases(gitCtx, gitRunner, repoRoot, threadID, turnID, startSHA, curHead)
	}

	if startSHA != endSHA || len(bases) > 0 {
		turnPaths, err := gitRunner.DiffNames(gitCtx, repoRoot, startSHA, endSHA, nil)
		if err != nil {
			return fail("diff names", err)
		}
		changedPaths := slices.Clone(turnPaths)
		for p := range bases {
			if !slices.Contains(turnPaths, p) {
				changedPaths = append(changedPaths, p)
			}
		}
		slices.Sort(changedPaths)
		// 挡住提交的全是旧改动时，退回只提交本轮，不让它们连累本轮。
		onlyOldBlocked := func(files []string) bool {
			return len(bases) > 0 && !slices.ContainsFunc(files, func(p string) bool { return slices.Contains(turnPaths, p) })
		}
		commitTurnOnly := func() bool {
			return b.autoCommitSingleAgentTurn(ctx, threadID, "", repoRoot, startRef, endRef, userPrompt, touchedPaths)
		}
		if len(changedPaths) > 0 {
			changed = true

			targetPaths := changedPaths
			if hasHead {
				remaining, remErr := gitRunner.DiffNames(gitCtx, repoRoot, curHead, endSHA, changedPaths)
				if remErr != nil {
					return fail("remaining diff", remErr)
				}
				targetPaths = remaining
			}

			if len(targetPaths) == 0 {
				if !isAutoWT {
					b.mu.Lock()
					if cur := b.threads[threadID]; cur != nil && cur.liveCommitSHA != "" && curHead != cur.liveCommitSHA {
						cur.liveCommitSHA = ""
						cur.liveCommitMsgID = ""
					}
					b.mu.Unlock()
					return false
				}
			} else {
				conflicts, scanErr := git.ScanConflictMarkers(repoRoot, targetPaths)
				if scanErr != nil {
					return fail("conflict scan", scanErr)
				}
				if len(conflicts) > 0 {
					_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoCommitConflictMarkers", "files", strings.Join(conflicts, "、")))
					if onlyOldBlocked(conflicts) {
						return commitTurnOnly()
					}
					return false
				}

				fallbackSubject, fallbackMsg := defaultSingleAgentCommitMessage(userPrompt, targetPaths)
				subject = fallbackSubject
				commitMsg = fallbackMsg

				if !hasHead {
					unlock := git.LockHead(repoRoot)
					sha, cerr := gitRunner.CommitPaths(gitCtx, repoRoot, targetPaths, fallbackMsg)
					unlock()
					if cerr != nil {
						return fail("initial CommitPaths", cerr)
					}
					commitSHA = sha
				} else {
					pathsByBase := make(map[string][]string)
					for _, p := range targetPaths {
						base := cmp.Or(bases[p], startSHA)
						pathsByBase[base] = append(pathsByBase[base], p)
					}
					var patches [][]byte
					for base, paths := range pathsByBase {
						patch, perr := gitRunner.DiffBinary(gitCtx, repoRoot, base, endSHA, paths)
						if perr != nil {
							return fail("DiffBinary", perr)
						}
						if len(bytes.TrimSpace(patch)) > 0 {
							patches = append(patches, patch)
						}
					}
					if len(patches) > 0 {
						unlock := git.LockHead(repoRoot)
						oldHead, rerr := gitRunner.RevParse(gitCtx, repoRoot, "HEAD")
						if rerr != nil {
							unlock()
							return fail("HEAD", rerr)
						}
						foldParent := ""
						if !isAutoWT && liveSHA != "" && oldHead == liveSHA {
							if fp, canFold := canFoldCommit(gitCtx, gitRunner, repoRoot, oldHead); canFold {
								foldParent = fp
							}
						}
						res, cerr := gitRunner.CommitPatchesOnHeadWithOptions(gitCtx, repoRoot, patches, fallbackMsg, git.CommitPatchOptions{FoldParent: foldParent})
						unlock()
						if cerr != nil {
							return fail("CommitPatchesOnHead", cerr)
						}
						if len(res.Conflicts) > 0 {
							if !isAutoWT {
								b.clearLiveCommitPointer(threadID)
							}
							_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoCommitConflict", "files", strings.Join(res.Conflicts, "、")))
							if onlyOldBlocked(res.Conflicts) {
								return commitTurnOnly()
							}
							return false
						}
						if res.FoldedReverted {
							b.handleFoldedRevert(threadID, liveMsgID)
							return false
						}
						if res.SHA != "" {
							commitSHA = res.SHA
							if foldParent != "" {
								folded = true
								commitParent = foldParent
							} else {
								commitParent = oldHead
							}
						}
					}
				}
			}
		}
	}

	if isAutoWT && targetMainRoot != "" {
		// 本回合触碰的受忽略文件先在无锁状态判重并过滤，再写入元数据并同步回主仓库，避免持锁调用 git 子进程。
		turnTouched := normalizeTouchedFiles(repoRoot, repoRoot, touchedPaths)
		var ignoredTouched []string
		for _, rel := range turnTouched {
			if ignored, ierr := gitRunner.IsIgnored(gitCtx, repoRoot, rel); ierr == nil && ignored {
				ignoredTouched = append(ignoredTouched, rel)
			}
		}
		var extraArtifacts []string
		var artifactsMeta string
		var artifactsChanged bool
		b.mu.Lock()
		if cur := b.threads[threadID]; cur != nil && cur.autoWorktree {
			if len(ignoredTouched) > 0 {
				cur.autoWorktreeArtifacts, artifactsChanged = appendUniqueAutoArtifacts(cur.autoWorktreeArtifacts, ignoredTouched...)
			}
			extraArtifacts = append([]string(nil), cur.autoWorktreeArtifacts...)
			if artifactsChanged {
				artifactsMeta = encodeAutoWorktreeMetaLocked(cur)
			}
		}
		b.mu.Unlock()
		if artifactsChanged && artifactsMeta != "" {
			b.persistAutoWorktreeMeta(threadID, artifactsMeta)
		}
		if _, syncErr := syncAutoWorktreeIgnoredFiles(gitCtx, gitRunner, repoRoot, targetMainRoot, extraArtifacts); syncErr != nil {
			log.Printf("auto-worktree sync ignored files error (thread %s): %v", threadID, syncErr)
		}

		wtHead, err := gitRunner.RevParse(gitCtx, repoRoot, "HEAD")
		if err != nil || wtHead == "" {
			return fail("worktree HEAD", err)
		}
		if wtHead == wtBaseSHA {
			return false
		}
		if commitMsg == "" {
			msgRev := wtHead
			// 会话刚把主分支合进来时，HEAD 是合并提交，提交说明取合并前的那次改动。
			if parents, perr := gitRunner.CommitParents(gitCtx, repoRoot, wtHead); perr == nil && len(parents) > 1 {
				msgRev = parents[0]
			}
			if msg, merr := gitRunner.CommitMessage(gitCtx, repoRoot, msgRev); merr == nil && strings.TrimSpace(msg) != "" {
				commitMsg = strings.TrimSpace(msg)
			}
		}
		if subject == "" {
			subject = firstLineText(commitMsg)
			if subject == "" {
				subject, commitMsg = defaultSingleAgentCommitMessage(userPrompt, nil)
			}
		}
		if commitMsg == "" {
			commitMsg = subject
		}
		landed, landErr := b.landAutoWorktreeToMain(gitCtx, gitRunner, threadID, targetMainRoot, wtBaseSHA, wtHead, liveSHA, commitMsg)
		if landErr != nil {
			log.Printf("auto-worktree land error (thread %s): %v", threadID, landErr)
			_ = b.AppendNotice(threadID, locale.T("rpcNoticeAutoWorktreeUnlanded", "branch", wtBranch))
			return false
		}
		if len(landed.conflicts) > 0 {
			b.reportAutoLandBlocked(threadID, wtBranch, landed.conflicts, landed.resolvable)
			return false
		}
		b.markAutoWorktreeLanded(threadID, wtHead)
		landedWT = true
		if landed.reverted {
			b.handleFoldedRevert(threadID, liveMsgID)
			return true
		}
		if landed.sha == "" {
			return true
		}
		commitRoot = targetMainRoot
		commitSHA = landed.sha
		commitParent = landed.parent
		folded = landed.folded
	}

	if commitSHA == "" {
		return landedWT
	}
	if subject == "" {
		subject, _ = defaultSingleAgentCommitMessage(userPrompt, nil)
	}

	msgID := b.recordAutoCommitMessage(threadID, commitRoot, commitSHA, subject, folded, liveMsgID)

	if describeFn != nil && commitParent != "" && b.generalSettings().SourceControl.GenerateCommitMessageEnabled() {
		b.spawnAutoCommitTask(func(taskCtx context.Context) {
			b.upgradeAutoCommitDescription(taskCtx, threadID, msgID, commitRoot, commitSHA, commitParent, describeFn)
		})
	}
	return landedWT
}

func canFoldCommit(ctx context.Context, runner *git.Runner, root, head string) (parent string, ok bool) {
	parents, err := runner.CommitParents(ctx, root, head)
	if err != nil || len(parents) != 1 {
		return "", false
	}
	refs, err := runner.RefsContaining(ctx, root, head)
	if err != nil || len(refs) > 0 {
		return "", false
	}
	return parents[0], true
}

func (b *MemoryBackend) clearLiveCommitPointer(threadID string) {
	b.mu.Lock()
	if cur := b.threads[threadID]; cur != nil {
		cur.liveCommitSHA = ""
		cur.liveCommitMsgID = ""
	}
	b.mu.Unlock()
}

func (b *MemoryBackend) handleFoldedRevert(threadID, prevMsgID string) {
	nowTime := time.Now().UTC()
	var (
		toPersist []wire.ThreadMessage
		summary   wire.ThreadSummary
		ok        bool
	)
	b.mu.Lock()
	td := b.threads[threadID]
	if td != nil {
		ok = true
		b.ensureMessagesLoadedLocked(td)
		if prevMsgID != "" {
			if updated, found := b.setMessageKindLocked(td, prevMsgID, "info"); found {
				toPersist = append(toPersist, updated)
			}
			delete(td.autoCommitRecords, prevMsgID)
		}
		td.liveCommitSHA = ""
		td.liveCommitMsgID = ""
		revertedMsg, s := b.appendSystemMessageLocked(td, "info", locale.T("rpcNoticeAutoCommitReverted"), nowTime)
		toPersist = append(toPersist, revertedMsg)
		summary = s
	}
	b.mu.Unlock()
	if !ok {
		return
	}
	b.persistMessages(threadID, toPersist)
	b.hub.Publish(threadID, toPersist, nil, summary)
	if b.store != nil {
		pCtx, pCancel := persistCtx()
		_ = b.store.TouchThread(pCtx, threadID, nowTime)
		pCancel()
	}
}

func (b *MemoryBackend) recordAutoCommitMessage(threadID, commitRoot, commitSHA, subject string, folded bool, prevMsgID string) string {
	nowTime := time.Now().UTC()
	noticeKey := "rpcNoticeAutoCommit"
	if folded {
		noticeKey = "rpcNoticeAutoCommitFolded"
	}
	text := locale.T(noticeKey, "sha", shortCommitSHA(commitSHA), "subject", subject)

	var (
		toPersist []wire.ThreadMessage
		summary   wire.ThreadSummary
		msgID     string
	)
	b.mu.Lock()
	td := b.threads[threadID]
	if td != nil {
		b.ensureMessagesLoadedLocked(td)
		if folded && prevMsgID != "" {
			if updated, found := b.setMessageKindLocked(td, prevMsgID, "info"); found {
				toPersist = append(toPersist, updated)
			}
			delete(td.autoCommitRecords, prevMsgID)
		}
		msg, s := b.appendSystemMessageLocked(td, autoCommitMessageKind, text, nowTime)
		msgID = msg.ID
		td.liveCommitSHA = commitSHA
		td.liveCommitMsgID = msg.ID
		if td.autoCommitRecords == nil {
			td.autoCommitRecords = make(map[string]autoCommitRecord)
		}
		td.autoCommitRecords[msg.ID] = autoCommitRecord{
			SHA:        commitSHA,
			TargetRoot: commitRoot,
			Subject:    subject,
			Folded:     folded,
		}
		toPersist = append(toPersist, msg)
		summary = s
	}
	b.mu.Unlock()

	if msgID == "" {
		return ""
	}
	b.persistMessages(threadID, toPersist)
	b.hub.Publish(threadID, toPersist, nil, summary)
	if b.store != nil {
		pCtx, pCancel := persistCtx()
		_ = b.store.TouchThread(pCtx, threadID, nowTime)
		pCancel()
	}
	return msgID
}

func (b *MemoryBackend) setMessageKindLocked(td *memoryThread, msgID, kind string) (wire.ThreadMessage, bool) {
	for i := len(td.messages) - 1; i >= 0; i-- {
		if td.messages[i].ID == msgID {
			k := kind
			td.messages[i].Kind = &k
			return td.messages[i], true
		}
	}
	return wire.ThreadMessage{}, false
}

func (b *MemoryBackend) upgradeAutoCommitDescription(
	ctx context.Context,
	threadID, msgID, root, commitSHA, parentSHA string,
	describe func(ctx context.Context, diff string) (string, error),
) {
	if ctx == nil {
		ctx = context.Background()
	}
	b.mu.Lock()
	runner := b.git
	b.mu.Unlock()
	if runner == nil || describe == nil || msgID == "" || root == "" || commitSHA == "" || parentSHA == "" {
		return
	}

	descCtx, cancel := context.WithTimeout(ctx, autoCommitDescribeTimeout)
	defer cancel()

	diff, _, err := runner.DiffText(descCtx, root, parentSHA, commitSHA, nil, 12000)
	if err != nil || strings.TrimSpace(diff) == "" {
		return
	}
	rawDesc, err := describe(descCtx, diff)
	if err != nil || descCtx.Err() != nil {
		return
	}
	cleaned := strings.TrimSpace(rawDesc)
	if cleaned == "" {
		return
	}

	unlock := git.LockHead(root)
	curHead, err := runner.RevParse(descCtx, root, "HEAD")
	if err != nil || curHead != commitSHA {
		unlock()
		return
	}
	parent, ok := canFoldCommit(descCtx, runner, root, commitSHA)
	if !ok || parent == "" {
		unlock()
		return
	}
	tree, err := runner.RevParse(descCtx, root, commitSHA+"^{tree}")
	if err != nil || tree == "" {
		unlock()
		return
	}
	newSHA, err := runner.CommitTree(descCtx, root, tree, parent, cleaned)
	if err != nil || newSHA == "" {
		unlock()
		return
	}
	if err := runner.UpdateHeadCAS(descCtx, root, commitSHA, newSHA); err != nil {
		unlock()
		return
	}
	unlock()

	subject := firstLineText(cleaned)
	var (
		updated wire.ThreadMessage
		summary wire.ThreadSummary
		found   bool
	)
	b.mu.Lock()
	if td := b.threads[threadID]; td != nil {
		b.ensureMessagesLoadedLocked(td)
		if td.liveCommitSHA == commitSHA {
			td.liveCommitSHA = newSHA
		}
		if rec, exists := td.autoCommitRecords[msgID]; exists && rec.SHA == commitSHA {
			rec.SHA = newSHA
			rec.Subject = subject
			td.autoCommitRecords[msgID] = rec
		}
		recFolded := td.autoCommitRecords[msgID].Folded
		for i := len(td.messages) - 1; i >= 0; i-- {
			if td.messages[i].ID == msgID {
				// 仅当该消息仍为未撤销的 auto_commit 时更新文本。
				if td.messages[i].Kind != nil && *td.messages[i].Kind == autoCommitMessageKind {
					noticeKey := "rpcNoticeAutoCommit"
					if recFolded {
						noticeKey = "rpcNoticeAutoCommitFolded"
					}
					td.messages[i].Text = locale.T(noticeKey, "sha", shortCommitSHA(newSHA), "subject", subject)
					updated = td.messages[i]
					summary = b.summaryForPublishLocked(td)
					found = true
				}
				break
			}
		}
	}
	b.mu.Unlock()
	if found {
		b.persistMessages(threadID, []wire.ThreadMessage{updated})
		b.hub.Publish(threadID, []wire.ThreadMessage{updated}, nil, summary)
	}
}

type autoLandResult struct {
	sha       string
	parent    string
	folded    bool
	reverted  bool
	conflicts []string
	// resolvable 表示冲突来自两个分支的内容，而不是主工作区的未提交改动或进行中的 git 操作。
	resolvable bool
}

func (b *MemoryBackend) landAutoWorktreeToMain(
	ctx context.Context,
	runner *git.Runner,
	threadID, mainRoot, baseSHA, wtHead, liveMainSHA, message string,
) (autoLandResult, error) {
	unlock := git.LockHead(mainRoot)
	defer unlock()

	if op, err := runner.OpState(ctx, mainRoot); err == nil && op.Kind != "" {
		return autoLandResult{conflicts: []string{string(op.Kind)}}, nil
	}

	oldHead, err := runner.RevParse(ctx, mainRoot, "HEAD")
	if err != nil || oldHead == "" {
		return autoLandResult{}, err
	}
	if baseSHA == "" {
		baseSHA = oldHead
	}
	// 主分支在上次合回之后又被合进了 worktree 分支：从新的合并点算起，否则已解决的冲突会再次出现。
	if mergeBase, err := runner.MergeBase(ctx, mainRoot, oldHead, wtHead); err == nil {
		if known, err := runner.IsBranchMerged(ctx, mainRoot, mergeBase, baseSHA); err == nil && !known {
			baseSHA = mergeBase
		}
	}

	merged, err := runner.MergeTreeOnto(ctx, mainRoot, baseSHA, oldHead, wtHead)
	if err != nil {
		return autoLandResult{}, err
	}
	if len(merged.Conflicts) > 0 {
		return autoLandResult{conflicts: merged.Conflicts, resolvable: true}, nil
	}
	oldTree, err := runner.RevParse(ctx, mainRoot, oldHead+"^{tree}")
	if err != nil {
		return autoLandResult{}, err
	}
	if merged.Tree == oldTree {
		return autoLandResult{}, nil
	}

	parent := oldHead
	folded := false
	if liveMainSHA != "" && oldHead == liveMainSHA {
		if fp, canFold := canFoldCommit(ctx, runner, mainRoot, oldHead); canFold {
			parent = fp
			folded = true
		}
	}
	if folded {
		parentTree, err := runner.RevParse(ctx, mainRoot, parent+"^{tree}")
		if err != nil {
			return autoLandResult{}, err
		}
		if merged.Tree == parentTree {
			paths, err := runner.DiffTreeNames(ctx, mainRoot, oldHead, parent)
			if err != nil {
				return autoLandResult{}, err
			}
			landRef := fmt.Sprintf("refs/mcode/single-land/%s", worktreeMoveShortID(threadID))
			wtSnap, err := runner.CheckpointNormalized(ctx, mainRoot, landRef, "mcode single-agent land checkpoint")
			if err != nil {
				return autoLandResult{}, err
			}
			defer func() {
				delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				_ = runner.DeleteRefsWithPrefix(delCtx, mainRoot, landRef)
				cancel()
			}()
			preflight, err := runner.MergeTreeOnto(ctx, mainRoot, oldHead, wtSnap, parent)
			if err != nil {
				return autoLandResult{}, err
			}
			if len(preflight.Conflicts) > 0 {
				return autoLandResult{conflicts: preflight.Conflicts}, nil
			}
			patch, err := runner.DiffTreesBinary(ctx, mainRoot, wtSnap, preflight.Tree)
			if err != nil {
				return autoLandResult{}, err
			}
			snap, err := snapshotAutoCommitFiles(mainRoot, paths)
			if err != nil {
				return autoLandResult{}, err
			}
			if len(bytes.TrimSpace(patch)) > 0 {
				res, err := runner.ApplyPatch3Way(ctx, mainRoot, patch)
				if err != nil || res.Conflicted {
					_ = snap.restore()
					if err == nil {
						return autoLandResult{conflicts: paths}, nil
					}
					return autoLandResult{}, err
				}
			}
			if _, err := runner.AdvanceHead(ctx, mainRoot, oldHead, parent); err != nil {
				_ = snap.restore()
				if errors.Is(err, git.ErrHeadMoved) || errors.Is(err, git.ErrIndexLocked) {
					return autoLandResult{conflicts: paths}, nil
				}
				return autoLandResult{}, err
			}
			return autoLandResult{reverted: true}, nil
		}
	}

	newSHA, err := runner.CommitTree(ctx, mainRoot, merged.Tree, parent, message)
	if err != nil {
		return autoLandResult{}, err
	}
	landRef := fmt.Sprintf("refs/mcode/single-land/%s", worktreeMoveShortID(threadID))
	wtSnap, err := runner.CheckpointNormalized(ctx, mainRoot, landRef, "mcode single-agent land checkpoint")
	if err != nil {
		return autoLandResult{}, err
	}
	defer func() {
		delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		_ = runner.DeleteRefsWithPrefix(delCtx, mainRoot, landRef)
		cancel()
	}()
	preflight, err := runner.MergeTreeOnto(ctx, mainRoot, oldHead, wtSnap, newSHA)
	if err != nil {
		return autoLandResult{}, err
	}
	if len(preflight.Conflicts) > 0 {
		return autoLandResult{conflicts: preflight.Conflicts}, nil
	}
	paths, err := runner.DiffTreeNames(ctx, mainRoot, oldHead, newSHA)
	if err != nil {
		return autoLandResult{}, err
	}
	patch, err := runner.DiffTreesBinary(ctx, mainRoot, wtSnap, preflight.Tree)
	if err != nil {
		return autoLandResult{}, err
	}
	snap, err := snapshotAutoCommitFiles(mainRoot, paths)
	if err != nil {
		return autoLandResult{}, err
	}
	if len(bytes.TrimSpace(patch)) > 0 {
		res, err := runner.ApplyPatch3Way(ctx, mainRoot, patch)
		if err != nil || res.Conflicted {
			_ = snap.restore()
			if err == nil {
				return autoLandResult{conflicts: paths}, nil
			}
			return autoLandResult{}, err
		}
	}
	if _, err := runner.AdvanceHead(ctx, mainRoot, oldHead, newSHA); err != nil {
		_ = snap.restore()
		if errors.Is(err, git.ErrHeadMoved) || errors.Is(err, git.ErrIndexLocked) {
			return autoLandResult{conflicts: paths}, nil
		}
		return autoLandResult{}, err
	}
	return autoLandResult{sha: newSHA, parent: parent, folded: folded}, nil
}

// tryCleanupAutoWorktrees 在主检出不再被任何会话占用且并发临时工作树均已安全落地时，
// 同步受忽略产物回主仓库后，再清理临时 worktree 与分支并切回主工作目录。
func (b *MemoryBackend) tryCleanupAutoWorktrees(ctx context.Context, mainRoot string) {
	if mainRoot == "" || !b.generalSettings().SourceControl.AutoCleanupMergedWorktreesEnabled() {
		return
	}
	gitCtx, cancel := context.WithTimeout(ctx, autoCommitGitTimeout)
	defer cancel()

	type candidate struct {
		threadID  string
		wtPath    string
		branch    string
		landedSHA string
		artifacts []string
	}

	b.mu.Lock()
	runner := b.git
	if runner == nil {
		b.mu.Unlock()
		return
	}
	var list []candidate
	var unmanagedIDs []string
	for id, td := range b.threads {
		if td == nil {
			continue
		}
		if td.activeCheckoutRoot != "" && samePath(td.activeCheckoutRoot, mainRoot) {
			b.mu.Unlock()
			return
		}
		if (td.summary.IsRunning || td.runTurnID != "") && !td.autoWorktree {
			dir := td.workDir
			if dir == "" {
				dir = b.projectWorkDirLocked(td)
			}
			if dir != "" && samePath(dir, mainRoot) {
				b.mu.Unlock()
				return
			}
		}
		if td.autoWorktree && samePath(td.autoWorktreeTargetRoot, mainRoot) &&
			!td.summary.IsRunning && td.runTurnID == "" &&
			len(td.followUps) == 0 && td.pendingSend == nil &&
			td.workDir != "" && td.autoWorktreeLandedSHA != "" {
			if !b.isManagedAutoWorktreePathLocked(td.workDir, mainRoot) {
				clearAutoWorktreeLocked(td)
				unmanagedIDs = append(unmanagedIDs, id)
				continue
			}
			if b.isSetupScriptActiveLocked(td.workDir) {
				continue
			}
			list = append(list, candidate{
				threadID:  id,
				wtPath:    td.workDir,
				branch:    td.autoWorktreeBranch,
				landedSHA: td.autoWorktreeLandedSHA,
			})
		}
	}
	for i := range list {
		for _, peer := range b.threadsInWorktreeLocked(list[i].wtPath) {
			list[i].artifacts, _ = appendUniqueAutoArtifacts(list[i].artifacts, peer.autoWorktreeArtifacts...)
		}
	}
	b.mu.Unlock()

	for _, id := range unmanagedIDs {
		b.persistAutoWorktreeMeta(id, "")
	}

	for _, item := range list {
		if !b.isManagedAutoWorktreePath(item.wtPath, mainRoot) {
			continue
		}
		entries, err := runner.Status(gitCtx, item.wtPath)
		if err != nil || len(entries) > 0 {
			continue
		}
		wtHead, err := runner.RevParse(gitCtx, item.wtPath, "HEAD")
		if err != nil || wtHead != item.landedSHA {
			continue
		}
		if _, syncErr := syncAutoWorktreeIgnoredFiles(gitCtx, runner, item.wtPath, mainRoot, item.artifacts); syncErr != nil {
			log.Printf("auto-worktree cleanup sync ignored files failed (thread %s, wt %s): %v", item.threadID, item.wtPath, syncErr)
			continue
		}
		missing, err := unsyncedIgnoredFiles(gitCtx, runner, item.wtPath, mainRoot)
		if err != nil {
			log.Printf("auto-worktree cleanup list ignored files failed (thread %s, wt %s): %v", item.threadID, item.wtPath, err)
			continue
		}
		if len(missing) > 0 {
			b.noticeAutoWorktreeKept(item.threadID, item.wtPath, missing)
			continue
		}

		b.mu.Lock()
		// 二次核对主检出仍空闲且目标会话状态未变。
		busy := false
		for otherID, td := range b.threads {
			if td == nil {
				continue
			}
			if td.activeCheckoutRoot != "" && samePath(td.activeCheckoutRoot, mainRoot) {
				busy = true
				break
			}
			if (td.summary.IsRunning || td.runTurnID != "") && !td.autoWorktree {
				if dir, hasDir := b.threadWorkDirLocked(otherID); hasDir && dir != "" && samePath(dir, mainRoot) {
					busy = true
					break
				}
			}
		}
		peers := b.threadsInWorktreeLocked(item.wtPath)
		for _, peer := range peers {
			if peer.summary.IsRunning || peer.runTurnID != "" || len(peer.followUps) > 0 || peer.pendingSend != nil {
				busy = true
				break
			}
		}
		td := b.threads[item.threadID]
		if busy || td == nil || !td.autoWorktree || !samePath(td.workDir, item.wtPath) || td.autoWorktreeLandedSHA != item.landedSHA ||
			b.isSetupScriptActiveLocked(item.wtPath) || !b.isManagedAutoWorktreePathLocked(item.wtPath, mainRoot) {
			b.mu.Unlock()
			continue
		}
		summaries := b.resetThreadWorktreesLocked(peers)
		b.mu.Unlock()
		b.publishWorktreeReset(summaries)

		rmErr := runner.WorktreeRemove(gitCtx, mainRoot, item.wtPath, true)
		if rmErr != nil {
			if _, statErr := os.Stat(item.wtPath); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
				log.Printf("auto-worktree remove failed (thread %s, wt %s): %v", item.threadID, item.wtPath, rmErr)
				continue
			}
		}
		if item.branch != "" {
			_ = runner.BranchDelete(gitCtx, mainRoot, item.branch, true)
		}
		if b.isManagedAutoWorktreePath(item.wtPath, mainRoot) {
			_ = os.RemoveAll(item.wtPath)
		}
	}
}

// resetThreadWorktreesLocked 让会话离开即将或已经删除的 worktree，回到项目目录。
func (b *MemoryBackend) resetThreadWorktreesLocked(threads []*memoryThread) []wire.ThreadSummary {
	summaries := make([]wire.ThreadSummary, 0, len(threads))
	for _, td := range threads {
		td.workDir = ""
		td.summary.WorktreeRequested = false
		clearAutoWorktreeLocked(td)
		if td.sessionID != "" {
			td.sessionID = ""
			td.sessionEpoch++
			td.continuationSent = false
			b.ensureMessagesLoadedLocked(td)
			td.needsHandoff = len(td.messages) > 0
			td.reinjectGuidance = true
		}
		td.summary.UpdatedAt = b.nowLocked().Format(time.RFC3339Nano)
		summaries = append(summaries, b.summaryForPublishLocked(td))
	}
	return summaries
}

func (b *MemoryBackend) publishWorktreeReset(summaries []wire.ThreadSummary) {
	b.mu.Lock()
	hook, landHook := b.threadsChangedHook, b.autoLandHook
	b.mu.Unlock()
	for _, summary := range summaries {
		if landHook != nil {
			landHook(summary, "")
		}
		b.persistThreadWorkDir(summary.ID, "", false)
		b.RevokeInspectorPreviews(summary.ID)
		b.hub.Publish(summary.ID, nil, nil, summary)
	}
	if hook != nil {
		hook(wire.ThreadsChanged{Threads: summaries})
	}
}

// ClearRemovedWorktree 在外部或定时清理删掉指定 worktree 后，同步复位指向该目录的空闲会话，避免悬空路径。
func (b *MemoryBackend) ClearRemovedWorktree(ctx context.Context, wtPath string) {
	wtPath = strings.TrimSpace(wtPath)
	if wtPath == "" {
		return
	}
	b.mu.Lock()
	var idle []*memoryThread
	for _, td := range b.threadsInWorktreeLocked(wtPath) {
		if !td.summary.IsRunning && td.runTurnID == "" {
			idle = append(idle, td)
		}
	}
	summaries := b.resetThreadWorktreesLocked(idle)
	b.mu.Unlock()
	if len(summaries) > 0 {
		b.publishWorktreeReset(summaries)
	}
}

// UndoAutoCommit 将自动提交回退到其父提交并把改动放回工作区，保留用户原有的暂存区内容。
func (b *MemoryBackend) UndoAutoCommit(ctx context.Context, threadID, msgID string) error {
	b.mu.Lock()
	runner := b.git
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", threadID)}
	}
	b.ensureMessagesLoadedLocked(td)

	rec, hasRec := td.autoCommitRecords[msgID]
	var fallbackSHA, fallbackSubject string
	var msgFound, isUndoable bool
	for i := len(td.messages) - 1; i >= 0; i-- {
		if td.messages[i].ID == msgID {
			msgFound = true
			if td.messages[i].Kind != nil && *td.messages[i].Kind == autoCommitMessageKind {
				isUndoable = true
			}
			fallbackSHA, fallbackSubject = parseAutoCommitNoticeText(td.messages[i].Text)
			break
		}
	}
	targetRoot := rec.TargetRoot
	if targetRoot == "" {
		if td.autoWorktreeTargetRoot != "" {
			targetRoot = td.autoWorktreeTargetRoot
		} else if td.workDir != "" {
			targetRoot = td.workDir
		} else {
			targetRoot = b.projectWorkDirLocked(td)
		}
	}
	b.mu.Unlock()

	if runner == nil {
		return errors.New(locale.T("rpcGitNotEnabled"))
	}
	if !msgFound || !isUndoable {
		return errors.New(locale.T("rpcUndoAutoCommitNotFound"))
	}

	expectedSHA := rec.SHA
	if expectedSHA == "" {
		expectedSHA = fallbackSHA
	}
	subject := rec.Subject
	if subject == "" {
		subject = fallbackSubject
	}
	if !hasRec && expectedSHA == "" {
		return errors.New(locale.T("rpcUndoAutoCommitNotFound"))
	}

	root, err := runner.RepoRoot(ctx, targetRoot)
	if err != nil || root == "" {
		return errors.New(locale.T("rpcUndoAutoCommitNotFound"))
	}

	unlock := git.LockHead(root)
	defer unlock()

	curHead, err := runner.RevParse(ctx, root, "HEAD")
	if err != nil || curHead == "" {
		return errors.New(locale.T("rpcUndoAutoCommitHeadMoved"))
	}
	if (len(expectedSHA) >= 40 && curHead != expectedSHA) || !strings.HasPrefix(curHead, expectedSHA) {
		return errors.New(locale.T("rpcUndoAutoCommitHeadMoved"))
	}
	if refs, err := runner.RefsContaining(ctx, root, curHead); err != nil || len(refs) > 0 {
		return errors.New(locale.T("rpcUndoAutoCommitPushed"))
	}
	parents, err := runner.CommitParents(ctx, root, curHead)
	if err != nil || len(parents) != 1 {
		return errors.New(locale.T("rpcUndoAutoCommitNoParent"))
	}
	if _, err := runner.AdvanceHead(ctx, root, curHead, parents[0]); err != nil {
		return err
	}

	if subject == "" {
		if msg, merr := runner.CommitMessage(ctx, root, curHead); merr == nil {
			subject = firstLineText(msg)
		}
	}
	undoneText := locale.T("rpcNoticeAutoCommitUndone", "sha", shortCommitSHA(curHead), "subject", subject)

	nowTime := time.Now().UTC()
	var (
		updated   wire.ThreadMessage
		summary   wire.ThreadSummary
		persisted bool
	)
	b.mu.Lock()
	if cur := b.threads[threadID]; cur != nil {
		b.ensureMessagesLoadedLocked(cur)
		if cur.liveCommitSHA == curHead || cur.liveCommitMsgID == msgID {
			cur.liveCommitSHA = ""
			cur.liveCommitMsgID = ""
		}
		delete(cur.autoCommitRecords, msgID)
		for i := len(cur.messages) - 1; i >= 0; i-- {
			if cur.messages[i].ID == msgID {
				k := autoCommitUndoneMessageKind
				cur.messages[i].Kind = &k
				cur.messages[i].Text = undoneText
				cur.summary.UpdatedAt = nowTime.Format(time.RFC3339Nano)
				updated = cur.messages[i]
				summary = b.summaryForPublishLocked(cur)
				persisted = true
				break
			}
		}
	}
	b.mu.Unlock()

	if persisted {
		b.persistMessages(threadID, []wire.ThreadMessage{updated})
		b.hub.Publish(threadID, []wire.ThreadMessage{updated}, nil, summary)
	}
	return nil
}

func parseAutoCommitNoticeText(text string) (shaPrefix, subject string) {
	left, right, ok := strings.Cut(text, " · ")
	if !ok {
		return "", ""
	}
	fields := strings.Fields(strings.TrimSpace(left))
	if len(fields) == 0 {
		return "", strings.TrimSpace(right)
	}
	return fields[len(fields)-1], strings.TrimSpace(right)
}

func defaultSingleAgentCommitMessage(userPrompt string, paths []string) (subject, message string) {
	prompt := firstLineText(userPrompt)
	commitType := singleAgentCommitType(prompt, paths)
	rest := prompt
	for _, prefix := range []string{"feat", "fix", "refactor", "test", "docs", "style", "perf", "chore"} {
		lower := strings.ToLower(prompt)
		if strings.HasPrefix(lower, prefix+":") || strings.HasPrefix(lower, prefix+"：") {
			rest = strings.TrimSpace(prompt[len(prefix)+1:])
			if strings.HasPrefix(rest, "：") {
				rest = strings.TrimSpace(strings.TrimPrefix(rest, "："))
			}
			break
		}
	}
	if rest == "" {
		subject = commitType + ": auto-commit edits"
	} else {
		subject = truncateCommitRunes(commitType+": "+rest, 72)
	}
	return subject, subject
}

func singleAgentCommitType(prompt string, paths []string) string {
	lower := strings.ToLower(prompt)
	for _, group := range []struct {
		typ   string
		words []string
	}{
		{"fix", []string{"修复", "修正", "fix", "bug", "崩溃", "报错"}},
		{"refactor", []string{"重构", "拆分", "重命名", "refactor"}},
		{"docs", []string{"文档", "readme", "docs"}},
		{"test", []string{"测试", "test"}},
		{"feat", []string{"新增", "添加", "支持", "实现", "feat"}},
	} {
		for _, w := range group.words {
			if strings.Contains(lower, w) {
				return group.typ
			}
		}
	}
	allTest, allDocs := len(paths) > 0, len(paths) > 0
	for _, p := range paths {
		sl := filepath.ToSlash(strings.TrimSpace(p))
		if !strings.HasSuffix(sl, "_test.go") && !strings.Contains(sl, "/testdata/") {
			allTest = false
		}
		if !strings.HasSuffix(strings.ToLower(sl), ".md") && !strings.HasPrefix(sl, "docs/") {
			allDocs = false
		}
	}
	if allTest {
		return "test"
	}
	if allDocs {
		return "docs"
	}
	return "feat"
}

func truncateCommitRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

type autoCommitSnapshotEntry struct {
	rel     string
	exists  bool
	mode    os.FileMode
	data    []byte
	symlink string
}

type autoCommitFileSnapshot struct {
	root  string
	files []autoCommitSnapshotEntry
}

func snapshotAutoCommitFiles(root string, paths []string) (*autoCommitFileSnapshot, error) {
	snap := &autoCommitFileSnapshot{root: root}
	seen := make(map[string]struct{})
	for _, p := range paths {
		rel := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if rel == "" || rel == "." || strings.HasPrefix(rel, "../") {
			continue
		}
		if _, ok := seen[rel]; ok {
			continue
		}
		seen[rel] = struct{}{}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		e := autoCommitSnapshotEntry{rel: rel}
		info, err := os.Lstat(abs)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(abs)
			if err != nil {
				return nil, err
			}
			e.exists, e.mode, e.symlink = true, info.Mode(), target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(abs)
			if err != nil {
				return nil, err
			}
			e.exists, e.mode, e.data = true, info.Mode().Perm(), data
		default:
			continue
		}
		snap.files = append(snap.files, e)
	}
	return snap, nil
}

func (s *autoCommitFileSnapshot) restore() error {
	var failed []string
	for _, e := range s.files {
		abs := filepath.Join(s.root, filepath.FromSlash(e.rel))
		if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, e.rel)
			continue
		}
		if !e.exists {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			failed = append(failed, e.rel)
			continue
		}
		var err error
		if e.symlink != "" {
			err = os.Symlink(e.symlink, abs)
		} else if err = os.WriteFile(abs, e.data, e.mode); err == nil {
			err = os.Chmod(abs, e.mode)
		}
		if err != nil {
			failed = append(failed, e.rel)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to restore files: %s", strings.Join(failed, ", "))
	}
	return nil
}
