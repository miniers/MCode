package mcodeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCommandSteps(t *testing.T) {
	tests := []struct {
		command string
		want    []string
	}{
		{`go build ./... && go vet ./...; go test ./...`, []string{"go build ./...", "go vet ./...", "go test ./..."}},
		{`bash -lc 'go build && echo "a && b" || go test'`, []string{"go build", `echo "a && b"`, "go test"}},
		{"printf 'a|b' | tee out\ngo test", []string{"printf 'a|b' | tee out", "go test"}},
		{`echo a \; echo b; echo c`, []string{`echo a \; echo b`, "echo c"}},
		{"cat > a.go <<'E'\nif a; b {\n\tit's\nE\ngo test", []string{"cat > a.go <<'E'\nif a; b {\n\tit's\nE", "go test"}},
		{"cat > a.py <<'E' && python3 a.py\nx = 1; y = 2\nE\nls", []string{"cat > a.py <<'E'\nx = 1; y = 2\nE", "python3 a.py", "ls"}},
		{"cat <<-A; cat <<\"B\"\n1\n\tA\n2\nB\nls", []string{"cat <<-A\n1\n\tA", "cat <<\"B\"\n2\nB", "ls"}},
		{"git commit -m \"$(cat <<'E'\nfix \"a; b\"\nE\n)\" && git status", []string{"git commit -m \"$(cat <<'E'\nfix \"a; b\"\nE\n)\"", "git status"}},
		{"if a; then cat <<E\n]] fi; done\nE\nfi\nls", []string{"if a; then cat <<E\n]] fi; done\nE\nfi", "ls"}},
		{"cat <<< hi\necho $((1 << 2)); ls", []string{"cat <<< hi", "echo $((1 << 2))", "ls"}},
		{"# don't stop; now\ngo build # it's ok; really\ngo test", []string{"go build # it's ok; really", "go test"}},
		{"for f in a b; do go vet $f; done; go test", []string{"for f in a b; do go vet $f; done", "go test"}},
		{"ls | while read f; do echo $f; done | sort\nls", []string{"ls | while read f; do echo $f; done | sort", "ls"}},
		{"case $x in\na) if b; then c; fi;;\n*) d;;\nesac; ls", []string{"case $x in\na) if b; then c; fi;;\n*) d;;\nesac", "ls"}},
		{"run() {\n  go build\n}\nrun", []string{"run() {\n  go build\n}", "run"}},
		{"make || { echo fail; exit 1; }", []string{"make", "{ echo fail; exit 1; }"}},
		{"[[ -f a && -f b ]] && ls", []string{"[[ -f a && -f b ]]", "ls"}},
		{"(cd x; make); echo \"$(a; b)\"; echo `a; b`", []string{"(cd x; make)", `echo "$(a; b)"`, "echo `a; b`"}},
		{"go test ./... |\n  tail -5\nls", []string{"go test ./... |\n  tail -5", "ls"}},
		{"go build && \\\n  go test", []string{"go build", "go test"}},
		{"bash -lc 'go build\ngo test'", []string{"go build", "go test"}},
		{"/bin/zsh -o pipefail -lc \"echo \\\"a; b\\\"; grep 'a\\.b'\"", []string{`echo "a; b"`, `grep 'a\.b'`}},
		{"bash -c 'go build' && echo 'done'", []string{"bash -c 'go build'", "echo 'done'"}},
		{"bash <<'E'\ngrep -c foo x\nE", []string{"bash <<'E'\ngrep -c foo x\nE"}},
	}
	for _, tt := range tests {
		got := commandSteps(tt.command)
		if len(got) != len(tt.want) {
			t.Fatalf("commandSteps(%q) = %#v, want %#v", tt.command, got, tt.want)
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("commandSteps(%q)[%d] = %q, want %q", tt.command, i, got[i], tt.want[i])
			}
		}
	}
}

