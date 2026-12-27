package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mcode/internal/git"
	"mcode/internal/harness"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
)

func (b *fakeBackend) GetDiff(ctx context.Context, params wire.ThreadsGetDiffParams) (wire.ThreadsGetDiffResult, error) {
	return wire.ThreadsGetDiffResult{
		ThreadID:     params.ThreadID,
		TurnID:       params.TurnID,
		Diff:         "",
		Truncated:    false,
		FilesChanged: []string{},
		Turns:        []wire.ReviewTurn{},
	}, nil
}

func TestMemoryBackend_GetDiffWorkflow(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	// 1. 初始化 Git 仓库并设置用户身份
	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")

	// 写入初始基线文件并提交，作为工作区基准 HEAD
	baseFile := filepath.Join(repoDir, "base.txt")
	if err := os.WriteFile(baseFile, []byte("baseline content\n"), 0644); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "initial commit")

	headBefore := runGit("rev-parse", "HEAD")
	statusBefore := runGit("status", "--porcelain")

	// 2. 初始化 MemoryBackend 与关联项目
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{
		ID:   projID,
		Name: "test-git-project",
		Path: repoDir,
	})

	// 3. 注册 Mock Harness，在 Run 中针对不同轮次写入与修改文件
	var (
		turnCount int
		turnIDs   []string
	)
	mockH := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			turnCount++
			turnIDs = append(turnIDs, turn.ID)
			if turnCount == 1 {
				// 第一轮：新增 file1.txt
				f1 := filepath.Join(turn.WorkDir, "file1.txt")
				if err := os.WriteFile(f1, []byte("content line 1\n"), 0644); err != nil {
					return err
				}
			} else if turnCount == 2 {
				// 第二轮：新增 file2.txt
				f2 := filepath.Join(turn.WorkDir, "file2.txt")
				if err := os.WriteFile(f2, []byte("content line 2\n"), 0644); err != nil {
					return err
				}
			}
			emit(harness.Event{Type: harness.EventText, Text: fmt.Sprintf("Turn %d completed", turnCount)})
			emit(harness.Event{Type: harness.EventDone})
			return nil
		},
	}
	backend.RegisterHarness(mockH)

	// 4. 创建会话并执行第一轮与第二轮
	thRes, err := backend.CreateThread(ctx, wire.ThreadCreateParams{
		ProjectID: projID,
		ActionID:  newUUID(),
	})
	if err != nil {
		t.Fatalf("CreateThread failed: %v", err)
	}
	threadID := thRes.ThreadID

	// 执行第一轮
	_, err = backend.SendMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "run first turn",
		ActionID: newUUID(),
	})
	if err != nil {
		t.Fatalf("SendMessage turn 1 failed: %v", err)
	}
	waitThreadIdle(t, backend, ctx, threadID)

	// 执行第二轮
	_, err = backend.SendMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "run second turn",
		ActionID: newUUID(),
	})
	if err != nil {
		t.Fatalf("SendMessage turn 2 failed: %v", err)
	}
	waitThreadIdle(t, backend, ctx, threadID)

	if len(turnIDs) < 2 {
		t.Fatalf("expected at least 2 turns recorded, got %d", len(turnIDs))
	}
	turn1ID := turnIDs[0]
	turn2ID := turnIDs[1]

	// 5. 断言存在两个 turn 的 start 和 end ref
	gitRunner := git.NewRunner(gitBin, 4)
	refs, err := gitRunner.ListRefs(ctx, repoDir, "refs/mcode/checkpoints/"+threadID+"/")
	if err != nil {
		t.Fatalf("ListRefs checkpoints failed: %v", err)
	}

	expectedRefs := map[string]bool{
		git.CheckpointRef(threadID, turn1ID) + "/start": false,
		git.CheckpointRef(threadID, turn1ID) + "/end":   false,
		git.CheckpointRef(threadID, turn2ID) + "/start": false,
		git.CheckpointRef(threadID, turn2ID) + "/end":   false,
	}
	for _, r := range refs {
		if _, ok := expectedRefs[r.Name]; ok {
			expectedRefs[r.Name] = true
		}
	}
	for refName, found := range expectedRefs {
		if !found {
			t.Errorf("expected checkpoint ref %s not found in repository", refName)
		}
	}

	// 6. 对第二轮调用 getDiff，断言只包含第二轮的改动
	diffTurn2, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{
		ThreadID: threadID,
		TurnID:   &turn2ID,
	})
	if err != nil {
		t.Fatalf("GetDiff turn2 failed: %v", err)
	}
	if !strings.Contains(diffTurn2.Diff, "file2.txt") {
		t.Errorf("expected turn2 diff to contain file2.txt, got:\n%s", diffTurn2.Diff)
	}
	if strings.Contains(diffTurn2.Diff, "file1.txt") {
		t.Errorf("expected turn2 diff NOT to contain file1.txt, got:\n%s", diffTurn2.Diff)
	}
	if len(diffTurn2.FilesChanged) != 1 || diffTurn2.FilesChanged[0] != "file2.txt" {
		t.Errorf("expected turn2 filesChanged [file2.txt], got: %v", diffTurn2.FilesChanged)
	}

	// 7. 不带 turnID 时调用 getDiff，断言包含全部改动，且 turns 长度为 2
	diffAll, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{
		ThreadID: threadID,
	})
	if err != nil {
		t.Fatalf("GetDiff all turns failed: %v", err)
	}
	if !strings.Contains(diffAll.Diff, "file1.txt") || !strings.Contains(diffAll.Diff, "file2.txt") {
		t.Errorf("expected all-turns diff to contain both file1.txt and file2.txt, got:\n%s", diffAll.Diff)
	}
	if len(diffAll.Turns) != 2 {
		t.Fatalf("expected turns length 2, got %d", len(diffAll.Turns))
	}
	if diffAll.Turns[0].TurnID != turn1ID || diffAll.Turns[1].TurnID != turn2ID {
		t.Errorf("unexpected turns order or ID: %+v", diffAll.Turns)
	}
	if !diffAll.Turns[0].HasChanges || !diffAll.Turns[1].HasChanges {
		t.Errorf("expected both turns to have changes, got: %+v", diffAll.Turns)
	}

	// 8. 断言非 git 目录的项目会返回 failureReason，且不报错
	nonGitDir := t.TempDir()
	nonGitProjID := newUUID()
	backend.AddProject(wire.ProjectSummary{
		ID:   nonGitProjID,
		Name: "non-git-project",
		Path: nonGitDir,
	})
	thNG, err := backend.CreateThread(ctx, wire.ThreadCreateParams{
		ProjectID: nonGitProjID,
		ActionID:  newUUID(),
	})
	if err != nil {
		t.Fatalf("CreateThread for non-git project failed: %v", err)
	}
	ngDiff, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{
		ThreadID: thNG.ThreadID,
	})
	if err != nil {
		t.Fatalf("expected GetDiff on non-git dir not to error, got: %v", err)
	}
	if ngDiff.FailureReason == nil || *ngDiff.FailureReason == "" {
		t.Errorf("expected failureReason to be non-empty for non-git project")
	}
	if ngDiff.Diff != "" {
		t.Errorf("expected empty diff for non-git project, got: %s", ngDiff.Diff)
	}

	// 9. 断言用户仓库的 HEAD 和 index 保持不变
	headAfter := runGit("rev-parse", "HEAD")
	if headBefore != headAfter {
		t.Errorf("expected HEAD commit to remain %s, got %s", headBefore, headAfter)
	}
	cachedDiff := runGit("diff", "--cached")
	if cachedDiff != "" {
		t.Errorf("expected user index to be untouched (empty cached diff), got: %s", cachedDiff)
	}
	statusAfter := runGit("status", "--porcelain")
	// 初始状态与最终状态对比：仅工作区增加了未暂存的 untracked 文件，用户暂存区 index 没有任何 staged 变更
	for _, line := range strings.Split(statusAfter, "\n") {
		if strings.HasPrefix(line, "A ") || strings.HasPrefix(line, "M ") || strings.HasPrefix(line, "D ") {
			t.Errorf("unexpected staged index change in status: %s", line)
		}
	}
	_ = statusBefore

	// 10. 通过 dispatcher 调用一次 threads.getDiff，校验 JSON 字段名
	conn := &fakeConn{info: ClientInfo{Authenticated: true}}
	dispatcher := NewDispatcher(&fakeAuth{}, backend)
	reqJSON := fmt.Sprintf(`{"jsonrpc":"2.0","method":"threads.getDiff","params":{"threadID":"%s"},"id":1}`, threadID)
	respRaw := dispatcher.Handle(ctx, conn, []byte(reqJSON))
	if respRaw == nil {
		t.Fatalf("expected non-nil response from dispatcher")
	}

	var rpcResp struct {
		JSONRPC string          `json:"jsonrpc"`
		Result  json.RawMessage `json:"result"`
		Error   *wire.RPCError  `json:"error"`
		ID      int             `json:"id"`
	}
	if err := json.Unmarshal(respRaw, &rpcResp); err != nil {
		t.Fatalf("unmarshal rpc response failed: %v", err)
	}
	if rpcResp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", rpcResp.Error)
	}

	var resultMap map[string]any
	if err := json.Unmarshal(rpcResp.Result, &resultMap); err != nil {
		t.Fatalf("unmarshal result map failed: %v", err)
	}

	// 校验顶级字段名
	topFields := []string{"threadID", "diff", "truncated", "filesChanged", "turns"}
	for _, f := range topFields {
		if _, ok := resultMap[f]; !ok {
			t.Errorf("expected top-level field %q in JSON result, got payload: %s", f, string(rpcResp.Result))
		}
	}

	// 校验 turns 数组内元素字段名
	turnsRaw, ok := resultMap["turns"].([]any)
	if !ok || len(turnsRaw) == 0 {
		t.Fatalf("expected non-empty 'turns' array in JSON result")
	}
	firstTurnObj, ok := turnsRaw[0].(map[string]any)
	if !ok {
		t.Fatalf("expected turn item in 'turns' to be a JSON object")
	}
	turnFields := []string{"turnID", "index", "status", "hasChanges"}
	for _, tf := range turnFields {
		if _, ok := firstTurnObj[tf]; !ok {
			t.Errorf("expected turn item field %q in JSON turn object", tf)
		}
	}

	// statOnly：只回改动统计，不生成 diff 正文，也不逐个轮次起 numstat 子进程。
	stat, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: threadID, StatOnly: true})
	if err != nil {
		t.Fatalf("statOnly getDiff failed: %v", err)
	}
	if stat.Diff != "" {
		t.Fatalf("statOnly 不应返回 diff 正文，实际 %d 字节", len(stat.Diff))
	}
	if len(stat.Turns) != 0 {
		t.Fatalf("statOnly 不应返回轮次摘要，实际 %d 条", len(stat.Turns))
	}
	if len(stat.FilesChanged) == 0 || stat.Additions <= 0 {
		t.Fatalf("statOnly 统计不完整: files=%d additions=%d deletions=%d",
			len(stat.FilesChanged), stat.Additions, stat.Deletions)
	}
}

