package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// swarmDelegateToolName 是编排派发工具名；只对编排开启的主会话可见。
const swarmDelegateToolName = "swarm_delegate"

// swarmMessageToolName 是主会话向待定稿设计 bee 转达用户回复的工具名；可见性与 swarm_delegate 一致。
const swarmMessageToolName = "swarm_message"

// SwarmHooks 把编排派发器接给 swarm_delegate 工具。编排在 MCP 服务之后才接线，
// 所以由 app 用 Server.SetSwarm 注入；没有注入时工具既不列出也不能调用。
type SwarmHooks struct {
	// Available 报告该会话能否使用工具（编排开启的主会话）。
	Available func(threadID string) bool
	// Delegate 派发一批条目，返回给模型看的结果文本。条目的键与 ```swarm 块里的一致。
	Delegate func(ctx context.Context, threadID string, entries []map[string]any) (string, error)
	// Message 把主会话中用户对待定稿设计 bee 的反馈原话转达给该 bee。
	Message func(ctx context.Context, leadThreadID, bee, text string) error
	// IsDesignBee 报告指定线程是否属于设计档位 bee。
	IsDesignBee func(threadID string) bool
	// FinalizeDesign 在设计 bee 自己的回合内或待定稿状态下触发定稿。
	FinalizeDesign func(ctx context.Context, beeThreadID string) error
}

// SetSwarm 并发安全地设置编排钩子。
func (s *Server) SetSwarm(hooks *SwarmHooks) {
	s.swarmMu.Lock()
	defer s.swarmMu.Unlock()
	s.swarm = hooks
}

func (s *Server) swarmHooks() *SwarmHooks {
	s.swarmMu.RLock()
	defer s.swarmMu.RUnlock()
	return s.swarm
}

// swarmAvailable 判断请求所在的会话能否使用 swarm_delegate；没有会话作用域的共享端点一律不能。
func (s *Server) swarmAvailable(ctx context.Context) bool {
	return swarmUsable(s.swarmHooks(), ctx)
}

// swarmUsable 用调用方已取到的钩子做判定，tools/list 与 tools/call 因此共用同一条规则，
// 也让 tools/call 之后复用同一个钩子指针，避免两次取钩子之间被 SetSwarm(nil) 置空。
func swarmUsable(hooks *SwarmHooks, ctx context.Context) bool {
	threadID := scopeThreadID(ctx)
	return threadID != "" && hooks != nil && hooks.Available != nil && hooks.Delegate != nil && hooks.Available(threadID)
}

// swarmMessageUsable 与 swarmUsable 共用同一可见性与调用校验，仅在 Message 钩子已接线时放行。
func swarmMessageUsable(hooks *SwarmHooks, ctx context.Context) bool {
	threadID := scopeThreadID(ctx)
	return threadID != "" && hooks != nil && hooks.Available != nil && hooks.Message != nil && hooks.Available(threadID)
}

// filterSwarmTool 在 tools/list 里隐藏该会话用不了的编排与设计定稿工具。
func (s *Server) filterSwarmTool(r *http.Request, tools []ToolDefinition) []ToolDefinition {
	hooks := s.swarmHooks()
	ctx := r.Context()
	allowDelegate := swarmUsable(hooks, ctx)
	allowMessage := swarmMessageUsable(hooks, ctx)
	allowFinalize := designFinalizeUsable(hooks, ctx)
	if allowDelegate && allowMessage && allowFinalize {
		return tools
	}
	out := make([]ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		switch tool.Name {
		case swarmDelegateToolName:
			if !allowDelegate {
				continue
			}
		case swarmMessageToolName:
			if !allowMessage {
				continue
			}
		case designFinalizeToolName:
			if !allowFinalize {
				continue
			}
		}
		out = append(out, tool)
	}
	return out
}

