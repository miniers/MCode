package mcodeui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type updateConfirmClient struct {
	*FakeClient
	version      string
	latest       AppUpdateStatus
	installCalls atomic.Int32
}

func (c *updateConfirmClient) LatestUpdate() AppUpdateStatus {
	return c.latest
}

func (c *updateConfirmClient) CheckForUpdate(context.Context) (AppUpdateStatus, error) {
	return c.latest, nil
}

func (c *updateConfirmClient) AppVersion() string {
	return c.version
}

func (c *updateConfirmClient) InstallUpdate(_ context.Context, progress func(float64)) error {
	c.installCalls.Add(1)
	if progress != nil {
		progress(1)
	}
	return nil
}

func newUpdateConfirmFixture(t *testing.T) (*updateConfirmClient, *chatState, *SettingsState) {
	t.Helper()
	resetAboutPageStateForTest()
	t.Cleanup(resetAboutPageStateForTest)

	fc := &updateConfirmClient{
		FakeClient: NewFakeClient(),
		version:    "1.0.0",
		latest: AppUpdateStatus{
			Current:     "1.0.0",
			Latest:      "2.0.0",
			URL:         "https://example.com/release",
			Available:   true,
			Installable: true,
		},
	}
	chat := newChatState(fc)
	t.Cleanup(func() {
		dropTestSwarmPanelState(chat)
		sidebarFooterMu.Lock()
		delete(sidebarFooterStates, chat)
		sidebarFooterMu.Unlock()
		chat.close()
	})
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	st.cfgMu.Lock()
	st.cfg.LastSeenVersion = fc.version
	st.cfgMu.Unlock()
	setChatSettings(chat, st)
	return fc, chat, st
}

func waitUpdateInstallDone(t *testing.T, tt *ui.Tester, fc *updateConfirmClient, want int32) {
	t.Helper()
	waitFor(t, tt, func() bool {
		if fc.installCalls.Load() != want {
			return false
		}
		globalAboutState.mu.Lock()
		installing := globalAboutState.installing
		globalAboutState.mu.Unlock()
		return !installing
	})
}

func assertDialogAnimationSettled(t *testing.T, tt *ui.Tester, msg string) {
	t.Helper()
	tt.Advance(time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("%s: 动画结束后仍请求下一帧", msg)
	}
}

