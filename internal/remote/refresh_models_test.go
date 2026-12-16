package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mcode/internal/harness"

	"mcode/internal/providers/acp"
	"mcode/internal/providers/omp"
	"mcode/internal/remote/wire"
)

type refreshTestHarness struct {
	customMetaHarness
	available bool
	err       error
	calls     atomic.Int32
}

type panicRefreshHarness struct {
	customMetaHarness
	calls atomic.Int32
}

func (h *panicRefreshHarness) RefreshModels(context.Context) error {
	if h.calls.Add(1) == 1 {
		panic("refresh")
	}
	return nil
}

func TestRefreshProviderModelsRecoversPanic(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	h := &panicRefreshHarness{customMetaHarness: customMetaHarness{kind: "custom-panic"}}
	backend.RegisterHarness(h)
	if err := backend.RefreshProviderModels(context.Background()); err == nil {
		t.Fatal("应报告刷新失败")
	}
	if err := backend.RefreshProviderModels(context.Background()); err != nil || h.calls.Load() != 2 {
		t.Fatalf("再次刷新: %v", err)
	}
}

func TestRefreshAPICatalogAndMcodeAlias(t *testing.T) {
	const kind = "custom-magpie-refresh"
	h := &refreshTestHarness{customMetaHarness: customMetaHarness{kind: kind}, available: true}
	alias := &refreshTestHarness{customMetaHarness: customMetaHarness{kind: "mcode"}, available: true}
	SetAPICatalog(kind, func() []wire.ProviderModel {
		var rows []wire.ProviderModel
		for _, id := range h.modelIDs {
			rows = append(rows, wire.ProviderModel{ID: id, Name: id})
		}
		return rows
	})
	t.Cleanup(func() { SetAPICatalog(kind, nil) })
	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(h)
	backend.RegisterHarness(alias)
	if len(ProviderModels(kind)) != 0 {
		t.Fatal("初始目录应为空")
	}
	if err := backend.RefreshProviderModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.calls.Load() != 1 || alias.calls.Load() != 0 {
		t.Fatal("刷新次数错误")
	}
	if rows := ProviderModels(kind); len(rows) != 1 || rows[0].ID != "new-model" {
		t.Fatalf("刷新后目录错误: %+v", rows)
	}
}

func TestRefreshUsesConfiguredCLIBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试用 CLI 为 shell 脚本")
	}
	binary := filepath.Join(t.TempDir(), "custom-omp")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s' '{\"models\":[{\"id\":\"new\",\"provider\":\"test\",\"contextWindow\":1000000}]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := omp.New(omp.Options{Binary: binary})
	models, err := fetchOmpModelsWithBinary(context.Background(), h.CatalogBinary())
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range models {
		if model.ID != "test/new" {
			continue
		}
		// CLI 报的真实窗口要进目录，否则静态兜底表会把 1M 模型压成 128K。
		if model.ContextLimit != 1_000_000 {
			t.Fatalf("目录里的上下文上限 = %d，想要 CLI 上报的 1000000", model.ContextLimit)
		}
		return
	}
	t.Fatalf("未从配置的 CLI 读取目录: %+v", models)
}

func (h *refreshTestHarness) Available() (bool, string) { return h.available, "unavailable" }
func (h *refreshTestHarness) RefreshModels(context.Context) error {
	h.calls.Add(1)
	if h.err == nil {
		h.modelIDs = []string{"new-model"}
	}
	return h.err
}

func TestRefreshProviderModelsPartialFailure(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	good := &refreshTestHarness{customMetaHarness: customMetaHarness{kind: "custom-good"}, available: true}
	bad := &refreshTestHarness{customMetaHarness: customMetaHarness{kind: "custom-bad", modelIDs: []string{"old-model"}}, available: true, err: errors.New("offline")}
	unavailable := &refreshTestHarness{customMetaHarness: customMetaHarness{kind: "custom-unavailable"}}
	backend.RegisterHarness(good)
	backend.RegisterHarness(bad)
	backend.RegisterHarness(unavailable)
	err := backend.RefreshProviderModels(context.Background())
	if err == nil || !strings.Contains(err.Error(), "custom-bad") {
		t.Fatalf("应提示失败的供应商: %v", err)
	}
	if good.calls.Load() != 1 || bad.calls.Load() != 1 || unavailable.calls.Load() != 0 {
		t.Fatalf("可用供应商应各刷新一次: good=%d bad=%d unavailable=%d", good.calls.Load(), bad.calls.Load(), unavailable.calls.Load())
	}
	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range result.Providers {
		switch p.ID {
		case "custom-good":
			if len(p.Models) != 1 || p.Models[0].ID != "new-model" {
				t.Fatalf("成功的供应商未更新: %+v", p.Models)
			}
		case "custom-bad":
			if len(p.Models) != 1 || p.Models[0].ID != "old-model" {
				t.Fatalf("失败的供应商应保留旧目录: %+v", p.Models)
			}
		}
	}
}

