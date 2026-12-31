package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcode/internal/remote/wire"
)

func TestFilterAndRankMentionThreads(t *testing.T) {
	now := time.Now()
	sources := []MentionThreadSource{
		{ID: "cur", ProjectID: "p1", ProjectName: "mcode", Title: "当前会话", UpdatedAt: now},
		{ID: "prov", ProjectID: "p1", ProjectName: "mcode", Title: "空白临时", UpdatedAt: now, IsProvisional: true},
		{ID: "helper", ProjectID: "p1", ProjectName: "mcode", Title: "子代理", UpdatedAt: now, IsHelper: true},
		{ID: "child", ProjectID: "p1", ProjectName: "mcode", Title: "带父会话", UpdatedAt: now, ParentThreadID: "cur"},
		{ID: "arch", ProjectID: "p1", ProjectName: "mcode", Title: "已归档", UpdatedAt: now, IsArchived: true},
		{ID: "steward", ProjectID: "p1", ProjectName: "mcode", Title: "总管", UpdatedAt: now, IsSteward: true},
		{ID: "p1-login", ProjectID: "p1", ProjectName: "mcode", Title: "登录优化", UpdatedAt: now.Add(-10 * time.Minute)},
		{ID: "p2-exact", ProjectID: "p2", ProjectName: "magpie", Title: "登录", UpdatedAt: now.Add(-5 * time.Minute)},
		{ID: "p2-other", ProjectID: "p2", ProjectName: "magpie", Title: "登录鉴权修复", UpdatedAt: now.Add(-2 * time.Minute)},
		{ID: "p3-old", ProjectID: "p3", ProjectName: "notes", Title: "同步文档", UpdatedAt: now.Add(-time.Hour)},
	}

	// 空查询只列当前项目，且过滤临时/子代理/归档/总管/当前会话
	empty := FilterAndRankMentionThreads(sources, "p1", "cur", "", "", 10)
	if len(empty) != 1 || empty[0].ID != "p1-login" {
		t.Fatalf("empty query = %+v, want only p1-login", empty)
	}

	// 关键词跨项目搜索：精确命中优先，随后当前项目前缀命中优先于其他项目前缀命中
	cross := FilterAndRankMentionThreads(sources, "p1", "cur", "", "登录", 10)
	wantCross := []string{"p2-exact", "p1-login", "p2-other"}
	if len(cross) != len(wantCross) {
		t.Fatalf("cross query = %+v, want %v", cross, wantCross)
	}
	for i, w := range wantCross {
		if cross[i].ID != w {
			t.Fatalf("cross[%d] = %q, want %q (full=%+v)", i, cross[i].ID, w, cross)
		}
	}

	// 支持搜项目名
	byProj := FilterAndRankMentionThreads(sources, "p1", "cur", "", "notes", 10)
	if len(byProj) != 1 || byProj[0].ID != "p3-old" {
		t.Fatalf("project search = %+v, want p3-old", byProj)
	}

	// 支持 项目名/关键词 语法
	scoped := FilterAndRankMentionThreads(sources, "p1", "cur", "", "magpie/鉴权", 10)
	if len(scoped) != 1 || scoped[0].ID != "p2-other" {
		t.Fatalf("project/keyword search = %+v, want p2-other", scoped)
	}

	// 支持 项目名/ 列该项目全部有效会话
	projOnly := FilterAndRankMentionThreads(sources, "p1", "cur", "", "magpie/", 10)
	if len(projOnly) != 2 || projOnly[0].ID != "p2-other" || projOnly[1].ID != "p2-exact" {
		t.Fatalf("project/ search = %+v, want [p2-other p2-exact]", projOnly)
	}

	// 其他项目按最近活跃度分组排序
	groups := GroupOtherMentionProjects(sources, "p1", "cur", 7)
	if len(groups) != 2 || groups[0].ProjectID != "p2" || groups[0].ThreadCount != 2 || groups[1].ProjectID != "p3" {
		t.Fatalf("groups = %+v, want [p2(2) p3(1)]", groups)
	}
}

