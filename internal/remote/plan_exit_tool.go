package remote

import (
	"context"
	"errors"
	"strings"
	"time"

	"mcode/internal/harness"
	"mcode/internal/mcp"
	"mcode/internal/providers/acp"
)

// planExitWaitSlice 是 ExitPlanMode 单次工具调用同步等待用户审批的上限。
// Vibe 的 Streamable HTTP 普通 MCP 请求超时为 30 秒，超时后请求 ctx 被取消且调用失败，
// 因此在 20 秒未出结果时先返回 pending 让模型重调续等。
var planExitWaitSlice = 20 * time.Second

type planExitResult struct {
	status   mcp.PlanExitStatus
	feedback string
	err      error
}

type pendingPlanExit struct {
	turnID  string
	planKey string
	resCh   chan planExitResult
	cancel  context.CancelFunc
}

// usesHostPlanExit 判断指定 provider 是否没有原生退出计划机制，需要借助宿主的 exit_plan_mode 工具。
func usesHostPlanExit(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case string(acp.AgentVibe),
		string(acp.AgentCursor),
		string(acp.AgentGrok),
		string(acp.AgentDevin),
		string(acp.AgentOpenCode),
		string(acp.AgentCline):
		return true
	default:
		return false
	}
}

// effectiveThreadProviderLocked 解析线程实际使用的 provider 标识；调用方必须持有 b.mu。
func (b *MemoryBackend) effectiveThreadProviderLocked(td *memoryThread) string {
	if td.summary.Provider != "" && td.summary.Provider != "memory" {
		return td.summary.Provider
	}
	if td.activeTurn != nil && td.activeTurn.h != nil {
		return string(td.activeTurn.h.Kind())
	}
	if b.defaultProvider != "" {
		return b.defaultProvider
	}
	return td.summary.Provider
}

// PlanExitUsable 报告指定线程当前是否可以使用宿主 exit_plan_mode 工具。
func (b *MemoryBackend) PlanExitUsable(threadID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	td, ok := b.threads[threadID]
	if !ok || td.runTurnID == "" || td.activeTurn == nil || td.activeTurn.turnID != td.runTurnID || td.activeTurn.approver == nil {
		return false
	}
	if !usesHostPlanExit(b.effectiveThreadProviderLocked(td)) {
		return false
	}
	mode := normalizeInteractionMode(td.summary.InteractionMode)
	if td.activeTurn.interactionMode != "" {
		mode = normalizeInteractionMode(td.activeTurn.interactionMode)
	}
	if mode == "plan" {
		return true
	}
	cur := b.planExits[threadID]
	return cur != nil && cur.turnID == td.runTurnID
}

// cancelPlanExitLocked 取消并清理线程名下未消费的计划退出待决项；调用方必须持有 b.mu。
func (b *MemoryBackend) cancelPlanExitLocked(threadID string) {
	if b.planExits == nil {
		return
	}
	entry, ok := b.planExits[threadID]
	if !ok {
		return
	}
	delete(b.planExits, threadID)
	if entry.cancel != nil {
		entry.cancel()
	}
}

func (b *MemoryBackend) consumePlanExit(threadID string, entry *pendingPlanExit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.planExits[threadID] == entry {
		delete(b.planExits, threadID)
	}
}

// ExitPlanMode 在当前线程的活跃计划轮次内发起 RequestKindPlan 审批并分段等待用户应答。
func (b *MemoryBackend) ExitPlanMode(ctx context.Context, threadID, plan string) (mcp.PlanExitStatus, string, error) {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok || td.runTurnID == "" || td.activeTurn == nil || td.activeTurn.turnID != td.runTurnID || td.activeTurn.approver == nil {
		b.mu.Unlock()
		return "", "", errors.New("plan exit is not active for this thread")
	}
	if !usesHostPlanExit(b.effectiveThreadProviderLocked(td)) {
		b.mu.Unlock()
		return "", "", errors.New("provider does not use host plan exit")
	}
	mode := normalizeInteractionMode(td.summary.InteractionMode)
	if td.activeTurn.interactionMode != "" {
		mode = normalizeInteractionMode(td.activeTurn.interactionMode)
	}
	turnID := td.activeTurn.turnID
	planKey := strings.TrimSpace(plan)
	entry := b.planExits[threadID]
	if entry == nil || entry.turnID != turnID || entry.planKey != planKey {
		if mode != "plan" {
			if entry != nil && entry.turnID != turnID {
				b.cancelPlanExitLocked(threadID)
			}
			b.mu.Unlock()
			return "", "", errors.New("thread is not in plan mode")
		}
		b.cancelPlanExitLocked(threadID)
		approver := td.activeTurn.approver
		ia, ok := approver.(harness.Interactor)
		if !ok {
			b.mu.Unlock()
			return "", "", errors.New("approver does not support interactive plan approval")
		}
		if b.ctx != nil && b.ctx.Err() != nil {
			err := b.ctx.Err()
			b.mu.Unlock()
			return "", "", err
		}
		baseCtx := b.ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		bgCtx, cancel := context.WithCancel(baseCtx)
		entry = &pendingPlanExit{
			turnID:  turnID,
			planKey: planKey,
			resCh:   make(chan planExitResult, 1),
			cancel:  cancel,
		}
		if b.planExits == nil {
			b.planExits = make(map[string]*pendingPlanExit)
		}
		b.planExits[threadID] = entry
		req := harness.ApprovalRequest{
			ToolID:    "exit_plan_mode",
			ToolName:  "exit_plan_mode",
			Kind:      harness.RequestKindPlan,
			Summary:   "Implement this plan",
			Plan:      plan,
			PlanNotes: true,
		}
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer cancel()
			resp, err := ia.Interact(bgCtx, req)
			if err != nil {
				harness.AckDelivery(approver, req, err)
				entry.resCh <- planExitResult{err: err}
				return
			}
			harness.AckDelivery(approver, req, nil)
			status := mcp.PlanExitRejected
			if resp.Decision == harness.DecisionAllow {
				status = mcp.PlanExitApproved
			}
			entry.resCh <- planExitResult{
				status:   status,
				feedback: strings.TrimSpace(resp.Feedback),
			}
		}()
	}
	b.mu.Unlock()

	select {
	case res := <-entry.resCh:
		b.consumePlanExit(threadID, entry)
		return res.status, res.feedback, res.err
	default:
	}

	timer := time.NewTimer(planExitWaitSlice)
	defer timer.Stop()

	select {
	case res := <-entry.resCh:
		b.consumePlanExit(threadID, entry)
		return res.status, res.feedback, res.err
	case <-ctx.Done():
		return mcp.PlanExitPending, "", nil
	case <-timer.C:
		return mcp.PlanExitPending, "", nil
	}
}
