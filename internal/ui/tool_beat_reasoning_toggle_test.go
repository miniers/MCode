package mcodeui

import (
	"strings"
	"testing"

	"mcode/internal/locale"

	"github.com/egoist/mygo/ui"
)

func TestToolBeatReasoningToggle(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	m := Message{ID: "beat-reasoning", Role: "assistant", Kind: "reasoning", Text: strings.Repeat("思考内容", 60)}
	if !toolBeatReasoningNeedsTruncation(m.Text) {
		t.Fatal("思考内容应触发截断")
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
	for _, labels := range [][2]string{{locale.T("tlToggleThinkingExpand"), locale.T("tlToggleThinkingCollapse")}, {locale.T("tlToggleThinkingCollapse"), locale.T("tlToggleThinkingExpand")}} {
		if _, ok := tt.AccessByRole(ui.RoleButton, labels[0]); !ok {
			t.Fatalf("未找到按钮 %q", labels[0])
		}
		clickText(t, tt, labels[0])
		if _, ok := tt.AccessByRole(ui.RoleButton, labels[1]); !ok {
			t.Fatalf("点击后未找到按钮 %q", labels[1])
		}
	}
}
