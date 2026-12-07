package app

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"mcode/internal/remote"
	"mcode/internal/remote/wire"
	"mcode/internal/testenv"
)

// TestDeleteLeadSessionNotifiesUIOfRemovedBees 复现「删除主会话后侧边栏残留子代理」：
// 后端删除主会话时会先对主会话触发删除钩子（清空排队并停子代理，会推一帧编排状态），
// 随后按从叶子到根移除线程并只对其余子会话触发删除钩子，前端若只靠 threads.changed
// 清列表就会先看到这些子代理变成普通会话；且被删子代理从未出现在客户端的会话列表里，
// 收到删除通知也清不掉它们。这里断言主会话先触发钩子且删除通知带上了全部被删线程号。
func TestDeleteLeadSessionNotifiesUIOfRemovedBees(t *testing.T) {
	testenv.TempHome(t)
	ctx := context.Background()
	hub := remote.NewStreamHub(remote.StreamHubOptions{})
	defer hub.Close()
	backend := remote.NewMemoryBackend(hub)
	defer backend.Close()
	// 生产装配把 threads.changed 的删除通知转给客户端订阅者（见 SetupApp），这里照搬。
	client := NewClient(backend)
	backend.AddThreadsChangedListener(func(tc wire.ThreadsChanged) {
		if len(tc.RemovedThreadIDs) > 0 {
			client.notifyThreadsRemoved(tc.RemovedThreadIDs)
		}
	})
	backend.AddProject(wire.ProjectSummary{ID: "p1", Name: "P1"})

	var notified []string
	stop := client.WatchThreadsChanged(func(ids []string) {
		notified = append(notified, ids...)
	})
	defer stop()
	// 生产装配在 SetThreadDeletedHook 里先对主会话触发清理再停子代理（会推一帧编排状态），随后由后端广播删除通知。
	var hookOrder []string
	backend.SetThreadDeletedHook(func(_ context.Context, threadID string) {
		hookOrder = append(hookOrder, threadID)
	})

	lead, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread lead: %v", err)
	}
	bee, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread bee: %v", err)
	}
	backend.SetThreadRelation(bee.ThreadID, lead.ThreadID, true)

	if err := client.DeleteThread(lead.ThreadID); err != nil {
		t.Fatalf("DeleteThread: %v", err)
	}

	if len(hookOrder) != 2 || hookOrder[0] != lead.ThreadID {
		t.Fatalf("删除钩子应先处理主会话且共调用 2 次，实际 %v", hookOrder)
	}
	gotHookSet := slices.Clone(hookOrder)
	slices.Sort(gotHookSet)
	wantHookSet := []string{lead.ThreadID, bee.ThreadID}
	slices.Sort(wantHookSet)
	if !slices.Equal(gotHookSet, wantHookSet) {
		t.Fatalf("删除钩子应覆盖主子会话且每个线程只出现一次，got=%v want=%v", hookOrder, wantHookSet)
	}
	gotNotified := slices.Clone(notified)
	slices.Sort(gotNotified)
	if !slices.Equal(gotNotified, gotHookSet) {
		t.Fatalf("删除通知应包含钩子处理过的全部线程号，notified=%v hookOrder=%v", notified, hookOrder)
	}
}

func TestThreadsRemovedReachUIAfterDispatcherStarts(t *testing.T) {
	testenv.TempHome(t)
	ctx := context.Background()
	hub := remote.NewStreamHub(remote.StreamHubOptions{})
	defer hub.Close()
	backend := remote.NewMemoryBackend(hub)
	defer backend.Close()

	client := NewClient(backend)
	backend.AddThreadsChangedListener(func(tc wire.ThreadsChanged) {
		if len(tc.RemovedThreadIDs) > 0 {
			client.notifyThreadsRemoved(tc.RemovedThreadIDs)
		}
	})
	backend.AddProject(wire.ProjectSummary{ID: "p1", Name: "P1"})

	var notified []string
	stop := client.WatchThreadsChanged(func(ids []string) {
		notified = append(notified, ids...)
	})
	defer stop()

	th1, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread th1: %v", err)
	}
	th2, err := backend.CreateThread(ctx, wire.ThreadCreateParams{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("CreateThread th2: %v", err)
	}

	d := remote.NewDispatcher(nil, backend)
	if err := client.DeleteThread(th1.ThreadID); err != nil {
		t.Fatalf("DeleteThread th1: %v", err)
	}
	if !reflect.DeepEqual(notified, []string{th1.ThreadID}) {
		t.Fatalf("dispatcher 启动后删除通知未送达订阅者，got=%v want=%v", notified, []string{th1.ThreadID})
	}

	d.Close()
	if err := client.DeleteThread(th2.ThreadID); err != nil {
		t.Fatalf("DeleteThread th2: %v", err)
	}
	want := []string{th1.ThreadID, th2.ThreadID}
	if !reflect.DeepEqual(notified, want) {
		t.Fatalf("dispatcher 关闭后删除通知未送达订阅者，got=%v want=%v", notified, want)
	}
}
