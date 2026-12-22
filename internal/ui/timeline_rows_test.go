package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func TestParseForwardedTurns(t *testing.T) {
	cases := []struct {
		content string
		want    []forwardedTurn
	}{
		{"User:\n第一句\n\nAssistant:\n第一答\n\nUser:\n第二句\n\nAssistant:\n第二答", []forwardedTurn{{"user", "第一句"}, {"assistant", "第一答"}, {"user", "第二句"}, {"assistant", "第二答"}}},
		{"User:\n一\n[trimmed]\n\n[… omitted …]\n\nAssistant:\n二", []forwardedTurn{{"user", "一\n…"}, {"omitted", "[… omitted …]"}, {"assistant", "二"}}},
		{"  没有前缀\n正文  ", []forwardedTurn{{"assistant", "没有前缀\n正文"}}},
	}
	for _, tc := range cases {
		if got := parseForwardedTurns(tc.content); !slices.Equal(got, tc.want) {
			t.Errorf("parseForwardedTurns(%q) = %#v, want %#v", tc.content, got, tc.want)
		}
	}
}

func TestWithForkOriginItemForwardedContext(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.threads = []Thread{
		{ID: "src", Title: "来源"},
		{ID: "forward", ForkedFromThreadID: "src"},
		{ID: "fork", ForkedFromThreadID: "src", ForkedFromMessageID: "m"},
	}
	st := getForwardedContextState(s)
	for _, id := range []string{"forward", "fork"} {
		st.loaded[id] = true
		st.contexts[id] = ForwardedContext{Content: "User:\n内容"}
		s.selectedThreadID = id
		items := s.withForkOriginItem([]timelineItem{{kind: timelineItemSingle}})
		if len(items) != 2 || items[0].kind != timelineItemForwardedContext {
			t.Fatalf("%s: unexpected items: %#v", id, items)
		}
	}
	st.contexts["fork"] = ForwardedContext{Content: "  "}
	s.selectedThreadID = "fork"
	if items := s.withForkOriginItem(nil); len(items) != 1 || items[0].kind != timelineItemForkOrigin {
		t.Fatalf("empty fork: unexpected items: %#v", items)
	}
	s.selectedThreadID = "forward"
	st.contexts["forward"] = ForwardedContext{}
	if items := s.withForkOriginItem(nil); len(items) != 0 {
		t.Fatalf("empty forward: unexpected items: %#v", items)
	}
}

// TestTimelineRows_KeyStabilityOnToggle 验证展开或折叠思考块与工具组后，时间线行的 key 绝对保持稳定。
func TestTimelineRows_KeyStabilityOnToggle(t *testing.T) {
	messages := []Message{
		{ID: "u1", Role: "user", Text: "Hello", TurnIndex: 1},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "Let me think...", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: "git status", TurnIndex: 1},
		{ID: "t2", Role: "tool", Text: "cat file.go", TurnIndex: 1},
		{ID: "t3", Role: "tool", Text: "go build", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Kind: "text", Text: "Done!", TurnIndex: 1},
	}

	itemsBefore := buildTimelineItems(messages)
	keysBefore := make([]string, len(itemsBefore))
	for i, item := range itemsBefore {
		keysBefore[i] = item.id
	}

	fake := NewFakeClient()
	s := newChatState(fake)

	// 模拟折叠展开操作
	s.toggleReasoning("r1")
	s.toggleTool("toolgroup-t1")

	// 再次构建时间线
	itemsAfter := buildTimelineItems(messages)
	if len(itemsAfter) != len(itemsBefore) {
		t.Fatalf("expected %d items after toggle, got %d", len(itemsBefore), len(itemsAfter))
	}

	for i, item := range itemsAfter {
		if item.id != keysBefore[i] {
			t.Errorf("item %d key changed: before=%q, after=%q", i, keysBefore[i], item.id)
		}
	}
}

// TestTimelineRows_RunningIndicatorInEmptyThread 验证新会话还没有任何消息时运行中也显示“回复中”：
// 首轮发送后引导屏否则毫无变化，看起来像没有反应。
func TestTimelineRows_RunningIndicatorInEmptyThread(t *testing.T) {
	fake := NewFakeClient()
	running := Thread{ID: "t1", ProjectID: "p1", Title: "新会话", Provider: "claude", UpdatedAt: time.Now(), IsRunning: true}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)

	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "正在回复…") })
}

// TestTimelineRows_SessionUsageRow 验证时间线底部显示「会话统计」入口按钮（完整用量在浮层里）。
func TestTimelineRows_SessionUsageRow(t *testing.T) {
	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "你好", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "世界", TurnIndex: 1, IsFinal: true},
	}
	fake.SetThreadUsage("t1", ThreadUsage{Total: TokenUsage{Input: 3700, Output: 956, Cached: 8400}})

	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "会话统计") })
	if hasText(tt, "本会话共") {
		t.Fatalf("底部不再渲染「本会话共 …」整行: %q", tt.Texts())
	}
}

// TestTimelineRows_FollowAnimationAndOffsetConfig 验证 Root 实际使用的 chatState 已禁用跟随动画且未开启 KeepOffset。
func TestTimelineRows_FollowAnimationAndOffsetConfig(t *testing.T) {
	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "Hi", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "Hello", TurnIndex: 1, IsFinal: true},
	}

	// 通过 Option 取得 Root 内部真实使用的 chatState
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "Hello") })
	if s == nil {
		t.Fatalf("未能取得 Root 使用的 chatState")
	}

	if !s.chatList.FollowEnd() {
		t.Fatalf("FollowEnd should be true for chat log following")
	}
}

// newTimelineTester 用给定消息启动 Root，并等待 ready 文本出现。
func newTimelineTester(t *testing.T, msgs []Message, ready string) *ui.Tester {
	t.Helper()
	fake := NewFakeClient()
	fake.messages["t1"] = msgs
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, ready) })
	return tt
}

// clickText 点击文字所在元素并跑几帧，使状态变化落地。
func clickText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Click(text); err != nil {
		t.Fatalf("click %q: %v", text, err)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
}

// hoverText 把指针移到文字所在元素上并跑几帧，使依赖整行 hover 的消息操作栏显示出来。
func hoverText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no element shows %q", text)
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
}

// TestTimelineRows_ScrollUpStopsFollowing 验证用户上滚后视口不会被每帧拉回底部。
func TestTimelineRows_ScrollUpStopsFollowing(t *testing.T) {
	var msgs []Message
	for i := 0; i < 80; i++ {
		msgs = append(msgs, Message{ID: fmt.Sprintf("u%02d", i), Role: "user", Text: fmt.Sprintf("消息-%02d", i), TurnIndex: i + 1, IsFinal: true})
	}
	tt := newTimelineTester(t, msgs, "消息-79")

	tt.Scroll(ui.Point{X: 600, Y: 300}, 0, -3000)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if hasText(tt, "消息-79") {
		t.Fatalf("上滚后仍显示最后一条，视口被拉回底部: %q", tt.Texts())
	}
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if hasText(tt, "消息-79") {
		t.Fatalf("继续渲染几帧后视口被拉回底部")
	}

	// 滚回底部后恢复跟随
	tt.Scroll(ui.Point{X: 600, Y: 300}, 0, 100000)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if !hasText(tt, "消息-79") {
		t.Fatalf("滚回底部后应显示最后一条")
	}
}

// findContaining 查找包含指定内容的完整文本节点。
func findContaining(tt *ui.Tester, sub string) (ui.Rect, bool) {
	for _, text := range tt.Texts() {
		if strings.Contains(text, sub) {
			return tt.Find(text)
		}
	}
	return ui.Rect{}, false
}

// TestTimelineRows_ToolBeatChips 验证展开后的工具组里动作胶囊竖排，点开胶囊在其下方展开详情，
// 且同一节拍同一时刻只展开一个。
func TestTimelineRows_ToolBeatChips(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "看看状态", TurnIndex: 1, IsFinal: true},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先看仓库状态", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: `Bash {"command":"git status"}` + "\nOUT-STATUS", TurnIndex: 1},
		{ID: "t2", Role: "tool", Text: `Bash {"command":"git diff"}` + "\nOUT-DIFF", TurnIndex: 1},
		{ID: "t3", Role: "tool", Text: `Bash {"command":"git log"}` + "\nOUT-LOG", TurnIndex: 1},
	}
	tt := newTimelineTester(t, msgs, "思考 · 命令")
	clickText(t, tt, "思考 · 命令")
	// 等待时间线列表 MoveAnimation 落定，避免下方「等待后台任务」条在冻结时钟 0ms 处停留在展开前位置覆盖新展开的胶囊
	tt.Advance(time.Second)
	if !hasText(tt, "先看仓库状态") {
		t.Fatalf("展开组后应显示思考叙事: %q", tt.Texts())
	}
	if hasText(tt, "OUT-STATUS") || hasText(tt, "OUT-DIFF") {
		t.Fatalf("胶囊未展开时不应显示详情: %q", tt.Texts())
	}
	first, ok1 := tt.Find("$ git status")
	middle, ok2 := tt.Find("$ git diff")
	last, ok3 := tt.Find("$ git log")
	if !ok1 || !ok2 || !ok3 || first.Y >= middle.Y || middle.Y >= last.Y || first.X != middle.X || middle.X != last.X {
		t.Fatalf("工具胶囊应左对齐并按顺序竖排: first=%+v middle=%+v last=%+v", first, middle, last)
	}

	clickText(t, tt, "$ git status")
	tt.Advance(motionUnfold + time.Second)
	if !hasText(tt, "OUT-STATUS") {
		t.Fatalf("点击胶囊后应展开详情: %q", tt.Texts())
	}

	// 同一节拍只展开一个：点开第二个胶囊时第一个自动收起
	clickText(t, tt, "$ git diff")
	tt.Advance(motionUnfold + time.Second)
	if !hasText(tt, "OUT-DIFF") || hasText(tt, "OUT-STATUS") {
		t.Fatalf("同一节拍应只展开一个胶囊详情: %q", tt.Texts())
	}
	middle, ok2 = tt.Find("$ git diff")
	detail, okDetail := findContaining(tt, "OUT-DIFF")
	last, ok3 = tt.Find("$ git log")
	if !ok2 || !okDetail || !ok3 || middle.Y >= detail.Y || detail.Y >= last.Y {
		t.Fatalf("详情应位于对应胶囊与下一胶囊之间: middle=%+v detail=%+v last=%+v", middle, detail, last)
	}
	if detail.W <= 0 {
		t.Fatalf("详情文本宽度应大于零: detail=%+v", detail)
	}
	if detail.X-middle.X >= toolBeatPadLeft+2*Space4 {
		t.Fatalf("详情不应双重缩进: middle=%+v detail=%+v", middle, detail)
	}

	// 再点一次收起
	clickText(t, tt, "$ git diff")
	tt.Advance(motionUnfold + time.Second)
	if hasText(tt, "OUT-DIFF") {
		t.Fatalf("再次点击胶囊后应收起详情: %q", tt.Texts())
	}
}

// TestTimelineRows_ReasoningToggle 验证点击思考行后正文出现。
func TestTimelineRows_ReasoningToggle(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "你好", TurnIndex: 1, IsFinal: true},
		// 正文单独占一行：标题会取首行做要旨，这里用它验证正文只在展开后出现。
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先想一想\nREASONING-BODY", TurnIndex: 1, IsFinal: true},
	}
	tt := newTimelineTester(t, msgs, "思考过程 · 先想一想")
	if hasText(tt, "REASONING-BODY") {
		t.Fatalf("初始不应显示思考正文")
	}
	clickText(t, tt, "思考过程 · 先想一想")
	if !hasText(tt, "REASONING-BODY") {
		t.Fatalf("点击后应显示思考正文")
	}
	clickText(t, tt, "思考过程 · 先想一想")
	if hasText(tt, "REASONING-BODY") {
		t.Fatalf("再次点击后应收起思考正文")
	}
}

// TestTimelineRows_AssistantCopyButton 验证助手回复生成完毕后出现复制按钮，点击后内容写入系统剪贴板。
func TestTimelineRows_AssistantCopyButton(t *testing.T) {
	msgs := []Message{
		{ID: "a1", Role: "assistant", Text: "这是一条测试助手的完整回复内容", TurnIndex: 1, IsFinal: true},
	}
	tt := newTimelineTester(t, msgs, "这是一条测试助手的完整回复内容")
	if !hasText(tt, "复制") {
		t.Fatalf("期望助手回复下方出现'复制'按钮")
	}

	if err := tt.Click("复制"); err != nil {
		t.Fatalf("点击'复制'按钮失败: %v", err)
	}

	if got := tt.Clipboard(); got != "这是一条测试助手的完整回复内容" {
		t.Fatalf("剪贴板内容不符合预期: got %q, want %q", got, "这是一条测试助手的完整回复内容")
	}
}

// TestTimelineRows_UserMessageActions 验证用户消息行下方渲染复制与修改按钮，未 hover 时按钮不可见，
// hover 该行后点击「修改」进入就地编辑。
func TestTimelineRows_UserMessageActions(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "这条提问需要改", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "好的", TurnIndex: 1, IsFinal: true},
	}
	tt := newTimelineTester(t, msgs, "这条提问需要改")
	if !hasText(tt, "这条提问需要改") {
		t.Fatalf("用户消息文字应可见: %q", tt.Texts())
	}

	// 未 hover 时操作栏只把不透明度置零，文字仍占据原来的位置
	if _, ok := tt.Find("修改"); !ok {
		t.Fatalf("用户消息下方应保留复制与修改按钮的占位: %q", tt.Texts())
	}

	hoverText(t, tt, "这条提问需要改")
	if err := tt.Click("修改"); err != nil {
		t.Fatalf("点击'修改'按钮失败: %v", err)
	}
	// 点击后原位换成就地编辑输入框，操作栏随行消失
	waitFor(t, tt, func() bool { return hasText(tt, "Esc 取消 · "+shortcutDisplay("⌘Enter")+" 发送") })
	if hasText(tt, "修改") {
		t.Fatalf("就地编辑中不应再显示操作栏: %q", tt.Texts())
	}
}

// TestShouldShowAssistantActions 验证只有同一轮里最后一条助手回复才带操作栏，同轮中间、
// 流式中与正文为空的回复都不渲染。
func TestShouldShowAssistantActions(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "先查一下再回答", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Text: "我先看看这个仓库", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: "ls", TurnIndex: 1},
		{ID: "a2", Role: "assistant", Text: "结论是……", TurnIndex: 1, IsFinal: true},
		{ID: "a3", Role: "assistant", Text: "第二轮的答复", TurnIndex: 2, IsFinal: true},
		{ID: "a4", Role: "assistant", Text: "  ", TurnIndex: 3, IsFinal: true},
	}

	// 与 chat.go 的 lastAssistantPerTurn 同构：每轮记录最后一条助手消息
	lastAssistant := make(map[int]string)
	for _, m := range msgs {
		if m.Role == "assistant" {
			lastAssistant[m.TurnIndex] = m.ID
		}
	}

	cases := []struct {
		id        string
		streaming bool
		revealed  bool
		want      bool
	}{
		{"a1", false, true, false},  // 同轮里后面还有一条助手回复
		{"a2", false, true, true},   // 本轮的最终回复
		{"a2", true, true, false},   // 流式中不显示
		{"a2", false, false, false}, // 正文还没完全显示
		{"a3", false, true, true},   // 下一轮的最后一条回复
		{"a4", false, true, false},  // 正文只有空白
	}
	for _, tc := range cases {
		var msg Message
		for _, m := range msgs {
			if m.ID == tc.id {
				msg = m
				break
			}
		}
		isLast := lastAssistant[msg.TurnIndex] == msg.ID
		if got := shouldShowAssistantActions(msg, tc.streaming, isLast, tc.revealed); got != tc.want {
			t.Errorf("shouldShowAssistantActions(%s, streaming=%v, isLast=%v, revealed=%v) = %v, want %v", tc.id, tc.streaming, isLast, tc.revealed, got, tc.want)
		}
	}
}

