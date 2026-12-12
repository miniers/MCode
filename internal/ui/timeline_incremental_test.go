package mcodeui

import (
	"reflect"
	"testing"
)

func TestTimelineIncrementalCollapseTodo(t *testing.T) {
	s := &chatState{}
	first := todoToolMsg("p1", `{"plan":[{"step":"一","status":"pending"}]}`)
	second := todoToolMsg("p2", `{"plan":[{"step":"二","status":"pending"}]}`)
	first.ToolName, second.ToolName = "update_plan", "update_plan"
	msgs := []Message{{Role: "user", ID: "u"}, first}
	helperBuildAndAssertIncremental(t, s, "t", msgs, nil, "首次待办")
	msgs = append(msgs, second)
	helperBuildAndAssertIncremental(t, s, "t", msgs, nil, "更新待办")
	if len(s.timelineCacheItems) != 2 || s.timelineCacheItems[1].msg.ID != "p2" {
		t.Fatalf("旧待办仍在时间线中: %+v", s.timelineCacheItems)
	}
}

// helperBuildAndAssertIncremental 运行增量重建并断言结果与全量 buildTimelineItems 严格一致。
func helperBuildAndAssertIncremental(t *testing.T, s *chatState, threadID string, messages []Message, expanded map[string]bool, testCase string) {
	t.Helper()

	// 1. 获取全量构建的黄金结果：回合折叠是重建的最后一步后处理，
	// 黄金结果必须走同一条路径，否则每一条增量用例都会与折叠后的实际结果不等。
	wantItems := applyTurnWorkFold(s, threadID, buildTimelineItems(messages, expanded))

	// 2. 运行增量构建
	gotItems, newFps := s.rebuildTimelineIncremental(threadID, messages, expanded)

	// 3. 断言两者严格相等
	if !reflect.DeepEqual(gotItems, wantItems) {
		t.Fatalf("[%s] 增量重建结果与全量构建不匹配:\ngot:  %+v\nwant: %+v", testCase, gotItems, wantItems)
	}

	// 4. 更新 state 中的快照以模拟实际渲染链路
	s.timelineCacheItems = gotItems
	s.timelineSnapshotThreadID = threadID
	s.timelineSnapshotMsgs = newFps
	s.timelineSnapshotExpanded = cloneBoolMap(expanded)
}

// TestTimelineIncremental_ToolTitleChangeRebuilds 验证工具意图标题晚到时增量重建不会复用旧条目。
// ACP 的 description 在 tool_start 之后才到，正文和输入长度都不变；指纹漏掉标题时胶囊一直停在工具名。
func TestTimelineIncremental_ToolTitleChangeRebuilds(t *testing.T) {
	s := &chatState{}
	threadID := "thread-1"
	tool := Message{
		ID:        "t1",
		Role:      "tool",
		Kind:      "tool",
		ToolName:  "bash",
		ToolInput: `{"command":"go test ./internal/ui"}`,
		Text:      "bash",
		TurnIndex: 1,
	}
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "跑一下", TurnIndex: 1},
		tool,
	}
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "标题未到")

	tool.ToolTitle = "跑 ui 包测试"
	msgs[1] = tool
	gotItems, _ := s.rebuildTimelineIncremental(threadID, msgs, nil)
	if !toolTitleInItems(gotItems, "t1", "跑 ui 包测试") {
		t.Fatalf("晚到的工具标题被增量重建丢掉: %+v", gotItems)
	}
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "标题晚到")
}

func toolTitleInItems(items []timelineItem, id, title string) bool {
	for _, it := range items {
		if it.msg.ID == id && it.msg.ToolTitle == title {
			return true
		}
		if toolTitleInItems(it.workItems, id, title) {
			return true
		}
		for _, m := range it.tools {
			if m.ID == id && m.ToolTitle == title {
				return true
			}
		}
	}
	return false
}

// TestTimelineIncremental_AppendToolAfterReasoning 验证同回合推理消息之后追加工具消息时，
// 推理项会随活动消息整段重建，不会被缓存前缀拆到工具组之外。
func TestTimelineIncremental_AppendToolAfterReasoning(t *testing.T) {
	s := &chatState{}
	threadID := "thread-1"

	msgs := []Message{
		{ID: "u1", Role: "user", Text: "先想一想", TurnIndex: 1},
		{ID: "r1", Role: "reasoning", Kind: "reasoning", Text: "需要先查看文件", TurnIndex: 1},
	}
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "推理消息进入缓存")

	// 追加同回合的工具消息
	msgs = append(msgs, Message{ID: "t1", Role: "tool", ToolName: "ls", Text: "main.go", TurnIndex: 1})

	// 篡改缓存前缀项：若回退不足导致直接复用前缀，该标记会残留；若退回全量重建则被丢弃。
	s.timelineCacheItems[0].id = "sentinel-prefix"
	gotItems, _ := s.rebuildTimelineIncremental(threadID, msgs, nil)
	if len(gotItems) == 0 || gotItems[0].id != "sentinel-prefix" {
		t.Fatalf("前缀项未复用，增量重建退化成全量重建: %+v", gotItems)
	}
	s.timelineCacheItems[0].id = "u1"

	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "推理后追加同回合工具消息")
}

