package mcodeui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/testenv"
)

type autoCommitUndoCall struct {
	ThreadID string
	MsgID    string
}

type autoCommitFakeClient struct {
	*FakeClient
	mu           sync.Mutex
	undoCalls    []autoCommitUndoCall
	undoErr      error
	resolveCalls []string
	gitStateHits atomic.Int32
}

func (f *autoCommitFakeClient) GitState(ctx context.Context, threadID string) (GitState, error) {
	f.gitStateHits.Add(1)
	return f.FakeClient.GitState(ctx, threadID)
}

func (f *autoCommitFakeClient) UndoAutoCommit(_ context.Context, threadID, msgID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.undoCalls = append(f.undoCalls, autoCommitUndoCall{ThreadID: threadID, MsgID: msgID})
	return f.undoErr
}

func (f *autoCommitFakeClient) lastUndoCalls() []autoCommitUndoCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]autoCommitUndoCall, len(f.undoCalls))
	copy(out, f.undoCalls)
	return out
}

func TestTimelineAutoCommitNoticeAndUndo(t *testing.T) {
	testenv.TempHome(t)
	client := &autoCommitFakeClient{FakeClient: NewFakeClient()}
	s := newChatState(client)
	s.mu.Lock()
	s.selectedThreadID = "t-auto"
	s.threads = []Thread{{ID: "t-auto", ProjectID: "p1"}}
	s.mu.Unlock()
	t.Cleanup(s.close)

	const longText = "已自动提交 a1b2c3d · feat: 很长很长的单代理自动提交说明在窄屏下应该单行省略不撑破布局"
	msg := Message{ID: "msg-ac-1", Role: "system", Kind: autoCommitKind, Text: longText}

	tt := ui.NewTester(func() {
		ui.Column().Key("auto-commit-test-col").Style(style.Width(systemNoticeTestWidth)).Children(func() {
			renderSystemMessage(s, msg)
		})
	}, 800, 200)
	t.Cleanup(tt.Close)

	assertReactiveClean(t, tt, "timeline_rows_notice.go")

	pill, ok := tt.Find("sys-pill-msg-ac-1")
	if !ok {
		t.Fatalf("未找到自动提交药丸，texts=%v", tt.Texts())
	}
	if pill.X < -0.5 || pill.X+pill.W > systemNoticeTestWidth+0.5 {
		t.Fatalf("自动提交药丸 [%.1f, %.1f] 超出内容宽度 %d", pill.X, pill.X+pill.W, systemNoticeTestWidth)
	}
	txtRect, ok := tt.Find(longText)
	if !ok {
		t.Fatalf("未找到自动提交说明文本，texts=%v", tt.Texts())
	}
	if txtRect.H > pill.H+0.5 {
		t.Fatalf("说明文本高 %.1f 超过药丸高 %.1f，未保持单行", txtRect.H, pill.H)
	}
	undoText := locale.T("tlAutoCommitUndo")
	undoRect, ok := tt.Find(undoText)
	if !ok {
		t.Fatalf("未找到撤销按钮 %q，texts=%v", undoText, tt.Texts())
	}
	if undoRect.W <= 0 || undoRect.X < pill.X-0.5 || undoRect.X+undoRect.W > pill.X+pill.W+0.5 {
		t.Fatalf("撤销按钮 [%.1f, %.1f] 超出药丸 [%.1f, %.1f]", undoRect.X, undoRect.X+undoRect.W, pill.X, pill.X+pill.W)
	}

	if err := tt.Click(undoText); err != nil {
		t.Fatalf("点击撤销失败: %v", err)
	}

	wantToast := locale.T("tlAutoCommitUndoDone")
	waitFor(t, tt, func() bool {
		calls := client.lastUndoCalls()
		s.mu.Lock()
		toast := s.toastMessage
		s.mu.Unlock()
		return len(calls) == 1 && client.gitStateHits.Load() >= 1 && toast == wantToast
	})

	calls := client.lastUndoCalls()
	if calls[0].ThreadID != "t-auto" || calls[0].MsgID != "msg-ac-1" {
		t.Fatalf("UndoAutoCommit 参数不符: %+v", calls[0])
	}
	assertReactiveClean(t, tt, "timeline_rows_notice.go")
}

func (f *autoCommitFakeClient) ResolveAutoLandConflict(_ context.Context, threadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resolveCalls = append(f.resolveCalls, threadID)
	return errors.New("会话正在运行")
}

