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
			if st := getChatSettings(s); st != nil {
				st.publish(settingsDomainPage)
			} else {
				s.invalidate()
			}
		}()
	})
	type backupResultSnap struct {
		failures  []backup.SecretFailure
		errorText string
	}
	readResult := func() backupResultSnap {
		if st := getChatSettings(s); st != nil {
			st.domainSignal(settingsDomainPage).Get()
		}
		backupResultUI.mu.Lock()
		snap := backupResultSnap{
			failures:  append([]backup.SecretFailure(nil), backupResultUI.failures...),
			errorText: backupResultUI.errorText,
		}
		backupResultUI.mu.Unlock()
		return snap
	}
	ui.Show(func() bool {
		snap := readResult()
		return snap.errorText != "" || len(snap.failures) > 0
	}, func() {
		snap := ui.Untrack(readResult)
		failures, errorText := snap.failures, snap.errorText
		title, detail := locale.T("setExtBackupPartialSecretsTitle"), backupFailureDetails(failures)
		if errorText != "" {
			title, detail = locale.T("setExtBackupRestoreRevertedTitle"), []string{errorText}
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{Key: "backup-result", Open: openSig, Tone: ConfirmNotice, Title: title, Detail: detail, ConfirmLabel: locale.T("setExtOK"), OnConfirm: func() {
			openSig.Set(false)
			backupResultUI.mu.Lock()
			backupResultUI.failures = nil
			backupResultUI.errorText = ""
			backupResultUI.mu.Unlock()
			if st := getChatSettings(s); st != nil {
				st.publish(settingsDomainPage)
			} else {
				s.invalidate()
			}
		}})
	}, func() {
		modalDragReset("backup-result")
	})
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
	st.publish(settingsDomainPage)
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
		st.publish(settingsDomainPage)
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
	st.publish(settingsDomainPage)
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
		st.publish(settingsDomainPage)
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
	st.publish(settingsDomainPage)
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
		st.publish(settingsDomainPage)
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
	st.publish(settingsDomainPage)
}

func backupResultColor(isErr bool) style.Color {
	if isErr {
		return ThemeDanger()
	}
	return ThemeSecondaryText()
}

func backupStateSnapshot() (working bool, operation, message string, messageErr bool, restoreMessage string, confirm bool, mode string) {
	backupUI.mu.Lock()
	defer backupUI.mu.Unlock()
	return backupUI.working, backupUI.operation, backupUI.message, backupUI.messageErr, backupUI.restoreMessage, backupUI.confirm, backupUI.mode
}

func renderBackupControl(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Row().Key("backup-controls").Style(style.Align(style.Center), style.Gap(Space3)).Children(func() {
		ui.Show(func() bool {
			st.domainSignal(settingsDomainPage).Get()
			_, _, msg, _, _, _, _ := backupStateSnapshot()
			return msg != ""
		}, func() {
			msgFn := func() string {
				st.domainSignal(settingsDomainPage).Get()
				_, _, msg, _, _, _, _ := backupStateSnapshot()
				return msg
			}
			ui.Text(msgFn).Style(style.Dynamic(func() style.Attr {
				st.domainSignal(settingsDomainPage).Get()
				_, _, msg, msgErr, _, _, _ := backupStateSnapshot()
				isErr := msgErr || msg != locale.T("setExtBackupSaved")
				return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(backupResultColor(isErr)), style.SingleLine(true), style.MinWidth(0))
			})).Tooltip(msgFn)
		})
		isWorking := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			working, _, _, _, _, _, _ := backupStateSnapshot()
			return working
		}
		isBackingUp := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			_, operation, _, _, _, _, _ := backupStateSnapshot()
			return operation == "backup"
		}
		onBackupClick := func() {
			backupUI.mu.Lock()
			backupUI.mode = "backup"
			backupUI.mu.Unlock()
			backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
			st.publish(settingsDomainPage)
		}
		ui.Show(isBackingUp, func() {
			Button(ButtonOpts{
				Key:      "backup-start-btn",
				Text:     locale.T("setExtBackingUp"),
				Variant:  ButtonSecondary,
				Disabled: isWorking,
				Loading:  isBackingUp,
				OnClick:  onBackupClick,
			})
		}, func() {
			Button(ButtonOpts{
				Key:      "backup-start-btn",
				Text:     locale.T("setExtBackupEllipsis"),
				Variant:  ButtonSecondary,
				Disabled: isWorking,
				Loading:  isBackingUp,
				OnClick:  onBackupClick,
			})
		})
	})
	renderBackupPasswordDialog(st)
}