// TestMemoryBackend_GetDiffOnlySessionTouchedFiles 验证 diff 面板只展示本会话工具实际触碰的文件：
// 同期用户手改的文件（未通过工具事件上报）不出现在会话与单轮 diff 中；
// 轮次结束后用户再修改的文件也因区间改为 start→finish 检查点而被排除。
func TestMemoryBackend_GetDiffOnlySessionTouchedFiles(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("baseline\n"), 0644); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "initial commit")

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "turns.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	ctx := context.Background()
	if err := backend.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	backend.SetGitRunner(git.NewRunner(gitBin, 2))

	var turnIDs []string
	mock := &mockHarness{runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		turnIDs = append(turnIDs, turn.ID)
		sessionPath := filepath.Join(turn.WorkDir, "session.txt")
		if err := os.WriteFile(sessionPath, []byte("session change\n"), 0644); err != nil {
			return err
		}
		// 模拟本会话执行期间用户手改的文件：不经过工具事件，因此不属于本会话的改动。
		if err := os.WriteFile(filepath.Join(turn.WorkDir, "concurrent-user.txt"), []byte("user edit\n"), 0644); err != nil {
			return err
		}
		input, err := json.Marshal(map[string]string{"file_path": sessionPath})
		if err != nil {
			return err
		}
		emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "Write", Input: input})
		emit(harness.Event{Type: harness.EventDone})
		return nil
	}}
	backend.SetHarness(mock, repoDir, harness.ModeAgent)

	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{ID: projID, Name: "diff-filter", Path: repoDir})
	thread, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: projID})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thread.ThreadID, Text: "modify"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitThreadIdle(t, backend, ctx, thread.ThreadID)

	if len(turnIDs) != 1 {
		t.Fatalf("expected 1 turn, got %d", len(turnIDs))
	}

	// 轮次结束后用户继续手改工作区。
	if err := os.WriteFile(filepath.Join(repoDir, "manual-after.txt"), []byte("manual\n"), 0644); err != nil {
		t.Fatalf("write manual-after.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("manual baseline edit\n"), 0644); err != nil {
		t.Fatalf("edit base.txt: %v", err)
	}

	record, err := st.GetTurn(ctx, turnIDs[0])
	if err != nil {
		t.Fatalf("GetTurn: %v", err)
	}
	if len(record.TouchedFiles) != 1 || record.TouchedFiles[0] != "session.txt" {
		t.Fatalf("expected TouchedFiles=[session.txt], got %+v", record.TouchedFiles)
	}

	unexpected := []string{"concurrent-user.txt", "manual-after.txt", "base.txt"}
	assertOnlySessionFile := func(label string, result wire.ThreadsGetDiffResult) {
		t.Helper()
		if !strings.Contains(result.Diff, "session.txt") {
			t.Errorf("%s: expected diff to contain session.txt, got:\n%s", label, result.Diff)
		}
		for _, name := range unexpected {
			if strings.Contains(result.Diff, name) {
				t.Errorf("%s: expected diff NOT to contain %s, got:\n%s", label, name, result.Diff)
			}
			for _, changed := range result.FilesChanged {
				if changed == name {
					t.Errorf("%s: unexpected filesChanged entry %s: %v", label, name, result.FilesChanged)
				}
			}
		}
		if len(result.FilesChanged) != 1 || result.FilesChanged[0] != "session.txt" {
			t.Errorf("%s: expected filesChanged=[session.txt], got %v", label, result.FilesChanged)
		}
	}

	diffAll, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thread.ThreadID})
	if err != nil {
		t.Fatalf("GetDiff all: %v", err)
	}
	assertOnlySessionFile("all turns", diffAll)

	turnID := turnIDs[0]
	diffTurn, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thread.ThreadID, TurnID: &turnID})
	if err != nil {
		t.Fatalf("GetDiff turn: %v", err)
	}
	assertOnlySessionFile("single turn", diffTurn)
}