func (r *Registry) registerSwarmTools(s *Server) {
	str := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	r.Register(ToolDefinition{
		Name: swarmDelegateToolName,
		// Claude Code 默认延迟加载 MCP 工具，lead 会误以为工具不可用而退回 swarm 代码块。
		Meta: map[string]any{"anthropic/alwaysLoad": true},
		Description: "Hand work to helper agents (bees). Each entry starts a bee right away. Write your message to the user first and call this at the end of your reply; order entries by start time. " +
			"Entries have the same fields as an entry of the ```swarm block, and unlike the block a prompt here may contain code fences. " +
			"The result says how many bees were started and why any were not. " +
			"Use this for work that changes files: every bee gets its own worktree, review and merge. For read-only investigation use the subagent tool instead.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tasks": map[string]any{
					"type":        "array",
					"description": "Bees to start. Each is an object: prompt (required, full standalone instructions naming the files and acceptance criteria), task (short title), and optionally bee, tier, skills (array of names), files (array of repo-relative paths this bee will edit), project, provider, model, profile, pair, acceptance, replaces (name of a running bee this entry supersedes; mcode stops that bee before starting this one).",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"prompt":     str("Full standalone instructions for the bee."),
							"task":       str("Short title."),
							"bee":        str("Name from the roster."),
							"replaces":   str("Name of a running bee this entry supersedes; mcode stops that bee before starting this one. Use it only when a running bee's brief must change."),
							"reworkOf":   str("Name or thread id of a finished bee whose review or acceptance failed; with rerun it targets that bee's kept copy."),
							"rerun":      map[string]any{"type": "boolean", "description": "With reworkOf and acceptance: rerun the corrected acceptance commands on that bee's kept copy instead of starting a bee. The prompt can be a short note."},
							"tier":       str("Tier id or name."),
							"project":    str("Another project to work in."),
							"provider":   str("Provider override."),
							"model":      str("Model override."),
							"profile":    str("Profile override."),
							"pair":       str("Lead and bee model pair."),
							"acceptance": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Shell commands mcode runs from the root of the bee's copy after it reports; use relative paths; the change merges only if every command exits 0; go test must use -run for this change's tests; grep -q, a leading timeout and go test without -run are rejected"},
							"skills":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"files":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional repo-relative paths of files this bee will edit; used to queue overlapping edits while letting disjoint bees run in parallel."},
						},
						"required": []string{"prompt"},
					},
				},
			},
			"required": []string{"tasks"},
		},
		IsWrite: true,
		Handler: handleSwarmDelegate,
	})
	r.Register(ToolDefinition{
		Name: swarmMessageToolName,
		Meta: map[string]any{"anthropic/alwaysLoad": true},
		Description: "Forward the user's exact reply in the lead session (option selection, revision feedback, or confirmation to finalize) to an awaiting-finalize design bee. " +
			"Do not restart or replace the bee using swarm_delegate replaces; this tool applies only to design bees currently awaiting finalization.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"bee":     str("Name or thread ID of the awaiting-finalize design bee."),
				"message": str("The user's exact feedback or decision to forward to the bee."),
			},
			"required": []string{"bee", "message"},
		},
		IsWrite: true,
		Handler: handleSwarmMessage,
	})
}

func handleSwarmDelegate(tc ToolContext, args map[string]any) ToolResult {
	// 钩子只取一次：判定与派发用同一个指针，中途 SetSwarm(nil) 也不会让后面拿到 nil。
	// 与 tools/list 同一判定：用不了的工具按未知工具拒绝，不暴露它存在。
	hooks := tc.Server.swarmHooks()
	if !swarmUsable(hooks, tc.Context) {
		return toolError(CodeNotFound, "Unknown tool: "+swarmDelegateToolName, false)
	}
	raw, _ := args["tasks"].([]any)
	entries := make([]map[string]any, 0, len(raw))
	ignored := 0
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			ignored++
			continue
		}
		// 与下游 swarm.ParseEntry 同一判定：prompt 是 TrimSpace 后非空的字符串，否则这条派不出去。
		if prompt, ok := entry["prompt"].(string); !ok || strings.TrimSpace(prompt) == "" {
			ignored++
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return toolError(CodeInvalidArguments, "tasks must be a non-empty array of objects, each with a prompt", false)
	}
	text, err := hooks.Delegate(tc.Context, scopeThreadID(tc.Context), entries)
	if err != nil {
		return toolError(CodeInternal, err.Error(), false)
	}
	// 措辞与 internal/app/swarm_wiring.go 里的忽略提示保持一致，让模型知道哪些条目被丢掉。
	if ignored > 0 {
		text += fmt.Sprintf(" %d entry(ies) ignored: no prompt.", ignored)
	}
	return toolSuccess(text)
}

func handleSwarmMessage(tc ToolContext, args map[string]any) ToolResult {
	hooks := tc.Server.swarmHooks()
	if !swarmMessageUsable(hooks, tc.Context) {
		return toolError(CodeNotFound, "Unknown tool: "+swarmMessageToolName, false)
	}
	bee, _ := args["bee"].(string)
	bee = strings.TrimSpace(bee)
	if bee == "" {
		return toolError(CodeInvalidArguments, "Missing required argument: 'bee'.", false)
	}
	message, _ := args["message"].(string)
	message = strings.TrimSpace(message)
	if message == "" {
		return toolError(CodeInvalidArguments, "Missing required argument: 'message'.", false)
	}
	if err := hooks.Message(tc.Context, scopeThreadID(tc.Context), bee, message); err != nil {
		return toolError(CodeInternal, err.Error(), false)
	}
	return toolSuccess("Forwarded user message to design bee.")
}