func renderRestoreControl(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Row().Key("restore-controls").Style(style.Align(style.Center), style.Gap(Space3)).Children(func() {
		ui.Show(func() bool {
			st.domainSignal(settingsDomainPage).Get()
			_, _, _, _, msg, _, _ := backupStateSnapshot()
			return msg != ""
		}, func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainPage).Get()
				_, _, _, _, msg, _, _ := backupStateSnapshot()
				return msg
			}).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
			}))
		})
		isWorking := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			working, _, _, _, _, _, _ := backupStateSnapshot()
			return working
		}
		isRestoring := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			_, operation, _, _, _, _, _ := backupStateSnapshot()
			return operation == "restore"
		}
		isRestoreLoading := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			_, operation, _, _, _, _, _ := backupStateSnapshot()
			return operation == "open" || operation == "restore"
		}
		ui.Show(isRestoring, func() {
			Button(ButtonOpts{
				Key:      "backup-restore-btn",
				Text:     locale.T("setExtVerifying"),
				Variant:  ButtonSecondary,
				Disabled: isWorking,
				Loading:  isRestoreLoading,
				OnClick:  func() { chooseBackupRestore(st) },
			})
		}, func() {
			Button(ButtonOpts{
				Key:      "backup-restore-btn",
				Text:     locale.T("setExtRestoreEllipsis"),
				Variant:  ButtonSecondary,
				Disabled: isWorking,
				Loading:  isRestoreLoading,
				OnClick:  func() { chooseBackupRestore(st) },
			})
		})
	})
	readConfirm := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		_, _, _, _, _, confirm, _ := backupStateSnapshot()
		return confirm
	}
	confirmSig := ui.NewSignal(ui.Untrack(readConfirm))
	ui.Watch(readConfirm, func(v, _ bool) {
		confirmSig.Set(v)
	})
	RenderConfirmDialog(ConfirmDialog{Key: "backup-restore-confirm", Open: confirmSig, Tone: ConfirmDanger, Title: locale.T("setExtRestoreConfirmTitle"), Body: locale.T("setExtRestoreConfirmBody"), ConfirmLabel: locale.T("setExtRestoreConfirmBtn"), CancelAutoFocus: true, OnConfirm: func() {
		confirmSig.Set(false)
		finishBackupRestore(st, true)
	}, OnCancel: func() {
		confirmSig.Set(false)
		finishBackupRestore(st, false)
	}})
}

