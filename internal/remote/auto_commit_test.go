package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mcode/internal/config"
	"mcode/internal/git"
	"mcode/internal/harness"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
	"mcode/internal/testenv"
)

func runAutoGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func newAutoCommitEnv(t *testing.T, h harness.Harness, withInitialCommit bool) (*MemoryBackend, string) {
	t.Helper()
	testenv.TempHome(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable not found")
	}

	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	runAutoGit(t, repoDir, "init", "-q")
	runAutoGit(t, repoDir, "config", "user.name", "Tester")
	runAutoGit(t, repoDir, "config", "user.email", "tester@example.com")
	if withInitialCommit {
		writeRepoFile(t, repoDir, "a.txt", "line 1: base\nline 2: base\nline 3: base\n")
		writeRepoFile(t, repoDir, "user.txt", "user base\n")
		runAutoGit(t, repoDir, "add", ".")
		runAutoGit(t, repoDir, "commit", "-q", "-m", "initial")
	}

	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	t.Cleanup(hub.Close)
	st, err := store.OpenTestPath(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatalf("store.OpenTestPath: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	b := NewMemoryBackend(hub)
	t.Cleanup(b.Close)
	if err := b.AttachStore(context.Background(), st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	b.SetDataDir(dataDir)
	b.SetGitRunner(git.NewRunner("", 4))
	b.SetHarness(h, repoDir, harness.ModeAgent)
	b.SetGeneralSettingsFunc(func() config.Config {
		return config.Defaults()
	})
	b.SetAutoCommit(true, nil)
	b.AddProject(wire.ProjectSummary{ID: "p1", Name: "Proj", Path: repoDir})
	return b, repoDir
}

func commitCount(t *testing.T, dir string) int {
	t.Helper()
	out := runAutoGit(t, dir, "rev-list", "--count", "HEAD")
	n, err := strconv.Atoi(out)
	if err != nil {
		t.Fatalf("parse rev-list count %q: %v", out, err)
	}
	return n
}

func findAutoCommitMessages(msgs []wire.ThreadMessage) []wire.ThreadMessage {
	var out []wire.ThreadMessage
	for _, m := range msgs {
		if m.Kind != nil && (*m.Kind == autoCommitMessageKind || *m.Kind == autoCommitUndoneMessageKind) {
			out = append(out, m)
		}
	}
	return out
}

func TestAutoCommit_TurnCommitFoldAndExternalReset(t *testing.T) {
	ctx := context.Background()
	step := 0
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		step++
		switch step {
		case 1:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: user-unstaged\nline 2: base\nline 3: agent-1\n")
		case 2:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: user-unstaged\nline 2: base\nline 3: agent-2\n")
		case 3:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: user-unstaged\nline 2: base\nline 3: agent-3\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}

	b, repoDir := newAutoCommitEnv(t, h, true)
	baseHead := runAutoGit(t, repoDir, "rev-parse", "HEAD")

	// 用户预先修改 a.txt 第 1 行（未提交）以及 user.txt（已暂存）。
	writeRepoFile(t, repoDir, "user.txt", "user staged\n")
	runAutoGit(t, repoDir, "add", "user.txt")
	writeRepoFile(t, repoDir, "a.txt", "line 1: user-unstaged\nline 2: base\nline 3: base\n")

	created, err := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	tid := created.ThreadID

	// 第 1 轮：自动生成第 1 个活提交。
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "实现第 1 步"}); err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	waitThreadIdle(t, b, ctx, tid)

	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("第 1 轮后提交数 = %d, want 2", got)
	}
	head1 := runAutoGit(t, repoDir, "rev-parse", "HEAD")
	if got := runAutoGit(t, repoDir, "cat-file", "-p", head1+":a.txt"); got != "line 1: base\nline 2: base\nline 3: agent-1" {
		t.Fatalf("第 1 轮提交内容混入了用户未提交第 1 行:\n%s", got)
	}
	if got := readRepoFile(t, repoDir, "a.txt"); got != "line 1: user-unstaged\nline 2: base\nline 3: agent-1\n" {
		t.Fatalf("第 1 轮后工作区内容被改写:\n%s", got)
	}
	if cached := runAutoGit(t, repoDir, "diff", "--cached", "user.txt"); !strings.Contains(cached, "user staged") {
		t.Fatalf("user.txt 暂存区丢失: %s", cached)
	}

	// 第 2 轮：自动折叠进 baseHead，总提交数仍为 2，且旧消息不再可撤销。
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "完善第 2 步"}); err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	waitThreadIdle(t, b, ctx, tid)

	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("第 2 轮折叠后提交数 = %d, want 2", got)
	}
	head2 := runAutoGit(t, repoDir, "rev-parse", "HEAD")
	if head2 == head1 {
		t.Fatal("折叠后 HEAD 应更新为新哈希")
	}
	if parent := runAutoGit(t, repoDir, "rev-parse", head2+"^"); parent != baseHead {
		t.Fatalf("折叠提交父节点 = %s, want %s", parent, baseHead)
	}
	hist, _ := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tid})
	acMsgs := findAutoCommitMessages(hist.Messages)
	if len(acMsgs) != 1 || *acMsgs[0].Kind != autoCommitMessageKind {
		t.Fatalf("折叠后应只保留 1 条 auto_commit 消息，实得 %+v", acMsgs)
	}

	// 外部手动新建提交后，第 3 轮开启新提交（不改写外部提交）。
	writeRepoFile(t, repoDir, "ext.txt", "external\n")
	runAutoGit(t, repoDir, "add", "ext.txt")
	runAutoGit(t, repoDir, "commit", "-q", "-m", "manual external")
	extHead := runAutoGit(t, repoDir, "rev-parse", "HEAD")

	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "第 3 步"}); err != nil {
		t.Fatalf("SendMessage 3: %v", err)
	}
	waitThreadIdle(t, b, ctx, tid)

	if got := commitCount(t, repoDir); got != 4 {
		t.Fatalf("外部提交后第 3 轮提交数 = %d, want 4", got)
	}
	head3 := runAutoGit(t, repoDir, "rev-parse", "HEAD")
	if parent := runAutoGit(t, repoDir, "rev-parse", head3+"^"); parent != extHead {
		t.Fatalf("第 3 轮不应折叠外部提交：parent=%s want=%s", parent, extHead)
	}
}

