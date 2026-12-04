package mcodeui

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

func init() {
	sheetQuickReplies.Footer = renderQuickRepliesSheetFooter
}

// 快捷回复页维护输入框上方那排按钮的标题与正文。
// 草稿与配置刻意分开：用户常把标题填了、内容还没填，这种半截状态必须能继续输入，
// 而配置里只存合法条目，所以草稿常驻内存，只有整组合法时才写进配置并落盘。

// modalDragQuickReplyDelete 是「删除快捷回复」确认弹窗的拖拽 key。
const modalDragQuickReplyDelete = "modal-drag-quick-reply-delete"

// quickReplyRow 是一行正在编辑的快捷回复，行序即最终的按钮顺序。
type quickReplyRow struct {
	Label   string
	Message string
}

// quickRepliesPageState 是「快捷回复」页的编辑态。
type quickRepliesPageState struct {
	mu       sync.Mutex
	rows     []*quickReplyRow    // 草稿行；用指针是为了列表增删后已渲染的输入框仍指向有效对象
	errs     []string            // 与 rows 等长的行内错误，空字符串表示该行合法
	deleteAt int                 // 待确认删除的行索引，-1 表示没有
	synced   []config.QuickReply // 上次与配置对齐的内容，用来发现别处（其它窗口）的修改
}

// getQuickRepliesPage 取该设置面板的快捷回复页状态；第一次访问时在 st.mu 下按配置内容建草稿。
func getQuickRepliesPage(st *SettingsState) *quickRepliesPageState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.quickRepliesPage == nil {
		st.cfgMu.Lock()
		items := slices.Clone(st.cfg.QuickReplies)
		st.cfgMu.Unlock()
		st.quickRepliesPage = newQuickRepliesPageState(items)
	}
	return st.quickRepliesPage
}

// newQuickRepliesPageState 按配置内容初始化编辑态。
func newQuickRepliesPageState(items []config.QuickReply) *quickRepliesPageState {
	rows := quickReplyRowsFromConfig(items)
	return &quickRepliesPageState{
		rows:     rows,
		errs:     make([]string, len(rows)),
		deleteAt: -1,
		synced:   append([]config.QuickReply(nil), items...),
	}
}

// quickReplyRowsFromConfig 把配置条目转成草稿行。
func quickReplyRowsFromConfig(items []config.QuickReply) []*quickReplyRow {
	rows := make([]*quickReplyRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, &quickReplyRow{Label: item.Label, Message: item.Message})
	}
	return rows
}

// syncQuickRepliesPage 渲染前把草稿与配置对齐：配置里的内容变了（别的窗口保存过），
// 就以配置为准重建草稿，免得多年前打开的页面把别人的修改静默盖回去。
func syncQuickRepliesPage(st *SettingsState, page *quickRepliesPageState) {
	st.cfgMu.Lock()
	current := slices.Clone(st.cfg.QuickReplies)
	st.cfgMu.Unlock()
	page.mu.Lock()
	same := slices.Equal(page.synced, current)
	page.mu.Unlock()
	if same {
		return
	}
	rows := quickReplyRowsFromConfig(current)
	page.mu.Lock()
	page.rows = rows
	page.errs = make([]string, len(rows))
	page.synced = append([]config.QuickReply(nil), current...)
	page.mu.Unlock()
}

// quickReplyConfigRows 把草稿转成配置条目，并去掉每条的首尾空白。
func quickReplyConfigRows(page *quickRepliesPageState) []config.QuickReply {
	page.mu.Lock()
	defer page.mu.Unlock()
	items := make([]config.QuickReply, 0, len(page.rows))
	for _, row := range page.rows {
		items = append(items, config.QuickReply{
			Label:   strings.TrimSpace(row.Label),
			Message: strings.TrimSpace(row.Message),
		})
	}
	return items
}