func TestListProvidersOpenAIIncludesEndpointModels(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(&customMetaHarness{kind: "openai", modelIDs: []string{"configured", "server-model"}})
	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range result.Providers {
		if p.ID == "openai" {
			for _, m := range p.Models {
				if m.ID == "server-model" {
					return
				}
			}
		}
	}
	t.Fatal("OpenAI 端点返回的模型没有出现在目录里")
}

type refreshACPTestHarness struct{ customMetaHarness }

func (h *refreshACPTestHarness) ProbeModels(context.Context) ([]acp.ProbedModel, error) {
	return []acp.ProbedModel{{ID: "agent-model", Name: "Agent Model", Current: true}}, nil
}

func TestRefreshProviderModelsProbesACPCatalog(t *testing.T) {
	catalog := acpCatalog("cursor")
	catalog.mu.Lock()
	previousModels, previousFetched, previousFailed, previousGen, previousFetchGen, previousFetching := catalog.models, catalog.fetchedAt, catalog.failedAt, catalog.gen, catalog.fetchGen, catalog.fetching
	catalog.mu.Unlock()
	t.Cleanup(func() {
		catalog.mu.Lock()
		catalog.models, catalog.fetchedAt, catalog.failedAt, catalog.gen, catalog.fetchGen, catalog.fetching = previousModels, previousFetched, previousFailed, previousGen, previousFetchGen, previousFetching
		catalog.mu.Unlock()
	})
	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(&refreshACPTestHarness{customMetaHarness: customMetaHarness{kind: "cursor"}})
	if err := backend.RefreshProviderModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range result.Providers {
		if p.ID == "cursor" && len(p.Models) == 1 && p.Models[0].ID == "agent-model" && p.Models[0].IsDefault {
			return
		}
	}
	t.Fatal("ACP 探测到的模型没有出现在供应商目录里")
}

// 冷启动第一次列出供应商就要起后台探测：会话框选择列表不等设置页手动刷新。
func TestListProvidersStartsACPCatalogProbe(t *testing.T) {
	const id = "acme-probe"
	harness.RegisterCLICatalogProvider(id)
	acpCatalogs.Delete(id)
	t.Cleanup(func() {
		acpCatalogs.Delete(id)
		harness.UnregisterCLICatalogProvider(id)
	})

	h := &blockingACPProbeHarness{started: make(chan struct{}), release: make(chan struct{})}
	h.kind = harness.Kind(id)

	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(h)

	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var listed []wire.ProviderModel
	for _, p := range result.Providers {
		if p.ID == id {
			listed = p.Models
		}
	}
	if len(listed) != 1 || listed[0].ID != "default" {
		t.Fatalf("探测落地前应是占位行: %+v", listed)
	}

	select {
	case <-h.started:
	case <-time.After(2 * time.Second):
		t.Fatal("首次列出供应商没有起后台探测")
	}
	close(h.release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rows := acpCatalogSnapshot(id); len(rows) == 1 && rows[0].ID == "agent-model" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("后台探测没有写入目录: %+v", acpCatalogSnapshot(id))
}

type blockingACPProbeHarness struct {
	customMetaHarness
	started chan struct{}
	release chan struct{}
}

func (h *blockingACPProbeHarness) ProbeModels(context.Context) ([]acp.ProbedModel, error) {
	select {
	case <-h.started:
	default:
		close(h.started)
	}
	<-h.release
	return []acp.ProbedModel{{ID: "agent-model", Name: "Agent Model", Current: true}}, nil
}

type vibeACPTestHarness struct{ customMetaHarness }

func (h *vibeACPTestHarness) ProbeModels(context.Context) ([]acp.ProbedModel, error) {
	return []acp.ProbedModel{
		{
			ID:            "vibe-fast",
			Name:          "Vibe Fast",
			Efforts:       []string{"low", "high"},
			DefaultEffort: "high",
			Current:       true,
		},
		{
			ID:   "vibe-pro",
			Name: "Vibe Pro",
		},
	}, nil
}

// 探测还没落地时目录要保持占位行，不能是空数组：空目录会让 UI 的目录补拉一直判为未就绪。
// 内置 mcode provider 恒为占位行，就是这种情况。
func TestListProvidersKeepsPlaceholderWhileACPProbePending(t *testing.T) {
	const id = "acme-placeholder"
	harness.RegisterCLICatalogProvider(id)
	acpCatalogs.Delete(id)
	t.Cleanup(func() {
		acpCatalogs.Delete(id)
		harness.UnregisterCLICatalogProvider(id)
	})

	h := &blockingACPProbeHarness{started: make(chan struct{}), release: make(chan struct{})}
	h.kind = harness.Kind(id)

	hub := NewStreamHub(StreamHubOptions{})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.RegisterHarness(h)

	result, err := backend.ListProviders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range result.Providers {
		if p.ID != id {
			continue
		}
		if len(p.Models) != 1 || p.Models[0].ID != "default" {
			t.Fatalf("探测未落地时应保留占位行，实际 %+v", p.Models)
		}
		close(h.release)
		return
	}
	t.Fatalf("供应商列表里没有 %s", id)
}
