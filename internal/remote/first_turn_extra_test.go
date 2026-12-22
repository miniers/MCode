package remote

import (
	"strings"
	"testing"
)

// TestFirstTurnExtraOnlyInFirstTurn 验证额外的首轮段落（普通会话的移交提示）只在首轮
// 随指导词一起前置，第二轮及之后不再出现，避免随历史累积。
func TestFirstTurnExtraOnlyInFirstTurn(t *testing.T) {
	rig := newPersonaTestRig(t)
	rig.backend.SetFirstTurnExtra(func(string) string { return "EXTRA" })

	threadID := rig.newThread(t, "sonnet")

	first := rig.sendTurn(t, threadID, "第一条消息")
	if !strings.Contains(first.Prompt, "EXTRA") {
		t.Fatalf("首轮提示词应包含额外段落: %q", first.Prompt)
	}
	// 指导词在前、额外段落在后，两段之间空一行。
	// 用户消息与注入内容之间有分隔线，不会被读成最后一段的正文。
	if !strings.Contains(first.Prompt, "GUIDANCE\n\nEXTRA\n\n---\n\n第一条消息") {
		t.Fatalf("额外段落应排在指导词之后并与用户消息分隔: %q", first.Prompt)
	}

	second := rig.sendTurn(t, threadID, "第二条消息")
	if strings.Contains(second.Prompt, "EXTRA") {
		t.Fatalf("第二轮提示词不应再包含额外段落: %q", second.Prompt)
	}
}
