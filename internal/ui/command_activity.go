package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	commandActivityStartAfter = 3 * time.Second
	commandActivityInterval   = 2 * time.Second
	commandActivityTimeout    = 5 * time.Second
)

type commandProcessView struct {
	name   string
	object string
	cpu    float64
	rss    int64
}

type commandActivityState struct {
	command     string
	steps       []string
	estimate    time.Duration
	estimateSet bool
	previous    map[int]CommandProc
	previousAt  time.Time
	sampleCount int
	hasProcess  bool
	cpu         float64
	history     []float64
	rss         int64
	lastBusyAt  time.Time
	maxStep     int
	processes   []commandProcessView
}

// commandSteps splits a shell script at top-level command separators. Pipes, compound
// commands and heredoc bodies stay in their step; standalone comments are not steps.
func commandSteps(cmd string) []string {
	script := toolChipShellScript(cmd)
	var steps []string
	var starts []int
	start, word, nest := 0, 0, 0
	flush := func(end int) {
		part := strings.TrimSpace(script[start:end])
		for strings.HasPrefix(part, "\\\n") {
			part = strings.TrimSpace(part[2:])
		}
		if part != "" {
			steps = append(steps, part)
			starts = append(starts, start)
		}
	}
	scanShell(script, func(i, depth int) {
		if i < start || depth > 0 {
			return
		}
		ch := script[i]
		switch ch {
		case '#':
			if strings.TrimSpace(script[start:i]) == "" {
				start = len(script)
				if end := strings.IndexByte(script[i:], '\n'); end >= 0 {
					start = i + end
				}
				word = start
			}
			return
		case '\n', ';', '&', '|':
		default:
			return
		}
		nest = max(nest+shellNestDelta(script[word:i]), 0)
		word = i + 1
		if nest > 0 {
			return
		}
		switch {
		case ch == ';', ch == '\n' && !strings.HasSuffix(strings.TrimSpace(script[start:i]), "|"):
			flush(i)
			start = i + 1
		case ch != '\n' && i+1 < len(script) && script[i+1] == ch:
			flush(i)
			start = i + 2
			word = start
		}
	}, func(at, bodyStart, bodyEnd int) {
		nest = max(nest+shellNestDelta(script[word:bodyStart]), 0)
		word = bodyEnd
		if at >= start {
			return
		}
		// `cat <<E && next` 的正文写在 next 之后，归还给打开它的那一步。
		flush(bodyStart)
		start = bodyEnd
		for n := len(starts) - 1; n >= 0; n-- {
			if starts[n] <= at {
				steps[n] += script[bodyStart:bodyEnd]
				break
			}
		}
	})
	if start < len(script) {
		flush(len(script))
	}
	return steps
}

func commandActivityCommand(m Message) string {
	if fields := toolInputFields(m); fields != nil {
		for _, key := range []string{"command", "cmd", "CommandLine", "command_line", "commandline", "input", "script", "code"} {
			if value, ok := fields[key].(string); ok && strings.TrimSpace(value) != "" {
				return value
			}
		}
		for _, key := range []string{"args", "argv"} {
			if values, ok := fields[key].([]any); ok && len(values) > 0 {
				parts := make([]string, 0, len(values))
				for _, value := range values {
					parts = append(parts, fmt.Sprint(value))
				}
				return strings.Join(parts, " ")
			}
		}
	}
	return ""
}

func commandActivityWords(s string) []string {
	var words []string
	var b strings.Builder
	quote := byte(0)
	escaped := false
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			// 反斜杠换行是续行；双引号里反斜杠只转义 $、反引号、双引号、反斜杠与换行。
			if quote == '"' && strings.IndexByte("$`\"\\\n", ch) < 0 {
				b.WriteByte('\\')
			}
			if ch != '\n' {
				b.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if quote != '\'' && ch == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			b.WriteByte(ch)
		}
	}
	flush()
	return words
}

func commandActivityBasename(s string) string {
	return filepath.Base(strings.TrimSpace(s))
}

func commandActivityIgnored(name string) bool {
	switch strings.ToLower(commandActivityBasename(name)) {
	case "bash", "sh", "zsh", "dash", "tail", "head", "grep", "tee":
		return true
	default:
		return false
	}
}

func commandActivityCPU(previous map[int]CommandProc, previousAt time.Time, p CommandProc, now time.Time) float64 {
	if old, ok := previous[p.PID]; ok {
		interval := now.Sub(previousAt)
		if interval > 0 {
			delta := p.CPUTime - old.CPUTime
			if delta < 0 {
				delta = 0
			}
			return delta.Seconds() / interval.Seconds() * 100
		}
	}
	age := now.Sub(p.StartTime)
	if age <= 0 || p.CPUTime <= 0 {
		return 0
	}
	return p.CPUTime.Seconds() / age.Seconds() * 100
}