func TestCommandActivityProgressAndCPU(t *testing.T) {
	base := time.Unix(100, 0)
	st := &commandActivityState{steps: []string{"go build ./...", "go vet ./...", "go test ./..."}, previous: make(map[int]CommandProc)}
	updateCommandActivity(st, []CommandProc{{PID: 1, PPID: 0, StartTime: base, CPUTime: time.Second, Command: "sh -c go build"}, {PID: 2, PPID: 1, StartTime: base, CPUTime: time.Second, Command: "/go/compile -p main"}}, base.Add(10*time.Second))
	if st.maxStep != 1 || st.sampleCount != 1 || st.lastBusyAt.IsZero() {
		t.Fatalf("first sample = maxStep %d samples %d busy %v", st.maxStep, st.sampleCount, st.lastBusyAt)
	}
	updateCommandActivity(st, []CommandProc{{PID: 1, PPID: 0, StartTime: base, CPUTime: time.Second, Command: "sh -c go vet"}, {PID: 3, PPID: 1, StartTime: base, CPUTime: 2 * time.Second, Command: "/go/vet -p pkg"}}, base.Add(20*time.Second))
	if st.maxStep != 2 {
		t.Fatalf("second sample maxStep = %d, want 2", st.maxStep)
	}
	updateCommandActivity(st, []CommandProc{{PID: 4, PPID: 0, StartTime: base, CPUTime: 3 * time.Second, Command: "/tmp/pkg.test -test.v"}}, base.Add(30*time.Second))
	if st.maxStep != 3 {
		t.Fatalf("third sample maxStep = %d, want 3", st.maxStep)
	}
	if got := commandActivityCPU(map[int]CommandProc{9: {PID: 9, CPUTime: time.Second}}, base.Add(10*time.Second), CommandProc{PID: 9, CPUTime: 2 * time.Second}, base.Add(20*time.Second)); got < 9.9 || got > 10.1 {
		t.Fatalf("CPU = %.2f, want 10", got)
	}
}

func TestCommandActivityProcessObjects(t *testing.T) {
	base := time.Unix(100, 0)
	st := &commandActivityState{steps: []string{"go build"}, previous: make(map[int]CommandProc)}
	updateCommandActivity(st, []CommandProc{
		{PID: 1, StartTime: base, Command: "/go/compile -p example.com/app"},
		{PID: 2, StartTime: base, Command: "/tmp/example.test -test.run Test"},
		{PID: 3, StartTime: base, Command: "/usr/bin/python script.py"},
	}, base.Add(time.Second))
	if len(st.processes) != 3 || st.processes[0].object != "example.com/app" || st.processes[1].object != "example" || st.processes[2].object != "script.py" {
		t.Fatalf("process views = %#v", st.processes)
	}
}

func TestCommandActivityFilteredProcessesAndCPU(t *testing.T) {
	base := time.Unix(100, 0)
	procs := []CommandProc{
		{PID: 1, Command: "tail -5", CPUTime: time.Second},
		{PID: 2, Command: "/usr/bin/head -n 3", CPUTime: 2 * time.Second},
		{PID: 3, Command: "(git)", CPUTime: 3 * time.Second},
	}
	previous := map[int]CommandProc{1: {PID: 1}, 2: {PID: 2}, 3: {PID: 3}}
	views, total := commandActivityProcessViews(previous, base, procs, base.Add(10*time.Second))
	if len(views) != 1 || views[0].name != "git" || total != 60 {
		t.Fatalf("views = %#v, total CPU = %v", views, total)
	}
	st := &commandActivityState{previous: previous, previousAt: base}
	updateCommandActivity(st, procs, base.Add(10*time.Second))
	if st.cpu != total {
		t.Fatalf("state CPU = %v, want %v", st.cpu, total)
	}
}

func TestCommandActivityEstimate(t *testing.T) {
	s := &chatState{messages: []Message{
		{ToolStatus: "completed", ToolInput: `{"command":"go test ./..."}`, CreatedAt: "2026-01-01T00:00:00Z", ToolCompletedAt: "2026-01-01T00:00:12Z"},
		{ToolStatus: "completed", ToolInput: `{"command":"go test ./..."}`, CreatedAt: "2026-01-01T00:01:00Z", ToolCompletedAt: "2026-01-01T00:01:20Z"},
	}}
	if got := commandActivityEstimateLocked(s, "go   test ./..."); got != 20*time.Second {
		t.Fatalf("estimate = %v, want 20s", got)
	}
}

func TestCommandActivityNoOutputExpected(t *testing.T) {
	tests := []struct {
		command string
		want    bool
	}{
		{"go test ./... | tail -20", true},
		{"go test ./... 2>&1", false},
		{"make 2>/dev/null", false},
		{"echo hi >&2", false},
		{"go build ./... 2>&1 | tail -20", true},
		{"make > build.log", true},
		{"make >> build.log 2>&1", true},
		{"make &> out.txt", true},
		{`echo "a > b"`, false},
		{"go test ./...", false},
		{"python3 - <<'E'\nif a > b: pass\nE", false},
		{"go test # a > b", false},
		{"go test ./... |\n  tail -5", true},
	}
	for _, tt := range tests {
		if got := commandActivityNoOutputExpected(tt.command); got != tt.want {
			t.Errorf("commandActivityNoOutputExpected(%q) = %v, want %v", tt.command, got, tt.want)
		}
	}
}

