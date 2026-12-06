package app

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuotaChangeCodexRefresh(t *testing.T) {
	c := NewClient(nil)
	var got []string
	unsubscribe := c.SubscribeQuotaChanges(func(provider string) {
		got = append(got, provider)
	})
	ctx := context.Background()
	if err := c.RefreshProviderQuota(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	unsubscribe()
	if err := c.RefreshProviderQuota(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"codex"}) {
		t.Errorf("quota notifications = %q, want one codex notification", got)
	}
}

func TestQuotaChangeUnsubscribeDuringPublication(t *testing.T) {
	c := NewClient(nil)
	started := make(chan struct{})
	removed := make(chan struct{})
	var calls atomic.Int32
	unsubscribe := c.SubscribeQuotaChanges(func(string) {
		if calls.Add(1) == 1 {
			close(started)
			<-removed
		}
	})
	var wg sync.WaitGroup
	wg.Go(func() { c.publishQuotaChange("agy") })
	<-started
	done := make(chan struct{})
	go func() {
		unsubscribe()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		close(removed)
		wg.Wait()
		t.Fatal("unsubscribe blocked while a quota callback was running")
	}
	close(removed)
	wg.Wait()
	c.publishQuotaChange("agy")
	if got := calls.Load(); got != 1 {
		t.Errorf("quota callbacks = %d, want 1", got)
	}
}
