package mcodeui

import "testing"

// TestTakeStreamReveal_ExistingMessageShowsAtOnce 验证打开会话时已存在的正文
// 不会走逐字揭示：重新打开一个正在运行的会话，历史回答应立刻完整显示。
func TestTakeStreamReveal_ExistingMessageShowsAtOnce(t *testing.T) {
	s := &chatState{}
	existing := Message{ID: "m1", Role: "assistant", Text: "打开会话前就已经写好的完整回答"}
	s.markRevealBaselineLocked([]Message{existing})

	if s.takeStreamReveal(existing) {
		t.Fatal("打开会话时已有的正文不应逐字揭示")
	}
	// 没有新增内容时反复渲染仍保持静态。
	if s.takeStreamReveal(existing) {
		t.Fatal("正文未增长时不应切换为逐字揭示")
	}
}

// TestTakeStreamReveal_NewMessageStreams 验证打开会话之后才出现的消息照常逐字展示。
func TestTakeStreamReveal_NewMessageStreams(t *testing.T) {
	s := &chatState{}
	s.markRevealBaselineLocked(nil)

	first := Message{ID: "m2", Role: "assistant", Text: "新"}
	if !s.takeStreamReveal(first) {
		t.Fatal("打开后新出现的消息应逐字揭示")
	}
	grown := Message{ID: "m2", Role: "assistant", Text: "新到达的一段"}
	if s.takeStreamReveal(grown) {
		t.Fatal("新消息后续重建应返回 false 以整段铺满")
	}
}

// TestTakeStreamReveal_IncrementAfterOpen 验证打开会话后的第一次及后续增量均整段铺满，
// 不重播逐字淡入。
func TestTakeStreamReveal_IncrementAfterOpen(t *testing.T) {
	s := &chatState{}
	s.markRevealBaselineLocked([]Message{{ID: "m3", Role: "assistant", Text: "打开时已有"}})

	firstIncrement := Message{ID: "m3", Role: "assistant", Text: "打开时已有 + 新到的第一部分"}
	if s.takeStreamReveal(firstIncrement) {
		t.Fatal("打开后的第一次增量应整段铺满，避免从头重播")
	}
	nextIncrement := Message{ID: "m3", Role: "assistant", Text: "打开时已有 + 新到的第一部分，继续增长"}
	if s.takeStreamReveal(nextIncrement) {
		t.Fatal("后续增量应继续返回 false 以整段铺满")
	}
}

// TestTakeStreamReveal_EmptyIDStreams 验证没有消息 ID 时保持原有流式行为。
func TestTakeStreamReveal_EmptyIDStreams(t *testing.T) {
	s := &chatState{}
	if !s.takeStreamReveal(Message{Role: "assistant", Text: "无 ID"}) {
		t.Fatal("缺少消息 ID 时应保持流式渲染")
	}
}

// TestTakeStreamReveal_RemountShowsAtOnce 验证流式消息仅首次挂载返回 true，
// 连续帧与滚出视口重新挂载后均返回 false（走 View 铺满当前全文）。
func TestTakeStreamReveal_RemountShowsAtOnce(t *testing.T) {
	s := &chatState{}
	advanceFrame := func() {
		s.mu.Lock()
		s.revealFrame++
		s.mu.Unlock()
	}

	msg := Message{ID: "m4", Role: "assistant", Text: "流式"}
	// 首帧：新消息逐字揭示。
	advanceFrame()
	if !s.takeStreamReveal(msg) {
		t.Fatal("新消息首帧应返回 true")
	}

	// 连续多帧渲染：均返回 false，不再重播淡入。
	for i := 0; i < 10; i++ {
		advanceFrame()
		msg.Text += "增量"
		if s.takeStreamReveal(msg) {
			t.Fatalf("第 %d 个连续帧应返回 false 以整段铺满", i+1)
		}
	}

	// 模拟滚出视口：只推进帧计数，不调用 takeStreamReveal。
	advanceFrame()
	advanceFrame()

	// 滚回视口重新挂载那一帧：返回 false，由 View 一次铺满当前全文。
	advanceFrame()
	msg.Text += "滚出期间新增"
	if s.takeStreamReveal(msg) {
		t.Fatal("跳帧后重新挂载首帧应返回 false 以整段铺满")
	}

	// 再下一帧：继续返回 false 整段铺满新增内容。
	advanceFrame()
	msg.Text += "后续"
	if s.takeStreamReveal(msg) {
		t.Fatal("重新挂载的下一帧应继续返回 false")
	}
}

// TestStreamRevealOnlyOnFirstMount 验证同一条新消息仅首次挂载返回 true，
// 后续帧增长正文后返回 false 并同步推进 revealProgress[m.ID].shown。
func TestStreamRevealOnlyOnFirstMount(t *testing.T) {
	s := &chatState{}
	s.markRevealBaselineLocked(nil)

	msg := Message{ID: "m5", Role: "assistant", Text: "第一段"}
	if !s.takeStreamReveal(msg) {
		t.Fatal("新消息首次调用 takeStreamReveal 应返回 true")
	}

	s.mu.Lock()
	s.revealFrame++
	s.mu.Unlock()
	msg.Text += "第二段"
	if s.takeStreamReveal(msg) {
		t.Fatal("同一条消息后续调用 takeStreamReveal 应返回 false")
	}

	s.mu.Lock()
	st := s.revealProgress[msg.ID]
	s.mu.Unlock()
	if st == nil || st.shown != len(msg.Text) {
		t.Fatalf("期望 shown=%d，实际=%v", len(msg.Text), st)
	}
}
