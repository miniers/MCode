package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestUIReview20PaletteFilterCacheAblation(t *testing.T) {
	fake := NewFakeClient()
	state := newChatState(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(func(c *ui.Context) {
		state.init(c)
		state.applyWorkspaceUpdates()
		renderCommandPalette(c, state)
	}, 1000, 700)
	tt.Frame()
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.projects) > 0 && state.catalogAppliedSeq > 0 &&
			state.selectedThreadID != "" && state.timelineLoadingThread == ""
	})
	openPalette(state)
	paletteVisibleBuildCount.Store(0)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyUp)
	if got := paletteVisibleBuildCount.Load(); got != 1 {
		t.Fatalf("候选重算次数 = %d，期望 1", got)
	}
}

func TestUIReview20PaletteFilterCachePressure(t *testing.T) {
	fake := NewFakeClient()
	state := newChatState(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(func(c *ui.Context) {
		state.init(c)
		state.applyWorkspaceUpdates()
		renderCommandPalette(c, state)
	}, 1000, 700)
	tt.Frame()
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.projects) > 0 && state.catalogAppliedSeq > 0 &&
			state.selectedThreadID != "" && state.timelineLoadingThread == ""
	})
	openPalette(state)
	paletteVisibleBuildCount.Store(0)
	for i := 0; i < 50; i++ {
		key := ui.KeyDown
		if i%2 == 1 {
			key = ui.KeyUp
		}
		tt.Key(0, key)
	}
	if got := paletteVisibleBuildCount.Load(); got != 1 {
		t.Fatalf("连续按 50 次后候选重算次数 = %d，期望 1", got)
	}
}