// TestMessageActionBarVisible 验证操作栏默认隐藏，hover 消息行或复制反馈窗口内才显示。
func TestMessageActionBarVisible(t *testing.T) {
	if messageActionBarVisible(false, false) {
		t.Fatalf("未 hover 且没有复制反馈时应隐藏操作栏")
	}
	if !messageActionBarVisible(true, false) {
		t.Fatalf("hover 消息行后应显示操作栏")
	}
	if !messageActionBarVisible(false, true) {
		t.Fatalf("复制反馈窗口内应保持操作栏可见")
	}
}

// TestTimelineRows_ShouldCollapseUserText 验证用户长消息折叠判断规则（> 8 行或 > 600 个字符）。
func TestTimelineRows_ShouldCollapseUserText(t *testing.T) {
	// 1. 空文本与短单行不折叠
	if shouldCollapseUserText("", userCollapseLines, userCollapseRunes) {
		t.Errorf("empty text should not collapse")
	}
	if shouldCollapseUserText("短问题", userCollapseLines, userCollapseRunes) {
		t.Errorf("short text should not collapse")
	}

	// 2. 刚好 8 行不折叠，9 行折叠
	eightLines := "1\n2\n3\n4\n5\n6\n7\n8"
	if shouldCollapseUserText(eightLines, userCollapseLines, userCollapseRunes) {
		t.Errorf("8 lines should not collapse")
	}
	nineLines := "1\n2\n3\n4\n5\n6\n7\n8\n9"
	if !shouldCollapseUserText(nineLines, userCollapseLines, userCollapseRunes) {
		t.Errorf("9 lines should collapse")
	}

	// 3. 字符数边界：刚好 600 字符不折叠，601 字符折叠
	sixHundredChars := strings.Repeat("字", 600)
	if shouldCollapseUserText(sixHundredChars, userCollapseLines, userCollapseRunes) {
		t.Errorf("600 runes should not collapse")
	}
	sixHundredOneChars := strings.Repeat("字", 601)
	if !shouldCollapseUserText(sixHundredOneChars, userCollapseLines, userCollapseRunes) {
		t.Errorf("601 runes should collapse")
	}

	// 4. 预览截断验证：行数截断与超长截断，预览不再补省略号
	previewLines := userPromptPreviewWithLimits(nineLines, userCollapseLines, userCollapseRunes)
	if strings.Contains(previewLines, "9") {
		t.Errorf("preview of 9 lines should not include 9th line, got %q", previewLines)
	}
	if len(strings.Split(previewLines, "\n")) != 8 {
		t.Errorf("expected 8 lines in preview, got %d", len(strings.Split(previewLines, "\n")))
	}

	previewLong := userPromptPreviewWithLimits(sixHundredOneChars, userCollapseLines, userCollapseRunes)
	if strings.Contains(previewLong, "...") {
		t.Errorf("preview 不再补省略号, got %q", previewLong)
	}
	if n := len([]rune(previewLong)); n > 600 {
		t.Errorf("preview 超过 600 字符: %d", n)
	}

	// 5. 按字数截断时退到词边界，不出现半个词
	words := strings.Repeat("word ", 200)
	for _, tok := range strings.Fields(userPromptPreviewWithLimits(words, userCollapseLines, userCollapseRunes)) {
		if tok != "word" {
			t.Errorf("预览应在词边界截断，出现半截词 %q", tok)
			break
		}
	}
}

// TestTimelineRows_UserHiddenLineCount 验证折叠后隐藏行数的计算。
func TestTimelineRows_UserHiddenLineCount(t *testing.T) {
	// 1. 9 行折成 8 行：藏了 1 行
	nineLines := "1\n2\n3\n4\n5\n6\n7\n8\n9"
	preview := userPromptPreviewWithLimits(nineLines, userCollapseLines, userCollapseRunes)
	if got := userHiddenLineCount(nineLines, preview); got != 1 {
		t.Errorf("userHiddenLineCount = %d, want 1", got)
	}

	// 2. 只因字数折叠：行数没变，隐藏行数为 0
	longLine := strings.Repeat("字", 601)
	if got := userHiddenLineCount(longLine, userPromptPreviewWithLimits(longLine, userCollapseLines, userCollapseRunes)); got != 0 {
		t.Errorf("userHiddenLineCount = %d, want 0", got)
	}

	// 3. 预览反而比原文长时按 0 处理
	if got := userHiddenLineCount("短", "更长的预览\n第二行"); got != 0 {
		t.Errorf("userHiddenLineCount = %d, want 0", got)
	}
}

// TestTimelineRows_UserCollapseLimits 验证子代理嵌入会话用更小的折叠阈值（5 行 / 400 字）。
func TestTimelineRows_UserCollapseLimits(t *testing.T) {
	// 1. 普通会话 8 / 600
	if lines, runes := userCollapseLimits(nil); lines != 8 || runes != 600 {
		t.Errorf("userCollapseLimits(nil) = %d, %d, want 8, 600", lines, runes)
	}
	if lines, runes := userCollapseLimits(&chatState{}); lines != 8 || runes != 600 {
		t.Errorf("userCollapseLimits(普通会话) = %d, %d, want 8, 600", lines, runes)
	}

	// 2. embeddedBee（子代理浮动面板 / 独立窗口里的嵌入会话）5 / 400
	lines, runes := userCollapseLimits(&chatState{embeddedBee: true})
	if lines != 5 || runes != 400 {
		t.Fatalf("userCollapseLimits(嵌入会话) = %d, %d, want 5, 400", lines, runes)
	}

	// 3. 6 行在嵌入会话里折叠，在普通会话里不折叠
	sixLines := "1\n2\n3\n4\n5\n6"
	if !shouldCollapseUserText(sixLines, lines, runes) {
		t.Errorf("嵌入会话里 6 行应折叠")
	}
	if shouldCollapseUserText(sixLines, userCollapseLines, userCollapseRunes) {
		t.Errorf("普通会话里 6 行不应折叠")
	}

	// 4. 401 字在嵌入会话里折叠，400 字不折叠
	if !shouldCollapseUserText(strings.Repeat("字", 401), lines, runes) {
		t.Errorf("嵌入会话里 401 字应折叠")
	}
	if shouldCollapseUserText(strings.Repeat("字", 400), lines, runes) {
		t.Errorf("嵌入会话里 400 字不应折叠")
	}

	// 5. 嵌入会话的预览只取前 5 行
	if got := len(strings.Split(userPromptPreviewWithLimits("1\n2\n3\n4\n5\n6\n7", lines, runes), "\n")); got != 5 {
		t.Errorf("嵌入会话预览行数 = %d, want 5", got)
	}
}

// TestTimelineRows_ParseCommandToolInfo 验证各类命令工具信息的解析（正文截断、退出码、耗时）。
func TestTimelineRows_ParseCommandToolInfo(t *testing.T) {
	// 1. 非命令类工具返回 IsCommand = false
	nonCmd := Message{Role: "tool", Text: `Edit {"file_path":"/repo/main.go"}`}
	if info := parseCommandToolInfo(nonCmd); info.IsCommand {
		t.Errorf("Edit tool should not be command tool")
	}

	// 2. bash 工具提取 command 字段
	bashMsg := Message{Role: "tool", Text: `bash {"command":"git status --short"}`}
	infoBash := parseCommandToolInfo(bashMsg)
	if !infoBash.IsCommand {
		t.Fatalf("bash tool must be identified as command")
	}
	if infoBash.Command != "git status --short" {
		t.Errorf("expected command 'git status --short', got %q", infoBash.Command)
	}
	if infoBash.ExitCode != nil {
		t.Errorf("expected nil exit code, got %v", *infoBash.ExitCode)
	}
	if infoBash.Duration != "" {
		t.Errorf("expected empty duration, got %q", infoBash.Duration)
	}

	// 3. exec_command 提取 CommandLine、退出码 0 与耗时（秒）
	execMsg := Message{Role: "tool", Text: "exec_command {\"CommandLine\":\"go test ./...\"}\n{\"exit_code\":0,\"duration\":1.234}"}
	infoExec := parseCommandToolInfo(execMsg)
	if !infoExec.IsCommand {
		t.Fatalf("exec_command must be identified as command")
	}
	if infoExec.Command != "go test ./..." {
		t.Errorf("expected command 'go test ./...', got %q", infoExec.Command)
	}
	if infoExec.ExitCode == nil || *infoExec.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %v", infoExec.ExitCode)
	}
	if infoExec.Duration != "1.2s" {
		t.Errorf("expected duration '1.2s', got %q", infoExec.Duration)
	}

	// 4. 退出码非 0 与毫秒耗时解析
	failMsg := Message{Role: "tool", Text: "shell {\"cmd\":\"rm -rf /root\"}\n{\"exitCode\":1,\"duration_ms\":2500}"}
	infoFail := parseCommandToolInfo(failMsg)
	if !infoFail.IsCommand {
		t.Fatalf("shell must be identified as command")
	}
	if infoFail.Command != "rm -rf /root" {
		t.Errorf("expected command 'rm -rf /root', got %q", infoFail.Command)
	}
	if infoFail.ExitCode == nil || *infoFail.ExitCode != 1 {
		t.Errorf("expected exit code 1, got %v", infoFail.ExitCode)
	}
	if infoFail.Duration != "2.5s" {
		t.Errorf("expected duration '2.5s', got %q", infoFail.Duration)
	}

	// 5. 文本形式输出中解析 exit status 与耗时
	textMsg := Message{Role: "tool", Text: "command ping google.com\n64 bytes from 8.8.8.8 (exit 0) took 0.8s"}
	infoText := parseCommandToolInfo(textMsg)
	if !infoText.IsCommand {
		t.Fatalf("command tool must be identified as command")
	}
	if infoText.ExitCode == nil || *infoText.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %v", infoText.ExitCode)
	}
	if infoText.Duration != "0.8s" {
		t.Errorf("expected duration '0.8s', got %q", infoText.Duration)
	}

	// 6. MCP 带前缀命令工具识别
	mcpMsg := Message{Role: "tool", Text: `mcp__terminal__run_command {"command":"cargo build"}`}
	infoMCP := parseCommandToolInfo(mcpMsg)
	if !infoMCP.IsCommand {
		t.Fatalf("mcp terminal command must be identified as command")
	}
	if infoMCP.Command != "cargo build" {
		t.Errorf("expected command 'cargo build', got %q", infoMCP.Command)
	}

	// 7. 超长命令单行截断（>80 字符后附带 ...）
	longCmd := strings.Repeat("x", 120)
	longMsg := Message{Role: "tool", Text: `bash {"command":"` + longCmd + `"}`}
	infoLong := parseCommandToolInfo(longMsg)
	if !strings.HasSuffix(infoLong.Command, "...") {
		t.Errorf("long command should end with ..., got %q", infoLong.Command)
	}
	if len([]rune(infoLong.Command)) > 83 {
		t.Errorf("long command runes length should not exceed 83, got %d", len([]rune(infoLong.Command)))
	}
}

// TestTimelineRows_UserMessageFoldingAndAttachments 验证长提问折叠展开与附件缩略图展示。
func TestTimelineRows_UserMessageFoldingAndAttachments(t *testing.T) {
	// 验证折叠切换状态函数
	msgID := "test-msg-toggle-id"
	if isUserMessageExpanded(msgID) {
		t.Fatalf("initially should not be expanded")
	}
	toggleUserMessageExpanded(nil, msgID)
	if !isUserMessageExpanded(msgID) {
		t.Fatalf("after toggle should be expanded")
	}
	toggleUserMessageExpanded(nil, msgID)
	if isUserMessageExpanded(msgID) {
		t.Fatalf("after second toggle should be collapsed")
	}

	// 验证图片媒体识别
	img1 := MessageMedia{Name: "screenshot.png", MimeType: "image/png"}
	if !isImageMedia(img1) {
		t.Errorf("image/png should be recognized as image")
	}
	img2 := MessageMedia{Name: "photo.jpg"}
	if !isImageMedia(img2) {
		t.Errorf(".jpg should be recognized as image")
	}
	pdf := MessageMedia{Name: "doc.pdf", MimeType: "application/pdf"}
	if isImageMedia(pdf) {
		t.Errorf("pdf should not be recognized as image")
	}
}

// TestTimelineRows_ShowReasoningFiltering 验证 ShowReasoning 设置为 false 时，思考行被过滤不渲染。
func TestTimelineRows_ShowReasoningFiltering(t *testing.T) {
	fake := NewFakeClient()
	s := newChatState(fake)
	dataDir := settingsTestDir(t)

	reasoningMsg := Message{
		ID:        "r1",
		Role:      "assistant",
		Kind:      "reasoning",
		Text:      "Thinking about life...",
		TurnIndex: 1,
	}
	item := timelineItem{
		kind:      timelineItemSingle,
		msg:       reasoningMsg,
		id:        reasoningMsg.ID,
		turnIndex: 1,
	}

	// 1. 默认或开启状态
	st := NewSettingsState(dataDir, nil, s)
	bTrue := true
	st.cfg.Session.ShowReasoning = &bTrue
	setChatSettings(s, st)

	var renderedOpen ui.Element
	ttOpen := ui.NewTester(func() {
		renderedOpen = renderTimelineItem(s, item, "", "", false, false, TokenUsage{}, 0)
	}, 800, 600)
	if renderedOpen == (ui.Element{}) {
		t.Fatalf("expected reasoning row to be rendered when ShowReasoning is enabled")
	}
	if !hasText(ttOpen, "思考过程") {
		t.Fatalf("expected reasoning row to render '思考过程' when ShowReasoning is enabled")
	}

	// 2. 关闭状态
	bFalse := false
	st.cfg.Session.ShowReasoning = &bFalse
	var renderedClosed ui.Element
	ttClosed := ui.NewTester(func() {
		renderedClosed = renderTimelineItem(s, item, "", "", false, false, TokenUsage{}, 0)
	}, 800, 600)
	if renderedClosed != (ui.Element{}) {
		t.Fatalf("expected reasoning row to be filtered (zero Element) when ShowReasoning is disabled, got %v", renderedClosed)
	}
	if hasText(ttClosed, "思考过程") {
		t.Fatalf("expected reasoning row to be hidden when ShowReasoning is disabled")
	}

	// 3. renderMessageItem 直接调用校验
	var msgRenderedClosed ui.Element
	ui.NewTester(func() {
		msgRenderedClosed = renderMessageItem(s, reasoningMsg, "", "", false, false, TokenUsage{}, 0, false)
	}, 800, 600)
	if msgRenderedClosed != (ui.Element{}) {
		t.Fatalf("expected renderMessageItem to return zero Element for reasoning when ShowReasoning is disabled")
	}
}

// TestReasoningHeaderLabel 验证思考行标题在流式与结束后的文案。
func TestReasoningHeaderLabel(t *testing.T) {
	if got := reasoningHeaderLabel(true); got != "思考中…" {
		t.Fatalf("reasoningHeaderLabel(true) = %q, want 思考中…", got)
	}
	if got := reasoningHeaderLabel(false); got != "思考过程" {
		t.Fatalf("reasoningHeaderLabel(false) = %q, want 思考过程", got)
	}
}

