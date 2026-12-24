package swarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"mcode/internal/git"
	"mcode/internal/kanban"
)

type fakeDriver struct {
	mu         sync.Mutex
	nextID     int
	sessions   map[string]kanban.SessionState
	onStart    func(kanban.SessionRequest)
	relations  map[string]fakeRelation
	followUps  []fakeFollowUp
	interrupts []string
	onFollowUp func(threadID, text string) error
}

type fakeRelation struct {
	parentThreadID string
	isHelper       bool
}

type fakeFollowUp struct {
	threadID string
	text     string
}

func newFakeDriver() *fakeDriver {
	return &fakeDriver{
		sessions:  make(map[string]kanban.SessionState),
		relations: make(map[string]fakeRelation),
	}
}

func (d *fakeDriver) SetThreadRelation(threadID, parentThreadID string, isHelper bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.relations == nil {
		d.relations = make(map[string]fakeRelation)
	}
	d.relations[threadID] = fakeRelation{
		parentThreadID: parentThreadID,
		isHelper:       isHelper,
	}
}

func (d *fakeDriver) SendFollowUp(ctx context.Context, threadID, text string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.followUps = append(d.followUps, fakeFollowUp{threadID: threadID, text: text})
	if d.onFollowUp != nil {
		return d.onFollowUp(threadID, text)
	}
	return nil
}

func (d *fakeDriver) InterruptSession(ctx context.Context, threadID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.interrupts = append(d.interrupts, threadID)
	return nil
}

func (d *fakeDriver) StartSession(ctx context.Context, req kanban.SessionRequest) (string, error) {
	if d.onStart != nil {
		d.onStart(req)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextID++
	id := fmt.Sprintf("bee-thread-%d", d.nextID)
	d.sessions[id] = kanban.SessionState{
		Running: true,
	}
	return id, nil
}

func (d *fakeDriver) SessionState(ctx context.Context, threadID string) (kanban.SessionState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.sessions[threadID]
	if !ok {
		return kanban.SessionState{}, fmt.Errorf("session not found: %s", threadID)
	}
	return st, nil
}

func (d *fakeDriver) setSessionState(threadID string, st kanban.SessionState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sessions[threadID] = st
}

var (
	testRepoTemplateOnce sync.Once
	testRepoTemplateDir  string
	testRepoGitBin       string
	testRepoTemplateSkip string
	testRepoTemplateErr  error
)

func initTestRepoTemplate() {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		testRepoTemplateSkip = "git 可执行文件在 PATH 中未找到，跳过测试"
		return
	}

	dir, err := os.MkdirTemp("", "mcode-swarm-template-repo-*")
	if err != nil {
		testRepoTemplateErr = fmt.Errorf("create template dir: %w", err)
		return
	}

	ctx := context.Background()
	runCmd := func(args ...string) error {
		cmd := exec.CommandContext(ctx, gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test-user",
			"GIT_AUTHOR_EMAIL=test@localhost",
			"GIT_COMMITTER_NAME=test-user",
			"GIT_COMMITTER_EMAIL=test@localhost",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v failed: %v, out: %s", args, err, string(out))
		}
		return nil
	}

	steps := [][]string{
		{"init"},
		{"config", "core.autocrlf", "false"},
		{"config", "user.name", "test-user"},
		{"config", "user.email", "test@localhost"},
		// Runner 使用缓存的登录环境；用仓库配置隔离测试，避免后续 t.Setenv 失效而访问真实远端。
		{"config", "protocol.https.allow", "never"},
	}
	for _, args := range steps {
		if err := runCmd(args...); err != nil {
			_ = os.RemoveAll(dir)
			testRepoTemplateErr = err
			return
		}
	}

	baseFile := filepath.Join(dir, "README.md")
	if err := os.WriteFile(baseFile, []byte("# Demo Repo\n"), 0644); err != nil {
		_ = os.RemoveAll(dir)
		testRepoTemplateErr = fmt.Errorf("write README.md: %w", err)
		return
	}
	if err := runCmd("add", "README.md"); err != nil {
		_ = os.RemoveAll(dir)
		testRepoTemplateErr = err
		return
	}
	if err := runCmd("commit", "-m", "initial commit"); err != nil {
		_ = os.RemoveAll(dir)
		testRepoTemplateErr = err
		return
	}

	testRepoGitBin = gitBin
	testRepoTemplateDir = dir
}

func cleanupTestRepoTemplate() {
	if testRepoTemplateDir != "" {
		_ = os.RemoveAll(testRepoTemplateDir)
	}
}

func copyDirContents(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func initTestRepo(t *testing.T) (*git.Runner, string) {
	t.Helper()
	testRepoTemplateOnce.Do(initTestRepoTemplate)
	if testRepoTemplateSkip != "" {
		t.Skip(testRepoTemplateSkip)
	}
	if testRepoTemplateErr != nil {
		t.Fatalf("init test repo template: %v", testRepoTemplateErr)
	}

	dir := t.TempDir()
	if err := copyDirContents(testRepoTemplateDir, dir); err != nil {
		t.Fatalf("copy test repo template: %v", err)
	}
	return git.NewRunner(testRepoGitBin, 4), dir
}

func TestSwarmTemplateRepoCopyIsolation(t *testing.T) {
	t.Parallel()

	repos := make([]string, 3)
	var wg sync.WaitGroup
	for i := range repos {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			runner, dir := initTestRepo(t)
			if runner == nil || runner.Bin == "" {
				t.Errorf("repo %d: expected non-empty git runner", idx)
			}
			repos[idx] = dir
		}(i)
	}
	wg.Wait()

	var initialHead string
	for i, dir := range repos {
		if allow := gitTestRun(t, dir, "config", "--get", "protocol.https.allow"); allow != "never" {
			t.Fatalf("repo %d protocol.https.allow = %q, want never", i, allow)
		}
		if msg := gitTestRun(t, dir, "log", "-1", "--format=%s"); msg != "initial commit" {
			t.Fatalf("repo %d initial commit = %q, want initial commit", i, msg)
		}
		readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil || string(readme) != "# Demo Repo\n" {
			t.Fatalf("repo %d README.md = %q, err=%v", i, string(readme), err)
		}
		head := gitTestRun(t, dir, "rev-parse", "HEAD")
		if initialHead == "" {
			initialHead = head
		} else if head != initialHead {
			t.Fatalf("repo %d HEAD = %s, want %s", i, head, initialHead)
		}
	}

	// 验证 .git 下关键文件是独立拷贝，未使用硬链接。
	for _, rel := range []string{filepath.Join(".git", "HEAD"), filepath.Join(".git", "index")} {
		tplInfo, err := os.Stat(filepath.Join(testRepoTemplateDir, rel))
		if err != nil {
			t.Fatalf("stat template %s: %v", rel, err)
		}
		aInfo, err := os.Stat(filepath.Join(repos[0], rel))
		if err != nil {
			t.Fatalf("stat repo[0] %s: %v", rel, err)
		}
		bInfo, err := os.Stat(filepath.Join(repos[1], rel))
		if err != nil {
			t.Fatalf("stat repo[1] %s: %v", rel, err)
		}
		if os.SameFile(tplInfo, aInfo) || os.SameFile(aInfo, bInfo) {
			t.Fatalf("%s 不应硬链接共享底层文件", rel)
		}
	}

	// 在第一个副本提交改动并改写配置，验证不影响模板及其他并行副本。
	gitTestRun(t, repos[0], "config", "user.name", "mutated-user")
	if err := os.WriteFile(filepath.Join(repos[0], "README.md"), []byte("# Mutated\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repos[0], "extra.txt"), []byte("only-in-repo-0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, repos[0], "add", "README.md", "extra.txt")
	gitTestRun(t, repos[0], "commit", "-m", "mutated repo 0")

	for i, dir := range []string{testRepoTemplateDir, repos[1], repos[2]} {
		if head := gitTestRun(t, dir, "rev-parse", "HEAD"); head != initialHead {
			t.Fatalf("target %d HEAD 被污染: got %s want %s", i, head, initialHead)
		}
		if status := gitTestRun(t, dir, "status", "--porcelain"); status != "" {
			t.Fatalf("target %d 工作区不干净: %s", i, status)
		}
		if name := gitTestRun(t, dir, "config", "--get", "user.name"); name != "test-user" {
			t.Fatalf("target %d user.name = %q, want test-user", i, name)
		}
		if _, err := os.Stat(filepath.Join(dir, "extra.txt")); !os.IsNotExist(err) {
			t.Fatalf("target %d 出现跨仓库文件 extra.txt: %v", i, err)
		}
		readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil || string(readme) != "# Demo Repo\n" {
			t.Fatalf("target %d README.md 被污染: %q, err=%v", i, string(readme), err)
		}
	}
}

// (b) 两个 bee 改同一文件的同一行：第二个三方冲突，ConflictFiles 包含该文件且不算已合入
func TestManager_TwoBees_SameLineConflict(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	// 在主分支准备初始文件并提交
	sharedFile := filepath.Join(dir, "shared.txt")
	if err := os.WriteFile(sharedFile, []byte("line 1\nline 2 original\nline 3\n"), 0644); err != nil {
		t.Fatalf("write shared.txt: %v", err)
	}

	gitBin, _ := exec.LookPath("git")
	cmdAdd := exec.CommandContext(ctx, gitBin, "add", "shared.txt")
	cmdAdd.Dir = dir
	_ = cmdAdd.Run()

	cmdCommit := exec.CommandContext(ctx, gitBin, "commit", "-m", "add shared.txt")
	cmdCommit.Dir = dir
	cmdCommit.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test-user",
		"GIT_AUTHOR_EMAIL=test@localhost",
		"GIT_COMMITTER_NAME=test-user",
		"GIT_COMMITTER_EMAIL=test@localhost",
	)
	_ = cmdCommit.Run()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
	})

	leadID := "lead-conflict-02"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "Edit line 2 bee 1", Prompt: "P1"},
			{Name: "Bee-2", Task: "Edit line 2 bee 2", Prompt: "P2"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	st := mgr.State(leadID)
	wt1 := st.Bees[0].WorktreePath
	wt2 := st.Bees[1].WorktreePath

	// Bee 1 改第 2 行
	if err := os.WriteFile(filepath.Join(wt1, "shared.txt"), []byte("line 1\nline 2 from bee 1\nline 3\n"), 0644); err != nil {
		t.Fatalf("write in wt1: %v", err)
	}
	// Bee 2 也改第 2 行
	if err := os.WriteFile(filepath.Join(wt2, "shared.txt"), []byte("line 1\nline 2 from bee 2\nline 3\n"), 0644); err != nil {
		t.Fatalf("write in wt2: %v", err)
	}

	// 先让 Bee 1 完成并合并
	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "bee 1 done",
	})
	mgr.Tick(ctx)

	st1 := mgr.State(leadID)
	if !st1.Bees[0].Merged {
		t.Fatalf("expected bee 1 merged cleanly, mergeError: %s", st1.Bees[0].MergeError)
	}
	if len(st1.Bees[0].ConflictFiles) != 0 {
		t.Fatalf("expected bee 1 ConflictFiles empty, got %v", st1.Bees[0].ConflictFiles)
	}

	// 再让 Bee 2 完成并合并，此时将发生冲突并交回
	driver.setSessionState(bees[1].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "bee 2 done",
	})
	mgr.Tick(ctx)

	st2 := mgr.State(leadID)
	h2 := st2.Bees[1]
	// 冲突被交回：生成接手的新 bee，处于 running 状态，ConflictHandbacks 为 1
	if h2.ThreadID == bees[1].ThreadID {
		t.Fatalf("冲突交回后应生成新的会话 ThreadID")
	}
	if h2.Status != StatusRunning {
		t.Errorf("expected bee 2 running after handback, got %s", h2.Status)
	}
	if h2.Merged {
		t.Errorf("交回的 bee 不应标记为已合入: %+v", h2)
	}
	if h2.ConflictHandbacks != 1 {
		t.Fatalf("expected bee 2 ConflictHandbacks to be 1, got %d", h2.ConflictHandbacks)
	}
	if !strings.Contains(h2.Prompt, "conflict markers") {
		t.Fatalf("expected bee 2 prompt to contain conflict warning, got: %s", h2.Prompt)
	}

	// 主工作区文件与落地前完全一致（即 bee 1 的改动），且不含冲突标记
	content, readErr := os.ReadFile(sharedFile)
	if readErr != nil {
		t.Fatalf("read shared.txt: %v", readErr)
	}
	expectedContent := "line 1\nline 2 from bee 1\nline 3\n"
	if string(content) != expectedContent {
		t.Fatalf("主工作区应与落地前完全一致且不含冲突标记，实际: %q", string(content))
	}
	if strings.Contains(string(content), "<<<<<<<") || strings.Contains(string(content), ">>>>>>>") {
		t.Fatalf("主工作区不应包含冲突标记: %q", string(content))
	}

	// bee 2 的 worktree 中保留冲突标记
	wt2Content, err := os.ReadFile(filepath.Join(wt2, "shared.txt"))
	if err != nil {
		t.Fatalf("read wt2 shared.txt: %v", err)
	}
	if !strings.Contains(string(wt2Content), "<<<<<<<") || !strings.Contains(string(wt2Content), ">>>>>>>") {
		t.Fatalf("bee 2 worktree should contain conflict markers, got: %q", string(wt2Content))
	}
}

