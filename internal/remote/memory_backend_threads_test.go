package remote

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mcode/internal/remote/wire"
)

func TestAddProjectPathCaseInsensitiveOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only case-insensitive project path test")
	}

	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	tempDir := t.TempDir()

	p1, err := backend.AddProjectPath(ctx, tempDir)
	if err != nil {
		t.Fatalf("AddProjectPath failed: %v", err)
	}

	altPath := filepath.ToSlash(tempDir)
	if len(altPath) >= 2 && altPath[1] == ':' {
		altPath = strings.ToLower(altPath[:1]) + altPath[1:]
	}

	p2, err := backend.AddProjectPath(ctx, altPath)
	if err != nil {
		t.Fatalf("AddProjectPath(%q) failed: %v", altPath, err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected deduplicated project ID %q, got %q", p1.ID, p2.ID)
	}

	list, err := backend.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(list.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(list.Projects))
	}
}

func TestAddProjectPathDedup(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	tempDir := t.TempDir()

	p1, err := backend.AddProjectPath(ctx, tempDir)
	if err != nil {
		t.Fatalf("AddProjectPath failed: %v", err)
	}

	p2, err := backend.AddProjectPath(ctx, tempDir)
	if err != nil {
		t.Fatalf("AddProjectPath second time failed: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected deduplicated project ID %q, got %q", p1.ID, p2.ID)
	}

	trailingSepPath := filepath.Clean(tempDir) + string(filepath.Separator)
	p3, err := backend.AddProjectPath(ctx, trailingSepPath)
	if err != nil {
		t.Fatalf("AddProjectPath(%q) failed: %v", trailingSepPath, err)
	}
	if p3.ID != p1.ID {
		t.Fatalf("expected deduplicated project ID %q for trailing separator path, got %q", p1.ID, p3.ID)
	}

	list, err := backend.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(list.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(list.Projects))
	}
}

func TestAddProjectPathConcurrentSamePath(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	tempDir := t.TempDir()

	const workers = 50
	ids := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			proj, err := backend.AddProjectPath(ctx, tempDir)
			ids[idx] = proj.ID
			errs[idx] = err
		}(i)
	}

	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d AddProjectPath failed: %v", i, errs[i])
		}
		if ids[i] == "" {
			t.Fatalf("goroutine %d returned empty project ID", i)
		}
		if ids[i] != ids[0] {
			t.Fatalf("goroutine %d returned ID %q, expected %q", i, ids[i], ids[0])
		}
	}

	list, err := backend.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	cleanDir := filepath.Clean(tempDir)
	matched := 0
	for _, p := range list.Projects {
		if sameProjectPath(p.Path, cleanDir) {
			matched++
		}
	}
	if matched != 1 {
		t.Fatalf("expected 1 project with path %q, got %d (total %d)", cleanDir, matched, len(list.Projects))
	}
}

func TestListProjectsOrdersByActivityAndReportsCounts(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	ctx := context.Background()
	backend.AddProject(wire.ProjectSummary{ID: "p-alpha", Name: "alpha", Path: "/tmp/alpha"})
	backend.AddProject(wire.ProjectSummary{ID: "p-recent", Name: "zeta-recent", Path: "/tmp/zeta-recent"})
	backend.AddProject(wire.ProjectSummary{ID: "p-running", Name: "mid-running", Path: "/tmp/mid-running"})
	backend.AddProject(wire.ProjectSummary{ID: "p-attention", Name: "omega-attention", Path: "/tmp/omega-attention"})

	msgRecent := "2026-12-31T10:00:00Z"
	msgOlder := "2026-12-31T08:00:00Z"
	msgArchived := "2026-12-31T12:00:00Z"
	parentID := "t-parent"

	backend.AddThread(wire.ThreadSummary{
		ID:                "t-archived",
		ProjectID:         "p-alpha",
		IsArchived:        true,
		IsRunning:         true,
		Attention:         "approval",
		UpdatedAt:         msgArchived,
		LastUserMessageAt: &msgArchived,
	}, nil)
	backend.AddThread(wire.ThreadSummary{
		ID:                "t-helper",
		ProjectID:         "p-alpha",
		IsHelper:          true,
		ParentThreadID:    &parentID,
		IsRunning:         true,
		UpdatedAt:         msgArchived,
		LastUserMessageAt: &msgArchived,
	}, nil)
	backend.AddThread(wire.ThreadSummary{
		ID:                "t-recent",
		ProjectID:         "p-recent",
		UpdatedAt:         msgOlder,
		LastUserMessageAt: &msgRecent,
	}, nil)
	backend.AddThread(wire.ThreadSummary{
		ID:        "t-running",
		ProjectID: "p-running",
		UpdatedAt: msgOlder,
	}, nil)
	backend.mu.Lock()
	backend.threads["t-running"].runTurnID = "turn-1"
	backend.mu.Unlock()
	backend.AddThread(wire.ThreadSummary{
		ID:        "t-attention",
		ProjectID: "p-attention",
		Attention: "approval",
		UpdatedAt: msgOlder,
	}, nil)

	list, err := backend.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(list.Projects) != 4 {
		t.Fatalf("expected 4 projects, got %d", len(list.Projects))
	}

	gotOrder := []string{list.Projects[0].ID, list.Projects[1].ID, list.Projects[2].ID, list.Projects[3].ID}
	wantOrder := []string{"p-attention", "p-running", "p-recent", "p-alpha"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("order = %v, want %v", gotOrder, wantOrder)
		}
	}

	if list.Projects[0].AttentionCount != 1 || list.Projects[0].RunningCount != 0 {
		t.Fatalf("p-attention counts = (%d,%d), want (1,0)", list.Projects[0].AttentionCount, list.Projects[0].RunningCount)
	}
	if list.Projects[1].RunningCount != 1 || list.Projects[1].AttentionCount != 0 {
		t.Fatalf("p-running counts = (%d,%d), want (0,1)", list.Projects[1].AttentionCount, list.Projects[1].RunningCount)
	}
	if list.Projects[2].LastActivityAt != msgRecent {
		t.Fatalf("p-recent LastActivityAt = %q, want %q", list.Projects[2].LastActivityAt, msgRecent)
	}
	if list.Projects[3].AttentionCount != 0 || list.Projects[3].RunningCount != 0 || list.Projects[3].LastActivityAt != "" {
		t.Fatalf("p-alpha should ignore archived and helper threads, got %+v", list.Projects[3])
	}
}