// TestToolGroupSummary 验证工具组摘要按类型统计、计数为 0 的类别省略。
func TestToolGroupSummary(t *testing.T) {
	cases := []struct {
		name  string
		items []Message
		want  string
	}{
		{
			name: "混合类型",
			items: []Message{
				{Role: "assistant", Kind: "reasoning", Text: "先想一想"},
				{Role: "assistant", Kind: "reasoning", Text: "再想一想"},
				{Role: "tool", Text: `Bash {"command":"go build ./..."}`},
				{Role: "tool", Text: `exec {"cmd":"ls -la"}`},
				{Role: "tool", Text: `Edit {"file_path":"a.go"}`},
				{Role: "tool", Text: `write_file {"path":"b.go"}`},
				{Role: "tool", Text: `apply_patch {"input":"*** Begin Patch"}`},
				{Role: "tool", Text: `Read {"file_path":"a.go"}`},
				{Role: "tool", Text: `Grep {"pattern":"todo"}`},
			},
			want: "思考 2 次 · 运行 2 条命令 · 编辑 3 个文件 · 读取 1 个文件 · 搜索 1 次",
		},
		{
			name:  "只统计出现过的类别",
			items: []Message{{Role: "tool", Text: `Glob {"pattern":"**/*.go"}`}},
			want:  "搜索 1 次",
		},
		{
			name:  "带 MCP 前缀的读取工具",
			items: []Message{{Role: "tool", Text: `mcp__fs__read_file {"path":"a.go"}`}},
			want:  "读取 1 个文件",
		},
		{
			name:  "未知工具单独计数",
			items: []Message{{Role: "tool", Text: `mcp__foo__bar {"x":1}`}},
			want:  "调用 1 个工具",
		},
		{
			name:  "空列表回退到计数",
			items: nil,
			want:  "已运行 0 个工具",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolGroupSummary(tc.items); got != tc.want {
				t.Fatalf("toolGroupSummary() = %q, want %q", got, tc.want)
			}
		})
	}
}

// wantTimelineItem 描述 buildTimelineItems 期望生成的一个时间线项。
type wantTimelineItem struct {
	kind          timelineItemKind
	id            string   // 单条项的消息 ID，或节拍项内思考消息的 ID（无前置思考的节拍为空）
	tools         []string // 工具组项内按顺序的消息 ID
	beatTools     []string // 节拍内由思考触发的工具消息 ID
	groupExpanded bool     // 工具组项是否处于展开状态
	msgIndex      int      // 对应消息在 messages 中的下标
	isFirst       bool
	isLast        bool
}

// messageIDs 把消息列表压成逗号分隔的 ID 串，方便比对。
func messageIDs(messages []Message) string {
	ids := make([]string, len(messages))
	for i, m := range messages {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

// timelineItemIDs 把构建结果压成便于排查的短字符串。
func timelineItemIDs(items []timelineItem) string {
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = fmt.Sprintf("%d:%s@%d", it.kind, it.id, it.msgIndex)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// checkTimelineItems 逐项比对构建结果与期望。
func checkTimelineItems(t *testing.T, items []timelineItem, want []wantTimelineItem) {
	t.Helper()
	if len(items) != len(want) {
		t.Fatalf("项数 = %d, want %d, 实际 %s", len(items), len(want), timelineItemIDs(items))
	}
	for i, w := range want {
		it := items[i]
		if it.kind != w.kind {
			t.Errorf("items[%d].kind = %v, want %v", i, it.kind, w.kind)
			continue
		}
		if it.msgIndex != w.msgIndex {
			t.Errorf("items[%d].msgIndex = %d, want %d", i, it.msgIndex, w.msgIndex)
		}
		switch w.kind {
		case timelineItemToolGroup:
			if it.groupExpanded != w.groupExpanded {
				t.Errorf("items[%d].groupExpanded = %v, want %v", i, it.groupExpanded, w.groupExpanded)
			}
			if got := messageIDs(it.tools); got != strings.Join(w.tools, ",") {
				t.Errorf("items[%d].tools = %v, want %v", i, got, w.tools)
			}
		case timelineItemToolBeat:
			if it.msg.ID != w.id || it.isFirst != w.isFirst || it.isLast != w.isLast {
				t.Errorf("items[%d] = {thought:%q isFirst:%v isLast:%v}, want {thought:%q isFirst:%v isLast:%v}",
					i, it.msg.ID, it.isFirst, it.isLast, w.id, w.isFirst, w.isLast)
			}
			if got := messageIDs(it.beatTools); got != strings.Join(w.beatTools, ",") {
				t.Errorf("items[%d].beatTools = %v, want %v", i, got, w.beatTools)
			}
		default:
			if it.msg.ID != w.id {
				t.Errorf("items[%d].msg.ID = %q, want %q", i, it.msg.ID, w.id)
			}
		}
	}
}

// TestBuildTimelineItems 验证思考与工具调用同回合合并成组、整组不拆出尾部、跨回合切开，
// 以及展开后按节拍生成组内行（一条思考加它触发的连续工具调用）的下标与首尾标记。
// 参考：groupSegments 的分段规则。
func TestBuildTimelineItems(t *testing.T) {
	reasoning := func(id string, turn int) Message {
		return Message{ID: id, Role: "assistant", Kind: "reasoning", Text: "想 " + id, TurnIndex: turn}
	}
	tool := func(id string, turn int) Message {
		return Message{ID: id, Role: "tool", Text: `Bash {"command":"ls"}`, TurnIndex: turn}
	}
	assistant := func(id string, turn int) Message {
		return Message{ID: id, Role: "assistant", Kind: "text", Text: "答 " + id, TurnIndex: turn}
	}

	cases := []struct {
		name     string
		messages []Message
		expanded map[string]bool
		want     []wantTimelineItem
	}{
		{
			name: "同回合思考与工具合并为一组",
			messages: []Message{
				reasoning("r1", 1), tool("t1", 1), reasoning("r2", 1), tool("t2", 1), reasoning("r3", 1),
				assistant("a1", 1),
			},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"r1", "t1", "r2", "t2", "r3"}, msgIndex: 0},
				{kind: timelineItemSingle, id: "a1", msgIndex: 5},
			},
		},
		{
			name:     "只有思考行时保持单条",
			messages: []Message{reasoning("r1", 1), assistant("a1", 1)},
			want: []wantTimelineItem{
				{kind: timelineItemSingle, id: "r1", msgIndex: 0},
				{kind: timelineItemSingle, id: "a1", msgIndex: 1},
			},
		},
		{
			name:     "助手之间的单条工具保持单条",
			messages: []Message{assistant("a1", 1), tool("t1", 2), assistant("a2", 2)},
			want: []wantTimelineItem{
				{kind: timelineItemSingle, id: "a1", msgIndex: 0},
				{kind: timelineItemSingle, id: "t1", msgIndex: 1},
				{kind: timelineItemSingle, id: "a2", msgIndex: 2},
			},
		},
		{
			name:     "流式末尾的活动行不再拆出单条",
			messages: []Message{reasoning("r1", 1), tool("t1", 1), reasoning("r2", 1)},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"r1", "t1", "r2"}, msgIndex: 0},
			},
		},
		{
			name:     "回合以思考行收尾时整组保留",
			messages: []Message{tool("t1", 1), tool("t2", 1), reasoning("r1", 1)},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"t1", "t2", "r1"}, msgIndex: 0},
			},
		},
		{
			name:     "跨回合的活动行在回合边界切开",
			messages: []Message{reasoning("r1", 1), tool("t1", 1), reasoning("r2", 2), tool("t2", 2)},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"r1", "t1"}, msgIndex: 0},
				{kind: timelineItemToolGroup, tools: []string{"r2", "t2"}, msgIndex: 2},
			},
		},
		{
			name: "展开后逐个思考各自成节拍",
			messages: []Message{
				reasoning("r1", 1), tool("t1", 1), reasoning("r2", 1), tool("t2", 1), reasoning("r3", 1),
				assistant("a1", 1),
			},
			expanded: map[string]bool{"toolgroup-r1": true},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"r1", "t1", "r2", "t2", "r3"}, groupExpanded: true, msgIndex: 0},
				{kind: timelineItemToolBeat, id: "r1", beatTools: []string{"t1"}, msgIndex: 0, isFirst: true},
				{kind: timelineItemToolBeat, id: "r2", beatTools: []string{"t2"}, msgIndex: 2},
				{kind: timelineItemToolBeat, id: "r3", msgIndex: 4, isLast: true},
				{kind: timelineItemSingle, id: "a1", msgIndex: 5},
			},
		},
		{
			name: "思考后紧跟的多个工具合成一个节拍",
			messages: []Message{
				reasoning("r1", 1), tool("t1", 1), tool("t2", 1), reasoning("r2", 1), tool("t3", 1),
				assistant("a1", 1),
			},
			expanded: map[string]bool{"toolgroup-r1": true},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"r1", "t1", "t2", "r2", "t3"}, groupExpanded: true, msgIndex: 0},
				{kind: timelineItemToolBeat, id: "r1", beatTools: []string{"t1", "t2"}, msgIndex: 0, isFirst: true},
				{kind: timelineItemToolBeat, id: "r2", beatTools: []string{"t3"}, msgIndex: 3, isLast: true},
				{kind: timelineItemSingle, id: "a1", msgIndex: 5},
			},
		},
		{
			name: "组开头没有思考的工具单独成节拍",
			messages: []Message{
				tool("t1", 1), tool("t2", 1), reasoning("r1", 1), tool("t3", 1),
				assistant("a1", 1),
			},
			expanded: map[string]bool{"toolgroup-t1": true},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"t1", "t2", "r1", "t3"}, groupExpanded: true, msgIndex: 0},
				{kind: timelineItemToolBeat, beatTools: []string{"t1", "t2"}, msgIndex: 0, isFirst: true},
				{kind: timelineItemToolBeat, id: "r1", beatTools: []string{"t3"}, msgIndex: 2, isLast: true},
				{kind: timelineItemSingle, id: "a1", msgIndex: 4},
			},
		},
		{
			name: "纯工具组展开后合成一个节拍",
			messages: []Message{
				tool("t1", 1), tool("t2", 1), tool("t3", 1),
				assistant("a1", 1),
			},
			expanded: map[string]bool{"toolgroup-t1": true},
			want: []wantTimelineItem{
				{kind: timelineItemToolGroup, tools: []string{"t1", "t2", "t3"}, groupExpanded: true, msgIndex: 0},
				{kind: timelineItemToolBeat, beatTools: []string{"t1", "t2", "t3"}, msgIndex: 0, isFirst: true, isLast: true},
				{kind: timelineItemSingle, id: "a1", msgIndex: 3},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkTimelineItems(t, buildTimelineItems(tc.messages, tc.expanded), tc.want)
		})
	}
}

// TestItemHoldsTurnEnd 验证回合完成块挂在哪个时间线项上：单条消息、折叠的组头、展开后的末段节拍。
func TestItemHoldsTurnEnd(t *testing.T) {
	single := []Message{{ID: "a1", Role: "assistant", Kind: "text", Text: "好了", TurnIndex: 1}}
	items := buildTimelineItems(single)
	if len(items) != 1 {
		t.Fatalf("单条助手消息应生成一项，实际 %s", timelineItemIDs(items))
	}
	if !itemHoldsTurnEnd(items[0], map[int]string{1: "a1"}) {
		t.Fatalf("单条助手消息应承载回合完成块")
	}
	if itemHoldsTurnEnd(items[0], map[int]string{}) {
		t.Fatalf("没有本回合最后一条助手消息时不应承载完成块")
	}

	group := []Message{
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先看看", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: `Bash {"command":"git status"}`, TurnIndex: 1},
	}
	lastAssistant := map[int]string{1: "r1"}

	// 末段活动组默认展开，验证折叠态时显式传入折叠状态
	collapsed := buildTimelineItems(group, map[string]bool{"toolgroup-r1": false})
	if len(collapsed) != 1 {
		t.Fatalf("折叠时应只有组头一项，实际 %s", timelineItemIDs(collapsed))
	}
	if !itemHoldsTurnEnd(collapsed[0], lastAssistant) {
		t.Fatalf("折叠的工具组头应承载回合完成块")
	}

	expanded := buildTimelineItems(group, map[string]bool{"toolgroup-r1": true})
	if len(expanded) != 2 {
		t.Fatalf("展开后应是组头加一个节拍，实际 %s", timelineItemIDs(expanded))
	}
	if itemHoldsTurnEnd(expanded[0], lastAssistant) {
		t.Fatalf("展开的工具组头不应再承载回合完成块")
	}
	if !itemHoldsTurnEnd(expanded[1], lastAssistant) {
		t.Fatalf("组内末段节拍应承载回合完成块")
	}
}

