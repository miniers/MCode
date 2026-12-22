package app

import (
	"context"
	"mcode/internal/remote"
	"mcode/internal/remote/wire"
	"mcode/internal/swarm"
	"sync"
	"testing"
)

func TestLeadPlansOnlyWiring(t *testing.T) {
	ctx := context.Background()
	hub := remote.NewStreamHub(remote.StreamHubOptions{})
	defer hub.Close()
	b := remote.NewMemoryBackend(hub)
	defer b.Close()
	mgr := swarm.NewManager(swarm.Options{Driver: b, WorktreeDir: t.TempDir(), PollInterval: testSwarmPollInterval})
	var mu sync.RWMutex
	var global bool
	var mode string
	mgr.SetSettingsFunc(func() swarm.Settings {
		mu.RLock()
		defer mu.RUnlock()
		return swarm.Settings{Enabled: global}
	})
	wireSwarmWithModes(ctx, mgr, b, nil, nil, func(string) string {
		mu.RLock()
		defer mu.RUnlock()
		return mode
	})
	for _, tc := range []struct {
		id              string
		global, enabled bool
		mode            string
		helper          bool
		parent          string
		want            bool
	}{
		{"global-off", false, true, swarm.ModeLeadPlansOnly, false, "", false},
		{"session-off", true, false, swarm.ModeLeadPlansOnly, false, "", false},
		{"collaborative", true, true, swarm.ModeCollaborative, false, "", false},
		// 自动委派关闭时，即使是「每条都派」也应交给主代理。
		{"always", true, true, swarm.ModeAlwaysBees, false, "", false},
		{"lead", true, true, swarm.ModeLeadPlansOnly, false, "", true},
		{"helper", true, true, swarm.ModeLeadPlansOnly, true, "", false},
		{"unregistered-bee", true, true, swarm.ModeLeadPlansOnly, false, "lead", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			mu.Lock()
			global, mode = tc.global, tc.mode
			mu.Unlock()
			b.AddThread(wire.ThreadSummary{ID: tc.id, ProjectID: "p"}, nil)
			if tc.helper || tc.parent != "" {
				b.SetThreadRelation(tc.id, tc.parent, tc.helper)
			}
			mgr.SetEnabled(tc.id, tc.enabled)
			if got := b.SwarmLeadPlansOnly(tc.id); got != tc.want {
				t.Fatalf("SwarmLeadPlansOnly = %v", got)
			}
		})
	}
}
