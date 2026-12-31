package remote

import (
	"context"
	"errors"
	"testing"
	"time"

	"mcode/internal/config"
	"mcode/internal/providers/claude"
	"mcode/internal/providers/codex"
	"mcode/internal/remote/wire"
	"mcode/internal/testenv"
)

// newSendOptionsFixture 建一个空闲的 claude/sonnet/max 会话。
func newSendOptionsFixture(t *testing.T) (b *MemoryBackend, claudeH, codexH *mockHarness, threadID string) {
	t.Helper()
	testenv.TempHome(t)
	t.Cleanup(claude.ResetCatalogCacheForTest())
	t.Cleanup(claude.SetCatalogForTest([]claude.Model{
		{ID: "sonnet", Efforts: []string{"low", "max"}},
		{ID: "opus", Efforts: []string{"low", "high"}},
	}))
	t.Cleanup(codex.ResetCatalogCacheForTest())
	t.Cleanup(codex.SetCatalogForTest([]codex.Model{{ID: "gpt-5.5", Efforts: []string{"low", "high"}}}))

	hub := NewStreamHub(StreamHubOptions{Interval: 5 * time.Millisecond})
	t.Cleanup(hub.Close)
	b = NewMemoryBackend(hub)
	t.Cleanup(func() { b.Close() })
	claudeH, codexH = &mockHarness{kind: "claude"}, &mockHarness{kind: "codex"}
	b.RegisterHarness(claudeH)
	b.RegisterHarness(codexH)
	b.AddProject(wire.ProjectSummary{ID: "p1", Path: t.TempDir()})

	ctx := context.Background()
	res, err := b.CreateThread(ctx, wire.ThreadCreateParams{
		ProjectID: "p1",
		ActionID:  newUUID(),
		Model:     strPtr("sonnet"),
		Options:   &wire.ComposerOptions{Provider: strPtr("claude")},
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if _, err := b.SetThreadComposerPrefs(ctx, res.ThreadID, ThreadComposerPrefs{InteractionMode: "build", Effort: "max"}); err != nil {
		t.Fatalf("SetThreadComposerPrefs: %v", err)
	}
	return b, claudeH, codexH, res.ThreadID
}

func sendWithOptions(t *testing.T, b *MemoryBackend, threadID string, opts wire.ComposerOptions) (string, error) {
	t.Helper()
	actionID := newUUID()
	_, err := b.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: threadID, Text: "hi", ActionID: actionID, Options: &opts,
	})
	if err == nil {
		waitForTurnDone(t, b, threadID)
	}
	return actionID, err
}

