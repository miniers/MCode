package remote

import "context"

// RecallDraft 为桌面输入区复用运行态撤回流程，但只撤回 messageID 这条末尾消息，拒绝删除已有输出的轮次。
func (b *MemoryBackend) RecallDraft(ctx context.Context, threadID, messageID string) (string, error) {
	result, err := b.recallTurn(ctx, threadID, messageID)
	return result.Prompt, err
}