func TestAutoCommit_DescribeUpgradeAndUndo(t *testing.T) {
	ctx := context.Background()
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: base\nline 2: upgraded\nline 3: base\n")
		emit(harness.Event{Type: harness.EventText, Text: "updated"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)

	descDone := make(chan struct{})
	b.SetAutoCommit(true, func(_ context.Context, diff string) (string, error) {
		defer close(descDone)
		if !strings.Contains(diff, "+line 2: upgraded") {
			t.Errorf("Describe diff 缺少改动: %s", diff)
		}
		return "feat(core): AI 升级提交说明", nil
	})

	writeRepoFile(t, repoDir, "user.txt", "keep staged\n")
	runAutoGit(t, repoDir, "add", "user.txt")

	created, err := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	tid := created.ThreadID
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "改第二行"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitThreadIdle(t, b, ctx, tid)

	select {
	case <-descDone:
	case <-time.After(5 * time.Second):
		t.Fatal("等待异步 Describe 超时")
	}

	deadline := time.Now().Add(5 * time.Second)
	var commitMsg wire.ThreadMessage
	for time.Now().Before(deadline) {
		headMsg := runAutoGit(t, repoDir, "log", "-1", "--format=%s")
		hist, _ := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tid})
		msgs := findAutoCommitMessages(hist.Messages)
		if headMsg == "feat(core): AI 升级提交说明" && len(msgs) == 1 && strings.Contains(msgs[0].Text, "AI 升级提交说明") {
			commitMsg = msgs[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if commitMsg.ID == "" {
		t.Fatalf("异步提交说明未完成更新，HEAD=%q", runAutoGit(t, repoDir, "log", "-1", "--format=%B"))
	}

	// 若被其他分支包含，拒绝撤销。
	runAutoGit(t, repoDir, "branch", "pinned-branch")
	if err := b.UndoAutoCommit(ctx, tid, commitMsg.ID); err == nil {
		t.Fatal("提交被其他分支引用时应拒绝撤销")
	}
	runAutoGit(t, repoDir, "branch", "-D", "pinned-branch")

	// 一键撤销成功：HEAD 回退、工作区保留改动、user.txt 暂存不丢。
	if err := b.UndoAutoCommit(ctx, tid, commitMsg.ID); err != nil {
		t.Fatalf("UndoAutoCommit: %v", err)
	}
	if got := commitCount(t, repoDir); got != 1 {
		t.Fatalf("撤销后提交数 = %d, want 1", got)
	}
	if got := readRepoFile(t, repoDir, "a.txt"); !strings.Contains(got, "line 2: upgraded") {
		t.Fatalf("撤销后改动应留在工作区:\n%s", got)
	}
	if cached := runAutoGit(t, repoDir, "diff", "--cached", "user.txt"); !strings.Contains(cached, "keep staged") {
		t.Fatalf("撤销后 user.txt 暂存区丢失: %s", cached)
	}
	hist, _ := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tid})
	msgs := findAutoCommitMessages(hist.Messages)
	if len(msgs) != 1 || *msgs[0].Kind != autoCommitUndoneMessageKind {
		t.Fatalf("撤销后消息状态不对: %+v", msgs)
	}
}

func TestAutoCommit_SkipsAndEmptyRepo(t *testing.T) {
	ctx := context.Background()

	// 1. 开关关闭、Plan、编排开启、代理自提交、冲突标记均跳过自动提交。
	mode := "none"
	lastPrompt := ""
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		lastPrompt = turn.Prompt
		switch mode {
		case "chat":
		case "self-commit":
			writeRepoFile(t, turn.WorkDir, "self.txt", "self\n")
			runAutoGit(t, turn.WorkDir, "add", "self.txt")
			runAutoGit(t, turn.WorkDir, "commit", "-q", "-m", "agent commit")
		case "conflict-marker":
			writeRepoFile(t, turn.WorkDir, "a.txt", "<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n")
		default:
			writeRepoFile(t, turn.WorkDir, "edit.txt", mode+"\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	}}

	b, repoDir := newAutoCommitEnv(t, h, true)
	var autoEnabled atomicBool
	autoEnabled.set(false)
	b.SetGeneralSettingsFunc(func() config.Config {
		cfg := config.Defaults()
		v := autoEnabled.get()
		cfg.SourceControl.AutoCommit = &v
		return cfg
	})
	created, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tid := created.ThreadID
	// 自动提交说明只出现在会自动提交的回合。
	assertNote := func(want bool) {
		t.Helper()
		if got := strings.Contains(lastPrompt, autoCommitPrompt); got != want {
			t.Fatalf("%s 回合附带自动提交说明 = %v, want %v", mode, got, want)
		}
	}
	countNotice := func(text string) (n int) {
		t.Helper()
		hist, err := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tid})
		if err != nil {
			t.Fatalf("ThreadHistory: %v", err)
		}
		for _, m := range hist.Messages {
			if strings.Contains(m.Text, text) {
				n++
			}
		}
		return n
	}

	mode = "disabled"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "disabled"})
	waitThreadIdle(t, b, ctx, tid)
	if commitCount(t, repoDir) != 1 {
		t.Fatalf("开关关闭不应提交")
	}
	assertNote(false)
	_ = os.Remove(filepath.Join(repoDir, "edit.txt"))

	autoEnabled.set(true)
	mode = "plan"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "plan", Options: &wire.ComposerOptions{InteractionMode: optionalString("plan")}})
	waitThreadIdle(t, b, ctx, tid)
	if commitCount(t, repoDir) != 1 {
		t.Fatalf("Plan 模式不应提交")
	}
	// 计划可能在同一轮获批并实施，所以 Plan 回合也附说明。
	assertNote(true)
	_ = os.Remove(filepath.Join(repoDir, "edit.txt"))

	swarmOn := false
	b.SetSwarm(true, func(string) bool { return swarmOn })
	swarmOn = true
	mode = "swarm"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "swarm"})
	waitThreadIdle(t, b, ctx, tid)
	if commitCount(t, repoDir) != 1 {
		t.Fatalf("开启编排不应走单代理提交")
	}
	assertNote(false)
	_ = os.Remove(filepath.Join(repoDir, "edit.txt"))
	swarmOn = false

	mode = "self-commit"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "self"})
	waitThreadIdle(t, b, ctx, tid)
	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("代理自提交后提交数 = %d, want 2", got)
	}
	if msg := runAutoGit(t, repoDir, "log", "-1", "--format=%s"); msg != "agent commit" {
		t.Fatalf("不应改写代理自己的提交: %q", msg)
	}
	assertNote(true)

	mode = "conflict-marker"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "markers"})
	waitThreadIdle(t, b, ctx, tid)
	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("存在冲突标记应跳过自动提交，提交数=%d", got)
	}

	// 1b. 处于 rebase 中（OpState 非空）应跳过自动提交。
	gitDirPath := runAutoGit(t, repoDir, "rev-parse", "--git-dir")
	if !filepath.IsAbs(gitDirPath) {
		gitDirPath = filepath.Join(repoDir, gitDirPath)
	}
	rebaseDir := filepath.Join(gitDirPath, "rebase-merge")
	if err := os.MkdirAll(rebaseDir, 0o755); err != nil {
		t.Fatalf("mkdir rebase-merge: %v", err)
	}
	mode = "during-rebase"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "rebase"})
	waitThreadIdle(t, b, ctx, tid)
	// 同样在 rebase 中，没有改动的回合不提示。
	mode = "chat"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "chat"})
	waitThreadIdle(t, b, ctx, tid)
	if got := countNotice("仓库正在进行 rebase"); got != 1 {
		t.Fatalf("rebase 跳过提示条数 = %d, want 1", got)
	}
	_ = os.RemoveAll(rebaseDir)
	_ = os.Remove(filepath.Join(repoDir, "edit.txt"))
	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("rebase 期间不应自动提交，提交数=%d", got)
	}

	// 1b2. git 命令失败时提示改动没有提交。
	headLock := filepath.Join(gitDirPath, "HEAD.lock")
	if err := os.WriteFile(headLock, nil, 0o644); err != nil {
		t.Fatalf("write HEAD.lock: %v", err)
	}
	mode = "git-error"
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "git error"})
	waitThreadIdle(t, b, ctx, tid)
	_ = os.Remove(headLock)
	_ = os.Remove(filepath.Join(repoDir, "edit.txt"))
	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("git 出错时不应产生提交，提交数=%d", got)
	}
	if got := countNotice("自动提交失败"); got != 1 {
		t.Fatalf("失败提示条数 = %d, want 1", got)
	}

	// 1c. 回合被中断应跳过自动提交。
	intEntered := make(chan struct{})
	intDone := make(chan struct{})
	bInt, intDir := newAutoCommitEnv(t, &customRunHarness{runFn: func(runCtx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: interrupted\n")
		close(intEntered)
		<-runCtx.Done()
		close(intDone)
		return runCtx.Err()
	}}, true)
	cInt, _ := bInt.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	_, _ = bInt.SendMessage(ctx, wire.SendMessageParams{ThreadID: cInt.ThreadID, Text: "interrupt"})
	<-intEntered
	_, _ = bInt.InterruptCurrent(ctx, cInt.ThreadID)
	<-intDone
	waitThreadIdle(t, bInt, ctx, cInt.ThreadID)
	if got := commitCount(t, intDir); got != 1 {
		t.Fatalf("中断回合不应自动提交，提交数=%d", got)
	}

	// 2. 空仓库无 HEAD 首次修改走 CommitPaths 创建首个提交。
	emptyH := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		writeRepoFile(t, turn.WorkDir, "first.txt", "hello empty repo\n")
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	}}
	bEmpty, emptyDir := newAutoCommitEnv(t, emptyH, false)
	c2, _ := bEmpty.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	_, _ = bEmpty.SendMessage(ctx, wire.SendMessageParams{ThreadID: c2.ThreadID, Text: "初始化文件"})
	waitThreadIdle(t, bEmpty, ctx, c2.ThreadID)
	if got := commitCount(t, emptyDir); got != 1 {
		t.Fatalf("空仓库首次提交数 = %d, want 1", got)
	}
}