func getSummary(t *testing.T, b *MemoryBackend, threadID string) wire.ThreadSummary {
	t.Helper()
	th, err := b.GetThread(context.Background(), threadID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	return th
}

func TestSendMessageOptions_SwitchProviderModelEffort(t *testing.T) {
	b, claudeH, codexH, id := newSendOptionsFixture(t)
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{
		Provider: strPtr("codex"), Model: strPtr("gpt-5.5"), Effort: strPtr("high"),
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	calls := codexH.getTurnCalls()
	if len(calls) != 1 || len(claudeH.getTurnCalls()) != 0 {
		t.Fatalf("turn must run on codex only: codex=%d claude=%d", len(calls), len(claudeH.getTurnCalls()))
	}
	if calls[0].Model != "gpt-5.5" || calls[0].Effort != "high" {
		t.Errorf("turn model/effort = %q/%q", calls[0].Model, calls[0].Effort)
	}
	th := getSummary(t, b, id)
	if th.Provider != "codex" || derefString(th.Model) != "gpt-5.5" || derefString(th.Effort) != "high" {
		t.Errorf("summary = %s/%s/%s", th.Provider, derefString(th.Model), derefString(th.Effort))
	}
}

func TestSendMessageOptions_ModelChangeClearsEffort(t *testing.T) {
	b, claudeH, _, id := newSendOptionsFixture(t)
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{Model: strPtr("opus")}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	calls := claudeH.getTurnCalls()
	if len(calls) != 1 || calls[0].Model != "opus" || calls[0].Effort != "" {
		t.Fatalf("unexpected turn calls: %+v", calls)
	}
	if th := getSummary(t, b, id); th.Effort != nil {
		t.Errorf("old effort must be cleared, got %q", *th.Effort)
	}
}

func TestSendMessageOptions_InvalidModel(t *testing.T) {
	b, claudeH, _, id := newSendOptionsFixture(t)
	actionID, err := sendWithOptions(t, b, id, wire.ComposerOptions{Model: strPtr("nope")})
	var rpcErr *wire.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != wire.InvalidParams {
		t.Fatalf("expected InvalidParams, got %v", err)
	}
	if rec, ok := b.actions.get(actionID); !ok || rec.State != wire.ActionStateFailed {
		t.Errorf("action must be recorded as failed: %+v", rec)
	}
	b.mu.Lock()
	messages := len(b.threads[id].messages)
	b.mu.Unlock()
	if messages != 0 || len(claudeH.getTurnCalls()) != 0 {
		t.Errorf("no turn expected, messages=%d", messages)
	}
	if th := getSummary(t, b, id); derefString(th.Model) != "sonnet" || derefString(th.Effort) != "max" {
		t.Errorf("thread must be unchanged: %s/%s", derefString(th.Model), derefString(th.Effort))
	}
}

func TestSendMessageOptions_RunningRejectsProviderSwitch(t *testing.T) {
	b, _, _, id := newSendOptionsFixture(t)
	b.mu.Lock()
	b.threads[id].summary.IsRunning = true
	b.threads[id].runTurnID = "busy"
	b.mu.Unlock()
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{Provider: strPtr("codex")}); err == nil {
		t.Fatal("expected provider switch to be rejected while running")
	}
	b.mu.Lock()
	provider := b.threads[id].summary.Provider
	b.threads[id].runTurnID = ""
	b.threads[id].summary.IsRunning = false
	b.mu.Unlock()
	if provider != "claude" {
		t.Errorf("provider = %s", provider)
	}
}

func TestSendMessageOptions_RuntimeAndFastMode(t *testing.T) {
	b, claudeH, _, id := newSendOptionsFixture(t)
	fast := true
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{RuntimeMode: strPtr("fullAccess"), FastMode: &fast}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	th := getSummary(t, b, id)
	if th.RuntimeMode != "fullAccess" || !th.FastMode {
		t.Errorf("summary runtimeMode=%s fast=%v", th.RuntimeMode, th.FastMode)
	}
	calls := claudeH.getTurnCalls()
	if len(calls) != 1 || !calls[0].FastMode || string(calls[0].Mode) != "fullAccess" {
		t.Errorf("unexpected turn calls: %+v", calls)
	}

	// 换模型且没传 fastMode：关闭快速模式。
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{Model: strPtr("opus")}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if getSummary(t, b, id).FastMode {
		t.Error("fast mode must be off after model change")
	}
}

func TestSendMessageOptions_SwarmPair(t *testing.T) {
	b, _, codexH, id := newSendOptionsFixture(t)
	b.SetSwarmConfigFunc(func() config.OrchestrationConfig {
		return config.OrchestrationConfig{Pairs: []config.SwarmPair{{
			ID: "pair1", LeadProvider: "codex", LeadModel: "gpt-5.5",
			WorkerModel: "gpt-5.5", WorkerEffort: strPtr("low"),
		}}}
	})
	var enabled []bool
	// 回调里读会话，持锁调用会在这里死锁。
	b.SetSwarmEnabler(func(threadID string, on bool) {
		_, _ = b.GetThread(context.Background(), threadID)
		enabled = append(enabled, on)
	})

	_, err := sendWithOptions(t, b, id, wire.ComposerOptions{Model: strPtr("opus"), SwarmPairID: strPtr("ghost")})
	var rpcErr *wire.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != wire.InvalidParams {
		t.Fatalf("expected InvalidParams, got %v", err)
	}
	th := getSummary(t, b, id)
	if derefString(th.Model) != "sonnet" || th.SwarmPairID != nil || len(enabled) != 0 {
		t.Fatalf("unknown pair must not change the thread: %+v", th)
	}

	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{
		Provider: strPtr("codex"), Model: strPtr("gpt-5.5"), SwarmPairID: strPtr("pair1"),
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	th = getSummary(t, b, id)
	if derefString(th.SwarmPairID) != "pair1" ||
		derefString(th.SwarmBeesProvider) != "codex" ||
		derefString(th.SwarmBeesModel) != "gpt-5.5" ||
		derefString(th.SwarmBeesEffort) != "low" {
		t.Errorf("unexpected pair state: %+v", th)
	}
	if len(enabled) != 1 || !enabled[0] || len(codexH.getTurnCalls()) != 1 {
		t.Errorf("enabler=%v turns=%d", enabled, len(codexH.getTurnCalls()))
	}

	// 改选普通模型即退出组合。
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{Provider: strPtr("claude"), Model: strPtr("opus")}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if th = getSummary(t, b, id); th.SwarmPairID != nil {
		t.Errorf("pair must be cleared, got %q", *th.SwarmPairID)
	}
}

func TestSendMessageOptions_EffortOnlyKeepsPrefs(t *testing.T) {
	b, claudeH, _, id := newSendOptionsFixture(t)
	if _, err := sendWithOptions(t, b, id, wire.ComposerOptions{Effort: strPtr("low")}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	calls := claudeH.getTurnCalls()
	if len(calls) != 1 || calls[0].Effort != "low" {
		t.Fatalf("unexpected turn calls: %+v", calls)
	}
	if th := getSummary(t, b, id); derefString(th.Effort) != "max" {
		t.Errorf("prefs must keep max, got %q", derefString(th.Effort))
	}
}
