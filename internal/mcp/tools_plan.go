package mcp

import (
	"context"
	"net/http"
	"strings"
)

const exitPlanModeToolName = "exit_plan_mode"

// PlanExitStatus 表示宿主处理 exit_plan_mode 审批的当前结果状态。
type PlanExitStatus string

const (
	PlanExitApproved PlanExitStatus = "approved"
	PlanExitRejected PlanExitStatus = "rejected"
	PlanExitPending  PlanExitStatus = "pending"
)

// PlanExitHooks 把宿主的计划退出审批接给 exit_plan_mode 工具。
// 没有注入时工具既不列出也不能调用。
type PlanExitHooks struct {
	Usable       func(threadID string) bool
	ExitPlanMode func(ctx context.Context, threadID, plan string) (status PlanExitStatus, feedback string, err error)
}

// SetPlanExit 并发安全地设置计划退出钩子。
func (s *Server) SetPlanExit(hooks *PlanExitHooks) {
	s.planExitMu.Lock()
	defer s.planExitMu.Unlock()
	s.planExit = hooks
}

func (s *Server) planExitHooks() *PlanExitHooks {
	s.planExitMu.RLock()
	defer s.planExitMu.RUnlock()
	return s.planExit
}

func planExitUsable(hooks *PlanExitHooks, ctx context.Context) bool {
	threadID := scopeThreadID(ctx)
	return threadID != "" && hooks != nil && hooks.Usable != nil && hooks.ExitPlanMode != nil && hooks.Usable(threadID)
}

func (s *Server) filterPlanExitTool(r *http.Request, tools []ToolDefinition) []ToolDefinition {
	if planExitUsable(s.planExitHooks(), r.Context()) {
		return tools
	}
	out := make([]ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		if tool.Name == exitPlanModeToolName {
			continue
		}
		out = append(out, tool)
	}
	return out
}

func (r *Registry) registerPlanTools(s *Server) {
	r.Register(ToolDefinition{
		Name:        exitPlanModeToolName,
		Meta:        map[string]any{"anthropic/alwaysLoad": true},
		Description: "Submit your finished plan for the user's approval while in plan mode; on approval, implement it.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"plan": map[string]any{
					"type":        "string",
					"description": "The full plan to submit for user approval.",
				},
			},
			"required": []string{"plan"},
		},
		IsWrite: false,
		Handler: handleExitPlanMode,
	})
}

func handleExitPlanMode(tc ToolContext, args map[string]any) ToolResult {
	hooks := tc.Server.planExitHooks()
	if !planExitUsable(hooks, tc.Context) {
		return toolError(CodeNotFound, "Unknown tool: "+exitPlanModeToolName, false)
	}
	plan, _ := args["plan"].(string)
	if strings.TrimSpace(plan) == "" {
		return toolError(CodeInvalidArguments, "plan must be a non-empty string", false)
	}
	status, feedback, err := hooks.ExitPlanMode(tc.Context, scopeThreadID(tc.Context), plan)
	if err != nil {
		return toolError(CodeInternal, err.Error(), false)
	}
	switch status {
	case PlanExitApproved:
		msg := "The user approved the plan. Plan mode is off; implement the plan now."
		if fb := strings.TrimSpace(feedback); fb != "" {
			msg += "\n\n" + fb
		}
		return toolSuccess(msg)
	case PlanExitPending:
		return toolSuccess("The user has not answered yet. Call exit_plan_mode again with the same plan to keep waiting. Do not start implementing until it is approved.")
	case PlanExitRejected:
		msg := "The user rejected the plan."
		if fb := strings.TrimSpace(feedback); fb != "" {
			msg += " Feedback: " + fb
		}
		msg += " Revise the plan and call exit_plan_mode again."
		return toolSuccess(msg)
	default:
		return toolError(CodeInternal, "unexpected plan exit status: "+string(status), false)
	}
}