// (e) StopAll 只停止 running 的 bee：已完成的不被改写，会话中断只发给 running 的 bee。
func TestManager_StopAll_SkipsFinishedBees(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	stoppedSessions := make(map[string]bool)
	var stopMu sync.Mutex

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		StopSession: func(ctx context.Context, threadID string) error {
			stopMu.Lock()
			stoppedSessions[threadID] = true
			stopMu.Unlock()
			return nil
		},
	})

	leadID := "lead-stopall-05"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "T1", Prompt: "P1"},
			{Name: "Bee-2", Task: "T2", Prompt: "P2"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		LastAssistantText: "bee 1 done",
	})
	mgr.Tick(ctx)

	if err := mgr.StopAll(ctx, leadID); err != nil {
		t.Fatalf("StopAll failed: %v", err)
	}

	st := mgr.State(leadID)
	if st.Bees[0].Status != StatusCompleted {
		t.Errorf("expected finished bee 1 to stay completed, got %s", st.Bees[0].Status)
	}
	if st.Bees[1].Status != StatusStopped {
		t.Errorf("expected bee 2 stopped, got %s", st.Bees[1].Status)
	}

	stopMu.Lock()
	defer stopMu.Unlock()
	if stoppedSessions[bees[0].ThreadID] {
		t.Errorf("expected no interrupt for finished bee 1")
	}
	if !stoppedSessions[bees[1].ThreadID] {
		t.Errorf("expected interrupt for running bee 2")
	}
}

// 测试 StopBee、StopAll、ErrBeeNotFound 及 ErrLeadNotFound
func TestManager_StopBee_And_Errors(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	stoppedSessions := make(map[string]bool)
	var stopMu sync.Mutex

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
		StopSession: func(ctx context.Context, threadID string) error {
			stopMu.Lock()
			stoppedSessions[threadID] = true
			stopMu.Unlock()
			return nil
		},
	})

	leadID := "lead-stop-04"

	// 错误场景 1：找不到 lead 返回 ErrLeadNotFound
	if err := mgr.StopBee(ctx, "nonexistent-lead", "bee-1"); !errors.Is(err, ErrLeadNotFound) {
		t.Errorf("expected ErrLeadNotFound, got: %v", err)
	}
	if err := mgr.StopAll(ctx, "nonexistent-lead"); !errors.Is(err, ErrLeadNotFound) {
		t.Errorf("expected ErrLeadNotFound, got: %v", err)
	}

	// 派发两个 bee
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "T1", Prompt: "P1"},
			{Name: "Bee-2", Task: "T2", Prompt: "P2"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	// 错误场景 2：找不到 bee 返回 ErrBeeNotFound
	if err := mgr.StopBee(ctx, leadID, "nonexistent-bee"); !errors.Is(err, ErrBeeNotFound) {
		t.Errorf("expected ErrBeeNotFound, got: %v", err)
	}

	// 验证 BeeOwner
	owner, ok := mgr.BeeOwner(bees[0].ThreadID)
	if !ok || owner != leadID {
		t.Errorf("expected BeeOwner=%s, got %s (ok=%v)", leadID, owner, ok)
	}
	_, ok = mgr.BeeOwner("unknown-thread")
	if ok {
		t.Errorf("expected BeeOwner unknown to return ok=false")
	}

	// StopBee 单个 bee
	h1 := bees[0]
	if err := mgr.StopBee(ctx, leadID, h1.ThreadID); err != nil {
		t.Fatalf("StopBee failed: %v", err)
	}

	stopMu.Lock()
	if !stoppedSessions[h1.ThreadID] {
		t.Errorf("expected StopSession to be called for %s", h1.ThreadID)
	}
	stopMu.Unlock()

	st := mgr.State(leadID)
	if st.Bees[0].Status != StatusStopped {
		t.Errorf("expected Bee-1 status stopped, got %s", st.Bees[0].Status)
	}
	if st.Bees[0].FinishedAt == nil {
		t.Errorf("expected Bee-1 FinishedAt to be non-nil")
	}
	if st.Bees[0].Merged {
		t.Errorf("expected Bee-1 Merged=false")
	}

	// StopAll 停止剩余 running 的 bee
	if err := mgr.StopAll(ctx, leadID); err != nil {
		t.Fatalf("StopAll failed: %v", err)
	}
	stAll := mgr.State(leadID)
	if stAll.Bees[1].Status != StatusStopped {
		t.Errorf("expected Bee-2 status stopped, got %s", stAll.Bees[1].Status)
	}

	// 测试 SetEnabled
	enabledState := mgr.SetEnabled(leadID, false)
	if enabledState.Enabled != false {
		t.Errorf("expected Enabled=false")
	}

	// 测试 Start 和 Stop 幂等性
	mgr.Start()
	mgr.Start()
	mgr.Stop()
	mgr.Stop()
}

// 验证 StopBee 停止运行中的 bee 时会采集最后输出与半成品改动，并写进汇报摘要、Failure reason 与 ID。
func TestManager_StopBee_CapturesOutputPartialWorkAndReport(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	var reports []string
	var reportMu sync.Mutex

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		StopSession: func(ctx context.Context, threadID string) error { return nil },
		OnReport: func(leadThreadID, message string) error {
			reportMu.Lock()
			reports = append(reports, message)
			reportMu.Unlock()
			return nil
		},
	})

	leadID := "lead-stop-capture"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Aria", Task: "修复卡死", Prompt: "修改代码"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	bee := bees[0]

	partialFile := filepath.Join(bee.WorktreePath, "partial.txt")
	if err := os.WriteFile(partialFile, []byte("line 1\nline 2\n"), 0644); err != nil {
		t.Fatalf("写入半成品文件失败: %v", err)
	}
	driver.setSessionState(bee.ThreadID, kanban.SessionState{
		Running:           true,
		LastAssistantText: "已修改第一处\n正在检查下一处",
	})

	if err := mgr.StopBee(ctx, leadID, bee.ThreadID); err != nil {
		t.Fatalf("StopBee failed: %v", err)
	}

	st := mgr.State(leadID)
	if len(st.Bees) != 1 {
		t.Fatalf("期望 1 条 bee 记录，实际 %d", len(st.Bees))
	}
	got := st.Bees[0]
	if got.Status != StatusStopped {
		t.Fatalf("期望状态为 stopped，实际 %s", got.Status)
	}
	wantSummary := "Stopped manually\n\n已修改第一处\n正在检查下一处"
	if got.Summary != wantSummary {
		t.Fatalf("Summary 不符:\n got: %q\nwant: %q", got.Summary, wantSummary)
	}
	if len(got.ChangedFiles) != 1 || got.ChangedFiles[0] != "partial.txt" {
		t.Fatalf("期望 ChangedFiles=[partial.txt]，实际 %v", got.ChangedFiles)
	}
	if got.LinesAdded != 2 {
		t.Fatalf("期望 LinesAdded=2，实际 %d", got.LinesAdded)
	}

	mgr.checkReports(ctx)

	reportMu.Lock()
	defer reportMu.Unlock()
	if len(reports) != 1 {
		t.Fatalf("期望收到 1 条汇报，实际 %d", len(reports))
	}
	report := reports[0]
	for _, want := range []string{
		"## Aria: 修复卡死 (stopped)\n",
		"- Partial work: 1 files changed before it ended (+2/-0 lines); the worktree is kept at " + bee.WorktreePath,
		"- Failure reason: Stopped manually\n",
		"- ID: " + bee.ThreadID + "\n",
		"- Summary: Stopped manually\n\n已修改第一处\n正在检查下一处",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("汇报缺少 %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "no report content.") {
		t.Errorf("不应包含空汇报占位符:\n%s", report)
	}
	if strings.Contains(report, "- Failure reason: Stopped manually\n\n") {
		t.Errorf("Failure reason 不应重复多行正文:\n%s", report)
	}
}

