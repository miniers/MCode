package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mcode/internal/store"
)

func TestSessionGet(t *testing.T) {
	t.Parallel()
	srv, st, _ := setupTestMCP(t)
	registerThread(t, st, "caller", "proj-test-1")
	ctx := context.Background()
	if err := st.UpsertProject(ctx, store.Project{ID: "other", Name: "Other", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateThread(ctx, store.Thread{ID: "target", ProjectID: "other", Title: "Target", Provider: "test", Model: "model"}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("长", 4001)
	input := strings.Repeat("入", 4001)
	name, status := "shell", "completed"
	for _, msg := range []store.Message{
		{ID: "m1", ThreadID: "target", Role: "user", Text: "first"},
		{ID: "m2", ThreadID: "target", Role: "assistant", Text: long},
		{ID: "m3", ThreadID: "target", Role: "tool", Text: "last", ToolName: &name, ToolStatus: &status, ToolInput: &input},
	} {
		if _, err := st.AppendMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args map[string]any
		code string
	}{
		{map[string]any{}, CodeInvalidArguments},
		{map[string]any{"session_id": "  "}, CodeInvalidArguments},
		{map[string]any{"session_id": "missing"}, CodeNotFound},
	} {
		text, isError := callThreadTool(t, srv, "caller", "session_get", tc.args)
		if !isError || !strings.Contains(text, tc.code) {
			t.Fatalf("期望 %s，实际 %s", tc.code, text)
		}
	}
	read := func(args map[string]any) map[string]any {
		t.Helper()
		text, isError := callThreadTool(t, srv, "caller", "session_get", args)
		if isError {
			t.Fatalf("读取失败: %s", text)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	page := read(map[string]any{"session_id": " target ", "limit": 2})
	session := page["session"].(map[string]any)
	if session["id"] != "target" || session["title"] != "Target" || session["project_name"] != "Other" || session["project_path"] == "" || session["model"] != "model" {
		t.Fatalf("元数据错误: %v", session)
	}
	messages := page["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["seq"] != float64(2) || messages[1].(map[string]any)["seq"] != float64(3) || page["has_more"] != true || page["next_before_seq"] != float64(2) {
		t.Fatalf("分页错误: %v", page)
	}
	if messages[0].(map[string]any)["text"] != strings.Repeat("长", 4000)+"…(truncated)" {
		t.Fatal("正文截断错误")
	}
	tool := messages[1].(map[string]any)
	if tool["tool_name"] != name || tool["tool_status"] != status || tool["tool_input"] != strings.Repeat("入", 4000)+"…(truncated)" {
		t.Fatal("工具消息错误")
	}
	older := read(map[string]any{"session_id": "target", "before_seq": page["next_before_seq"], "limit": 2})
	oldMessages := older["messages"].([]any)
	if len(oldMessages) != 1 || oldMessages[0].(map[string]any)["text"] != "first" || older["has_more"] != false {
		t.Fatalf("上一页错误: %v", older)
	}
}

func TestSessionGetRelatedSessions(t *testing.T) {
	t.Parallel()
	srv, st, _ := setupTestMCP(t)
	ctx := context.Background()
	if err := st.UpsertProject(ctx, store.Project{ID: "other", Name: "Other", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	base := time.Now()
	// root 派生 a、b；c 派生自已删除的 gone，d 也派生自 gone；moved 已在其他项目；bee 是子代理。
	for i, th := range []store.Thread{
		{ID: "root"},
		{ID: "a", ForkedFromThreadID: "root"},
		{ID: "b", ForkedFromThreadID: "a", Archived: true},
		{ID: "c", ForkedFromThreadID: "gone"},
		{ID: "d", ForkedFromThreadID: "gone"},
		{ID: "moved", ForkedFromThreadID: "root", ProjectID: "other"},
		{ID: "after", ForkedFromThreadID: "moved"},
		{ID: "bee", ForkedFromThreadID: "root", IsHelper: true},
		{ID: "alone"},
	} {
		if th.ProjectID == "" {
			th.ProjectID = "proj-test-1"
		}
		th.Title, th.Provider, th.CreatedAt = "T-"+th.ID, "test", base.Add(time.Duration(i)*time.Second)
		if err := st.CreateThread(ctx, th); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{
		"a":     "root,b,after",
		"after": "root,a,b",
		"c":     "d",
		"alone": "",
	} {
		text, isError := callThreadTool(t, srv, "root", "session_get", map[string]any{"session_id": id})
		if isError {
			t.Fatalf("读取失败: %s", text)
		}
		var got struct {
			Session struct {
				Related []store.ForkRelative `json:"related_sessions"`
			} `json:"session"`
		}
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range got.Session.Related {
			ids = append(ids, r.ID)
			if r.Title != "T-"+r.ID || r.Archived != (r.ID == "b") {
				t.Fatalf("相关会话字段错误: %+v", r)
			}
		}
		if strings.Join(ids, ",") != want {
			t.Fatalf("%s 的派生链 = %v, want %s", id, ids, want)
		}
	}
}

func TestSessionMove(t *testing.T) {
	t.Parallel()
	var gotPath string
	var gotIDs []string
	srv, st, _ := setupTestMCPWithOptions(t, func(o *Options) {
		o.MoveSessions = func(_ context.Context, path string, ids []string) (SessionMoveResult, error) {
			gotPath, gotIDs = path, ids
			return SessionMoveResult{ProjectID: "p", ProjectName: "P", Moved: ids[:1], Pending: ids[1:]}, nil
		}
	})
	registerThread(t, st, "caller", "proj-test-1")
	registerThread(t, st, "s1", "proj-test-1")
	dir := t.TempDir()
	for _, tc := range []struct {
		args map[string]any
		code string
	}{
		{map[string]any{"project_path": "relative", "session_ids": []string{"s1"}}, CodeInvalidArguments},
		{map[string]any{"project_path": dir, "session_ids": []string{" "}}, CodeInvalidArguments},
		{map[string]any{"project_path": dir, "session_ids": []string{"s1", "missing"}}, CodeNotFound},
	} {
		text, isError := callThreadTool(t, srv, "caller", "session_move", tc.args)
		if !isError || !strings.Contains(text, tc.code) || gotPath != "" {
			t.Fatalf("期望 %s 且不执行移动，实际 %s（path=%q）", tc.code, text, gotPath)
		}
	}
	text, isError := callThreadTool(t, srv, "caller", "session_move", map[string]any{"project_path": dir, "session_ids": []string{"s1", "caller"}})
	if isError || gotPath != dir || strings.Join(gotIDs, ",") != "s1,caller" || !strings.Contains(text, `"pending":["caller"]`) {
		t.Fatalf("移动结果不符: %s path=%q ids=%v", text, gotPath, gotIDs)
	}
	if ReadOnlyTool("mcp__mcode__session_move", nil) {
		t.Fatal("session_move 会改动数据，不得按只读工具自动放行")
	}
}
