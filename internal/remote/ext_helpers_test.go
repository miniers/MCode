package remote

import (
	"encoding/json"
	"testing"
	"time"

	"mcode/internal/remote/wire"
)

type extRecordingConn struct {
	info          ClientInfo
	notifications []extRecordedNotification
}

type extRecordedNotification struct {
	method string
	params any
}

func (c *extRecordingConn) Info() ClientInfo { return c.info }

func (c *extRecordingConn) MarkAuthenticated(deviceID, label string) {
	c.info.Authenticated = true
	c.info.DeviceID = deviceID
	c.info.Label = label
}

func (c *extRecordingConn) Notify(method string, params any) error {
	c.notifications = append(c.notifications, extRecordedNotification{method: method, params: params})
	return nil
}

func (c *extRecordingConn) Close() error { return nil }

// newExtTestBackendWithProject 造一个带项目的 MemoryBackend，返回后端与项目摘要。
// newExtTestBackendWithProject 造一个带项目的 MemoryBackend，返回后端与项目摘要。
func newExtTestBackendWithProject(t *testing.T) (*MemoryBackend, wire.ProjectSummary) {
	t.Helper()
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	t.Cleanup(hub.Close)
	backend := NewMemoryBackend(hub)
	t.Cleanup(backend.Close)
	backend.SetDataDir(t.TempDir())

	project := wire.ProjectSummary{ID: newUUID(), Name: "proj", Path: t.TempDir()}
	backend.AddProject(project)
	return backend, project
}

// newExtTestDispatcher 用真实 MemoryBackend 构造 Dispatcher，并挂一个已认证的录制连接。
func newExtTestDispatcher(t *testing.T, backend *MemoryBackend) (*Dispatcher, *extRecordingConn) {
	t.Helper()
	d := NewDispatcher(&fakeAuth{}, backend)
	rec := &extRecordingConn{info: ClientInfo{Authenticated: true, DeviceID: "d-1"}}
	d.addAuthedConn(rec)
	t.Cleanup(func() { d.RemoveConn(rec) })
	return d, rec
}

// newExtTestBackend 造一个空的 MemoryBackend：hub 定时器放大到形同关闭，
// 数据目录指向临时目录，避免测试写到真实 profile。
func newExtTestBackend(t *testing.T) *MemoryBackend {
	t.Helper()
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	t.Cleanup(hub.Close)
	backend := NewMemoryBackend(hub)
	t.Cleanup(backend.Close)
	backend.SetDataDir(t.TempDir())
	return backend
}

// extTestCall 发一条扩展方法请求并返回解码后的响应。
func extTestCall(t *testing.T, d *Dispatcher, conn Conn, method string, params any) (wire.Response, json.RawMessage) {
	t.Helper()
	rawParams, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  json.RawMessage(rawParams),
		"id":      1,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	resp := callExtension(t, d, conn, string(req))
	if resp.Result == nil {
		return resp, nil
	}
	rawResult, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	return resp, rawResult
}

// newExtTestConn 构造一个使用指定后端的 Dispatcher。
func newExtTestConn(backend Backend) (*Dispatcher, Conn) {
	return NewDispatcher(&fakeAuth{}, backend), &fakeConn{info: ClientInfo{Authenticated: true, DeviceID: "d-ext"}}
}

// extTestResult 把扩展方法的成功结果解码为目标类型。
func extTestResult(t *testing.T, resp wire.Response, v any) {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("unmarshal result: %v (raw=%s)", err, raw)
	}
}

const (
	extTestThreadID = "22222222-2222-2222-2222-222222222222"
	extTestTurnID   = "33333333-3333-3333-3333-333333333333"
)