// 验证 StopBee 时无输出也无文件改动，仍记录手动停止原因与 ID，且不输出 Partial work。
func TestManager_StopBee_NoOutputStillSetsManualReason(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	var reports []string
	var reportMu sync.Mutex

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		StopSession: func(ctx context.Context, threadID string) error { return nil },
		OnReport: func(leadThreadID, message string) error {
			reportMu.Lock()
			reports = append(reports, message)
			reportMu.Unlock()
			return nil
		},
	})

	leadID := "lead-stop-empty"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Birch", Task: "空输出停止", Prompt: "无动作"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	bee := bees[0]

	if err := mgr.StopBee(ctx, leadID, bee.ThreadID); err != nil {
		t.Fatalf("StopBee failed: %v", err)
	}

	got := mgr.State(leadID).Bees[0]
	if got.Summary != manualStopSummary {
		t.Fatalf("期望 Summary=%q，实际 %q", manualStopSummary, got.Summary)
	}

	mgr.checkReports(ctx)

	reportMu.Lock()
	defer reportMu.Unlock()
	if len(reports) != 1 {
		t.Fatalf("期望收到 1 条汇报，实际 %d", len(reports))
	}
	report := reports[0]
	for _, want := range []string{
		"- Failure reason: Stopped manually\n",
		"- ID: " + bee.ThreadID + "\n",
		"- Summary: Stopped manually",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("汇报缺少 %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Partial work:") {
		t.Errorf("无改动不应输出 Partial work:\n%s", report)
	}
}

func TestManager_LeadThreadForWorkDir(t *testing.T) {
	t.Parallel()
	mgr := NewManager(Options{})

	lead1 := "lead-thread-1"
	lead2 := "lead-thread-2"

	mgr.mu.Lock()
	mgr.leads[lead1] = &leadState{
		leadThreadID: lead1,
		bees: []Bee{
			{
				ThreadID:     "bee-1-1",
				WorktreePath: filepath.Clean("/workspace/bee-1"),
			},
		},
	}
	mgr.leads[lead2] = &leadState{
		leadThreadID: lead2,
		bees: []Bee{
			{
				ThreadID:     "bee-2-1",
				WorktreePath: filepath.Clean("/workspace/bee-2"),
			},
		},
	}
	mgr.mu.Unlock()

	// 1. 精确匹配
	if id, ok := mgr.LeadThreadForWorkDir("/workspace/bee-1"); !ok || id != lead1 {
		t.Fatalf("expected (%s, true), got (%s, %v)", lead1, id, ok)
	}

	// 2. 子目录匹配
	if id, ok := mgr.LeadThreadForWorkDir(filepath.Join("/workspace/bee-1", "subdir", "nested")); !ok || id != lead1 {
		t.Fatalf("expected (%s, true) for subdir, got (%s, %v)", lead1, id, ok)
	}

	// 3. 类似前缀但不是子目录（无分隔符），应当不匹配
	if id, ok := mgr.LeadThreadForWorkDir("/workspace/bee-1-suffix"); ok {
		t.Fatalf("expected false for similar prefix without sep, got (%s, %v)", id, ok)
	}

	// 4. 第二个 lead 精确匹配与子目录匹配
	if id, ok := mgr.LeadThreadForWorkDir("/workspace/bee-2"); !ok || id != lead2 {
		t.Fatalf("expected (%s, true), got (%s, %v)", lead2, id, ok)
	}
	if id, ok := mgr.LeadThreadForWorkDir(filepath.Join("/workspace/bee-2", "file.go")); !ok || id != lead2 {
		t.Fatalf("expected (%s, true), got (%s, %v)", lead2, id, ok)
	}

	// 5. 空路径和不存在的路径
	if _, ok := mgr.LeadThreadForWorkDir(""); ok {
		t.Fatalf("expected false for empty path")
	}
	if _, ok := mgr.LeadThreadForWorkDir("/other/path"); ok {
		t.Fatalf("expected false for other path")
	}
}

type fakePersister struct {
	mu         sync.Mutex
	leads      map[string]LeadRecord
	saveCounts map[string]int
}

func newFakePersister() *fakePersister {
	return &fakePersister{
		leads:      make(map[string]LeadRecord),
		saveCounts: make(map[string]int),
	}
}

func (p *fakePersister) SaveLead(ctx context.Context, rec LeadRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.leads[rec.LeadThreadID] = rec
	p.saveCounts[rec.LeadThreadID]++
	return nil
}

func (p *fakePersister) LoadLeads(ctx context.Context) ([]LeadRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	res := make([]LeadRecord, 0, len(p.leads))
	for _, rec := range p.leads {
		res = append(res, rec)
	}
	return res, nil
}

func (p *fakePersister) saveCount(leadThreadID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.saveCounts[leadThreadID]
}

// 验证 Restore 会把 running 改为 stopped，更新 Summary 并恢复 nextIndex
func TestManager_Restore_StopsRunningAndRestoresNextIndex(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	persister := newFakePersister()

	leadID := "lead-restore-test"
	initialLead := LeadRecord{
		LeadThreadID: leadID,
		Enabled:      true,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		NextIndex:    17,
		Bees: []Bee{
			{
				ThreadID:     "bee-running-1",
				Index:        0,
				Name:         "Aspen",
				Task:         "Running task",
				Status:       StatusRunning,
				Summary:      "was running",
				WorktreePath: filepath.Join(dir, "wt-0"),
				Branch:       "mcode/swarm/lead-res/0",
				BaseCommit:   "abc",
				Reported:     false,
			},
			{
				ThreadID:     "bee-done-2",
				Index:        1,
				Name:         "Birch",
				Task:         "Done task",
				Status:       StatusCompleted,
				Summary:      "already completed",
				WorktreePath: filepath.Join(dir, "wt-1"),
				Branch:       "mcode/swarm/lead-res/1",
				BaseCommit:   "abc",
				Reported:     true,
			},
		},
	}
	if err := persister.SaveLead(ctx, initialLead); err != nil {
		t.Fatalf("SaveLead failed: %v", err)
	}

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		Persister:   persister,
	})

	if err := mgr.Restore(ctx); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	st := mgr.State(leadID)
	if len(st.Bees) != 2 {
		t.Fatalf("expected 2 bees restored, got %d", len(st.Bees))
	}

	// 验证 running 变为 stopped，FinishedAt != nil，Summary 前面包含中断提示，Reported 为 true
	h0 := st.Bees[0]
	if h0.Status != StatusStopped {
		t.Errorf("expected bee 0 status stopped, got %s", h0.Status)
	}
	if h0.FinishedAt == nil {
		t.Errorf("expected bee 0 FinishedAt to be non-nil")
	}
	if !strings.HasPrefix(h0.Summary, "MCode 重启，子代理已中断") {
		t.Errorf("expected bee 0 Summary prefix 'MCode 重启，子代理已中断', got: %s", h0.Summary)
	}
	if h0.Reported {
		t.Errorf("interrupted bee must still be reported to its lead")
	}

	// 验证已完成的 bee 状态未变
	h1 := st.Bees[1]
	if h1.Status != StatusCompleted {
		t.Errorf("expected bee 1 status completed, got %s", h1.Status)
	}

	// 验证 nextIndex 被恢复：新派发的 bee 从 17 开始
	newBees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Next-Bee", Task: "T3", Prompt: "P3"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if len(newBees) != 1 {
		t.Fatalf("expected 1 new bee, got %d", len(newBees))
	}
	if newBees[0].Index != 17 {
		t.Errorf("expected new bee Index=17, got %d", newBees[0].Index)
	}

	// 验证已落盘更新
	persistedLead := persister.leads[leadID]
	if persistedLead.Bees[0].Status != StatusStopped {
		t.Errorf("expected persisted bee 0 to be stopped, got %s", persistedLead.Bees[0].Status)
	}
}