func TestMemoryBackend_GetDiffStatOnlyRename(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")
	oldFile := filepath.Join(repoDir, "old.txt")
	if err := os.WriteFile(oldFile, []byte("line 1\nline 2\nline 3\n"), 0644); err != nil {
		t.Fatalf("write old.txt: %v", err)
	}
	runGit("add", "old.txt")
	runGit("commit", "-m", "initial commit")

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{
		ID:   projID,
		Name: "test-rename-project",
		Path: repoDir,
	})

	mockH := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			// 删旧建新（内容相同）以触发 git diff -M 重命名识别，同时不修改用户暂存区。
			if err := os.Rename(filepath.Join(turn.WorkDir, "old.txt"), filepath.Join(turn.WorkDir, "new.txt")); err != nil {
				return err
			}
			emit(harness.Event{Type: harness.EventText, Text: "renamed"})
			emit(harness.Event{Type: harness.EventDone})
			return nil
		},
	}
	backend.RegisterHarness(mockH)

	thRes, err := backend.CreateThread(ctx, wire.ThreadCreateParams{
		ProjectID: projID,
		ActionID:  newUUID(),
	})
	if err != nil {
		t.Fatalf("CreateThread failed: %v", err)
	}
	threadID := thRes.ThreadID

	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "rename file",
		ActionID: newUUID(),
	}); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	waitThreadIdle(t, backend, ctx, threadID)

	stat, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: threadID, StatOnly: true})
	if err != nil {
		t.Fatalf("statOnly GetDiff failed: %v", err)
	}
	if stat.FailureReason != nil {
		t.Fatalf("expected nil failureReason, got %q", *stat.FailureReason)
	}
	if len(stat.FilesChanged) != 1 || stat.FilesChanged[0] != "new.txt" {
		t.Fatalf("expected statOnly filesChanged=[new.txt], got %v", stat.FilesChanged)
	}

	diffAll, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: threadID})
	if err != nil {
		t.Fatalf("GetDiff failed: %v", err)
	}
	if diffAll.FailureReason != nil {
		t.Fatalf("expected nil failureReason, got %q", *diffAll.FailureReason)
	}
	if len(diffAll.FilesChanged) != 2 || diffAll.FilesChanged[0] != "new.txt" || diffAll.FilesChanged[1] != "old.txt" {
		t.Fatalf("expected non-statOnly filesChanged=[new.txt old.txt], got %v", diffAll.FilesChanged)
	}
}

