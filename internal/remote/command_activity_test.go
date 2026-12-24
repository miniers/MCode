package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mcode/internal/harness"
	"mcode/internal/procs"
	"mcode/internal/remote/wire"
)

// activityRooter 模拟内置引擎：根就是命令进程，并自行终止进程组。
type activityRooter struct {
	mockHarness
	roots   []int
	killed  []int
	killErr error
}

func (h *activityRooter) ProcessRootPIDs(string) []int { return h.roots }
func (h *activityRooter) KillRunningCommands(_ string, pids []int, _ time.Duration) (int, error) {
	h.killed = pids
	return len(pids), h.killErr
}

// agentRooter 模拟外部 CLI：根是 agent 进程，命令是它的后代。
type agentRooter struct {
	mockHarness
	roots []int
}

func (h *agentRooter) ProcessRootPIDs(string) []int { return h.roots }

func activityMessage(id, tool, status string, started time.Time) wire.ThreadMessage {
	turn := "active"
	return wire.ThreadMessage{ID: id, Role: "tool", ToolName: &tool, ToolStatus: &status, TurnID: &turn, CreatedAt: started.Format(time.RFC3339Nano)}
}

func activityBackend(t *testing.T, roots []int, messages []wire.ThreadMessage) *MemoryBackend {
	t.Helper()
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	t.Cleanup(hub.Close)
	b := NewMemoryBackend(hub)
	t.Cleanup(b.Close)
	b.SetHarness(&activityRooter{roots: roots}, t.TempDir(), harness.ModeAgent)
	b.AddThread(wire.ThreadSummary{ID: "activity", Provider: "mock"}, messages)
	b.mu.Lock()
	b.threads["activity"].runTurnID = "active"
	b.mu.Unlock()
	return b
}

func replaceActivitySnapshot(t *testing.T, snapshot func() ([]procs.Proc, error)) {
	t.Helper()
	previous := procSnapshot
	procSnapshot = snapshot
	t.Cleanup(func() { procSnapshot = previous })
}

func TestRunningCommandActivityConcurrentCommands(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	messages := []wire.ThreadMessage{
		activityMessage("second", "mcp__terminal__exec_command", "running", started.Add(10*time.Second)),
		activityMessage("first", "Bash", "running", started),
		activityMessage("read", "Read", "running", started.Add(20*time.Second)),
		activityMessage("done", "Bash", "completed", started.Add(20*time.Second)),
		activityMessage("background", "Bash", "background", started.Add(20*time.Second)),
		activityMessage("stale", "Bash", "running", started.Add(20*time.Second)),
	}
	oldTurn := "old"
	messages[len(messages)-1].TurnID = &oldTurn
	table := []procs.Proc{
		{PID: 100, StartTime: started.Add(-time.Hour)},
		{PID: 101, PPID: 100, StartTime: started.Add(-time.Minute)},
		{PID: 200, PPID: 100, StartTime: started.Add(-time.Second), CPUTime: time.Second, RSS: 4096, Command: "go test ./..."},
		// 后代晚于第二条消息启动，仍归第一棵树。
		{PID: 201, PPID: 200, StartTime: started.Add(25 * time.Second)},
		{PID: 300, PPID: 100, StartTime: started.Add(8 * time.Second)},
		{PID: 301, PPID: 300, StartTime: started.Add(30 * time.Second)},
		{PID: 400, StartTime: started.Add(-time.Hour)},
		{PID: 401, PPID: 400, StartTime: started.Add(9 * time.Second)},
		{PID: 500, StartTime: started.Add(11 * time.Second)},
		{PID: 501, PPID: 500, StartTime: started.Add(12 * time.Second)},
	}
	b := activityBackend(t, []int{100, 400, 500, 100}, messages)
	calls := 0
	replaceActivitySnapshot(t, func() ([]procs.Proc, error) {
		calls++
		// 采样不能持有 backend 锁。
		if !b.mu.TryLock() {
			t.Fatal("持锁读取进程表")
		}
		b.mu.Unlock()
		return table, nil
	})
	got, err := b.RunningCommandActivity(context.Background(), "activity")
	want := map[string][]procs.Proc{"first": {table[2], table[3]}, "second": {table[4], table[5], table[7], table[8], table[9]}, "background": nil}
	if err != nil || !reflect.DeepEqual(got, want) || calls != 1 {
		t.Fatalf("activity=%+v, err=%v, snapshots=%d; want %+v", got, err, calls, want)
	}
}