func TestManager_Restore_SkipsPersistForUnchangedLeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	persister := newFakePersister()
	unchangedID := "lead-restore-unchanged"
	changedID := "lead-restore-changed"
	for _, rec := range []LeadRecord{
		{
			LeadThreadID: unchangedID,
			Bees:         []Bee{{ThreadID: "bee-done", Status: StatusCompleted}},
			Queue:        []QueuedBeeRecord{{Index: 1, Spec: BeeSpec{Name: "queued", Task: "queued", Prompt: "queued"}}},
		},
		{
			LeadThreadID: changedID,
			Bees:         []Bee{{ThreadID: "bee-running", Status: StatusRunning}},
		},
	} {
		if err := persister.SaveLead(ctx, rec); err != nil {
			t.Fatalf("SaveLead failed: %v", err)
		}
	}
	persister.mu.Lock()
	persister.saveCounts = make(map[string]int)
	persister.mu.Unlock()

	mgr := NewManager(Options{Persister: persister})
	if err := mgr.Restore(ctx); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	if got := persister.saveCount(unchangedID); got != 0 {
		t.Fatalf("unchanged lead should not be persisted, got %d saves", got)
	}
	if got := len(persister.leads[unchangedID].Queue); got != 1 {
		t.Fatalf("unchanged lead queue should remain persisted, got %d entries", got)
	}
	if got := persister.saveCount(changedID); got != 1 {
		t.Fatalf("changed lead should be persisted once, got %d saves", got)
	}
}

// 验证 DispatchFromReply 中 "dean"、"Eva 2" 精确采用名字与项目解析
func TestManager_DispatchFromReply_NameAndProject(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
		ResolveProject: func(ctx context.Context, ref string) (projectID, workDir string, ok bool) {
			if ref == "known-proj" {
				return "proj-known-id", dir, true
			}
			return "", "", false
		},
	})

	leadID := "lead-reply-names"
	reply := "```swarm\n" + `[
  {
    "bee": "dean",
    "prompt": "Prompt 1",
    "project": "known-proj"
  },
  {
    "bee": "Eva 2",
    "prompt": "Prompt 2",
    "repo": "unknown-repo"
  }
]
` + "```"

	bees, notices, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-lead",
		LeadWorkDir:  dir,
		ReplyText:    reply,
	})
	if err != nil {
		t.Fatalf("DispatchFromReply failed: %v", err)
	}
	if len(bees) != 2 {
		t.Fatalf("expected 2 bees, got %d", len(bees))
	}

	// "dean" -> "Dean"
	if bees[0].Name != "Dean" {
		t.Errorf("expected 'Dean', got %s", bees[0].Name)
	}
	if bees[0].ProjectID != "proj-known-id" {
		t.Errorf("expected ProjectID 'proj-known-id', got %s", bees[0].ProjectID)
	}
	if bees[0].TargetWorkDir != dir {
		t.Errorf("expected TargetWorkDir %s, got %s", dir, bees[0].TargetWorkDir)
	}

	// 名字的显示轮次不参与派发。
	if bees[1].Name != "Eva" {
		t.Errorf("expected 'Eva', got %s", bees[1].Name)
	}
	if bees[1].ProjectID != "proj-lead" {
		t.Errorf("expected ProjectID 'proj-lead', got %s", bees[1].ProjectID)
	}

	// notices 中应记录未找到的项目
	if len(notices) != 1 {
		t.Fatalf("expected 1 notice, got %d: %v", len(notices), notices)
	}
	if !strings.Contains(notices[0], "unknown-repo") {
		t.Errorf("expected notice to mention 'unknown-repo', got: %s", notices[0])
	}
}

// 验证 BuildReport 在有 bee 和无 bee 两种情况下的输出都以 ReportPrefix 开头
func TestBuildReport_Prefix(t *testing.T) {
	t.Parallel()
	// 1. 无 bee
	emptyReport := BuildReport(nil)
	if !strings.HasPrefix(emptyReport, ReportPrefix) {
		t.Fatalf("expected empty report to start with %q, got: %q", ReportPrefix, emptyReport)
	}

	// 2. 有 bee
	bees := []Bee{
		{
			Name:    "Ives",
			Task:    "Fix parser",
			Status:  StatusCompleted,
			Merged:  true,
			Summary: "Parser fixed.",
		},
	}
	report := BuildReport(bees)
	if !strings.HasPrefix(report, ReportPrefix) {
		t.Fatalf("expected report to start with %q, got: %q", ReportPrefix, report)
	}
}

// 已合入的 bee 汇报带落地补丁路径，主代理读它而不是整个文件；未合入时不输出。
func TestBuildReport_DiffLine(t *testing.T) {
	t.Parallel()
	bee := Bee{Name: "Bee-Diff", Task: "改动", Status: StatusCompleted, Merged: true, LandedPatchPath: "/data/swarm-landed/lead-1.patch"}
	if report := BuildReport([]Bee{bee}); !strings.Contains(report, "- Diff: /data/swarm-landed/lead-1.patch\n") {
		t.Fatalf("已合入的 bee 应输出 Diff 行:\n%s", report)
	}
	bee.Merged = false
	if report := BuildReport([]Bee{bee}); strings.Contains(report, "- Diff:") {
		t.Fatalf("未合入的 bee 不应输出 Diff 行:\n%s", report)
	}
}

// LeadReportView 只去掉界面专用字段，子代理总结里同名的行保留。
func TestLeadReportView(t *testing.T) {
	t.Parallel()
	started := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	finished := started.Add(time.Second)
	bees := []Bee{
		{Name: "A", Task: "一", Status: StatusCompleted, StartedAt: started, FinishedAt: &finished, ToolCalls: 2, ChangedFiles: []string{"a.go"}, Summary: "## Conclusion\n- Stats: keep me\n- Conflict files: []"},
		{Name: "B", Task: "二", Status: StatusCompleted, ToolCalls: 1, ConflictFiles: []string{"b.go"}},
	}
	got := LeadReportView(BuildReport(bees))
	if strings.Contains(got, "- Stats: {") || strings.Contains(got, "- Conflict files: null") || strings.Count(got, "- Conflict files: []") != 1 {
		t.Fatalf("应去掉统计行与空冲突行，总结里的同名行保留:\n%s", got)
	}
	for _, want := range []string{"- Changed files: [\"a.go\"]", "- Conflict files: [\"b.go\"]", "- Stats: keep me", "## B: 二 (completed)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q:\n%s", want, got)
		}
	}
}

// (d) 对非待审查 bee 调用 ApproveMerge/DiscardMerge 返回 ErrNoPendingMerge（errors.Is）。
func TestManager_HumanReview_ErrNoPendingMerge(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
	})

	leadID := "lead-no-pending"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "Task 1", Prompt: "P1"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	// 当前 bee 处于 running，非 PendingMerge
	_, errApprove := mgr.ApproveMerge(ctx, leadID, bees[0].ThreadID)
	if !errors.Is(errApprove, ErrNoPendingMerge) {
		t.Errorf("expected ErrNoPendingMerge for running bee on ApproveMerge, got: %v", errApprove)
	}

	errDiscard := mgr.DiscardMerge(ctx, leadID, bees[0].ThreadID)
	if !errors.Is(errDiscard, ErrNoPendingMerge) {
		t.Errorf("expected ErrNoPendingMerge for running bee on DiscardMerge, got: %v", errDiscard)
	}
}

// (e) ClearFinished 不移除 PendingMerge 的 bee。
func TestManager_HumanReview_ClearFinished_PreservesPending(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
	})
	humanReviewSettings(mgr)

	leadID := "lead-clear-preserve"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "Task 1", Prompt: "P1"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	st := mgr.State(leadID)
	wtPath := st.Bees[0].WorktreePath

	// 写入改动
	if err := os.WriteFile(filepath.Join(wtPath, "keep.txt"), []byte("keep content\n"), 0644); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}

	// 结束 bee
	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "done",
	})
	mgr.Tick(ctx)

	st1 := mgr.State(leadID)
	if !st1.Bees[0].PendingMerge {
		t.Fatalf("expected PendingMerge=true")
	}

	// 调用 ClearFinished
	if err := mgr.ClearFinished(ctx, leadID); err != nil {
		t.Fatalf("ClearFinished failed: %v", err)
	}

	// 验证 bee 仍存在
	st2 := mgr.State(leadID)
	if len(st2.Bees) != 1 {
		t.Fatalf("expected 1 bee remaining, got %d", len(st2.Bees))
	}
	if !st2.Bees[0].PendingMerge {
		t.Errorf("expected PendingMerge to still be true")
	}

	// 验证 worktree 依然存在
	if _, err := os.Stat(wtPath); err != nil {
		t.Errorf("expected worktree to still exist, err: %v", err)
	}
}