func TestMemoryBackend_GetDiffStatOnlyNumStatError(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("baseline\n"), 0644); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "initial commit")

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "turns.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	ctx := context.Background()
	if err := backend.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	backend.SetGitRunner(git.NewRunner(gitBin, 2))

	var turnIDs []string
	mock := &mockHarness{runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		turnIDs = append(turnIDs, turn.ID)
		if err := os.WriteFile(filepath.Join(turn.WorkDir, "file1.txt"), []byte("hello\n"), 0644); err != nil {
			return err
		}
		emit(harness.Event{Type: harness.EventDone})
		return nil
	}}
	backend.SetHarness(mock, repoDir, harness.ModeAgent)

	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{ID: projID, Name: "numstat-err", Path: repoDir})
	thread, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: projID})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thread.ThreadID, Text: "edit"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitThreadIdle(t, backend, ctx, thread.ThreadID)

	if len(turnIDs) != 1 {
		t.Fatalf("expected 1 turn, got %d", len(turnIDs))
	}
	rec, err := st.GetTurn(ctx, turnIDs[0])
	if err != nil {
		t.Fatalf("GetTurn: %v", err)
	}
	// 将持久化的 BaseCheckpoint 改为不存在的对象哈希，使 ListRefs 仍成功但 NumStat 失败。
	rec.BaseCheckpoint = "0000000000000000000000000000000000000000"
	if err := st.UpdateTurn(ctx, rec); err != nil {
		t.Fatalf("UpdateTurn: %v", err)
	}

	res, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thread.ThreadID, StatOnly: true})
	if err != nil {
		t.Fatalf("GetDiff statOnly returned error instead of neutralResult: %v", err)
	}
	if res.FailureReason == nil || !strings.HasPrefix(*res.FailureReason, "git numstat failed: ") {
		t.Fatalf("expected FailureReason with prefix %q, got %v", "git numstat failed: ", res.FailureReason)
	}
}