func TestCommandStepStatus(t *testing.T) {
	for _, tt := range []struct {
		i, maxStep int
		want       string
	}{
		{0, 2, "completed"},
		{1, 2, "in_progress"},
		{2, 2, "pending"},
		{0, 0, "pending"},
		{1, 0, "pending"},
		{2, 0, "pending"},
	} {
		if got := commandStepStatus(tt.i, tt.maxStep); got != tt.want {
			t.Errorf("commandStepStatus(%d, %d) = %q, want %q", tt.i, tt.maxStep, got, tt.want)
		}
	}
}

func TestUnknownCommandDetailKeepsFirstOutputLine(t *testing.T) {
	m := Message{
		ID: "unknown-cmd", Role: "tool", ToolName: "Bash",
		ToolInput: `{"command":"go test ./..."}`,
		Text:      toolDetailTestLines(40),
	}
	s := newChatState(NewFakeClient())
	s.expandedTool["tool-output-fold-"+m.ID] = true
	tt := ui.NewTester(func() {
		renderToolDetail(s, m)
	}, 900, 500)
	for i := 0; i < 2; i++ {
		tt.Frame()
	}
	if !hasText(tt, "LINE-01") {
		t.Fatalf("unknown-status command detail should preserve the first output line: %v", tt.Texts())
	}
}

func TestCommandActivityHistoryAndRSS(t *testing.T) {
	base := time.Unix(100, 0)
	st := &commandActivityState{}
	for i := 0; i < 35; i++ {
		updateCommandActivity(st, []CommandProc{{PID: 1, CPUTime: time.Duration(i*i) * time.Second, RSS: 100}, {PID: 2, RSS: 200}}, base.Add(time.Duration(i)*time.Second))
	}
	if len(st.history) != 30 || st.history[0] != 900 || st.history[29] != 6700 {
		t.Fatalf("history = %v", st.history)
	}
	if st.rss != 300 {
		t.Fatalf("RSS = %d, want 300", st.rss)
	}
}

func TestCommandActivityBackgroundCandidate(t *testing.T) {
	m := backgroundTasksTestBackground("bg-candidate")
	now := time.Unix(1000, 0)
	m.CreatedAt = now.Add(-90 * time.Second).Format(time.RFC3339)
	client := NewFakeClient()
	client.SetRunningCommandActivity("t1", map[string][]CommandProc{m.ID: {{PID: 1, Command: "go build", RSS: 42}}})
	s := newChatState(client)
	s.messages = []Message{m}
	s.selectedThreadID = "t1"
	t.Cleanup(s.close)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		s.bindUIContext(c)
		requestCommandActivity(s, "t1", c.Now())
	}, 400, 200, ui.TesterOptions{Now: now})
	waitFor(t, tt, func() bool { return commandActivitySnapshot(s, m.ID).sampleCount > 0 })
	st := commandActivitySnapshot(s, m.ID)
	if st.rss != 42 || st.previousAt.Before(now) || st.previousAt.After(now.Add(time.Minute)) {
		t.Fatalf("RSS = %d，采样时刻 = %v，窗口起始时刻 = %v", st.rss, st.previousAt, now)
	}
}

func TestRunningCommandCardUsesActivityLayout(t *testing.T) {
	setAppReduceMotion(t, true)
	m := Message{
		ID: "cmd-1", Role: "tool", ToolName: "Bash", ToolStatus: "running",
		ToolInput: `{"command":"go build ./... && go test ./..."}`,
		Text:      `Bash {"command":"go build ./... && go test ./..."}` + "\ncompiler output",
		CreatedAt: time.Now().Add(-10 * time.Second).Format(time.RFC3339Nano),
	}
	s := newChatState(NewFakeClient())
	s.expandedTool[m.ID] = true
	tt := ui.NewTester(func() {
		renderSingleToolItem(s, m)
	}, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	commandCardHover(t, tt, commandCardTestTitle(m))
	if _, ok := tt.Find("终止此命令"); !ok {
		t.Fatal("running card should have a stop button")
	}
	if hasText(tt, `Bash {"command":"go build ./... && go test ./..."}`) {
		t.Fatalf("running card should hide the input header: %v", tt.Texts())
	}
	if !hasText(tt, "go build ./...") || !hasText(tt, "go test ./...") || !hasText(tt, "compiler output") {
		t.Fatalf("running card should show steps and output: %v", tt.Texts())
	}

	done := m
	done.ToolStatus = "completed"
	done.ToolCompletedAt = time.Now().Format(time.RFC3339Nano)
	tt = ui.NewTester(func() {
		renderToolDetail(s, done)
	}, 900, 500)
	for i := 0; i < 2; i++ {
		tt.Frame()
	}
	if !hasText(tt, `Bash {"command":"go build ./... && go test ./..."}`) {
		t.Fatalf("completed detail should preserve the original output: %v", tt.Texts())
	}
}

func TestRunningCommandCopyButton(t *testing.T) {
	setAppReduceMotion(t, true)
	cases := []struct {
		name string
		cmd  string
	}{
		{name: "single-step", cmd: "go test ./..."},
		{name: "multi-step", cmd: "bash -lc 'go build ./... && go test ./...'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Message{
				ID: "copy-" + tc.name, Role: "tool", ToolName: "Bash", ToolStatus: "running",
				ToolInput: `{"command":"` + tc.cmd + `"}`,
				Text:      `Bash {"command":"` + tc.cmd + `"}` + "\noutput",
				CreatedAt: time.Now().Add(-10 * time.Second).Format(time.RFC3339Nano),
			}
			s := newChatState(NewFakeClient())
			s.expandedTool[m.ID] = true
			tt := ui.NewTester(func() {
				renderSingleToolItem(s, m)
			}, 900, 500)
			for i := 0; i < 3; i++ {
				tt.Frame()
			}
			commandCardHover(t, tt, commandCardTestTitle(m))
			if _, ok := tt.Find("复制命令"); !ok {
				t.Fatalf("%s 应显示「复制命令」按钮", tc.name)
			}
			if err := tt.Click("复制命令"); err != nil {
				t.Fatalf("%s 点击「复制命令」失败: %v", tc.name, err)
			}
			tt.Frame()
			if got := tt.Clipboard(); got != tc.cmd {
				t.Fatalf("%s 剪贴板 = %q, want %q", tc.name, got, tc.cmd)
			}
		})
	}
}