func TestAutoCommit_ConcurrentUpgradeWorktreeAndCleanup(t *testing.T) {
	ctx := context.Background()
	aEntered := make(chan struct{})
	aRelease := make(chan struct{})
	var aReleaseOnce sync.Once
	releaseA := func() { aReleaseOnce.Do(func() { close(aRelease) }) }
	t.Cleanup(releaseA)

	var mu sync.Mutex
	workDirs := make(map[string]string)

	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		mu.Lock()
		workDirs[turn.ThreadID] = turn.WorkDir
		mu.Unlock()
		switch {
		case strings.Contains(turn.Prompt, "THREAD_A"):
			close(aEntered)
			<-aRelease
			writeRepoFile(t, turn.WorkDir, "file_a.txt", "from A\n")
		case strings.Contains(turn.Prompt, "THREAD_B"):
			writeRepoFile(t, turn.WorkDir, "file_b.txt", "from B\n")
		case strings.Contains(turn.Prompt, "THREAD_C"):
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: C-conflict\nline 2: base\nline 3: base\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}

	b, repoDir := newAutoCommitEnv(t, h, true)
	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})

	// 主工作区放一份用户未提交改动：并发建 worktree 时绝不可搬走它。
	writeRepoFile(t, repoDir, "user.txt", "keep in main\n")

	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "THREAD_A"}); err != nil {
		t.Fatalf("SendMessage A: %v", err)
	}
	<-aEntered

	// A 仍在主仓库运行时启动 B：B 必须自动切入独立 worktree 并三方合回主分支。
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "THREAD_B"}); err != nil {
		t.Fatalf("SendMessage B: %v", err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)

	mu.Lock()
	wtB := workDirs[tB.ThreadID]
	mu.Unlock()
	if wtB == "" || samePath(wtB, repoDir) {
		t.Fatalf("并发会话 B 应升级到独立 worktree，实得 workDir=%q", wtB)
	}
	// 主工作区的未提交 user.txt 必须保留，B 的 file_b.txt 已自动合回主分支！
	if got := readRepoFile(t, repoDir, "user.txt"); got != "keep in main\n" {
		t.Fatalf("主工作区未提交文件被搬走或改写: %q", got)
	}
	if got := readRepoFile(t, repoDir, "file_b.txt"); got != "from B\n" {
		t.Fatalf("B 的改动未合回主分支: %q", got)
	}

	// 放行 A，A 也完成后，B 的临时 worktree 应被自动清理且切回主工作区。
	releaseA()
	waitThreadIdle(t, b, ctx, tA.ThreadID)

	deadline := time.Now().Add(5 * time.Second)
	cleaned := false
	for time.Now().Before(deadline) {
		wd, _ := b.ThreadWorkDir(tB.ThreadID)
		if samePath(wd, repoDir) {
			if _, statErr := os.Stat(wtB); os.IsNotExist(statErr) {
				cleaned = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !cleaned {
		wd, _ := b.ThreadWorkDir(tB.ThreadID)
		t.Fatalf("并发结束后 B 的临时 worktree 未自动清理并切回主工作区: workDir=%q wtB=%q", wd, wtB)
	}

	// 冲突保护验证：A2 阻塞期间让 C 在旧 HEAD 切出并发 worktree，再推进主分支冲突修改并释放 C。
	a2Entered := make(chan struct{})
	a2Release := make(chan struct{})
	var a2ReleaseOnce sync.Once
	releaseA2 := func() { a2ReleaseOnce.Do(func() { close(a2Release) }) }
	t.Cleanup(releaseA2)

	cEntered := make(chan struct{})
	cRelease := make(chan struct{})
	var cReleaseOnce sync.Once
	releaseC := func() { cReleaseOnce.Do(func() { close(cRelease) }) }
	t.Cleanup(releaseC)

	h.runFn = func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		mu.Lock()
		workDirs[turn.ThreadID] = turn.WorkDir
		mu.Unlock()
		if strings.Contains(turn.Prompt, "THREAD_A2") {
			close(a2Entered)
			<-a2Release
		} else if strings.Contains(turn.Prompt, "THREAD_C") {
			close(cEntered)
			<-cRelease
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: C-conflict\nline 2: base\nline 3: base\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}
	tC, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "THREAD_A2"})
	<-a2Entered

	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tC.ThreadID, Text: "THREAD_C"})
	<-cEntered

	// C 已基于旧 HEAD 建好 worktree 后，主分支提交冲突修改到 a.txt 第 1 行。
	writeRepoFile(t, repoDir, "a.txt", "line 1: main-conflict\nline 2: base\nline 3: base\n")
	runAutoGit(t, repoDir, "add", "a.txt")
	runAutoGit(t, repoDir, "commit", "-q", "-m", "main conflict")

	releaseC()
	waitThreadIdle(t, b, ctx, tC.ThreadID)
	releaseA2()
	waitThreadIdle(t, b, ctx, tA.ThreadID)

	// 冲突未合回主分支，C 的 worktree 与分支必须保留，并有冲突提示。
	wdC, _ := b.ThreadWorkDir(tC.ThreadID)
	if samePath(wdC, repoDir) {
		t.Fatalf("存在冲突未合回的 worktree 不得被清理: workDir=%q", wdC)
	}
	if _, err := os.Stat(wdC); err != nil {
		t.Fatalf("冲突 worktree 目录应保留: %v", err)
	}
	if got := readRepoFile(t, repoDir, "a.txt"); !strings.Contains(got, "line 1: main-conflict") {
		t.Fatalf("主分支不应被冲突改动覆盖:\n%s", got)
	}
	histC, _ := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tC.ThreadID})
	foundConflictNotice := false
	for _, m := range histC.Messages {
		if m.Role == "system" && strings.Contains(m.Text, "冲突") && strings.Contains(m.Text, "a.txt") {
			foundConflictNotice = true
			break
		}
	}
	if !foundConflictNotice {
		t.Fatalf("C 会话历史应包含合回冲突提示，实际消息：%v", histC.Messages)
	}
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (a *atomicBool) set(v bool) {
	a.mu.Lock()
	a.v = v
	a.mu.Unlock()
}