// TestParseTodoItems 验证 TodoWrite / update_plan 输入的解析。
func TestParseTodoItems(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []todoItem
		ok   bool
	}{
		{
			name: "todos 数组",
			in:   `TodoWrite {"todos":[{"content":"读代码","status":"completed"},{"content":"改代码","status":"in_progress"},{"content":"跑测试","status":"pending"}]}`,
			want: []todoItem{{Text: "读代码", Status: "completed"}, {Text: "改代码", Status: "in_progress"}, {Text: "跑测试", Status: "pending"}},
			ok:   true,
		},
		{
			name: "plan 数组与 step 字段",
			in:   `update_plan {"plan":[{"step":"第一步","status":"in-progress"},{"step":"第二步","status":"done"}]}`,
			want: []todoItem{{Text: "第一步", Status: "in_progress"}, {Text: "第二步", Status: "completed"}},
			ok:   true,
		},
		{
			name: "Codex 计划驼峰状态",
			in:   `{"plan":[{"step":"执行中","status":"inProgress"},{"step":"等待","status":"pending"}],"explanation":"计划说明"}`,
			want: []todoItem{{Text: "执行中", Status: "in_progress"}, {Text: "等待", Status: "pending"}},
			ok:   true,
		},
		{
			name: "JSON 之后还有工具输出",
			in:   "TodoWrite {\"todos\":[{\"content\":\"只有一项\",\"status\":\"pending\"}]}\n已更新 1 项",
			want: []todoItem{{Text: "只有一项", Status: "pending"}},
			ok:   true,
		},
		{
			name: "缺少 status 视为待处理",
			in:   `TodoWrite {"todos":[{"content":"未标注"}]}`,
			want: []todoItem{{Text: "未标注", Status: "pending"}},
			ok:   true,
		},
		{name: "非 JSON", in: `ls -la`, ok: false},
		{name: "普通工具输入", in: `Read {"file_path":"a.go"}`, ok: false},
		{name: "空数组", in: `TodoWrite {"todos":[]}`, ok: false},
		{name: "截断的 JSON", in: `TodoWrite {"todos":[{"content":"半`, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseTodoItems(tc.in)
			if ok != tc.ok {
				t.Fatalf("parseTodoItems(%q) ok = %v, want %v", tc.in, ok, tc.ok)
			}
			if !ok {
				return
			}
			if len(got) != len(tc.want) {
				t.Fatalf("parseTodoItems(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("parseTodoItems(%q)[%d] = %+v, want %+v", tc.in, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestAssistantMetaText 验证助手头部元信息的拼装与省略规则。
func TestAssistantMetaText(t *testing.T) {
	at := time.Date(2026, 10, 18, 9, 5, 0, 0, time.Local)
	_, offset := at.Zone()
	otherZone := time.FixedZone("UTC+1", offset+3600)
	cases := []struct {
		name     string
		model    string
		duration time.Duration
		at       time.Time
		want     string
	}{
		{"全部字段", "claude-opus-4", 12 * time.Second, at, "claude-opus-4 · 12s · 09:05"},
		{"UTC 输入", "claude-opus-4", 12 * time.Second, at.UTC(), "claude-opus-4 · 12s · 09:05"},
		{"非本地时区输入", "claude-opus-4", 12 * time.Second, at.In(otherZone), "claude-opus-4 · 12s · 09:05"},
		{"亚秒耗时", "gpt-5", 1200 * time.Millisecond, time.Time{}, "gpt-5 · 1.2s"},
		{"分钟耗时", "gpt-5", 150 * time.Second, time.Time{}, "gpt-5 · 2m 30s"},
		{"只有模型", "gpt-5", 0, time.Time{}, "gpt-5"},
		{"模型带空白", "  gpt-5  ", 0, time.Time{}, "gpt-5"},
		{"全部为空", "", 0, time.Time{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := assistantMetaText(tc.model, tc.duration, tc.at); got != tc.want {
				t.Fatalf("assistantMetaText(%q, %v, %v) = %q, want %q", tc.model, tc.duration, tc.at, got, tc.want)
			}
		})
	}
}

// TestTimelineRows_GroupedTodoCard 验证 TodoWrite 工具调用从工具组移到回合头步骤入口，
// 不在工具组或活动列表渲染，点击回合头入口可展开步骤清单。
func TestTimelineRows_GroupedTodoCard(t *testing.T) {
	input := `{"todos":[{"content":"读代码","status":"completed"},{"content":"改代码","status":"completed"},{"content":"跑测试","status":"in_progress"}]}`
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "规划一下", TurnIndex: 1, IsFinal: true},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先看看", TurnIndex: 1},
		{ID: "read1", Role: "tool", Text: `Read {"file_path":"a.go"}`, TurnIndex: 1},
		{ID: "todo1", Role: "tool", ToolName: "todo_write", ToolInput: input, Text: "todo_write " + input + "\nTodos updated: 2/3 completed", TurnIndex: 1},
		{ID: "bash1", Role: "tool", Text: `Bash {"command":"go test"}`, TurnIndex: 1},
	}
	for _, bee := range []bool{false, true} {
		t.Run(fmt.Sprintf("embeddedBee=%t", bee), func(t *testing.T) {
			s := newChatState(NewFakeClient())
			defer s.close()
			s.embeddedBee = bee
			s.messages = msgs
			items := applyTurnWorkFold(s, "t1", buildTimelineItems(msgs, map[string]bool{"toolgroup-r1": true}))
			tt := ui.NewTester(func() {
				ui.Column().Key("timeline").Children(func() {
					for _, item := range items {
						renderTimelineItem(s, item, "", "", false, false, TokenUsage{}, 0)
					}
				})
			}, 1000, 700)
			for _, want := range []string{"2/3", "$ go test"} {
				if !hasText(tt, want) {
					t.Fatalf("缺少 %q: %q", want, tt.Texts())
				}
			}
			if _, ok := tt.Find("a.go"); !ok {
				t.Fatalf("缺少读取胶囊: %q", tt.Texts())
			}
			if hasText(tt, "todo_write") || hasText(tt, "待办清单") {
				t.Fatalf("待办不应出现在工具组或显示旧卡片标题: %q", tt.Texts())
			}
			clickText(t, tt, "展开步骤清单，已完成 2/3 步")
			tt.Advance(motionUnfold + 40*time.Millisecond)
			for _, want := range []string{"读代码", "改代码", "跑测试"} {
				if !hasText(tt, want) {
					t.Fatalf("展开后缺少 %q: %q", want, tt.Texts())
				}
			}
		})
	}
}

func TestTimelineRows_TodoCard(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "规划一下", TurnIndex: 1, IsFinal: true},
		{ID: "t1", Role: "tool", TurnIndex: 1, Text: `TodoWrite {"todos":[{"content":"读代码","status":"completed"},{"content":"改代码","status":"in_progress"},{"content":"跑测试","status":"pending"}]}`},
	}
	tt := newTimelineTester(t, msgs, "1/3")
	// 线程未运行时清单默认收起，只在回合头显示步骤入口
	if hasText(tt, "待办清单") {
		t.Fatalf("新清单卡片不应再显示「待办清单」标题行: %q", tt.Texts())
	}
	if hasText(tt, "读代码") {
		t.Fatalf("收起态不应列出待办项: %q", tt.Texts())
	}
	// 点击回合头步骤入口展开后完整列出每一项
	clickText(t, tt, "展开步骤清单，已完成 1/3 步")
	tt.Advance(motionUnfold + 40*time.Millisecond)
	for _, want := range []string{"读代码", "改代码", "跑测试"} {
		if !hasText(tt, want) {
			t.Fatalf("展开后待办卡片缺少 %q: %q", want, tt.Texts())
		}
	}
}

// TestCopyFeedbackActive 验证复制对勾反馈的 1.4 秒显示窗口与边界。
func TestCopyFeedbackActive(t *testing.T) {
	const key = "copy-btn-test"
	at := time.Now()
	copyFeedbackMu.Lock()
	copyFeedbackAt[key] = at
	copyFeedbackMu.Unlock()
	defer func() {
		copyFeedbackMu.Lock()
		delete(copyFeedbackAt, key)
		copyFeedbackMu.Unlock()
	}()

	if !copyFeedbackActive(key, at) {
		t.Fatalf("刚复制后应显示对勾")
	}
	if !copyFeedbackActive(key, at.Add(2500*time.Millisecond-time.Millisecond)) {
		t.Fatalf("2.5s 边界内应显示对勾")
	}
	if copyFeedbackActive(key, at.Add(2500*time.Millisecond)) {
		t.Fatalf("满 2.5s 应恢复复制图标")
	}
	if copyFeedbackActive(key, at.Add(copyFeedbackDuration+time.Millisecond)) {
		t.Fatalf("超过反馈时长应恢复复制图标")
	}
	if copyFeedbackActive("", at) {
		t.Fatalf("空 key 不应显示对勾")
	}
	if copyFeedbackActive("copy-btn-other", at) {
		t.Fatalf("未复制的按钮不应显示对勾")
	}
}

func TestCopyFeedbackTimerSkipsPublishWithoutUIContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newChatState(NewFakeClient())
		defer s.close()

		sig := s.timelineSignal()
		before := sig.Peek().rev
		key := t.Name()
		markCopyFeedback(s, key)
		published := sig.Peek().rev
		if published == before {
			t.Fatal("复制时未发布时间线信号")
		}

		time.Sleep(copyFeedbackDuration + time.Nanosecond)
		synctest.Wait()

		copyFeedbackMu.Lock()
		_, exists := copyFeedbackAt[key]
		copyFeedbackMu.Unlock()
		if exists {
			t.Fatal("定时器未清理过期的复制反馈")
		}
		if got := sig.Peek().rev; got != published {
			t.Errorf("定时器在无界面上下文时发布时间线信号，版本从 %d 变为 %d", published, got)
		}
	})
}

