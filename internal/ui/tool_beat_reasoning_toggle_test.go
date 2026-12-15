package mcodeui

import (
	"strings"
	"testing"

	"mcode/internal/locale"

	"github.com/egoist/mygo/ui"
)

func TestToolBeatReasoningShowsFullText(t *testing.T) {
	t.Run("beat_item", func(t *testing.T) {
		s := newAutoCollapseTestState(t, true)
		m := Message{
			ID:   "beat-reasoning",
			Role: "assistant",
			Kind: "reasoning",
			Text: strings.Repeat("第一段思考内容，超过一百八十个字符。", 12) + "\n\n第二段思考内容。\n\nBEAT-TAIL-MARKER",
		}
		initial := timelineRowData{item: timelineItem{kind: timelineItemToolBeat, id: m.ID, msg: m}}
		tt := ui.NewTester(func() {
			rowSig := ui.NewSignalFunc(initial, timelineRowDataEqual)
			ui.Dynamic(func() {
				d := rowSig.Get()
				renderTimelineItem(s, d.item, d.liveID, d.lastLiveID, d.isLastAssistant, d.hasUsage, d.turnUsage, d.topGap)
			})
		}, 800, 600)
		tt.Frame()

		if !hasText(tt, "BEAT-TAIL-MARKER") {
			t.Fatalf("节拍思考正文应直接完整展示，未找到末尾文本: %q", tt.Texts())
		}
		for _, btnLabel := range []string{locale.T("tlExpand"), locale.T("tlCollapse")} {
			if _, ok := tt.AccessByRole(ui.RoleButton, btnLabel); ok {
				t.Fatalf("节拍思考正文不应再渲染 %q 按钮: %q", btnLabel, tt.Texts())
			}
		}
		assertReactiveClean(t, tt, "timeline_rows_turn_work.go")
	})

	t.Run("tool_group_expand", func(t *testing.T) {
		msgs := []Message{
			{ID: "u1", Role: "user", Text: "排查一下", TurnIndex: 1, IsFinal: true},
			{
				ID:        "r1",
				Role:      "assistant",
				Kind:      "reasoning",
				Text:      strings.Repeat("思考过程内容，长度超过两行且超过一百八十字符。", 10) + "\n\n第二行思考。\n\nBEAT-GROUP-TAIL",
				TurnIndex: 1,
			},
			{ID: "t1", Role: "tool", Text: `Bash {"command":"git status"}`, TurnIndex: 1, ToolStatus: "completed"},
		}
		tt := newTimelineTester(t, msgs, "思考 · 命令")
		if hasText(tt, "BEAT-GROUP-TAIL") {
			t.Fatalf("工具组折叠时不应显示思考正文")
		}
		clickText(t, tt, "思考 · 命令")
		waitFor(t, tt, func() bool { return hasText(tt, "BEAT-GROUP-TAIL") })
		if _, ok := tt.AccessByRole(ui.RoleButton, locale.T("tlExpand")); ok {
			t.Fatalf("展开工具组后思考正文不应再出现「%s」按钮: %q", locale.T("tlExpand"), tt.Texts())
		}
	})
}
