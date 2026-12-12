package swarm

import "testing"

func TestEffectiveBeeRuntimeSkipsUnavailableProvider(t *testing.T) {
	t.Parallel()

	mgr := NewManager(Options{
		DefaultBeeSource: func(ThreadContext) (string, string, error) {
			return "anthropic", "claude-sonnet-4-6", nil
		},
	})

	t.Run("unavailable provider falls back to DefaultBeeSource", func(t *testing.T) {
		t.Parallel()
		tc := ThreadContext{
			ProviderEnabled: func(p string) bool { return p != "pi" },
		}
		provider, model, effort, err := mgr.effectiveBeeRuntime("pi", "pi-model", "high", "medium", Settings{}, tc)
		if err != nil {
			t.Fatalf("effectiveBeeRuntime error = %v", err)
		}
		if provider != "anthropic" || model != "claude-sonnet-4-6" || effort != "medium" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", provider, model, effort, "anthropic", "claude-sonnet-4-6", "medium")
		}
	})

	t.Run("available provider keeps original runtime", func(t *testing.T) {
		t.Parallel()
		tc := ThreadContext{
			ProviderEnabled: func(string) bool { return true },
		}
		provider, model, effort, err := mgr.effectiveBeeRuntime("pi", "pi-model", "high", "medium", Settings{}, tc)
		if err != nil {
			t.Fatalf("effectiveBeeRuntime error = %v", err)
		}
		if provider != "pi" || model != "pi-model" || effort != "high" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", provider, model, effort, "pi", "pi-model", "high")
		}
	})

	t.Run("nil ProviderEnabled keeps original runtime", func(t *testing.T) {
		t.Parallel()
		provider, model, effort, err := mgr.effectiveBeeRuntime("pi", "pi-model", "high", "medium", Settings{}, ThreadContext{})
		if err != nil {
			t.Fatalf("effectiveBeeRuntime error = %v", err)
		}
		if provider != "pi" || model != "pi-model" || effort != "high" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", provider, model, effort, "pi", "pi-model", "high")
		}
	})
}

func TestResolveBeeRuntimeFollowsLead(t *testing.T) {
	t.Parallel()

	lead := LeadRuntime{Provider: "acp-agent", Model: "vendor/model-v1"}
	cases := []struct {
		name                    string
		provider, model         string
		settings                Settings
		lead                    *LeadRuntime
		fallbackEffort          string
		wantProvider, wantModel string
		wantEffort              string
	}{
		{
			name: "settings empty follows lead",
			lead: &lead, fallbackEffort: "medium",
			wantProvider: "acp-agent", wantModel: "vendor/model-v1", wantEffort: "medium",
		},
		{
			name:     "settings default wins over lead",
			settings: Settings{DefaultProvider: "omp", DefaultModel: "m", DefaultEffort: "high"},
			lead:     &lead, fallbackEffort: "medium",
			wantProvider: "omp", wantModel: "m", wantEffort: "high",
		},
		{
			name:     "explicit provider keeps its runtime",
			provider: "pi",
			lead:     &lead, fallbackEffort: "medium",
			wantProvider: "pi", wantModel: "", wantEffort: "medium",
		},
		{
			name:           "no lead keeps old behavior",
			fallbackEffort: "medium",
			wantProvider:   "", wantModel: "", wantEffort: "medium",
		},
		{
			name:     "follow lead skips default effort",
			settings: Settings{DefaultEffort: "high"},
			lead:     &lead, fallbackEffort: "medium",
			wantProvider: "acp-agent", wantModel: "vendor/model-v1", wantEffort: "medium",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var leadArg []LeadRuntime
			if tc.lead != nil {
				leadArg = []LeadRuntime{*tc.lead}
			}
			provider, model, effort := resolveBeeRuntime(tc.provider, tc.model, "", tc.fallbackEffort, tc.settings, leadArg...)
			if provider != tc.wantProvider || model != tc.wantModel || effort != tc.wantEffort {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", provider, model, effort, tc.wantProvider, tc.wantModel, tc.wantEffort)
			}
		})
	}
}

func TestEffectiveBeeRuntimeFollowsLead(t *testing.T) {
	t.Parallel()

	mgr := NewManager(Options{})
	tc := ThreadContext{Provider: "acp-agent", Model: "vendor/model-v1", ProviderEnabled: func(string) bool { return true }}
	provider, model, effort, err := mgr.effectiveBeeRuntime("", "", "", "medium", Settings{}, tc)
	if err != nil {
		t.Fatalf("effectiveBeeRuntime error = %v", err)
	}
	if provider != "acp-agent" || model != "vendor/model-v1" || effort != "medium" {
		t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", provider, model, effort, "acp-agent", "vendor/model-v1", "medium")
	}
}