func (a *atomicBool) get() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.v
}

// 回归测试 P0-1：空闲自动 worktree 会话切回主仓库，或指向非受管目录时，自动清理绝不可删除主仓库或非受管目录。
func TestAutoCommit_SwitchBackToMainDoesNotDeleteMainOrUnmanaged(t *testing.T) {
	ctx := context.Background()
	aEntered := make(chan struct{})
	aRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseA := func() { releaseOnce.Do(func() { close(aRelease) }) }
	t.Cleanup(releaseA)

	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		if strings.Contains(turn.Prompt, "HOLD_A") {
			close(aEntered)
			<-aRelease
		}
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)

	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})

	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_A"}); err != nil {
		t.Fatalf("SendMessage A: %v", err)
	}
	<-aEntered

	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "UPGRADE_B"}); err != nil {
		t.Fatalf("SendMessage B: %v", err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)

	// 手动将 B 切回主仓库后，清理逻辑不得删除主仓库，且应清除 autoWorktree 状态。
	if err := b.SetThreadWorkDir(tB.ThreadID, repoDir); err != nil {
		t.Fatalf("SetThreadWorkDir(main): %v", err)
	}
	b.mu.Lock()
	if tdB := b.threads[tB.ThreadID]; tdB == nil || tdB.autoWorktree {
		b.mu.Unlock()
		t.Fatalf("手动切目录后应清除 autoWorktree 状态: %+v", tdB)
	}
	b.mu.Unlock()

	releaseA()
	waitThreadIdle(t, b, ctx, tA.ThreadID)
	b.tryCleanupAutoWorktrees(ctx, repoDir)

	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		t.Fatalf("主仓库 .git 被破坏或删除: %v", err)
	}
	if got := readRepoFile(t, repoDir, "a.txt"); !strings.Contains(got, "line 1: base") {
		t.Fatalf("主仓库文件丢失: %q", got)
	}

	// 即便异常状态下 td.autoWorktree 为 true 且 td.workDir 指向非受管目录，tryCleanupAutoWorktrees 也必须拒绝删除。
	unmanagedDir := filepath.Join(t.TempDir(), "user-manual-dir")
	if err := os.MkdirAll(unmanagedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, unmanagedDir, "keep.txt", "important\n")
	headSHA := runAutoGit(t, repoDir, "rev-parse", "HEAD")

	b.mu.Lock()
	tdB := b.threads[tB.ThreadID]
	tdB.workDir = unmanagedDir
	tdB.autoWorktree = true
	tdB.autoWorktreeTargetRoot = repoDir
	tdB.autoWorktreeLandedSHA = headSHA
	b.mu.Unlock()

	b.tryCleanupAutoWorktrees(ctx, repoDir)

	if got := readRepoFile(t, unmanagedDir, "keep.txt"); got != "important\n" {
		t.Fatalf("非受管目录不得被自动清理删除: %q", got)
	}
	b.mu.Lock()
	stillAuto := b.threads[tB.ThreadID].autoWorktree
	b.mu.Unlock()
	if stillAuto {
		t.Fatal("检测到非受管目录后应清除 autoWorktree 标记")
	}
}

