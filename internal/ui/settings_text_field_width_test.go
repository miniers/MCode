package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestSettingsStackedTextFieldFillsRow(t *testing.T) {
	const windowW = 800

	st := NewSettingsState(settingsTestDir(t), map[string]bool{"locked-webhook": true}, nil)
	t.Cleanup(st.Close)

	webhookRow := setting{
		ID:    "row-notify-webhook",
		Title: "Webhook",
		Control: text(
			val(func(c *config.Config) *string { return &c.Notifications.WebhookURL }, ""),
			"https://open.feishu.cn/open-apis/bot/v2/hook/...",
		),
	}
	lockedRow := setting{
		ID:    "row-locked-webhook",
		Title: "受限地址",
		Lock:  "locked-webhook",
		Control: text(
			val(func(c *config.Config) *string { return &c.Notifications.WebhookURL }, ""),
			"https://open.feishu.cn/open-apis/bot/v2/hook/...",
		),
	}
	narrowRow := setting{
		ID:    "row-narrow-text",
		Title: "窄输入框",
		Control: textFunc(
			func(*SettingsState) (string, bool) { return "", false },
			nil,
			"150",
		).withWidth(150),
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(ui.Style{Width: s.Fill}).Children(func() {
			renderSettingsTreeSetting(st, webhookRow)
			renderSettingsTreeSetting(st, lockedRow)
			renderSettingsTreeSetting(st, narrowRow)
		})
	}, windowW, 400)
	tt.Frame()

	inputRect, ok := tt.Find("编辑Webhook")
	if !ok {
		t.Fatal("找不到 Webhook 输入框")
	}
	if inputRect.W <= settingsTextFieldWidth {
		t.Fatalf("堆叠文本行输入框宽度 = %v，期望明显大于 %v", inputRect.W, settingsTextFieldWidth)
	}
	if inputRect.X+inputRect.W > windowW {
		t.Fatalf("堆叠文本行输入框超出 %dpt 窗口右边界: %+v", windowW, inputRect)
	}

	lockedInputRect, ok := tt.Find("编辑受限地址")
	if !ok {
		t.Fatal("找不到受限地址输入框")
	}
	badgeRect, ok := tt.Find("锁定")
	if !ok {
		t.Fatal("找不到锁定徽标")
	}
	if lockedInputRect.W <= settingsTextFieldWidth {
		t.Fatalf("带锁定徽标的堆叠文本行输入框宽度 = %v，期望明显大于 %v", lockedInputRect.W, settingsTextFieldWidth)
	}
	if lockedInputRect.X+lockedInputRect.W > badgeRect.X || badgeRect.X+badgeRect.W > windowW {
		t.Fatalf("锁定徽标布局异常: input=%+v badge=%+v", lockedInputRect, badgeRect)
	}

	narrowRect, ok := tt.Find("编辑窄输入框")
	if !ok {
		t.Fatal("找不到窄输入框")
	}
	wantNarrowW := float32(150) - 2*Space3 - 2
	if narrowRect.W != wantNarrowW {
		t.Fatalf("withWidth(150) 输入框宽度 = %v，期望 %v", narrowRect.W, wantNarrowW)
	}
}

func TestSettingsClonePatternsFillsRow(t *testing.T) {
	const windowW = 800

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	t.Cleanup(st.Close)

	var cloneRow setting
	var found bool
	for _, r := range advancedSourceControl.Rows {
		if r.ID == "row-sc-clone-ignored-patterns" {
			cloneRow = r
			found = true
			break
		}
	}
	if !found {
		t.Fatal("advancedSourceControl 中找不到 row-sc-clone-ignored-patterns")
	}

	disabledRow := cloneRow
	disabledRow.ID = "row-sc-clone-ignored-patterns-disabled"
	disabledRow.Title = "复制的目录名单（禁用）"
	disabledRow.TitleKey = ""
	disabledRow.Enabled = func(*SettingsState) bool { return false }

	tt := ui.NewTester(func() {
		ui.Column().Style(ui.Style{Width: s.Fill}).Children(func() {
			renderSettingsTreeSetting(st, cloneRow)
			renderSettingsTreeSetting(st, disabledRow)
		})
	}, windowW, 400)
	tt.Frame()

	for _, row := range []setting{cloneRow, disabledRow} {
		title := row.resolved().Title
		titleRect, ok := tt.Find(title)
		if !ok {
			t.Fatalf("找不到标题 %q", title)
		}
		inputRect, ok := tt.Find("编辑" + title)
		if !ok {
			t.Fatalf("找不到输入框 %q", "编辑"+title)
		}
		if inputRect.Y < titleRect.Y+titleRect.H {
			t.Fatalf("%s 标题不在输入框上方: title=%+v input=%+v", title, titleRect, inputRect)
		}
		if inputRect.W <= settingsTextFieldWidth {
			t.Fatalf("%s 输入框宽度 = %v，期望大于 %v", title, inputRect.W, settingsTextFieldWidth)
		}
		if inputRect.X+inputRect.W > windowW {
			t.Fatalf("%s 输入框超出 %dpt 窗口右边界: %+v", title, windowW, inputRect)
		}
	}
}