func TestTimelineAutoLandConflictResolve(t *testing.T) {
	testenv.TempHome(t)
	client := &autoCommitFakeClient{FakeClient: NewFakeClient()}
	s := newChatState(client)
	s.mu.Lock()
	s.selectedThreadID = "t-land"
	s.threads = []Thread{{ID: "t-land", ProjectID: "p1"}}
	s.mu.Unlock()
	t.Cleanup(s.close)

	msg := Message{ID: "msg-land", Role: "system", Kind: autoLandConflictKind, Text: "合回主分支存在冲突（a.txt）"}
	tt := ui.NewTester(func() {
		ui.Column().Key("auto-land-test-col").Style(style.Width(systemNoticeTestWidth)).Children(func() {
			renderSystemMessage(s, msg)
		})
	}, 800, 200)
	t.Cleanup(tt.Close)

	if err := tt.Click(locale.T("tlAutoLandResolve")); err != nil {
		t.Fatalf("点击解决冲突失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.toastMessage == "会话正在运行"
	})
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.resolveCalls) != 1 || client.resolveCalls[0] != "t-land" {
		t.Fatalf("ResolveAutoLandConflict 参数不符: %v", client.resolveCalls)
	}
	assertReactiveClean(t, tt, "timeline_rows_notice.go")
}

func TestTimelineAutoCommitUndoneHidesButton(t *testing.T) {
	testenv.TempHome(t)
	client := &autoCommitFakeClient{FakeClient: NewFakeClient()}
	s := newChatState(client)
	t.Cleanup(s.close)

	const undoneText = "已撤销自动提交 a1b2c3d · feat: example"
	msg := Message{ID: "msg-ac-undone", Role: "system", Kind: autoCommitUndoneKind, Text: undoneText}

	tt := ui.NewTester(func() {
		ui.Column().Key("auto-commit-undone-col").Style(style.Width(systemNoticeTestWidth)).Children(func() {
			renderSystemMessage(s, msg)
		})
	}, 800, 200)
	t.Cleanup(tt.Close)

	assertReactiveClean(t, tt, "timeline_rows_notice.go")
	if !hasText(tt, undoneText) {
		t.Fatalf("未渲染已撤销通知，texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, locale.T("tlAutoCommitUndo")); ok {
		t.Fatalf("已撤销消息不应再显示撤销按钮，texts=%v", tt.Texts())
	}
}

func TestApplyThreadUpdateAutoCommitRefreshesGit(t *testing.T) {
	testenv.TempHome(t)
	client := &autoCommitFakeClient{FakeClient: NewFakeClient()}
	s := newChatState(client)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", ProjectID: "p1"}}
	s.mu.Unlock()
	t.Cleanup(s.close)

	waitHits := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if client.gitStateHits.Load() >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("GitState 刷新次数 = %d, want >= %d", client.gitStateHits.Load(), want)
	}

	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1"},
		Messages: []Message{{ID: "m-ac", Role: "system", Kind: autoCommitKind, Text: "已自动提交 1234567 · feat: a"}},
	})
	waitHits(1)

	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1", WorktreeRequested: true},
	})
	waitHits(2)

	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1", WorktreeRequested: false},
	})
	waitHits(3)
}

func TestApplyThreadUpdateWorktreeToggleInvalidatesInspectorAndCache(t *testing.T) {
	testenv.TempHome(t)
	clearLocalFileExistCache()
	t.Cleanup(clearLocalFileExistCache)

	client := &autoCommitFakeClient{FakeClient: NewFakeClient()}
	client.SetThreadWorkDir("/tmp/main-repo")
	s := newChatState(client)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", WorktreeRequested: false}}
	s.mu.Unlock()
	t.Cleanup(s.close)

	inspectorValidateWorkspace(s)
	st := inspectorSession(s)
	oldFiles := st.Files

	localFileExistCache.mu.Lock()
	localFileExistCache.m["/tmp/wt-1/.mcode/design/a.html"] = localFileExistNo
	localFileExistCache.mu.Unlock()

	client.SetThreadWorkDir("/tmp/wt-1")
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1", WorktreeRequested: true},
	})

	if st.Files == oldFiles {
		t.Fatal("WorktreeRequested 变化后应触发 inspectorValidateWorkspace 重置文件缓存")
	}
	localFileExistCache.mu.Lock()
	_, staleKept := localFileExistCache.m["/tmp/wt-1/.mcode/design/a.html"]
	localFileExistCache.mu.Unlock()
	if staleKept {
		t.Fatal("WorktreeRequested 变化后应清空本地文件存在性缓存")
	}
}