// TestTimelineIncremental_TurnWorkFoldKeepsPrefixReuse 验证回合折叠后，追加新回合时
// 已折叠的第一回合仍然作为缓存前缀复用，且增量结果与全量构建完全一致。
func TestTimelineIncremental_TurnWorkFoldKeepsPrefixReuse(t *testing.T) {
	s := &chatState{}
	threadID := "thread-1"

	msgs := []Message{
		{ID: "u1", Role: "user", Text: "跑一下构建", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: "go build ./...", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Text: "构建通过", TurnIndex: 1},
	}
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "折叠后首次构建")

	if len(s.timelineCacheItems) == 0 || s.timelineCacheItems[0].kind != timelineItemSingle || s.timelineCacheItems[1].kind != timelineItemTurnWork {
		t.Fatalf("第一回合应折叠成一项且跟在自己的用户消息之后，got %+v", s.timelineCacheItems)
	}
	foldIdx := 1
	foldID := s.timelineCacheItems[foldIdx].id

	// 追加一个全新的回合：第一回合的折叠项必须被原样复用，而不是重建。
	msgs = append(msgs,
		Message{ID: "u2", Role: "user", Text: "再跑一下测试", TurnIndex: 2},
		Message{ID: "t2", Role: "tool", Text: "go test ./...", TurnIndex: 2},
		Message{ID: "a2", Role: "assistant", Text: "测试通过", TurnIndex: 2},
	)
	s.timelineCacheItems[foldIdx].id = "sentinel-" + foldID
	gotItems, _ := s.rebuildTimelineIncremental(threadID, msgs, nil)
	if len(gotItems) <= foldIdx || gotItems[foldIdx].id != "sentinel-"+foldID {
		t.Fatalf("回合折叠项未作为前缀复用: %+v", gotItems)
	}
	s.timelineCacheItems[foldIdx].id = foldID

	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "追加新回合后折叠保持")

	// 两个回合应各自折叠成一项，最终正文都留在折叠项之外。
	folds := 0
	for _, it := range s.timelineCacheItems {
		if it.kind == timelineItemTurnWork {
			folds++
		}
	}
	if folds != 2 {
		t.Fatalf("两个回合应各自折叠，got %d 项折叠", folds)
	}
}

func TestRebuildTimelineIncremental_RunningTurnTransitionMatchesFull(t *testing.T) {
	const threadID = "thread-running-transition"
	s := &chatState{
		selectedThreadID: threadID,
		threads:          []Thread{{ID: threadID, IsRunning: false}},
	}
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "第一轮提问", TurnIndex: 1},
		{ID: "r1", Role: "assistant", Kind: "reasoning", IsFinal: true, Text: "第一轮思考", TurnIndex: 1},
		{ID: "t1", Role: "tool", Kind: "tool", ToolName: "bash", ToolStatus: "completed", IsFinal: true, Text: "ok", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Kind: "text", IsFinal: true, Text: "第一轮答复", TurnIndex: 1},
		{ID: "u2", Role: "user", Text: "第二轮提问", TurnIndex: 2},
		{ID: "r2", Role: "assistant", Kind: "reasoning", IsFinal: true, Text: "第二轮思考", TurnIndex: 2},
		{ID: "t2", Role: "tool", Kind: "tool", ToolName: "read_file", ToolStatus: "completed", IsFinal: true, Text: "content", TurnIndex: 2},
	}

	// 1. 空闲态初建
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "空闲态初建")
	if len(s.timelineCacheItems) < 2 || s.timelineCacheItems[0].id != "u1" || s.timelineCacheItems[1].kind != timelineItemTurnWork {
		t.Fatalf("第一轮应被折叠并作为前缀缓存，got %+v", s.timelineCacheItems)
	}
	prefixFoldID := s.timelineCacheItems[1].id

	// 2. 末尾回合进入运行中（runningTurn: -1 -> 2）并追加流式助手消息，前缀第一轮应保持复用
	s.threads[0].IsRunning = true
	msgs = append(msgs, Message{
		ID:        "a2",
		Role:      "assistant",
		Kind:      "text",
		IsFinal:   false,
		Text:      "第二轮流式输出中...",
		TurnIndex: 2,
	})
	s.timelineCacheItems[1].id = "sentinel-" + prefixFoldID
	prevRunningTurn := s.timelineSnapshotRunningTurn
	gotRunning, _ := s.rebuildTimelineIncremental(threadID, msgs, nil, liveToolGroupID(msgs, true))
	if len(gotRunning) <= 1 || gotRunning[1].id != "sentinel-"+prefixFoldID {
		t.Fatalf("空闲→运行中切换不应破坏第一轮前缀复用: %+v", gotRunning)
	}
	s.timelineCacheItems[1].id = prefixFoldID
	s.timelineSnapshotRunningTurn = prevRunningTurn
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "空闲态切到运行中并追加流式消息")

	// 3. 末尾回合运行结束（runningTurn: 2 -> -1）并定稿，前缀第一轮仍应保持复用
	s.threads[0].IsRunning = false
	msgs[len(msgs)-1].IsFinal = true
	msgs[len(msgs)-1].Text = "第二轮最终答复"
	s.timelineCacheItems[1].id = "sentinel-" + prefixFoldID
	prevRunningTurn = s.timelineSnapshotRunningTurn
	gotFinished, _ := s.rebuildTimelineIncremental(threadID, msgs, nil)
	if len(gotFinished) <= 1 || gotFinished[1].id != "sentinel-"+prefixFoldID {
		t.Fatalf("运行中→结束切换不应破坏第一轮前缀复用: %+v", gotFinished)
	}
	s.timelineCacheItems[1].id = prefixFoldID
	s.timelineSnapshotRunningTurn = prevRunningTurn
	helperBuildAndAssertIncremental(t, s, threadID, msgs, nil, "运行中切回结束并定稿")
}