// stageQuickReplies 校验草稿并把结果写进内存配置：整组合法才替换，非法时保留上一次的合法值，
// 只把逐行错误记下来供界面标红。返回是否写入以及第一条错误文案。
func stageQuickReplies(st *SettingsState, page *quickRepliesPageState) (bool, string) {
	items := quickReplyConfigRows(page)
	errs, firstErr := config.ValidateQuickReplies(items)
	page.mu.Lock()
	page.errs = errs
	page.mu.Unlock()
	if firstErr != "" {
		return false, firstErr
	}
	normalized := config.NormalizeQuickReplies(items)
	page.mu.Lock()
	page.synced = normalized
	page.mu.Unlock()
	// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu）；save、noteTextEdit 与 invalidate
	// 由调用方在两把锁之外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.QuickReplies = normalized
	st.cfgMu.Unlock()
	st.mu.Unlock()
	return true, ""
}

// persistQuickReplies 结构改动（增删、排序）后立即落盘：这些不是连续输入，
// 当场写盘才能保证重启后顺序一致。仍不合法时只提示，不写盘。
func persistQuickReplies(st *SettingsState, page *quickRepliesPageState) {
	if ok, msg := stageQuickReplies(st, page); !ok {
		st.noteError(msg)
		st.invalidate()
		return
	}
	st.save()
	st.invalidate()
}

// quickReplyTextChanged 处理输入框改动：合法就走设置页统一的防抖落盘，非法只标红不写盘。
func quickReplyTextChanged(st *SettingsState, page *quickRepliesPageState) {
	if ok, msg := stageQuickReplies(st, page); ok {
		st.noteTextEdit()
		return
	} else if msg != "" {
		st.noteError(msg)
	}
	st.invalidate()
}

// addQuickReplyRow 追加一条空行。空行还没填完，不写盘。
func addQuickReplyRow(st *SettingsState, page *quickRepliesPageState) {
	page.mu.Lock()
	page.rows = append(page.rows, &quickReplyRow{})
	page.errs = append(page.errs, "")
	page.mu.Unlock()
	st.invalidate()
}

// moveQuickReplyRow 把第 i 行上移（delta=-1）或下移（delta=1）；越界时什么都不做。
func moveQuickReplyRow(st *SettingsState, page *quickRepliesPageState, i, delta int) {
	page.mu.Lock()
	j := i + delta
	if i < 0 || i >= len(page.rows) || j < 0 || j >= len(page.rows) {
		page.mu.Unlock()
		return
	}
	page.rows[i], page.rows[j] = page.rows[j], page.rows[i]
	page.errs[i], page.errs[j] = page.errs[j], page.errs[i]
	page.mu.Unlock()
	persistQuickReplies(st, page)
}

// requestDeleteQuickReply 记下待删除的行并弹出确认框；快捷回复删掉只能重敲，值得兜一下。
func requestDeleteQuickReply(st *SettingsState, page *quickRepliesPageState, i int) {
	page.mu.Lock()
	page.deleteAt = i
	page.mu.Unlock()
	st.invalidate()
}

// cancelDeleteQuickReply 关掉删除确认，草稿保持原样。
func cancelDeleteQuickReply(st *SettingsState, page *quickRepliesPageState) {
	page.mu.Lock()
	page.deleteAt = -1
	page.mu.Unlock()
	st.invalidate()
}

// confirmDeleteQuickReply 删除待确认的行，并按新顺序立即落盘。
func confirmDeleteQuickReply(st *SettingsState, page *quickRepliesPageState) {
	page.mu.Lock()
	i := page.deleteAt
	page.deleteAt = -1
	if i >= 0 && i < len(page.rows) {
		page.rows = append(page.rows[:i], page.rows[i+1:]...)
		page.errs = append(page.errs[:i], page.errs[i+1:]...)
	}
	page.mu.Unlock()
	persistQuickReplies(st, page)
}