// 回归测试 P0-2（复现 df719689）：自动 worktree 仅写入 .gitignore 忽略的 .mcode/design 设计稿时，
// 回合结束与自动清理都必须先同步回主仓库，确保工作树删除后主仓库设计稿完整保留。
func TestAutoCommit_SyncsIgnoredDesignArtifactsBeforeCleanup(t *testing.T) {
	ctx := context.Background()
	aEntered := make(chan struct{})
	aRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseA := func() { releaseOnce.Do(func() { close(aRelease) }) }
	t.Cleanup(releaseA)

	writeWTFile := func(dir, rel, content string) error {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(content), 0o644)
	}
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		switch {
		case strings.Contains(turn.Prompt, "HOLD_A"):
			close(aEntered)
			<-aRelease
		case strings.Contains(turn.Prompt, "DESIGN_ONLY"):
			if err := writeWTFile(turn.WorkDir, ".mcode/design/settings-reorg.html", "<html><body>reorg</body></html>\n"); err != nil {
				return err
			}
		case strings.Contains(turn.Prompt, "TRACKED_AND_IGNORED"):
			if err := writeWTFile(turn.WorkDir, "a.txt", "line 1: base\nline 2: edited\nline 3: base\n"); err != nil {
				return err
			}
			if err := writeWTFile(turn.WorkDir, "ignored_local.txt", "local ignored note\n"); err != nil {
				return err
			}
			emit(harness.Event{
				Type:     harness.EventToolStart,
				ToolID:   "w1",
				ToolName: "write_file",
				Input:    []byte(`{"Path":"ignored_local.txt"}`),
			})
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	writeRepoFile(t, repoDir, ".gitignore", ".mcode/\nignored_local.txt\n")
	runAutoGit(t, repoDir, "add", ".gitignore")
	runAutoGit(t, repoDir, "commit", "-q", "-m", "add gitignore")

	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_A"}); err != nil {
		t.Fatalf("SendMessage A: %v", err)
	}
	<-aEntered

	// 1. B 仅产出 .mcode/design/settings-reorg.html（无 Git 跟踪提交）。
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "DESIGN_ONLY"}); err != nil {
		t.Fatalf("SendMessage B1: %v", err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)
	wtB, _ := b.ThreadWorkDir(tB.ThreadID)
	if samePath(wtB, repoDir) {
		t.Fatalf("B 应已升级到自动 worktree，实得 %q", wtB)
	}
	b.RecordAutoWorktreeArtifact(tB.ThreadID, ".mcode/design/settings-reorg.html")

	// 2. B 第二轮既有跟踪改动，又有通过工具触碰的任意忽略文件 ignored_local.txt。
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "TRACKED_AND_IGNORED"}); err != nil {
		t.Fatalf("SendMessage B2: %v", err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)

	releaseA()
	waitThreadIdle(t, b, ctx, tA.ThreadID)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		wd, _ := b.ThreadWorkDir(tB.ThreadID)
		if samePath(wd, repoDir) {
			if _, statErr := os.Stat(wtB); os.IsNotExist(statErr) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	wdB, _ := b.ThreadWorkDir(tB.ThreadID)
	if !samePath(wdB, repoDir) {
		t.Fatalf("B 应已切回主仓库，实得 %q", wdB)
	}
	if got := readRepoFile(t, repoDir, ".mcode/design/settings-reorg.html"); !strings.Contains(got, "reorg") {
		t.Fatalf("主仓库缺少同步的设计稿: %q", got)
	}
	if got := readRepoFile(t, repoDir, "ignored_local.txt"); got != "local ignored note\n" {
		t.Fatalf("主仓库缺少同步的触碰忽略文件: %q", got)
	}
	if got := readRepoFile(t, repoDir, "a.txt"); !strings.Contains(got, "line 2: edited") {
		t.Fatalf("主仓库缺少跟踪改动: %q", got)
	}
}

// 回归测试 P1-4：自动 worktree 元数据落库并在重启重建 MemoryBackend 后恢复，仍可正常合回并清理。
func TestAutoCommit_PersistsMetaAcrossRestart(t *testing.T) {
	testenv.TempHome(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable not found")
	}
	ctx := context.Background()
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	dataDir := filepath.Join(root, "data")
	_ = os.MkdirAll(repoDir, 0o755)
	_ = os.MkdirAll(dataDir, 0o755)
	runAutoGit(t, repoDir, "init", "-q")
	runAutoGit(t, repoDir, "config", "user.name", "Tester")
	runAutoGit(t, repoDir, "config", "user.email", "tester@example.com")
	writeRepoFile(t, repoDir, "a.txt", "base\n")
	runAutoGit(t, repoDir, "add", ".")
	runAutoGit(t, repoDir, "commit", "-q", "-m", "initial")

	dbPath := filepath.Join(root, "persist.db")
	newBackend := func(fn func(context.Context, harness.Turn, func(harness.Event)) error) (*MemoryBackend, *store.Store, *StreamHub) {
		hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
		st, err := store.OpenTestPath(dbPath)
		if err != nil {
			t.Fatalf("OpenTestPath: %v", err)
		}
		b := NewMemoryBackend(hub)
		if err := b.AttachStore(ctx, st); err != nil {
			t.Fatalf("AttachStore: %v", err)
		}
		b.SetDataDir(dataDir)
		b.SetGitRunner(git.NewRunner("", 4))
		b.SetHarness(&customRunHarness{runFn: fn}, repoDir, harness.ModeAgent)
		b.SetGeneralSettingsFunc(func() config.Config { return config.Defaults() })
		b.SetAutoCommit(true, nil)
		b.AddProject(wire.ProjectSummary{ID: "p1", Name: "Proj", Path: repoDir})
		return b, st, hub
	}

	// tB2 升级并停留在自动 worktree 时关闭后端，再在重启后的 b3 中恢复并合回清理。
	a2Entered := make(chan struct{})
	a2Release := make(chan struct{})
	var release2Once sync.Once
	releaseA2 := func() { release2Once.Do(func() { close(a2Release) }) }
	t.Cleanup(releaseA2)

	b2, st2, hub2 := newBackend(func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		if strings.Contains(turn.Prompt, "HOLD_A") {
			close(a2Entered)
			<-a2Release
		} else {
			writeRepoFile(t, turn.WorkDir, "from_b.txt", "turn1\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	})
	tA2, _ := b2.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB2, _ := b2.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	_, _ = b2.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA2.ThreadID, Text: "HOLD_A"})
	<-a2Entered
	_, _ = b2.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB2.ThreadID, Text: "B_TURN1"})
	waitThreadIdle(t, b2, ctx, tB2.ThreadID)
	wtB, _ := b2.ThreadWorkDir(tB2.ThreadID)
	if samePath(wtB, repoDir) {
		t.Fatalf("tB2 应停留在自动 worktree，实得 %q", wtB)
	}
	releaseA2()
	// 立即关闭 b2，在重启后的 b3 中继续跑 B_TURN2 并触发清理。
	b2.Close()
	hub2.Close()
	_ = st2.Close()

	b3, st3, hub3 := newBackend(func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		writeRepoFile(t, turn.WorkDir, "after_restart.txt", "recovered\n")
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	})
	t.Cleanup(func() { b3.Close(); hub3.Close(); _ = st3.Close() })

	b3.mu.Lock()
	restored := b3.threads[tB2.ThreadID]
	isAuto := restored != nil && restored.autoWorktree && samePath(restored.autoWorktreeTargetRoot, repoDir)
	b3.mu.Unlock()
	if !isAuto {
		t.Fatalf("重启后应恢复 autoWorktree 元数据: %+v", restored)
	}
	_, _ = b3.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB2.ThreadID, Text: "B_TURN2"})
	waitThreadIdle(t, b3, ctx, tB2.ThreadID)

	if got := readRepoFile(t, repoDir, "after_restart.txt"); got != "recovered\n" {
		t.Fatalf("重启后自动 worktree 的新改动未合回主仓库: %q", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		wd, _ := b3.ThreadWorkDir(tB2.ThreadID)
		if samePath(wd, repoDir) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if wd, _ := b3.ThreadWorkDir(tB2.ThreadID); !samePath(wd, repoDir) {
		t.Fatalf("重启后自动 worktree 结束后应切回主仓库，实得 %q", wd)
	}
}

// 回归测试 P1-5 / P1-8 / P2-10：
// 1) 主仓库运行「编排开启」会话时，并发单代理同样应升级到独立 worktree；
// 2) 切换 worktree 清空 sessionID 后应重注首轮指导词；
// 3) 初始化脚本运行期间跳过清理，脚本完成后补清。
func TestAutoCommit_OccupiedBySwarmReinjectGuidanceAndSetupScriptGuard(t *testing.T) {
	ctx := context.Background()
	aEntered := make(chan struct{})
	aRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseA := func() { releaseOnce.Do(func() { close(aRelease) }) }
	t.Cleanup(releaseA)

	var mu sync.Mutex
	var prompts []string
	var dirs []string
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		mu.Lock()
		prompts = append(prompts, turn.Prompt)
		dirs = append(dirs, turn.WorkDir)
		mu.Unlock()
		if strings.Contains(turn.Prompt, "SWARM_HOLD") {
			close(aEntered)
			<-aRelease
		} else {
			writeRepoFile(t, turn.WorkDir, "b.txt", "b\n")
		}
		emit(harness.Event{Type: harness.EventSession, SessionID: "sess-" + turn.ID})
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	b.SetGuidanceBuilder(func(workDir string) string {
		return "GUIDANCE_DIR=" + workDir
	})

	tSwarm, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tSingle, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	b.SetSwarm(true, func(id string) bool { return id == tSwarm.ThreadID })

	// tSingle 先在主仓库跑第 1 轮拿到 sessionID 与已交付的指导词。
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tSingle.ThreadID, Text: "SINGLE_1"})
	waitThreadIdle(t, b, ctx, tSingle.ThreadID)

	// tSwarm 在主仓库占住运行。
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tSwarm.ThreadID, Text: "SWARM_HOLD"})
	<-aEntered

	// tSingle 第 2 轮并发启动，必须检测到 tSwarm 占用主仓库并升级到 worktree，同时重注指导词。
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tSingle.ThreadID, Text: "SINGLE_2"})
	waitThreadIdle(t, b, ctx, tSingle.ThreadID)

	wtSingle, _ := b.ThreadWorkDir(tSingle.ThreadID)
	if samePath(wtSingle, repoDir) {
		t.Fatalf("主仓库被编排会话占用时并发单代理应升级到 worktree，实得 %q", wtSingle)
	}
	mu.Lock()
	lastPrompt := prompts[len(prompts)-1]
	mu.Unlock()
	if !strings.Contains(lastPrompt, "GUIDANCE_DIR="+wtSingle) {
		t.Fatalf("升级到 worktree 并清空 sessionID 后应重注新目录指导词，实得:\n%s", lastPrompt)
	}

	// 模拟初始化脚本仍活跃：即使 tSwarm 完成，也必须跳过清理。
	cleanWT := filepath.Clean(wtSingle)
	b.mu.Lock()
	if b.setupScriptsActive == nil {
		b.setupScriptsActive = make(map[string]int)
	}
	b.setupScriptsActive[cleanWT] = 1
	b.mu.Unlock()

	releaseA()
	waitThreadIdle(t, b, ctx, tSwarm.ThreadID)
	b.tryCleanupAutoWorktrees(ctx, repoDir)
	if wd, _ := b.ThreadWorkDir(tSingle.ThreadID); !samePath(wd, wtSingle) {
		t.Fatalf("初始化脚本活跃期间不得清理自动 worktree，实得 %q", wd)
	}

	// 初始化脚本结束后再次清理：切回主仓库，并置 reinjectGuidance=true，第 3 轮重新注入主仓库指导词。
	b.mu.Lock()
	delete(b.setupScriptsActive, cleanWT)
	b.mu.Unlock()
	b.tryCleanupAutoWorktrees(ctx, repoDir)

	if wd, _ := b.ThreadWorkDir(tSingle.ThreadID); !samePath(wd, repoDir) {
		t.Fatalf("脚本完成后应切回主仓库，实得 %q", wd)
	}
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tSingle.ThreadID, Text: "SINGLE_3"})
	waitThreadIdle(t, b, ctx, tSingle.ThreadID)

	mu.Lock()
	p3 := prompts[len(prompts)-1]
	mu.Unlock()
	if !strings.Contains(p3, "GUIDANCE_DIR="+repoDir) {
		t.Fatalf("切回主仓库后应重注主仓库指导词，实得:\n%s", p3)
	}
}