// TestRunningCommandActivityMatchesCommandText 验证间隔不足两秒的命令按原文归属进程，不会都算给后一条。
func TestRunningCommandActivityMatchesCommandText(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	message := func(id, key, command string, at time.Time) wire.ThreadMessage {
		msg := activityMessage(id, "Bash", "running", at)
		input, err := json.Marshal(map[string]string{key: command})
		if err != nil {
			t.Fatal(err)
		}
		msg.ToolInput = new(string(input))
		return msg
	}
	messages := []wire.ThreadMessage{
		message("check", "command", "cd /repo && echo '检查'\nbash scripts/check.sh > /tmp/a.log 2>&1; tail -15 /tmp/a.log", started),
		message("codex", "command", `/bin/zsh -lc 'cd /repo && go test ./internal/ui'`, started.Add(300*time.Millisecond)),
		message("agy", "CommandLine", "sleep 50", started.Add(600*time.Millisecond)),
		message("sed", "command", "sleep 5", started.Add(time.Second)),
	}
	table := []procs.Proc{
		{PID: 100, StartTime: started.Add(-time.Hour)},
		// Claude 的外壳用 eval 包住命令，引号重新嵌套，ps 又把换行转义成 \012。
		{PID: 200, PPID: 100, StartTime: started, Command: `/bin/zsh -c source /s.sh && eval 'cd /repo && echo '"'"'检查'"'"'\012bash scripts/check.sh > /tmp/a.log 2>&1; tail -15 /tmp/a.log' < /dev/null && pwd -P`},
		{PID: 201, PPID: 200, StartTime: started.Add(time.Second), Command: "bash scripts/check.sh"},
		// codex 的 zsh 用 exec 换成了末尾那条命令。
		{PID: 300, PPID: 100, StartTime: started, Command: "go test ./internal/ui"},
		{PID: 400, PPID: 100, StartTime: started.Add(time.Second), Command: "/bin/bash -c sleep 50"},
		{PID: 500, PPID: 100, StartTime: started.Add(time.Second), Command: "/bin/bash -c sleep 5"},
	}
	b := activityBackend(t, []int{100}, messages)
	replaceActivitySnapshot(t, func() ([]procs.Proc, error) { return table, nil })
	got, err := b.RunningCommandActivity(context.Background(), "activity")
	want := map[string][]procs.Proc{"check": {table[1], table[2]}, "codex": {table[3]}, "agy": {table[4]}, "sed": {table[5]}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("activity=%+v, err=%v; want %+v", got, err, want)
	}
}

func activityCommandMessage(t *testing.T, id, command, status string, started time.Time) wire.ThreadMessage {
	t.Helper()
	msg := activityMessage(id, "Bash", status, started)
	input, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	msg.ToolInput = new(string(input))
	return msg
}

func TestKillRunningCommandTargets(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	table := []procs.Proc{
		{PID: 200, StartTime: started, Command: "/bin/bash -c make build"},
		{PID: 201, PPID: 200, StartTime: started, Command: "cc main.c"},
		{PID: 300, StartTime: started.Add(time.Second), Command: "/bin/bash -c go test ./..."},
		{PID: 400, StartTime: started.Add(time.Second), Command: "node server.js"},
	}
	message := func(id, command string) wire.ThreadMessage {
		return activityCommandMessage(t, id, command, "running", started)
	}
	build, test := message("build", "make build"), message("test", "go test ./...")
	for _, tc := range []struct {
		name     string
		messages []wire.ThreadMessage
		target   string
		want     []int
		wantErr  bool
	}{
		{"并行时只终止选中的命令及其后代", []wire.ThreadMessage{build, test}, "build", []int{200, 201}, false},
		{"按时间推测的进程不终止", []wire.ThreadMessage{build, message("last", "./serve")}, "last", nil, true},
		{"相同命令并行时无法区分", []wire.ThreadMessage{build, message("again", "make build")}, "again", nil, true},
		{"有命令缺少原文时不确定", []wire.ThreadMessage{build, activityMessage("plain", "Bash", "running", started)}, "build", nil, true},
		{"只有一条命令时按时间归属", []wire.ThreadMessage{message("only", "./serve")}, "only", []int{200, 201, 300, 400}, false},
		{"只有一条命令时可以不传消息", []wire.ThreadMessage{build}, "", []int{200, 201}, false},
		{"多条命令时必须指定消息", []wire.ThreadMessage{build, test}, "", nil, true},
		{"命令已结束", []wire.ThreadMessage{build}, "gone", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := activityBackend(t, nil, tc.messages)
			h := &activityRooter{roots: []int{200, 300, 400}}
			b.SetHarness(h, t.TempDir(), harness.ModeAgent)
			replaceActivitySnapshot(t, func() ([]procs.Proc, error) { return table, nil })
			n, err := b.KillRunningCommand(context.Background(), "activity", tc.target)
			if (err != nil) != tc.wantErr || n != len(tc.want) || !reflect.DeepEqual(h.killed, tc.want) {
				t.Fatalf("n=%d err=%v killed=%v，期望 %v", n, err, h.killed, tc.want)
			}
		})
	}
	t.Run("平台不支持", func(t *testing.T) {
		b := activityBackend(t, nil, []wire.ThreadMessage{build})
		b.SetHarness(&activityRooter{roots: []int{200}, killErr: procs.ErrNotSupported}, t.TempDir(), harness.ModeAgent)
		replaceActivitySnapshot(t, func() ([]procs.Proc, error) { return table, nil })
		if n, err := b.KillRunningCommand(context.Background(), "activity", "build"); n != 0 || err != nil {
			t.Fatalf("n=%d err=%v", n, err)
		}
	})
}

