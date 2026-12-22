package mcodeui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

type fakeTerminalClient struct {
	*FakeClient

	termMu       sync.Mutex
	termSessions map[string][]TerminalSession
	termCalls    map[string]int
	termPreviews map[string][]TerminalTurn
	resumeCalls  []resumeTerminalCall
	resumeErr    error
	resumeActive map[string]bool
}

type resumeTerminalCall struct {
	ProjectID string
	Session   TerminalSession
}

func newFakeTerminalClient() *fakeTerminalClient {
	return &fakeTerminalClient{
		FakeClient:   NewFakeClient(),
		termSessions: make(map[string][]TerminalSession),
		termCalls:    make(map[string]int),
		termPreviews: make(map[string][]TerminalTurn),
		resumeActive: make(map[string]bool),
	}
}

func terminalPreviewKey(projectID, agent, sessionID string) string {
	return projectID + "\x00" + agent + "\x00" + sessionID
}

func (f *fakeTerminalClient) SetTerminalSessionPreview(projectID, agent, sessionID string, turns []TerminalTurn) {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	cloned := make([]TerminalTurn, len(turns))
	copy(cloned, turns)
	f.termPreviews[terminalPreviewKey(projectID, agent, sessionID)] = cloned
}

func (f *fakeTerminalClient) TerminalSessionPreview(_ context.Context, projectID, agent, sessionID string) ([]TerminalTurn, error) {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	turns := f.termPreviews[terminalPreviewKey(projectID, agent, sessionID)]
	out := make([]TerminalTurn, len(turns))
	copy(out, turns)
	return out, nil
}

func (f *fakeTerminalClient) SetTerminalSessions(projectID string, list []TerminalSession) {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	cloned := make([]TerminalSession, len(list))
	copy(cloned, list)
	f.termSessions[projectID] = cloned
}

func (f *fakeTerminalClient) TerminalSessionsCalls(projectID string) int {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	return f.termCalls[projectID]
}

func (f *fakeTerminalClient) ResumeCalls() []resumeTerminalCall {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	out := make([]resumeTerminalCall, len(f.resumeCalls))
	copy(out, f.resumeCalls)
	return out
}

func (f *fakeTerminalClient) TerminalSessions(_ context.Context, projectID string) ([]TerminalSession, error) {
	f.termMu.Lock()
	defer f.termMu.Unlock()
	f.termCalls[projectID]++
	list := f.termSessions[projectID]
	out := make([]TerminalSession, len(list))
	copy(out, list)
	return out, nil
}

func (f *fakeTerminalClient) ResumeTerminalSession(_ context.Context, projectID string, s TerminalSession) (string, error) {
	f.termMu.Lock()
	f.resumeCalls = append(f.resumeCalls, resumeTerminalCall{ProjectID: projectID, Session: s})
	err := f.resumeErr
	f.termMu.Unlock()
	if err != nil {
		return "", err
	}

	f.mu.Lock()
	f.nextThreadSeq++
	newID := "t-term-" + s.ID
	th := Thread{
		ID:        newID,
		ProjectID: projectID,
		Title:     s.Title,
		Provider:  s.Agent,
		SessionID: s.ID,
		UpdatedAt: time.Now(),
	}
	f.threads[projectID] = append(f.threads[projectID], th)
	f.mu.Unlock()

	f.termMu.Lock()
	list := f.termSessions[projectID]
	filtered := make([]TerminalSession, 0, len(list))
	for _, item := range list {
		if item.ID != s.ID {
			filtered = append(filtered, item)
		}
	}
	f.termSessions[projectID] = filtered
	f.termMu.Unlock()

	return newID, nil
}

func settleTerminalSessionsAnimations(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for i := 0; i < 40; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if !tt.FrameRequested() {
			return
		}
	}
	if tt.FrameRequested() {
		t.Fatalf("推进动画时钟后仍有待处理帧")
	}
}

func TestTerminalSessions_NotShownOnBlankPage(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	fake := newFakeTerminalClient()
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitChatReady(t, tt)
	s.mu.Lock()
	s.terminalSessions = map[string][]TerminalSession{"p1": {{ID: "blank", Title: "空白页隐藏会话"}}}
	s.mu.Unlock()
	s.publishTerminalSessions()
	tt.Frame()
	if hasText(tt, "终端里的会话") || hasText(tt, "空白页隐藏会话") {
		t.Fatalf("空白页显示终端会话: %v", tt.Texts())
	}
}

func TestTerminalSessions_ProjectMenuOpensModal(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	fake := newFakeTerminalClient()
	fake.SetTerminalSessions("p1", []TerminalSession{{Agent: "codex", ID: "menu", Title: "菜单终端会话"}})
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitChatReady(t, tt)
	if err := tt.RightClick("mcode-test"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("接续终端会话…"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "接续终端会话") && hasText(tt, "菜单终端会话") })
	if err := tt.Click("菜单终端会话"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return len(fake.ResumeCalls()) == 1 })
	if calls := fake.ResumeCalls(); calls[0].ProjectID != "p1" || calls[0].Session.ID != "menu" {
		t.Fatalf("接续参数错误: %+v", calls)
	}
}