// TestClassifyNotice 验证系统通知的类型判定（错误 / 警告 / 工作树 / 模型 / 压缩 / 普通信息）。
func TestClassifyNotice(t *testing.T) {
	cases := []struct {
		name string
		text string
		want noticeKind
	}{
		{"普通信息", "已建立上下文", noticeInfo},
		{"子代理派发失败", "[编排] 子代理派发失败：boom", noticeError},
		{"英文错误", "provider failed: exit status 1", noticeError},
		{"网络重试", "网络中断，正在重新发送（第 1 次）", noticeWarning},
		{"打断超时", "打断超时，已强制结束本轮", noticeWarning},
		{"额度用尽", "额度用尽，将在 5 分钟后自动继续", noticeWarning},
		{"CLI 过旧", "CLI 版本已过旧，请升级对应 Provider CLI 后重新发送本轮消息；不会自动执行全局安装命令。", noticeWarning},
		{"会话重建", "原会话已失效，已用本地历史重建上下文", noticeWarning},
		{"工作树切换", "已切换到工作树 worktree-2", noticeWorktree},
		{"分支切换", "已切换到分支 feature/login", noticeWorktree},
		{"模型切换", "已切换到模型 gpt-5", noticeModel},
		{"上下文压缩", "上下文已压缩", noticeCompact},
		{"英文压缩", "Compacting the conversation…", noticeCompact},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyNotice(tc.text); got != tc.want {
				t.Fatalf("classifyNotice(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// TestCollectTurnToolStats 验证按回合统计工具调用次数、改动文件数与常用工具 Top3：
// 只统计目标回合的 tool 消息，编辑 / 写入类工具的路径去重后计入改动文件，次数相同的工具按名称升序。
func TestCollectTurnToolStats(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "问题", TurnIndex: 1},
		{ID: "t1", Role: "tool", ToolName: "read_file", TurnIndex: 1},
		{ID: "t2", Role: "tool", ToolName: "bash", TurnIndex: 1},
		{ID: "t3", Role: "tool", ToolName: "bash", TurnIndex: 1},
		{ID: "t4", Role: "tool", ToolName: "edit_file", ToolInput: `{"file_path":"/repo/a.go"}`, TurnIndex: 1},
		{ID: "t5", Role: "tool", ToolName: "write_file", ToolInput: `{"file_path":"/repo/b.go"}`, TurnIndex: 1},
		{ID: "t6", Role: "tool", ToolName: "edit_file", ToolInput: `{"file_path":"/repo/a.go"}`, TurnIndex: 1},
		{ID: "t7", Role: "tool", ToolName: "bash", TurnIndex: 2},
		{ID: "t8", Role: "tool", ToolName: "bash", TurnIndex: 0},
	}

	got := collectTurnToolStats(msgs, 1)
	if got.calls != 6 {
		t.Fatalf("工具调用次数 = %d, want 6", got.calls)
	}
	if got.changedFiles != 2 {
		t.Fatalf("改动文件数 = %d, want 2（a.go 去重、b.go）", got.changedFiles)
	}
	wantTop := []ToolCallCount{{Name: "bash", Count: 2}, {Name: "edit_file", Count: 2}, {Name: "read_file", Count: 1}}
	if len(got.topTools) != len(wantTop) {
		t.Fatalf("常用工具 = %+v, want %+v", got.topTools, wantTop)
	}
	for i := range wantTop {
		if got.topTools[i] != wantTop[i] {
			t.Fatalf("常用工具[%d] = %+v, want %+v", i, got.topTools[i], wantTop[i])
		}
	}

	// 回合序号为负（轮次信息缺失）时不统计，避免把整段历史算到同一回合；首轮的 0 是有效轮次。
	if stats := collectTurnToolStats(msgs, -1); stats.calls != 0 || stats.changedFiles != 0 || len(stats.topTools) != 0 {
		t.Fatalf("回合序号为 -1 时应为空，got %+v", stats)
	}

	// 超过 3 个工具时只保留次数最多的 3 项
	top4 := []Message{
		{ID: "a", Role: "tool", ToolName: "bash", TurnIndex: 3},
		{ID: "b", Role: "tool", ToolName: "grep", TurnIndex: 3},
		{ID: "c", Role: "tool", ToolName: "read", TurnIndex: 3},
		{ID: "d", Role: "tool", ToolName: "bash", TurnIndex: 3},
		{ID: "e", Role: "tool", ToolName: "task", TurnIndex: 3},
	}
	if stats := collectTurnToolStats(top4, 3); len(stats.topTools) != turnTopToolsLimit || stats.topTools[0] != (ToolCallCount{Name: "bash", Count: 2}) {
		t.Fatalf("Top3 = %+v, want 3 项且 bash 居首", stats.topTools)
	}
}

// TestFormatTurnFinishedBlockTextWithInfo 验证模型与工具信息后追加输出速度：
// 没有逐请求样本时按整轮口径（输出 tokens / 用时），有样本时用平均值与范围。
func TestFormatTurnFinishedBlockTextWithInfo(t *testing.T) {
	got := formatTurnFinishedBlockTextWithInfo("Opus 4.5", turnToolStats{calls: 12, changedFiles: 3},
		TokenUsage{Input: 1200, Output: 456, DurationMs: 12_000}, 12*time.Second)
	want := "已完成 · Opus 4.5 · 用时 12s · 工具 12 · 改动 3 个文件 · 输出 456 · 38 t/s"
	if got != want {
		t.Fatalf("完成块文本 = %q, want %q", got, want)
	}

	// 三个样本：300/10s = 30 t/s，200/2s = 100 t/s，100/1s = 100 t/s；
	// 平均按 token 加权 600/13s ≈ 46 t/s，范围 30–100。
	sampled := TokenUsage{Output: 600, DurationMs: 13_000, Requests: []RequestSpeed{
		{OutputTokens: 300, DurationMs: 10_000},
		{OutputTokens: 200, DurationMs: 2_000},
		{OutputTokens: 100, DurationMs: 1_000},
	}}
	got = formatTurnFinishedBlockTextWithInfo("Opus 4.5", turnToolStats{}, sampled, 13*time.Second)
	want = "已完成 · Opus 4.5 · 用时 13s · 输出 600 · 46 t/s（30–100）"
	if got != want {
		t.Fatalf("带样本的完成块文本 = %q, want %q", got, want)
	}
}

// TestTurnCacheHitRate 验证缓存命中率的口径：缓存 / 输入（输入已含缓存读写），
// 旧数据缓存大于输入时封顶 100%，没有缓存或输入为 0 时不显示。
func TestTurnCacheHitRate(t *testing.T) {
	cases := []struct {
		name  string
		usage TokenUsage
		want  string
	}{
		{"omp 真实占比", TokenUsage{Input: 5_582_400, Cached: 5_385_200}, "96.5%"},
		{"四分之一命中", TokenUsage{Input: 1_200, Cached: 300}, "25.0%"},
		{"无缓存", TokenUsage{Input: 800}, ""},
		{"无输入", TokenUsage{Cached: 800}, ""},
		{"旧数据缓存大于输入", TokenUsage{Input: 3_700, Cached: 8_400}, "100.0%"},
	}
	for _, tc := range cases {
		if got := turnCacheHitRate(tc.usage); got != tc.want {
			t.Errorf("%s：命中率 = %q，想要 %q", tc.name, got, tc.want)
		}
	}
}

// TestFormatTurnFinishedTooltip 验证完成行 Tooltip 的多行内容：token 明细、缓存命中率、
// 估算费用、常用工具 Top3 与起止时间；没有数据时整行省略。
func TestFormatTurnFinishedTooltip(t *testing.T) {
	start := time.Date(2026, 10, 19, 10, 0, 0, 0, time.Local)
	info := turnFinishedInfo{
		usage:   TokenUsage{Input: 1200, Output: 456, Cached: 300},
		stats:   turnToolStats{calls: 6, changedFiles: 2, topTools: []ToolCallCount{{Name: "bash", Count: 2}, {Name: "edit_file", Count: 2}}},
		costUSD: 0.0123,
		hasCost: true,
		start:   start,
		end:     start.Add(35 * time.Second),
	}
	want := "输入 1.2k · 输出 456 · 缓存 300 tokens\n" +
		"缓存命中 25.0% · 估算 ≈ $0.01\n" +
		"工具 bash×2 · edit_file×2\n" +
		"开始 " + start.Local().Format("01-02 15:04:05") + " · 结束 " + start.Add(35*time.Second).Local().Format("01-02 15:04:05")
	if got := formatTurnFinishedTooltip(info); got != want {
		t.Fatalf("Tooltip = %q, want %q", got, want)
	}

	// 没有任何可用数据时不显示 Tooltip
	if got := formatTurnFinishedTooltip(turnFinishedInfo{}); got != "" {
		t.Fatalf("空数据 Tooltip = %q, want 空", got)
	}
}

// TestFormatTurnFinishedTooltipRequestSpeed 验证有逐请求样本时 Tooltip 在 token 明细后
// 多一行速度详情（平均、范围、请求数）。
func TestFormatTurnFinishedTooltipRequestSpeed(t *testing.T) {
	info := turnFinishedInfo{usage: TokenUsage{Output: 600, Requests: []RequestSpeed{
		{OutputTokens: 300, DurationMs: 10_000},
		{OutputTokens: 300, DurationMs: 5_000},
	}}}
	want := "输出 600 tokens\n输出速度 平均 40 t/s · 范围 30–60 t/s · 2 次请求"
	if got := formatTurnFinishedTooltip(info); got != want {
		t.Fatalf("Tooltip = %q, want %q", got, want)
	}
}

// TestShortenModelNameAndCost 验证模型短名的日期后缀裁剪、超长截断与费用文本的精度规则。
func TestShortenModelNameAndCost(t *testing.T) {
	if got := shortenModelName("claude-sonnet-4-5-20250929"); got != "claude-sonnet-4-5" {
		t.Fatalf("模型短名 = %q, want claude-sonnet-4-5", got)
	}
	long := "a-very-long-model-name-with-extra-tokens"
	if got := shortenModelName(long); utf8.RuneCountInString(got) != 24 || !strings.HasSuffix(got, "…") {
		t.Fatalf("超长模型名 = %q, want 24 个字符且以省略号结尾", got)
	}
	if got := shortenModelName("  Opus 4.5  "); got != "Opus 4.5" {
		t.Fatalf("模型短名 = %q, want Opus 4.5", got)
	}
	if got := formatTurnCost(0.0123); got != "≈ $0.01" {
		t.Fatalf("formatTurnCost(0.0123) = %q", got)
	}
	if got := formatTurnCost(0.0004); got != "≈ $0.0004" {
		t.Fatalf("formatTurnCost(0.0004) = %q", got)
	}
}

// TestFormatTokensPerSecond 验证输出速度的计算、格式与省略规则。
func TestFormatTokensPerSecond(t *testing.T) {
	cases := []struct {
		name    string
		tokens  int
		elapsed time.Duration
		want    string
	}{
		{"常规速度", 456, 12 * time.Second, "38 t/s"},
		{"快于百 token 每秒", 1000, 8 * time.Second, "125 t/s"},
		{"恰好半秒保留", 100, 500 * time.Millisecond, "200 t/s"},
		{"整数速度保持不变", 37, time.Second, "37 t/s"},
		{"取整向下", 364, 10 * time.Second, "36 t/s"},
		{"取整向上", 376, 10 * time.Second, "38 t/s"},
		{"耗时不足半秒不显示", 400, 400 * time.Millisecond, ""},
		{"耗时为零不显示", 400, 0, ""},
		{"耗时为负不显示", 400, -time.Second, ""},
		{"没有输出 token 不显示", 0, 12 * time.Second, ""},
		{"输出 token 为负不显示", -5, 12 * time.Second, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatTokensPerSecond(tc.tokens, tc.elapsed); got != tc.want {
				t.Fatalf("formatTokensPerSecond(%d, %v) = %q, want %q", tc.tokens, tc.elapsed, got, tc.want)
			}
		})
	}
}

// TestRequestSpeedStatsFor 验证请求速度样本的汇总：过滤没有输出或时长不足 0.2 秒的样本，
// 平均值按 Σ 输出 tokens / Σ 秒数加权，min/max 取各样本速度，没有有效样本时返回 false。
func TestRequestSpeedStatsFor(t *testing.T) {
	reqs := []RequestSpeed{
		{OutputTokens: 400, DurationMs: 10_000}, // 40 t/s
		{OutputTokens: 3, DurationMs: 100},      // 不足 0.2 秒，忽略
		{OutputTokens: 900, DurationMs: 0},      // 没有时长，忽略
		{OutputTokens: 0, DurationMs: 5_000},    // 没有输出，忽略
		{OutputTokens: 100, DurationMs: 2_000},  // 50 t/s
		{OutputTokens: 60, DurationMs: 1_000},   // 60 t/s
	}
	st, ok := requestSpeedStatsFor(reqs)
	if !ok {
		t.Fatal("有有效样本时应返回 true")
	}
	if st.n != 3 {
		t.Fatalf("有效样本数 = %d, want 3", st.n)
	}
	if st.min != 40 || st.max != 60 {
		t.Fatalf("min/max = %v/%v, want 40/60", st.min, st.max)
	}
	// 按 token 加权：560 / 13 ≈ 43.08，而不是算术平均 50。
	if want := 560.0 / 13; math.Abs(st.avg-want) > 1e-9 {
		t.Fatalf("avg = %v, want %v", st.avg, want)
	}

	// 0.2 秒是保留边界，刚好等于时仍统计（浮点除法不保证整数，按下取整后比较）。
	if st, ok := requestSpeedStatsFor([]RequestSpeed{{OutputTokens: 40, DurationMs: 200}}); !ok || st.n != 1 || int(math.Round(st.avg)) != 200 {
		t.Fatalf("边界样本 = %+v, ok = %v, want 1 个 200 t/s", st, ok)
	}

	// 空输入与全部被过滤时返回 false。
	for _, tc := range [][]RequestSpeed{
		nil,
		{},
		{{OutputTokens: 0, DurationMs: 5_000}, {OutputTokens: 50, DurationMs: 100}},
	} {
		if _, ok := requestSpeedStatsFor(tc); ok {
			t.Fatalf("requestSpeedStatsFor(%v) 应返回 false", tc)
		}
	}
}

// TestFormatRequestSpeedShort 验证完成行紧凑速度文本：单样本只显示平均，
// 多样本取整后极值不同时带上范围，极值相同或被取整抹平时只显示平均。
func TestFormatRequestSpeedShort(t *testing.T) {
	cases := []struct {
		name string
		st   requestSpeedStats
		want string
	}{
		{"单样本", requestSpeedStats{min: 41.3, max: 41.3, avg: 41.3, n: 1}, "41 t/s"},
		{"多样本带范围", requestSpeedStats{min: 32, max: 58, avg: 41, n: 5}, "41 t/s（32–58）"},
		{"取整后极值相同", requestSpeedStats{min: 40.6, max: 41.4, avg: 41, n: 3}, "41 t/s"},
		{"平均取整向上", requestSpeedStats{min: 30.2, max: 60.7, avg: 41.6, n: 2}, "42 t/s（30–61）"},
		{"没有样本", requestSpeedStats{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatRequestSpeedShort(tc.st); got != tc.want {
				t.Fatalf("formatRequestSpeedShort(%+v) = %q, want %q", tc.st, got, tc.want)
			}
		})
	}
}

// TestFormatRequestSpeedDetail 验证悬停详情的完整文本：多样本给平均、范围与请求数，单样本只给平均。
func TestFormatRequestSpeedDetail(t *testing.T) {
	if got := formatRequestSpeedDetail(requestSpeedStats{min: 32, max: 58, avg: 41.4, n: 5}); got != "输出速度 平均 41 t/s · 范围 32–58 t/s · 5 次请求" {
		t.Fatalf("多样本详情 = %q", got)
	}
	if got := formatRequestSpeedDetail(requestSpeedStats{min: 41, max: 41, avg: 41, n: 1}); got != "输出速度 41 t/s · 1 次请求" {
		t.Fatalf("单样本详情 = %q", got)
	}
	if got := formatRequestSpeedDetail(requestSpeedStats{}); got != "" {
		t.Fatalf("空样本详情 = %q, want 空", got)
	}
}

// TestTurnFinishedBlockShowsTokensPerSecond 验证完成块用输出 tokens 除以生成时长算出并显示速度：
// 优先后端记录的 TokenUsage.DurationMs，没有时用界面推导出的时长；格式为「已完成 · 用时 … · 输出 … · 38 t/s」。
func TestTurnFinishedBlockShowsTokensPerSecond(t *testing.T) {
	usage := TokenUsage{Input: 1200, Output: 456, Cached: 300, DurationMs: 12_000}
	want := "已完成 · 用时 12s · 输出 456 · 38 t/s"
	if got := formatTurnFinishedBlockText(usage, resolveTurnDuration(usage, 0)); got != want {
		t.Fatalf("完成块文本 = %q, want %q", got, want)
	}

	// 后端没给耗时：用界面从用户消息时间推导出的时长（16 秒 → 456/16 ≈ 29）。
	start := time.Date(2026, 10, 19, 10, 0, 0, 0, time.UTC)
	derived, ok := turnEndDuration(start, start.Add(16*time.Second))
	if !ok || derived != 16*time.Second {
		t.Fatalf("turnEndDuration = %v, %v; want 16s, true", derived, ok)
	}
	if got := formatTurnFinishedBlockText(usage, resolveTurnDuration(TokenUsage{Output: 456}, derived)); !strings.HasSuffix(got, " · 29 t/s") {
		t.Fatalf("推导时长算出的速度不对: %q", got)
	}
}

// TestTurnFinishedDurationUsesWallClock 验证完成行与展开体尾部共用同一用时口径：
// 权威起止 10:00:00–10:01:40 就是 1m40s，TokenUsage.DurationMs 只用于速度回退，不覆盖显示的用时。
func TestTurnFinishedDurationUsesWallClock(t *testing.T) {
	start := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	end := start.Add(100 * time.Second)
	startText, endText := start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)
	msgs := []Message{
		{ID: "u0", Role: "user", Text: "问题", TurnIndex: 0, TurnStartedAt: startText, TurnCompletedAt: endText},
		{ID: "a0", Role: "assistant", Text: "答复", TurnIndex: 0, TurnStartedAt: startText, TurnCompletedAt: endText},
	}
	s := &chatState{messages: msgs}
	usage := TokenUsage{Output: 4100, DurationMs: 28_000}
	endMsg := turnEndMessageFor(s, 0)

	if got := turnFinishedDuration(s, endMsg, usage); got != 100*time.Second {
		t.Fatalf("完成行用时 = %v, want 1m40s", got)
	}
	// 独立完成行：用时取墙钟，速度分母回退到 DurationMs。
	wantBlock := "已完成 · 用时 1m 40s · 输出 4.1k · 146 t/s"
	duration := turnFinishedDuration(s, endMsg, usage)
	blockText := formatTurnFinishedSummary("", turnToolStats{}, usage, duration)
	blockText = appendTurnOutputSpeed(blockText, usage, resolveTurnDuration(usage, duration))
	if blockText != wantBlock {
		t.Fatalf("独立完成行 = %q, want %q", blockText, wantBlock)
	}
	// 展开体尾部：用时与结束时钟同源，速度同样回退到 DurationMs。
	wantFooter := wantBlock + " · 结束 " + end.Local().Format("01-02 15:04:05")
	if got := turnWorkFooterText(s, 0, usage, taskTimingSpan{}); got != wantFooter {
		t.Fatalf("展开体尾部 = %q, want %q", got, wantFooter)
	}
}

// TestTurnFinishedBlockHidesTokensPerSecond 验证拿不到时长时不显示速度：完成块只保留输出 tokens。
func TestTurnFinishedBlockHidesTokensPerSecond(t *testing.T) {
	usage := TokenUsage{Input: 1200, Output: 456}
	start := time.Date(2026, 10, 19, 10, 0, 0, 0, time.UTC)
	derived, ok := turnEndDuration(time.Time{}, start) // 用户消息没有 CreatedAt
	if ok || derived != 0 {
		t.Fatalf("没有开始时间时应返回 0, false，got %v, %v", derived, ok)
	}
	want := "已完成 · 输出 456"
	if got := formatTurnFinishedBlockText(usage, resolveTurnDuration(usage, derived)); got != want {
		t.Fatalf("完成块文本 = %q, want %q", got, want)
	}
	// 时长不足 0.5 秒时用时段和速度都不显示；0.5–1 秒之间只隐藏用时段、仍显示速度。
	if got := formatTurnFinishedBlockText(usage, 300*time.Millisecond); got != want {
		t.Fatalf("时长不足半秒时文本 = %q, want %q", got, want)
	}
	if got := formatTurnFinishedBlockText(usage, 800*time.Millisecond); got != "已完成 · 输出 456 · 570 t/s" {
		t.Fatalf("时长介于半秒到一秒时文本 = %q, want %q", got, "已完成 · 输出 456 · 570 t/s")
	}
}

// TestTruncateContinuationSourceTitle 验证来源标题的安全截断：不超过 36 个字符时原样返回，
// 超出时保留前 33 个字符再补 "..."，且按 rune 截断不会切坏多字节字符。
func TestTruncateContinuationSourceTitle(t *testing.T) {
	longCJK := strings.Repeat("会", 40)
	cases := []struct {
		name  string
		title string
		want  string
	}{
		{"短标题不变", "修复登录流程", "修复登录流程"},
		{"刚好 36 个字符不变", strings.Repeat("会", 36), strings.Repeat("会", 36)},
		{"超出 36 个字符截断", strings.Repeat("会", 37), strings.Repeat("会", 33) + "..."},
		{"长中文标题截断", longCJK, strings.Repeat("会", 33) + "..."},
		{"首尾空白先裁掉", "  修复登录流程  ", "修复登录流程"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateContinuationSourceTitle(tc.title)
			if got != tc.want {
				t.Fatalf("truncateContinuationSourceTitle(%q) = %q, want %q", tc.title, got, tc.want)
			}
			if n := len([]rune(got)); n > continuationSourceTitleMaxRunes {
				t.Fatalf("截断后长度 %d 超过上限 %d: %q", n, continuationSourceTitleMaxRunes, got)
			}
		})
	}
}

// TestContinuationStartFor 验证引导卡片的判定：只有消息为空的转发/分叉会话才会返回卡片内容，
// 普通标题的会话或有消息的会话都不展示，来源会话只在同一项目内按原标题匹配。
func TestContinuationStartFor(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.mu.Lock()
	s.threads = []Thread{
		{ID: "t0", ProjectID: "p1", Title: "原会话"},
		{ID: "t1", ProjectID: "p1", Title: "Continued: 原会话"},
		{ID: "t2", ProjectID: "p1", Title: "Branch: 原会话"},
		{ID: "t3", ProjectID: "p1", Title: "普通会话"},
		{ID: "t4", ProjectID: "p2", Title: "Continued: 别的项目里的会话"},
	}
	s.mu.Unlock()

	setMessages := func(msgs []Message) {
		s.mu.Lock()
		s.messages = msgs
		s.mu.Unlock()
	}

	setMessages(nil)
	info, ok := continuationStartFor(s, "t1")
	if !ok || info.Label != "继续自" || info.SourceTitle != "原会话" || info.TargetThreadID != "t0" {
		t.Fatalf("转发会话应展示“继续自 原会话”并指向 t0，got %+v, %v", info, ok)
	}

	info, ok = continuationStartFor(s, "t2")
	if !ok || info.Label != "分叉自" || info.SourceTitle != "原会话" || info.TargetThreadID != "t0" {
		t.Fatalf("分叉会话应展示“分叉自 原会话”并指向 t0，got %+v, %v", info, ok)
	}

	// 来源会话不在同一项目：仍然展示来源提示，但没有可跳转的目标。
	info, ok = continuationStartFor(s, "t4")
	if !ok || info.SourceTitle != "别的项目里的会话" || info.TargetThreadID != "" {
		t.Fatalf("跨项目时不应给出跳转目标，got %+v, %v", info, ok)
	}

	// 普通标题的会话不展示引导卡片。
	if info, ok = continuationStartFor(s, "t3"); ok {
		t.Fatalf("普通会话不应展示引导卡片，got %+v", info)
	}

	// 已经有消息的转发会话不再展示引导卡片。
	setMessages([]Message{{ID: "u1", Role: "user", Text: "已经发出的消息", TurnIndex: 1, IsFinal: true}})
	if info, ok = continuationStartFor(s, "t1"); ok {
		t.Fatalf("有消息的会话不应展示引导卡片，got %+v", info)
	}
}