// 独立 worktree 的完整生命周期：失败回合的遗留改动随下一次正常回合提交；合回冲突可由会话解决；
// 转发出的会话沿用未合回的 worktree，并与原会话一起推进合回位置和清理。
func TestAutoCommit_WorktreeLeftoversConflictAndForward(t *testing.T) {
	ctx := context.Background()
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseMain := func() { releaseOnce.Do(func() { close(release) }) }

	var mu sync.Mutex
	workDirs := make(map[string]string)
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		mu.Lock()
		workDirs[turn.ThreadID] = turn.WorkDir
		mu.Unlock()
		switch {
		// 转发会话的提示词带有原会话历史，必须最先匹配。
		case strings.Contains(turn.Prompt, "C_WRITE"):
			writeRepoFile(t, turn.WorkDir, "c.txt", "from C\n")
		case strings.Contains(turn.Prompt, "解决冲突并提交合并"):
			branch := runAutoGit(t, filepath.Dir(runAutoGit(t, turn.WorkDir, "rev-parse", "--path-format=absolute", "--git-common-dir")), "branch", "--show-current")
			if !strings.Contains(turn.Prompt, "把 "+branch+" 合并到当前分支") {
				t.Errorf("提示未指明主分支 %q: %q", branch, turn.Prompt)
			}
			merge := exec.Command("git", "merge", branch)
			merge.Dir = turn.WorkDir
			if err := merge.Run(); err == nil {
				t.Error("合并主分支时应出现冲突")
			}
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: main + B\nline 2: base\nline 3: base\n")
			runAutoGit(t, turn.WorkDir, "commit", "-aqm", "merge main")
		case strings.Contains(turn.Prompt, "HOLD_MAIN"):
			close(held)
			<-release
		case strings.Contains(turn.Prompt, "B_FAIL"):
			writeRepoFile(t, turn.WorkDir, "left.txt", "left\n")
			return errors.New("boom")
		case strings.Contains(turn.Prompt, "B_CONFLICT"):
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: B\nline 2: base\nline 3: base\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	t.Cleanup(releaseMain)
	landState := make(map[string]string)
	b.SetAutoLandHook(func(thread wire.ThreadSummary, detail string) {
		mu.Lock()
		landState[thread.ID] = detail
		mu.Unlock()
	})
	send := func(threadID, text string) {
		t.Helper()
		if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: threadID, Text: text}); err != nil {
			t.Fatalf("SendMessage %s: %v", text, err)
		}
		waitThreadIdle(t, b, ctx, threadID)
	}
	conflictNotices := func(threadID string) int {
		t.Helper()
		hist, err := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: threadID})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range hist.Messages {
			if m.Kind != nil && *m.Kind == autoLandConflictMessageKind {
				n++
			}
		}
		return n
	}

	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_MAIN"}); err != nil {
		t.Fatal(err)
	}
	<-held

	send(tB.ThreadID, "B_FAIL")
	if _, err := os.Stat(filepath.Join(repoDir, "left.txt")); !os.IsNotExist(err) {
		t.Fatalf("失败回合的改动不应合回: %v", err)
	}
	send(tB.ThreadID, "继续")
	if got := readRepoFile(t, repoDir, "left.txt"); got != "left\n" {
		t.Fatalf("遗留改动未随正常回合合回: %q", got)
	}

	writeRepoFile(t, repoDir, "a.txt", "line 1: main\nline 2: base\nline 3: base\n")
	runAutoGit(t, repoDir, "commit", "-aqm", "main change")
	send(tB.ThreadID, "B_CONFLICT")
	mu.Lock()
	wtB, detail := workDirs[tB.ThreadID], landState[tB.ThreadID]
	mu.Unlock()
	if conflictNotices(tB.ThreadID) != 1 || !strings.Contains(detail, "a.txt") {
		t.Fatalf("合回冲突应留下可处理的提示并通知宿主: notices=%d detail=%q", conflictNotices(tB.ThreadID), detail)
	}

	fwd, err := b.ForwardThread(ctx, wire.ThreadsContinueParams{ThreadID: tB.ThreadID})
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := b.ThreadWorkDir(fwd.ThreadID); !samePath(dir, wtB) {
		t.Fatalf("转发会话应沿用未合回的 worktree %q，实得 %q", wtB, dir)
	}
	stored, err := b.store.GetThread(ctx, fwd.ThreadID)
	if err != nil || stored.WorktreePath != wtB || stored.AutoWorktreeMeta == "" {
		t.Fatalf("沿用的 worktree 未落库: %+v %v", stored, err)
	}

	if err := b.ResolveAutoLandConflict(ctx, tB.ThreadID); err != nil {
		t.Fatal(err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)
	if got := readRepoFile(t, repoDir, "a.txt"); !strings.Contains(got, "line 1: main + B") {
		t.Fatalf("解决冲突后应自动合回:\n%s", got)
	}
	mu.Lock()
	detailB, detailC := landState[tB.ThreadID], landState[fwd.ThreadID]
	mu.Unlock()
	if conflictNotices(tB.ThreadID) != 0 || detailB != "" || detailC != "" {
		t.Fatalf("合回后应撤下冲突提示: notices=%d B=%q C=%q", conflictNotices(tB.ThreadID), detailB, detailC)
	}

	send(fwd.ThreadID, "C_WRITE")
	if got := readRepoFile(t, repoDir, "c.txt"); got != "from C\n" {
		t.Fatalf("转发会话的改动未合回: %q", got)
	}

	releaseMain()
	waitThreadIdle(t, b, ctx, tA.ThreadID)
	deadline := time.Now().Add(5 * time.Second)
	for b.WorktreeInUse(wtB) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	for _, id := range []string{tB.ThreadID, fwd.ThreadID} {
		if dir, _ := b.ThreadWorkDir(id); !samePath(dir, repoDir) {
			t.Fatalf("清理后会话 %s 应回到主工作区，实得 %q", id, dir)
		}
	}
	// 全部合回后再转发，不再沿用 worktree。
	fwd2, err := b.ForwardThread(ctx, wire.ThreadsContinueParams{ThreadID: tB.ThreadID})
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := b.ThreadWorkDir(fwd2.ThreadID); !samePath(dir, repoDir) {
		t.Fatalf("没有未合回内容时应使用项目目录，实得 %q", dir)
	}
}