// TestMemoryBackend_GetDiffFallsBackToTurnNumStat 验证 TouchedFiles 缺失时按该轮检查点的 numstat 补文件集合：
// 轮次之外的并发改动（包括轮次之间用户手改的文件）不得计入会话统计。
func TestMemoryBackend_GetDiffFallsBackToTurnNumStat(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("baseline\n"), 0644); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "initial commit")

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "turns.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	ctx := context.Background()
	if err := backend.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	backend.SetGitRunner(git.NewRunner(gitBin, 2))

	var turnIDs []string
	mock := &mockHarness{runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		turnIDs = append(turnIDs, turn.ID)
		sessionPath := filepath.Join(turn.WorkDir, fmt.Sprintf("session-%d.txt", len(turnIDs)))
		if err := os.WriteFile(sessionPath, []byte("session change\n"), 0644); err != nil {
			return err
		}
		input, err := json.Marshal(map[string]string{"file_path": sessionPath})
		if err != nil {
			return err
		}
		emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "Write", Input: input})
		emit(harness.Event{Type: harness.EventDone})
		return nil
	}}
	backend.SetHarness(mock, repoDir, harness.ModeAgent)

	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{ID: projID, Name: "numstat-fallback", Path: repoDir})
	thread, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: projID})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thread.ThreadID, Text: "edit"}); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		waitThreadIdle(t, backend, ctx, thread.ThreadID)
		if i == 0 {
			// 第一轮结束后、第二轮开始前用户手改的文件，不属于任何轮次。
			if err := os.WriteFile(filepath.Join(repoDir, "between-turns.txt"), []byte("manual\n"), 0644); err != nil {
				t.Fatalf("write between-turns.txt: %v", err)
			}
		}
	}

	// 模拟历史会话：两轮的 TouchedFiles 都没有落库。
	for _, id := range turnIDs {
		rec, err := st.GetTurn(ctx, id)
		if err != nil {
			t.Fatalf("GetTurn: %v", err)
		}
		rec.TouchedFiles = nil
		if err := st.UpdateTurn(ctx, rec); err != nil {
			t.Fatalf("UpdateTurn: %v", err)
		}
	}

	res, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thread.ThreadID, StatOnly: true})
	if err != nil {
		t.Fatalf("GetDiff statOnly: %v", err)
	}
	if res.FailureReason != nil {
		t.Fatalf("unexpected failure reason: %s", *res.FailureReason)
	}
	want := []string{"session-1.txt", "session-2.txt"}
	if strings.Join(res.FilesChanged, "|") != strings.Join(want, "|") {
		t.Fatalf("expected filesChanged=%v, got %v", want, res.FilesChanged)
	}
}

