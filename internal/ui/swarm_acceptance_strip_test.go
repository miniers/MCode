package mcodeui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func setupAcceptanceStripFloatTest(t *testing.T, leadID, beeID, lastText string) (*chatState, *swarmPanelState, []Message) {
	t.Helper()
	msgs := make([]Message, 0, 25)
	for i := 0; i < 24; i++ {
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("%s-m-%d", beeID, i),
			Role:      "user",
			Kind:      "text",
			IsFinal:   true,
			TurnIndex: i,
			Text:      fmt.Sprintf("子代理历史消息 %d", i),
		})
	}
	msgs = append(msgs, Message{
		ID:        beeID + "-last",
		Role:      "user",
		Kind:      "text",
		IsFinal:   true,
		TurnIndex: 24,
		Text:      lastText,
	})

	fake := NewFakeClient()
	fake.SetMessages(beeID, msgs)
	s := newChatState(fake)
	s.selectedThreadID = leadID
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.loadedFor = leadID
	hp.setStateLocked(SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: leadID,
		Bees: []SwarmBee{{
			ThreadID:     beeID,
			Name:         "Birch",
			Task:         "验收列表底部可见性",
			Status:       "completed",
			PendingMerge: true,
			ReviewState:  "running",
		}},
	})
	swarmPanelMu.Unlock()

	resetSwarmFloatRefactorGlobals(leadID)
	swarmFloatMu.Lock()
	swarmBeeSeenActive[leadID] = map[string]bool{beeID: true}
	swarmFloatMu.Unlock()
	t.Cleanup(func() {
		closeEmbeddedBees(s)
		resetSwarmFloatRefactorGlobals(leadID)
	})
	return s, hp, msgs
}

func setAcceptanceStripState(s *chatState, hp *swarmPanelState, step int, startedAt time.Time) {
	swarmPanelMu.Lock()
	st := hp.state
	st.Bees = slices.Clone(st.Bees)
	st.Bees[0].Acceptance = []string{"true", "go test ./internal/ui/"}
	st.Bees[0].AcceptanceStep = step
	st.Bees[0].AcceptanceStartedAt = startedAt
	hp.setStateLocked(st)
	swarmPanelMu.Unlock()
	publishSwarmState(s)
}

func waitAcceptanceFloatReady(t *testing.T, tt *ui.Tester, s *chatState, beeID, lastText string, wantMsgs int) *chatState {
	t.Helper()
	tt.Frame()
	var child *chatState
	waitFor(t, tt, func() bool {
		embeddedMu.Lock()
		if entry := embeddedBees[embeddedBeeKey{s, beeID}]; entry != nil {
			child = entry.state
		}
		embeddedMu.Unlock()
		if child == nil || child.chatList.list == nil {
			return false
		}
		_, ok := tt.Find(lastText)
		return ok && len(child.timelineCacheItems) == wantMsgs
	})
	return child
}

func TestSwarmAcceptanceStripKeepsListBottomVisible(t *testing.T) {
	const lastText = "最后一行第1行\n最后一行第2行\n最后一行第3行\n最后一行底部"

	t.Run("展示最后一行时验收条出现保持显示底部", func(t *testing.T) {
		const leadID = "lead-acceptance-strip-bottom"
		const beeID = "h-acceptance-strip-bottom"
		s, hp, msgs := setupAcceptanceStripFloatTest(t, leadID, beeID, lastText)

		var now time.Time
		tt := ui.NewTesterWith(func() {
			if now.IsZero() {
				now = ui.Current().Now()
			}
			renderSwarmBeeFloats(s)
		}, 1600, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})

		child := waitAcceptanceFloatReady(t, tt, s, beeID, lastText, len(msgs))
		// 轻微上滚，保留最后一行在可见范围内但退出 AtEnd/FollowEnd 追底态。
		tt.Scroll(child.chatList.list.Bounds().Center(), 0, -45)
		tt.Frame()

		_, last := child.chatList.Visible()
		if last != len(msgs) {
			t.Fatalf("轻微上滚后仍应包含最后一行：last=%d want=%d", last, len(msgs))
		}
		if child.chatList.AtEnd() {
			t.Fatal("轻微上滚后列表不应处于贴底追底状态")
		}

		setAcceptanceStripState(s, hp, 1, now)
		waitFor(t, tt, func() bool {
			_, ok := tt.Find("验收进度")
			return ok
		})
		tt.Frame()

		acceptRect, ok := tt.Find("验收进度")
		if !ok {
			t.Fatal("未找到验收进度条")
		}
		lastRect, ok := tt.Find(lastText)
		if !ok {
			t.Fatal("验收条出现后未找到最后一行文本")
		}
		if lastRect.Y+lastRect.H > acceptRect.Y {
			t.Fatalf("最后一行被验收条遮挡或裁掉：lastBottom=%.1f > acceptTop=%.1f", lastRect.Y+lastRect.H, acceptRect.Y)
		}
		if !child.chatList.AtEnd() {
			t.Fatal("展示最后一行时验收条出现后列表应滚到底部")
		}
	})

	t.Run("已向上翻到不含最后一行时验收条出现不改变顶部可见行", func(t *testing.T) {
		const leadID = "lead-acceptance-strip-scrolled"
		const beeID = "h-acceptance-strip-scrolled"
		s, hp, msgs := setupAcceptanceStripFloatTest(t, leadID, beeID, lastText)

		var now time.Time
		tt := ui.NewTesterWith(func() {
			if now.IsZero() {
				now = ui.Current().Now()
			}
			renderSwarmBeeFloats(s)
		}, 1600, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})

		child := waitAcceptanceFloatReady(t, tt, s, beeID, lastText, len(msgs))
		center := child.chatList.list.Bounds().Center()
		for i := 0; i < 6; i++ {
			tt.Scroll(center, 0, -250)
			if _, last := child.chatList.Visible(); last < len(msgs) {
				break
			}
		}
		tt.Frame()

		firstBefore, lastBefore := child.chatList.Visible()
		if lastBefore >= len(msgs) {
			t.Fatalf("向上翻页后可见范围不应包含最后一行：first=%d last=%d total=%d", firstBefore, lastBefore, len(msgs))
		}

		setAcceptanceStripState(s, hp, 1, now)
		waitFor(t, tt, func() bool {
			_, ok := tt.Find("验收进度")
			return ok
		})
		tt.Frame()

		firstAfter, _ := child.chatList.Visible()
		if firstAfter != firstBefore {
			t.Fatalf("向上翻页后验收条出现不应改变顶部可见行：got=%d want=%d", firstAfter, firstBefore)
		}
	})
}