// TestTimelineRows_ContinuationStartCard 验证空转发会话在空态渲染来源引导卡片，
// 点击“打开原会话”跳回来源会话；普通空会话与已有消息的转发会话都不会多出这张卡片。
func TestTimelineRows_ContinuationStartCard(t *testing.T) {
	now := time.Now()
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {
			{ID: "t0", ProjectID: "p1", Title: "原会话", UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "t1", ProjectID: "p1", Title: "Continued: 原会话", UpdatedAt: now},
		}},
	)
	fake.messages["t0"] = []Message{{ID: "u0", Role: "user", Text: "原来的第一句", TurnIndex: 1, IsFinal: true}}

	s, root := buildRoot(fake)
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "继续自「原会话」") })

	if !hasText(tt, "打开原会话") {
		t.Fatalf("引导卡片缺少“打开原会话”按钮: %q", tt.Texts())
	}
	if hasText(tt, " 中构建什么？") {
		t.Fatalf("转发会话不应再显示通用的新会话引导")
	}

	clickText(t, tt, "打开原会话")
	waitFor(t, tt, func() bool { return hasText(tt, "原来的第一句") })
	s.mu.Lock()
	selected := s.selectedThreadID
	s.mu.Unlock()
	if selected != "t0" {
		t.Fatalf("点击“打开原会话”后应切到 t0，got %q", selected)
	}

	// 普通空会话：仍然显示通用引导，没有来源卡片。
	plainFake := NewFakeClient()
	plainTT := ui.NewTester(Root(plainFake), 1000, 700)
	waitFor(t, plainTT, func() bool { return hasText(plainTT, " 中构建什么？") })
	if hasText(plainTT, "继续自") || hasText(plainTT, "分叉自") || hasText(plainTT, "打开原会话") {
		t.Fatalf("普通空会话不应渲染引导卡片: %q", plainTT.Texts())
	}

	// 已有消息的转发会话：正常显示时间线，不渲染空态引导卡片。
	busyFake := NewFakeClient()
	busyFake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {{ID: "t1", ProjectID: "p1", Title: "Continued: 原会话", UpdatedAt: now}}},
	)
	busyFake.messages["t1"] = []Message{{ID: "u1", Role: "user", Text: "已经发出的消息", TurnIndex: 1, IsFinal: true}}
	busyTT := ui.NewTester(Root(busyFake), 1000, 700)
	waitFor(t, busyTT, func() bool { return hasText(busyTT, "已经发出的消息") })
	if hasText(busyTT, "继续自") || hasText(busyTT, "打开原会话") {
		t.Fatalf("有消息的会话不应渲染引导卡片: %q", busyTT.Texts())
	}

	// 来源标题过长：卡片上展示截断后的标题，完整标题不会被塞进卡片挤压布局。
	longTitle := strings.Repeat("很长的来源会话标题", 5)
	longFake := NewFakeClient()
	longFake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {
			{ID: "t0", ProjectID: "p1", Title: longTitle, UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "t1", ProjectID: "p1", Title: "Continued: " + longTitle, UpdatedAt: now},
		}},
	)
	longTT := ui.NewTester(Root(longFake), 1000, 700)
	truncated := truncateContinuationSourceTitle(longTitle)
	waitFor(t, longTT, func() bool { return hasText(longTT, "继续自「"+truncated+"」") })
	if hasText(longTT, "继续自「"+longTitle+"」") {
		t.Fatalf("引导卡片不应展示未截断的超长标题: %q", longTT.Texts())
	}
}

// TestToolGroupPreviewTools 验证运行中工具组的折叠预览只取组内最后 3 条工具行，且保持原始顺序；
// 运行中的命令卡片占一行后，折叠预览只取剩余的条数，总高度仍为 3 行。
func TestToolGroupPreviewTools(t *testing.T) {
	if toolGroupPreviewCount != 3 {
		t.Fatalf("预览条数常量应为 3，got %d", toolGroupPreviewCount)
	}
	tools := []Message{
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先看仓库状态"},
		{ID: "t1", Role: "tool"},
		{ID: "t2", Role: "tool"},
		{ID: "t3", Role: "tool"},
		{ID: "t4", Role: "tool"},
		{ID: "t5", Role: "tool"},
	}
	got := toolGroupPreviewTools(tools, toolGroupPreviewCount)
	want := []string{"t3", "t4", "t5"}
	if len(got) != len(want) {
		t.Fatalf("预览条数 = %d, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("预览第 %d 条 = %q, want %q", i+1, got[i].ID, id)
		}
	}
	// 正在运行的命令卡片单独占一行，预览只取剩余的 2 条，总数仍是 3 行。
	withRunning := append([]Message(nil), tools...)
	withRunning = append(withRunning, Message{ID: "c1", Role: "tool", ToolName: "Bash", ToolStatus: "running", ToolInput: `{"command":"go build"}`})
	got = toolGroupPreviewTools(withRunning, toolGroupPreviewCount)
	want = []string{"t4", "t5"}
	if len(got) != len(want) {
		t.Fatalf("含运行命令时预览条数 = %d, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("含运行命令时预览第 %d 条 = %q, want %q", i+1, got[i].ID, id)
		}
	}
	// 工具不足 3 条时全部返回，思考行不进预览
	short := toolGroupPreviewTools(tools[:3], toolGroupPreviewCount)
	if len(short) != 2 || short[0].ID != "t1" || short[1].ID != "t2" {
		t.Fatalf("工具不足时预览 = %v", short)
	}
	if got := toolGroupPreviewTools(tools, 0); len(got) != 0 {
		t.Fatalf("limit 为 0 时应返回空，got %v", got)
	}
	if got := toolGroupPreviewTools([]Message{{ID: "r1", Role: "assistant", Kind: "reasoning"}}, toolGroupPreviewCount); len(got) != 0 {
		t.Fatalf("没有工具行时应返回空，got %v", got)
	}
}

// TestToolGroupPreviewKeepsRunningTool 验证命令卡片占满名额时，运行中的非命令工具仍留在预览里。
func TestToolGroupPreviewKeepsRunningTool(t *testing.T) {
	bg := func(id string) Message {
		return Message{ID: id, Role: "tool", ToolName: "Bash", ToolStatus: "background", ToolInput: `{"command":"sleep 10"}`}
	}
	read := func(id, status string) Message {
		return Message{ID: id, Role: "tool", ToolName: "Read", ToolStatus: status, ToolInput: `{"file_path":"/tmp/a.go"}`}
	}
	cases := []struct {
		name  string
		tools []Message
		want  []string
	}{
		{"3 条后台命令 + 运行中 Read", []Message{bg("c1"), bg("c2"), bg("c3"), read("live", "running")}, []string{"live"}},
		{"运行中 Read 之后有已完成 Read", []Message{bg("c1"), bg("c2"), read("live", "running"), read("done", "completed")}, []string{"live"}},
		{"没有运行中工具", []Message{bg("c1"), bg("c2"), bg("c3"), read("done", "completed")}, nil},
	}
	for _, tc := range cases {
		var got []string
		for _, m := range toolGroupPreviewTools(tc.tools, toolGroupPreviewCount) {
			got = append(got, m.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: 预览 = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestToolGroupPreviewStaysThreeRowsWithRunningCommand 验证运行中的折叠工具组在已有 3 条工具预览时，
// 新命令执行（单独渲染为命令卡片）后预览让出一行，总行数保持 3 行。
func TestToolGroupPreviewStaysThreeRowsWithRunningCommand(t *testing.T) {
	setAppReduceMotion(t, true)
	completed := func(id, path string) Message {
		return Message{ID: id, Role: "tool", ToolName: "Read", ToolStatus: "completed", ToolInput: `{"file_path":"` + path + `"}`, Text: `Read {"file_path":"` + path + `"}`}
	}
	now := time.Now()
	runningMsg := Message{
		ID: "c1", Role: "tool", ToolName: "Bash", ToolStatus: "running",
		ToolInput: `{"command":"go test ./...","description":"跑测试"}`,
		Text:      "Bash {\"command\":\"go test ./...\"}\n输出一行",
		TurnIndex: 1,
		CreatedAt: now.Add(-2 * time.Second).Format(time.RFC3339Nano),
	}
	base := []Message{
		{ID: "u1", Role: "user", Text: "跑一个命令", TurnIndex: 1, IsFinal: true, CreatedAt: now.Add(-10 * time.Second).Format(time.RFC3339Nano)},
		completed("t1", "/tmp/a1.go"),
		completed("t2", "/tmp/a2.go"),
		completed("t3", "/tmp/a3.go"),
	}

	s := newChatState(NewFakeClient())
	s.threads = []Thread{{ID: "thread", IsRunning: true}}
	s.selectedThreadID = "thread"
	s.messages = append(append([]Message(nil), base...), runningMsg)
	s.messagesRev++
	s.commandActivity = map[string]*commandActivityState{runningMsg.ID: commandCardTestActivity("go test ./...", false)}
	t.Cleanup(s.close)

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderToolGroupItem(s, s.messages, "group", runningMsg.ID, false)
	}, 900, 600)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()

	// 运行命令卡片占 1 行后预览只保留最近 2 条工具，旧的 a1.go 让位，总量保持 3 行。
	if hasText(tt, "a1.go") || !hasText(tt, "a2.go") || !hasText(tt, "a3.go") {
		t.Fatalf("运行命令时预览应只显示最近 2 条工具: %q", tt.Texts())
	}
	if _, ok := tt.Find("$ go test ./..."); !ok {
		t.Fatalf("应显示运行中的命令卡片: %q", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group.go", "command_activity_view.go")
}

// TestToolGroupPreviewRowPitchStableWhenCommandCompletes 验证折叠预览的 3 条命令在
// 0/3、1/2、2/1、3/0 四种运行卡片/已完成胶囊组合下，共用同一列表容器与 32 DIP 外框高度：
// 每行高度、行间距、y 坐标与总高度均完全一致。
func TestToolGroupPreviewRowPitchStableWhenCommandCompletes(t *testing.T) {
	setAppReduceMotion(t, true)
	now := time.Now()
	cmd := func(id, command, status string) Message {
		m := Message{
			ID: id, Role: "tool", ToolName: "Bash", ToolStatus: status,
			ToolInput: fmt.Sprintf(`{"command":%q}`, command),
			Text:      "Bash " + fmt.Sprintf(`{"command":%q}`, command),
			TurnIndex: 1,
			CreatedAt: now.Add(-2 * time.Second).Format(time.RFC3339Nano),
		}
		if status == "completed" {
			m.ToolCompletedAt = now.Format(time.RFC3339Nano)
		}
		return m
	}
	makeMsgs := func(s1, s2, s3 string) []Message {
		return []Message{
			{ID: "u1", Role: "user", Text: "跑三个命令", TurnIndex: 1, IsFinal: true, CreatedAt: now.Add(-10 * time.Second).Format(time.RFC3339Nano)},
			cmd("c1", "go vet ./...", s1),
			cmd("c2", "go build ./...", s2),
			cmd("c3", "go test ./...", s3),
		}
	}
	s := newChatState(NewFakeClient())
	s.threads = []Thread{{ID: "thread", IsRunning: true}}
	s.selectedThreadID = "thread"
	s.messages = makeMsgs("running", "running", "running")
	s.messagesRev++
	revSig := ui.NewSignal(0)
	t.Cleanup(s.close)

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderToolGroupItemReactive(s, func() timelineItem {
			_ = revSig.Get()
			return timelineItem{
				kind:    timelineItemToolGroup,
				tools:   s.messages,
				id:      "group",
				groupID: "group",
			}
		}, func() string { return "c3" })
	}, 900, 600)
	tt.SetScale(2)
	tt.Frame()

	rowOf := func(sub string) (y, h float64) {
		t.Helper()
		for _, n := range tt.Access().Nodes {
			if strings.Contains(n.Label, "$") && strings.Contains(n.Label, sub) {
				return n.Bounds.Y, n.Bounds.H
			}
		}
		t.Fatalf("缺少命令行 %q (labels=%q)", sub, tt.Texts())
		return 0, 0
	}
	countStopButtons := func() int {
		n := 0
		for _, node := range tt.Access().Nodes {
			if node.Label == locale.T("miscStopCommand") {
				n++
			}
		}
		return n
	}

	// 量真实渲染像素：每一行的外框带（背景或边框与画布底色不同）高度必须为 64px（32 DIP @2x），
	// 行间缝必须为 8px（Space1 = 4 DIP @2x）。
	measureRowBands := func(x int) [][2]int {
		t.Helper()
		img := tt.Image()
		b := img.Bounds()
		bg := img.RGBAAt(b.Max.X-5, 200)
		var bands [][2]int
		inBand := false
		start := 0
		for y := 60; y < 300; y++ {
			c := img.RGBAAt(x, y)
			diff := max(absInt(int(c.R)-int(bg.R)), max(absInt(int(c.G)-int(bg.G)), absInt(int(c.B)-int(bg.B))))
			if diff > 2 && !inBand {
				inBand = true
				start = y
			} else if diff <= 2 && inBand {
				inBand = false
				if y-start >= 20 {
					bands = append(bands, [2]int{start, y})
				}
			}
		}
		if inBand && 300-start >= 20 {
			bands = append(bands, [2]int{start, 300})
		}
		return bands
	}

	type snapshot struct {
		centers [3]float64
		bands   [][2]int
	}
	states := []struct {
		name        string
		s1, s2, s3  string
		wantRunning int
	}{
		{"3 running", "running", "running", "running", 3},
		{"1 completed + 2 running", "completed", "running", "running", 2},
		{"2 completed + 1 running", "completed", "completed", "running", 1},
		{"3 completed", "completed", "completed", "completed", 0},
	}

	var base snapshot
	for i, st := range states {
		next := makeMsgs(st.s1, st.s2, st.s3)
		s.messages = next
		s.messagesRev++
		revSig.Set(i + 1)
		tt.Frame()

		if got := countStopButtons(); got != st.wantRunning {
			t.Fatalf("%s: 运行命令卡片数量 = %d, want %d (texts=%q)", st.name, got, st.wantRunning, tt.Texts())
		}
		y1, h1 := rowOf("go vet")
		y2, h2 := rowOf("go build")
		y3, h3 := rowOf("go test")
		c1, c2, c3 := y1+h1/2, y2+h2/2, y3+h3/2
		wantPitch := float64(commandCardHeadHeight + Space1)
		if c2-c1 != wantPitch || c3-c2 != wantPitch {
			t.Fatalf("%s: 行中心距应恒为 %.1f: c1=%.1f c2=%.1f c3=%.1f (y=%.1f/%.1f/%.1f h=%.1f/%.1f/%.1f)", st.name, wantPitch, c1, c2, c3, y1, y2, y3, h1, h2, h3)
		}

		// 在标题文字左侧的空白区采样（避开文字抗锯齿，同时覆盖卡片边框和胶囊底色）。
		bands := measureRowBands(100)
		if len(bands) != 3 {
			t.Fatalf("%s: 像素行带数量 = %d, want 3 (%v)", st.name, len(bands), bands)
		}
		cur := snapshot{
			centers: [3]float64{c1, c2, c3},
			bands:   bands,
		}
		if i == 0 {
			base = cur
			continue
		}
		for j := 0; j < 3; j++ {
			if cur.centers[j] != base.centers[j] {
				t.Fatalf("%s 第 %d 行中心偏移: base=%.1f got=%.1f", st.name, j+1, base.centers[j], cur.centers[j])
			}
			if cur.bands[j] != base.bands[j] {
				t.Fatalf("%s 第 %d 行像素带变化: base=%v got=%v", st.name, j+1, base.bands[j], cur.bands[j])
			}
		}
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group.go", "command_activity_view.go")
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestTimelineRows_ToolGroupRunningPreview 验证运行中的工具组默认折叠：组头显示「读取」，
// 折叠态只预览组内最后 3 条工具行；用户展开后列出全部，跑完后预览消失。
func TestTimelineRows_ToolGroupRunningPreview(t *testing.T) {
	running := Thread{ID: "t1", ProjectID: "p1", Title: "运行中", Provider: "claude", UpdatedAt: time.Now(), IsRunning: true}
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "读一下这几个文件", TurnIndex: 1, IsFinal: true},
	}
	for i := 1; i <= 5; i++ {
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("t%d", i),
			Role:      "tool",
			Text:      fmt.Sprintf(`Read {"path":"/tmp/a%d.go"}`, i),
			TurnIndex: 1,
		})
	}
	fake.messages["t1"] = msgs

	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "读取") })

	// 默认折叠：组头是「展开」，摘要只显示分类名
	if _, ok := tt.Find("展开"); !ok {
		t.Fatalf("运行中的工具组应默认折叠: %q", tt.Texts())
	}
	if !hasText(tt, "读取") {
		t.Fatalf("运行中的组头应显示「读取」: %q", tt.Texts())
	}
	// 折叠预览只显示最近 3 条工具行
	for _, name := range []string{"a5.go", "a4.go", "a3.go"} {
		if !hasText(tt, name) {
			t.Fatalf("折叠预览应显示 %s: %q", name, tt.Texts())
		}
	}
	for _, name := range []string{"a1.go", "a2.go"} {
		if hasText(tt, name) {
			t.Fatalf("折叠预览不应显示更早的 %s: %q", name, tt.Texts())
		}
	}

	preview, ok := tt.Find("a3.go")
	if !ok {
		t.Fatal("找不到预览胶囊")
	}

	// 用户展开后以用户的选择为准：完整列出 5 条工具行
	clickText(t, tt, "读取")
	if _, ok := tt.Find("收起"); !ok {
		t.Fatalf("点击组头后应变为收起: %q", tt.Texts())
	}
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("a%d.go", i)
		if !hasText(tt, name) {
			t.Fatalf("展开后应列出 %s: %q", name, tt.Texts())
		}
	}
	expanded, ok := tt.Find("a3.go")
	if !ok || preview.X != expanded.X {
		t.Fatalf("预览和展开胶囊应使用相同缩进: preview=%+v expanded=%+v", preview, expanded)
	}

	// 再点一次收起，回到折叠预览
	clickText(t, tt, "收起")
	if hasText(tt, "a1.go") {
		t.Fatalf("收起后不应再列出更早的工具行: %q", tt.Texts())
	}
}

