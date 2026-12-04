package mcodeui

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/backup"
	"mcode/internal/locale"
)

var (
	backupCreate     = backup.Create
	backupStage      = backup.Stage
	backupConfirm    = backup.ConfirmPending
	backupDiscard    = backup.DiscardPending
	backupTakeResult = backup.TakeResult
	backupSaveDialog = func(path string) (string, error) {
		return mygo.Dialog.Save(mygo.SaveDialogOptions{Title: locale.T("setExtBackupBtn"), DefaultPath: path, ButtonLabel: locale.T("setExtBackupBtn"), Filters: []mygo.FileFilter{{Name: locale.T("setExtBackupFilterName"), Extensions: []string{"mcodebackup"}}}, CreateDirectories: true})
	}
	backupOpenDialog = func() ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{Title: locale.T("setExtRestoreBtn"), Filters: []mygo.FileFilter{{Name: locale.T("setExtBackupFilterName"), Extensions: []string{"mcodebackup"}}}})
	}
	appRelaunch = func() {
		relaunching.Store(true)
		mygo.App.Relaunch()
	}
)

var relaunching atomic.Bool

// Relaunching 表示用户发起的重启不应被「最小化到托盘」拦截。
func Relaunching() bool { return relaunching.Load() }

var backupResultOnce sync.Once
var backupResultUI struct {
	mu        sync.Mutex
	failures  []backup.SecretFailure
	errorText string
}

func renderBackupStartupResult(s *chatState) {
	backupResultOnce.Do(func() {
		dir := resolveDataDirFallback()
		if st := getChatSettings(s); st != nil && archiveSettingsDataDir(st) != "" {
			dir = archiveSettingsDataDir(st)
		}
		go func() {
			result, err := backupTakeResult(dir)
			if err != nil || (result.Error == "" && len(result.SecretFailures) == 0) {
				return
			}
			backupResultUI.mu.Lock()
			backupResultUI.failures = result.SecretFailures
			backupResultUI.errorText = result.Error
			backupResultUI.mu.Unlock()
			s.invalidate()
		}()
	})
	backupResultUI.mu.Lock()
	failures := append([]backup.SecretFailure(nil), backupResultUI.failures...)
	errorText := backupResultUI.errorText
	backupResultUI.mu.Unlock()
	if errorText == "" && len(failures) == 0 {
		return
	}
	title, detail := locale.T("setExtBackupPartialSecretsTitle"), backupFailureDetails(failures)
	if errorText != "" {
		title, detail = locale.T("setExtBackupRestoreRevertedTitle"), []string{errorText}
	}
	RenderConfirmDialog(ConfirmDialog{Key: "backup-result", Open: true, Tone: ConfirmNotice, Title: title, Detail: detail, ConfirmLabel: locale.T("setExtOK"), OnConfirm: func() {
		backupResultUI.mu.Lock()
		backupResultUI.failures = nil
		backupResultUI.errorText = ""
		backupResultUI.mu.Unlock()
		s.invalidate()
	}})
}

func backupFailureDetails(failures []backup.SecretFailure) []string {
	detail := make([]string, 0, len(failures))
	for _, failure := range failures {
		detail = append(detail, failure.Service+" · "+failure.Account+" · "+failure.Reason)
	}
	return detail
}

var backupUI struct {
	mu             sync.Mutex
	working        bool
	operation      string
	cancel         context.CancelFunc
	message        string
	messageErr     bool
	restoreMessage string
	confirm        bool
	relaunching    bool
	mode           string
	source         string
}

// backupPasswordDraft 保存备份密码弹窗的输入草稿与选项，只在 UI 线程读写，后台不碰。
var backupPasswordDraft struct {
	password string
	repeat   string
	history  bool
}

func backupError(err error) string {
	switch {
	case errors.Is(err, backup.ErrWrongPassword):
		return locale.T("setExtBackupErrWrongPassword")
	case errors.Is(err, backup.ErrInvalidArchive):
		return locale.T("setExtBackupErrInvalidArchive")
	case errors.Is(err, backup.ErrUnsupportedVersion):
		return locale.T("setExtBackupErrUnsupportedVersion")
	default:
		return err.Error()
	}
}

func clearBackupPassword(password []byte) { clear(password) }

func backupPasswordValid(mode, password, repeat string) bool {
	return password != "" && (mode != "backup" || password == repeat)
}

