package mcodeui

import (
	"sync"
	"time"

	"mcode/internal/providernotice"
)

// errorRetryInFlight 记录正在重新上传附件、还没发出去的「重试」，避免重复点击叠加多次发送。
var (
	errorRetryMu       sync.Mutex
	errorRetryInFlight = make(map[string]bool)
)

// beginErrorRetry 尝试把这条错误标记为「重试中」，已经在重试时返回 false。
func beginErrorRetry(messageID string) bool {
	if messageID == "" {
		return false
	}
	errorRetryMu.Lock()
	defer errorRetryMu.Unlock()
	if errorRetryInFlight[messageID] {
		return false
	}
	errorRetryInFlight[messageID] = true
	return true
}

// errorRetryInProgress 读取这条错误是否正在重试，用于把按钮显示成进行中。
func errorRetryInProgress(messageID string) bool {
	if messageID == "" {
		return false
	}
	errorRetryMu.Lock()
	defer errorRetryMu.Unlock()
	return errorRetryInFlight[messageID]
}

// finishErrorRetry 清除「重试中」标记并请求重绘，让按钮恢复可点击。
func finishErrorRetry(s *chatState, messageID string) {
	if messageID != "" {
		errorRetryMu.Lock()
		delete(errorRetryInFlight, messageID)
		errorRetryMu.Unlock()
	}
	if s != nil {
		s.invalidate()
	}
}

// retryErrorMessage 点「继续」时发送一条从中断处往下做的提示，而不是把上一条用户消息重发一遍。
// 重发用户消息会把已经完成的那部分工作丢掉，同一份上下文也要再喂一遍。
func retryErrorMessage(s *chatState, m Message) {
	if s == nil || m.ID == "" || s.client == nil {
		return
	}
	if !beginErrorRetry(m.ID) {
		// 已经在发（自动重试刚刚到点，或者用户连点了两下）：不重复发送。
		return
	}
	s.invalidate()
	s.sendMessage(continuationPromptFor(m))
	finishErrorRetry(s, m.ID)
}

// continuationPromptFor 按中断原因选继续提示的文案：满载/限流说清是被模型挡住的。
func continuationPromptFor(m Message) string {
	kind, _ := providernotice.Classify(m.ErrKind, m.Text)
	return providernotice.ContinuePrompt(kind)
}

// threadAutoRetry 返回当前会话里这条错误的自动重试进度，没有时返回零值。
func (s *chatState) threadAutoRetry(messageID string) AutoRetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.threads {
		if s.threads[i].ID == s.selectedThreadID && s.threads[i].AutoRetry.MessageID == messageID {
			return s.threads[i].AutoRetry
		}
	}
	return AutoRetry{}
}

// cancelCapacityRetry 让宿主取消这条错误的自动重试；界面随宿主推送的会话摘要刷新。
func (s *chatState) cancelCapacityRetry(m Message) {
	if s == nil || m.ID == "" || s.client == nil {
		return
	}
	threadID := s.chatSelectedThreadID()
	go func() {
		if err := s.client.CancelAutoRetry(threadID, m.ID); err != nil {
			s.setToast(err.Error())
		}
	}()
}

// capacityRetrySeconds 把剩余等待换算成界面上显示的正整数秒。
func capacityRetrySeconds(remaining time.Duration) int {
	if remaining <= 0 {
		return 0
	}
	secs := int(remaining / time.Second)
	if remaining%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	return secs
}
