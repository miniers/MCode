// Package mcode 将内置 coding agent 接入 harness。
package mcode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcode/internal/agent"
	"mcode/internal/agent/gate"
	"mcode/internal/agent/llm"
	"mcode/internal/agent/sandbox"
	"mcode/internal/agent/session"
	"mcode/internal/agent/shell"
	"mcode/internal/agent/tools"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/snapshot"
)

// Options 配置内置 agent harness。
type Options struct {
	// Kind 是 provider 种类标识；为空时使用 mcode。
	Kind harness.Kind
	// DisplayName 是展示给用户的名称；为空时回落到 Kind。
	DisplayName string
	// ModelIDs 返回该来源当前可选的模型；为空时表示没有额外模型。
	ModelIDs func() []string
	// RefreshModels 刷新模型目录；为空时不做任何事。
	RefreshModels func(context.Context) error
	// Available 报告该来源是否可用，不可用时给出原因；为空表示始终可用。
	Available func() (bool, string)
	// ConfirmsApprovalDelivery 控制是否确认审批答复送达；nil 表示默认开启。
	ConfirmsApprovalDelivery *bool
	StoreDir                 string
	ResolveClient            func(ctx context.Context, model string, affinityKey string) (client llm.Client, modelID string, err error)
	QualifyModel             func(ctx context.Context, model string) string
	SystemPrompt             func(turn harness.Turn, toolNames []string) string
	ExtraTools               func(ctx context.Context, turn harness.Turn) []tools.Tool
	DefaultModel             string
	// ContextWindow 返回模型的上下文窗口（tokens）；
	// 可以为 nil，返回 0 表示未知。
	ContextWindow func(model string) int
	// CompactAt 返回自动压缩的触发点（tokens），参数是完整模型串与上下文窗口；
	// 为 nil 或返回 0 时只在接近窗口上限时压缩。
	CompactAt func(model string, window int) int
	// MaxTokens 返回每个模型请求的输出上限（tokens）；
	// 可以为 nil，返回 0 表示交给 llm 层按模型取默认值。
	MaxTokens func(model string) int
	// AcceptsImages 的参数是解析前的完整模型串；为 nil 或返回真时照常附带图片。
	AcceptsImages func(model string) bool
	// CostUSD 返回本轮费用（美元），参数是模型引用与本轮用量；
	// 返回假表示不填费用。可以为 nil。
	CostUSD func(model string, usage harness.Usage) (float64, bool)
	// SnapshotDir 是写前写后内容快照的目录；为空时不做快照。
	SnapshotDir string
}

// Harness 驱动内置 coding agent。
type Harness struct {
	opts  Options
	mu    *sync.Mutex
	gates map[string]*gate.Session
	// compactors 按会话保存预写的摘要，让下一轮能直接使用。
	compactors    map[string]*agent.Compactor
	runs          map[string]*activeRun
	pendingSteers map[string][]string
	// pids 记录各线程当前正在运行的命令进程，供 ProcessRootPIDs 定位命令子进程树。
	pids map[string]map[int]bool
}

// activeRun 是一次正在执行的会话，pending 保存尚未注入的插话文本。
type activeRun struct {
	mu      sync.Mutex
	pending []string
	// compact 表示用户要求在下一次模型调用前压缩上下文。
	compact bool
	// closed 表示这一轮已经收尾，之后到达的插话要退回给调用方排队。
	closed bool
}

// enqueue 追加一段插话；队列已关闭时返回 false，表示本轮不再接收。
func (r *activeRun) enqueue(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.pending = append(r.pending, text)
	return true
}

func (r *activeRun) drain() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	texts := r.pending
	r.pending = nil
	return texts
}

// requestCompact 登记一次压缩请求；本轮已收尾时返回 false。
func (r *activeRun) requestCompact() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.compact = true
	return true
}

func (r *activeRun) takeCompact() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	requested := r.compact
	r.compact = false
	return requested
}