// (f) 冲突用例：目标仓库在 bee 完成后修改同一行，ApproveMerge 后 ConflictFiles 非空、不置 Merged。
func TestManager_HumanReview_Conflict(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	// 在主分支准备初始文件并提交
	sharedFile := filepath.Join(dir, "shared.txt")
	if err := os.WriteFile(sharedFile, []byte("line 1\nline 2 original\nline 3\n"), 0644); err != nil {
		t.Fatalf("write shared.txt: %v", err)
	}

	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	cmdAdd := exec.CommandContext(ctx, gitBin, "add", "shared.txt")
	cmdAdd.Dir = dir
	_ = cmdAdd.Run()

	cmdCommit := exec.CommandContext(ctx, gitBin, "commit", "-m", "add shared.txt")
	cmdCommit.Dir = dir
	cmdCommit.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test-user",
		"GIT_AUTHOR_EMAIL=test@localhost",
		"GIT_COMMITTER_NAME=test-user",
		"GIT_COMMITTER_EMAIL=test@localhost",
	)
	_ = cmdCommit.Run()

	driver := newFakeDriver()
	wtBaseDir := t.TempDir()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: wtBaseDir,
	})
	humanReviewSettings(mgr)

	leadID := "lead-review-conflict"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "Edit line 2 bee 1", Prompt: "P1"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	st := mgr.State(leadID)
	wt1 := st.Bees[0].WorktreePath

	// Bee 1 修改第 2 行
	if err := os.WriteFile(filepath.Join(wt1, "shared.txt"), []byte("line 1\nline 2 from bee 1\nline 3\n"), 0644); err != nil {
		t.Fatalf("write shared.txt in wt1: %v", err)
	}

	// 让 bee 完成
	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "bee 1 done",
	})
	mgr.Tick(ctx)

	st1 := mgr.State(leadID)
	if !st1.Bees[0].PendingMerge {
		t.Fatalf("expected PendingMerge=true")
	}

	// 目标仓库在 bee 完成后修改同一行
	if err := os.WriteFile(sharedFile, []byte("line 1\nline 2 from target dir\nline 3\n"), 0644); err != nil {
		t.Fatalf("write shared.txt in dir: %v", err)
	}
	// 提交目标侧改动，模拟主工作区在 bee 完成后已有冲突的提交
	gitTestRun(t, dir, "commit", "-am", "target edits line 2")

	// 调用 ApproveMerge：对象层整合发现冲突，返回错误并保持待审查，主工作区不被改动。
	approvedBee, err := mgr.ApproveMerge(ctx, leadID, bees[0].ThreadID)
	if err == nil {
		t.Fatalf("冲突时应返回错误")
	}
	if approvedBee.Merged {
		t.Fatalf("expected Merged=false on conflict")
	}
	if !strings.Contains(approvedBee.MergeError, "与主工作区最新内容冲突") {
		t.Errorf("应记录冲突原因，实际: %q", approvedBee.MergeError)
	}
	if len(approvedBee.ConflictFiles) == 0 {
		t.Fatalf("expected ConflictFiles to be non-empty, got %v", approvedBee.ConflictFiles)
	}
	if approvedBee.ConflictFiles[0] != "shared.txt" {
		t.Fatalf("expected ConflictFiles to contain 'shared.txt', got %v", approvedBee.ConflictFiles)
	}
	if !approvedBee.PendingMerge {
		t.Fatalf("expected PendingMerge=true")
	}
	content, readErr := os.ReadFile(sharedFile)
	if readErr != nil {
		t.Fatalf("read shared.txt: %v", readErr)
	}
	if string(content) != "line 1\nline 2 from target dir\nline 3\n" {
		t.Errorf("主工作区不应被改动: %q", string(content))
	}
	if strings.Contains(string(content), "<<<<<<<") {
		t.Errorf("主工作区不应被改动: %q", string(content))
	}
}

// 补齐单元测试 1：MaxBees 排队测试。并发上限为 1 时，超出上限的 bee 进入排队，前序 bee 完成后自动出队启动。
func TestManager_MaxBeesQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
	})
	mgr.SetSettingsFunc(func() Settings {
		return Settings{
			Enabled:       true,
			AutoDelegate:  true,
			MaxBees:       1, // 限制最大并发数为 1
			WorkspaceMode: "worktree",
		}
	})

	leadID := "lead-queue-test"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-queue",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-1", Task: "task 1", Prompt: "p1"},
			{Name: "Bee-2", Task: "task 2", Prompt: "p2"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	// 此时应只有 1 个 bee 立即启动
	if len(bees) != 1 {
		t.Fatalf("expected 1 bee launched immediately, got %d", len(bees))
	}
	if mgr.QueueLength() != 1 {
		t.Fatalf("expected 1 bee queued, got %d", mgr.QueueLength())
	}

	st := mgr.State(leadID)
	if len(st.Bees) != 1 || st.Bees[0].Status != StatusRunning {
		t.Fatalf("expected 1 running bee in state, got %+v", st.Bees)
	}

	// 完成第一个 bee
	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "bee 1 done",
	})
	mgr.Tick(ctx)

	// 第一个完成后，第二个 bee 应当自动出队并启动
	if mgr.QueueLength() != 0 {
		t.Fatalf("expected queue length to be 0 after tick, got %d", mgr.QueueLength())
	}
	st2 := mgr.State(leadID)
	if len(st2.Bees) != 2 {
		t.Fatalf("expected 2 bees in state now, got %d", len(st2.Bees))
	}
	if st2.Bees[0].Status != StatusCompleted {
		t.Errorf("bee 0 should be completed, got %v", st2.Bees[0].Status)
	}
	if st2.Bees[1].Status != StatusRunning {
		t.Errorf("bee 1 should be running, got %v", st2.Bees[1].Status)
	}

	// 完成第二个 bee
	driver.setSessionState(st2.Bees[1].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "bee 2 done",
	})
	mgr.Tick(ctx)

	st3 := mgr.State(leadID)
	if st3.Bees[1].Status != StatusCompleted {
		t.Errorf("bee 1 should be completed, got %v", st3.Bees[1].Status)
	}
}

// 补齐单元测试 2：WorkspaceMode=shared 共享主工作区测试。不建 worktree，直接在主工作区执行且不需要合并。
func TestManager_WorkspaceModeShared(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()

	var startedWorkDir string
	driver.onStart = func(req kanban.SessionRequest) {
		startedWorkDir = req.WorkDir
	}

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
	})
	mgr.SetSettingsFunc(func() Settings {
		return Settings{
			Enabled:       true,
			AutoDelegate:  true,
			WorkspaceMode: "shared", // 共享主工作区模式
		}
	})

	leadID := "lead-shared-test"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-shared",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-Shared", Task: "task shared", Prompt: "pshared"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if len(bees) != 1 {
		t.Fatalf("expected 1 bee, got %d", len(bees))
	}

	// 验证 WorktreePath 为空且启动目录为主工作区目录
	if bees[0].WorktreePath != "" {
		t.Errorf("expected empty WorktreePath in shared mode, got %q", bees[0].WorktreePath)
	}
	if startedWorkDir != dir {
		t.Errorf("expected session workdir to be %q, got %q", dir, startedWorkDir)
	}

	// 直接在主工作区写文件模拟改动
	if err := os.WriteFile(filepath.Join(dir, "shared_output.txt"), []byte("shared content\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	// 触发 bee 完成
	driver.setSessionState(bees[0].ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "shared work completed",
	})
	mgr.Tick(ctx)

	st := mgr.State(leadID)
	if st.Bees[0].Status != StatusCompleted {
		t.Fatalf("expected StatusCompleted, got %v", st.Bees[0].Status)
	}
	if !st.Bees[0].Merged {
		t.Errorf("expected Merged=true in shared mode")
	}
	if st.Bees[0].PendingMerge {
		t.Errorf("expected PendingMerge=false in shared mode")
	}
}

func TestRetryHandoffOmitsFailureReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()
	var requests []kanban.SessionRequest
	driver.onStart = func(req kanban.SessionRequest) { requests = append(requests, req) }
	mgr := NewManager(Options{Git: runner, Driver: driver, WorktreeDir: t.TempDir()})
	mgr.SetSettingsFunc(func() Settings {
		return Settings{Enabled: true, AutoDelegate: true, RetryFailed: true, WorkspaceMode: "worktree"}
	})
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: "lead-retry-handoff", ProjectID: "proj-retry", LeadWorkDir: dir,
		Bees: []BeeSpec{{Name: "Bee-Retry", Task: "task retry", Prompt: "pretry"}},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bees[0].WorktreePath, "partial.txt"), []byte("partial work"), 0644); err != nil {
		t.Fatal(err)
	}
	failure := kanban.SessionState{Failed: true, FailureReason: "account alice@example.com quota exhausted"}
	driver.setSessionState(bees[0].ThreadID, failure)
	mgr.Tick(ctx)
	driver.setSessionState(bees[0].ThreadID, failure)
	mgr.Tick(ctx)
	if len(requests) != 2 {
		t.Fatalf("expected two session starts, got %d", len(requests))
	}
	prompt := requests[1].Prompt
	for _, secret := range []string{"alice@example.com", "quota exhausted"} {
		if strings.Contains(prompt, secret) {
			t.Errorf("retry prompt contains %q: %q", secret, prompt)
		}
	}
	if !strings.Contains(prompt, "was interrupted by an error") {
		t.Errorf("retry prompt lacks generic error: %q", prompt)
	}
}

// TestManager_RetryFailed_NoThirdAttempt：续接与新 bee 各只有一次机会，之后直接失败，不会无限重试。
func TestManager_RetryFailed_NoThirdAttempt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
	})
	mgr.SetSettingsFunc(func() Settings {
		return Settings{
			Enabled:       true,
			AutoDelegate:  true,
			RetryFailed:   true,
			WorkspaceMode: "worktree",
		}
	})

	leadID := "lead-retry-no-third"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-retry-no-third",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-Retry-NoThird", Task: "task no third", Prompt: "pnothird"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	firstThreadID := bees[0].ThreadID

	// 首次失败：续接原会话
	driver.setSessionState(firstThreadID, kanban.SessionState{
		Running:       false,
		Failed:        true,
		FailureReason: "first failure",
	})
	mgr.Tick(ctx)
	if st := mgr.State(leadID); st.Bees[0].Status != StatusRunning || st.Bees[0].ThreadID != firstThreadID {
		t.Fatalf("expected continue nudge to keep ThreadID %s, got %v/%s", firstThreadID, st.Bees[0].Status, st.Bees[0].ThreadID)
	}

	// 续接后再次失败：换上第一个新 bee
	driver.setSessionState(firstThreadID, kanban.SessionState{
		Running:       false,
		Failed:        true,
		FailureReason: "second failure",
	})
	mgr.Tick(ctx)
	st := mgr.State(leadID)
	secondThreadID := st.Bees[0].ThreadID
	if st.Bees[0].Status != StatusRunning || secondThreadID == firstThreadID {
		t.Fatalf("expected new bee after second failure, got %v/%s", st.Bees[0].Status, secondThreadID)
	}

	// 新 bee 没有续接记录，会先被续接一次；之后不再有新会话，直接失败收尾
	for i := 0; i < 3; i++ {
		current := mgr.State(leadID).Bees[0].ThreadID
		driver.setSessionState(current, kanban.SessionState{
			Running:       false,
			Failed:        true,
			FailureReason: "repeated failure",
		})
		mgr.Tick(ctx)
	}

	if st := mgr.State(leadID); st.Bees[0].Status != StatusFailed {
		t.Fatalf("expected StatusFailed after exhausting retries, got %v", st.Bees[0].Status)
	}

	driver.mu.Lock()
	sessionCount := driver.nextID
	driver.mu.Unlock()
	if sessionCount > 2 {
		t.Errorf("expected at most 2 sessions, got %d", sessionCount)
	}
}