// TestRunningCommandHeredocCollapse 验证只有一步的 heredoc 命令默认折叠，且能展开看全文。
func TestRunningCommandHeredocCollapse(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("collapse-heredoc", "cat > a.go <<'E'\n"+strings.Repeat("if a; b {\n", 30)+"E", "running", 10*time.Second)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.expandedTool[m.ID] = true
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if err := tt.Click("展开命令"); err != nil {
		t.Fatalf("单步长命令应能展开: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("收起命令"); !ok {
		t.Fatal("展开后应显示「收起命令」按钮")
	}
	assertReactiveClean(t, tt, "command_activity_view")
}

func TestRunningCommandStepsCollapse(t *testing.T) {
	setAppReduceMotion(t, true)
	longStep := strings.Repeat("flag-value ", 200) + "UNIQUE_STEP_END_MARKER"
	longCmd := "go build ./... && echo " + longStep
	mLong := Message{
		ID: "collapse-long", Role: "tool", ToolName: "Bash", ToolStatus: "running",
		ToolInput: `{"command":"` + longCmd + `"}`,
		Text:      `Bash {"command":"` + longCmd + `"}` + "\noutput",
		CreatedAt: time.Now().Add(-10 * time.Second).Format(time.RFC3339Nano),
	}
	s := newChatState(NewFakeClient())
	s.expandedTool[mLong.ID] = true
	tt := ui.NewTester(func() {
		renderSingleToolItem(s, mLong)
	}, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if _, ok := tt.Find("展开命令"); !ok {
		t.Fatal("超三行步骤应默认显示「展开命令」按钮")
	}
	if err := tt.Click("展开命令"); err != nil {
		t.Fatalf("点击「展开命令」失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("收起命令"); !ok {
		t.Fatal("展开后应显示「收起命令」按钮")
	}
	s.mu.Lock()
	expanded := s.expandedCommandSteps[mLong.ID]
	s.mu.Unlock()
	if !expanded {
		t.Fatal("点击展开后 s.expandedCommandSteps[m.ID] 应为 true")
	}
	if err := tt.Click("收起命令"); err != nil {
		t.Fatalf("点击「收起命令」失败: %v", err)
	}
	if _, ok := tt.Find("展开命令"); !ok {
		t.Fatal("收起后应恢复「展开命令」按钮")
	}

	mShort := Message{
		ID: "collapse-short", Role: "tool", ToolName: "Bash", ToolStatus: "running",
		ToolInput: `{"command":"go build ./... && go test ./..."}`,
		Text:      `Bash {"command":"go build ./... && go test ./..."}` + "\noutput",
		CreatedAt: time.Now().Add(-10 * time.Second).Format(time.RFC3339Nano),
	}
	sShort := newChatState(NewFakeClient())
	sShort.expandedTool[mShort.ID] = true
	ttShort := ui.NewTester(func() {
		renderSingleToolItem(sShort, mShort)
	}, 900, 500)
	for i := 0; i < 3; i++ {
		ttShort.Frame()
	}
	if _, ok := ttShort.Find("展开命令"); ok {
		t.Fatal("短两步命令不应显示「展开命令」按钮")
	}
}