// closeAndTake 关闭队列，并在同一把锁下取出剩余文本与未执行的压缩请求。
// 关闭后 enqueue 返回 false，插话不会再落进一个没人处理的队列。
func (r *activeRun) closeAndTake() ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	texts, compact := r.pending, r.compact
	r.pending, r.compact = nil, false
	return texts, compact
}

// New 创建内置 agent harness。
func New(opts Options) *Harness {
	if opts.Kind == "" {
		opts.Kind = harness.Kind("mcode")
	}
	return &Harness{
		opts:  opts,
		mu:    &sync.Mutex{},
		gates: make(map[string]*gate.Session),
		runs:  make(map[string]*activeRun),
		pids:  make(map[string]map[int]bool),
	}
}

// Kind 返回 provider 种类。
func (h *Harness) Kind() harness.Kind {
	if h.opts.Kind != "" {
		return h.opts.Kind
	}
	return harness.Kind("mcode")
}

// CarriesSystemPolicy 表示内置引擎支持追加系统规则。
func (h *Harness) CarriesSystemPolicy(string) bool { return true }

// CarriesGlobalInstructions 表示系统提示词已由 internal/app/mcode_agent.go 的 prompt.Build 从 ~/.agents 加载。
func (h *Harness) CarriesGlobalInstructions() bool { return true }

// ReviewsPlans 表示计划获批时会把用户的说明带进续跑的提示词。
func (h *Harness) ReviewsPlans() bool { return true }