// TestKillRunningCommandKeepsParallelCommand 用真实进程验证终止一条并行命令时，另一条和 agent 自身都继续运行。
func TestKillRunningCommandKeepsParallelCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 进程表没有完整命令行")
	}
	started := time.Now()
	agent := exec.Command("/bin/sh", "-c", "sleep 61 & sleep 62 & wait")
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	running := func() map[string]int {
		table, err := procs.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		found := make(map[string]int)
		for _, p := range table {
			if p.PID == agent.Process.Pid {
				found["agent"] = p.PID
			} else if p.PPID == agent.Process.Pid {
				found[p.Command] = p.PID
			}
		}
		return found
	}
	t.Cleanup(func() {
		for _, pid := range running() {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
		_ = agent.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for len(running()) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	b := activityBackend(t, nil, []wire.ThreadMessage{
		activityCommandMessage(t, "first", "sleep 61", "running", started),
		activityCommandMessage(t, "second", "sleep 62", "running", started),
	})
	b.SetHarness(&agentRooter{roots: []int{agent.Process.Pid}}, t.TempDir(), harness.ModeAgent)
	if n, err := b.KillRunningCommand(context.Background(), "activity", "first"); n != 1 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := running(); got["sleep 61"] != 0 || got["sleep 62"] == 0 || got["agent"] == 0 {
		t.Fatalf("终止后的进程不符: %v", got)
	}
}

func TestRunningCommandActivityIdleBackground(t *testing.T) {
	started := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	messages := []wire.ThreadMessage{
		activityMessage("background", "Bash", "background", started),
		activityMessage("running", "Bash", "running", started.Add(time.Second)),
	}
	b := activityBackend(t, []int{100}, messages)
	b.mu.Lock()
	b.threads["activity"].runTurnID = ""
	b.mu.Unlock()
	table := []procs.Proc{
		{PID: 100, StartTime: started.Add(-time.Hour)},
		{PID: 101, PPID: 100, StartTime: started.Add(time.Second), Command: "sh"},
		{PID: 102, PPID: 101, StartTime: started.Add(2 * time.Second), Command: "sleep"},
	}
	replaceActivitySnapshot(t, func() ([]procs.Proc, error) { return table, nil })
	got, err := b.RunningCommandActivity(context.Background(), "activity")
	want := map[string][]procs.Proc{"background": {table[1], table[2]}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("activity=%+v, err=%v; want %+v", got, err, want)
	}
}

func TestRunningCommandActivityEmptyAndErrors(t *testing.T) {
	started := time.Now()
	for _, tc := range []struct {
		name        string
		idle        bool
		roots       []int
		messages    []wire.ThreadMessage
		snapshotErr error
		wantErr     error
		wantCalls   int
	}{
		{name: "空闲轮次", idle: true},
		{name: "没有命令", roots: []int{1}},
		{name: "没有根", messages: []wire.ThreadMessage{activityMessage("cmd", "Bash", "running", started)}},
		{name: "非法创建时间", roots: []int{1}, messages: []wire.ThreadMessage{{Role: "tool", ToolName: new("Bash"), ToolStatus: new("running"), CreatedAt: "bad"}}},
		{name: "不支持", roots: []int{1}, messages: []wire.ThreadMessage{activityMessage("cmd", "Bash", "running", started)}, snapshotErr: procs.ErrNotSupported, wantCalls: 1},
		{name: "快照失败", roots: []int{1}, messages: []wire.ThreadMessage{activityMessage("cmd", "Bash", "running", started)}, snapshotErr: context.DeadlineExceeded, wantErr: context.DeadlineExceeded, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := activityBackend(t, tc.roots, tc.messages)
			if tc.idle {
				b.mu.Lock()
				b.threads["activity"].runTurnID = ""
				b.mu.Unlock()
			}
			calls := 0
			replaceActivitySnapshot(t, func() ([]procs.Proc, error) { calls++; return nil, tc.snapshotErr })
			got, err := b.RunningCommandActivity(context.Background(), "activity")
			if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls {
				t.Fatalf("got=%v err=%v calls=%d", got, err, calls)
			}
			if tc.name == "不支持" && len(got) != 0 {
				t.Fatalf("不支持时返回非空结果: %v", got)
			}
		})
	}
}

func TestRunningCommandActivityContextAndMissingThread(t *testing.T) {
	b := activityBackend(t, []int{1}, []wire.ThreadMessage{activityMessage("cmd", "Bash", "running", time.Now())})
	replaceActivitySnapshot(t, func() ([]procs.Proc, error) { t.Fatal("不应采样"); return nil, nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.RunningCommandActivity(ctx, "activity"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if _, err := b.RunningCommandActivity(context.Background(), "missing"); err == nil {
		t.Fatal("缺少线程应报错")
	}
}

func TestRunningCommandActivityConcurrentStatusUpdate(t *testing.T) {
	started := time.Now()
	b := activityBackend(t, []int{1}, []wire.ThreadMessage{activityMessage("cmd", "Bash", "running", started)})
	replaceActivitySnapshot(t, func() ([]procs.Proc, error) {
		b.mu.Lock()
		b.threads["activity"].messages[0].ToolStatus = new("completed")
		b.mu.Unlock()
		return []procs.Proc{{PID: 1, StartTime: started}}, nil
	})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := b.RunningCommandActivity(context.Background(), "activity"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestActivityCommandTool(t *testing.T) {
	for _, name := range []string{"Bash", "local_shell", "functions.exec_command", "mcp__x__run-command", "shell"} {
		if !activityCommandTool(wire.ThreadMessage{Role: "tool", ToolName: &name}) {
			t.Errorf("未识别命令: %s", name)
		}
	}
	if !activityCommandTool(wire.ThreadMessage{Role: "tool", Text: "Bash {\"cmd\":\"ls\"}"}) {
		t.Fatal("未识别旧消息命令")
	}
	if !activityCommandTool(wire.ThreadMessage{Role: "tool", Kind: new("command")}) {
		t.Fatal("未识别 command kind")
	}
	if activityCommandTool(wire.ThreadMessage{Role: "assistant", ToolName: new("Bash")}) {
		t.Fatal("错误识别 assistant")
	}
}

type activityRPCBackend struct {
	fakeBackend
	activity map[string][]procs.Proc
}

func (b *activityRPCBackend) RunningCommandActivity(context.Context, string) (map[string][]procs.Proc, error) {
	return b.activity, nil
}

func TestDispatcherCommandActivity(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 123, time.UTC)
	backend := &activityRPCBackend{activity: map[string][]procs.Proc{"b": nil, "a": {{PID: 2, PPID: 1, StartTime: start, CPUTime: 1500 * time.Millisecond, RSS: 4096, Command: "go test"}}}}
	d := NewDispatcher(&fakeAuth{}, backend)
	conn := &fakeConn{info: ClientInfo{Authenticated: true}}
	bad := d.Handle(context.Background(), conn, []byte(`{"jsonrpc":"2.0","method":"threads.commandActivity","params":{"threadID":"bad"},"id":1}`))
	var response wire.Response
	if err := json.Unmarshal(bad, &response); err != nil || response.Error == nil || response.Error.Code != wire.InvalidParams {
		t.Fatalf("invalid response: %s", bad)
	}
	good := d.Handle(context.Background(), conn, []byte(`{"jsonrpc":"2.0","method":"threads.commandActivity","params":{"threadID":"00000000-0000-0000-0000-000000000001"},"id":1}`))
	var decoded struct {
		Result wire.CommandActivityResult `json:"result"`
	}
	if err := json.Unmarshal(good, &decoded); err != nil {
		t.Fatal(err)
	}
	want := `{"commands":[{"messageID":"a","processes":[{"pid":2,"ppid":1,"startTime":"2026-01-02T03:04:05.000000123Z","cpuTimeMs":1500,"rss":4096,"command":"go test"}]},{"messageID":"b","processes":[]}]}`
	encoded, err := json.Marshal(decoded.Result)
	if err != nil || string(encoded) != want {
		t.Fatalf("got %s, response %s", encoded, good)
	}
	backend.activity = nil
	empty := d.Handle(context.Background(), conn, []byte(`{"jsonrpc":"2.0","method":"threads.commandActivity","params":{"threadID":"00000000-0000-0000-0000-000000000001"},"id":1}`))
	if !strings.Contains(string(empty), `"commands":[]`) {
		t.Fatalf("empty: %s", empty)
	}
}