func TestTerminalSessions_EmptyModal(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	fake := newFakeTerminalClient()
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitChatReady(t, tt)
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool { return hasText(tt, "接续终端会话") && hasText(tt, "暂无终端会话") })
}

func TestTerminalSessions_PaletteResume(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	fake := newFakeTerminalClient()
	fake.SetTerminalSessions("p1", []TerminalSession{{Agent: "codex", ID: "palette", Title: "面板终端会话"}})
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitChatReady(t, tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("面板终端会话")
	// 输入框里已有同样的文字，须等候选项进入面板列表才能回车。
	waitFor(t, tt, func() bool {
		return slices.ContainsFunc(getPaletteState(s).cachedItems, func(it paletteItem) bool { return it.id == "terminal-session-palette" })
	})
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return len(fake.ResumeCalls()) == 1 })
	if calls := fake.ResumeCalls(); calls[0].ProjectID != "p1" || calls[0].Session.ID != "palette" {
		t.Fatalf("接续参数错误: %+v", calls)
	}
}

func TestTerminalSessions_ClickRowResumesBranchAndFadesOriginOnFirstSend(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	setAppReduceMotion(t, false)

	fake := newFakeTerminalClient()
	now := time.Now()
	fake.SetTerminalSessions("p1", []TerminalSession{
		{Agent: "claude", ID: "sess-active", Title: "排查 macOS 休眠唤醒锁超时", UpdatedAt: now.Add(-20 * time.Second), Active: true},
	})

	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})

	waitChatReady(t, tt)
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "排查 macOS 休眠唤醒锁超时")
	})
	settleTerminalSessionsAnimations(t, tt)

	if err := tt.Click("排查 macOS 休眠唤醒锁超时"); err != nil {
		t.Fatalf("点击终端会话行失败: %v", err)
	}

	waitFor(t, tt, func() bool {
		s.mu.Lock()
		sel := s.selectedThreadID
		s.mu.Unlock()
		return sel == "t-term-sess-active" && hasText(tt, "从终端会话分支「排查 macOS 休眠唤醒锁超时」")
	})

	calls := fake.ResumeCalls()
	if len(calls) != 1 || calls[0].ProjectID != "p1" || calls[0].Session.ID != "sess-active" {
		t.Fatalf("ResumeTerminalSession 调用参数异常: %+v", calls)
	}
	if !hasText(tt, "原终端进程仍在运行 · 已建独立副本继续 · Claude Code") {
		t.Fatalf("分支来源卡片缺少运行中副本提示: %v", tt.Texts())
	}
	if hasText(tt, "终端里的会话") {
		t.Fatalf("接续后的首屏不应再显示空白页终端会话入口: %v", tt.Texts())
	}

	heroBox, ok := tt.Find("消息输入框")
	if !ok {
		t.Fatalf("找不到消息输入框")
	}
	settleTerminalSessionsAnimations(t, tt)

	// 发送第一条消息：来源卡片淡出，输入框停靠到底部。
	s.sendDraft("t-term-sess-active", "继续分析锁超时")
	settleTerminalSessionsAnimations(t, tt)

	dockedBox, ok := tt.Find("消息输入框")
	if !ok {
		t.Fatalf("发送后找不到消息输入框")
	}
	if dockedBox.Y <= heroBox.Y {
		t.Fatalf("发送首条消息后输入框应下移到底部: heroY=%.1f dockedY=%.1f", heroBox.Y, dockedBox.Y)
	}
	if hasText(tt, "从终端会话分支「排查 macOS 休眠唤醒锁超时」") {
		t.Fatalf("发送首条消息并完成淡出后不应再显示来源卡片: %v", tt.Texts())
	}
}

func TestTerminalSessions_InactiveOriginAndRefreshOnReopen(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	setAppReduceMotion(t, false)

	fake := newFakeTerminalClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "测试会话1", UpdatedAt: now},
				{ID: "t2", ProjectID: "p1", Title: "已有消息会话", UpdatedAt: now.Add(-time.Minute)},
			},
		},
	)
	fake.SetMessages("t2", []Message{{ID: "m1", Role: "user", Text: "历史消息", TurnIndex: 1}})
	fake.SetTerminalSessions("p1", []TerminalSession{
		{Agent: "codex", ID: "sess-idle", Title: "补充边界单元测试", UpdatedAt: now.Add(-15 * time.Minute), Active: false},
	})

	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})

	waitChatReady(t, tt)
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "补充边界单元测试")
	})
	firstCount := fake.TerminalSessionsCalls("p1")

	// 关闭并重新打开弹窗，验证列表会刷新。
	s.closeTerminalSessionsModal()
	s.selectThread("t2")
	waitFor(t, tt, func() bool { return hasText(tt, "历史消息") })

	fake.SetTerminalSessions("p1", []TerminalSession{
		{Agent: "codex", ID: "sess-idle", Title: "补充边界单元测试", UpdatedAt: now.Add(-15 * time.Minute), Active: false},
		{Agent: "claude", ID: "sess-new", Title: "新扫描到的终端会话", UpdatedAt: now.Add(-5 * time.Minute), Active: false},
	})

	s.selectThread("t1")
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool {
		return fake.TerminalSessionsCalls("p1") > firstCount && hasText(tt, "新扫描到的终端会话")
	})
	settleTerminalSessionsAnimations(t, tt)

	if err := tt.Click("补充边界单元测试"); err != nil {
		t.Fatalf("点击非运行中终端会话失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "接续终端会话「补充边界单元测试」")
	})
	if !hasText(tt, "Codex") {
		t.Fatalf("来源卡片缺少 Agent 名称 Codex: %v", tt.Texts())
	}
	if hasText(tt, "原终端进程仍在运行") {
		t.Fatalf("非运行中会话不应显示分支运行中提示: %v", tt.Texts())
	}
	settleTerminalSessionsAnimations(t, tt)
}