func TestDispatcherFilesProjectScopeAndMentionSearch(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir1, "alpha.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir1, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir1, "sub", "beta.go"), []byte("package sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	b := NewMemoryBackend(nil)
	p1 := newUUID()
	p2 := newUUID()
	b.AddProject(wire.ProjectSummary{ID: p1, Name: "mcode", Path: dir1})
	b.AddProject(wire.ProjectSummary{ID: p2, Name: "magpie", Path: dir2})

	now := time.Now().UTC()
	t1 := newUUID()
	t2 := newUUID()
	tProv := newUUID()
	tHelper := newUUID()
	b.AddThread(wire.ThreadSummary{ID: t1, ProjectID: p1, Title: "当前草稿", UpdatedAt: now.Format(time.RFC3339Nano)}, nil)
	b.AddThread(wire.ThreadSummary{ID: t2, ProjectID: p2, Title: "登录排查", UpdatedAt: now.Add(-time.Minute).Format(time.RFC3339Nano)}, nil)
	b.AddThread(wire.ThreadSummary{ID: tProv, ProjectID: p2, Title: "登录临时", IsProvisional: true, UpdatedAt: now.Format(time.RFC3339Nano)}, nil)
	b.AddThread(wire.ThreadSummary{ID: tHelper, ProjectID: p2, Title: "登录子代理", IsHelper: true, UpdatedAt: now.Format(time.RFC3339Nano)}, nil)

	d := NewDispatcher(nil, b)
	ctx := context.Background()

	// 草稿页无 threadID，按 projectID 调 files.list 与 files.search
	okReply := func(v any) *wire.Response { return &wire.Response{Result: v} }
	errReply := func(code int, msg string) *wire.Response {
		return &wire.Response{Error: &wire.RPCError{Code: code, Message: msg}}
	}
	backendErrReply := func(err error) *wire.Response {
		return &wire.Response{Error: &wire.RPCError{Code: wire.InternalError, Message: err.Error()}}
	}

	listReq, _ := json.Marshal(wire.RemoteFilesListParams{ProjectID: p1})
	listResp := d.handleFilesList(ctx, listReq, okReply, errReply, backendErrReply)
	if listResp.Error != nil {
		t.Fatalf("files.list by projectID failed: %+v", listResp.Error)
	}
	listRes := listResp.Result.(wire.RemoteFilesListResult)
	if len(listRes.Entries) != 2 {
		t.Fatalf("expected 2 entries in dir1, got %+v", listRes.Entries)
	}

	searchReq, _ := json.Marshal(wire.RemoteFilesSearchParams{ProjectID: p1, Query: "beta"})
	searchResp := d.handleFilesSearch(ctx, searchReq, okReply, errReply, backendErrReply)
	if searchResp.Error != nil {
		t.Fatalf("files.search by projectID failed: %+v", searchResp.Error)
	}
	searchRes := searchResp.Result.(wire.RemoteFilesSearchResult)
	if len(searchRes.Entries) != 1 || searchRes.Entries[0].Path != "sub/beta.go" {
		t.Fatalf("expected sub/beta.go, got %+v", searchRes.Entries)
	}

	// threads.mentions.search 支持跨项目与 项目名/关键词 语法，且过滤临时和子代理会话
	mReq, _ := json.Marshal(wire.RemoteThreadsMentionSearchParams{
		Query:           "magpie/登录",
		ProjectID:       p1,
		ExcludeThreadID: t1,
		Limit:           10,
	})
	mResp := d.handleThreadsMentionsSearch(ctx, mReq, okReply, errReply, backendErrReply)
	if mResp.Error != nil {
		t.Fatalf("threads.mentions.search failed: %+v", mResp.Error)
	}
	mRes := mResp.Result.(wire.RemoteThreadsMentionSearchResult)
	if len(mRes.Threads) != 1 || mRes.Threads[0].ID != t2 || mRes.Threads[0].ProjectName != "magpie" || mRes.Threads[0].IsCurrentProject {
		t.Fatalf("unexpected mention search result: %+v", mRes.Threads)
	}
}

func TestBuildMentionContextIncludesCrossProjectName(t *testing.T) {
	ctxText := buildMentionContext([]mentionedThread{
		{
			ID:           "th-cross",
			Title:        "登录排查",
			ProjectName:  "magpie",
			CrossProject: true,
			Messages: []wire.ThreadMessage{
				{Role: "user", Text: "排查登录超时"},
				{Role: "assistant", Text: "根因是重试逻辑"},
			},
		},
	})
	for _, want := range []string{
		`across your projects: "登录排查 (magpie)"`,
		`<referenced_chat id="th-cross" project="magpie" title="登录排查">`,
	} {
		if !strings.Contains(ctxText, want) {
			t.Fatalf("mention context missing %q:\n%s", want, ctxText)
		}
	}
}