func startBackup(st *SettingsState, password []byte, history bool) {
	backupUI.mu.Lock()
	if backupUI.working {
		backupUI.mu.Unlock()
		clearBackupPassword(password)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	backupUI.working, backupUI.operation, backupUI.cancel, backupUI.message, backupUI.messageErr = true, "backup", cancel, "", false
	backupUI.mu.Unlock()
	st.invalidate()
	go func() {
		defer cancel()
		path, err := backupSaveDialog(filepath.Join(downloadsDir(), "mcode-"+time.Now().Format("20060102")+".mcodebackup"))
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += ".mcodebackup"
			}
			err = backupCreate(ctx, backup.CreateOptions{DataDir: archiveSettingsDataDir(st), Destination: path, Password: password, IncludeHistory: history})
		}
		clearBackupPassword(password)
		backupUI.mu.Lock()
		backupUI.working, backupUI.operation, backupUI.cancel = false, "", nil
		if err != nil {
			backupUI.message, backupUI.messageErr = err.Error(), true
		} else if path != "" {
			backupUI.message, backupUI.messageErr = locale.T("setExtBackupSaved"), false
		}
		backupUI.mu.Unlock()
		st.invalidate()
	}()
}

func chooseBackupRestore(st *SettingsState) {
	backupUI.mu.Lock()
	if backupUI.working {
		backupUI.mu.Unlock()
		return
	}
	backupUI.working, backupUI.operation, backupUI.restoreMessage = true, "open", ""
	backupUI.mu.Unlock()
	st.invalidate()
	go func() {
		paths, err := backupOpenDialog()
		backupUI.mu.Lock()
		backupUI.working, backupUI.operation = false, ""
		if err != nil {
			backupUI.restoreMessage = err.Error()
		} else if len(paths) > 0 && paths[0] != "" {
			backupUI.source, backupUI.mode = paths[0], "restore"
		}
		backupUI.mu.Unlock()
		st.invalidate()
	}()
}

func startBackupRestore(st *SettingsState, source string, password []byte) {
	backupUI.mu.Lock()
	if backupUI.working {
		backupUI.mu.Unlock()
		clearBackupPassword(password)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	backupUI.working, backupUI.operation, backupUI.cancel, backupUI.restoreMessage = true, "restore", cancel, ""
	backupUI.mu.Unlock()
	st.invalidate()
	go func() {
		defer cancel()
		_, err := backupStage(ctx, backup.StageOptions{DataDir: archiveSettingsDataDir(st), Source: source, Password: password})
		clearBackupPassword(password)
		backupUI.mu.Lock()
		backupUI.working, backupUI.operation, backupUI.cancel = false, "", nil
		if err != nil {
			backupUI.restoreMessage = backupError(err)
		} else {
			backupUI.confirm = true
		}
		backupUI.mu.Unlock()
		st.invalidate()
	}()
}

func finishBackupRestore(st *SettingsState, confirm bool) {
	backupUI.mu.Lock()
	if !backupUI.confirm || backupUI.relaunching {
		backupUI.mu.Unlock()
		return
	}
	backupUI.confirm = false
	backupUI.relaunching = confirm
	backupUI.mu.Unlock()
	var err error
	if confirm {
		err = backupConfirm(archiveSettingsDataDir(st))
	} else {
		err = backupDiscard(archiveSettingsDataDir(st))
	}
	if err != nil {
		backupUI.mu.Lock()
		backupUI.restoreMessage, backupUI.relaunching = err.Error(), false
		backupUI.mu.Unlock()
	} else if confirm {
		appRelaunch()
	}
	st.invalidate()
}

func backupResultColor(isErr bool) style.Color {
	if isErr {
		return ThemeDanger()
	}
	return ThemeSecondaryText()
}

func renderBackupControl(st *SettingsState) {
	backupUI.mu.Lock()
	working, operation, message, messageErr := backupUI.working, backupUI.operation, backupUI.message, backupUI.messageErr
	backupUI.mu.Unlock()
	ui.Row().Key("backup-controls").Style(ui.Style{Align: style.Center, Gap: Space3}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if message != "" {
			isErr := messageErr || message != locale.T("setExtBackupSaved")
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(message).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: backupResultColor(isErr), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1).Tooltip(message)
		}
		label := locale.T("setExtBackupEllipsis")
		if operation == "backup" {
			label = locale.T("setExtBackingUp")
		}
		// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
		Button(ButtonOpts{Text: label, Variant: ButtonSecondary, Disabled: working, Loading: operation == "backup", OnClick: func() {
			backupUI.mu.Lock()
			backupUI.mode = "backup"
			backupUI.mu.Unlock()
			backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
			st.invalidate()
		}})
	})
	renderBackupPasswordDialog(st)
}