func commandActivityStepMatches(step string, p CommandProc) bool {
	stepWords := commandActivityWords(step)
	if len(stepWords) == 0 {
		return false
	}
	for len(stepWords) > 0 && strings.Contains(stepWords[0], "=") && !strings.HasPrefix(stepWords[0], "=") {
		stepWords = stepWords[1:]
	}
	if len(stepWords) == 0 {
		return false
	}
	argv := commandActivityWords(p.Command)
	if len(argv) == 0 {
		return false
	}
	name := strings.ToLower(commandActivityBasename(argv[0]))
	first := strings.ToLower(commandActivityBasename(stepWords[0]))
	second := ""
	if len(stepWords) > 1 && !strings.HasPrefix(stepWords[1], "-") {
		second = stepWords[1]
	}
	if (name == "compile" || name == "asm" || name == "link") && first == "go" && len(stepWords) > 1 && stepWords[1] == "build" {
		return true
	}
	if name == "vet" && first == "go" && len(stepWords) > 1 && stepWords[1] == "vet" {
		return true
	}
	if strings.HasSuffix(name, ".test") && first == "go" && len(stepWords) > 1 && stepWords[1] == "test" {
		return true
	}
	if name != first {
		return false
	}
	if second == "" {
		return true
	}
	for _, arg := range argv[1:] {
		if arg == second {
			return true
		}
	}
	return false
}

func commandActivityObject(argv []string, name string) string {
	if name == "compile" || name == "vet" || name == "asm" || name == "link" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "-p" && i+1 < len(argv) {
				return argv[i+1]
			}
			if strings.HasPrefix(argv[i], "-p=") {
				return strings.TrimPrefix(argv[i], "-p=")
			}
		}
	}
	if strings.HasSuffix(name, ".test") {
		return strings.TrimSuffix(name, ".test")
	}
	for _, arg := range argv[1:] {
		if !strings.HasPrefix(arg, "-") {
			return truncateRunes(arg, 40)
		}
	}
	return ""
}

func commandActivityProcessViews(previous map[int]CommandProc, previousAt time.Time, procs []CommandProc, now time.Time) ([]commandProcessView, float64) {
	children := make(map[int]bool, len(procs))
	for _, p := range procs {
		children[p.PPID] = true
	}
	views := make([]commandProcessView, 0, len(procs))
	var totalCPU float64
	for _, p := range procs {
		cpu := commandActivityCPU(previous, previousAt, p, now)
		totalCPU += cpu
		if children[p.PID] {
			continue
		}
		argv := commandActivityWords(p.Command)
		if len(argv) == 0 || commandActivityIgnored(argv[0]) {
			continue
		}
		name := commandActivityBasename(argv[0])
		if strings.HasPrefix(name, "(") && strings.HasSuffix(name, ")") {
			name = strings.TrimSuffix(strings.TrimPrefix(name, "("), ")")
		}
		views = append(views, commandProcessView{name: name, object: commandActivityObject(argv, strings.ToLower(name)), cpu: cpu, rss: p.RSS})
	}
	sort.SliceStable(views, func(i, j int) bool { return views[i].cpu > views[j].cpu })
	if len(views) > 3 {
		views = views[:3]
	}
	return views, totalCPU
}

func updateCommandActivity(st *commandActivityState, procs []CommandProc, now time.Time) {
	if st == nil {
		return
	}
	views, totalCPU := commandActivityProcessViews(st.previous, st.previousAt, procs, now)
	st.cpu = totalCPU
	st.history = append(st.history, totalCPU)
	if len(st.history) > 30 {
		st.history = append([]float64(nil), st.history[len(st.history)-30:]...)
	}
	st.rss = 0
	for _, p := range procs {
		st.rss += p.RSS
	}
	if st.sampleCount == 0 {
		st.lastBusyAt = now
	}
	if totalCPU >= 5 {
		st.lastBusyAt = now
	}
	st.sampleCount++
	st.hasProcess = st.hasProcess || len(procs) > 0
	start := st.maxStep - 1
	if start < 0 {
		start = 0
	}
	for i := start; i < len(st.steps); i++ {
		matched := false
		for _, p := range procs {
			if commandActivityStepMatches(st.steps[i], p) {
				matched = true
				break
			}
		}
		if matched {
			if i+1 > st.maxStep {
				st.maxStep = i + 1
			}
			break
		}
	}
	st.processes = views
	st.previous = make(map[int]CommandProc, len(procs))
	for _, p := range procs {
		st.previous[p.PID] = p
	}
	st.previousAt = now
}

func commandActivityNoOutputExpected(step string) bool {
	found := false
	scanShell(step, func(i, _ int) {
		found = found || commandActivityHidesOutput(step, i)
	}, nil)
	return found
}