func TestAppUpdateInstallConfirmsWhenBusy(t *testing.T) {
	t.Run("idle state calls installer directly without dialog", func(t *testing.T) {
		setAppReduceMotion(t, false)
		fc, _, st := newUpdateConfirmFixture(t)
		tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
		waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })

		if err := tt.Click("更新并重启"); err != nil {
			t.Fatalf("点击更新并重启失败: %v", err)
		}
		waitUpdateInstallDone(t, tt, fc, 1)
		if hasText(tt, "重启以完成更新？") {
			t.Fatal("空闲状态下不应弹出确认框")
		}
		assertDialogAnimationSettled(t, tt, "空闲安装后")
	})

	t.Run("one running session shows dialog with count text and does not call installer", func(t *testing.T) {
		setAppReduceMotion(t, false)
		fc, chat, st := newUpdateConfirmFixture(t)
		chat.mu.Lock()
		chat.threads = []Thread{{ID: "t1", IsRunning: true}}
		chat.mu.Unlock()

		tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
		waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })

		if err := tt.Click("更新并重启"); err != nil {
			t.Fatalf("点击更新并重启失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "重启以完成更新？") })
		if !hasText(tt, "1 个会话正在运行。重启会中断正在进行的回合。") {
			t.Fatalf("确认框正文缺少预期计数文案，实际Texts=%q", tt.Texts())
		}
		if got := fc.installCalls.Load(); got != 0 {
			t.Fatalf("弹出确认框时不应调用安装器，实际调用 %d 次", got)
		}
		assertDialogAnimationSettled(t, tt, "弹窗打开后")
	})

	t.Run("clicking update anyway calls installer", func(t *testing.T) {
		setAppReduceMotion(t, false)
		fc, chat, st := newUpdateConfirmFixture(t)
		chat.mu.Lock()
		chat.threads = []Thread{{ID: "t1", IsRunning: true}}
		chat.mu.Unlock()

		tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
		waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })
		if err := tt.Click("更新并重启"); err != nil {
			t.Fatalf("点击更新并重启失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "仍然更新") })
		assertDialogAnimationSettled(t, tt, "确认前弹窗动画")

		if err := tt.Click("仍然更新"); err != nil {
			t.Fatalf("点击仍然更新失败: %v", err)
		}
		waitUpdateInstallDone(t, tt, fc, 1)
		tt.Frame()
		if hasText(tt, "重启以完成更新？") {
			t.Fatal("点击仍然更新后确认框应关闭")
		}
		assertDialogAnimationSettled(t, tt, "点击仍然更新后")
	})

	t.Run("clicking cancel closes dialog without calling installer", func(t *testing.T) {
		setAppReduceMotion(t, false)
		fc, chat, st := newUpdateConfirmFixture(t)
		chat.mu.Lock()
		chat.threads = []Thread{{ID: "t1", IsRunning: true}}
		chat.mu.Unlock()

		tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
		waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })
		if err := tt.Click("更新并重启"); err != nil {
			t.Fatalf("点击更新并重启失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "取消") })
		assertDialogAnimationSettled(t, tt, "取消前弹窗动画")

		if err := tt.Click("取消"); err != nil {
			t.Fatalf("点击取消失败: %v", err)
		}
		waitFor(t, tt, func() bool { return !hasText(tt, "重启以完成更新？") })
		if got := fc.installCalls.Load(); got != 0 {
			t.Fatalf("点击取消后不应调用安装器，实际调用 %d 次", got)
		}
		assertDialogAnimationSettled(t, tt, "点击取消后")
	})

	t.Run("popover install confirms when busy and installs on confirm", func(t *testing.T) {
		setAppReduceMotion(t, false)
		fc, chat, _ := newUpdateConfirmFixture(t)
		chat.mu.Lock()
		chat.threads = []Thread{
			{ID: "t1", IsRunning: true},
			{ID: "b1", IsHelper: true, ParentThreadID: "t1", IsRunning: true},
		}
		chat.approvals = []Approval{{ThreadID: "t1", RequestID: "req-1", Kind: ApprovalKindCommand}}
		chat.selectedThreadID = "t1"
		chat.mu.Unlock()

		tt := ui.NewTester(func() {
			ui.Column().Key("update-popover-test-root").Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
				ui.Spacer()
				renderSidebarBottomBar(chat)
			})
			renderSidebarModals(chat)
		}, 900, 700)
		waitFor(t, tt, func() bool {
			_, ok := tt.Find("有新版本 2.0.0")
			return ok
		})
		if err := tt.Click("有新版本 2.0.0"); err != nil {
			t.Fatalf("点击更新胶囊失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })
		if err := tt.Click("更新并重启"); err != nil {
			t.Fatalf("点击浮层更新并重启失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "重启以完成更新？") })
		wantBody := "1 个会话正在运行，1 个审批待处理，1 个 bee 正在工作。重启会中断正在进行的回合。"
		if !hasText(tt, wantBody) {
			t.Fatalf("浮层确认框正文不匹配，期望 %q，实际 Texts=%q", wantBody, tt.Texts())
		}
		if got := fc.installCalls.Load(); got != 0 {
			t.Fatalf("确认前不应调用安装器，实际调用 %d 次", got)
		}
		assertDialogAnimationSettled(t, tt, "浮层确认框打开后")

		if err := tt.Click("仍然更新"); err != nil {
			t.Fatalf("点击仍然更新失败: %v", err)
		}
		waitUpdateInstallDone(t, tt, fc, 1)
		assertDialogAnimationSettled(t, tt, "浮层点击仍然更新后")
	})

	t.Run("counts deduplicate approvals and include swarm bees", func(t *testing.T) {
		fc := NewFakeClient()
		chat := newChatState(fc)
		t.Cleanup(func() {
			dropTestSwarmPanelState(chat)
			chat.close()
		})

		chat.mu.Lock()
		chat.selectedThreadID = "lead-1"
		chat.approvals = []Approval{
			{ThreadID: "lead-1", RequestID: "r1", Kind: ApprovalKindCommand},
		}
		chat.threads = []Thread{
			{ID: "lead-1", IsRunning: true, HasPendingRequest: true},
			{ID: "t2", IsRunning: true},
			{ID: "bee-1", IsHelper: true, ParentThreadID: "lead-1", IsRunning: true},
			{ID: "bee-2", IsHelper: true, ParentThreadID: "lead-1", IsRunning: true},
			{ID: "bee-done", IsHelper: true, ParentThreadID: "lead-1", IsRunning: true, LastStatus: "completed"},
		}
		chat.mu.Unlock()

		hp := getSwarmPanelState(chat)
		swarmPanelMu.Lock()
		hp.setStateLocked(SwarmState{
			LeadThreadID: "lead-1",
			Bees: []SwarmBee{
				{ThreadID: "bee-1", Status: "running"},
				{ThreadID: "bee-2", Status: "running"},
				{ThreadID: "bee-done", Status: "completed"},
				{ThreadID: "bee-3", Status: "running"},
			},
		})
		swarmPanelMu.Unlock()

		counts := countRunningWorkForUpdate(chat)
		if counts.sessions != 2 || counts.approvals != 1 || counts.bees != 3 {
			t.Fatalf("计数错误: got=%+v, want={sessions:2 approvals:1 bees:3}", counts)
		}
		wantZh := "2 个会话正在运行，1 个审批待处理，3 个 bee 正在工作。重启会中断正在进行的回合。"
		if got := appUpdateConfirmBody(counts); got != wantZh {
			t.Fatalf("中文正文不匹配: got=%q want=%q", got, wantZh)
		}
		locale.SetLocaleFunc(func() string { return "en" })
		t.Cleanup(func() { locale.SetLocaleFunc(func() string { return "" }) })
		wantEn := "2 chats are running, 1 approval is pending, 3 bees are working. Relaunching will interrupt active turns."
		if got := appUpdateConfirmBody(counts); got != wantEn {
			t.Fatalf("英文正文不匹配: got=%q want=%q", got, wantEn)
		}
	})
}