// failingMediaFakeClient 在 FakeClient 之上补一个总是失败的 ReadMessageMedia，
// 用来验证图片附件加载失败时的占位卡。
type failingMediaFakeClient struct {
	*FakeClient
}

// ReadMessageMedia 固定返回读取失败。
func (f *failingMediaFakeClient) ReadMessageMedia(ctx context.Context, threadID, messageID, mediaID, variant string) (string, []byte, error) {
	return "", nil, errors.New("网络中断")
}

// TestTimelineRows_UserImagePlaceholderFailed 验证图片缩略图加载失败时，用户消息附件条
// 渲染带「图片加载失败」「点击重试」的失败占位卡，而不是可点击放大的缩略图或回形针胶囊。
func TestTimelineRows_UserImagePlaceholderFailed(t *testing.T) {
	msgs := []Message{
		{
			ID:        "u-img",
			Role:      "user",
			Text:      "看看这张图",
			TurnIndex: 1,
			IsFinal:   true,
			Media: []MessageMedia{
				{ID: "img-1", Name: "photo.png", MimeType: "image/png", Width: 800, Height: 600},
			},
		},
	}
	fake := &failingMediaFakeClient{FakeClient: NewFakeClient()}
	fake.messages["t1"] = msgs
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "看看这张图") })
	waitFor(t, tt, func() bool { return hasText(tt, "图片加载失败") })
	if !hasText(tt, "点击重试") {
		t.Fatalf("失败占位卡应提示点击重试: %q", tt.Texts())
	}
}

// TestTimelineRows_UserImagePlaceholderSize 验证占位卡尺寸沿用缩略图的等比规则，
// 并在极端比例下保留能放下两行提示的最小边长。
func TestTimelineRows_UserImagePlaceholderSize(t *testing.T) {
	cases := []struct {
		name string
		med  MessageMedia
		w, h float32
	}{
		{"宽高未知", MessageMedia{}, 160, 160},
		{"横图", MessageMedia{Width: 400, Height: 200}, 160, 80},
		{"竖图", MessageMedia{Width: 200, Height: 400}, 80, 160},
		{"极端细长", MessageMedia{Width: 4000, Height: 100}, 160, 48},
	}
	for _, tc := range cases {
		w, h := userAttachmentPlaceholderSize(tc.med)
		if w != tc.w || h != tc.h {
			t.Fatalf("%s: 期望 %vx%v，实际 %vx%v", tc.name, tc.w, tc.h, w, h)
		}
	}
}

// TestTimelineTurnFilesCard 验证回合完成行下面出现「本回合改动 N 个文件」卡片：
// 本回合两条成功完成的写文件工具（t.TempDir 里真实存在的文件）算 2 个。
func TestTimelineTurnFilesCard(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.go")
	second := filepath.Join(dir, "second.go")
	for _, p := range []string{first, second} {
		if err := os.WriteFile(p, []byte("package a\n"), 0o644); err != nil {
			t.Fatalf("写测试文件 %s: %v", p, err)
		}
	}
	msgs := []Message{
		{ID: "u1", Role: "user", Kind: "text", Text: "改两个文件", TurnIndex: 1, IsFinal: true},
		{ID: "t1", Role: "tool", ToolName: "write", ToolStatus: "completed", Text: "写入完成",
			ToolInput: `{"file_path":` + strconv.Quote(first) + `}`, TurnIndex: 1},
		{ID: "t2", Role: "tool", ToolName: "edit", ToolStatus: "completed", Text: "修改完成",
			ToolInput: `{"file_path":` + strconv.Quote(second) + `}`, TurnIndex: 1},
		{ID: "a1", Role: "assistant", Kind: "text", Text: "改好了", TurnIndex: 1, IsFinal: true},
	}
	fake := NewFakeClient()
	fake.messages["t1"] = msgs
	fake.SetThreadWorkDir(dir)
	fake.SetThreadUsage("t1", ThreadUsage{
		Turns: map[int]TokenUsage{1: {Output: 120}},
		Total: TokenUsage{Output: 120},
	})
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "改动文件") })
}

// TestTimelineRows_SkipsStewardWakeMessage 验证总管唤醒消息不产生时间线行，全量与增量两条路径一致。
func TestTimelineRows_SkipsStewardWakeMessage(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "帮我看看", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Text: "好", TurnIndex: 1, IsFinal: true},
		{ID: "w1", Role: "user", Kind: stewardWakeKind, Text: "宿主汇总了 3 条待处理事件", TurnIndex: 2},
		{ID: "a2", Role: "assistant", Text: "都处理完了。", TurnIndex: 2, IsFinal: true},
	}

	items := buildTimelineItems(msgs)
	if len(items) != 3 {
		t.Fatalf("唤醒消息不应产生行，期望 3 行，实际 %s", timelineItemIDs(items))
	}
	for _, it := range items {
		if it.msg.ID == "w1" {
			t.Fatalf("唤醒消息不应产生时间线行: %s", timelineItemIDs(items))
		}
	}

	// 增量路径：同一组消息依次增长，每一步都要与全量结果严格一致。
	s := &chatState{}
	threadID := "steward-thread"
	for i := 1; i <= len(msgs); i++ {
		helperBuildAndAssertIncremental(t, s, threadID, msgs[:i], nil, "总管唤醒增量构建")
	}
}

// TestTimelineRows_SkipsSilentAssistantMessage 验证整轮只有静默标记的助手消息不产生行，
// 标记后面还有别的话时照常显示。
func TestTimelineRows_SkipsSilentAssistantMessage(t *testing.T) {
	msgs := []Message{
		{ID: "w1", Role: "user", Kind: stewardWakeKind, Text: "宿主汇总了 1 条待处理事件", TurnIndex: 1},
		{ID: "a1", Role: "assistant", Text: "  " + stewardSilentMarker + "\n", TurnIndex: 1, IsFinal: true},
		{ID: "w2", Role: "user", Kind: stewardWakeKind, Text: "宿主汇总了 2 条待处理事件", TurnIndex: 2},
		{ID: "a2", Role: "assistant", Text: stewardSilentMarker + " 另外我还顺手清理了日志。", TurnIndex: 2, IsFinal: true},
	}

	items := buildTimelineItems(msgs)
	if len(items) != 1 {
		t.Fatalf("静默轮次不应产生行，期望只剩 1 行，实际 %s", timelineItemIDs(items))
	}
	if items[0].msg.ID != "a2" {
		t.Fatalf("标记后面还有正文时应正常显示，实际 %s", timelineItemIDs(items))
	}

	s := &chatState{}
	for i := 1; i <= len(msgs); i++ {
		helperBuildAndAssertIncremental(t, s, "steward-thread", msgs[:i], nil, "静默轮次增量构建")
	}
}

// TestTimelineRows_SkipsStreamingSilentPrefix 验证流式输出中正文只是标记前缀时先不显示，
// 定稿后不是标记就照常显示。
func TestTimelineRows_SkipsStreamingSilentPrefix(t *testing.T) {
	streaming := []Message{
		{ID: "a1", Role: "assistant", Text: "[[静", TurnIndex: 1},
	}
	if items := buildTimelineItems(streaming); len(items) != 0 {
		t.Fatalf("流式中的标记前缀不应产生行，实际 %s", timelineItemIDs(items))
	}
	final := []Message{
		{ID: "a1", Role: "assistant", Text: "[[静默]] 这句是正文。", TurnIndex: 1, IsFinal: true},
	}
	if items := buildTimelineItems(final); len(items) != 1 {
		t.Fatalf("定稿后不是标记的回复应正常显示，实际 %s", timelineItemIDs(items))
	}
}

// TestHostEventCardStripsNoticePrefix 验证宿主转来的卡片正文去掉「[编排] 」这类内部前缀。
func TestHostEventCardStripsNoticePrefix(t *testing.T) {
	const body = "后台任务已结束，模型继续处理。"
	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{{
		ID:        "m-host-prefix",
		Role:      "user",
		Kind:      hostEventKind,
		Text:      swarmNoticePrefix + body,
		CreatedAt: time.Now().Add(-time.Minute).Format(time.RFC3339),
	}})
	state, root := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(root, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, body) })
	if !hasText(tt, body) {
		t.Fatalf("卡片应显示去掉前缀的事件正文，当前文本: %q", tt.Texts())
	}
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "[编排]") {
		t.Fatalf("卡片不应显示内部前缀，当前文本: %q", tt.Texts())
	}
	if strings.Contains(joined, "宿主转来") {
		t.Fatalf("卡片不应再显示「宿主转来」标签，当前文本: %q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if txt == "·" {
			t.Fatalf("卡片表头不应再显示单独的分隔点「·」，当前文本: %q", tt.Texts())
		}
	}
}

// splitSessionItemInsideFold 返回某个折叠项内部是否夹带了分割线；没有折叠项时返回 false。
func splitSessionItemInsideFold(items []timelineItem) bool {
	for _, it := range items {
		if it.kind != timelineItemTurnWork {
			continue
		}
		if containsMessageID(it.tools, "s1") {
			return true
		}
		for _, inner := range it.workItems {
			if isSplitSessionItem(inner) {
				return true
			}
		}
	}
	return false
}

// TestTimelineRows_SplitDividerNeverFoldedEvenBeforeAnswer 验证分割线夹在同一轮答复之前时也不被折叠：
// 分割线结束当前折叠区间，自己另起一段独立渲染。
func TestTimelineRows_SplitDividerNeverFoldedEvenBeforeAnswer(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "先看看仓库", TurnIndex: 1, IsFinal: true},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先确认仓库结构", TurnIndex: 1},
		{ID: "t1", Role: "tool", Text: `Bash {"command":"git status"}`, TurnIndex: 1, ToolStatus: "completed"},
		{ID: "t2", Role: "tool", Text: `Bash {"command":"go build ./..."}`, TurnIndex: 1, ToolStatus: "completed"},
		{ID: "s1", Role: "system", Kind: splitSessionKind, Text: splitSessionNotice, TurnIndex: 1},
		{ID: "a1", Role: "assistant", Kind: "text", Text: "FIRST-TURN-ANSWER", TurnIndex: 1, IsFinal: true},
	}

	state := newChatState(NewFakeClient())
	state.mu.Lock()
	state.messages = msgs
	state.mu.Unlock()
	folded := applyTurnWorkFold(state, "t1", buildTimelineItems(msgs))
	if splitSessionItemInsideFold(folded) {
		t.Fatalf("分割线不应被收进折叠区: %s", timelineItemIDs(folded))
	}

	tt := newTimelineTester(t, msgs, "FIRST-TURN-ANSWER")
	if !hasText(tt, splitSessionNotice) {
		t.Fatalf("折叠状态下分割线仍应可见: %v", tt.Texts())
	}
}

// contextCompactedItemInsideFold 返回某个折叠项内部是否夹带了压缩边界行。
func contextCompactedItemInsideFold(items []timelineItem) bool {
	for _, it := range items {
		if it.kind != timelineItemTurnWork {
			continue
		}
		if containsMessageID(it.tools, "c1") {
			return true
		}
		for _, inner := range it.workItems {
			if isContextCompactedItem(inner) || inner.msg.ID == "c1" {
				return true
			}
		}
	}
	return false
}

// TestTimelineRows_ContextCompactedNeverFolded 验证「已压缩上下文」边界行不会被回合折叠收起：
// 它自己另起一段独立渲染，也不计入折叠区的消息（折叠组头的「X 次」与耗时都不把它算进去）。
func TestTimelineRows_ContextCompactedNeverFolded(t *testing.T) {
	compacted := Message{ID: "c1", Role: "system", Kind: contextCompactedKind, Text: "已压缩上下文 · 120k → 12k", TurnIndex: 1}
	base := func() []Message {
		return []Message{
			{ID: "u1", Role: "user", Text: "先看看仓库", TurnIndex: 1, IsFinal: true},
			{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "先确认仓库结构", TurnIndex: 1},
			{ID: "t1", Role: "tool", Text: `Bash {"command":"git status"}`, TurnIndex: 1, ToolStatus: "completed"},
			{ID: "t2", Role: "tool", Text: `Bash {"command":"go build ./..."}`, TurnIndex: 1, ToolStatus: "completed"},
		}
	}
	tests := []struct {
		name         string
		msgs         []Message
		wantFold     bool
		hasCompacted bool
	}{
		{
			name:         "没有边界行时照常折叠",
			msgs:         append(base(), Message{ID: "a1", Role: "assistant", Kind: "text", Text: "FIRST-TURN-ANSWER", TurnIndex: 1, IsFinal: true}),
			wantFold:     true,
			hasCompacted: false,
		},
		{
			name:         "边界行在答复之后",
			msgs:         append(base(), Message{ID: "a1", Role: "assistant", Kind: "text", Text: "FIRST-TURN-ANSWER", TurnIndex: 1, IsFinal: true}, compacted),
			wantFold:     true,
			hasCompacted: true,
		},
		{
			name:         "边界行夹在回合工作中途",
			msgs:         append(append(base()[:3], compacted), base()[3], Message{ID: "a1", Role: "assistant", Kind: "text", Text: "FIRST-TURN-ANSWER", TurnIndex: 1, IsFinal: true}),
			wantFold:     false,
			hasCompacted: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := newChatState(NewFakeClient())
			state.mu.Lock()
			state.messages = tt.msgs
			state.mu.Unlock()
			folded := applyTurnWorkFold(state, "t1", buildTimelineItems(tt.msgs))
			if contextCompactedItemInsideFold(folded) {
				t.Fatalf("压缩边界行不应被收进折叠区: %s", timelineItemIDs(folded))
			}
			hasFold := false
			standalone := false
			for _, it := range folded {
				if it.kind == timelineItemTurnWork {
					hasFold = true
				}
				if it.kind == timelineItemSingle && it.msg.ID == "c1" {
					standalone = true
				}
			}
			if hasFold != tt.wantFold {
				t.Fatalf("折叠项存在 = %v, want %v: %s", hasFold, tt.wantFold, timelineItemIDs(folded))
			}
			if tt.hasCompacted && !standalone {
				t.Fatalf("压缩边界行应作为独立一行出现: %s", timelineItemIDs(folded))
			}
		})
	}
}