// TestMemoryBackend_GetDiffZeroChangeTurnKeepsPathFilter 验证没有改文件的轮次不被当成「无从得知」：
// 它只是空集合，不能让整个会话的统计退回全库 diff、吞入会话外的改动。
func TestMemoryBackend_GetDiffZeroChangeTurnKeepsPathFilter(t *testing.T) {
	backend, st, runner, repoDir := newRevertTestEnv(t)
	ctx := context.Background()

	res, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	thID := res.ThreadID

	const idleTurn = "idle-turn"
	const editTurn = "edit-turn"

	// 第 1 轮：什么都没改。
	start1 := checkpoint(t, runner, repoDir, thID, idleTurn, "start")
	end1 := checkpoint(t, runner, repoDir, thID, idleTurn, "end")

	// 第 2 轮：写 session.txt。
	start2 := checkpoint(t, runner, repoDir, thID, editTurn, "start")
	writeRepoFile(t, repoDir, "session.txt", "session change\n")
	end2 := checkpoint(t, runner, repoDir, thID, editTurn, "end")

	now := time.Now().UTC()
	for i, turn := range []struct{ id, base, finish string }{
		{idleTurn, start1, end1},
		{editTurn, start2, end2},
	} {
		if err := st.CreateTurn(ctx, store.Turn{
			ID: turn.id, ThreadID: thID, TurnIndex: i, Status: "completed", StartedAt: now,
			BaseCheckpoint: turn.base, FinishCheckpoint: turn.finish, UserPrompt: "u",
		}); err != nil {
			t.Fatalf("CreateTurn %s: %v", turn.id, err)
		}
	}

	// 用户自己的改动，不属于本会话。
	writeRepoFile(t, repoDir, "manual.txt", "manual\n")

	got, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thID, StatOnly: true})
	if err != nil {
		t.Fatalf("GetDiff statOnly: %v", err)
	}
	if got.FailureReason != nil {
		t.Fatalf("unexpected failure reason: %s", *got.FailureReason)
	}
	if len(got.FilesChanged) != 1 || got.FilesChanged[0] != "session.txt" {
		t.Fatalf("expected filesChanged=[session.txt], got %v", got.FilesChanged)
	}
}

