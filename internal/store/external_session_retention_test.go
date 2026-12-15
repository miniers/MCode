package store

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestExternalSessionCleanupCandidatesAndSharedCheck(t *testing.T) {
	t.Parallel()
	s := OpenForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	helperCutoff := now.Add(-7 * 24 * time.Hour)
	mainCutoff := now.Add(-14 * 24 * time.Hour)

	if err := s.UpsertProject(ctx, Project{
		ID: "p1", Name: "P1", Path: "/p1", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertProject 失败: %v", err)
	}

	type beeSpec struct {
		ThreadID     string     `json:"threadId"`
		Status       string     `json:"status"`
		Interrupted  bool       `json:"interrupted,omitempty"`
		FinishedAt   *time.Time `json:"finishedAt"`
		WorktreePath string     `json:"worktreePath,omitempty"`
		PendingMerge bool       `json:"pendingMerge,omitempty"`
	}

	addThread := func(id, provider, sessionID, account string, isHelper, archived bool, lastStatus string, updatedAt time.Time) {
		t.Helper()
		if err := s.CreateThread(ctx, Thread{
			ID:        id,
			ProjectID: "p1",
			Title:     "会话 " + id,
			Provider:  provider,
			SessionID: sessionID,
			Account:   account,
			IsHelper:  isHelper,
			CreatedAt: updatedAt,
			UpdatedAt: updatedAt,
		}); err != nil {
			t.Fatalf("CreateThread %s 失败: %v", id, err)
		}
		if archived {
			if err := s.SetThreadArchived(ctx, id, true); err != nil {
				t.Fatalf("SetThreadArchived %s 失败: %v", id, err)
			}
		}
		if lastStatus != "" {
			if err := s.UpdateThreadLastStatus(ctx, id, lastStatus); err != nil {
				t.Fatalf("UpdateThreadLastStatus %s 失败: %v", id, err)
			}
		}
	}

	// 应被跳过的前置更旧条目（验证不会饿死后续 limit）
	addThread("helper-wt-exists", "agy", "sid-wt", "", true, true, "completed", helperCutoff.Add(-10*24*time.Hour))
	addThread("helper-pending-merge", "codex", "sid-pm", "", true, true, "completed", helperCutoff.Add(-9*24*time.Hour))
	addThread("helper-interrupted", "claude", "sid-int", "", true, true, "interrupted", helperCutoff.Add(-8*24*time.Hour))
	addThread("helper-running-turn", "agy", "sid-run", "", true, false, "completed", helperCutoff.Add(-8*24*time.Hour))
	if err := s.CreateTurn(ctx, Turn{ID: "turn-run", ThreadID: "helper-running-turn", TurnIndex: 1, Status: "running", StartedAt: now}); err != nil {
		t.Fatalf("CreateTurn 失败: %v", err)
	}
	addThread("helper-recent", "agy", "sid-recent", "", true, true, "completed", helperCutoff.Add(time.Hour))
	addThread("main-active-old", "claude", "sid-active-main", "", false, false, "completed", mainCutoff.Add(-40*24*time.Hour))
	addThread("main-archived-fresh", "claude", "sid-arch-fresh", "", false, true, "completed", mainCutoff.Add(time.Hour))

	// 应选中的 3 条（包含已冷归档到 thread_archives 的归档主会话）
	addThread("main-archived-cold", "claude", "sid-main-cold", "", false, true, "completed", mainCutoff.Add(-5*24*time.Hour))
	if _, err := s.AppendMessage(ctx, Message{
		ID: "msg-cold-1", ThreadID: "main-archived-cold", Role: "user", Kind: "text", Text: "old",
		TurnIndex: 1, CreatedAt: mainCutoff.Add(-5 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("AppendMessage 失败: %v", err)
	}
	if _, err := s.RunColdArchive(ctx, ColdArchiveConfig{Now: now}); err != nil {
		t.Fatalf("RunColdArchive 失败: %v", err)
	}
	addThread("helper-ok-1", "agy", "sid-ok-1", "acc-1", true, false, "completed", helperCutoff.Add(-24*time.Hour))
	addThread("helper-ok-2", "pi", "/tmp/pi/s2.jsonl", "", true, true, "completed", helperCutoff.Add(-2*time.Hour))

	finOld := helperCutoff.Add(-48 * time.Hour)
	beesRaw, _ := json.Marshal([]beeSpec{
		{ThreadID: "helper-wt-exists", Status: "completed", FinishedAt: &finOld, WorktreePath: "/wt/still-there"},
		{ThreadID: "helper-pending-merge", Status: "completed", FinishedAt: &finOld, PendingMerge: true},
		{ThreadID: "helper-interrupted", Status: "completed", Interrupted: true, FinishedAt: &finOld},
		{ThreadID: "helper-ok-1", Status: "completed", FinishedAt: &finOld, WorktreePath: "/wt/removed"},
	})
	if err := s.SaveSwarmLead(ctx, SwarmLeadRecord{
		LeadThreadID: "main-active-old",
		Enabled:      true,
		ProjectID:    "p1",
		NextIndex:    4,
		BeesJSON:     string(beesRaw),
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("SaveSwarmLead 失败: %v", err)
	}

	pathExists := func(p string) bool { return p == "/wt/still-there" }

	// limit=0 返回空
	zero, err := s.ExternalSessionCleanupCandidates(ctx, helperCutoff, mainCutoff, 0, pathExists)
	if err != nil || len(zero) != 0 {
		t.Fatalf("limit=0 应返回空, got=%v err=%v", zero, err)
	}

	// 前 4 条虽然时间更旧但都被跳过，仍能取足 limit=2
	got2, err := s.ExternalSessionCleanupCandidates(ctx, helperCutoff, mainCutoff, 2, pathExists)
	if err != nil {
		t.Fatalf("ExternalSessionCleanupCandidates(limit=2) 失败: %v", err)
	}
	var got2IDs []string
	for _, c := range got2 {
		got2IDs = append(got2IDs, c.ThreadID)
	}
	want2IDs := []string{"main-archived-cold", "helper-ok-1"}
	if !reflect.DeepEqual(got2IDs, want2IDs) {
		t.Fatalf("limit=2 ids = %v, want %v", got2IDs, want2IDs)
	}

	gotAll, err := s.ExternalSessionCleanupCandidates(ctx, helperCutoff, mainCutoff, 10, pathExists)
	if err != nil {
		t.Fatalf("ExternalSessionCleanupCandidates 失败: %v", err)
	}
	var gotAllIDs []string
	for _, c := range gotAll {
		gotAllIDs = append(gotAllIDs, c.ThreadID)
	}
	wantAllIDs := []string{"main-archived-cold", "helper-ok-1", "helper-ok-2"}
	if !reflect.DeepEqual(gotAllIDs, wantAllIDs) {
		t.Fatalf("all ids = %v, want %v", gotAllIDs, wantAllIDs)
	}
	if gotAll[1].Account != "acc-1" || !gotAll[1].IsHelper {
		t.Fatalf("candidate account/isHelper mismatch: %+v", gotAll[1])
	}

	// HasOtherThreadSession：只被自身引用返回 false，有其他线程共享时返回 true
	sharedOwn, err := s.HasOtherThreadSession(ctx, "helper-ok-1", "sid-ok-1")
	if err != nil || sharedOwn {
		t.Fatalf("仅自身引用应返回 false, got=%v err=%v", sharedOwn, err)
	}
	addThread("fork-clone", "agy", "sid-ok-1", "", false, false, "", now)
	sharedOther, err := s.HasOtherThreadSession(ctx, "helper-ok-1", "sid-ok-1")
	if err != nil || !sharedOther {
		t.Fatalf("存在其他线程共用 session_id 时应返回 true, got=%v err=%v", sharedOther, err)
	}
}