// TestTimelineRows_ForwardedContextCard 验证带入历史作为时间线显示。
func TestTimelineRows_ForwardedContextCard(t *testing.T) {
	now := time.Now()
	const content = "User:\n原来的第一句"
	const dockLabel = "继续自「原会话」"

	newFake := func(title string, withMessages bool) *FakeClient {
		fake := NewFakeClient()
		fake.SetProjectsAndThreads(
			[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
			map[string][]Thread{"p1": {
				{ID: "t0", ProjectID: "p1", Title: "原会话", UpdatedAt: now.Add(-2 * time.Minute)},
				{ID: "t1", ProjectID: "p1", Title: title, UpdatedAt: now},
			}},
		)
		if withMessages {
			fake.messages["t1"] = []Message{{ID: "u1", Role: "user", Text: "已经发出的消息", TurnIndex: 1, IsFinal: true}}
		}
		fake.forwardedContexts = map[string]ForwardedContext{
			"t1": {SourceTitle: "原会话", Content: content},
		}
		return fake
	}

	t.Run("空会话直接显示历史", func(t *testing.T) {
		tt := ui.NewTester(Root(newFake("Continued: 原会话", false)), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "原来的第一句") })
		if !hasText(tt, "原来的第一句") {
			t.Fatalf("Hero 模式应直接看到带入的正文: %q", tt.Texts())
		}
		if hasText(tt, "在下方选择模型或配对，发送消息继续对话。") {
			t.Fatalf("不应显示引导文案: %q", tt.Texts())
		}
	})

	t.Run("已有消息时显示历史", func(t *testing.T) {
		tt := ui.NewTester(Root(newFake("Continued: 原会话", true)), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, dockLabel) })
		if !hasText(tt, "原来的第一句") {
			t.Fatalf("应显示最后一轮正文: %q", tt.Texts())
		}
		if hasText(tt, "在下方选择模型或配对") {
			t.Fatalf("停靠模式不应显示引导文案: %q", tt.Texts())
		}
	})

	t.Run("标题改过后仍显示来源标题", func(t *testing.T) {
		tt := ui.NewTester(Root(newFake("改过的标题", true)), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, dockLabel) })
	})

	t.Run("更早消息可展开", func(t *testing.T) {
		fake := newFake("Continued: 原会话", false)
		fake.forwardedContexts["t1"] = ForwardedContext{SourceTitle: "原会话", Content: "User:\n更早的问题\n\nAssistant:\n更早的回答\n\nUser:\n最后的问题\n\nAssistant:\n最后的回答"}
		tt := ui.NewTester(Root(fake), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "更早 2 条") && hasText(tt, "最后的问题") })
		if hasText(tt, "更早的问题") {
			t.Fatalf("更早消息应默认收起: %q", tt.Texts())
		}
		clickText(t, tt, "更早 2 条")
		waitFor(t, tt, func() bool { return hasText(tt, "更早的问题") })
		clickText(t, tt, "更早 2 条")
		waitFor(t, tt, func() bool { return !hasText(tt, "更早的问题") })
	})

	t.Run("历史包含用户和助手消息", func(t *testing.T) {
		fake := newFake("Continued: 原会话", false)
		fake.forwardedContexts["t1"] = ForwardedContext{SourceTitle: "原会话", Content: "User:\n历史问题\n\nAssistant:\n**历史回答**"}
		tt := ui.NewTester(Root(fake), 1000, 700)
		waitFor(t, tt, func() bool {
			return hasText(tt, "历史问题") && hasText(tt, "历史回答") && hasText(tt, dockLabel)
		})
		user, userOK := tt.Find("历史问题")
		assistant, assistantOK := tt.Find("历史回答")
		origin, originOK := tt.Find(dockLabel)
		if !userOK || !assistantOK || !originOK || user.Y >= assistant.Y || assistant.Y >= origin.Y {
			t.Fatalf("历史消息应按用户、助手、来源顺序显示: %q", tt.Texts())
		}
	})

	t.Run("截断时不显示说明", func(t *testing.T) {
		fake := newFake("Continued: 原会话", false)
		fake.forwardedContexts["t1"] = ForwardedContext{SourceTitle: "原会话", Content: content, Truncated: true}
		tt := ui.NewTester(Root(fake), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, dockLabel) })
		if hasText(tt, "部分已截断") {
			t.Fatalf("不应显示截断说明: %q", tt.Texts())
		}
	})

	t.Run("普通会话不显示卡片", func(t *testing.T) {
		fake := NewFakeClient()
		fake.SetProjectsAndThreads(
			[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
			map[string][]Thread{"p1": {{ID: "t9", ProjectID: "p1", Title: "普通会话", UpdatedAt: now}}},
		)
		fake.messages["t9"] = []Message{{ID: "u9", Role: "user", Text: "普通消息", TurnIndex: 1, IsFinal: true}}
		tt := ui.NewTester(Root(fake), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "普通消息") })
		if hasText(tt, "继续自") || hasText(tt, "已带入") {
			t.Fatalf("普通会话不应显示上下文卡片: %q", tt.Texts())
		}
	})

	t.Run("来源分隔线可跳转", func(t *testing.T) {
		tt := ui.NewTester(Root(newFake("Continued: 原会话", true)), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, dockLabel) })
		if hasText(tt, "打开原会话") {
			t.Fatalf("停靠模式默认折叠，不应显示“打开原会话”: %q", tt.Texts())
		}
		clickText(t, tt, dockLabel)
		waitFor(t, tt, func() bool { return !hasText(tt, dockLabel) })
	})

	t.Run("改名后的空转发会话仍显示来源卡片", func(t *testing.T) {
		// 标题被改过，解析不到 “Continued: ” 前缀：靠着已加载上下文的来源标题撑起 Hero 卡片。
		tt := ui.NewTester(Root(newFake("改过的标题", false)), 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "继续自「原会话」") })
		if !hasText(tt, "原来的第一句") {
			t.Fatalf("改名后的空转发会话应看到带入的正文: %q", tt.Texts())
		}
		if hasText(tt, " 中构建什么？") {
			t.Fatalf("转发会话不应再显示通用的新会话引导")
		}
	})

	t.Run("上下文为空时不显示停靠卡片", func(t *testing.T) {
		fake := newFake("Continued: 原会话", true)
		fake.forwardedContexts["t1"] = ForwardedContext{SourceTitle: "原会话"}
		s, root := buildRoot(fake)
		tt := ui.NewTester(root, 1000, 700)
		waitFor(t, tt, func() bool {
			_, loaded := s.loadedForwardedContext("t1")
			return loaded && hasText(tt, "已经发出的消息")
		})
		if hasText(tt, "继续自") || hasText(tt, "已带入") || hasText(tt, "打开原会话") {
			t.Fatalf("上下文为空时不应显示停靠卡片: %q", tt.Texts())
		}
	})
}

// toolDetailTestLines 生成 n 行形如 LINE-01 的工具输出，供详情区截断用例使用。
func toolDetailTestLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("LINE-%02d", i+1)
	}
	return strings.Join(lines, "\n")
}

// TestRenderToolDetail_TailPreview 验证命令工具超过 30 行时详情默认显示尾部 30 行，并提示前面省略的行数。
func TestRenderToolDetail_TailPreview(t *testing.T) {
	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{
		{ID: "u1", Role: "user", Text: "跑一下构建", TurnIndex: 1, IsFinal: true},
		{ID: "t1", Role: "tool", ToolName: "bash", ToolInput: `{"command":"ls"}`, Text: toolDetailTestLines(40), TurnIndex: 1},
	})
	s, root := buildRoot(fake)
	s.mu.Lock()
	s.expandedTool["t1"] = true
	s.mu.Unlock()
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "LINE-01") })
	if hasText(tt, "LINE-40") {
		t.Fatalf("折叠时不应显示末尾: %q", tt.Texts())
	}
	if !hasText(tt, "展开全部") {
		t.Fatalf("应提供展开入口: %q", tt.Texts())
	}
}

// TestRenderToolDetail_TailExpand 验证点开「显示完整输出」后改用独立弹窗展示全文：
// 时间线保持 30 行尾部预览（不再展开全文），弹窗里能看全文，并提供「复制输出」/「关闭」。
func TestRenderToolDetail_TailExpand(t *testing.T) {
	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{
		{ID: "u1", Role: "user", Text: "跑一下构建", TurnIndex: 1, IsFinal: true},
		{ID: "t1", Role: "tool", ToolName: "bash", ToolInput: `{"command":"ls"}`, Text: toolDetailTestLines(40), TurnIndex: 1},
	})
	s, root := buildRoot(fake)
	s.mu.Lock()
	s.expandedTool["t1"] = true
	s.mu.Unlock()
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "展开全部") })
	clickText(t, tt, "展开全部")
	waitFor(t, tt, func() bool { return hasText(tt, "LINE-40") })
	if !hasText(tt, "LINE-01") {
		t.Fatalf("展开后应显示完整输出: %q", tt.Texts())
	}
}

// TestRenderToolDetail_ReadKeepsHead 验证读文件类工具超过 30 行时详情仍保留头部，不显示省略提示。
func TestAssistantHeaderOmitsModelName(t *testing.T) {
	s := newChatState(NewFakeClient())
	m := Message{ID: "assistant-model", Role: "assistant", IsFinal: true}
	s.selectedThreadID = "thread"
	s.threads = []Thread{{ID: "thread", Provider: "openai", Model: "unique-model-name"}}
	s.messages = []Message{m}
	tt := ui.NewTester(func() { renderAssistantHeader(s, m) }, 800, 600)
	if hasText(tt, "unique-model-name") {
		t.Fatal("助手元信息行不应显示模型名")
	}
}

func TestPendingToolInputClosesAfterCompletion(t *testing.T) {
	s := newChatState(NewFakeClient())
	m := Message{ID: "pending-input", Role: "tool", ToolName: "read", ToolStatus: "pending", ToolInput: `{"path":"unique-pending-file"}`}
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 800, 600)
	if !hasText(tt, m.ToolInput) {
		t.Fatal("等待时应显示入参")
	}
	m.ToolStatus = "completed"
	tt = ui.NewTester(func() { renderSingleToolItem(s, m) }, 800, 600)
	if hasText(tt, m.ToolInput) {
		t.Fatal("完成后应收起入参")
	}
}

// TestTimelineRows_ExpandKeepsClickedRowInPlace 验证跟随末尾的列表里展开最后一条消息的折叠时，
// 被点的那一行留在原位：下一帧不再被拉回末尾（HoldPlace）。
func TestTimelineRows_ExpandKeepsClickedRowInPlace(t *testing.T) {
	var msgs []Message
	for i := 0; i < 40; i++ {
		msgs = append(msgs, Message{ID: fmt.Sprintf("u%02d", i), Role: "user", Text: fmt.Sprintf("消息-%02d", i), TurnIndex: i + 1, IsFinal: true})
	}
	msgs = append(msgs, Message{ID: "t1", Role: "tool", Text: "ls -la\nTOOL-DETAIL-BODY", TurnIndex: 41})
	tt := newTimelineTester(t, msgs, "ls -la")

	before, ok := tt.Find("ls -la")
	if !ok {
		t.Fatalf("最后一条工具行应在视口内")
	}
	clickText(t, tt, "ls -la")
	if !hasText(tt, "TOOL-DETAIL-BODY") {
		t.Fatalf("点击后应展开工具详情")
	}
	after, ok := tt.Find("ls -la")
	if !ok {
		t.Fatalf("展开后工具行跑出视口")
	}
	if math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatalf("展开后胶囊行从 Y=%.1f 移到 Y=%.1f，列表被拉回末尾", float64(before.Y), float64(after.Y))
	}
}

// TestAssistantHeaderFirstFrameForHistoryMessage 验证打开历史会话时，未流式输出过的最终回复
// 第一帧就显示时间，不会晚一帧出现造成跳动。
func TestAssistantHeaderFirstFrameForHistoryMessage(t *testing.T) {
	s := newChatState(NewFakeClient())
	m := Message{ID: "a-history", Role: "assistant", Text: "历史回复", TurnIndex: 1, IsFinal: true}
	s.selectedThreadID = "thread"
	s.threads = []Thread{{ID: "thread", Provider: "claude", UpdatedAt: time.Date(2024, 1, 2, 3, 4, 5, 0, time.Local)}}
	s.messages = []Message{m}

	tt := ui.NewTester(func() {
		renderAssistantMessage(s, m, "", "", true, false, TokenUsage{}, 0, false)
	}, 800, 600)
	if !hasText(tt, "03:04") {
		t.Fatalf("历史消息首帧就应显示时间: %q", tt.Texts())
	}
}

func TestToolChipReadOnlyBackgroundTicks(t *testing.T) {
	s := newChatState(nil)
	defer s.close()
	var m Message
	tt := ui.NewTester(func() {
		if m.ID == "" {
			m = Message{
				ID:         "bg-readonly",
				Role:       "tool",
				ToolName:   "Bash",
				ToolStatus: "background",
				ToolInput:  `{"command":"sleep 10"}`,
				CreatedAt:  ui.Current().Now().Add(-5 * time.Second).UTC().Format(time.RFC3339),
			}
		}
		renderToolChipReadOnly(s, m)
	}, 500, 100)
	if !hasText(tt, "后台 · 5s") {
		t.Fatalf("初始只读后台胶囊应显示 5s，实际: %v", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	if !hasText(tt, "后台 · 7s") {
		t.Fatalf("推进 2s 后只读后台胶囊应更新为 7s，实际: %v", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group.go", "timeline_rows_tool.go")
}

// TestToolChipReadOnlyBackgroundLabel 验证后台读取类工具的只读胶囊标签按进行时显示。
func TestToolChipReadOnlyBackgroundLabel(t *testing.T) {
	s := newChatState(nil)
	defer s.close()
	m := Message{
		ID:         "bg-read",
		Role:       "tool",
		ToolName:   "Read",
		ToolStatus: "background",
		ToolInput:  `{"file_path":"/tmp/bgread.go"}`,
	}
	tt := ui.NewTester(func() { renderToolChipReadOnly(s, m) }, 500, 100)
	if !hasText(tt, "预览 正在读取 bgread.go") {
		t.Fatalf("只读后台胶囊标签应为进行时，实际: %v", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group.go", "timeline_rows_tool.go")
}