// 中断回合留下的改动只提醒、不提交；重启后重新核对，改动合回或丢弃后撤下提醒。
func TestAutoCommit_InterruptedWorktreeReminder(t *testing.T) {
	ctx := context.Background()
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	wrote := make(chan string, 1)
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		switch {
		case strings.Contains(turn.Prompt, "HOLD_MAIN"):
			close(held)
			<-release
		case strings.Contains(turn.Prompt, "B_HANG"):
			writeRepoFile(t, turn.WorkDir, "left.txt", "left\n")
			wrote <- turn.WorkDir
			<-ctx.Done()
			return ctx.Err()
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	type landEvent struct{ threadID, detail string }
	watch := func(b *MemoryBackend) chan landEvent {
		events := make(chan landEvent, 16)
		b.SetAutoLandHook(func(thread wire.ThreadSummary, detail string) { events <- landEvent{thread.ID, detail} })
		return events
	}
	next := func(events chan landEvent) landEvent {
		t.Helper()
		select {
		case ev := <-events:
			return ev
		case <-time.After(15 * time.Second):
			t.Fatal("等待提醒超时")
			return landEvent{}
		}
	}

	events := watch(b)
	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_MAIN"}); err != nil {
		t.Fatal(err)
	}
	<-held
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "B_HANG"}); err != nil {
		t.Fatal(err)
	}
	wtB := <-wrote
	if _, err := b.InterruptCurrent(ctx, tB.ThreadID); err != nil {
		t.Fatal(err)
	}
	if ev := next(events); ev.threadID != tB.ThreadID || !strings.Contains(ev.detail, "mcode/auto-") {
		t.Fatalf("中断后应提醒未合入的改动，实得 %+v", ev)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)
	if _, err := os.Stat(filepath.Join(repoDir, "left.txt")); !os.IsNotExist(err) {
		t.Fatalf("中断回合的改动不应合回: %v", err)
	}

	// 重启：没有已知提醒时补发，原会话与主分支都不变。
	restart := func() (*MemoryBackend, chan landEvent) {
		t.Helper()
		hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
		t.Cleanup(hub.Close)
		b2 := NewMemoryBackend(hub)
		t.Cleanup(b2.Close)
		if err := b2.AttachStore(ctx, b.store); err != nil {
			t.Fatal(err)
		}
		return b2, watch(b2)
	}
	b2, events2 := restart()
	b2.CheckUnlandedWorktrees(nil, nil)
	if ev := next(events2); ev.threadID != tB.ThreadID || ev.detail == "" {
		t.Fatalf("重启后应提醒未合入的改动，实得 %+v", ev)
	}

	// 用户已手动解决且之后没有新活动时不再提醒；解决之后又有活动则照常提醒。
	bDismissed, eventsDismissed := restart()
	bDismissed.CheckUnlandedWorktrees(nil, map[string]time.Time{tB.ThreadID: time.Now()})
	bDismissed.wg.Wait()
	select {
	case ev := <-eventsDismissed:
		t.Fatalf("已手动解决的提醒重启后不应再出现，实得 %+v", ev)
	default:
	}
	bDismissed.CheckUnlandedWorktrees(nil, map[string]time.Time{tB.ThreadID: time.Now().Add(-time.Hour)})
	if ev := next(eventsDismissed); ev.threadID != tB.ThreadID || ev.detail == "" {
		t.Fatalf("解决之后又有活动时应提醒，实得 %+v", ev)
	}

	// 相同内容直接提交到主分支、worktree 里仍是未提交副本时，下次启动撤下提醒。
	writeRepoFile(t, repoDir, "left.txt", "left\n")
	runAutoGit(t, repoDir, "add", "left.txt")
	runAutoGit(t, repoDir, "commit", "-qm", "copied")
	bCopied, eventsCopied := restart()
	bCopied.CheckUnlandedWorktrees([]string{tB.ThreadID}, nil)
	if ev := next(eventsCopied); ev != (landEvent{tB.ThreadID, ""}) {
		t.Fatalf("内容已在主分支时应撤下提醒，实得 %+v", ev)
	}

	// 用户在 worktree 里手动提交并合进主分支后，下次启动撤下提醒。
	writeRepoFile(t, wtB, "left.txt", "left again\n")
	runAutoGit(t, repoDir, "rm", "-q", "left.txt")
	runAutoGit(t, repoDir, "commit", "-qm", "drop copy")
	runAutoGit(t, wtB, "add", ".")
	runAutoGit(t, wtB, "commit", "-qm", "manual")
	runAutoGit(t, repoDir, "merge", "-q", runAutoGit(t, wtB, "rev-parse", "HEAD"))
	b3, events3 := restart()
	b3.CheckUnlandedWorktrees([]string{tB.ThreadID}, nil)
	if ev := next(events3); ev != (landEvent{tB.ThreadID, ""}) {
		t.Fatalf("手动合入后应撤下提醒，实得 %+v", ev)
	}
}

// 主工作区的未提交改动挡住合回时，让 AI 合并主分支没有用，不提供该入口。
func TestAutoCommit_LandBlockedByDirtyMainHasNoResolveEntry(t *testing.T) {
	ctx := context.Background()
	held := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		if strings.Contains(turn.Prompt, "HOLD_MAIN") {
			close(held)
			<-release
		} else {
			writeRepoFile(t, turn.WorkDir, "user.txt", "from B\n")
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	writeRepoFile(t, repoDir, "user.txt", "keep in main\n")
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_MAIN"})
	<-held
	_, _ = b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "B"})
	waitThreadIdle(t, b, ctx, tB.ThreadID)

	if got := readRepoFile(t, repoDir, "user.txt"); got != "keep in main\n" {
		t.Fatalf("主工作区的未提交改动被覆盖: %q", got)
	}
	hist, _ := b.ThreadHistory(ctx, wire.HistoryParams{ThreadID: tB.ThreadID})
	last := hist.Messages[len(hist.Messages)-1]
	if last.Kind == nil || *last.Kind != "info" || !strings.Contains(last.Text, "挡住了合回") || !strings.Contains(last.Text, "user.txt") {
		t.Fatalf("应提示主工作区挡住了合回，实得 %+v", last)
	}
}