// planTool 返回计划提交工具，裁决写进 verdict 供 Run 决定是否续跑。
func planTool(turn harness.Turn, verdict *harness.PlanVerdict) tools.Tool {
	return tools.Tool{
		Name:        harness.ExitPlanModeTool,
		Description: harness.ExitPlanModeDescription,
		Parameters:  json.RawMessage(`{"type":"object","properties":{"plan":{"type":"string","description":"The complete plan in markdown."}},"required":["plan"]}`),
		Run: func(ctx context.Context, _ tools.Env, raw json.RawMessage) (tools.Result, error) {
			var args struct {
				Plan string `json:"plan"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return tools.Result{Text: err.Error(), IsError: true}, nil
			}
			req, result, err := harness.ReviewPlan(ctx, turn, args.Plan)
			harness.AckDelivery(turn.Approver, req, err)
			if err != nil {
				return tools.Result{}, err
			}
			*verdict = result
			return tools.Result{Text: result.Text, EndTurn: result.End}, nil
		},
	}
}

// Run 执行一轮内置 agent 对话。
func (h *Harness) Run(ctx context.Context, turn harness.Turn, emit func(harness.Event)) (retErr error) {
	// 引擎在进程内运行，也作为 swarm bee 的运行时并发执行，任何 panic 都会带崩整个进程。
	// 这里先注册、后执行（defer 后进先出），排在注销 activeRun 之后，panic 时注销仍然会跑。
	// recover 里不再 emit，避免 emit 自身出错时二次 panic；remote 按普通的 Run 错误结束本轮。
	defer func() {
		recovered := recover()
		if recovered != nil || ctx.Err() != nil || turn.Transient {
			shell.KillOwner(turn.ThreadID)
		}
		if recovered != nil {
			log.Printf("内置引擎 panic：%v\n%s", recovered, debug.Stack())
			retErr = errors.New(locale.T("provMcodeInternalError", "err", fmt.Sprint(recovered)))
		}
	}()
	if !h.sessionKindMatches(turn.SessionID) {
		return errors.New(locale.T("provMcodeSessionKindMismatch", "sessionId", strconv.Quote(turn.SessionID), "kind", h.Kind()))
	}
	hasSessionID := turn.SessionID != ""
	if turn.SessionID == "" {
		turn.SessionID = string(h.Kind()) + "_" + session.NewID()
	}
	model := turn.Model
	if model == "" {
		model = h.opts.DefaultModel
	}
	if h.opts.QualifyModel != nil && (strings.TrimSpace(model) == "" || strings.EqualFold(strings.TrimSpace(model), "default")) {
		model = h.opts.QualifyModel(ctx, model)
	}
	if h.opts.ResolveClient == nil {
		return modelError(emit, errors.New(locale.T("provMcodeMissingModelResolver", "model", strconv.Quote(model))))
	}
	client, modelID, err := h.opts.ResolveClient(ctx, model, affinityKey(turn))
	if err != nil {
		return modelError(emit, fmt.Errorf("%s%w", locale.T("provMcodeResolveModelFailed", "model", strconv.Quote(model)), err))
	}
	metaModel := strings.TrimSpace(model)
	if metaModel == "" || strings.EqualFold(metaModel, "default") {
		metaModel = modelID
	}
	contextWindow := 0
	if h.opts.ContextWindow != nil {
		contextWindow = h.opts.ContextWindow(metaModel)
	}

	toolset := tools.CodingToolsFor(modelID)
	toolset = append(toolset, agent.BuiltinTools(turn.Approver)...)
	var verdict harness.PlanVerdict
	if turn.CanSubmitPlan() {
		toolset = append(toolset, planTool(turn, &verdict))
	}
	seen := make(map[string]bool, len(toolset))
	for _, tool := range toolset {
		seen[tool.Name] = true
	}
	if h.opts.ExtraTools != nil {
		for _, tool := range h.opts.ExtraTools(ctx, turn) {
			if !seen[tool.Name] {
				seen[tool.Name] = true
				toolset = append(toolset, tool)
			}
		}
	}
	toolNames := make([]string, 0, len(toolset))
	for _, tool := range toolset {
		toolNames = append(toolNames, tool.Name)
	}
	system := "You are a coding agent."
	if h.opts.SystemPrompt != nil {
		system = h.opts.SystemPrompt(turn, toolNames)
	}
	if turn.SystemPolicy != "" {
		system += "\n\n" + turn.SystemPolicy
	}

	prompt := turn.Prompt
	compactOnly := strings.TrimSpace(prompt) == "/compact"
	if hasSessionID && !compactOnly {
		h.mu.Lock()
		pending := h.pendingSteers[turn.SessionID]
		delete(h.pendingSteers, turn.SessionID)
		h.mu.Unlock()
		if len(pending) > 0 {
			prompt = strings.Join(pending, "\n\n") + "\n\n" + prompt
		}
	}
	var images []llm.Part
	if len(turn.Images) > 0 && h.opts.AcceptsImages != nil && !h.opts.AcceptsImages(metaModel) {
		ignoredImages := 0
		for _, path := range turn.Images {
			if _, ok := harness.ImageMediaType(path); ok {
				ignoredImages++
			}
		}
		if ignoredImages > 0 {
			prompt += fmt.Sprintf("\n(The current model does not support images; %d attached image(s) ignored.)", ignoredImages)
		}
	} else {
		images = make([]llm.Part, 0, len(turn.Images))
		for _, path := range turn.Images {
			mimeType, ok := harness.ImageMediaType(path)
			if !ok {
				// 非图片附件已在提示词里给出路径。
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				emitEvent(emit, harness.Event{Type: harness.EventError, Err: locale.T("provMcodeReadImageSkipped", "path", path, "err", err.Error())})
				continue
			}
			images = append(images, llm.Part{Type: "image", MimeType: mimeType, Data: base64.StdEncoding.EncodeToString(data)})
		}
	}

	var store *session.Store
	if h.opts.StoreDir != "" {
		store = session.NewStore(h.opts.StoreDir)
	}
	extraEnv := append(append([]string(nil), turn.Env...), harness.NonInteractiveEnv()...)
	// 收到会话事件后登记运行状态，Steer 才能找到本轮。
	run := &activeRun{}
	var sessionID string
	var completedUsage, lastUsage harness.Usage
	runEmit := func(event harness.Event) {
		if event.Type == harness.EventSession && event.SessionID != "" && event.SessionID != sessionID {
			h.registerRun(event.SessionID, run)
			sessionID = event.SessionID
		}
		// 费用只能在上报前写上：复制一份 Usage，不改 agent 内部持有的对象。
		if event.Type == harness.EventUsage && event.Usage != nil {
			usage := *event.Usage
			if h.opts.CostUSD != nil {
				if cost, ok := h.opts.CostUSD(metaModel, usage); ok {
					usage.CostUSD = cost
				}
			}
			usage.InputTokens += completedUsage.InputTokens
			usage.OutputTokens += completedUsage.OutputTokens
			usage.CachedTokens += completedUsage.CachedTokens
			usage.CostUSD += completedUsage.CostUSD
			usage.Requests = append(append([]harness.RequestSpeed(nil), completedUsage.Requests...), usage.Requests...)
			lastUsage = usage
			event.Usage = &usage
		}
		emitEvent(emit, event)
	}
	defer func() { h.unregisterRun(sessionID) }()
	// 快照写失败只记日志，不影响写文件本身。
	env := tools.Env{WorkDir: turn.WorkDir, AdditionalDirs: turn.AdditionalDirs, ReadOnlyDirs: turn.ReadOnlyDirs, Sandbox: bashSandbox(turn), Mode: turn.Mode, ExtraEnv: extraEnv}
	if snaps := snapshot.New(h.opts.SnapshotDir); snaps != nil {
		env.Snapshot = func(data []byte) (string, bool) {
			hash, tooLarge, err := snaps.Put(data)
			if err != nil {
				log.Printf("mcode: 保存文件快照失败：%v", err)
				return "", false
			}
			return hash, tooLarge
		}
		inner := runEmit
		runEmit = func(event harness.Event) {
			if event.Type == harness.EventFileChange && turn.ThreadID != "" &&
				(event.BeforeHash != "" || event.AfterHash != "" || event.Created || event.TooLarge) {
				if err := snaps.Append(turn.ThreadID, snapshot.Record{
					TurnID: turn.ID, ToolCallID: event.ToolID, Path: event.Path,
					Before: event.BeforeHash, After: event.AfterHash, Created: event.Created, TooLarge: event.TooLarge,
					Time: time.Now().UnixMilli(),
				}); err != nil {
					log.Printf("mcode: 记录文件快照索引失败：%v", err)
				}
			}
			inner(event)
		}
	}
	agentOpts := agent.Options{
		Client: client, Model: modelID, Effort: turn.Effort, System: system, Tools: toolset,
		Env:  env,
		Mode: turn.Mode, Plan: turn.InteractionMode == "plan", HardLocked: turn.HardLocked, HardLockOverride: turn.HardLockOverride, Approver: turn.Approver, Gate: h.gateFor(turn.ThreadID),
		Store: store, SessionID: turn.SessionID, ContextWindow: contextWindow,
		CompactOnly: compactOnly,
		Emit:        runEmit,
	}
	if !turn.Transient {
		agentOpts.Compactor = h.compactorFor(turn.SessionID)
	}
	if h.opts.CompactAt != nil {
		agentOpts.CompactAt = func() int { return h.opts.CompactAt(metaModel, contextWindow) }
	}
	if h.opts.MaxTokens != nil {
		agentOpts.MaxTokens = func(string) int { return h.opts.MaxTokens(metaModel) }
	}
	// 把线程的进程登记回调带进工具上下文，上层据此终止当前命令。
	runCtx := h.withProcessTracker(ctx, turn.ThreadID)
	for {
		agentOpts.Steer, agentOpts.CompactRequested = run.drain, run.takeCompact
		runErr := agent.Run(runCtx, agentOpts, prompt, images)
		completedUsage = lastUsage
		if runErr != nil || ctx.Err() != nil {
			leftovers, _ := run.closeAndTake()
			if hasSessionID && len(leftovers) > 0 {
				h.mu.Lock()
				if h.pendingSteers == nil {
					h.pendingSteers = make(map[string][]string)
				}
				h.pendingSteers[turn.SessionID] = append(h.pendingSteers[turn.SessionID], leftovers...)
				h.mu.Unlock()
			}
			if runErr == nil {
				runErr = ctx.Err()
			}
			return runErr
		}
		leftovers, compact := run.closeAndTake()
		if verdict.Approved {
			// 计划获批：撤掉提交工具，换成用户选的档位，在同一会话里接着实施。
			turn = turn.AfterPlan(sessionID, verdict.Note)
			verdict = harness.PlanVerdict{}
			agentOpts.Tools = slices.DeleteFunc(slices.Clone(toolset), func(tool tools.Tool) bool { return tool.Name == harness.ExitPlanModeTool })
			agentOpts.Mode, agentOpts.Plan = turn.Mode, false
			agentOpts.Env.Mode, agentOpts.Env.Sandbox = turn.Mode, bashSandbox(turn)
			leftovers = append([]string{turn.Prompt}, leftovers...)
		}
		if len(leftovers) == 0 && !compact {
			return nil
		}
		// 最后一次 drain 之后仍有插话或压缩请求落到收尾窗口：重新打开队列并续跑同一轮。
		agentOpts.CompactOnly = len(leftovers) == 0
		run = &activeRun{compact: compact && !agentOpts.CompactOnly}
		if sessionID != "" {
			agentOpts.SessionID = sessionID
			h.registerRun(sessionID, run)
		}
		prompt = strings.Join(leftovers, "\n\n")
		images = nil
	}
}

func bashSandbox(turn harness.Turn) harness.Sandbox {
	if turn.Sandbox != nil {
		return turn.Sandbox
	}
	if turn.Mode == harness.ModeReadOnly || turn.InteractionMode == "plan" {
		return sandbox.ReadOnly()
	}
	return nil
}

// Steer 向正在执行的会话追加一段插话，下一次模型调用前作为 user 消息注入。
// 找不到对应会话时返回 harness.ErrNotRunning；空文本直接忽略。
func (h *Harness) Steer(ctx context.Context, sessionID string, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	h.mu.Lock()
	run := h.runs[sessionID]
	h.mu.Unlock()
	if sessionID == "" || run == nil {
		return harness.ErrNotRunning
	}
	if !run.enqueue(text) {
		return harness.ErrNotRunning
	}
	return nil
}

// CompactRunning 让正在执行的会话在下一次模型调用前压缩上下文，不中断本轮。
func (h *Harness) CompactRunning(sessionID string) error {
	h.mu.Lock()
	run := h.runs[sessionID]
	h.mu.Unlock()
	if sessionID == "" || run == nil || !run.requestCompact() {
		return harness.ErrNotRunning
	}
	return nil
}

// registerRun 登记正在执行的会话，供 Steer 找到它的待处理队列。
func (h *Harness) registerRun(sessionID string, run *activeRun) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs == nil {
		h.runs = make(map[string]*activeRun)
	}
	h.runs[sessionID] = run
}

// unregisterRun 注销已结束的会话。
func (h *Harness) unregisterRun(sessionID string) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.runs, sessionID)
}

// affinityKey 返回会话亲和键：优先线程 ID，未分配线程时退回会话 ID。
func affinityKey(turn harness.Turn) string {
	if turn.ThreadID != "" {
		return turn.ThreadID
	}
	return turn.SessionID
}

func (h *Harness) gateFor(threadID string) *gate.Session {
	if threadID == "" {
		return &gate.Session{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gates == nil {
		h.gates = make(map[string]*gate.Session)
	}
	if h.gates[threadID] == nil {
		h.gates[threadID] = &gate.Session{}
	}
	return h.gates[threadID]
}

func (h *Harness) compactorFor(sessionID string) *agent.Compactor {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.compactors == nil {
		h.compactors = make(map[string]*agent.Compactor)
	}
	if h.compactors[sessionID] == nil {
		h.compactors[sessionID] = &agent.Compactor{}
	}
	return h.compactors[sessionID]
}

func modelError(emit func(harness.Event), err error) error {
	emitEvent(emit, harness.Event{Type: harness.EventError, Err: err.Error()})
	emitEvent(emit, harness.Event{Type: harness.EventDone})
	return err
}

func emitEvent(emit func(harness.Event), event harness.Event) {
	_ = harness.Emit(emit, event)
}

var _ harness.Harness = (*Harness)(nil)
var _ harness.Steerer = (*Harness)(nil)
