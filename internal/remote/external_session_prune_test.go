package remote

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mcode/internal/harness"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
)

type cleanCall struct {
	sessionID string
	account   string
}

type fakeExternalCleanerHarness struct {
	kind    harness.Kind
	mu      sync.Mutex
	calls   []cleanCall
	evicted []string
	err     error
	notify  chan cleanCall
}

func (f *fakeExternalCleanerHarness) Kind() harness.Kind { return f.kind }

func (f *fakeExternalCleanerHarness) Run(context.Context, harness.Turn, func(harness.Event)) error {
	return nil
}

func (f *fakeExternalCleanerHarness) EvictThread(threadID string) {
	f.mu.Lock()
	f.evicted = append(f.evicted, threadID)
	f.mu.Unlock()
}

func (f *fakeExternalCleanerHarness) DeleteExternalSession(_ context.Context, sessionID, account string) error {
	f.mu.Lock()
	call := cleanCall{sessionID: sessionID, account: account}
	f.calls = append(f.calls, call)
	err := f.err
	ch := f.notify
	f.mu.Unlock()
	if ch != nil {
		ch <- call
	}
	return err
}

func (f *fakeExternalCleanerHarness) snapshotCalls() []cleanCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]cleanCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func newExternalCleanBackend(t *testing.T) (*MemoryBackend, *store.Store, *fakeExternalCleanerHarness) {
	t.Helper()
	ctx := context.Background()
	hub := NewStreamHub(StreamHubOptions{})
	t.Cleanup(hub.Close)

	backend := NewMemoryBackend(hub)
	t.Cleanup(backend.Close)

	st, err := store.OpenTestPath(filepath.Join(t.TempDir(), "external_clean.db"))
	if err != nil {
		t.Fatalf("store.OpenTestPath: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := backend.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}

	h := &fakeExternalCleanerHarness{kind: harness.Kind("agy"), notify: make(chan cleanCall, 16)}
	backend.RegisterHarness(h)
	backend.AddProject(wire.ProjectSummary{ID: "p1", Name: "P1", Path: t.TempDir()})
	return backend, st, h
}

func TestDeleteAndRemoveProjectCleanExternalSession(t *testing.T) {
	ctx := context.Background()
	backend, st, h := newExternalCleanBackend(t)

	// 1. DeleteThread 异步触发外部清理，且传入 account
	r1, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread r1: %v", err)
	}
	if err := st.UpdateThreadSession(ctx, r1.ThreadID, "sid-solo"); err != nil {
		t.Fatalf("UpdateThreadSession r1: %v", err)
	}
	backend.mu.Lock()
	backend.threads[r1.ThreadID].sessionID = "sid-solo"
	backend.threads[r1.ThreadID].summary.Account = "acc-1"
	backend.mu.Unlock()

	if err := backend.DeleteThread(ctx, r1.ThreadID); err != nil {
		t.Fatalf("DeleteThread r1: %v", err)
	}
	select {
	case call := <-h.notify:
		if call.sessionID != "sid-solo" || call.account != "acc-1" {
			t.Fatalf("unexpected DeleteThread call: %+v", call)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 DeleteThread 触发外部清理超时")
	}

	// 2. 共用 sessionID 时，删掉其中一个不触发，删掉最后一个才触发
	r2, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread r2: %v", err)
	}
	r3, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread r3: %v", err)
	}
	for _, tid := range []string{r2.ThreadID, r3.ThreadID} {
		if err := st.UpdateThreadSession(ctx, tid, "sid-shared"); err != nil {
			t.Fatalf("UpdateThreadSession: %v", err)
		}
		backend.mu.Lock()
		backend.threads[tid].sessionID = "sid-shared"
		backend.mu.Unlock()
	}

	if err := backend.DeleteThread(ctx, r2.ThreadID); err != nil {
		t.Fatalf("DeleteThread r2: %v", err)
	}
	select {
	case unexpected := <-h.notify:
		t.Fatalf("仍有共享引用时不应清理外部会话: %+v", unexpected)
	case <-time.After(100 * time.Millisecond):
	}

	if err := backend.DeleteThread(ctx, r3.ThreadID); err != nil {
		t.Fatalf("DeleteThread r3: %v", err)
	}
	select {
	case call := <-h.notify:
		if call.sessionID != "sid-shared" {
			t.Fatalf("unexpected shared call: %+v", call)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("删掉最后一个共享引用后未触发外部清理")
	}

	// 3. DeleteArchivedThread 同步触发外部清理（仅存在于 store 的已归档子代理）
	old := time.Now().UTC().Add(-48 * time.Hour)
	if err := st.CreateThread(ctx, store.Thread{
		ID:        "arch-bee",
		ProjectID: "p1",
		Title:     "bee",
		Provider:  "agy",
		SessionID: "sid-arch-bee",
		Account:   "acc-2",
		IsHelper:  true,
		Archived:  true,
		CreatedAt: old,
		UpdatedAt: old,
	}); err != nil {
		t.Fatalf("CreateThread arch-bee: %v", err)
	}
	if err := backend.DeleteArchivedThread(ctx, "arch-bee", time.Now().UTC()); err != nil {
		t.Fatalf("DeleteArchivedThread: %v", err)
	}
	select {
	case call := <-h.notify:
		if call.sessionID != "sid-arch-bee" || call.account != "acc-2" {
			t.Fatalf("unexpected DeleteArchivedThread call: %+v", call)
		}
	default:
		t.Fatal("DeleteArchivedThread 应同步完成外部清理")
	}

	// 4. RemoveProject 触发外部清理
	backend.AddProject(wire.ProjectSummary{ID: "p2", Name: "P2", Path: t.TempDir()})
	r4, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p2"})
	if err != nil {
		t.Fatalf("CreateThread r4: %v", err)
	}
	if err := st.UpdateThreadSession(ctx, r4.ThreadID, "sid-proj"); err != nil {
		t.Fatalf("UpdateThreadSession r4: %v", err)
	}
	backend.mu.Lock()
	backend.threads[r4.ThreadID].sessionID = "sid-proj"
	backend.threads[r4.ThreadID].summary.Account = "acc-p2"
	backend.mu.Unlock()

	if err := backend.RemoveProject(ctx, "p2"); err != nil {
		t.Fatalf("RemoveProject: %v", err)
	}
	select {
	case call := <-h.notify:
		if call.sessionID != "sid-proj" || call.account != "acc-p2" {
			t.Fatalf("unexpected RemoveProject call: %+v", call)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RemoveProject 未触发外部清理")
	}
}

func TestPruneExternalSession(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	helperCutoff := now.Add(-7 * 24 * time.Hour)
	mainCutoff := now.Add(-14 * 24 * time.Hour)
	old := now.Add(-20 * 24 * time.Hour)

	t.Run("成功清理后清空内存与 store session_id 并递Epoch重置continuationSent", func(t *testing.T) {
		backend, st, h := newExternalCleanBackend(t)
		h.notify = nil

		if err := st.CreateThread(ctx, store.Thread{
			ID:        "th-clean",
			ProjectID: "p1",
			Title:     "old arch",
			Provider:  "agy",
			SessionID: "sid-clean",
			Account:   "acc-c",
			Archived:  true,
			CreatedAt: old,
			UpdatedAt: old,
		}); err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		if err := backend.AttachStore(ctx, st); err != nil {
			t.Fatalf("re-AttachStore: %v", err)
		}
		backend.mu.Lock()
		td := backend.threads["th-clean"]
		td.sessionEpoch = 3
		td.continuationSent = true
		backend.mu.Unlock()

		ok, err := backend.PruneExternalSession(ctx, store.ExternalSessionCandidate{
			ThreadID:  "th-clean",
			Provider:  "agy",
			SessionID: "sid-clean",
			Account:   "acc-c",
			Archived:  true,
			UpdatedAt: old,
		}, helperCutoff, mainCutoff)
		if err != nil || !ok {
			t.Fatalf("PruneExternalSession = (%v, %v), want (true, nil)", ok, err)
		}
		if len(h.snapshotCalls()) != 1 {
			t.Fatalf("calls = %+v", h.snapshotCalls())
		}

		backend.mu.Lock()
		gotSID := td.sessionID
		gotEpoch := td.sessionEpoch
		gotCont := td.continuationSent
		backend.mu.Unlock()
		if gotSID != "" || gotEpoch != 4 || gotCont {
			t.Fatalf("内存状态未更新: sid=%q epoch=%d cont=%v", gotSID, gotEpoch, gotCont)
		}
		th, err := st.GetThread(ctx, "th-clean")
		if err != nil || th.SessionID != "" {
			t.Fatalf("store session_id 应被清空, got=(%q, %v)", th.SessionID, err)
		}
	})

	t.Run("运行中 取消归档 共享引用与外部报错均安全跳过且保留 session_id", func(t *testing.T) {
		backend, st, h := newExternalCleanBackend(t)
		h.notify = nil

		seed := func(id, sid string, isHelper, archived bool) {
			if err := st.CreateThread(ctx, store.Thread{
				ID: id, ProjectID: "p1", Title: id, Provider: "agy", SessionID: sid,
				IsHelper: isHelper, Archived: archived, CreatedAt: old, UpdatedAt: old,
			}); err != nil {
				t.Fatalf("CreateThread %s: %v", id, err)
			}
		}
		seed("th-running", "sid-run", true, true)
		seed("th-unarchived", "sid-unarch", false, false)
		seed("th-shared-1", "sid-share", true, true)
		seed("th-shared-2", "sid-share", false, false)
		seed("th-err", "sid-err", true, true)

		if err := backend.AttachStore(ctx, st); err != nil {
			t.Fatalf("re-AttachStore: %v", err)
		}
		backend.mu.Lock()
		backend.threads["th-running"].summary.IsRunning = true
		backend.mu.Unlock()

		for _, c := range []store.ExternalSessionCandidate{
			{ThreadID: "th-running", Provider: "agy", SessionID: "sid-run", IsHelper: true, Archived: true, UpdatedAt: old},
			{ThreadID: "th-unarchived", Provider: "agy", SessionID: "sid-unarch", IsHelper: false, Archived: true, UpdatedAt: old},
			{ThreadID: "th-shared-1", Provider: "agy", SessionID: "sid-share", IsHelper: true, Archived: true, UpdatedAt: old},
		} {
			ok, err := backend.PruneExternalSession(ctx, c, helperCutoff, mainCutoff)
			if err != nil || ok {
				t.Fatalf("候选 %s 应跳过, got=(%v, %v)", c.ThreadID, ok, err)
			}
		}
		if len(h.snapshotCalls()) != 0 {
			t.Fatalf("跳过场景不应调用清理器: %+v", h.snapshotCalls())
		}

		// 外部清理报错时保留 session_id
		h.err = errors.New("cli failed")
		ok, err := backend.PruneExternalSession(ctx, store.ExternalSessionCandidate{
			ThreadID: "th-err", Provider: "agy", SessionID: "sid-err", IsHelper: true, Archived: true, UpdatedAt: old,
		}, helperCutoff, mainCutoff)
		if ok || err == nil {
			t.Fatalf("外部报错应返回 (false, err), got=(%v, %v)", ok, err)
		}
		th, getErr := st.GetThread(ctx, "th-err")
		if getErr != nil || th.SessionID != "sid-err" {
			t.Fatalf("外部报错后 session_id 必须保留, got=(%q, %v)", th.SessionID, getErr)
		}
	})
}
