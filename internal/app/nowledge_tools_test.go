package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mcode/internal/nmem"
	"mcode/internal/store"
	"mcode/internal/swarm"
)

func TestNowledgeFetchThreadPrefersLocalStore(t *testing.T) {
	ctx := context.Background()
	projectPath := t.TempDir()
	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertProject(ctx, store.Project{ID: "p1", Name: "P", Path: projectPath}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateThread(ctx, store.Thread{ID: "local-1", ProjectID: "p1", Title: "Local title"}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []store.Message{
		{ID: "m1", ThreadID: "local-1", Role: "user", Kind: "text", Text: "user message"},
		{ID: "m2", ThreadID: "local-1", Role: "user", Kind: "text", Text: swarm.NoticePrefix + "orchestration notice"},
		{ID: "m3", ThreadID: "local-1", Role: "assistant", Kind: "text", Text: "assistant message"},
	} {
		if _, err := st.AppendMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{"thread":{"thread_id":"remote-1","title":"Remote title","message_count":1},"total_messages":1,"messages":[{"role":"assistant","content":"remote message"}]}`)
	}))
	defer srv.Close()
	n := &nowledgeTools{client: nmem.New(srv.URL, "test"), store: st}
	for _, id := range []string{"local-1", "mcode-local-1"} {
		page, err := n.fetchThread(ctx, projectPath, id, 0, 0)
		if err != nil || page.ThreadID != id || page.Title != "Local title" || page.Total != 2 || len(page.Messages) != 2 {
			t.Fatalf("本地会话 %q: page=%+v err=%v", id, page, err)
		}
		if page.Messages[0].Content != "user message" || page.Messages[1].Content != "assistant message" {
			t.Fatalf("本地过滤结果 = %+v", page.Messages)
		}
		page, err = n.fetchThread(ctx, projectPath, id, 1, 1)
		if err != nil || page.Total != 2 || len(page.Messages) != 1 || page.Messages[0].Content != "assistant message" {
			t.Fatalf("本地分页结果 = %+v, %v", page, err)
		}
	}
	if requests != 0 {
		t.Fatalf("本地读取触发远端请求 %d 次", requests)
	}
	page, err := n.fetchThread(ctx, projectPath, "missing", 0, 0)
	if err != nil || page.Title != "Remote title" || len(page.Messages) != 1 || page.Messages[0].Content != "remote message" || requests != 1 {
		t.Fatalf("远端回退结果 = %+v, requests=%d, err=%v", page, requests, err)
	}
}

func TestNowledgeFetchThreadLocalAcrossWorktree(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git 可执行文件未找到，跳过测试")
	}

	ctx := context.Background()
	mainDir := t.TempDir()
	mainDir, err = filepath.EvalSymlinks(mainDir)
	if err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, out)
		}
	}
	runGit(mainDir, "init")
	runGit(mainDir, "config", "user.name", "test-user")
	runGit(mainDir, "config", "user.email", "test@localhost")
	if err := os.WriteFile(filepath.Join(mainDir, "seed.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(mainDir, "add", "seed.txt")
	runGit(mainDir, "commit", "-m", "initial commit")
	worktreePath := filepath.Join(t.TempDir(), "wt")
	runGit(mainDir, "worktree", "add", worktreePath)

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertProject(ctx, store.Project{ID: "p1", Name: "P", Path: mainDir}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateThread(ctx, store.Thread{ID: "local-1", ProjectID: "p1", Title: "Local title"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(ctx, store.Message{ID: "m1", ThreadID: "local-1", Role: "assistant", Kind: "text", Text: "local message"}); err != nil {
		t.Fatal(err)
	}

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{"thread":{"thread_id":"remote-1","title":"Remote title","message_count":1},"total_messages":1,"messages":[{"role":"assistant","content":"remote message"}]}`)
	}))
	defer srv.Close()
	n := &nowledgeTools{client: nmem.New(srv.URL, "test"), store: st}
	page, err := n.fetchThread(ctx, worktreePath, "local-1", 0, 0)
	if err != nil || page.Title != "Local title" || page.Total != 1 || len(page.Messages) != 1 || page.Messages[0].Content != "local message" {
		t.Fatalf("worktree 本地读取: page=%+v err=%v", page, err)
	}
	if requests != 0 {
		t.Fatalf("worktree 本地读取触发远端请求 %d 次", requests)
	}
}

// 全局范围的提议写入全局空间；改写提议走 PATCH 原记忆，记下原记忆 ID。
func TestCommitMemoryProposalRoutesByScopeAndTarget(t *testing.T) {
	var gotAddSpace, gotPatchPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotAddSpace, _ = body["space_id"].(string)
			_, _ = io.WriteString(w, `{"memory":{"id":"new-1","space_id":"global"}}`)
		case http.MethodPatch:
			gotPatchPath = r.URL.Path
			_, _ = io.WriteString(w, `{"id":"old-1","space_id":"mcode"}`)
		}
	}))
	defer srv.Close()
	cl := nmem.New(srv.URL, "nmem_test")

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	p, err := st.CreateMemoryProposal(ctx, store.MemoryProposal{Title: "t", Content: "c", Scope: store.MemoryProposalScopeGlobal})
	if err != nil {
		t.Fatal(err)
	}
	saved, space, err := commitMemoryProposal(ctx, st, cl, proposalSpace(p, "mcode"), p)
	if err != nil || gotAddSpace != nmem.GlobalSpace || space != "global" || saved.RemoteMemoryID != "new-1" || saved.Status != store.MemoryProposalStatusAccepted {
		t.Fatalf("全局提议: space=%q add=%q saved=%+v err=%v", space, gotAddSpace, saved, err)
	}

	p, err = st.CreateMemoryProposal(ctx, store.MemoryProposal{Title: "t", Content: "c", TargetMemoryID: "old-1"})
	if err != nil {
		t.Fatal(err)
	}
	saved, space, err = commitMemoryProposal(ctx, st, cl, proposalSpace(p, "mcode"), p)
	if err != nil || gotPatchPath != "/memories/old-1" || space != "mcode" || saved.RemoteMemoryID != "old-1" {
		t.Fatalf("改写提议: patch=%q space=%q saved=%+v err=%v", gotPatchPath, space, saved, err)
	}
	reloaded, err := st.GetMemoryProposal(ctx, p.ID)
	if err != nil || reloaded.Status != store.MemoryProposalStatusAccepted || reloaded.TargetMemoryID != "old-1" || reloaded.Scope != store.MemoryProposalScopeProject {
		t.Fatalf("落库结果 = %+v, %v", reloaded, err)
	}
}
