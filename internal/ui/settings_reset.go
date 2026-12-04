package mcodeui

import (
	"reflect"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// settingsResetTarget 描述一个支持「恢复本页默认」的页面：确认框里的标题与分节。
// 重置范围完全由页面树派生：只有实现了 settingResettable 的行才算可重置，
// 账号、密钥、收藏、网关路由等没有 reset 的控件因此天然被排除。
type settingsResetTarget struct {
	title    string   // 页面标题，用于确认框标题
	sections []string // 重置覆盖的分节，用于确认框正文
}

// settingsResetKeepFields 是 resetPreferenceFields 一律保留的字段，键为「类型名.字段名」。
// 只放兜底重置会破坏语义或丢用户数据的字段：值里写原因，改动前先读它。
var settingsResetKeepFields = map[string]string{
	"StewardConfig.EnabledChoice":              "迁移标记，不是设置项：清掉后后续迁移会把用户亲手关掉的总管重新打开",
	"StewardConfig.HomeDir":                    "目录路径：用户指定的总管主目录，重置会让已有记忆与状态文件失去归属",
	"SourceControlConfig.CloneIgnoredPatterns": "目录名单：用户自己维护的写时复制条目名模式，属列表类用户数据",
}

// resetPreferenceFields 把 dst 结构体的偏好字段改回 def 里的默认值。
// 逐字段处理：标量与指针（含 *bool、*int 这类三态字段）用默认值覆盖；切片与 map 保留用户原值
// （快捷回复、模型组合、档位、打开方式清单等都存在这类字段里）；嵌套结构体递归处理。
// dst 与 def 必须是同一类型的结构体，其他情况什么都不做。
func resetPreferenceFields(dst, def reflect.Value) {
	if dst.Kind() != reflect.Struct || def.Kind() != reflect.Struct || dst.Type() != def.Type() {
		return
	}

	t := dst.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" {
			// 未导出字段既读不出也写不进，跳过。
			continue
		}
		d, df := dst.Field(i), def.Field(i)
		if !d.CanSet() {
			continue
		}
		if _, keep := settingsResetKeepFields[t.Name()+"."+field.Name]; keep {
			continue
		}
		if !isMergeLeaf(field.Type) {
			// 嵌套结构体（值类型，且不是 time.Time）逐层递归，例如里面的总管配置。
			resetPreferenceFields(d, df)
			continue
		}
		switch field.Type.Kind() {
		case reflect.Slice, reflect.Map:
			// 列表类数据属于用户内容，重置只改偏好，不动它们。
			continue
		}
		// 用克隆值而不是直接赋值：def 里的指针字段不能和默认值共享同一份内存。
		d.Set(cloneValue(df))
	}
}

// settingsResetTargetFor 返回某页的重置目标：只从页面树汇总，
// 逐节收集实现了 settingResettable 且未锁定的行，确认框只列出真正会变的节。
// 没有任何可重置行的页面（如模型、Magpie）返回 false，不显示重置入口。
func settingsResetTargetFor(page string, st *SettingsState) (settingsResetTarget, bool) {
	p, ok := settingsTreePageOf(page)
	if !ok {
		return settingsResetTarget{}, false
	}
	sections := make([]string, 0, len(p.Sections))
	hasResettable := false
	for _, section := range p.Sections {
		if section.Visible != nil && st != nil && !section.Visible(st) {
			continue
		}
		sectionHasResettable := false
		for _, s := range section.Rows {
			if _, ok := s.Control.(settingResettable); !ok {
				continue
			}
			if settingRowLocked(st, s) {
				continue
			}
			sectionHasResettable = true
			break
		}
		if !sectionHasResettable {
			continue
		}
		hasResettable = true
		// 无标题分节（如编排页的「启用编排」）不进重置范围文案，避免出现空的顿号项。
		if title := section.resolvedTitle(); title != "" {
			sections = append(sections, title)
		}
	}
	if !hasResettable {
		return settingsResetTarget{}, false
	}
	return settingsResetTarget{title: p.resolvedTitle(), sections: sections}, true
}

// renderSettingsResetArea 在支持重置的页面底部（高级区之后）渲染「恢复本页默认」按钮，
// 点击后弹出二次确认，确认时才真正重置本页对应的配置段。
func renderSettingsResetArea(st *SettingsState, page string) {
	if st == nil {
		return
	}
	if _, ok := settingsResetTargetFor(page, st); !ok {
		return
	}
	// 切到别的页时把残留的待确认状态清掉，否则回到原页会突然弹出旧确认框。
	if st.resetPendingPage != "" && st.resetPendingPage != page {
		st.resetPendingPage = ""
	}

	ui.Row().Key("settings-reset-row-" + page).
		Style(ui.Style{Width: style.Fill, Justify: style.End, Align: style.Center, Gap: Space4}).
		Children(func() {
			resetText := locale.T("setCoreResetPageButton")
			btn := ui.ButtonBase().Key("btn-settings-reset-" + page).
				Label(resetText).
				Style(ui.Style{Height: style.Px(ControlMD), Padding: style.Pad(0,
					Space4, 0,
					Space4), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeBorder(), Cursor: style.CursorPointer})
			bg := ThemeSurfaceMain()
			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if btn.Pressed() {
				bg = ThemeOverlayPressed().Over(bg)
			} else if btn.Hovered() {
				bg = ThemeOverlayHover().Over(bg)
			}
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(bg)
			focusRing(btn)
			{
				// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
				scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				btn.Scale(scale, scale)
			}
			// TODO(mygo 1.0): this handler changes st.resetPendingPage, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			btn.OnClick(func() {
				st.resetPendingPage = page
				st.invalidate()
			})
			btn.Children(func() {
				ui.Text(resetText).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()})
			})
		})

}

// renderSettingsResetConfirm 把确认框放在设置卡片及二级面板之上。
func renderSettingsResetConfirm(st *SettingsState) {
	if st == nil || st.resetPendingPage == "" {
		return
	}
	page := st.resetPendingPage
	target, ok := settingsResetTargetFor(page, st)
	if !ok {
		return
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:   "settings-reset-" + page,
		Open:  true,
		Tone:  ConfirmDanger,
		Title: locale.T("setCoreResetPageTitle", "title", target.title),
		Body:  locale.T("setCoreResetPageBody"),
		Detail: []string{
			locale.T("setCoreResetPageDetail", "sections", strings.Join(target.sections, locale.T("setCoreWarningSep"))),
		},
		ConfirmLabel:    locale.T("setCoreResetDefault"),
		ConfirmA11y:     locale.T("setCoreResetPageConfirmA11y"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		OnConfirm:       func() { applySettingsPageReset(st, page) },
		OnCancel: func() {
			st.resetPendingPage = ""
			st.invalidate()
		},
	})
}

// applySettingsPageReset 把某一页的设置改回默认值并落盘。
// 重置范围由页面树派生：只调用各行实现的 reset，锁定行跳过，整页只落盘一次。
func applySettingsPageReset(st *SettingsState, page string) {
	if st == nil {
		return
	}
	st.resetPendingPage = ""
	page = normalizeSettingsPageID(page)
	p, ok := settingsTreePageOf(page)
	if !ok {
		return
	}
	resetSettingsTreePage(st, p)

	if page == "appearance" {
		st.mu.Lock()
		syncAppearanceTheme(st)
		st.mu.Unlock()
	}
}
