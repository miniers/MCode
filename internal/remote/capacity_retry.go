package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"mcode/internal/providernotice"
	"mcode/internal/remote/wire"
)

// 满载/限流错误的自动重试：宿主按 providernotice 的退避规则计时并重发，
// 桌面端与 Web 端只读会话摘要里的 autoRetry 显示倒计时，经 CancelAutoRetry 取消。
// 进度只在内存里：宿主重启后不恢复计时，由用户手动继续。

func init() {
	RegisterMethod("threads.autoRetry.cancel", handleThreadsAutoRetryCancel)
}

// capacityRetry 是单个会话的自动重试进度，由 b.mu 保护。
type capacityRetry struct {
	progress    *wire.ThreadAutoRetry // 下发给客户端的快照，只整体替换不原地改
	attempts    int
	ladderUntil time.Time // 退避阶梯的有效期：期内再次失败接着往上走
	cancelTimer func() bool
}

func (r *capacityRetry) waiting() bool { return r.progress != nil && r.progress.NextAt != "" }

// stop 停止计时并清掉进度；保留已重试次数，让下一次失败接着往上退避。
func (r *capacityRetry) stop() {
	if r.cancelTimer != nil {
		r.cancelTimer()
		r.cancelTimer = nil
	}
	r.progress = nil
}

// armCapacityRetryLocked 在一轮出错结束后安排自动重试，返回是否已安排（需已持有 b.mu）。
// 子代理与看板任务的失败由各自的调度方处理，这里不插手。
func (b *MemoryBackend) armCapacityRetryLocked(td *memoryThread, turnID string) bool {
	r := &td.autoRetry
	r.stop()
	if b.ctx.Err() != nil || td.isHelper || td.parentThreadID != "" || isHelperThread(td.summary) ||
		td.summary.TaskID != nil || b.stewardLocked(td) || b.swarmBusyLocked(td) {
		return false
	}
	var errMsg *wire.ThreadMessage
	for i := len(td.messages) - 1; i >= 0 && errMsg == nil; i-- {
		m := &td.messages[i]
		if m.TurnID != nil && *m.TurnID == turnID && m.Kind != nil && *m.Kind == "error" {
			errMsg = m
		}
	}
	if errMsg == nil {
		return false
	}
	kind, _ := providernotice.Classify(derefString(errMsg.ErrKind), errMsg.Text)
	if !providernotice.RetryWorthwhile(kind, errMsg.Text) {
		return false
	}

	now := b.nowLocked()
	if !now.Before(r.ladderUntil) {
		r.attempts = 0
	}
	r.ladderUntil = now.Add(providernotice.RetryLadderWindow)
	if r.attempts >= providernotice.RetryMaxAttempts {
		r.progress = &wire.ThreadAutoRetry{MessageID: errMsg.ID, Attempt: r.attempts, MaxAttempts: providernotice.RetryMaxAttempts}
		return false
	}
	delay := providernotice.RetryDelay(r.attempts)
	progress := &wire.ThreadAutoRetry{
		MessageID:   errMsg.ID,
		Attempt:     r.attempts + 1,
		MaxAttempts: providernotice.RetryMaxAttempts,
		NextAt:      now.Add(delay).Format(time.RFC3339Nano),
	}
	r.progress = progress
	threadID := td.summary.ID
	r.cancelTimer = scheduleAfter(b.afterFunc, delay, func() { b.fireCapacityRetry(threadID, progress) })
	return true
}

// fireCapacityRetry 到点重发「继续」；等待期间已取消、已开始新一轮、已归档或休眠的会话不再发送。
func (b *MemoryBackend) fireCapacityRetry(threadID string, progress *wire.ThreadAutoRetry) {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok || td.autoRetry.progress != progress {
		b.mu.Unlock()
		return
	}
	td.autoRetry.stop()
	send := b.ctx.Err() == nil && td.phase == phaseIdle && !td.summary.IsArchived && !td.summary.IsDormant
	if send {
		td.autoRetry.attempts++
	}
	b.mu.Unlock()
	if send {
		_, err := b.SendMessage(b.ctx, wire.SendMessageParams{ThreadID: threadID, Text: providernotice.ContinueCapacity})
		if err == nil {
			return
		}
		log.Printf("capacity retry thread=%s: %v", threadID, err)
	}
	b.RepublishThreadSummary(threadID)
}

// CancelAutoRetry 取消这条错误的自动重试；没有在等待，或等待的是另一条错误时什么也不做。
func (b *MemoryBackend) CancelAutoRetry(threadID, messageID string) error {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return fmt.Errorf("thread %s not found", threadID)
	}
	if !td.autoRetry.waiting() || td.autoRetry.progress.MessageID != messageID {
		b.mu.Unlock()
		return nil
	}
	td.autoRetry.stop()
	td.autoRetry = capacityRetry{}
	b.mu.Unlock()
	b.RepublishThreadSummary(threadID)
	return nil
}

// handleThreadsAutoRetryCancel 实现 threads.autoRetry.cancel。
func handleThreadsAutoRetryCancel(_ context.Context, d *Dispatcher, _ Conn, params json.RawMessage) (any, error) {
	var p wire.ThreadsAutoRetryCancelParams
	if err := decodeExtParams(params, &p); err != nil {
		return nil, err
	}
	if !isValidUUID(p.ThreadID) {
		return nil, ExtInvalidParams("Invalid params: 'threadID' must be a valid UUID")
	}
	if p.MessageID == "" {
		return nil, ExtInvalidParams("Invalid params: 'messageID' is required")
	}
	backend, ok := d.backend.(interface {
		CancelAutoRetry(threadID, messageID string) error
	})
	if !ok {
		return nil, ExtNotImplemented()
	}
	if err := backend.CancelAutoRetry(p.ThreadID, p.MessageID); err != nil {
		return nil, &ExtError{Code: wire.ErrCodeResourceNotFound, Message: err.Error()}
	}
	return wire.ThreadsAutoRetryCancelResult{OK: true}, nil
}
