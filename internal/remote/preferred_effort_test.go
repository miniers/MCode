package remote

import (
	"context"
	"testing"

	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/remote/wire"
)

func TestProviders_PreferredEffort(t *testing.T) {
	const kind = "custom-preferred-effort"
	efforts := []string{"low", "high"}
	high := "high"
	SetAPICatalog(kind, func() []wire.ProviderModel {
		return []wire.ProviderModel{
			{ID: "pref", Name: "pref", Efforts: efforts, DefaultEffort: &high},
			{ID: "fallback", Name: "fallback", Efforts: efforts, DefaultEffort: &high},
			{ID: "invalid", Name: "invalid", Efforts: efforts, DefaultEffort: &high},
			{ID: "none", Name: "none"},
		}
	})
	t.Cleanup(func() { SetAPICatalog(kind, nil) })

	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(&customMetaHarness{kind: harness.Kind(kind)})
	backend.SetGeneralSettingsFunc(func() config.Config {
		cfg := config.Defaults()
		for id, effort := range map[string]string{"pref": "low", "invalid": "max", "none": "low"} {
			cfg.Models.SetModelPreference(config.ModelPin{Provider: kind, ModelID: id}, config.ModelPreference{Effort: &effort})
		}
		return cfg
	})

	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"pref": "low", "fallback": "high", "invalid": "", "none": ""}
	seen := 0
	for _, p := range result.Providers {
		if p.ID != kind {
			continue
		}
		for _, m := range p.Models {
			seen++
			if got := derefString(m.PreferredEffort); got != want[m.ID] {
				t.Errorf("%s: PreferredEffort = %q, want %q", m.ID, got, want[m.ID])
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("模型数 = %d, want %d", seen, len(want))
	}
}
