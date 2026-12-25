package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"mcode/internal/agent/gate"
	"mcode/internal/agent/llm"
	"mcode/internal/agent/sandbox"
	"mcode/internal/agent/session"
	"mcode/internal/agent/tools"
	"mcode/internal/harness"
	"mcode/internal/redact"
)

var (
	retryBaseDelay = time.Second
	maxRetryDelay  = 60 * time.Second
)

type Options struct {
	Client    llm.Client
	Model     string
	Effort    string
	System    string
	Tools     []tools.Tool
	Env       tools.Env
	Mode      harness.PermissionMode
	Plan      bool
	Approver  harness.Approver
	Gate      *gate.Session
	Store     *session.Store
	SessionID string
	// HardLocked 与 HardLockOverride 来自看板任务执行会话，直接传给 gate.Input。
	HardLocked       bool
	HardLockOverride string
	// ContextWindow 是模型上下文窗口的 token 数，为 0 时使用默认值。
	ContextWindow int
	// CompactAt 返回自动压缩的触发点（tokens），每次模型调用前读取；为 nil 或返回 0 时只在接近窗口上限时压缩。
	CompactAt func() int
	// CompactRequested 取出并清空用户的手动压缩请求；可以为 nil。
	CompactRequested func() bool
	// Compactor 跨回合保存预写的摘要与缓存情况；为 nil 时只在本轮内预写，适合跑完就不再继续的会话。
	Compactor *Compactor
	// CompactOnly 只压缩已有会话，不追加用户消息，也不调用模型继续任务。
	CompactOnly bool
	// MaxTokens 返回每个模型请求的输出上限；为 nil 或返回 0 时由 llm 层按模型取默认值。
	MaxTokens func(model string) int
	// Steer 取出并清空待处理的插话文本，每条作为一条 user 消息追加；可以为 nil。
	Steer func() []string
	Emit  func(harness.Event)
}

type messageEntry struct {
	Type    string      `json:"type"`
	Message llm.Message `json:"message"`
}