func TestTerminalSessions_ProviderLockedWithSessionID(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(lastSelectionWriteWG.Wait)
	resetComposerModelPickerForTest(t)
	setAppReduceMotion(t, false)

	fake := newFakeTerminalClient()
	fake.SetProviders([]ProviderInfo{
		{
			ID:        "claude",
			Name:      "Claude",
			Available: true,
			Models: []ModelInfo{
				{ID: "claude-sonnet", Name: "Claude Sonnet", IsDefault: true},
				{ID: "claude-opus", Name: "Claude Opus"},
			},
		},
		{
			ID:        "codex",
			Name:      "Codex",
			Available: true,
			Models: []ModelInfo{
				{ID: "o3-mini", Name: "o3-mini"},
			},
		},
	})
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "测试会话1", Provider: "claude", SessionID: "sess-locked", UpdatedAt: time.Now()},
			},
		},
	)

	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})

	waitChatReady(t, tt)
	waitFor(t, tt, func() bool {
		return hasText(tt, "接续终端会话「测试会话1」")
	})

	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("点击模型胶囊失败: %v", err)
	}
	if err := tapTextErr(t, tt, "选择其他模型"); err != nil {
		t.Fatalf("打开模型列表失败: %v", err)
	}
	settleModelPickerPage(tt)

	if hasText(tt, "Codex") || hasText(tt, "o3-mini") {
		t.Fatalf("已接续会话不应允许切换到其他 Provider: %v", tt.Texts())
	}
	if !hasText(tt, "Claude Sonnet") {
		t.Fatalf("同 Provider 模型应仍可选择: %v", tt.Texts())
	}

	fake.mu.Lock()
	for _, call := range fake.SetAgentCalls {
		if strings.EqualFold(call.Provider, "codex") {
			fake.mu.Unlock()
			t.Fatalf("不应向 codex 发起 SetThreadAgent: %+v", call)
		}
	}
	fake.mu.Unlock()
}

func TestTerminalSessions_ResumeErrorShowsToast(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	setAppReduceMotion(t, false)

	fake := newFakeTerminalClient()
	fake.resumeErr = errors.New("session locked")
	fake.SetTerminalSessions("p1", []TerminalSession{
		{Agent: "claude", ID: "sess-err", Title: "失败用例会话", UpdatedAt: time.Now(), Active: false},
	})

	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})

	waitChatReady(t, tt)
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "失败用例会话")
	})

	if err := tt.Click("失败用例会话"); err != nil {
		t.Fatalf("点击终端会话行失败: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "接续终端会话失败: session locked")
	})
	s.mu.Lock()
	sel := s.selectedThreadID
	s.mu.Unlock()
	if sel != "t1" {
		t.Fatalf("接续失败后不应切换当前会话: got %q, want %q", sel, "t1")
	}
}

func TestTerminalOriginPreview(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	setAppReduceMotion(t, false)

	fake := newFakeTerminalClient()
	fake.SetTerminalSessions("p1", []TerminalSession{
		{Agent: "claude", ID: "sess-preview", Title: "带预览的终端会话", UpdatedAt: time.Now(), Active: false},
	})
	fake.SetTerminalSessionPreview("p1", "claude", "sess-preview", []TerminalTurn{
		{Role: "user", Text: "原会话里的用户提问内容"},
		{Role: "assistant", Text: "原会话里的助手回复内容"},
	})

	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 750)
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})

	waitChatReady(t, tt)
	s.openTerminalSessionsModal("p1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "带预览的终端会话")
	})
	settleTerminalSessionsAnimations(t, tt)

	if err := tt.Click("带预览的终端会话"); err != nil {
		t.Fatalf("点击终端会话行失败: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "接续终端会话「带预览的终端会话」") &&
			hasText(tt, "原会话里的用户提问内容") &&
			hasText(tt, "原会话里的助手回复内容")
	})
	settleTerminalSessionsAnimations(t, tt)
	if tt.FrameRequested() {
		t.Fatalf("动画结束后不应再请求下一帧")
	}
}
