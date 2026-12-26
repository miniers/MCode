package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"mcode/internal/kanban"
	"mcode/internal/remote"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
)

type wsRPCMessage struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *wire.RPCError  `json:"error"`
}

func dialAndPairRemoteWS(t *testing.T, rs *RemoteService) (*websocket.Conn, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	conn, _, err := websocket.Dial(ctx, "ws://"+rs.Status().ListenAddr+"/ws", nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })

	pair, err := rs.Pairing(false)
	if err != nil {
		t.Fatalf("Pairing failed: %v", err)
	}
	resp, _ := callRemoteWS(t, ctx, conn, 1, "session.pair", map[string]string{"token": pair.ShortCode})
	if resp.Error != nil {
		t.Fatalf("session.pair failed: %+v", resp.Error)
	}
	return conn, ctx
}

func callRemoteWS(t *testing.T, ctx context.Context, conn *websocket.Conn, id int, method string, params any) (wsRPCMessage, []wsRPCMessage) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatalf("marshal %s failed: %v", method, err)
	}
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write %s failed: %v", method, err)
	}
	var notifications []wsRPCMessage
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read response for %s failed: %v", method, err)
		}
		var msg wsRPCMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatalf("unmarshal ws message failed: %v", err)
		}
		if msg.ID != nil && *msg.ID == id {
			return msg, notifications
		}
		notifications = append(notifications, msg)
	}
}

func waitWSNotification(t *testing.T, ctx context.Context, conn *websocket.Conn, buffered []wsRPCMessage, method string) wire.KanbanBoard {
	t.Helper()
	check := func(msg wsRPCMessage) (wire.KanbanBoard, bool) {
		if msg.ID != nil || msg.Method != method {
			return wire.KanbanBoard{}, false
		}
		var board wire.KanbanBoard
		if err := json.Unmarshal(msg.Params, &board); err != nil {
			t.Fatalf("unmarshal %s params failed: %v", method, err)
		}
		return board, true
	}
	for _, msg := range buffered {
		if board, ok := check(msg); ok {
			return board
		}
	}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("wait notification %s failed: %v", method, err)
		}
		var msg wsRPCMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatalf("unmarshal notification failed: %v", err)
		}
		if board, ok := check(msg); ok {
			return board
		}
	}
}

