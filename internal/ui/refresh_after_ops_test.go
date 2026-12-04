package mcodeui

import (
	"context"
	"sync"
	"testing"
	"time"
)

type refreshTrackingClient struct {
	*FakeClient
	mu               sync.Mutex
	automationsCalls int
}

func (c *refreshTrackingClient) Automations(ctx context.Context, projectID string) ([]Automation, error) {
	c.mu.Lock()
	c.automationsCalls++
	c.mu.Unlock()
	return c.FakeClient.Automations(ctx, projectID)
}

func (c *refreshTrackingClient) automationsCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.automationsCalls
}

func pollUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !cond() {
		t.Fatalf("等待超时: %s", desc)
	}
}

// TestRunAutomationNowRefreshesList 验证手动运行自动化完成后重新拉取列表并更新本地状态。
func TestRunAutomationNowRefreshesList(t *testing.T) {
	client := &refreshTrackingClient{FakeClient: NewFakeClient()}
	auto := testAutomation("auto-1", "p1")
	auto.LastRunStatus = ""
	client.SetAutomations([]Automation{auto})

	tt, s := newWorkspaceTester(t, client, "automations")
	waitFor(t, tt, func() bool { return hasText(tt, auto.Name) })
	if err := tt.Click(auto.Name); err != nil {
		t.Fatal(err)
	}
	as := getAutomationState(s)
	waitFor(t, tt, func() bool {
		automationMu.Lock()
		defer automationMu.Unlock()
		return !as.loading && len(as.autos) == 1
	})

	beforeCalls := client.automationsCount()
	updated := auto
	updated.LastRunStatus = "succeeded"
	client.SetAutomations([]Automation{updated})

	s.runAutomationNow(auto.ID)

	waitFor(t, tt, func() bool {
		if client.automationsCount() <= beforeCalls {
			return false
		}
		automationMu.Lock()
		defer automationMu.Unlock()
		return len(as.autos) == 1 && as.autos[0].LastRunStatus == "succeeded"
	})
}

// TestKanbanChangeInvalidatesFooterBadge 验证看板变更使底栏角标缓存失效并立即刷新为最新计数。
func TestKanbanChangeInvalidatesFooterBadge(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks: []KanbanTask{
			{ID: "k1", ProjectID: "p1", Column: "review"},
		},
	})
	s := newChatState(fake)
	t.Cleanup(s.close)

	refreshKanbanBadge(s)
	st := getSidebarFooterState(s)
	var firstFetchedAt time.Time
	pollUntil(t, 3*time.Second, "首次角标加载完成", func() bool {
		sidebarFooterMu.Lock()
		defer sidebarFooterMu.Unlock()
		if st.kanbanLoading || st.kanbanFetchedAt.IsZero() {
			return false
		}
		firstFetchedAt = st.kanbanFetchedAt
		return st.kanbanReviewCount == 1
	})

	callsBefore := fake.KanbanBoardCalls()
	if callsBefore != 1 {
		t.Fatalf("首次 KanbanBoard 调用次数 = %d, want 1", callsBefore)
	}

	fake.SetKanbanBoard(KanbanBoard{
		Revision: 2,
		Tasks: []KanbanTask{
			{ID: "k1", ProjectID: "p1", Column: "review"},
			{ID: "k2", ProjectID: "p1", Column: "review"},
			{ID: "k3", ProjectID: "p1", Column: "todo", CanReview: true},
		},
	})

	s.refreshKanban()

	pollUntil(t, 3*time.Second, "看板刷新后底栏角标更新", func() bool {
		if fake.KanbanBoardCalls() <= callsBefore {
			return false
		}
		sidebarFooterMu.Lock()
		defer sidebarFooterMu.Unlock()
		return !st.kanbanLoading && !st.kanbanFetchedAt.IsZero() &&
			st.kanbanFetchedAt.After(firstFetchedAt) &&
			st.kanbanReviewCount == 3
	})
}