func renderBackupPasswordDialog(st *SettingsState) {
	st.bindUI(ui.Current())
	_, _, _, _, _, _, initMode := backupStateSnapshot()
	modeSig := ui.NewSignal(initMode)
	openSig := ui.NewSignal(initMode != "")
	pwSig := ui.NewSignal(backupPasswordDraft.password)
	repSig := ui.NewSignal(backupPasswordDraft.repeat)
	histSig := ui.NewSignal(backupPasswordDraft.history)

	ui.Watch(func() string {
		st.domainSignal(settingsDomainPage).Get()
		_, _, _, _, _, _, m := backupStateSnapshot()
		return m
	}, func(m, _ string) {
		modeSig.Set(m)
		openSig.Set(m != "")
		if m != "" {
			pwSig.Set(backupPasswordDraft.password)
			repSig.Set(backupPasswordDraft.repeat)
			histSig.Set(backupPasswordDraft.history)
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
			pwSig.Set("")
			repSig.Set("")
			backupUI.mu.Lock()
			wasOpen := backupUI.mode != ""
			backupUI.mode = ""
			backupUI.mu.Unlock()
			if wasOpen {
				st.publish(settingsDomainPage)
			}
		}
	})

	submit := func() {
		mode := modeSig.Peek()
		pw := pwSig.Peek()
		rep := repSig.Peek()
		if !backupPasswordValid(mode, pw, rep) {
			return
		}
		password := []byte(pw)
		history := histSig.Peek()
		backupPasswordDraft.password, backupPasswordDraft.repeat = "", ""
		pwSig.Set("")
		repSig.Set("")
		backupUI.mu.Lock()
		source := backupUI.source
		backupUI.mode = ""
		backupUI.mu.Unlock()
		openSig.Set(false)
		if mode == "backup" {
			startBackup(st, password, history)
		} else {
			startBackupRestore(st, source, password)
		}
	}

	modalDragModal("backup-password", openSig, func() {
		ui.Column().Key("backup-password-card").Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(400), style.Background(ThemeSurface()), style.BorderColor(ThemeBorder()), style.BorderWidth(1), style.Radius(RadiusLG), style.Padding(Space5), style.Gap(Space4))
		})).Children(func() {
			modalDragHandle("backup-password", ui.Row().Key("backup-password-title").Style(style.Width(style.Fill), modalDragHandleStyle).Children(func() {
				ui.Text(func() string {
					if modeSig.Get() == "restore" {
						return locale.T("setExtBackupEnterPasswordTitle")
					}
					return locale.T("setExtBackupSetPasswordTitle")
				}).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
				}))
			}))
			TextField(TextFieldProps{
				Key: "backup-password-input", Value: pwSig, Placeholder: locale.T("setExtPasswordPlaceholder"), Password: true, FillWidth: true, AutoFocus: true,
				OnChange: func(v string) { backupPasswordDraft.password = v },
				OnSubmit: func(string) { submit() },
			})
			ui.Show(func() bool { return modeSig.Get() == "backup" }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(Space4)).Children(func() {
					TextField(TextFieldProps{
						Key: "backup-password-repeat", Value: repSig, Placeholder: locale.T("setExtConfirmPasswordPlaceholder"), Password: true, FillWidth: true,
						OnChange: func(v string) { backupPasswordDraft.repeat = v },
						OnSubmit: func(string) { submit() },
					})
					ui.Show(func() bool { return repSig.Get() != "" && pwSig.Get() != repSig.Get() }, func() {
						ui.Text(locale.T("setExtPasswordsDoNotMatch")).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						}))
					})
					includeHistoryLabel := locale.T("setExtBackupIncludeHistory")
					ui.Row().Key("backup-history-row").Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						ui.Text(includeHistoryLabel).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Grow(1), style.TextColor(ThemePrimaryText()))
						})).Tooltip(settingHint("backup-include-history"))
						Switch("backup-history", histSig, includeHistoryLabel, func(on bool) {
							backupPasswordDraft.history = on
						})
					})
				})
			})
			ui.Row().Key("backup-password-actions").Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space3)).Children(func() {
				Button(ButtonOpts{Key: "backup-password-cancel", Text: locale.T("commonCancel"), Variant: ButtonSecondary, OnClick: func() { openSig.Set(false) }})
				Button(ButtonOpts{
					Key:      "backup-password-confirm",
					Text:     locale.T("commonConfirm"),
					Variant:  ButtonPrimary,
					Disabled: func() bool { return !backupPasswordValid(modeSig.Get(), pwSig.Get(), repSig.Get()) },
					OnClick:  submit,
				})
			})
		})
	})
}
