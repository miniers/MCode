package mcodeui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/backup"
)

func TestRelaunching(t *testing.T) {
	if Relaunching() {
		t.Fatal("重启状态初始应为 false")
	}
	t.Cleanup(func() { relaunching.Store(false) })
	relaunching.Store(true)
	if !Relaunching() {
		t.Fatal("重启状态应为 true")
	}
}

func waitBackupIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		backupUI.mu.Lock()
		working := backupUI.working
		backupUI.mu.Unlock()
		if !working {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("备份任务未结束")
}

func preserveBackupUI(t *testing.T) {
	t.Helper()
	backupUI.mu.Lock()
	working, operation, cancel := backupUI.working, backupUI.operation, backupUI.cancel
	message, messageErr, restoreMessage := backupUI.message, backupUI.messageErr, backupUI.restoreMessage
	confirm, relaunching := backupUI.confirm, backupUI.relaunching
	mode, source := backupUI.mode, backupUI.source
	backupUI.mu.Unlock()
	password, repeat, history := backupPasswordDraft.password, backupPasswordDraft.repeat, backupPasswordDraft.history
	t.Cleanup(func() {
		backupUI.mu.Lock()
		backupUI.working, backupUI.operation, backupUI.cancel = working, operation, cancel
		backupUI.message, backupUI.messageErr, backupUI.restoreMessage = message, messageErr, restoreMessage
		backupUI.confirm, backupUI.relaunching = confirm, relaunching
		backupUI.mode, backupUI.source = mode, source
		backupUI.mu.Unlock()
		backupPasswordDraft.password, backupPasswordDraft.repeat, backupPasswordDraft.history = password, repeat, history
	})
}

func TestBackupSectionAndPasswords(t *testing.T) {
	for _, section := range pageGeneral.Sections {
		if section.ID != "general.backup" {
			continue
		}
		if section.Title != "备份与恢复" || len(section.Rows) != 2 || section.Rows[0].ID != "row-general-backup" || section.Rows[0].Title != "备份" || section.Rows[1].ID != "row-general-restore" || section.Rows[1].Title != "恢复" {
			t.Fatalf("备份区块不正确: %+v", section)
		}
		if backupPasswordValid("backup", "abc", "def") || backupPasswordValid("backup", "", "") || !backupPasswordValid("backup", "abc", "abc") {
			t.Fatal("密码校验不正确")
		}
		return
	}
	t.Fatal("缺少备份区块")
}

func TestBackupPasswordValidation(t *testing.T) {
	for _, tc := range []struct {
		mode, password, repeat string
		want                   bool
	}{
		{"backup", "", "", false},
		{"backup", "secret", "different", false},
		{"backup", "secret", "secret", true},
		{"restore", "", "secret", false},
		{"restore", "secret", "", true},
		{"restore", "secret", "different", true},
	} {
		if got := backupPasswordValid(tc.mode, tc.password, tc.repeat); got != tc.want {
			t.Errorf("backupPasswordValid(%q, %q, %q) = %v", tc.mode, tc.password, tc.repeat, got)
		}
	}
}

func TestBackupHistoryAndPasswordClearing(t *testing.T) {
	preserveBackupUI(t)
	oldSave, oldCreate := backupSaveDialog, backupCreate
	t.Cleanup(func() { backupSaveDialog, backupCreate = oldSave, oldCreate })
	backupSaveDialog = func(string) (string, error) { return "/tmp/backup.mcodebackup", nil }
	st := NewSettingsState(t.TempDir(), nil, nil)
	for _, history := range []bool{true, false} {
		var received backup.CreateOptions
		calls := 0
		backupCreate = func(_ context.Context, opts backup.CreateOptions) error {
			calls++
			received = opts
			return nil
		}
		password := []byte("secret")
		startBackup(st, password, history)
		waitBackupIdle(t)
		if calls != 1 || received.IncludeHistory != history {
			t.Errorf("history=%v: calls=%d, IncludeHistory=%v", history, calls, received.IncludeHistory)
		}
		for _, b := range password {
			if b != 0 {
				t.Fatal("密码未清零")
			}
		}
	}
}

