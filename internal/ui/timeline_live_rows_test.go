package mcodeui

import "testing"

func isTrailingLiveAuxRow(kind timelineItemKind) bool {
	switch kind {
	case timelineItemRunning,
		timelineItemSessionUsage,
		timelineItemSwarmDispatch,
		timelineItemBackgroundWait,
		timelineItemSwarmCapsules:
		return true
	default:
		return false
	}
}

func assertRebuiltRowsAllowed(t *testing.T, phase string, rebuilt []timelineItem, newMsgID, prevLiveID string) {
	t.Helper()
	if len(rebuilt) > 5 {
		ids := make([]string, len(rebuilt))
		for i, item := range rebuilt {
			ids[i] = item.id
		}
		t.Fatalf("%s 重建行数过多: got %d (%v), want <= 5", phase, len(rebuilt), ids)
	}
	for _, item := range rebuilt {
		if item.id == newMsgID || item.id == prevLiveID || isTrailingLiveAuxRow(item.kind) {
			continue
		}
		t.Fatalf("%s 重建了无关行: id=%q kind=%d", phase, item.id, item.kind)
	}
}

func TestLiveIDChangeRebuildsOnlyAffectedRows(t *testing.T) {
	m := newMultiSessionLoadState(t)
	m.pushSelectedStream(1)
	settleLayoutFrames(m.tt)

	prevLiveID := m.selectedTh.ID + "-live"
	newMsgID := m.selectedTh.ID + "-live-2"

	var rebuilt []timelineItem
	timelineRowRenderHook = func(item timelineItem) {
		rebuilt = append(rebuilt, item)
	}
	t.Cleanup(func() {
		timelineRowRenderHook = nil
	})

	th := m.selectedTh
	th.IsRunning = true
	newMsg := Message{
		ID:        newMsgID,
		Role:      "assistant",
		Kind:      "text",
		TurnIndex: multiSessionMsgsPerThread/4 + 1,
		Text:      "新增助手消息：检查 liveID 变化时只重建受影响行。",
	}
	m.s.onWatchUpdate(ThreadUpdate{
		ThreadID: th.ID,
		Thread:   th,
		Messages: []Message{newMsg},
	})
	settleLayoutFrames(m.tt)
	if !hasText(m.tt, newMsg.Text) {
		t.Fatalf("追加新助手消息后未渲染出文本 %q", newMsg.Text)
	}
	assertRebuiltRowsAllowed(t, "追加新助手消息且 IsRunning=true", rebuilt, newMsgID, prevLiveID)

	rebuilt = nil
	th.IsRunning = false
	newMsg.IsFinal = true
	m.s.onWatchUpdate(ThreadUpdate{
		ThreadID: th.ID,
		Thread:   th,
		Messages: []Message{newMsg},
	})
	settleLayoutFrames(m.tt)
	assertRebuiltRowsAllowed(t, "IsRunning=false 结束运行", rebuilt, newMsgID, prevLiveID)

	timelineRowRenderHook = nil
}

func TestTimelineItemHasMessageID(t *testing.T) {
	cases := []struct {
		name string
		item timelineItem
		id   string
		want bool
	}{
		{
			name: "empty id returns false for non-empty item",
			item: timelineItem{msg: Message{ID: "m1"}},
			id:   "",
			want: false,
		},
		{
			name: "empty id returns false even when message id is empty",
			item: timelineItem{msg: Message{ID: ""}, tools: []Message{{ID: ""}}},
			id:   "",
			want: false,
		},
		{
			name: "matches msg.ID",
			item: timelineItem{msg: Message{ID: "m1"}},
			id:   "m1",
			want: true,
		},
		{
			name: "misses msg.ID",
			item: timelineItem{msg: Message{ID: "m1"}},
			id:   "m2",
			want: false,
		},
		{
			name: "matches tools",
			item: timelineItem{tools: []Message{{ID: "t1"}, {ID: "t2"}}},
			id:   "t2",
			want: true,
		},
		{
			name: "matches beatTools",
			item: timelineItem{beatTools: []Message{{ID: "b1"}, {ID: "b2"}}},
			id:   "b1",
			want: true,
		},
		{
			name: "matches reportMsgs",
			item: timelineItem{reportMsgs: []Message{{ID: "r1"}, {ID: "r2"}}},
			id:   "r2",
			want: true,
		},
		{
			name: "matches nested workItems recursively",
			item: timelineItem{
				workItems: []timelineItem{
					{msg: Message{ID: "w1"}},
					{
						workItems: []timelineItem{
							{beatTools: []Message{{ID: "wb1"}}},
						},
					},
				},
			},
			id:   "wb1",
			want: true,
		},
		{
			name: "misses nested workItems",
			item: timelineItem{
				workItems: []timelineItem{
					{msg: Message{ID: "w1"}},
				},
			},
			id:   "w2",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := timelineItemHasMessageID(tc.item, tc.id); got != tc.want {
				t.Fatalf("timelineItemHasMessageID(..., %q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