func renderRestoreControl(st *SettingsState) {
	backupUI.mu.Lock()
	working, operation, message, confirm := backupUI.working, backupUI.operation, backupUI.restoreMessage, backupUI.confirm
	backupUI.mu.Unlock()
	ui.Row().Key("restore-controls").Style(ui.Style{Align: style.Center, Gap: Space3}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if message != "" {
			ui.Text(message).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
		}
		label := locale.T("setExtRestoreEllipsis")
		if operation == "restore" {
			label = locale.T("setExtVerifying")
		}
		// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
		Button(ButtonOpts{Text: label, Variant: ButtonSecondary, Disabled: working, Loading: operation == "open" || operation == "restore", OnClick: func() { chooseBackupRestore(st) }})
	})
	RenderConfirmDialog(ConfirmDialog{Key: "backup-restore-confirm", Open: confirm, Tone: ConfirmDanger, Title: locale.T("setExtRestoreConfirmTitle"), Body: locale.T("setExtRestoreConfirmBody"), ConfirmLabel: locale.T("setExtRestoreConfirmBtn"), CancelAutoFocus: true, OnConfirm: func() { finishBackupRestore(st, true) }, OnCancel: func() { finishBackupRestore(st, false) }})
}

func renderBackupPasswordDialog(st *SettingsState) {
	backupUI.mu.Lock()
	mode := backupUI.mode
	backupUI.mu.Unlock()
	if mode == "" {
		return
	}
	open := true
	submit := func() {
		if !backupPasswordValid(mode, backupPasswordDraft.password, backupPasswordDraft.repeat) {
			return
		}
		password := []byte(backupPasswordDraft.password)
		history := backupPasswordDraft.history
		backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
		backupUI.mu.Lock()
		source := backupUI.source
		backupUI.mode = ""
		backupUI.mu.Unlock()
		if mode == "backup" {
			startBackup(st, password, history)
		} else {
			startBackupRestore(st, source, password)
		}
	}
	modalDragModal("backup-password", &open, func() {
		ui.Column().Key("backup-password-card").Style(ui.Style{Width: 400, Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusLG, Padding: style.Pad(Space5), Gap: Space4}).Children(func() {
			title := locale.T("setExtBackupSetPasswordTitle")
			if mode == "restore" {
				title = locale.T("setExtBackupEnterPasswordTitle")
			}
			modalDragHandle("backup-password", ui.Row().Key("backup-password-title").Style(ui.Style{Width: style.Fill}).Children(func() {
				ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
			}))
			TextField(TextFieldProps{Key: "backup-password-input", Value: &backupPasswordDraft.password, Placeholder: locale.T("setExtPasswordPlaceholder"), Password: true, FillWidth: true, AutoFocus: true, OnSubmit: func(string) { submit() }})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mode == "backup" {
				TextField(TextFieldProps{Key: "backup-password-repeat", Value: &backupPasswordDraft.repeat, Placeholder: locale.T("setExtConfirmPasswordPlaceholder"), Password: true, FillWidth: true, OnSubmit: func(string) { submit() }})
				if backupPasswordDraft.repeat != "" && backupPasswordDraft.password != backupPasswordDraft.repeat {
					ui.Text(locale.T("setExtPasswordsDoNotMatch")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
				}
				includeHistoryLabel := locale.T("setExtBackupIncludeHistory")
				ui.Row().Key("backup-history-row").Style(ui.Style{Width: style.Fill, Align: style.Center}).Children(func() {
					ui.Text(includeHistoryLabel).Style(ui.Style{Grow: 1, TextColor: ThemePrimaryText()}).Tooltip(settingHint("backup-include-history"))
					Switch("backup-history", &backupPasswordDraft.history, includeHistoryLabel, nil)
				})
			}
			valid := backupPasswordValid(mode, backupPasswordDraft.password, backupPasswordDraft.repeat)
			ui.Row().Key("backup-password-actions").Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space3}).Children(func() {
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{Text: locale.T("commonCancel"), Variant: ButtonSecondary, OnClick: func() { open = false }})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{Text: locale.T("commonConfirm"), Variant: ButtonPrimary, Disabled: !valid, OnClick: submit})
			})
		})
	})
	if !open {
		backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
		backupUI.mu.Lock()
		backupUI.mode = ""
		backupUI.mu.Unlock()
		st.invalidate()
	}
}