// Run 执行一次用户回合，并逐条保存消息。
func Run(ctx context.Context, opts Options, prompt string, images []llm.Part) (runErr error) {
	id := opts.SessionID
	if id == "" {
		id = session.NewID()
	}
	if opts.Gate == nil {
		opts.Gate = &gate.Session{}
	}
	window := opts.ContextWindow
	if window <= 0 {
		window = defaultContextWindow
	}
	var messages []llm.Message
	hasFolded := false
	// contextTokens/contextMeasured 记录最近一次用量对应的上下文大小和消息数量，之后的消息按字符估算。
	var contextTokens, contextMeasured int
	var pending []llm.ToolCall
	failures := make(map[string]int)
	var usage harness.Usage
	var stopReason string
	var emitMu sync.Mutex
	emit := func(event harness.Event) {
		emitMu.Lock()
		defer emitMu.Unlock()
		_ = harness.Emit(opts.Emit, event)
	}
	toolOptions := func(call llm.ToolCall) Options {
		toolOpts := opts
		toolOpts.Env.OnOutput = func(chunk string) {
			if opts.Env.OnOutput != nil {
				opts.Env.OnOutput(chunk)
			}
			emit(harness.Event{Type: harness.EventToolOutput, ToolID: call.ID, ToolName: call.Name, Text: chunk})
		}
		return toolOpts
	}
	appendMessage := func(message llm.Message) error {
		if opts.Store != nil {
			if err := opts.Store.Append(id, messageEntry{Type: "message", Message: message}); err != nil {
				return err
			}
		}
		messages = append(messages, message)
		return nil
	}
	// appendSteers 把待处理的插话按 user 消息追加并返回条数。
	appendSteers := func() (int, error) {
		if opts.Steer == nil {
			return 0, nil
		}
		count := 0
		for _, text := range opts.Steer() {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if err := appendMessage(llm.Message{Role: "user", Content: []llm.Part{{Type: "text", Text: text}}}); err != nil {
				return count, err
			}
			count++
		}
		return count, nil
	}
	emit(harness.Event{Type: harness.EventSession, SessionID: id})
	defer func() {
		if ctx.Err() != nil {
			for _, call := range pending {
				err := appendMessage(toolMessage(call.ID, "Cancelled", true))
				if err != nil {
					emit(harness.Event{Type: harness.EventError, Err: err.Error()})
					runErr = errors.Join(ctx.Err(), err)
					break
				}
				emit(harness.Event{Type: harness.EventToolEnd, ToolID: call.ID, ToolName: call.Name, Output: "Cancelled", IsError: true})
			}
			if runErr == nil {
				runErr = ctx.Err()
			}
		}
		emit(harness.Event{Type: harness.EventUsage, Usage: &usage})
		emit(harness.Event{Type: harness.EventDone, StopReason: stopReason})
	}()
	if opts.ContextWindow > 0 {
		usage.ContextWindow = int64(opts.ContextWindow)
	}
	fail := func(err error) error {
		kind := ""
		var apiErr *llm.APIError
		if llm.IsContextOverflow(err) {
			kind = harness.ErrKindContextExhausted
		} else if errors.As(err, &apiErr) {
			switch apiErr.Status {
			case 429, 529:
				kind = harness.ErrKindRateLimited
			case 401, 403:
				kind = harness.ErrKindAPIKeyRejected
			default:
				kind = harness.ErrKindAPIError
			}
		}
		emit(harness.Event{Type: harness.EventError, Err: err.Error(), ErrKind: kind})
		return err
	}
	if opts.Store != nil && opts.SessionID != "" && opts.Store.Exists(id) {
		entries, err := opts.Store.Load(id)
		if err != nil {
			return fail(err)
		}
		messages = historyFromEntries(entries)
		hasFolded = len(foldedFromEntries(entries)) > 0
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	content := []llm.Part{{Type: "text", Text: prompt}}
	content = append(content, images...)
	duplicate := len(images) == 0 && len(messages) > 0 && isUserTurn(messages[len(messages)-1]) && messageText(messages[len(messages)-1]) == prompt
	if duplicate {
		for _, part := range messages[len(messages)-1].Content {
			if part.Type != "text" {
				duplicate = false
				break
			}
		}
	}
	if !duplicate && !opts.CompactOnly {
		if err := appendMessage(llm.Message{Role: "user", Content: content}); err != nil {
			return fail(err)
		}
	}
	emit(harness.Event{Type: harness.EventTurnAccepted})
	if opts.Client == nil {
		return fail(errors.New("agent: llm client is required"))
	}
	overhead := 0
	request := llm.Request{Model: opts.Model, Effort: opts.Effort, System: opts.System}
	addRecall := func() {
		if opts.Store == nil {
			return
		}
		for _, tool := range opts.Tools {
			if tool.Name == "recall" {
				return
			}
		}
		tool := recallTool(opts.Store, id)
		opts.Tools = append(opts.Tools, tool)
		request.Tools = append(request.Tools, llm.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
	}
	addUsage := func(used llm.Usage) {
		usage.InputTokens += int64(used.Input + used.CacheRead + used.CacheWrite)
		usage.OutputTokens += int64(used.Output)
		usage.CachedTokens += int64(used.CacheRead)
	}
	compactor := opts.Compactor
	if compactor == nil {
		compactor = &Compactor{}
		defer compactor.cancelDraft()
	}
	// compactLimit 返回自动压缩的触发点。
	compactLimit := func() int {
		limit := compactThreshold(window)
		if opts.CompactAt != nil {
			if at := opts.CompactAt(); at > 0 {
				// 触发点低于压缩后的保留量时，每轮都会重复压缩。
				limit = min(limit, max(at, overhead+2*keepRecentTokens(window)))
			}
		}
		return limit
	}
	finishCompaction := func(result *compactionResult) {
		messages = result.Messages
		contextTokens = result.After
		usage.ContextTokens = int64(result.After)
		contextMeasured = len(messages)
		emit(harness.Event{Type: harness.EventContextCompacted, CompactTokensBefore: int64(result.Before), CompactTokensAfter: int64(result.After)})
	}
	setRequestMessages := func() {
		request.Messages = append([]llm.Message(nil), messages...)
		request.CacheBreakpoints = nil
		for i, message := range request.Messages {
			if isSummaryMessage(message) {
				request.CacheBreakpoints = append(request.CacheBreakpoints, i)
			}
		}
	}
	// summarize 依次尝试预写的摘要、沿用原前缀的请求和截断后的独立请求。
	// overflowed 表示原请求已经超出窗口，不能再原样发送。
	summarize := func(input []llm.Message, overflowed bool) (*compactionResult, error) {
		// 只记用量，便于从日志核对缓存是否命中。
		logUsage := func(path string, used llm.Usage) {
			log.Printf("agent: compaction summary via %s: input=%d cached=%d output=%d", path, used.Input+used.CacheRead+used.CacheWrite, used.CacheRead, used.Output)
		}
		draft, err := compactor.takeDraft(ctx)
		if err != nil {
			return nil, err
		}
		if draft != nil {
			addUsage(draft.usage)
			logUsage("draft", draft.usage)
			if result := draft.apply(input, window, overhead, compactLimit()); result != nil {
				return result, nil
			}
		}
		cut := findCut(input, window)
		if cut <= 0 {
			return nil, nil
		}
		if !overflowed && compactor.warm(opts.Model) && estimateContextTokens(messages, contextTokens, contextMeasured) <= compactThreshold(window) {
			setRequestMessages()
			summary, used, err := summarizeInBand(ctx, opts.Client, request)
			addUsage(used)
			logUsage("in-band", used)
			if err == nil {
				return applySummary(input, cut, summary, overhead), nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			log.Printf("agent: in-band compaction failed, retrying standalone: %v", err)
		}
		result, err := compactMessages(ctx, opts.Client, opts.Model, input, window, overhead)
		if result != nil {
			addUsage(result.Usage)
			logUsage("standalone", result.Usage)
		}
		return result, err
	}
	compactNow := func(overflowed bool) (*compactionResult, error) {
		input := messages
		if opts.Store != nil {
			entries, err := opts.Store.Load(id)
			if err != nil {
				return nil, err
			}
			input = historyFromEntries(entries)
		}
		result, err := summarize(input, overflowed)
		if err != nil || result == nil {
			return nil, err
		}
		if opts.Store != nil {
			if err := opts.Store.Append(id, result.Entry); err != nil {
				return nil, err
			}
			addRecall()
		}
		finishCompaction(result)
		return result, nil
	}
	if opts.MaxTokens != nil {
		request.MaxTokens = opts.MaxTokens(opts.Model)
	}
	if opts.Plan {
		request.System += "\n\n" + gate.PlanModePrompt()
		if slices.ContainsFunc(opts.Tools, func(tool tools.Tool) bool { return tool.Name == harness.ExitPlanModeTool }) {
			request.System += " " + gate.PlanSubmitPrompt()
		}
	}
	if opts.Plan || opts.Mode == harness.ModeReadOnly {
		request.System += "\n\n" + gate.ReadOnlyPrompt(sandbox.IsReadOnly(opts.Env.Sandbox))
	}
	for _, tool := range opts.Tools {
		request.Tools = append(request.Tools, llm.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
	}
	if hasFolded {
		addRecall()
	}
	chars := len(request.System)
	for _, tool := range request.Tools {
		chars += len(tool.Name) + len(tool.Description) + len(tool.Parameters)
	}
	overhead = (chars + 3) / 4
	// draftSummary 在上下文接近触发点时后台预写摘要，到触发点直接替换，不用停下来等。
	draftSummary := func() {
		limit := compactLimit()
		used := estimateContextTokens(messages, contextTokens, contextMeasured)
		if used > limit-draftLead(limit) && used <= compactThreshold(window) {
			compactor.startDraft(ctx, opts.Client, request)
		}
	}
	// autoCompact 在本轮自动压缩失败后关闭，避免每次进入循环都重复请求摘要模型；
	// 上下文溢出触发的压缩重试不受它影响。
	autoCompact := true
	if opts.CompactOnly {
		usage.ContextTokens = int64(tokensForMessages(messages) + overhead)
		var result *compactionResult
		if len(messages) > 0 {
			var err error
			if result, err = compactNow(false); err != nil {
				return fail(err)
			}
		}
		if result == nil {
			emit(harness.Event{Type: harness.EventText, Text: "上下文还很短，不需要压缩。"})
		}
		return nil
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		requested := opts.CompactRequested != nil && opts.CompactRequested()
		compact := requested
		if !compact && autoCompact {
			compact = estimateContextTokens(messages, contextTokens, contextMeasured) > compactLimit()
		}
		if compact {
			// 压缩是为后续调用腾出空间；失败时保留原上下文继续，让模型调用自己给出结论。
			if _, err := compactNow(false); err != nil {
				autoCompact = autoCompact && requested
				log.Printf("agent: context compaction failed: %v", err)
			}
		}
		if _, err := appendSteers(); err != nil {
			return fail(err)
		}
		setRequestMessages()
		if autoCompact {
			draftSummary()
		}
		var response *llm.Response
		var err error
		// 本轮内最多因上下文溢出压缩重试一次，再溢出就返回原始错误。
		overflowRetried := false
		for attempt := 0; ; {
			var streamed strings.Builder
			response, err = opts.Client.Stream(ctx, request, func(delta llm.Delta) {
				if delta.Text == "" {
					return
				}
				switch delta.Type {
				case "text":
					streamed.WriteString(delta.Text)
					emit(harness.Event{Type: harness.EventText, Text: delta.Text})
				case "reasoning":
					emit(harness.Event{Type: harness.EventReasoning, Text: delta.Text})
				}
			})
			if err == nil || ctx.Err() != nil {
				break
			}
			if llm.IsContextOverflow(err) && !overflowRetried {
				overflowRetried = true
				if streamed.Len() > 0 {
					emit(harness.Event{Type: harness.EventTextRetract, Text: streamed.String()})
				}
				result, compactErr := compactNow(true)
				if compactErr != nil || result == nil {
					break
				}
				setRequestMessages()
				continue
			}
			retryAfter := llm.RetryAfterOf(err)
			if attempt == 3 || !retryable(err) || retryAfter > maxRetryDelay {
				if streamed.Len() > 0 {
					emit(harness.Event{Type: harness.EventTextRetract, Text: streamed.String()})
				}
				break
			}
			if streamed.Len() > 0 {
				emit(harness.Event{Type: harness.EventTextRetract, Text: streamed.String()})
			}
			delay := retryBaseDelay << attempt
			if retryAfter > delay {
				delay = retryAfter
			}
			if delay > maxRetryDelay {
				delay = maxRetryDelay
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			attempt++
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return fail(err)
		}
		if response == nil {
			return fail(errors.New("agent: empty llm response"))
		}
		stopReason = response.StopReason
		addUsage(response.Usage)
		compactor.observe(opts.Model, response.Usage)
		usage.ContextTokens = int64(response.Usage.Input + response.Usage.CacheRead + response.Usage.CacheWrite + response.Usage.Output)
		invalid := make(map[int]bool)
		for i := range response.Message.ToolCalls {
			if !json.Valid(response.Message.ToolCalls[i].Arguments) {
				invalid[i] = true
				response.Message.ToolCalls[i].Arguments = json.RawMessage(`{}`)
			}
		}
		if err := appendMessage(response.Message); err != nil {
			return fail(err)
		}
		contextTokens = response.Usage.Input + response.Usage.CacheRead + response.Usage.CacheWrite + response.Usage.Output
		if estimate := tokensForMessages(messages); estimate > contextTokens {
			contextTokens = estimate
		}
		contextMeasured = len(messages)
		pending = append([]llm.ToolCall(nil), response.Message.ToolCalls...)
		// 网关可能返回 finish_reason=stop 却带 tool_calls：只要响应里有工具调用就执行，
		// 否则会留下没有结果的孤立 tool_call。length 且参数残缺的分支保持原样。
		if len(response.Message.ToolCalls) == 0 && !(stopReason == "length" && len(invalid) > 0) {
			pending = nil
			// 模型已经给出最终回复：此时补到的新插话要继续跑一轮，不提前结束本轮。
			steered, err := appendSteers()
			if err != nil {
				return fail(err)
			}
			if steered > 0 {
				continue
			}
			switch stopReason {
			case "refusal", "content_filter":
				emit(harness.Event{Type: harness.EventError, Err: fmt.Sprintf("模型拒绝回答或内容被过滤（%s）", stopReason), ErrKind: harness.ErrKindAPIError})
			case "length":
				emit(harness.Event{Type: harness.EventError, Err: "回复达到输出上限被截断", ErrKind: harness.ErrKindAPIError})
			}
			// 用户阅读回复的时间正好用来预写；会话不会再继续时不写。
			if autoCompact && opts.Compactor != nil {
				setRequestMessages()
				draftSummary()
			}
			return nil
		}
		// 工具可能跑很久：先上报本次调用后的用量，界面才能在运行中提示压缩。
		progress := usage
		emit(harness.Event{Type: harness.EventUsage, Usage: &progress})
		toolLoop, endTurn := false, false
		for i := 0; i < len(response.Message.ToolCalls); {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			call := response.Message.ToolCalls[i]
			var batch []toolRun
			if !invalid[i] {
				if tool, verdict := resolveTool(opts, call); tool != nil && tool.ReadOnly && verdict.Action == gate.Allow {
					batch = append(batch, toolRun{call: call, tool: tool, verdict: verdict})
					for j := i + 1; j < len(response.Message.ToolCalls) && !invalid[j]; j++ {
						next := response.Message.ToolCalls[j]
						tool, verdict := resolveTool(opts, next)
						if tool == nil || !tool.ReadOnly || verdict.Action != gate.Allow {
							break
						}
						batch = append(batch, toolRun{call: next, tool: tool, verdict: verdict})
					}
				}
			}
			// 单个调用、非只读调用、需要审批的调用和无效调用都保持串行。
			if len(batch) < 2 {
				emit(harness.Event{Type: harness.EventToolStart, ToolID: call.ID, ToolName: call.Name, Input: call.Arguments})
				var result tools.Result
				if invalid[i] {
					result = tools.Result{Text: "Invalid or incomplete tool arguments", IsError: true}
				} else {
					func() {
						defer func() {
							if r := recover(); r != nil {
								result = tools.Result{Text: fmt.Sprintf("tool panicked: %v", r), IsError: true}
							}
						}()
						result = runTool(ctx, toolOptions(call), call)
					}()
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				endTurn = endTurn || result.EndTurn
				if trackToolFailure(failures, call, &result) {
					toolLoop = true
				}
				if err := appendMessage(toolMessage(call.ID, toolModelText(result), result.IsError)); err != nil {
					return fail(err)
				}
				pending = pending[1:]
				emit(harness.Event{Type: harness.EventToolEnd, ToolID: call.ID, ToolName: call.Name, Output: result.Text, IsError: result.IsError})
				emitChanges(emit, call.ID, result)
				i++
				continue
			}
			for _, item := range batch {
				emit(harness.Event{Type: harness.EventToolStart, ToolID: item.call.ID, ToolName: item.call.Name, Input: item.call.Arguments})
			}
			results := make([]tools.Result, len(batch))
			sem := make(chan struct{}, maxParallelTools)
			var wg sync.WaitGroup
			for index, item := range batch {
				wg.Add(1)
				go func(index int, item toolRun) {
					defer wg.Done()
					defer func() {
						if r := recover(); r != nil {
							results[index] = tools.Result{Text: fmt.Sprintf("tool panicked: %v", r), IsError: true}
						}
					}()
					sem <- struct{}{}
					defer func() { <-sem }()
					results[index] = executeTool(ctx, toolOptions(item.call), item.call, item.tool, item.verdict)
				}(index, item)
			}
			wg.Wait()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			for index, item := range batch {
				result := results[index]
				endTurn = endTurn || result.EndTurn
				if trackToolFailure(failures, item.call, &result) {
					toolLoop = true
				}
				if err := appendMessage(toolMessage(item.call.ID, toolModelText(result), result.IsError)); err != nil {
					return fail(err)
				}
				pending = pending[1:]
				emit(harness.Event{Type: harness.EventToolEnd, ToolID: item.call.ID, ToolName: item.call.Name, Output: result.Text, IsError: result.IsError})
				emitChanges(emit, item.call.ID, result)
			}
			i += len(batch)
		}
		if toolLoop {
			err := errors.New("同一个工具调用连续失败 4 次，已停止")
			emit(harness.Event{Type: harness.EventError, Err: err.Error(), ErrKind: harness.ErrKindToolLoop})
			return err
		}
		if endTurn {
			return nil
		}
	}
}

// emitChanges 为一组文件变更逐个发送 EventFileChange；没有逐文件变更时发送单条 Change。
func emitChanges(emit func(harness.Event), toolID string, result tools.Result) {
	changes := result.Changes
	if len(changes) == 0 && result.Change != nil {
		changes = []tools.FileChange{*result.Change}
	}
	for _, c := range changes {
		emit(harness.Event{
			Type: harness.EventFileChange, ToolID: toolID, Path: c.Path, Patch: c.Patch,
			BeforeHash: c.Before, AfterHash: c.After, Created: c.Created, TooLarge: c.TooLarge,
		})
	}
}

func toolModelText(result tools.Result) string {
	if result.ModelText != "" {
		return result.ModelText
	}
	return result.Text
}

func toolMessage(id, text string, isError bool) llm.Message {
	return llm.Message{Role: "tool", ToolCallID: id, Content: []llm.Part{{Type: "text", Text: text}}, IsError: isError}
}

func retryable(err error) bool {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var apiErr *llm.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Retryable
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

const (
	maxParallelTools         = 8
	toolFailureWarnThreshold = 2
	toolFailureStopThreshold = 4
)

var untrustedFrameEscaper = strings.NewReplacer(
	"</untrusted-data", `<\/untrusted-data`,
	"<untrusted-data", `<\untrusted-data`,
)

// toolCallKey 生成「工具名 + 规范化参数」的计数键。
func toolCallKey(call llm.ToolCall) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, call.Arguments); err == nil {
		return call.Name + "\x00" + buf.String()
	}
	return call.Name + "\x00" + string(call.Arguments)
}

// trackToolFailure 更新连续失败计数；达到警告阈值时追加提示，达到熔断阈值时返回 true。
func trackToolFailure(failures map[string]int, call llm.ToolCall, result *tools.Result) bool {
	key := toolCallKey(call)
	if !result.IsError {
		delete(failures, key)
		return false
	}
	failures[key]++
	count := failures[key]
	if count >= toolFailureWarnThreshold {
		warning := fmt.Sprintf("\n\n[mcode] This exact call (same tool, same input) has now failed %d times this turn. Do not run it again unchanged: read the error, check your assumptions, and change approach.", count)
		result.Text += warning
		if result.ModelText != "" {
			result.ModelText += warning
		}
	}
	return count >= toolFailureStopThreshold
}

// shouldRedactToolResult 判断工具输出是否需要做凭证脱敏。
// read、grep、find、ls 不脱敏：模型会拿读到的原文做 edit，脱敏会导致匹配失败。
func shouldRedactToolResult(name string) bool {
	switch name {
	case "bash", "bash_output", "web_fetch", "mcode_mcp_call":
		return true
	default:
		return strings.HasPrefix(name, "mcp__")
	}
}

// shouldWrapToolResult 判断工具输出是否需要包入不可信内容隔离框。
func shouldWrapToolResult(name string) bool {
	switch name {
	case "read", "grep", "find", "ls":
		return true
	default:
		return shouldRedactToolResult(name)
	}
}

// sanitizeToolResult 对外部工具执行结果按工具类别脱敏并用 <untrusted-data> 包框，结果写入 ModelText 而不改动 Text。
func sanitizeToolResult(name string, result tools.Result) tools.Result {
	redactOut := shouldRedactToolResult(name)
	wrapOut := shouldWrapToolResult(name)
	if !redactOut && !wrapOut {
		return result
	}
	text := result.Text
	if redactOut {
		text = redact.Secrets(text)
	}
	if wrapOut {
		escaped := untrustedFrameEscaper.Replace(text)
		text = fmt.Sprintf("<untrusted-data source=%q>\n%s\n</untrusted-data>", name, escaped)
	}
	result.ModelText = text
	return result
}

// toolRun 是一次已经解析好工具和门禁判定的调用。
type toolRun struct {
	call    llm.ToolCall
	tool    *tools.Tool
	verdict gate.Verdict
}

// resolveTool 查找工具并计算门禁决定。
func resolveTool(opts Options, call llm.ToolCall) (*tools.Tool, gate.Verdict) {
	var tool *tools.Tool
	for i := range opts.Tools {
		if opts.Tools[i].Name == call.Name {
			tool = &opts.Tools[i]
			break
		}
	}
	if tool == nil {
		return nil, gate.Verdict{}
	}
	verdict := gate.Check(gate.Input{Mode: opts.Mode, Plan: opts.Plan, Sandboxed: sandbox.IsReadOnly(opts.Env.Sandbox), HardLocked: opts.HardLocked, HardLockOverride: opts.HardLockOverride, ToolName: call.Name, ToolID: call.ID, Args: call.Arguments, ReadOnlyHint: tool.ReadOnly, WorkDir: opts.Env.WorkDir, AdditionalDirs: opts.Env.AdditionalDirs})
	return tool, verdict
}

// executeTool 处理 Deny/Ask 并执行工具。
func executeTool(ctx context.Context, opts Options, call llm.ToolCall, tool *tools.Tool, verdict gate.Verdict) tools.Result {
	if tool == nil {
		return tools.Result{Text: "Unknown tool: " + call.Name, IsError: true}
	}
	if verdict.Action == gate.Deny {
		return tools.Result{Text: verdict.Reason, IsError: true}
	}
	if verdict.Action == gate.Ask && !opts.Gate.Allowed(verdict.SessionKey) {
		response := harness.ApprovalResponse{Decision: harness.DecisionDeny}
		var err error
		if interactor, ok := opts.Approver.(harness.Interactor); ok && interactor != nil {
			response, err = interactor.Interact(ctx, verdict.Request)
		} else if opts.Approver != nil {
			response.Decision, err = opts.Approver.Approve(ctx, verdict.Request)
		}
		harness.AckDelivery(opts.Approver, verdict.Request, err)
		if err != nil {
			return tools.Result{Text: err.Error(), IsError: true}
		}
		for _, answers := range response.Answers {
			for _, answer := range answers {
				if strings.EqualFold(answer, "allow for session") {
					opts.Gate.Remember(verdict.SessionKey)
					response.Decision = harness.DecisionAllow
				}
			}
		}
		if response.Decision != harness.DecisionAllow {
			text := "User rejected the tool call"
			if strings.TrimSpace(response.Feedback) != "" {
				text += ": " + response.Feedback
			}
			return tools.Result{Text: text, IsError: true}
		}
	}
	if tool.Run == nil {
		return tools.Result{Text: "Tool has no implementation: " + call.Name, IsError: true}
	}
	result, err := tool.Run(ctx, opts.Env, call.Arguments)
	if err != nil {
		result = tools.Result{Text: err.Error(), IsError: true}
	}
	return sanitizeToolResult(call.Name, result)
}

func runTool(ctx context.Context, opts Options, call llm.ToolCall) tools.Result {
	tool, verdict := resolveTool(opts, call)
	return executeTool(ctx, opts, call, tool, verdict)
}