// renderPageQuickReplies 渲染「快捷回复」设置页：列表里维护标题与正文，可增删和上下排序。
func renderPageQuickReplies(st *SettingsState) {
	page := getQuickRepliesPage(st)
	syncQuickRepliesPage(st, page)

	page.mu.Lock()
	rows := append([]*quickReplyRow(nil), page.rows...)
	errs := append([]string(nil), page.errs...)
	deleteAt := page.deleteAt
	page.mu.Unlock()

	ui.Column().Key("quick-replies-container").Style(ui.Style{Gap: Space5}).Children(func() {
		renderSettingsSection("sec-quick-replies", "", func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(rows) == 0 {
				ui.Column().Key("quick-replies-empty").Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Gap: Space1}).Children(func() {
					settingStatus("quick-replies-empty-status", locale.T("setExtQuickRepliesEmpty"))
				})
			}
			for i := range rows {
				if i > 0 {
					renderSettingsDivider("div-quick-replies-" + strconv.Itoa(i))
				}
				renderQuickReplyRow(st, page, i, rows[i], quickReplyRowErr(errs, i), len(rows))
			}
		})
	})

	renderQuickReplyDeleteConfirm(st, page, rows, deleteAt)
}

// quickReplyRowErr 取第 i 行的行内错误，越界时返回空串。
func quickReplyRowErr(errs []string, i int) string {
	if i < 0 || i >= len(errs) {
		return ""
	}
	return errs[i]
}

// quickReplyActionLabel 生成行内图标按钮的读屏标签：有标题时带上标题，空标题时退回序号。
func quickReplyActionLabel(action, title string, idx int) string {
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		return locale.T("setExtActionNamed", "action", action, "name", trimmed)
	}
	return locale.T("setExtActionIndexed", "action", action, "index", idx)
}

