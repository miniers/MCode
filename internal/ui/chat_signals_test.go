package mcodeui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func isolateComposerModelPickerState(t *testing.T) {
	t.Helper()
	// 隔离前序测试残留弹窗对全局菜单信号的订阅，避免在当前 Tester 中未追踪读取主题。
	prev := composerModelPickerState
	composerModelPickerState = &ModelPickerState{}
	t.Cleanup(func() { composerModelPickerState = prev })
}

func TestChatSignalsBackgroundWritesUpdateSignals(t *testing.T) {
	isolateComposerModelPickerState(t)
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{
		{ID: "m1", Role: "user", Text: "hello"},
	})
	s := newChatState(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { resetComposerModelPickerState("") })

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			sel := s.selectionSignal().Get()
			cat := s.catalogSignal().Get()
			tl := s.timelineSignal().Get()
			comp := s.composerInputSignal().Get()
			sb := s.sidebarLayoutSignal().Get()
			return fmt.Sprintf("sel=%s prov=%d msgs=%d draft=%s collapsed=%v",
				sel, len(cat.providers), tl.messageCount, comp.draft, sb.sidebarCollapsed)
		})
	}, 600, 200)
	tt.Frame()

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.applyProviderCatalog(1, []ProviderInfo{{ID: "codex", Name: "Codex", Available: true}}, nil)
		s.selectThreadState("t1", false, nil)
	}()
	<-done

	waitFor(t, tt, func() bool {
		sel := s.selectionSignal().Peek()
		cat := s.catalogSignal().Peek()
		tl := s.timelineSignal().Peek()
		return sel == "t1" && len(cat.providers) == 1 && tl.messageCount == 1 && tl.messagesRev > 0
	})

	wantText := "sel=t1 prov=1 msgs=1 draft= collapsed=false"
	if !hasText(tt, wantText) {
		t.Fatalf("信号驱动视图文本不符，期望包含 %q，实际 Texts=%v", wantText, tt.Texts())
	}
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("不应存在未追踪读：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("不应存在非法信号写入：%v", got)
	}
}

func TestChatSignalsOutOfOrderPostKeepsNewer(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return s.catalogSignal().Get().newThreadProvider
		})
	}, 400, 120)
	tt.Frame()

	// 先后生成两版序号与快照，再逆序投递（seq2 先入队，seq1 后入队）。
	s.mu.Lock()
	seq1 := s.catalogPub.nextLocked()
	snap1 := catalogSnapshot{rev: seq1, newThreadProvider: "older"}
	seq2 := s.catalogPub.nextLocked()
	snap2 := catalogSnapshot{rev: seq2, newThreadProvider: "newer"}
	s.mu.Unlock()

	s.catalogPub.post(s, seq2, snap2)
	s.catalogPub.post(s, seq1, snap1)
	tt.Frame()

	got := s.catalogSignal().Peek()
	if got.newThreadProvider != "newer" || got.rev != seq2 {
		t.Fatalf("逆序投递后应保留较新快照：got=%+v wantRev=%d", got, seq2)
	}
	if !hasText(tt, "newer") {
		t.Fatalf("视图应展示较新快照 newer，实际 Texts=%v", tt.Texts())
	}

	// 再验证先发旧号、后发新号时旧号也会被丢弃。
	s.mu.Lock()
	seq3 := s.catalogPub.nextLocked()
	snap3 := catalogSnapshot{rev: seq3, newThreadProvider: "stale"}
	seq4 := s.catalogPub.nextLocked()
	snap4 := catalogSnapshot{rev: seq4, newThreadProvider: "latest"}
	s.mu.Unlock()

	s.catalogPub.post(s, seq3, snap3)
	s.catalogPub.post(s, seq4, snap4)
	tt.Frame()

	got2 := s.catalogSignal().Peek()
	if got2.newThreadProvider != "latest" || got2.rev != seq4 {
		t.Fatalf("顺序投递过期快照后应保留最新快照：got=%+v wantRev=%d", got2, seq4)
	}
	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("Untracked=%v OwnedWrites=%v", tt.Untracked(), tt.OwnedWrites())
	}
}