type fakePersisterWithRelation struct {
	mu        sync.Mutex
	leads     []LeadRecord
	relations map[string]fakeRelation
}

func (p *fakePersisterWithRelation) SaveLead(ctx context.Context, rec LeadRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.leads = append(p.leads, rec)
	return nil
}

func (p *fakePersisterWithRelation) LoadLeads(ctx context.Context) ([]LeadRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.leads, nil
}

func (p *fakePersisterWithRelation) SetThreadRelation(ctx context.Context, threadID, parentThreadID string, isHelper bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.relations == nil {
		p.relations = make(map[string]fakeRelation)
	}
	p.relations[threadID] = fakeRelation{parentThreadID: parentThreadID, isHelper: isHelper}
	return nil
}

// 验证派发 bee 时写入 ParentThreadID 与 IsHelper=true
func TestManager_BeeParentThreadRelation(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()
	persister := &fakePersisterWithRelation{}

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		Persister:   persister,
		WorktreeDir: t.TempDir(),
	})
	mgr.Start()
	defer mgr.Stop()

	leadID := "lead-relation-test-01"
	bees, err := mgr.Dispatch(context.Background(), DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "p1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-Rel", Task: "test relation", Prompt: "p"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if len(bees) != 1 {
		t.Fatalf("expected 1 bee, got %d", len(bees))
	}
	thID := bees[0].ThreadID

	// 验证 driver 收到了关联
	driver.mu.Lock()
	rel, ok := driver.relations[thID]
	driver.mu.Unlock()
	if !ok {
		t.Fatalf("expected driver to receive thread relation for %s", thID)
	}
	if rel.parentThreadID != leadID || !rel.isHelper {
		t.Errorf("driver relation = %+v, want parent=%s, isHelper=true", rel, leadID)
	}

	// 验证 persister 收到了关联
	persister.mu.Lock()
	pRel, pOk := persister.relations[thID]
	persister.mu.Unlock()
	if !pOk {
		t.Fatalf("expected persister to receive thread relation for %s", thID)
	}
	if pRel.parentThreadID != leadID || !pRel.isHelper {
		t.Errorf("persister relation = %+v, want parent=%s, isHelper=true", pRel, leadID)
	}
}

// 验证 LastAssistantText 为空时最多追问 emptyNudgeLimit 次，超限后仍为空则标记失败
func TestManager_EmptyAssistantNudgeAndFallback(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
	})
	mgr.Start()
	defer mgr.Stop()

	ctx := context.Background()
	leadID := "lead-empty-nudge-01"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "p1",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-Empty", Task: "test empty", Prompt: "p"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	thID := bees[0].ThreadID

	// 1. 模拟子会话非 running 且未失败，但 LastAssistantText 为空
	driver.setSessionState(thID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "",
	})

	// 前 3 次 Tick：每次均应触发追问并保持 Running
	for i := 1; i <= emptyNudgeLimit; i++ {
		mgr.Tick(ctx)

		driver.mu.Lock()
		followUpCount := len(driver.followUps)
		driver.mu.Unlock()
		if followUpCount != i {
			t.Fatalf("tick %d: expected %d followUps sent, got %d", i, i, followUpCount)
		}

		st := mgr.State(leadID)
		if st.Bees[0].Status != StatusRunning {
			t.Fatalf("tick %d: expected bee to remain StatusRunning after empty nudge, got %v", i, st.Bees[0].Status)
		}
	}

	// 2. 第 4 次 Tick：达到催促上限后仍为空，应标记为 StatusFailed，Summary 为 '子代理未输出最终汇报'
	mgr.Tick(ctx)

	st2 := mgr.State(leadID)
	if st2.Bees[0].Status != StatusFailed {
		t.Fatalf("expected StatusFailed after exceeding empty nudge limit, got %v", st2.Bees[0].Status)
	}
	if st2.Bees[0].Summary != "子代理未输出最终汇报" {
		t.Errorf("expected summary '子代理未输出最终汇报', got %q", st2.Bees[0].Summary)
	}
}

// TestIsNoticeAndBeePrompt 验证新旧两种通知与子代理任务前缀都能识别。
func TestIsNoticeAndBeePrompt(t *testing.T) {
	t.Parallel()
	for _, text := range []string{ReportPrefix + "Ives finished.", NoticePrefix + "已派出 Ives", "[编排] 已派出 Ives", "[编排] 子代理汇报：Ives 已结束工作。", "[Hydra] 协作者汇报：Ives 已结束工作。"} {
		if !IsNotice(text) {
			t.Errorf("IsNotice(%q) = false", text)
		}
	}
	for _, text := range []string{ReportPrefix + "Ives finished.", "[编排] 子代理汇报：Ives 已结束工作。", "  [Hydra] 协作者汇报：Ives 已结束工作。"} {
		if !IsReport(text) {
			t.Errorf("IsReport(%q) = false", text)
		}
	}
	for _, text := range []string{NoticePrefix + "已派出 Ives", "[Swarm mode] rules"} {
		if IsReport(text) {
			t.Errorf("IsReport(%q) = true", text)
		}
	}
	if IsNotice("普通消息 [Swarm]") || IsNotice("[Swarm mode] rules") {
		t.Error("前缀不在开头或不是通知前缀，不应识别为通知")
	}
	for _, text := range []string{BeePromptPrefix + "Ives, dispatched by the lead.", "你是子代理 Ives，由主代理派发", "你是 Hydra head Ives，在独立工作副本中"} {
		if !IsBeePrompt(text) {
			t.Errorf("IsBeePrompt(%q) = false", text)
		}
	}
}

// 主会话自己还在执行一轮回复时不能投递汇报：投递方只会把汇报排进主会话的跟进队列并返回成功，
// 而队列只在「正常结束且没有进行中 bee」的那一轮末尾派发，那一轮早已结束，汇报就会永久滞留，
// bee 却已被标记为已汇报而不再重发。汇报应等主会话空闲后的下一个 tick 才发送。
func TestCheckReports_WaitsForIdleLead(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()
	driver := newFakeDriver()

	var mu sync.Mutex
	var reports []string
	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		OnReport: func(leadThreadID, message string) error {
			mu.Lock()
			reports = append(reports, message)
			mu.Unlock()
			return nil
		},
	})

	leadID := "lead-busy"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-1",
		LeadWorkDir:  dir,
		Bees:         []BeeSpec{{Name: "Aspen", Task: "task 1", Prompt: "prompt 1"}},
	})
	if err != nil {
		t.Fatalf("Dispatch 失败: %v", err)
	}
	bee := bees[0]
	if err := os.WriteFile(filepath.Join(bee.WorktreePath, "a.txt"), []byte("a\n"), 0644); err != nil {
		t.Fatalf("写入 bee 工作副本失败: %v", err)
	}
	driver.setSessionState(bee.ThreadID, kanban.SessionState{Running: false, LastAssistantText: "done"})
	// 主会话自身仍在执行一轮回复。
	driver.setSessionState(leadID, kanban.SessionState{Running: true})

	mgr.Tick(ctx)

	mu.Lock()
	pending := len(reports)
	mu.Unlock()
	if pending != 0 {
		t.Fatalf("主会话运行中不应投递汇报，实际 %d 条", pending)
	}
	if h := beeByThread(t, mgr, leadID, bee.ThreadID); h.Reported {
		t.Error("汇报未送达时不应标记为已汇报")
	}

	// 主会话空闲后的下一个 tick 补发，且只发一次。
	driver.setSessionState(leadID, kanban.SessionState{Running: false})
	mgr.Tick(ctx)

	mu.Lock()
	got := append([]string(nil), reports...)
	mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("主会话空闲后应补发一次汇报，实际 %d 条", len(got))
	}
	if !strings.HasPrefix(got[0], ReportPrefix) {
		t.Errorf("汇报应以 %q 开头，实际 %q", ReportPrefix, got[0])
	}
	if h := beeByThread(t, mgr, leadID, bee.ThreadID); !h.Reported {
		t.Error("汇报送达后应标记为已汇报")
	}

	mgr.Tick(ctx)
	mu.Lock()
	got = append([]string(nil), reports...)
	mu.Unlock()
	if len(got) != 1 {
		t.Errorf("重复 Tick 不应重复汇报，实际 %d 条", len(got))
	}
}