// TestMemoryBackend_GetDiffReusesTurnPaths 验证非 StatOnly 的 GetDiff 在逐轮 TouchedFiles 缺失时，
// 同一轮次仅触发一次 git numstat 回退并在轮次摘要与会话区间汇总之间复用结果，不重复起子进程。
func TestMemoryBackend_GetDiffReusesTurnPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 下不支持 sh 包装脚本统计 git numstat 调用次数，跳过测试")
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}

	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v: %s", strings.Join(args, " "), err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init")
	runGit("config", "user.name", "test-user")
	runGit("config", "user.email", "test@localhost")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("baseline\n"), 0644); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGit("add", "base.txt")
	runGit("commit", "-m", "initial commit")

	numstatLog := filepath.Join(t.TempDir(), "numstat.log")
	wrapper := filepath.Join(t.TempDir(), "git")
	esc := func(s string) string {
		return strings.ReplaceAll(s, "'", "'\\''")
	}
	script := "#!/bin/sh\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = \"--numstat\" ]; then\n" +
		"    printf '1\\n' >> '" + esc(numstatLog) + "'\n" +
		"    break\n" +
		"  fi\n" +
		"done\n" +
		"exec '" + esc(gitBin) + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatalf("write git wrapper: %v", err)
	}

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "turns.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	ctx := context.Background()
	if err := backend.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	// git.Runner 直接执行 r.Bin 且内部会覆盖 cmd.Env 为 loginenv.Environ()，通过既有 SetGitRunner 注入包装脚本。
	backend.SetGitRunner(git.NewRunner(wrapper, 2))

	var (
		turnCount int
		turnIDs   []string
	)
	mock := &mockHarness{runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
		turnCount++
		turnIDs = append(turnIDs, turn.ID)
		switch turnCount {
		case 1:
			p := filepath.Join(turn.WorkDir, "session-1.txt")
			if err := os.WriteFile(p, []byte("a1\na2\n"), 0644); err != nil {
				return err
			}
			input, err := json.Marshal(map[string]string{"file_path": p})
			if err != nil {
				return err
			}
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "Write", Input: input})
		case 2:
			// 零改动轮次，仅结束轮次。
		case 3:
			p := filepath.Join(turn.WorkDir, "session-3.txt")
			if err := os.WriteFile(p, []byte("b1\n"), 0644); err != nil {
				return err
			}
			input, err := json.Marshal(map[string]string{"file_path": p})
			if err != nil {
				return err
			}
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-3", ToolName: "Write", Input: input})
		}
		emit(harness.Event{Type: harness.EventDone})
		return nil
	}}
	backend.SetHarness(mock, repoDir, harness.ModeAgent)

	projID := newUUID()
	backend.AddProject(wire.ProjectSummary{ID: projID, Name: "reuse-turn-paths", Path: repoDir})
	thread, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: projID})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thread.ThreadID, Text: "step"}); err != nil {
			t.Fatalf("SendMessage turn %d: %v", i+1, err)
		}
		waitThreadIdle(t, backend, ctx, thread.ThreadID)
	}
	if len(turnIDs) != 3 {
		t.Fatalf("expected 3 turns, got %d", len(turnIDs))
	}

	// 清掉所有轮次的 TouchedFiles，强制 GetDiff 走 turnPaths 的 numstat 回退路径。
	for _, id := range turnIDs {
		rec, err := st.GetTurn(ctx, id)
		if err != nil {
			t.Fatalf("GetTurn %s: %v", id, err)
		}
		rec.TouchedFiles = nil
		if err := st.UpdateTurn(ctx, rec); err != nil {
			t.Fatalf("UpdateTurn %s: %v", id, err)
		}
	}

	// 只统计本次 GetDiff 调用期间触发的 git --numstat 次数。
	if err := os.WriteFile(numstatLog, nil, 0o644); err != nil {
		t.Fatalf("reset numstat log: %v", err)
	}

	res, err := backend.GetDiff(ctx, wire.ThreadsGetDiffParams{ThreadID: thread.ThreadID, StatOnly: false})
	if err != nil {
		t.Fatalf("GetDiff: %v", err)
	}
	if res.FailureReason != nil {
		t.Fatalf("unexpected failure reason: %s", *res.FailureReason)
	}

	logBytes, err := os.ReadFile(numstatLog)
	if err != nil {
		t.Fatalf("read numstat log: %v", err)
	}
	var numstatCalls int
	for _, line := range strings.Split(strings.TrimSpace(string(logBytes)), "\n") {
		if line != "" {
			numstatCalls++
		}
	}
	// 上限推导：轮次摘要循环对每轮调用 turnPaths 触发 1 次 numstat（hasChanges 直接复用其结果，不再二次调用），
	// 会话区间汇总循环再调 turnPaths 命中局部缓存（0 次），最后会话整体汇总再调 1 次 NumStat；
	// 因此总次数上限为 轮数 + 1（3 轮即 4 次；改动前每轮 3 次，共 3*3+1=10 次）。
	maxCalls := len(turnIDs) + 1
	if numstatCalls == 0 || numstatCalls > maxCalls {
		t.Fatalf("expected numstat calls in [1, %d], got %d", maxCalls, numstatCalls)
	}

	wantFiles := []string{"session-1.txt", "session-3.txt"}
	if strings.Join(res.FilesChanged, "|") != strings.Join(wantFiles, "|") {
		t.Fatalf("expected filesChanged=%v, got %v", wantFiles, res.FilesChanged)
	}
	if res.Additions != 3 || res.Deletions != 0 {
		t.Fatalf("expected additions=3 deletions=0, got additions=%d deletions=%d", res.Additions, res.Deletions)
	}
	if res.Diff == "" {
		t.Fatalf("expected non-empty diff for StatOnly=false")
	}

	wantHasChanges := map[string]bool{
		turnIDs[0]: true,
		turnIDs[1]: false,
		turnIDs[2]: true,
	}
	if len(res.Turns) != len(turnIDs) {
		t.Fatalf("expected %d turns in result, got %d", len(turnIDs), len(res.Turns))
	}
	for _, tr := range res.Turns {
		want, ok := wantHasChanges[tr.TurnID]
		if !ok {
			t.Fatalf("unexpected turnID %s in result", tr.TurnID)
		}
		if tr.HasChanges != want {
			t.Fatalf("turn %s HasChanges=%v, want %v", tr.TurnID, tr.HasChanges, want)
		}
		delete(wantHasChanges, tr.TurnID)
	}
	if len(wantHasChanges) != 0 {
		t.Fatalf("missing turns in result: %v", wantHasChanges)
	}
}

