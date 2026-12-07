package mcodeui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPlanHandoffParsingAndTitle(t *testing.T) {
	planMD := "# 修复 Git 刷新\n\n## 根因\n- 同步路径缺失"
	handoffMsg := Message{
		ID:         "h1",
		Role:       "tool",
		Kind:       "tool",
		ToolName:   "exit_plan_mode",
		ToolInput:  `{"plan":"# 修复 Git 刷新\n\n## 根因\n- 同步路径缺失"}`,
		Text:       `exit_plan_mode {"plan":"..."}`,
		ToolStatus: "completed",
		TurnIndex:  1,
	}
	got, ok := parsePlanHandoffText(handoffMsg)
	if !ok || got != planMD {
		t.Fatalf("parsePlanHandoffText = (%q, %v), want (%q, true)", got, ok, planMD)
	}

	// Text 回退解析（ToolInput 为空时）
	fallbackMsg := handoffMsg
	fallbackMsg.ToolInput = ""
	fallbackMsg.Text = `exit_plan_mode {"plan":"## 标题\n正文"}`
	if got, ok := parsePlanHandoffText(fallbackMsg); !ok || got != "## 标题\n正文" {
		t.Fatalf("Text 回退解析失败: got=(%q, %v)", got, ok)
	}

	// 排除条件：非裸名 exit_plan_mode、失败/拦截、空 plan
	excluded := []struct {
		name string
		msg  Message
	}{
		{name: "MCP 前缀", msg: Message{Role: "tool", ToolName: "mcp_mcode__exit_plan_mode", ToolInput: `{"plan":"x"}`, ToolStatus: "completed"}},
		{name: "Claude ExitPlanMode", msg: Message{Role: "tool", ToolName: "ExitPlanMode", ToolInput: `{"plan":"x"}`, ToolStatus: "completed"}},
		{name: "失败调用", msg: Message{Role: "tool", ToolName: "exit_plan_mode", ToolInput: `{"plan":"x"}`, ToolStatus: "failed"}},
		{name: "Hook 拦截", msg: Message{Role: "tool", ToolName: "exit_plan_mode", ToolInput: `{"plan":"x"}`, ToolStatus: "blocked"}},
		{name: "空 plan", msg: Message{Role: "tool", ToolName: "exit_plan_mode", ToolInput: `{"plan":"   "}`, ToolStatus: "completed"}},
	}
	for _, tc := range excluded {
		if _, ok := parsePlanHandoffText(tc.msg); ok {
			t.Fatalf("%s 不应识别为规划交接", tc.name)
		}
	}

	// 标题提取：ATX 标题、无 # 首行摘要、列表/引用前缀与跳过代码围栏
	titleCases := []struct {
		name string
		plan string
		want string
	}{
		{name: "ATX 标题", plan: "# 修复右栏刷新 #\n正文", want: "修复右栏刷新"},
		{name: "无 # 首行摘要", plan: "修复右栏 Git「全部」时间线提交后未提交改动不消失的缺陷。\n\n### 根因", want: "修复右栏 Git「全部」时间线提交后未提交改动不消失的缺陷。"},
		{name: "列表前缀", plan: "- 检查内部调用点\n- 更新测试", want: "检查内部调用点"},
		{name: "跳过代码围栏", plan: "```go\n# comment\n```\n> 真正的首行", want: "真正的首行"},
		{name: "空内容", plan: "   \n```txt\n```\n", want: ""},
	}
	for _, tc := range titleCases {
		if got := planHandoffTitle(tc.plan); got != tc.want {
			t.Fatalf("%s: planHandoffTitle = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBuildTimelinePlanHandoffSplitsToolGroups(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	at := func(sec int) string { return start.Add(time.Duration(sec) * time.Second).Format(time.RFC3339) }
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "排查并修复", TurnIndex: 1, CreatedAt: at(0)},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "读代码", TurnIndex: 1, CreatedAt: at(1)},
		{ID: "t1", Role: "tool", ToolName: "read_file", ToolInput: `{"path":"a.go"}`, TurnIndex: 1, ToolStatus: "completed", CreatedAt: at(2)},
		{ID: "h1", Role: "tool", ToolName: "exit_plan_mode", ToolInput: `{"plan":"# 实施计划\n1. 修改逻辑"}`, TurnIndex: 1, ToolStatus: "completed", CreatedAt: at(3)},
		{ID: "t2", Role: "tool", ToolName: "edit_file", ToolInput: `{"path":"a.go"}`, TurnIndex: 1, ToolStatus: "completed", CreatedAt: at(4)},
		{ID: "t3", Role: "tool", ToolName: "run_command", ToolInput: `{"command":"go test ./..."}`, TurnIndex: 1, ToolStatus: "completed", CreatedAt: at(5)},
		{ID: "a1", Role: "assistant", Text: "已完成修复", TurnIndex: 1, IsFinal: true, CreatedAt: at(8)},
	}

	raw := buildTimelineItems(msgs)
	if len(raw) != 5 {
		t.Fatalf("未折叠条目数量 = %d, want 5 (user + pre-group + handoff + post-group + final): %+v", len(raw), raw)
	}
	if raw[1].kind != timelineItemToolGroup || len(raw[1].tools) != 2 {
		t.Fatalf("规划阶段工具组不对: %+v", raw[1])
	}
	if raw[2].kind != timelineItemPlanHandoff || raw[2].id != "plan-handoff-h1" || raw[2].planHandoff != "# 实施计划\n1. 修改逻辑" {
		t.Fatalf("规划交接条目不对: %+v", raw[2])
	}
	if raw[3].kind != timelineItemToolGroup || len(raw[3].tools) != 2 {
		t.Fatalf("执行阶段工具组不对: %+v", raw[3])
	}

	// 回合结束后随工作过程一起折叠，且保留内部切分顺序（折叠区内工具组默认展开出节拍）。
	s := newChatState(NewFakeClient())
	defer s.close()
	folded := applyTurnWorkFold(s, "t1", raw)
	if len(folded) != 3 || folded[1].kind != timelineItemTurnWork {
		t.Fatalf("结束后应折进 turnWork: %+v", folded)
	}
	if got := folded[1].workItems; len(got) != 5 ||
		got[0].kind != timelineItemToolGroup || got[1].kind != timelineItemToolBeat ||
		got[2].kind != timelineItemPlanHandoff ||
		got[3].kind != timelineItemToolGroup || got[4].kind != timelineItemToolBeat {
		t.Fatalf("折叠体应按顺序保留规划交接卡: %+v", got)
	}

	// 运行中 liveToolGroupID 应在交接处切段。
	if gid := liveToolGroupID(msgs[:4], true); gid != "" {
		t.Fatalf("末尾是 exit_plan_mode 时不应返回 liveToolGroupID, got %q", gid)
	}
	if gid := liveToolGroupID(msgs[:6], true); gid != "toolgroup-t2" {
		t.Fatalf("交接后执行段 liveToolGroupID = %q, want %q", gid, "toolgroup-t2")
	}

	// 同回合存在 plan_decision 审批卡时不再升级。
	withDecision := append(append([]Message(nil), msgs...), Message{
		ID:        "pd1",
		Kind:      planDecisionMessageKind,
		Text:      `{"requestID":"r1","plan":"# 实施计划","approved":true}`,
		TurnIndex: 1,
		CreatedAt: at(9),
	})
	rawWithDecision := buildTimelineItems(withDecision)
	for _, it := range rawWithDecision {
		if it.kind == timelineItemPlanHandoff {
			t.Fatalf("同回合已有 plan_decision 时不应生成规划交接卡: %+v", rawWithDecision)
		}
	}
}