// commandActivityHidesOutput 判断 step[i] 处的重定向或管道是否会让命令运行中没有输出。
func commandActivityHidesOutput(step string, i int) bool {
	switch step[i] {
	case '>':
		redirectEnd := i + 1
		if redirectEnd < len(step) && step[redirectEnd] == '>' {
			redirectEnd++
		}
		if redirectEnd < len(step) && step[redirectEnd] == '&' {
			return false
		}
		if i > 0 && step[i-1] == '2' {
			target := strings.TrimLeft(step[redirectEnd:], " \t")
			if rest, ok := strings.CutPrefix(target, "/dev/null"); ok && (rest == "" || strings.IndexByte(" \t\r\n|;&)", rest[0]) >= 0) {
				return false
			}
		}
		return true
	case '|':
		if i+1 < len(step) && step[i+1] == '|' {
			return false
		}
		next := strings.TrimLeft(step[i+1:], " \t\r\n")
		if end := strings.IndexAny(next, " \t\r\n|;)"); end >= 0 {
			next = next[:end]
		}
		next = strings.ToLower(commandActivityBasename(next))
		return next == "tail" || next == "head"
	}
	return false
}

func commandStepStatus(i, maxStep int) string {
	if maxStep <= 0 {
		return "pending"
	}
	if i < maxStep-1 {
		return "completed"
	}
	if i == maxStep-1 {
		return "in_progress"
	}
	return "pending"
}

func commandActivitySnapshot(s *chatState, id string) commandActivityState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.commandActivity[id]; st != nil {
		copy := *st
		copy.history = append([]float64(nil), st.history...)
		copy.steps = append([]string(nil), st.steps...)
		copy.processes = append([]commandProcessView(nil), st.processes...)
		return copy
	}
	return commandActivityState{}
}

func commandActivityEstimateLocked(s *chatState, command string) time.Duration {
	want := strings.Join(strings.Fields(command), " ")
	var latest time.Time
	var estimate time.Duration
	for _, m := range s.messages {
		if !strings.EqualFold(strings.TrimSpace(m.ToolStatus), "completed") || strings.TrimSpace(m.ToolCompletedAt) == "" {
			continue
		}
		if strings.Join(strings.Fields(commandActivityCommand(m)), " ") != want {
			continue
		}
		created, okCreated := parseRFC3339Time(m.CreatedAt)
		completed, okCompleted := parseRFC3339Time(m.ToolCompletedAt)
		if !okCreated || !okCompleted || completed.Before(created) || !created.After(latest) {
			continue
		}
		latest = created
		estimate = completed.Sub(created)
	}
	return estimate
}

func ensureCommandActivityLocked(s *chatState, m Message) *commandActivityState {
	if s.commandActivity == nil {
		s.commandActivity = make(map[string]*commandActivityState)
	}
	command := commandActivityCommand(m)
	st := s.commandActivity[m.ID]
	if st == nil {
		st = &commandActivityState{command: command, steps: commandSteps(command), previous: make(map[int]CommandProc)}
		st.estimate = commandActivityEstimateLocked(s, command)
		st.estimateSet = true
		s.commandActivity[m.ID] = st
	}
	return st
}

func requestCommandActivity(s *chatState, threadID string, now time.Time) {
	if s == nil || threadID == "" {
		return
	}
	s.mu.Lock()
	if s.client == nil {
		s.mu.Unlock()
		return
	}
	if s.commandActivityPending == nil {
		s.commandActivityPending = make(map[string]bool)
	}
	if s.commandActivityNext == nil {
		s.commandActivityNext = make(map[string]time.Time)
	}
	if s.commandActivityGeneration == nil {
		s.commandActivityGeneration = make(map[string]uint64)
	}
	if s.commandActivityPending[threadID] || now.Before(s.commandActivityNext[threadID]) {
		s.mu.Unlock()
		return
	}
	ids := make([]string, 0)
	for _, m := range s.messages {
		if !toolIsRunningCommand(m) && !(isToolBackground(m) && isCommandTool(m)) {
			continue
		}
		start, ok := parseRFC3339Time(m.CreatedAt)
		if !ok || now.Sub(start) < commandActivityStartAfter {
			continue
		}
		ensureCommandActivityLocked(s, m)
		ids = append(ids, m.ID)
	}
	if len(ids) == 0 {
		s.mu.Unlock()
		return
	}
	s.commandActivityPending[threadID] = true
	s.commandActivityNext[threadID] = now.Add(commandActivityInterval)
	s.commandActivityGeneration[threadID]++
	generation := s.commandActivityGeneration[threadID]
	client := s.client
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), commandActivityTimeout)
		defer cancel()
		activity, err := client.RunningCommandActivity(ctx, threadID)
		c := s.uiContext()
		postFileManagerUI(s, c, func() {
			sampleAt := now
			if c != nil {
				sampleAt = c.Now()
			}
			s.mu.Lock()
			s.commandActivityPending[threadID] = false
			valid := err == nil && !s.closed && s.selectedThreadID == threadID && s.commandActivityGeneration[threadID] == generation
			if valid {
				for _, id := range ids {
					if st := s.commandActivity[id]; st != nil {
						updateCommandActivity(st, activity[id], sampleAt)
					}
				}
			}
			s.mu.Unlock()
			if valid {
				s.publishCommandActivity()
				s.invalidate()
			}
		})
	}()
}
