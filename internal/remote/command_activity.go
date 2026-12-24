package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"mcode/internal/harness"
	"mcode/internal/procs"
	"mcode/internal/remote/wire"
)

var procSnapshot = procs.Snapshot

type activityCommand struct {
	id      string
	started time.Time
	text    string
}

// RunningCommandActivity 按工具消息归集运行中命令的进程快照，每次只读取一次整机进程表。后台任务也会参与采样。
func (b *MemoryBackend) RunningCommandActivity(ctx context.Context, threadID string) (map[string][]procs.Proc, error) {
	activity, _, err := b.commandProcesses(ctx, threadID)
	return activity, err
}

// commandProcesses 返回各运行中命令的进程；certain 记录能凭命令原文唯一确定归属的 PID，其余只是按时间推测。
func (b *MemoryBackend) commandProcesses(ctx context.Context, threadID string) (activity map[string][]procs.Proc, certain map[int]bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	activity = make(map[string][]procs.Proc)
	certain = make(map[int]bool)
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return nil, nil, &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", threadID)}
	}
	b.ensureMessagesLoadedLocked(td)
	var commands []activityCommand
	for _, msg := range td.messages {
		if msg.ToolStatus == nil || !activityCommandTool(msg) {
			continue
		}
		if *msg.ToolStatus != "background" && (*msg.ToolStatus != "running" || td.runTurnID == "" || (msg.TurnID != nil && *msg.TurnID != td.runTurnID)) {
			continue
		}
		started, err := time.Parse(time.RFC3339Nano, msg.CreatedAt)
		if err == nil && !started.IsZero() {
			commands = append(commands, activityCommand{id: msg.ID, started: started, text: activityCommandText(activityCommandInput(msg))})
			activity[msg.ID] = nil
		}
	}
	h := b.threadHarnessLocked(td.summary.Provider)
	rooter, _ := h.(harness.ProcessRooter)
	_, rootIsCommand := h.(harness.CommandKiller)
	b.mu.Unlock()
	if rooter == nil || len(commands) == 0 {
		return activity, certain, nil
	}
	sort.SliceStable(commands, func(i, j int) bool { return commands[i].started.Before(commands[j].started) })
	roots := rooter.ProcessRootPIDs(threadID)
	if len(roots) == 0 {
		return activity, certain, nil
	}
	table, err := procSnapshot()
	if errors.Is(err, procs.ErrNotSupported) {
		return map[string][]procs.Proc{}, certain, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	seen := make(map[int]bool)
	for _, root := range roots {
		procs.PopulateTreeTimes(table, root)
		processes := procs.TreesStartedAfterIn(table, root, commands[0].started)
		if !rootIsCommand {
			// agent 进程可能在后台任务之后才重启，它自身不属于任何命令。
			processes = slices.DeleteFunc(processes, func(p procs.Proc) bool { return p.PID == root })
		}
		byPID := make(map[int]procs.Proc, len(processes))
		for _, p := range processes {
			byPID[p.PID] = p
		}
		owners := make(map[int]string)
		sure := make(map[int]bool)
		for _, p := range processes {
			if _, hasParent := byPID[p.PPID]; hasParent {
				continue
			}
			// ps 的启动时间只精确到秒，允许消息时间晚于根启动时间最多两秒。
			i := sort.Search(len(commands), func(i int) bool { return commands[i].started.After(p.StartTime.Add(2 * time.Second)) })
			if i > 0 {
				owner, ok := matchActivityCommand(commands[:i], p.Command)
				owners[p.PID], sure[p.PID] = commands[owner].id, ok
			}
		}
		for _, p := range processes {
			if seen[p.PID] {
				continue
			}
			ancestor := p
			visited := make(map[int]bool)
			for owners[ancestor.PID] == "" && !visited[ancestor.PID] {
				visited[ancestor.PID] = true
				parent, ok := byPID[ancestor.PPID]
				if !ok {
					break
				}
				ancestor = parent
			}
			if id := owners[ancestor.PID]; id != "" {
				activity[id] = append(activity[id], p)
				certain[p.PID] = sure[ancestor.PID]
				seen[p.PID] = true
			}
		}
	}
	return activity, certain, nil
}

// matchActivityCommand 返回进程所属命令的下标，commands 按启动时间升序且非空。
// 外壳进程的命令行带命令原文时取匹配最长的一条；外壳用 exec 换成末尾命令时，反过来看原文是否含该命令行；都不符合时归最近一条。
// certain 表示归属唯一：没有别的命令也说得通，且每条命令都有原文可比。
func matchActivityCommand(commands []activityCommand, process string) (owner int, certain bool) {
	text := activityCommandText(process)
	whole, part, parts := -1, -1, 0
	tied, unknown := false, false
	for i, c := range commands {
		if c.text == "" {
			unknown = true
			continue
		}
		if text == "" {
			continue
		}
		if strings.Contains(text, c.text) && (whole < 0 || len(c.text) >= len(commands[whole].text)) {
			tied = whole >= 0 && len(c.text) == len(commands[whole].text)
			whole = i
		}
		if text != c.text && strings.Contains(c.text, text) {
			part = i
			parts++
		}
	}
	switch {
	case whole >= 0:
		return whole, !tied && !unknown && parts == 0
	case part >= 0:
		// 单个词（如 bash）可能是常驻 shell，不足以确定归属。
		return part, parts == 1 && !unknown && strings.Count(text, " ") > 2
	}
	return len(commands) - 1, false
}

// activityPSEscape 匹配 ps 对换行与制表符的八进制转义。
var activityPSEscape = regexp.MustCompile(`\\[0-7]{3}`)

// activityCommandText 只保留命令行里的字母与数字，以空格分隔，消除引号嵌套与 ps 转义的差异。
func activityCommandText(command string) string {
	words := strings.FieldsFunc(activityPSEscape.ReplaceAllString(command, " "), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return ""
	}
	return " " + strings.Join(words, " ") + " "
}

// activityCommandInput 取工具输入里的命令原文；没有结构化输入或输入被截断时返回空串。
func activityCommandInput(msg wire.ThreadMessage) string {
	if msg.ToolInput == nil {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal([]byte(*msg.ToolInput), &fields) != nil {
		return ""
	}
	for _, key := range []string{"command", "cmd", "CommandLine", "command_line", "commandline", "input", "script", "code", "commands", "args", "argv"} {
		if command, ok := shellCommandString(fields[key]); ok {
			return command
		}
	}
	return ""
}

// activityCommandTool 与桌面端命令工具分类保持一致，包括带 MCP 命名空间的工具名。
func activityCommandTool(msg wire.ThreadMessage) bool {
	if msg.Role != "" && msg.Role != "tool" {
		return false
	}
	if msg.Kind != nil && strings.EqualFold(*msg.Kind, "command") {
		return true
	}
	name := ""
	if msg.ToolName != nil {
		name = *msg.ToolName
	}
	if name == "" {
		name = strings.TrimSpace(msg.Text)
		if i := strings.IndexAny(name, " \t\n{"); i >= 0 {
			name = name[:i]
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	if i := strings.LastIndexAny(name, "./:"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.NewReplacer("_", "", "-", "", " ", "").Replace(name)
	switch name {
	case "bash", "shell", "execcommand", "command", "runcommand", "terminal", "localshell", "exec", "execute":
		return true
	}
	return false
}