func TestTimelineIncrementalPlanHandoffParity(t *testing.T) {
	s := &chatState{}
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "修 bug", TurnIndex: 1},
		{ID: "t1", Role: "tool", ToolName: "read_file", ToolInput: `{"path":"a.go"}`, TurnIndex: 1, ToolStatus: "completed"},
		{ID: "h1", Role: "tool", ToolName: "exit_plan_mode", ToolInput: "", Text: "exit_plan_mode", TurnIndex: 1, ToolStatus: "running"},
	}
	helperBuildAndAssertIncremental(t, s, "th1", msgs, nil, "初始流式空输入")

	// 1. exit_plan_mode ToolInput 从空补齐完整 plan，增量应与全量一致升级。
	msgs[2].ToolInput = `{"plan":"# 方案\n- 调整逻辑"}`
	msgs[2].ToolStatus = "completed"
	msgs = append(msgs,
		Message{ID: "t2", Role: "tool", ToolName: "edit_file", ToolInput: `{"path":"a.go"}`, TurnIndex: 1, ToolStatus: "completed"},
		Message{ID: "a1", Role: "assistant", Text: "搞定", TurnIndex: 1, IsFinal: true},
	)
	helperBuildAndAssertIncremental(t, s, "th1", msgs, nil, "补齐 plan 后升级交接卡")
	wantFull := applyTurnWorkFold(s, "th1", buildTimelineItems(msgs))
	if !reflect.DeepEqual(s.timelineCacheItems, wantFull) {
		t.Fatalf("升级交接卡增量与全量不一致:\ngot=%+v\nwant=%+v", s.timelineCacheItems, wantFull)
	}

	// 2. 同回合后到 plan_decision 时，增量回退整回合使早先交接卡退回普通工具。
	msgs = append(msgs, Message{
		ID:        "pd1",
		Kind:      planDecisionMessageKind,
		Text:      `{"requestID":"r1","plan":"# 方案","approved":true}`,
		TurnIndex: 1,
	})
	helperBuildAndAssertIncremental(t, s, "th1", msgs, nil, "后到 plan_decision 回退交接卡")
	for _, it := range s.timelineCacheItems {
		if it.kind == timelineItemPlanHandoff {
			t.Fatalf("后到 plan_decision 后不应再保留规划交接卡: %+v", s.timelineCacheItems)
		}
	}
}

func TestRenderPlanHandoffCardExpandCollapse(t *testing.T) {
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "重构一下", TurnIndex: 1, IsFinal: true},
		{ID: "h1", Role: "tool", ToolName: "exit_plan_mode", ToolInput: `{"plan":"# 清理模块边界\n\n## 步骤\n- 第一步验证渲染"}`, TurnIndex: 1, ToolStatus: "completed"},
	}
	_, view := buildRoot(fake)
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{ReduceMotion: true})
	waitFor(t, tt, func() bool { return hasText(tt, "规划交接") })

	if !hasText(tt, "清理模块边界") {
		t.Fatalf("折叠行应显示交接计划标题: %v", tt.Texts())
	}
	if hasText(tt, "第一步验证渲染") {
		t.Fatalf("规划交接卡默认应收起，不应提前显示正文: %v", tt.Texts())
	}

	clickText(t, tt, "规划交接：清理模块边界，展开")
	tt.Frame()
	if !hasText(tt, "第一步验证渲染") {
		t.Fatalf("点击展开后应显示 Markdown 计划正文: %v", tt.Texts())
	}
	if strings.TrimSpace(tt.Texts()[0]) == "" {
		t.Fatal("texts unexpectedly empty")
	}

	clickText(t, tt, "规划交接：清理模块边界，收起")
	tt.Frame()
	if hasText(tt, "第一步验证渲染") {
		t.Fatalf("再次点击后应重新收起正文: %v", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_context.go")
}