func TestBackupCreateAndCancel(t *testing.T) {
	preserveBackupUI(t)
	oldSave, oldCreate := backupSaveDialog, backupCreate
	t.Cleanup(func() { backupSaveDialog, backupCreate = oldSave, oldCreate })
	st := NewSettingsState(t.TempDir(), nil, nil)
	calls := 0
	var received backup.CreateOptions
	backupCreate = func(_ context.Context, opts backup.CreateOptions) error { calls++; received = opts; return nil }
	backupSaveDialog = func(string) (string, error) { return "", nil }
	password := []byte("secret")
	startBackup(st, password, true)
	waitBackupIdle(t)
	if calls != 0 {
		t.Fatal("取消后调用了备份")
	}
	for _, b := range password {
		if b != 0 {
			t.Fatal("密码未清零")
		}
	}
	backupSaveDialog = func(string) (string, error) { return "/tmp/backup.mcodebackup", nil }
	password = []byte("secret")
	startBackup(st, password, true)
	waitBackupIdle(t)
	if calls != 1 || !received.IncludeHistory {
		t.Fatal("历史选项未传入")
	}
	for _, b := range password {
		if b != 0 {
			t.Fatal("密码未清零")
		}
	}
}

func TestRestoreErrorsAndConfirmation(t *testing.T) {
	preserveBackupUI(t)
	for err, want := range map[error]string{
		backup.ErrWrongPassword:      "密码错误或备份文件已损坏",
		backup.ErrInvalidArchive:     "备份文件已损坏",
		backup.ErrUnsupportedVersion: "备份来自更新版本的 mcode",
	} {
		if got := backupError(err); got != want {
			t.Fatalf("错误文案 = %q", got)
		}
	}
	oldConfirm, oldDiscard, oldRelaunch := backupConfirm, backupDiscard, appRelaunch
	t.Cleanup(func() {
		backupConfirm, backupDiscard, appRelaunch = oldConfirm, oldDiscard, oldRelaunch
		backupUI.mu.Lock()
		backupUI.confirm, backupUI.relaunching = false, false
		backupUI.mu.Unlock()
	})
	st := NewSettingsState(t.TempDir(), nil, nil)
	discarded, relaunched := 0, 0
	backupDiscard = func(string) error { discarded++; return nil }
	appRelaunch = func() { relaunched++ }
	backupConfirm = func(string) error { return nil }
	backupUI.mu.Lock()
	backupUI.confirm, backupUI.relaunching = true, false
	backupUI.mu.Unlock()
	finishBackupRestore(st, false)
	if discarded != 1 || relaunched != 0 {
		t.Fatal("取消恢复行为错误")
	}
	backupConfirm = func(string) error { return errors.New("confirm failed") }
	backupUI.mu.Lock()
	backupUI.confirm = true
	backupUI.mu.Unlock()
	finishBackupRestore(st, true)
	if relaunched != 0 {
		t.Fatal("确认失败仍重启")
	}
	backupUI.mu.Lock()
	restoreMessage := backupUI.restoreMessage
	backupUI.mu.Unlock()
	if restoreMessage != "confirm failed" {
		t.Fatalf("恢复错误 = %q", restoreMessage)
	}
	backupConfirm = func(string) error { return nil }
	backupUI.mu.Lock()
	backupUI.confirm = true
	backupUI.mu.Unlock()
	finishBackupRestore(st, true)
	finishBackupRestore(st, true)
	if relaunched != 1 {
		t.Fatalf("重启次数 = %d", relaunched)
	}
}

func TestBackupResultDisplaysAccounts(t *testing.T) {
	detail := backupFailureDetails([]backup.SecretFailure{{Service: "service-x", Account: "account-y", Reason: "failed"}})
	if len(detail) != 1 || detail[0] != "service-x · account-y · failed" {
		t.Fatalf("密钥账户明细错误: %v", detail)
	}
}