// renderQuickReplyRow 渲染一行快捷回复：标题、正文两个输入框，加上移/下移/删除按钮。
func renderQuickReplyRow(st *SettingsState, page *quickRepliesPageState, i int, row *quickReplyRow, errText string, total int) {
	idx := i + 1
	ui.Column().Key("quick-replies-row-" + strconv.Itoa(i)).Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Gap: Space3}).Children(func() {
		ui.Column().Key("quick-reply-label-field-" + strconv.Itoa(i)).Style(ui.Style{Gap: Space1}).Children(func() {
			ui.Text(locale.T("setExtQuickReplyLabelField")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			textFunc(
				func(*SettingsState) (string, bool) { return row.Label, false },
				func(st *SettingsState, v string) {
					row.Label = v
					quickReplyTextChanged(st, page)
				},
				locale.T("setExtQuickReplyLabelPlaceholder"),
			).render(st, setting{ID: "quick-reply-label-" + strconv.Itoa(i), Title: locale.T("setExtQuickReplyRowLabelA11y", "index", idx)})
		})

		ui.Column().Key("quick-reply-message-field-" + strconv.Itoa(i)).Style(ui.Style{Gap: Space1}).Children(func() {
			ui.Text(locale.T("setExtQuickReplyMessageField")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			msg := row.Message
			TextField(TextFieldProps{
				Key:         "quick-reply-message-" + strconv.Itoa(i) + "-input",
				Value:       &msg,
				Label:       locale.T("setExtQuickReplyRowMsgA11y", "index", idx),
				Placeholder: locale.T("setExtQuickReplyMsgPlaceholder"),
				Multiline:   true,
				MinHeight:   72,
				MinLines:    3,
				MaxLines:    6,
				FillWidth:   true,
				OnChange: func(v string) {
					row.Message = v
					quickReplyTextChanged(st, page)
				},
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if errText != "" {
			ui.Text(errText).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
		}

		ui.Row().Key("quick-replies-row-actions-" + strconv.Itoa(i)).Style(ui.Style{Gap: Space1, Align: s.Center}).Children(func() {
			moveUpLabel := locale.T("setExtMoveUp")
			quickReplyIconButton("btn-quick-reply-up-"+strconv.Itoa(i), quickReplyActionLabel(moveUpLabel, row.Label, idx), moveUpLabel, IconArrowUp(), false, i == 0, func() {
				moveQuickReplyRow(st, page, i, -1)
			})
			moveDownLabel := locale.T("setExtMoveDown")
			quickReplyIconButton("btn-quick-reply-down-"+strconv.Itoa(i), quickReplyActionLabel(moveDownLabel, row.Label, idx), moveDownLabel, IconMoveDown(), false, i >= total-1, func() {
				moveQuickReplyRow(st, page, i, 1)
			})
			delLabel := locale.T("commonDelete")
			quickReplyIconButton("btn-quick-reply-delete-"+strconv.Itoa(i), quickReplyActionLabel(delLabel, row.Label, idx), delLabel, IconTrash2(), true, false, func() {
				requestDeleteQuickReply(st, page, i)
			})
		})
	})
}

// renderQuickRepliesSheetFooter 渲染快捷回复面板底栏：左侧「添加一条」，右侧「完成」。
func renderQuickRepliesSheetFooter(st *SettingsState) {
	page := getQuickRepliesPage(st)
	addLabel := locale.T("setExtQuickReplyAdd")
	addBtn := ui.ButtonBase().Key("btn-quick-reply-add").
		Label(addLabel).
		Style(ui.Style{Padding: s.Pad(settingsBadgePadY, settingsCompactPadX), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeBorder(), Cursor: s.CursorPointer})
	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(addBtn, "button-press-scale", addBtn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		addBtn.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if addBtn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		addBtn.Background(ThemeHover())
	}
	focusRing(addBtn)
	addBtn.OnClick(func() {
		addQuickReplyRow(st, page)
	})
	addBtn.Children(func() {
		ui.Row().Key("btn-quick-reply-add-row").Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
			ui.Icon(IconPlus()).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemePrimaryText()})
			ui.Text(addLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
		})
	})

	ui.Spacer()

	Button(ButtonOpts{
		Key:     "btn-quick-replies-done",
		Text:    locale.T("commonDone"),
		Variant: ButtonPrimary,
		OnClick: func() { requestCloseSettingsSheet(st) },
	})
}

// renderQuickReplyDeleteConfirm 渲染删除确认弹窗；deleteAt 越界（列表刚被改动）时按关闭处理。
func renderQuickReplyDeleteConfirm(st *SettingsState, page *quickRepliesPageState, rows []*quickReplyRow, deleteAt int) {
	open := deleteAt >= 0 && deleteAt < len(rows)
	body := locale.T("setExtQuickReplyDeleteBody")
	if open {
		name := strings.TrimSpace(rows[deleteAt].Label)
		if name == "" {
			name = strings.TrimSpace(rows[deleteAt].Message)
		}
		if runes := []rune(name); len(runes) > 20 {
			name = string(runes[:20]) + "…"
		}
		if name != "" {
			body = locale.T("setExtQuickReplyDeleteNamedBody", "name", name)
		}
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragQuickReplyDelete,
		Open:            open,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtQuickReplyDeleteTitle"),
		Body:            body,
		ConfirmLabel:    locale.T("commonDelete"),
		ConfirmA11y:     locale.T("setExtQuickReplyDeleteConfirmA11y"),
		CancelA11y:      locale.T("setExtQuickReplyDeleteCancelA11y"),
		OnConfirm:       func() { confirmDeleteQuickReply(st, page) },
		OnCancel:        func() { cancelDeleteQuickReply(st, page) },
	})
}

// quickReplyIconButton 渲染行内的方形图标按钮：hover 有底色，danger 用危险色，disabled 时不可点。
func quickReplyIconButton(key, label, tooltip string, icon *ui.SVG, danger, disabled bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(tooltip).
		Style(ui.Style{Width: s.Px(ControlSM), Height: s.Px(ControlSM), Radius: RadiusSM, Align: s.Center, Justify: s.Center})
	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(scale, scale)
	}
	if disabled {
		btn.Disabled(true)
	} else {
		// TODO(mygo 1.0): .Cursor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Cursor(s.CursorPointer)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if !disabled && btn.Hovered() {
		if danger {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeDanger().Alpha(0.12))
		} else {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeHover())
		}
	}
	focusRing(btn)
	if !disabled {
		btn.OnClick(onClick)
	}
	color := ThemePrimaryText().Alpha(0.70)
	if danger {
		color = ThemeDanger()
	}
	if disabled {
		color = color.Alpha(0.35)
	}
	btn.Children(func() {
		ui.Icon(icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: color})
	})
}