func TestRemoteServiceKanbanWired(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	db, err := store.OpenTestPath(filepath.Join(dataDir, "mcode.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	backend := remote.NewMemoryBackend(nil)
	t.Cleanup(backend.Close)
	if err := backend.AttachStore(ctx, db); err != nil {
		t.Fatalf("AttachStore failed: %v", err)
	}

	projectID := "33333333-3333-3333-3333-333333333333"
	backend.AddProject(wire.ProjectSummary{
		ID:   projectID,
		Name: "TestProject",
		Path: filepath.Join(dataDir, "project"),
	})

	kanbanSvc := kanban.NewService(kanban.Options{
		Store:    db,
		Projects: backend,
	})
	t.Cleanup(kanbanSvc.Close)

	client := NewClient(backend)
	client.SetKanban(kanbanSvc)
	kanbanSvc.SetOnChange(client.notifyKanbanChanged)

	var desktopChanges atomic.Int32
	stopDesktop := client.WatchKanban(func() {
		desktopChanges.Add(1)
	})
	t.Cleanup(stopDesktop)

	rs := NewRemoteService(dataDir, backend)
	rs.SetKanban(kanbanSvc)
	rs.SetKanbanWatcher(client.WatchKanban)
	t.Cleanup(func() { _ = rs.Stop(context.Background()) })

	if err := rs.Start("127.0.0.1:0", nil); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	conn, wsCtx := dialAndPairRemoteWS(t, rs)

	// 1. 看板服务已注入：桌面端建任务后，移动任务的远程请求能执行并推送看板
	task, err := client.CreateTask(ctx, projectID, "Remote Task", "")
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	waitWSNotification(t, wsCtx, conn, nil, "kanban.taskUpdated")
	moveResp, notifs := callRemoteWS(t, wsCtx, conn, 2, "kanban.moveTask", map[string]any{
		"taskID":           task.ID,
		"status":           "in_progress",
		"expectedRevision": 1,
		"actionID":         "44444444-4444-4444-4444-444444444444",
	})
	if moveResp.Error != nil {
		t.Fatalf("kanban.moveTask failed: %+v", moveResp.Error)
	}
	boardNotif := waitWSNotification(t, wsCtx, conn, notifs, "kanban.taskUpdated")
	if len(boardNotif.Tasks) != 1 || boardNotif.Tasks[0].Title != "Remote Task" {
		t.Fatalf("unexpected kanban.taskUpdated tasks: %+v", boardNotif.Tasks)
	}
	if desktopChanges.Load() < 1 {
		t.Fatalf("expected desktop watcher called at least once, got %d", desktopChanges.Load())
	}

	// 2. goals.* 共用同一注入点，返回资源不存在而非 kanban service unavailable
	goalResp, _ := callRemoteWS(t, wsCtx, conn, 3, "goals.start", map[string]any{
		"goalID":           "55555555-5555-5555-5555-555555555555",
		"expectedRevision": 1,
		"actionID":         "66666666-6666-6666-6666-666666666666",
	})
	if goalResp.Error == nil || goalResp.Error.Code != wire.ErrCodeResourceNotFound {
		t.Fatalf("expected ErrCodeResourceNotFound for missing goal, got %+v", goalResp.Error)
	}

	// 3. 桌面端触发看板变更时，远程通知与桌面回调均触发
	beforeDesktop := desktopChanges.Load()
	if _, err := client.CreateTask(ctx, projectID, "Desktop Task", ""); err != nil {
		t.Fatalf("client.CreateTask failed: %v", err)
	}
	boardAfterDesktop := waitWSNotification(t, wsCtx, conn, nil, "kanban.taskUpdated")
	if len(boardAfterDesktop.Tasks) != 2 {
		t.Fatalf("expected 2 tasks in kanban.taskUpdated, got %d", len(boardAfterDesktop.Tasks))
	}
	if desktopChanges.Load() <= beforeDesktop {
		t.Fatalf("expected desktop watcher incremented after CreateTask")
	}

	// 4. 停止并重启后，旧 dispatcher 不再被引用，新 dispatcher 正常收到看板变更
	rs.mu.Lock()
	oldDispatcher := rs.dispatcher
	rs.mu.Unlock()
	if oldDispatcher == nil {
		t.Fatal("expected non-nil dispatcher while running")
	}

	_ = conn.Close(websocket.StatusNormalClosure, "")
	if err := rs.Stop(context.Background()); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	rs.mu.Lock()
	stoppedDispatcher := rs.dispatcher
	rs.mu.Unlock()
	if stoppedDispatcher != nil {
		t.Fatal("expected nil dispatcher after Stop")
	}

	beforeStopped := desktopChanges.Load()
	if _, err := client.CreateTask(ctx, projectID, "While Stopped", ""); err != nil {
		t.Fatalf("CreateTask while stopped failed: %v", err)
	}
	if desktopChanges.Load() <= beforeStopped {
		t.Fatal("expected desktop watcher still called while remote stopped")
	}

	if err := rs.Start("127.0.0.1:0", nil); err != nil {
		t.Fatalf("restart failed: %v", err)
	}
	rs.mu.Lock()
	newDispatcher := rs.dispatcher
	rs.mu.Unlock()
	if newDispatcher == nil || newDispatcher == oldDispatcher {
		t.Fatal("expected a new dispatcher instance after restart")
	}

	conn2, wsCtx2 := dialAndPairRemoteWS(t, rs)
	if _, err := client.CreateTask(ctx, projectID, "After Restart", ""); err != nil {
		t.Fatalf("CreateTask after restart failed: %v", err)
	}
	boardAfterRestart := waitWSNotification(t, wsCtx2, conn2, nil, "kanban.taskUpdated")
	if len(boardAfterRestart.Tasks) != 4 {
		t.Fatalf("expected 4 tasks in kanban.taskUpdated after restart, got %d", len(boardAfterRestart.Tasks))
	}
}