// 命令生成的被忽略文件没有工具事件可追踪：清理时必须保留 worktree 并提示一次，文件处理掉之后再正常清理。
func TestAutoCommit_KeepsWorktreeWithUnsyncedIgnoredFiles(t *testing.T) {
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	releaseA := func() { once.Do(func() { close(release) }) }
	t.Cleanup(releaseA)
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		switch {
		case strings.Contains(turn.Prompt, "HOLD_A"):
			close(entered)
			<-release
		case strings.Contains(turn.Prompt, "GENERATE"):
			for _, rel := range []string{"out/result.csv", "node_modules/x/index.js", "target/cache.bin"} {
				p := filepath.Join(turn.WorkDir, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(p, []byte("data\n"), 0o644); err != nil {
					return err
				}
			}
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "c1", ToolName: "Bash", Input: []byte(`{"command":"python gen.py > out/result.csv"}`)})
		}
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	writeRepoFile(t, repoDir, ".gitignore", "out/\nnode_modules/\ntarget/\n")
	runAutoGit(t, repoDir, "add", ".gitignore")
	runAutoGit(t, repoDir, "commit", "-q", "-m", "ignore")
	tA, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tB, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tA.ThreadID, Text: "HOLD_A"}); err != nil {
		t.Fatal(err)
	}
	<-entered
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tB.ThreadID, Text: "GENERATE"}); err != nil {
		t.Fatal(err)
	}
	waitThreadIdle(t, b, ctx, tB.ThreadID)
	wt, _ := b.ThreadWorkDir(tB.ThreadID)
	releaseA()
	waitThreadIdle(t, b, ctx, tA.ThreadID)

	b.tryCleanupAutoWorktrees(ctx, repoDir)
	b.tryCleanupAutoWorktrees(ctx, repoDir)
	if _, err := os.Stat(filepath.Join(wt, "out/result.csv")); err != nil {
		t.Fatalf("未同步的文件不应随 worktree 删除: %v", err)
	}
	notices := 0
	b.mu.Lock()
	for _, m := range b.threads[tB.ThreadID].messages {
		if m.Role == "system" && strings.Contains(m.Text, "out/result.csv") {
			notices++
			if strings.Contains(m.Text, "node_modules") || strings.Contains(m.Text, "target/") {
				t.Errorf("可重新生成的文件不应列出: %s", m.Text)
			}
		}
	}
	b.mu.Unlock()
	if notices != 1 {
		t.Fatalf("应只提示一次，实际 %d 次", notices)
	}

	if err := os.RemoveAll(filepath.Join(wt, "out")); err != nil {
		t.Fatal(err)
	}
	b.tryCleanupAutoWorktrees(ctx, repoDir)
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("没有未同步文件后应清理 worktree: %v", err)
	}
}

// 计划在同一轮获批后写的改动要自动提交。
func TestAutoCommit_PlanApprovedInSameTurn(t *testing.T) {
	ctx := context.Background()
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		resp, err := turn.Approver.(harness.Interactor).Interact(ctx, harness.ApprovalRequest{ToolName: "ExitPlanMode", Kind: harness.RequestKindPlan, Plan: "# 计划"})
		if err != nil || resp.Decision != harness.DecisionAllow {
			return errors.New("计划未获批")
		}
		writeRepoFile(t, turn.WorkDir, "plan.txt", "done\n")
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	created, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tid := created.ThreadID
	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "先计划", Options: &wire.ComposerOptions{InteractionMode: optionalString("plan")}}); err != nil {
		t.Fatal(err)
	}
	req := waitPendingRequest(t, b, tid)
	if _, err := b.RespondRequest(ctx, wire.RequestsRespondParams{ThreadID: tid, RunID: req.RunID, RequestID: req.RequestID, OptionID: optionalString("allow")}); err != nil {
		t.Fatal(err)
	}
	waitThreadIdle(t, b, ctx, tid)
	if got := runAutoGit(t, repoDir, "show", "HEAD:plan.txt"); got != "done" {
		t.Fatalf("获批后的改动没有提交: %q", got)
	}
}

// 中断回合留下的改动随下一轮正常结束一起提交；之后被用户改动、丢弃或自行提交的文件不带入。
func TestAutoCommit_InterruptedLeftoversCommittedNextTurn(t *testing.T) {
	ctx := context.Background()
	wrote := make(chan struct{}, 1)
	step := 0
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		step++
		switch step {
		case 1:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: first\nline 2: base\nline 3: base\n")
			for _, name := range []string{"keep.txt", "edited.txt", "dropped.txt", "committed.txt"} {
				writeRepoFile(t, turn.WorkDir, name, "agent\n")
			}
		case 2:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: first\nline 2: second\nline 3: base\n")
		case 3:
			writeRepoFile(t, turn.WorkDir, "a.txt", "line 1: first\nline 2: second\nline 3: third\n")
			emit(harness.Event{Type: harness.EventText, Text: "done"})
			return nil
		}
		wrote <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	created, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	tid := created.ThreadID
	interrupt := func(text string) {
		t.Helper()
		if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: text}); err != nil {
			t.Fatal(err)
		}
		<-wrote
		if _, err := b.InterruptCurrent(ctx, tid); err != nil {
			t.Fatal(err)
		}
		waitThreadIdle(t, b, ctx, tid)
	}

	interrupt("第 1 轮")
	writeRepoFile(t, repoDir, "edited.txt", "agent\nuser\n")
	if err := os.Remove(filepath.Join(repoDir, "dropped.txt")); err != nil {
		t.Fatal(err)
	}
	runAutoGit(t, repoDir, "add", "committed.txt")
	runAutoGit(t, repoDir, "commit", "-qm", "manual")
	interrupt("第 2 轮")
	if got := commitCount(t, repoDir); got != 2 {
		t.Fatalf("中断回合不应提交，提交数=%d", got)
	}

	if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: tid, Text: "第 3 轮"}); err != nil {
		t.Fatal(err)
	}
	waitThreadIdle(t, b, ctx, tid)
	if got := runAutoGit(t, repoDir, "show", "--format=", "--name-only", "HEAD"); got != "a.txt\nkeep.txt" {
		t.Fatalf("提交的文件 = %q, want a.txt 与 keep.txt", got)
	}
	if got := runAutoGit(t, repoDir, "show", "HEAD:a.txt"); got != "line 1: first\nline 2: second\nline 3: third" {
		t.Fatalf("三轮改动应合在一起提交: %q", got)
	}
	if got := runAutoGit(t, repoDir, "status", "--porcelain"); got != "?? edited.txt" {
		t.Fatalf("用户改过的文件应留在工作区: %q", got)
	}
}

// 旧改动带冲突标记时只提示并跳过它，本轮改动照常提交。
func TestAutoCommit_BlockedLeftoverKeepsTurnCommit(t *testing.T) {
	ctx := context.Background()
	step := 0
	h := &customRunHarness{runFn: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		if step++; step == 1 {
			writeRepoFile(t, turn.WorkDir, "a.txt", "<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n")
			return errors.New("boom")
		}
		writeRepoFile(t, turn.WorkDir, "new.txt", "new\n")
		emit(harness.Event{Type: harness.EventText, Text: "done"})
		return nil
	}}
	b, repoDir := newAutoCommitEnv(t, h, true)
	created, _ := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	for _, text := range []string{"第 1 轮", "第 2 轮"} {
		if _, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: created.ThreadID, Text: text}); err != nil {
			t.Fatal(err)
		}
		waitThreadIdle(t, b, ctx, created.ThreadID)
	}
	if got := runAutoGit(t, repoDir, "show", "--format=", "--name-only", "HEAD"); got != "new.txt" {
		t.Fatalf("提交的文件 = %q, want new.txt", got)
	}
}
