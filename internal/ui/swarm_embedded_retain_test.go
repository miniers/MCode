package mcodeui

import (
	"testing"
	"time"
)

func TestEmbeddedBeeRetainPreventsSweepWhileHeld(t *testing.T) {
	parent := newChatState(NewFakeClient())
	t.Cleanup(func() {
		closeEmbeddedBees(parent)
		parent.close()
	})

	bee := SwarmBee{ThreadID: "bee-retain-1", Name: "Leo", Status: "running"}
	child := beeChatState(parent, bee)
	release := retainEmbeddedBee(parent, bee.ThreadID)

	key := embeddedBeeKey{parent, bee.ThreadID}
	embeddedMu.Lock()
	entry := embeddedBees[key]
	if entry == nil || entry.refs != 1 {
		embeddedMu.Unlock()
		t.Fatalf("retain 后条目=%v，want refs=1", entry)
	}
	entry.lastUsed = time.Now().Add(-time.Minute)
	embeddedMu.Unlock()

	sweepEmbeddedBees(parent)

	child.mu.Lock()
	closed := child.closed
	child.mu.Unlock()
	if closed {
		t.Fatal("持有引用期间 sweepEmbeddedBees 不应关闭 child")
	}
	embeddedMu.Lock()
	stillPresent := embeddedBees[key] != nil
	embeddedMu.Unlock()
	if !stillPresent {
		t.Fatal("持有引用期间 sweepEmbeddedBees 不应删除条目")
	}

	// release 只生效一次，且重置 lastUsed。
	release()
	release()

	embeddedMu.Lock()
	entry = embeddedBees[key]
	if entry == nil {
		embeddedMu.Unlock()
		t.Fatal("release 后条目不应立即消失")
	}
	if entry.refs != 0 {
		refs := entry.refs
		embeddedMu.Unlock()
		t.Fatalf("重复 release 后 refs=%d，want 0", refs)
	}
	entry.lastUsed = time.Now().Add(-time.Minute)
	embeddedMu.Unlock()

	sweepEmbeddedBees(parent)

	child.mu.Lock()
	closed = child.closed
	child.mu.Unlock()
	if !closed {
		t.Fatal("release 后闲置超时 sweepEmbeddedBees 应关闭 child")
	}
	embeddedMu.Lock()
	_, exists := embeddedBees[key]
	embeddedMu.Unlock()
	if exists {
		t.Fatal("sweepEmbeddedBees 关闭后应删除条目")
	}
}

func TestEmbeddedBeeRetainMissingAndAfterClose(t *testing.T) {
	parent := newChatState(NewFakeClient())
	t.Cleanup(func() {
		closeEmbeddedBees(parent)
		parent.close()
	})

	noop := retainEmbeddedBee(parent, "missing-thread")
	noop()

	bee := SwarmBee{ThreadID: "bee-retain-2", Name: "Cora", Status: "running"}
	_ = beeChatState(parent, bee)
	release := retainEmbeddedBee(parent, bee.ThreadID)

	closeEmbeddedBees(parent)
	release()

	// 同键重建新条目后，旧 release 不得影响新条目引用计数。
	_ = beeChatState(parent, bee)
	retainNew := retainEmbeddedBee(parent, bee.ThreadID)
	defer retainNew()
	release()

	embeddedMu.Lock()
	entry := embeddedBees[embeddedBeeKey{parent, bee.ThreadID}]
	refs := 0
	if entry != nil {
		refs = entry.refs
	}
	embeddedMu.Unlock()
	if refs != 1 {
		t.Fatalf("旧 release 不应影响新建条目的 refs=%d，want 1", refs)
	}
}