// TestMemoryBackend_TurnRecordsCommandChangedFiles 验证同一轮既用写文件工具又用命令改文件时，
// 命令期间的改动（含移动与删除）计入本轮；命令之外的手改、后台命令期间的手改、其他会话上报的改动不计入。
func TestMemoryBackend_TurnRecordsCommandChangedFiles(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件在 PATH 中未找到，跳过测试")
	}
	root := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name+"\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	write("gone.txt")
	write("old.txt")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "old.txt"), past, past); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"}, {"add", "."},
		{"-c", "user.name=test-user", "-c", "user.email=test@localhost", "commit", "-m", "initial commit"},
	} {
		if out, err := exec.Command(gitBin, append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	// 手改与命令之间留出间隔，大于命令起点的容差。
	gap := func() { time.Sleep(2 * commandSpanSlack) }
	var b *MemoryBackend
	var peerID string
	b = runtimeBackend(t, &customRunHarness{runFn: func(_ context.Context, _ harness.Turn, emit func(harness.Event)) error {
		write("edited.txt")
		emit(harness.Event{Type: harness.EventToolStart, ToolID: "edit", ToolName: "Write", Input: json.RawMessage(`{"file_path":"edited.txt"}`)})
		emit(harness.Event{Type: harness.EventToolEnd, ToolID: "edit", ToolName: "Write"})
		write("user-before.txt")
		gap()

		emit(harness.Event{Type: harness.EventToolStart, ToolID: "cmd", ToolName: "bash", Input: json.RawMessage(`{"command":"make"}`)})
		write("generated.txt")
		if err := os.Rename(filepath.Join(root, "old.txt"), filepath.Join(root, "moved.txt")); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
			return err
		}
		write("other-session.txt")
		b.mu.Lock()
		b.threads[peerID].touchedPaths = []string{"other-session.txt"}
		b.threads[peerID].lastFileChangeAt = time.Now()
		b.mu.Unlock()
		emit(harness.Event{Type: harness.EventToolEnd, ToolID: "cmd", ToolName: "bash"})

		gap()
		emit(harness.Event{Type: harness.EventToolStart, ToolID: "bg", ToolName: "Bash", Input: json.RawMessage(`{"command":"npm run dev"}`)})
		emit(harness.Event{Type: harness.EventBackgroundTaskStart, ToolID: "bg", TaskID: "task"})
		emit(harness.Event{Type: harness.EventToolEnd, ToolID: "bg", ToolName: "Bash"})
		gap()
		write("user-after.txt")
		return nil
	}})
	s, err := store.OpenTestPath(filepath.Join(t.TempDir(), "turns.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	if err := b.AttachStore(ctx, s); err != nil {
		t.Fatal(err)
	}
	b.SetGitRunner(git.NewRunner(gitBin, 2))
	project := newUUID()
	b.AddProject(wire.ProjectSummary{ID: project, Name: "command-files", Path: root})
	peer, err := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	peerID = peer.ThreadID
	thread, err := b.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := b.SendMessage(ctx, wire.SendMessageParams{ThreadID: thread.ThreadID, Text: "modify"})
	if err != nil {
		t.Fatal(err)
	}
	waitThreadIdle(t, b, ctx, thread.ThreadID)
	record, err := s.GetTurn(ctx, *sent.TurnID)
	if err != nil {
		t.Fatal(err)
	}
	want := "edited.txt generated.txt gone.txt moved.txt old.txt"
	if got := strings.Join(record.TouchedFiles, " "); got != want {
		t.Fatalf("TouchedFiles = %q, want %q", got, want)
	}
}