// TestManager_BeeFailure_ReportsErrorReasonToLead 验证 bee 一轮以启动错误等失败时，
// lead 收到的回报文本和 bee 的 Summary 都包含错误原因。
func TestManager_BeeFailure_ReportsErrorReasonToLead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	driver := newFakeDriver()

	var reports []string
	var reportMu sync.Mutex

	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		OnReport: func(leadThreadID, message string) error {
			reportMu.Lock()
			reports = append(reports, message)
			reportMu.Unlock()
			return nil
		},
	})

	leadID := "lead-err-report"
	bees, err := mgr.Dispatch(ctx, DispatchRequest{
		LeadThreadID: leadID,
		ProjectID:    "proj-err-report",
		LeadWorkDir:  dir,
		Bees: []BeeSpec{
			{Name: "Bee-Error", Task: "task with start error", Prompt: "perror"},
		},
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	beeThreadID := bees[0].ThreadID

	const failErr = `pi: start: exec: "pi": executable file not found in $PATH`
	driver.setSessionState(beeThreadID, kanban.SessionState{
		Running:       false,
		Failed:        true,
		FailureReason: failErr,
	})

	mgr.Tick(ctx)

	st := mgr.State(leadID)
	if len(st.Bees) != 1 {
		t.Fatalf("expected 1 bee, got %d", len(st.Bees))
	}
	if st.Bees[0].Status != StatusFailed {
		t.Fatalf("expected bee status to be StatusFailed, got %v", st.Bees[0].Status)
	}
	if !strings.Contains(st.Bees[0].Summary, "executable file not found") {
		t.Errorf("expected bee Summary to contain 'executable file not found', got %q", st.Bees[0].Summary)
	}

	reportMu.Lock()
	defer reportMu.Unlock()
	if len(reports) != 1 {
		t.Fatalf("expected 1 report sent to lead, got %d", len(reports))
	}
	if !strings.Contains(reports[0], "executable file not found") {
		t.Errorf("expected lead report text to contain 'executable file not found', got %q", reports[0])
	}
}

func TestFormatFailureReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "   ",
			want: "",
		},
		{
			name: "status failed",
			in:   "failed",
			want: "",
		},
		{
			name: "status ERROR",
			in:   "ERROR",
			want: "",
		},
		{
			name: "status attention: failed",
			in:   "attention: failed",
			want: "",
		},
		{
			name: "start exec error",
			in:   `pi: start: exec: "pi": executable file not found in $PATH`,
			want: `启动失败：pi: start: exec: "pi": executable file not found in $PATH`,
		},
		{
			name: "already has prefix",
			in:   "启动失败：executable not found",
			want: "启动失败：executable not found",
		},
		{
			name: "runtime error",
			in:   "context deadline exceeded",
			want: "运行失败：context deadline exceeded",
		},
		{
			name: "truncate to 500",
			in:   strings.Repeat("a", 600),
			want: "运行失败：" + strings.Repeat("a", 500),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := formatFailureReason(tc.in)
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHandoffPromptIncludesLastOutput(t *testing.T) {
	t.Parallel()
	short := handoffPrompt("was interrupted by \"失败\"", []string{"a.go", "b.go"}, "最后输出", "原始任务")
	for _, want := range []string{"a.go, b.go", "最后输出", "原始任务", "## Handoff", "## What to do"} {
		if !strings.Contains(short, want) {
			t.Fatalf("交接提示缺少 %q：%q", want, short)
		}
	}
	if got := handoffPrompt("was interrupted by \"失败\"", nil, "", "任务"); strings.Contains(got, "Its last output") {
		t.Fatalf("空输出不应出现最后输出条目：%q", got)
	}
	long := strings.Repeat("前", 2001) + "末尾"
	got := handoffPrompt("was interrupted by \"失败\"", nil, long, "任务")
	if !strings.Contains(got, "truncated") || !strings.Contains(got, "末尾\n\n## What to do") {
		t.Fatalf("超长输出应标注截断并保留末尾：%q", got)
	}
	if strings.Contains(got, strings.Repeat("前", 2001)) {
		t.Fatal("超长输出不应保留被截断的开头")
	}
	body := strings.Split(strings.Split(got, "the last 2000 characters follow)\n")[1], "\n\n## What to do")[0]
	if want := string([]rune(long)[len([]rune(long))-2000:]); body != want {
		t.Fatal("截断必须精确保留末尾 2000 rune")
	}
	atLimit := strings.Repeat("界", 2000)
	if got := handoffPrompt("中断", nil, atLimit, "任务"); strings.Contains(got, "truncated") || !strings.Contains(got, atLimit) {
		t.Fatal("恰好 2000 rune 时不应截断")
	}
}

func TestDispatchQueuesOverlappingFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	persister := newFakePersister()
	mgr := NewManager(Options{Git: runner, Driver: newFakeDriver(), WorktreeDir: t.TempDir(), Persister: persister})
	mgr.SetSettingsFunc(func() Settings { return Settings{Enabled: true, AutoDelegate: true, WorkspaceMode: "worktree"} })
	leadID := "lead-scope-dispatch"
	firstText := "```swarm\n[{\"task\":\"first\",\"prompt\":\"修改 internal/swarm/shared.go\",\"files\":[\"./internal/swarm/shared.go\"]}]\n```"
	bees, _, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{LeadThreadID: leadID, ProjectID: "p", LeadWorkDir: dir, ReplyText: firstText})
	if err != nil || len(bees) != 1 {
		t.Fatalf("首条委派失败：bees=%d err=%v", len(bees), err)
	}
	if !strings.Contains(bees[0].Prompt, "internal/ui/sidebar.go:865") {
		t.Fatalf("组装后的提示应包含汇报示例路径：%q", bees[0].Prompt)
	}
	secondText := "```swarm\n[{\"task\":\"second\",\"prompt\":\"修改 internal/swarm/shared.go\",\"files\":[\"internal/swarm/shared.go\"]}]\n```"
	queued, _, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{LeadThreadID: leadID, ProjectID: "p", LeadWorkDir: dir, ReplyText: secondText})
	if err != nil {
		t.Fatalf("重叠委派失败：%v", err)
	}
	if len(queued) != 0 || mgr.QueueLength() != 1 {
		t.Fatalf("重叠 files 应排队：bees=%d queued=%d", len(queued), mgr.QueueLength())
	}
	thirdText := "```swarm\n[{\"task\":\"third\",\"prompt\":\"修改 internal/swarm/other.go，参考 internal/swarm/shared.go 与 docs/\",\"files\":[\"internal/swarm/other.go\"]}]\n```"
	started, _, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{LeadThreadID: leadID, ProjectID: "p", LeadWorkDir: dir, ReplyText: thirdText})
	if err != nil || len(started) != 1 {
		t.Fatalf("显式 files 不重叠时即使 prompt 提相同路径/目录也应立即并行启动：bees=%d err=%v", len(started), err)
	}
	if !strings.Contains(started[0].Prompt, "internal/ui/sidebar.go:865") {
		t.Fatal("不同 brief 的组装提示也应包含同一个示例路径")
	}
	fourthText := "```swarm\n[{\"task\":\"fourth\",\"prompt\":\"检查 docs/spec.md 与 internal/swarm/shared.go\"}]\n```"
	fourth, _, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{LeadThreadID: leadID, ProjectID: "p", LeadWorkDir: dir, ReplyText: fourthText})
	if err != nil || len(fourth) != 1 {
		t.Fatalf("未声明 files 时不应受其它条目路径影响：bees=%d err=%v", len(fourth), err)
	}
	fifthText := "```swarm\n[{\"task\":\"fifth\",\"prompt\":\"同样读取 docs/spec.md 与 internal/swarm/shared.go\"}]\n```"
	fifth, _, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{LeadThreadID: leadID, ProjectID: "p", LeadWorkDir: dir, ReplyText: fifthText})
	if err != nil || len(fifth) != 1 {
		t.Fatalf("未声明 files 且 prompt 共享路径/目录时应直接并行不入队：bees=%d err=%v", len(fifth), err)
	}
	// 经 JSON 落盘再恢复，排队条目保留 Files 与原始 Brief。
	data, err := json.Marshal(persister.leads[leadID])
	if err != nil {
		t.Fatal(err)
	}
	var rec LeadRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Queue) != 1 || rec.Queue[0].Spec.Brief != "修改 internal/swarm/shared.go" || !reflect.DeepEqual(rec.Queue[0].Spec.Files, []string{"internal/swarm/shared.go"}) {
		t.Fatalf("落盘排队条目丢失 Files 或原始 Brief：%+v", rec.Queue)
	}
	if err := persister.SaveLead(ctx, rec); err != nil {
		t.Fatal(err)
	}
	restored := NewManager(Options{Persister: persister})
	if err := restored.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	restoredSpec := restored.leads[leadID].heldQueue[0].spec
	if restoredSpec.Brief != rec.Queue[0].Spec.Brief || !reflect.DeepEqual(restoredSpec.Files, rec.Queue[0].Spec.Files) {
		t.Fatalf("恢复后 spec = %+v", restoredSpec)
	}
}

func TestDispatchScopeBoundaries(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		active    Bee
		spec      BeeSpec
		otherLead bool
		want      bool
	}{
		{name: "审查中", active: Bee{Status: StatusCompleted, ReviewState: ReviewRunning, Files: []string{"a.go"}}, spec: BeeSpec{Files: []string{"a.go"}}, want: true},
		{name: "已有改动文件", active: Bee{Status: StatusRunning, Files: []string{"a.go"}, ChangedFiles: []string{"b.go"}}, spec: BeeSpec{Files: []string{"b.go"}}, want: true},
		{name: "运行中Files为空但ChangedFiles命中", active: Bee{Status: StatusRunning, ChangedFiles: []string{"a.go"}}, spec: BeeSpec{Files: []string{"a.go"}}, want: true},
		{name: "只读新条目", active: Bee{Status: StatusRunning, Files: []string{"a.go"}}, spec: BeeSpec{Files: []string{"a.go"}, ReadOnly: true}},
		{name: "只读运行条目", active: Bee{Status: StatusRunning, Files: []string{"a.go"}, ReadOnly: true}, spec: BeeSpec{Files: []string{"a.go"}}},
		{name: "已结束", active: Bee{Status: StatusCompleted, Files: []string{"a.go"}}, spec: BeeSpec{Files: []string{"a.go"}}},
		{name: "仅Brief文本提同路径或目录不冲突", active: Bee{Status: StatusRunning, Brief: "修改 a.go 与 docs/"}, spec: BeeSpec{Brief: "修改 a.go 与 docs/"}},
		{name: "仅Brief文本提路径与显式Files不冲突", active: Bee{Status: StatusRunning, Brief: "修改 a.go"}, spec: BeeSpec{Files: []string{"a.go"}}},
		{name: "不同lead", active: Bee{Status: StatusRunning, Files: []string{"a.go"}}, spec: BeeSpec{Files: []string{"a.go"}}, otherLead: true},
		{name: "同一目录项冲突", active: Bee{Status: StatusRunning, Files: []string{"internal/swarm/"}}, spec: BeeSpec{Files: []string{"internal/swarm/"}}, want: true},
		{name: "目录项与其下文件冲突", active: Bee{Status: StatusRunning, Files: []string{"internal/swarm/"}}, spec: BeeSpec{Files: []string{"internal/swarm/a.go"}}, want: true},
		{name: "文件与其上目录项冲突", active: Bee{Status: StatusRunning, Files: []string{"internal/swarm/a.go"}}, spec: BeeSpec{Files: []string{"internal/swarm/"}}, want: true},
		{name: "相似前缀不冲突", active: Bee{Status: StatusRunning, Files: []string{"internal/sw/"}}, spec: BeeSpec{Files: []string{"internal/swarm/a.go"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mgr := NewManager(Options{})
			leadID := "lead"
			if tt.otherLead {
				leadID = "other"
			}
			mgr.leads[leadID] = &leadState{bees: []Bee{tt.active}}
			_, files := mgr.overlappingSpecLocked("lead", tt.spec)
			if got := len(files) > 0; got != tt.want {
				t.Fatalf("冲突文件 = %v，应冲突 = %v", files, tt.want)
			}
		})
	}
}

func TestDispatchConcurrentOverlappingFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	mgr := NewManager(Options{Git: runner, Driver: newFakeDriver(), WorktreeDir: t.TempDir()})
	mgr.SetSettingsFunc(func() Settings { return Settings{Enabled: true, AutoDelegate: true} })
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := mgr.DispatchSingleEntry(ctx, SingleEntryRequest{
				LeadThreadID: "lead-scope-race", ProjectID: "p", LeadWorkDir: dir,
				Entry: Delegation{Task: "修改", Prompt: "修改 a.go", Files: []string{"a.go"}},
			})
			if err != nil {
				t.Errorf("派发失败：%v", err)
			}
		}()
	}
	wg.Wait()
	state := mgr.State("lead-scope-race")
	if len(state.Bees) != 1 || state.Queued != 1 {
		t.Fatalf("并发派发重叠条目应只启动一个：%+v", state)
	}
}

func TestProcessQueueHoldsOverlappingEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runner, dir := initTestRepo(t)
	mgr := NewManager(Options{Git: runner, Driver: newFakeDriver(), WorktreeDir: t.TempDir()})
	mgr.SetSettingsFunc(func() Settings { return Settings{Enabled: true, MaxBees: 3, WorkspaceMode: "worktree"} })
	leadID := "lead-scope-queue"
	mgr.SetEnabled(leadID, true)
	mgr.mu.Lock()
	mgr.leads[leadID].bees = append(mgr.leads[leadID].bees, Bee{Name: "Running", Status: StatusRunning, Files: []string{"internal/swarm/shared.go"}})
	mgr.queue = []queuedBee{
		{leadThreadID: leadID, projectID: "p", leadWorkDir: dir, index: 1, spec: BeeSpec{Name: "Queued-1", Task: "one", Prompt: "one", Files: []string{"internal/swarm/shared.go"}}},
		{leadThreadID: leadID, projectID: "p", leadWorkDir: dir, index: 2, spec: BeeSpec{Name: "Queued-2", Task: "two", Prompt: "two", Files: []string{"internal/swarm/shared.go"}}},
	}
	mgr.mu.Unlock()

	mgr.processQueue(ctx)
	if got := mgr.QueueLength(); got != 2 {
		t.Fatalf("运行中 bee 冲突时应全部留队：%d", got)
	}
	mgr.mu.Lock()
	mgr.leads[leadID].bees[0].Status = StatusCompleted
	mgr.mu.Unlock()
	mgr.processQueue(ctx)
	if got := mgr.QueueLength(); got != 1 {
		t.Fatalf("本轮只应放行一个互相重叠的条目：%d", got)
	}
	state := mgr.State(leadID)
	if len(state.Bees) != 2 || state.Bees[1].Name != "Queued-1" || state.Bees[1].Status != StatusRunning {
		t.Fatalf("首个排队条目应启动：%+v", state.Bees)
	}
	mgr.mu.Lock()
	mgr.leads[leadID].bees[1].Status = StatusCompleted
	mgr.mu.Unlock()
	mgr.processQueue(ctx)
	if got := mgr.QueueLength(); got != 0 {
		t.Fatalf("前一个条目结束后应放行下一个：%d", got)
	}
}

type sessionStatusDriver struct {
	*fakeDriver
	stateCalls  int
	statusCalls int
}

func (d *sessionStatusDriver) SessionState(ctx context.Context, threadID string) (kanban.SessionState, error) {
	d.stateCalls++
	return d.fakeDriver.SessionState(ctx, threadID)
}

func (d *sessionStatusDriver) SessionStatus(ctx context.Context, threadID string) (kanban.SessionState, error) {
	d.statusCalls++
	return d.fakeDriver.SessionState(ctx, threadID)
}

func TestTickIdleLeadUsesSessionStatus(t *testing.T) {
	t.Parallel()
	driver := &sessionStatusDriver{fakeDriver: newFakeDriver()}
	driver.setSessionState("lead", kanban.SessionState{})
	idleCalls := 0
	mgr := NewManager(Options{Driver: driver, Git: &git.Runner{}, OnBeesIdle: func(context.Context, string) { idleCalls++ }})
	mgr.leads["lead"] = &leadState{}
	mgr.Tick(context.Background())
	if idleCalls != 1 || driver.statusCalls != 1 || driver.stateCalls != 0 {
		t.Fatalf("idle=%d SessionStatus=%d SessionState=%d", idleCalls, driver.statusCalls, driver.stateCalls)
	}
}

func TestRosterNameNotReusedWithinRequest(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()

	driver := newFakeDriver()
	mgr := NewManager(Options{
		Git:         runner,
		Driver:      driver,
		WorktreeDir: t.TempDir(),
		OnReport:    func(string, string) error { return nil },
	})
	mgr.SetSettingsFunc(func() Settings {
		return Settings{
			Enabled:           true,
			AutoDelegate:      true,
			WorkspaceMode:     "worktree",
			AutoClearFinished: true,
		}
	})

	leadID := "lead-roster-within-request"
	dispatchOne := func(task, prompt string) Bee {
		t.Helper()
		reply := "```swarm\n" + `[{"task":"` + task + `","prompt":"` + prompt + `"}]` + "\n```"
		bees, notices, err := mgr.DispatchFromReply(ctx, ReplyDispatchRequest{
			LeadThreadID: leadID,
			ProjectID:    "proj-1",
			LeadWorkDir:  dir,
			ReplyText:    reply,
		})
		if err != nil {
			t.Fatalf("DispatchFromReply(%s) failed: %v", task, err)
		}
		if len(notices) != 0 {
			t.Fatalf("expected 0 notices for %s, got %v", task, notices)
		}
		if len(bees) != 1 {
			t.Fatalf("expected 1 bee for %s, got %d", task, len(bees))
		}
		return bees[0]
	}

	mgr.BeginLeadRequest(leadID)
	first := dispatchOne("Task 1", "Prompt 1")
	if first.Name != "Aria" {
		t.Fatalf("expected first bee name Aria, got %s", first.Name)
	}

	driver.setSessionState(first.ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "done 1",
	})
	mgr.Tick(ctx)
	if remaining := mgr.State(leadID).Bees; len(remaining) != 0 {
		t.Fatalf("expected autoClearFinished to clear bees, got %d", len(remaining))
	}

	second := dispatchOne("Task 2", "Prompt 2")
	if second.Name != "Bram" {
		t.Fatalf("expected second bee within same request to be Bram, got %s", second.Name)
	}

	driver.setSessionState(second.ThreadID, kanban.SessionState{
		Running:           false,
		Failed:            false,
		LastAssistantText: "done 2",
	})
	mgr.Tick(ctx)
	if remaining := mgr.State(leadID).Bees; len(remaining) != 0 {
		t.Fatalf("expected autoClearFinished to clear bees before next request, got %d", len(remaining))
	}

	mgr.BeginLeadRequest(leadID)
	third := dispatchOne("Task 3", "Prompt 3")
	if third.Name != "Aria" {
		t.Fatalf("expected first bee of new request to reset to Aria, got %s", third.Name)
	}
}

// 已合入且存过补丁文件的 bee 不再把补丁留在记录里；查看 diff 改读补丁文件。未合入的补丁必须保留。
func TestManager_DropsLandedPatchFromRecord(t *testing.T) {
	t.Parallel()
	runner, dir := initTestRepo(t)
	ctx := context.Background()
	landed := filepath.Join(t.TempDir(), "landed.patch")
	if err := os.WriteFile(landed, []byte("landed diff"), 0o644); err != nil {
		t.Fatal(err)
	}
	persister := newFakePersister()
	const leadID = "lead-drop-patch"
	if err := persister.SaveLead(ctx, LeadRecord{LeadThreadID: leadID, LeadWorkDir: dir, Bees: []Bee{
		{ThreadID: "landed", Status: StatusCompleted, Merged: true, Reported: true, LandedPatchPath: landed, MergePatch: []byte("landed diff")},
		{ThreadID: "no-file", Status: StatusCompleted, Merged: true, Reported: true, LandedPatchPath: landed + ".missing", MergePatch: []byte("only copy")},
		{ThreadID: "failed", Status: StatusFailed, Reported: true, LandedPatchPath: landed, MergePatch: []byte("not merged")},
	}}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(Options{Git: runner, Driver: newFakeDriver(), WorktreeDir: t.TempDir(), Persister: persister})
	if err := mgr.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	records, _ := persister.LoadLeads(ctx)
	for i, want := range []string{"", "only copy", "not merged"} {
		if got := string(records[0].Bees[i].MergePatch); got != want {
			t.Errorf("落盘的 %s 补丁 = %q，期望 %q", records[0].Bees[i].ThreadID, got, want)
		}
	}
	if patch, err := mgr.MergeDiff(ctx, leadID, "landed"); err != nil || string(patch) != "landed diff" {
		t.Fatalf("应从补丁文件读取 diff: %q %v", patch, err)
	}
}