func TestChatSignalsAllFiveGroupsRealWriters(t *testing.T) {
	isolateComposerModelPickerState(t)
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "会话1", UpdatedAt: time.Now()}},
		},
	)
	s := newChatState(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { resetComposerModelPickerState("") })

	s.mu.Lock()
	s.projects = []Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}}
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", Title: "会话1", UpdatedAt: time.Now()}}
	s.threadsByProj["p1"] = []Thread{{ID: "t1", ProjectID: "p1", Title: "会话1", UpdatedAt: time.Now()}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return fmt.Sprintf("%s|%d|%d|%s|%v",
				s.selectionSignal().Get(),
				len(s.catalogSignal().Get().providers),
				len(s.timelineSignal().Get().approvals),
				s.composerInputSignal().Get().draft,
				s.sidebarLayoutSignal().Get().sidebarCollapsed,
			)
		})
	}, 600, 200)
	tt.Frame()

	// 1. selection
	s.selectThreadState("t1", true, nil)
	waitFor(t, tt, func() bool { return s.selectionSignal().Peek() == "t1" })

	// 2. catalog（真实写入方法 + 快照隔离校验）
	s.applyProviderCatalog(1, []ProviderInfo{{ID: "claude", Name: "Claude", Available: true}}, nil)
	s.setThreadPinned("t1", true)
	waitFor(t, tt, func() bool {
		cat := s.catalogSignal().Peek()
		return len(cat.providers) == 1 && len(cat.threads) == 1 && cat.threads[0].Pinned
	})
	catSnap := s.catalogSignal().Peek()
	catSnap.threads[0].Title = "mutated-outside"
	s.mu.Lock()
	origTitle := s.threads[0].Title
	s.mu.Unlock()
	if origTitle == "mutated-outside" {
		t.Fatalf("catalogSnapshot 切片应与 chatState.threads 隔离")
	}

	// 3. timeline（审批更新 + 工具输出弹窗）
	s.onWatchApprovals("t1", []Approval{{RequestID: "req-1", ThreadID: "t1", Kind: ApprovalKindCommand, Title: "ls"}})
	waitFor(t, tt, func() bool {
		tl := s.timelineSignal().Peek()
		return len(tl.approvals) == 1 && tl.approvals[0].RequestID == "req-1"
	})
	s.openToolOutputDialog(Message{ID: "m1", ToolName: "bash"}, "full output")
	waitFor(t, tt, func() bool {
		return s.timelineSignal().Peek().toolOutputDialog != nil
	})
	s.closeToolOutputDialog()
	waitFor(t, tt, func() bool {
		return s.timelineSignal().Peek().toolOutputDialog == nil
	})

	// 4. composerInput（快捷回复草稿 + 长文本片段 + 引用胶囊）
	s.applyQuickReply("测试草稿")
	longText := strings.Repeat("line\n", pastedTextMinLines)
	if !s.pasteLongText(longText) {
		t.Fatal("pasteLongText 应接收达到行数阈值的长文本")
	}
	waitFor(t, tt, func() bool {
		comp := s.composerInputSignal().Peek()
		return comp.draft == "测试草稿" && len(comp.snippets) == 1
	})

	// 5. sidebarLayout（折叠侧栏 + 重命名弹窗开合）
	s.toggleSidebar()
	s.openRenameModal("t1", "会话1")
	waitFor(t, tt, func() bool {
		sb := s.sidebarLayoutSignal().Peek()
		return sb.sidebarCollapsed && sb.renameModalOpen
	})
	s.closeRenameModal()
	waitFor(t, tt, func() bool {
		return !s.sidebarLayoutSignal().Peek().renameModalOpen
	})

	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("Untracked=%v OwnedWrites=%v", tt.Untracked(), tt.OwnedWrites())
	}
}

func TestChatSignalsSelectionChangeUpdatesSignalAndInspector(t *testing.T) {
	isolateComposerModelPickerState(t)

	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "会话1", UpdatedAt: time.Now()},
				{ID: "t2", ProjectID: "p1", Title: "会话2", UpdatedAt: time.Now().Add(-time.Minute)},
			},
		},
	)
	s := newChatState(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { resetComposerModelPickerState("") })

	s.mu.Lock()
	s.projects = []Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}}
	s.threads = []Thread{
		{ID: "t1", ProjectID: "p1", Title: "会话1", UpdatedAt: time.Now()},
		{ID: "t2", ProjectID: "p1", Title: "会话2", UpdatedAt: time.Now().Add(-time.Minute)},
	}
	s.threadsByProj["p1"] = append([]Thread(nil), s.threads...)
	s.mu.Unlock()

	tabsSig, _ := s.inspectorTabsSignal(readInspectorTabsSnapshot(s, nil))

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return s.selectionSignal().Get() + ":" + tabsSig.Get().active
		})
	}, 400, 120)
	tt.Frame()

	// 先打开模型选择器浮层，验证后台切换会话会经 postFileManagerUI 在主线程将其复位且不持锁写信号。
	composerModelPickerState.setMenuOpen(true)
	if !composerModelPickerState.menuOpenSig.Peek() {
		t.Fatal("前置条件：模型选择器菜单应处于打开状态")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.selectThreadState("t1", true, nil)
	}()
	<-done

	waitFor(t, tt, func() bool {
		return s.selectionSignal().Peek() == "t1" && !composerModelPickerState.menuOpenSig.Peek()
	})

	// 切换至 t2，再归档 t2 清空选中状态。
	s.selectThreadState("t2", true, nil)
	waitFor(t, tt, func() bool { return s.selectionSignal().Peek() == "t2" })

	s.archiveThread("t2")
	waitFor(t, tt, func() bool { return s.selectionSignal().Peek() == "" })

	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("Untracked=%v OwnedWrites=%v", tt.Untracked(), tt.OwnedWrites())
	}
}