func TestBackupStartupResult(t *testing.T) {
	oldTakeResult := backupTakeResult
	backupResultUI.mu.Lock()
	oldFailures, oldErrorText := backupResultUI.failures, backupResultUI.errorText
	backupResultUI.mu.Unlock()
	t.Cleanup(func() {
		backupTakeResult = oldTakeResult
		backupResultOnce = sync.Once{}
		backupResultUI.mu.Lock()
		backupResultUI.failures, backupResultUI.errorText = oldFailures, oldErrorText
		backupResultUI.mu.Unlock()
	})

	for _, tc := range []struct {
		name      string
		failures  []backup.SecretFailure
		errorText string
	}{
		{"failures", []backup.SecretFailure{{Service: "service-a", Account: "account-a", Reason: "failed"}, {Service: "service-b", Account: "account-b", Reason: "failed"}}, ""},
		{"error", nil, "x"},
		{"empty", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backupResultOnce = sync.Once{}
			backupResultUI.mu.Lock()
			backupResultUI.failures, backupResultUI.errorText = nil, ""
			backupResultUI.mu.Unlock()
			release := make(chan struct{})
			taken := make(chan struct{})
			backupTakeResult = func(string) (backup.Result, error) {
				<-release
				close(taken)
				return backup.Result{SecretFailures: tc.failures, Error: tc.errorText}, nil
			}
			s := newChatState(nil)
			tester := ui.NewTester(func() { renderBackupStartupResult(s) }, 400, 200)
			hasText(tester, "unused")
			close(release)
			deadline := time.Now().Add(2 * time.Second)
			for {
				backupResultUI.mu.Lock()
				failures := append([]backup.SecretFailure(nil), backupResultUI.failures...)
				errorText := backupResultUI.errorText
				backupResultUI.mu.Unlock()
				select {
				case <-taken:
					if len(failures) == len(tc.failures) && errorText == tc.errorText {
						details := backupFailureDetails(failures)
						for i, failure := range tc.failures {
							if failures[i] != failure || !strings.Contains(details[i], failure.Service) || !strings.Contains(details[i], failure.Account) || strings.Contains(strings.ToLower(details[i]), "value") {
								t.Fatalf("密钥明细错误: %v", details)
							}
						}
						return
					}
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("恢复结果未就绪")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestProjectPathStatusKeepsProject(t *testing.T) {
	old := projectPathMissing
	t.Cleanup(func() { projectPathMissing = old })
	missing := true
	projectPathMissing = func(string) bool { return missing }
	s := newChatState(nil)
	s.projects = []Project{{ID: "p", Path: "/example"}}
	wait := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			s.mu.Lock()
			value, ok := s.projectPathsMissing["p"]
			count := len(s.projects)
			s.mu.Unlock()
			if ok && value == want && count == 1 {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("项目路径状态未更新")
	}
	refreshProjectPathStatus(s)
	wait(true)
	s.windowActive.Store(false)
	refreshProjectPathStatus(s)
	missing = false
	s.windowActive.Store(true)
	refreshProjectPathStatus(s)
	wait(false)
}

func TestRestoreOpenCanceled(t *testing.T) {
	preserveBackupUI(t)
	oldOpen, oldStage := backupOpenDialog, backupStage
	t.Cleanup(func() { backupOpenDialog, backupStage = oldOpen, oldStage })
	calls := 0
	backupOpenDialog = func() ([]string, error) { return nil, nil }
	backupStage = func(context.Context, backup.StageOptions) (backup.Result, error) {
		calls++
		return backup.Result{}, nil
	}
	st := NewSettingsState(t.TempDir(), nil, nil)
	chooseBackupRestore(st)
	waitBackupIdle(t)
	if calls != 0 {
		t.Fatal("取消后验证了备份")
	}
}

func TestUIReview14_BackupRestoreConfirmAndPasswordDialog(t *testing.T) {
	preserveBackupUI(t)
	oldConfirm, oldDiscard := backupConfirm, backupDiscard
	oldSave, oldCreate := backupSaveDialog, backupCreate
	t.Cleanup(func() {
		backupConfirm, backupDiscard = oldConfirm, oldDiscard
		backupSaveDialog, backupCreate = oldSave, oldCreate
	})
	backupConfirm = func(string) error { return nil }
	backupDiscard = func(string) error { return nil }

	st := NewSettingsState(t.TempDir(), nil, nil)
	backupUI.mu.Lock()
	backupUI.confirm = true
	backupUI.mu.Unlock()

	ttRestore := ui.NewTester(func() { renderRestoreControl(st) }, 800, 600)
	ttRestore.Frame()
	if !hasText(ttRestore, "当前数据会被备份内容覆盖。") {
		t.Fatalf("恢复确认框缺少说明 Body: %v", ttRestore.Texts())
	}
	if !ttRestore.Focused("取消") || ttRestore.Focused("恢复并重启") {
		t.Fatalf("恢复确认框默认焦点应在取消按钮上，取消焦点=%v 确认焦点=%v", ttRestore.Focused("取消"), ttRestore.Focused("恢复并重启"))
	}

	backupUI.mu.Lock()
	backupUI.confirm = false
	backupUI.mode = "backup"
	backupUI.mu.Unlock()
	backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""

	saveCalls := 0
	backupSaveDialog = func(string) (string, error) {
		saveCalls++
		return "", nil
	}
	backupCreate = func(context.Context, backup.CreateOptions) error { return nil }

	ttBackup := ui.NewTester(func() { renderBackupControl(st) }, 800, 600)
	ttBackup.Frame()
	if hasText(ttBackup, "两次密码不一致") {
		t.Fatal("初始空密码时不应显示不一致提示")
	}

	ttBackup.Type("secret")
	ttBackup.Frame()
	if hasText(ttBackup, "两次密码不一致") {
		t.Fatal("确认密码为空时不应显示不一致提示")
	}
	ttBackup.Key(0, ui.KeyEnter)
	ttBackup.Frame()
	if saveCalls != 0 || backupUI.mode != "backup" {
		t.Fatalf("确认密码为空时按 Enter 不应提交: saveCalls=%d mode=%q", saveCalls, backupUI.mode)
	}

	if err := ttBackup.Click("确认密码"); err != nil {
		t.Fatal(err)
	}
	ttBackup.Type("other")
	ttBackup.Frame()
	if !hasText(ttBackup, "两次密码不一致") {
		t.Fatalf("密码不一致时应显示提示: %v", ttBackup.Texts())
	}
	ttBackup.Key(0, ui.KeyEnter)
	ttBackup.Frame()
	if saveCalls != 0 || backupUI.mode != "backup" {
		t.Fatalf("密码不一致时按 Enter 不应提交: saveCalls=%d mode=%q", saveCalls, backupUI.mode)
	}

	ttBackup.Command("selectAll")
	ttBackup.Type("secret")
	ttBackup.Frame()
	if hasText(ttBackup, "两次密码不一致") {
		t.Fatal("密码一致后不应显示不一致提示")
	}
	ttBackup.Key(0, ui.KeyEnter)
	waitBackupIdle(t)
	ttBackup.Frame()
	if saveCalls != 1 || backupUI.mode != "" {
		t.Fatalf("密码一致按 Enter 应提交并关闭弹窗: saveCalls=%d mode=%q", saveCalls, backupUI.mode)
	}

	backupUI.mu.Lock()
	backupUI.mode = "backup"
	backupUI.mu.Unlock()
	backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
	st.publish(settingsDomainPage)
	ttBackup.Frame()
	ttBackup.Key(0, ui.KeyEscape)
	ttBackup.Frame()
	if backupUI.mode != "" {
		t.Fatalf("按 Esc 应关闭备份密码弹窗: mode=%q", backupUI.mode)
	}
}

func TestUIReview14_BackupFailureColorAndLoading(t *testing.T) {
	preserveBackupUI(t)
	st := NewSettingsState(t.TempDir(), nil, nil)

	var gotErrColor, gotOkColor, wantDanger, wantSecondary style.Color
	tt := ui.NewTester(func() {
		ui.Effect(func() {
			gotErrColor = backupResultColor(true)
			gotOkColor = backupResultColor(false)
			wantDanger = ThemeDanger()
			wantSecondary = ThemeSecondaryText()
		})
		renderBackupControl(st)
	}, 800, 200)
	tt.Frame()
	if gotErrColor != wantDanger {
		t.Fatalf("备份失败颜色 = %+v，期望危险色 %+v", gotErrColor, wantDanger)
	}
	if gotOkColor != wantSecondary {
		t.Fatalf("备份成功颜色 = %+v，期望次要色 %+v", gotOkColor, wantSecondary)
	}

	backupUI.mu.Lock()
	backupUI.message = "磁盘空间不足"
	backupUI.messageErr = true
	backupUI.working = true
	backupUI.operation = "backup"
	backupUI.mu.Unlock()
	st.publish(settingsDomainPage)
	tt.Frame()
	if !hasText(tt, "磁盘空间不足") {
		t.Fatal("应显示备份失败文本")
	}
	info, ok := tt.AccessNamed("备份中…")
	if !ok || !info.Disabled {
		t.Fatalf("备份进行中按钮应禁用并显示备份中…: %+v ok=%v", info, ok)
	}
}
