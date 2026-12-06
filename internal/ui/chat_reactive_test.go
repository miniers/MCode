package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestChatReactiveClean(t *testing.T) {
	testenv.TempHome(t)
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)
	stubTerminals(t)

	var renderCount int
	prev := chatHeaderActionsRenderHook
	chatHeaderActionsRenderHook = func() { renderCount++ }
	t.Cleanup(func() { chatHeaderActionsRenderHook = prev })

	fake := newGitFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{
		ID:        "t2",
		ProjectID: "p1",
		Title:     "第二个会话",
	})
	fake.SetMessages("t1", []Message{
		{ID: "m1", Role: "user", Text: "初始消息内容", TurnIndex: 1, IsFinal: true},
	})
	fake.SetMessages("t2", []Message{
		{ID: "m2", Role: "user", Text: "第二会话消息", TurnIndex: 1, IsFinal: true},
	})

	s := newChatState(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	setChatSettings(s, NewSettingsState(settingsTestDir(t), nil, s))

	s.mu.Lock()
	s.projects = []Project{{ID: "p1", Name: "mcode-test", Path: "/repo"}}
	s.threads = []Thread{
		{ID: "t1", ProjectID: "p1", Title: "初始对话标题"},
		{ID: "t2", ProjectID: "p1", Title: "第二个会话"},
	}
	s.threadsByProj = map[string][]Thread{"p1": append([]Thread(nil), s.threads...)}
	s.mu.Unlock()
	s.selectThreadState("t1", false, nil)

	tt := ui.NewTester(func() { renderChat(s) }, 1200, 800)
	waitFor(t, tt, func() bool {
		return hasText(tt, "初始对话标题") && hasText(tt, "初始消息内容") && renderCount > 0
	})
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("消息输入框"); err != nil {
		t.Fatalf("点击消息输入框失败: %v", err)
	}
	tt.Frame()

	countBefore := renderCount
	for _, ch := range []string{"h", "e", "l", "l", "o"} {
		tt.Type(ch)
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	tt.Frame()
	if renderCount != countBefore {
		t.Fatalf("打字期间头部操作区不应重建：before=%d after=%d", countBefore, renderCount)
	}

	s.openChatFind()
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	s.closeChatFind()
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	s.selectThread("t2")
	waitFor(t, tt, func() bool {
		return hasText(tt, "第二个会话") && hasText(tt, "第二会话消息")
	})
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	assertReactiveClean(t, tt, "/chat.go:", "chat_header.go", "chat_find.go", "chat_header_tools.go")
}
