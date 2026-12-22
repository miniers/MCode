package remote

import (
	"context"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"
)

// slowRPCHandler 以方法名作为响应内容；"auth" 帧把连接标记为已认证。
type slowRPCHandler struct {
	handle  func(ctx context.Context, method string)
	conns   chan *wsConn
	removed chan struct{}
}

func (h *slowRPCHandler) Handle(ctx context.Context, c Conn, raw []byte) []byte {
	method := gjson.GetBytes(raw, "method").String()
	if method == "auth" {
		c.MarkAuthenticated("device", "label")
		h.conns <- c.(*wsConn)
	} else {
		h.handle(ctx, method)
	}
	return []byte(method)
}

func (h *slowRPCHandler) RemoveConn(Conn) { close(h.removed) }

type slowRPCClient struct {
	t    *testing.T
	ctx  context.Context
	ws   *websocket.Conn
	conn *wsConn
}

func newSlowRPCClient(t *testing.T, h *slowRPCHandler) *slowRPCClient {
	t.Helper()
	h.conns = make(chan *wsConn, 1)
	h.removed = make(chan struct{})
	ts := httptest.NewServer(NewServer(ServerOptions{
		Handler:      h,
		Assets:       testAssets,
		Entry:        EntryLAN,
		AllowedHosts: []string{"127.0.0.1", "localhost"},
	}))
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	ws, _, err := websocket.Dial(ctx, strings.Replace(ts.URL, "http://", "ws://", 1)+"/ws", nil)
	if err != nil {
		t.Fatalf("websocket Dial failed: %v", err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })

	c := &slowRPCClient{t: t, ctx: ctx, ws: ws}
	c.send("auth")
	c.expect("auth")
	c.conn = <-h.conns
	return c
}

func (c *slowRPCClient) send(method string) {
	c.t.Helper()
	if err := c.ws.Write(c.ctx, websocket.MessageText, []byte(`{"method":"`+method+`"}`)); err != nil {
		c.t.Fatalf("ws Write %s failed: %v", method, err)
	}
}

func (c *slowRPCClient) expect(want string) {
	c.t.Helper()
	_, got, err := c.ws.Read(c.ctx)
	if err != nil || string(got) != want {
		c.t.Fatalf("response = %q, %v; want %q", got, err, want)
	}
}

func recvWithin[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting on channel")
		panic("unreachable")
	}
}

func TestServer_SlowGitDoesNotBlockInterrupt(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	c := newSlowRPCClient(t, &slowRPCHandler{handle: func(_ context.Context, method string) {
		if method == "git.push" {
			close(started)
			<-release
		}
	}})

	c.send("git.push")
	recvWithin(t, started)
	c.send("threads.interrupt")
	c.expect("threads.interrupt")
	close(release)
	c.expect("git.push")
}

func TestServer_GitRequestsStayOrdered(t *testing.T) {
	events, release := make(chan string, 8), make(chan struct{})
	c := newSlowRPCClient(t, &slowRPCHandler{handle: func(_ context.Context, method string) {
		if method == "threads.interrupt" {
			return
		}
		events <- "start " + method
		if method == "git.push" {
			<-release
		}
		events <- "end " + method
	}})

	c.send("git.push")
	c.send("git.status.entries")
	// 读循环回了后发的请求，说明 status 已经入队。
	c.send("threads.interrupt")
	c.expect("threads.interrupt")
	if got := recvWithin(t, events); got != "start git.push" {
		t.Fatalf("first event = %q", got)
	}
	if n := len(c.conn.gitCh); n != 1 {
		t.Fatalf("queued git requests = %d, want 1", n)
	}
	close(release)
	c.expect("git.push")
	c.expect("git.status.entries")
	for _, want := range []string{"end git.push", "start git.status.entries", "end git.status.entries"} {
		if got := recvWithin(t, events); got != want {
			t.Fatalf("event = %q, want %q", got, want)
		}
	}
}

func TestServer_RunningGitSurvivesDisconnect(t *testing.T) {
	started, release := make(chan context.Context, 1), make(chan struct{})
	queuedRan := make(chan struct{}, 1)
	h := &slowRPCHandler{handle: func(ctx context.Context, method string) {
		switch method {
		case "git.push":
			started <- ctx
			<-release
		case "git.pull":
			queuedRan <- struct{}{}
		}
	}}
	c := newSlowRPCClient(t, h)

	c.send("git.push")
	jobCtx := recvWithin(t, started)
	c.send("git.pull")
	c.send("threads.interrupt")
	c.expect("threads.interrupt")
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
	// RemoveConn 在 Close 的最后调用，此时连接的 ctx 已经取消。
	recvWithin(t, h.removed)
	if err := jobCtx.Err(); err != nil {
		t.Fatalf("running git ctx canceled by disconnect: %v", err)
	}
	if _, ok := jobCtx.Deadline(); !ok {
		t.Fatal("running git ctx has no deadline")
	}
	close(release)
	recvWithin(t, c.conn.gitDone)
	if len(queuedRan) != 0 {
		t.Fatal("queued git request ran after disconnect")
	}
}

// 读循环阻塞在满队列上时，关闭连接仍要能让它和 git 协程退出。
func TestServer_FullGitQueueUnblocksOnClose(t *testing.T) {
	started, release := make(chan struct{}, gitQueueSize+2), make(chan struct{})
	h := &slowRPCHandler{handle: func(context.Context, string) {
		started <- struct{}{}
		<-release
	}}
	c := newSlowRPCClient(t, h)

	c.send("git.push")
	recvWithin(t, started)
	for range gitQueueSize + 1 {
		c.send("git.fetch")
	}
	for len(c.conn.gitCh) < gitQueueSize {
		if c.ctx.Err() != nil {
			t.Fatal("git queue never filled")
		}
		runtime.Gosched()
	}
	_ = c.ws.CloseNow()
	_ = c.conn.Close()
	recvWithin(t, h.removed)
	close(release)
	recvWithin(t, c.conn.gitDone)
	if len(started) != 0 {
		t.Fatal("queued git request ran after close")
	}
}

func TestServer_GitHandlerPanicClosesConn(t *testing.T) {
	h := &slowRPCHandler{handle: func(context.Context, string) { panic("boom") }}
	c := newSlowRPCClient(t, h)

	c.send("git.push")
	_, _, err := c.ws.Read(c.ctx)
	if websocket.CloseStatus(err) != websocket.StatusInternalError {
		t.Fatalf("read error = %v, want internal error close", err)
	}
	recvWithin(t, h.removed)
	recvWithin(t, c.conn.gitDone)
}
