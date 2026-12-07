package mcodeui

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// bind 把配置字段绑定成控件需要的读写能力：指针字段遇 nil 返回默认值，
// 值字段直接读写，inverted 只在读写时取反、reset 仍委托同一个字段。
type bind[T any] struct {
	field  func(*config.Config) **T // 指针字段（可为空）
	plain  func(*config.Config) *T  // 值字段（可为空）
	def    T                        // 字段的原始默认值
	invert bool                     // 反向命名字段：读写取反
}

// ptr 绑定指针字段，nil 视为 def。
func ptr[T any](field func(*config.Config) **T, def T) bind[T] {
	return bind[T]{field: field, def: def}
}

// val 绑定值字段。
func val[T any](field func(*config.Config) *T, def T) bind[T] {
	return bind[T]{plain: field, def: def}
}

// inverted 反转 bool 绑定：读到的值取反，写入的值取反，reset 仍写回字段默认值。
func inverted(b bind[bool]) bind[bool] {
	b.invert = !b.invert
	return b
}

// value 读取当前值：指针为 nil 时返回默认值。
func (b bind[T]) value(cfg *config.Config) T {
	var v T
	switch {
	case b.field != nil:
		if p := b.field(cfg); p != nil && *p != nil {
			v = **p
		} else {
			v = b.def
		}
	case b.plain != nil:
		v = *b.plain(cfg)
	default:
		v = b.def
	}
	if b.invert {
		if flag, ok := any(v).(bool); ok {
			return any(!flag).(T)
		}
	}
	return v
}

// write 写回字段：指针字段为 nil 时先分配。
func (b bind[T]) write(cfg *config.Config, v T) {
	if b.invert {
		if flag, ok := any(v).(bool); ok {
			v = any(!flag).(T)
		}
	}
	if b.field != nil {
		p := b.field(cfg)
		if *p == nil {
			*p = new(T)
		}
		**p = v
		return
	}
	if b.plain != nil {
		*b.plain(cfg) = v
	}
}

// reset 恢复默认值：指针字段写回 nil，值字段写回默认值。
func (b bind[T]) reset(cfg *config.Config) {
	if b.field != nil {
		*b.field(cfg) = nil
		return
	}
	if b.plain != nil {
		*b.plain(cfg) = b.def
	}
}

// commitSettingsControl 是控件写配置的统一出口：先持 mu → cfgMu 写 cfg，锁外落盘。
func commitSettingsControl(st *SettingsState, write func(cfg *config.Config)) {
	st.mu.Lock()
	st.cfgMu.Lock()
	write(&st.cfg)
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.save()
	st.publish(settingsDomainCfg)
}

// ---------------------------------------------------------------------------
// 开关
// ---------------------------------------------------------------------------

type toggleControl struct {
	b bind[bool]
}

// toggle 声明一个开关行。
func toggle(b bind[bool]) toggleControl { return toggleControl{b: b} }

func (t toggleControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func (t toggleControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	label := locale.T("setCoreToggleLabel", "title", s.Title)
	if disabled {
		// 锁定或条件禁用时只画禁用态，不给回调，值不会被改。
		SwitchDisabled(s.ID+"-switch", func() bool { st.domainSignal(settingsDomainCfg).Get(); return t.b.value(&st.cfg) }, label)
		return
	}
	val := ui.NewSignal(t.b.value(&st.cfg))
	ui.Watch(func() bool { st.domainSignal(settingsDomainCfg).Get(); return t.b.value(&st.cfg) }, func(v, _ bool) {
		val.Set(v)
	})
	Switch(s.ID+"-switch", val, label, func(next bool) {
		if t.b.value(&st.cfg) == next {
			return
		}
		commitSettingsControl(st, func(cfg *config.Config) { t.b.write(cfg, next) })
	})
}

func (t toggleControl) reset(cfg *config.Config) { t.b.reset(cfg) }

// ---------------------------------------------------------------------------
// 选项
// ---------------------------------------------------------------------------

type choiceOption struct {
	Value string
	Label string
	// LabelKey 非空时标签取 locale.T(LabelKey)，随界面语言变化。
	LabelKey string
}

func (o choiceOption) text() string {
	if o.LabelKey != "" {
		return locale.T(o.LabelKey)
	}
	return o.Label
}

type choiceControl struct {
	b    bind[string]
	opts []choiceOption
	// display 非空时覆盖显示的当前值：锁定档位由启动参数决定，选择器要显示真正生效的那一档。
	display func(st *SettingsState) string
}

// choice 声明一个选项行：不超过 3 项用分段，超过用下拉。
func choice(b bind[string], opts []choiceOption) choiceControl {
	return choiceControl{b: b, opts: opts}
}

// withDisplay 覆盖显示的选中值，返回空串时仍用绑定值。
func (ch choiceControl) withDisplay(fn func(st *SettingsState) string) choiceControl {
	ch.display = fn
	return ch
}

// current 读显示的选中值。
func (ch choiceControl) current(st *SettingsState) string {
	if ch.display != nil {
		if v := ch.display(st); v != "" {
			return v
		}
	}
	return ch.b.value(&st.cfg)
}

func (ch choiceControl) render(st *SettingsState, s setting) {
	ch.renderDisabled(st, s, false)
}

func (ch choiceControl) choiceIndexAndLabel(st *SettingsState) (int, string) {
	cur := ch.current(st)
	idx := 0
	for i, opt := range ch.opts {
		if opt.Value == cur {
			idx = i
			break
		}
	}
	sel := ch.opts[idx].text()
	if cur != "" && cur != ch.opts[idx].Value {
		// 配置里是不认识的档位：不假装选中第一项，把原值写出来，状态行负责解释。
		sel = cur
	}
	return idx, sel
}

func (ch choiceControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if len(ch.opts) == 0 {
		return
	}
	labels := make([]string, len(ch.opts))
	for i, opt := range ch.opts {
		labels[i] = opt.text()
	}

	if len(ch.opts) <= 3 {
		segments := make([]Segment, len(ch.opts))
		for i, opt := range ch.opts {
			segments[i] = Segment{Label: opt.text(), Disabled: disabled}
		}
		initIdx, _ := ch.choiceIndexAndLabel(st)
		idxSig := ui.NewSignal(initIdx)
		ui.Watch(func() int {
			st.domainSignal(settingsDomainCfg).Get()
			i, _ := ch.choiceIndexAndLabel(st)
			return i
		}, func(v, _ int) {
			idxSig.Set(v)
		})
		Segmented(s.ID+"-seg", idxSig, segments, func(next int) {
			if next < 0 || next >= len(ch.opts) {
				return
			}
			value := ch.opts[next].Value
			if ch.current(st) == value {
				return
			}
			commitSettingsControl(st, func(cfg *config.Config) { ch.b.write(cfg, value) })
		}).Label(s.Title)
		return
	}

	_, initSel := ch.choiceIndexAndLabel(st)
	selSig := ui.NewSignal(initSel)
	ui.Watch(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		_, label := ch.choiceIndexAndLabel(st)
		return label
	}, func(v, _ string) {
		selSig.Set(v)
	})
	ui.Select(selSig, labels).Key(s.ID+"-select").
		Label(s.Title).
		Style(style.Width(160), style.MinWidth(96), style.MaxWidth(160), style.Height(RowHeight)).
		Disabled(disabled)
	mounted := false
	ui.Watch(selSig.Get, func(sel, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if disabled {
			return
		}
		for _, opt := range ch.opts {
			if opt.text() == sel {
				next := opt.Value
				if ch.current(st) != next {
					commitSettingsControl(st, func(cfg *config.Config) { ch.b.write(cfg, next) })
				}
				return
			}
		}
	})
}

func (ch choiceControl) reset(cfg *config.Config) { ch.b.reset(cfg) }

// ---------------------------------------------------------------------------
// 数值
// ---------------------------------------------------------------------------

func settingsSlider(key string, value *ui.Signal[float64], min, max float64, label string, onChange func(float64)) ui.Element {
	el := ui.StepSlider(value, min, max, 1).Key(key).Style(style.Width(settingsPreviewTileW * 2)).Label(label)
	if onChange != nil {
		mounted := false
		ui.Watch(value.Get, func(v, _ float64) {
			if mounted {
				onChange(v)
			}
			mounted = true
		})
	}
	return el
}

type numberControl struct {
	b        bind[int]
	unit     string
	min, max int
	display  func(int) int
	step     int
}

// number 声明一个数值行：输入框加单位后缀，默认值作占位。
func number(b bind[int], unit string, minV, maxV int) numberControl {
	return numberControl{b: b, unit: unit, min: minV, max: maxV}
}

func (n numberControl) render(st *SettingsState, s setting) {
	n.renderDisabled(st, s, false)
}

func (n numberControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if disabled {
		st.clearNumberDraft(s.ID)
		st.clearNumberError(s.ID)
	}
	initTxt, editing := st.numberDraft(s.ID)
	if disabled || !editing {
		initTxt = n.displayText(st)
	}
	txtSig := ui.NewSignal(initTxt)
	errSig := ui.NewSignal(st.numberError(s.ID))
	ui.Watch(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		if disabled {
			return n.displayText(st)
		}
		if d, ok := st.numberDraft(s.ID); ok {
			return d
		}
		return n.displayText(st)
	}, func(v, _ string) {
		txtSig.Set(v)
	})
	ui.Watch(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		return st.numberError(s.ID)
	}, func(v, _ string) {
		errSig.Set(v)
	})
	ui.Column().Key(s.ID+"-wrap").Style(style.Align(style.End), style.Gap(Space1)).Children(func() {
		ui.Row().Key(s.ID+"-value").Style(style.Align(style.Center), style.Gap(Space2)).Children(func() {
			TextField(TextFieldProps{
				Key:         s.ID + "-input",
				Value:       txtSig,
				Placeholder: strconv.Itoa(n.b.def),
				Width:       90,
				Label:       locale.T("setCoreEditLabel", "title", s.Title),
				Disabled:    func() bool { return disabled },
				OnChange: func(txt string) {
					if disabled {
						return
					}
					if txt == n.displayText(st) {
						st.clearNumberDraft(s.ID)
						return
					}
					// 还没定稿的输入只留在草稿里：中间值可能是「90」这种区间内但不完整的值，
					// 边打边写会把用户还在敲的数字当成结果。
					st.clearNumberError(s.ID)
					errSig.Set("")
					st.setNumberDraft(s.ID, txt)
				},
				OnSubmit: func(string) {
					n.commit(st, s)
					txtSig.Set(n.displayText(st))
					errSig.Set(st.numberError(s.ID))
				},
				OnFocusChange: func(f bool) {
					if !f {
						n.commit(st, s)
						txtSig.Set(n.displayText(st))
						errSig.Set(st.numberError(s.ID))
					}
				},
			})
			if n.unit != "" {
				ui.Text(n.unit).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
			}
		})
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Text(errSig).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
		})
	})
}

// commit 在失焦或回车时定稿：区间内的值写进配置，其余丢掉输入框里的内容，
// 显示回到配置当前值——不替用户改成边界值，并记录范围校验错误供界面展示。
func (n numberControl) commit(st *SettingsState, s setting) {
	txt, ok := st.numberDraft(s.ID)
	if !ok {
		return
	}
	committed := false
	if parsed, valid := parseNumber(txt); valid {
		if n.step > 1 {
			parsed = int(math.Round(float64(parsed)/float64(n.step))) * n.step
		}
		if parsed >= n.min && parsed <= n.max {
			n.write(st, parsed)
			st.clearNumberError(s.ID)
			committed = true
		}
	}
	if !committed {
		st.setNumberError(s.ID, locale.T("setCoreNumberRangeError", "min", n.min, "max", n.max))
	}
	st.clearNumberDraft(s.ID)
	if committed && strings.TrimSpace(txt) == n.displayText(st) {
		return
	}
	// 显示要变（越界被丢弃，或写法不同，或需要展示错误提示），刷新界面让它立刻画出来。
	st.invalidate()
}

// displayText 是输入框在编辑之外显示的值。
func (n numberControl) displayText(st *SettingsState) string {
	cur := n.b.value(&st.cfg)
	if n.display != nil {
		return strconv.Itoa(n.display(cur))
	}
	if cur < n.min || cur > n.max {
		cur = n.b.def
	}
	return strconv.Itoa(cur)
}

// write 只在值真的变了时落盘，避免同一帧重复 save。
func (n numberControl) write(st *SettingsState, v int) {
	if n.b.value(&st.cfg) == v {
		return
	}
	commitSettingsControl(st, func(cfg *config.Config) { n.b.write(cfg, v) })
}

func parseNumber(txt string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(txt))
	if err != nil {
		return 0, false
	}
	return v, true
}

func (n numberControl) reset(cfg *config.Config) { n.b.reset(cfg) }

// ---------------------------------------------------------------------------
// 文本
// ---------------------------------------------------------------------------

type textControl struct {
	b              bind[string]
	placeholder    string
	placeholderKey string
}

// text 声明一个文本行，持久化走 noteTextEdit 的防抖。
func text(b bind[string], placeholder string) textControl {
	return textControl{b: b, placeholder: placeholder}
}

// textKey 声明一个文本行，占位文字取 locale.T(placeholderKey)。
func textKey(b bind[string], placeholderKey string) textControl {
	return textControl{b: b, placeholderKey: placeholderKey}
}

func (t textControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func (t textControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	val := ui.NewSignal(t.b.value(&st.cfg))
	ui.Watch(func() string { st.domainSignal(settingsDomainCfg).Get(); return t.b.value(&st.cfg) }, func(v, _ string) {
		val.Set(v)
	})
	placeholder := t.placeholder
	if t.placeholderKey != "" {
		placeholder = locale.T(t.placeholderKey)
	}
	TextField(TextFieldProps{
		Key:         s.ID + "-input",
		Value:       val,
		Placeholder: placeholder,
		Grow:        true,
		Label:       locale.T("setCoreEditLabel", "title", s.Title),
		Disabled:    func() bool { return disabled },
		OnChange: func(text string) {
			if t.b.value(&st.cfg) == text {
				return
			}
			st.mu.Lock()
			st.cfgMu.Lock()
			t.b.write(&st.cfg, text)
			st.cfgMu.Unlock()
			st.mu.Unlock()
			st.noteTextEdit()
		},
		// 回车立即落盘，不用等文本防抖到期。
		OnSubmit: func(string) {
			st.flushTextSave(true)
		},
	})
}

func (t textControl) reset(cfg *config.Config) { t.b.reset(cfg) }

// ---------------------------------------------------------------------------
// 回调控件
// ---------------------------------------------------------------------------

// toggleFuncControl 用于值不在 config 里、或写入是异步且期间要显示忙碌的开关：
// 控件只调用回调，读值、写值与 I/O 都由调用方负责；不实现 settingResettable。
type toggleFuncControl struct {
	get      func(st *SettingsState) (on bool, busy bool)
	set      func(st *SettingsState, on bool)
	disabled func(st *SettingsState) bool
}

// toggleFunc 声明一个回调式开关。
func toggleFunc(get func(st *SettingsState) (on bool, busy bool), set func(st *SettingsState, on bool)) toggleFuncControl {
	return toggleFuncControl{get: get, set: set}
}

// withDisabled 叠加额外的禁用条件；锁定仍由渲染器统一传 disabled。
func (t toggleFuncControl) withDisabled(fn func(st *SettingsState) bool) toggleFuncControl {
	t.disabled = fn
	return t
}

func (t toggleFuncControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func trackSettings(st *SettingsState) {
	if st != nil {
		st.domainSignal(settingsDomainCfg).Get()
	}
}

func (t toggleFuncControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	t.renderWithRevision(st, s, disabled, nil)
}

func (t toggleFuncControl) renderWithRevision(st *SettingsState, s setting, disabled bool, revision *ui.Signal[uint64]) {
	if t.get == nil {
		return
	}
	label := locale.T("setCoreToggleLabel", "title", s.Title)
	initOn := ui.Untrack(func() bool {
		on, _ := t.get(st)
		return on
	})
	val := ui.NewSignal(initOn)
	if st != nil {
		type switchSnapshot struct {
			on       bool
			revision uint64
		}
		ui.Watch(func() switchSnapshot {
			trackSettings(st)
			on, _ := t.get(st)
			snapshot := switchSnapshot{on: on}
			if revision != nil {
				snapshot.revision = revision.Get()
			}
			return snapshot
		}, func(v, _ switchSnapshot) {
			val.Set(v.on)
		})
	}
	isOff := func() bool {
		trackSettings(st)
		_, busy := t.get(st)
		return disabled || busy || (t.disabled != nil && t.disabled(st))
	}
	ui.Show(isOff, func() {
		SwitchDisabled(s.ID+"-switch", func() bool {
			trackSettings(st)
			on, _ := t.get(st)
			return on
		}, label)
	}, func() {
		Switch(s.ID+"-switch", val, label, func(next bool) {
			cur, _ := t.get(st)
			if cur == next {
				return
			}
			if t.set != nil {
				t.set(st, next)
			}
		})
	})
}

// choiceFuncControl 用于值不在 config 里、或写入是异步且期间要显示忙碌的选项：
// 2 到 3 项用分段，更多项用下拉，与 choiceControl 保持一致；不实现 settingResettable。
type choiceFuncControl struct {
	options      []string
	get          func(st *SettingsState) (idx int, busy bool)
	set          func(st *SettingsState, idx int)
	disabled     func(st *SettingsState) bool
	itemDisabled func(st *SettingsState, idx int) bool
	fill         bool
}

// choiceFunc 声明一个回调式选项行。
func choiceFunc(options []string, get func(st *SettingsState) (idx int, busy bool), set func(st *SettingsState, idx int)) choiceFuncControl {
	return choiceFuncControl{options: options, get: get, set: set}
}

// withItemDisabled 让单个选项不可选（例如依赖别处勾选的路由），其余选项照常可点。
// 只对分段生效，下拉不支持单项禁用。
func (ch choiceFuncControl) withItemDisabled(fn func(st *SettingsState, idx int) bool) choiceFuncControl {
	ch.itemDisabled = fn
	return ch
}

// itemOff 报告单个选项是否不可选。
func (ch choiceFuncControl) itemOff(st *SettingsState, idx int) bool {
	return ch.itemDisabled != nil && ch.itemDisabled(st, idx)
}

func (ch choiceFuncControl) render(st *SettingsState, s setting) {
	ch.renderDisabled(st, s, false)
}

func (ch choiceFuncControl) clampedIndex(st *SettingsState) (int, bool) {
	idx, busy := ch.get(st)
	if idx < 0 || idx >= len(ch.options) {
		idx = 0
	}
	return idx, busy
}

func (ch choiceFuncControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if len(ch.options) == 0 || ch.get == nil {
		return
	}
	if len(ch.options) <= 3 {
		initIdx := ui.Untrack(func() int {
			idx, _ := ch.clampedIndex(st)
			return idx
		})
		idxSig := ui.NewSignal(initIdx)
		if st != nil {
			ui.Watch(func() int {
				trackSettings(st)
				idx, _ := ch.clampedIndex(st)
				return idx
			}, func(v, _ int) {
				idxSig.Set(v)
			})
		}
		disabledKey := func() [4]bool {
			trackSettings(st)
			_, busy := ch.clampedIndex(st)
			off := disabled || busy || (ch.disabled != nil && ch.disabled(st))
			var k [4]bool
			k[0] = off
			for i := range ch.options {
				k[i+1] = off || ch.itemOff(st, i)
			}
			return k
		}
		ui.DynamicOn(disabledKey, func(k [4]bool) {
			segments := make([]Segment, len(ch.options))
			for i, opt := range ch.options {
				segments[i] = Segment{Label: opt, Disabled: k[i+1]}
			}
			apply := func(next int) {
				cur, _ := ch.clampedIndex(st)
				if cur == next {
					return
				}
				if ch.set != nil && next >= 0 && next < len(ch.options) {
					ch.set(st, next)
				}
				if after, _ := ch.clampedIndex(st); after != next {
					idxSig.Set(after)
				}
			}
			if ch.fill {
				SegmentedFill(s.ID+"-seg", idxSig, segments, apply).Label(s.Title)
				return
			}
			Segmented(s.ID+"-seg", idxSig, segments, apply).Label(s.Title)
		})
		return
	}

	initIdx := ui.Untrack(func() int {
		idx, _ := ch.clampedIndex(st)
		return idx
	})
	selSig := ui.NewSignal(ch.options[initIdx])
	if st != nil {
		ui.Watch(func() string {
			trackSettings(st)
			i, _ := ch.clampedIndex(st)
			return ch.options[i]
		}, func(v, _ string) {
			selSig.Set(v)
		})
	}
	isOff := func() bool {
		trackSettings(st)
		_, busy := ch.get(st)
		return disabled || busy || (ch.disabled != nil && ch.disabled(st))
	}
	ui.Select(selSig, ch.options).Key(s.ID+"-select").
		Label(s.Title).
		Style(style.Width(160), style.MinWidth(96), style.MaxWidth(160), style.Height(RowHeight)).
		Disabled(isOff)
	mounted := false
	ui.Watch(selSig.Get, func(sel, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if isOff() {
			return
		}
		cur, _ := ch.clampedIndex(st)
		for i, opt := range ch.options {
			if opt == sel {
				if i != cur && ch.set != nil {
					ch.set(st, i)
				}
				return
			}
		}
	})
}

// textFuncControl 用于值不在 config 里、或保存是异步且期间要显示忙碌的文本行：
// 内容变化时只调用 set，不写配置也不落盘；不实现 settingResettable。
type textFuncControl struct {
	get         func(st *SettingsState) (text string, busy bool)
	set         func(st *SettingsState, text string)
	submit      func(st *SettingsState, text string)
	placeholder string
	width       float32
	secret      bool
	disabled    func(st *SettingsState) bool
}

// settingsTextFieldWidth 是回调式文本行的默认宽度。
const settingsTextFieldWidth float32 = 220

// textFunc 声明一个回调式文本行。
func textFunc(get func(st *SettingsState) (text string, busy bool), set func(st *SettingsState, text string), placeholder string) textFuncControl {
	return textFuncControl{get: get, set: set, placeholder: placeholder}
}

// withWidth 覆盖输入框宽度。
func (t textFuncControl) withWidth(width float32) textFuncControl {
	t.width = width
	return t
}

// withSubmit 覆盖回车提交的动作；默认与 set 相同。
func (t textFuncControl) withSubmit(fn func(st *SettingsState, text string)) textFuncControl {
	t.submit = fn
	return t
}

// withSecret 把输入框改为密码样式。
func (t textFuncControl) withSecret() textFuncControl {
	t.secret = true
	return t
}

// withDisabled 叠加额外的禁用条件；锁定仍由渲染器统一传 disabled。
func (t textFuncControl) withDisabled(fn func(st *SettingsState) bool) textFuncControl {
	t.disabled = fn
	return t
}

func (t textFuncControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func (t textFuncControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if t.get == nil {
		return
	}
	initVal := ui.Untrack(func() string {
		v, _ := t.get(st)
		return v
	})
	val := ui.NewSignal(initVal)
	if st != nil {
		ui.Watch(func() string {
			trackSettings(st)
			v, _ := t.get(st)
			return v
		}, func(v, _ string) {
			val.Set(v)
		})
	}
	TextField(TextFieldProps{
		Key:         s.ID + "-input",
		Value:       val,
		Placeholder: t.placeholder,
		Width:       t.width,
		Grow:        t.width <= 0,
		Label:       locale.T("setCoreEditLabel", "title", s.Title),
		Password:    t.secret,
		Disabled: func() bool {
			trackSettings(st)
			_, busy := t.get(st)
			return disabled || busy || (t.disabled != nil && t.disabled(st))
		},
		OnChange: func(text string) {
			if cur, _ := t.get(st); cur == text {
				return
			}
			if t.set != nil {
				t.set(st, text)
			}
		},
		// 回车提交：默认与每次改动相同，调用方可用 withSubmit 换成立即生效的动作。
		OnSubmit: func(text string) {
			submit := t.submit
			if submit == nil {
				submit = t.set
			}
			if submit != nil {
				submit(st, text)
			}
		},
	})
}

// ---------------------------------------------------------------------------
// 入口
// ---------------------------------------------------------------------------

type linkControl struct {
	value func(st *SettingsState) string
	sheet string
}

// link 声明一个入口行：显示当前值加箭头，点击打开面板。
func link(value func(st *SettingsState) string, sheet string) linkControl {
	return linkControl{value: value, sheet: sheet}
}

func (l linkControl) render(st *SettingsState, s setting) {
	ui.Row().Key(s.ID+"-link-body").Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
		ui.Text(func() string { st.domainSignal(settingsDomainCfg).Get(); return l.value(st) }).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.MaxLines(1))
		ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
	})
}

func (l linkControl) renderValue(s setting, val func() string) {
	ui.Row().Key(s.ID+"-link-body").Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
		ui.Text(val).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
	})
}

// ---------------------------------------------------------------------------
// 列表
// ---------------------------------------------------------------------------

// settingListRow 是列表里的一行：ID 拼在列表前缀之后，Title 原样显示。
type settingListRow struct {
	ID    string
	Title string
}

type listControl struct {
	prefix string
	rows   func(st *SettingsState) []settingListRow
}

// list 声明一个动态列表：条目由 rows 提供，搜索索引只认前缀一条。
func list(prefix string, rows func(st *SettingsState) []settingListRow) listControl {
	return listControl{prefix: prefix, rows: rows}
}

func (l listControl) render(st *SettingsState, s setting) {
	ui.Column().Key(s.ID + "-list").Style(style.Gap(Space0)).Children(func() {
		ui.For(func() []settingListRow {
			st.domainSignal(settingsDomainCfg).Get()
			return l.rows(st)
		}, func(r settingListRow) string {
			return r.ID + "\x00" + r.Title
		}, func(r settingListRow) {
			renderSettingRow(l.prefix+r.ID, r.Title, func() {})
		})
	})
}

// ---------------------------------------------------------------------------
// 自定义
// ---------------------------------------------------------------------------

type customControl struct {
	renderFn  func(st *SettingsState)
	fullWidth bool
}

// custom 声明一行完全自定义的内容，由调用方负责绘制。
func custom(renderFn func(st *SettingsState)) customControl {
	return customControl{renderFn: renderFn}
}

func customFullWidth(renderFn func(st *SettingsState)) customControl {
	return customControl{renderFn: renderFn, fullWidth: true}
}

func (cc customControl) render(st *SettingsState, s setting) {
	if s.Title == "" {
		// 没有行标题时内容占满整行，不留一列空白去挤压右侧内容。
		row := ui.Column().Key(s.ID)
		if !cc.fullWidth {
			row.Style(style.Padding(settingsRowPadY, settingsRowPadX))
		}
		applySettingsRowFocus(row, s.ID).Children(func() {
			cc.renderFn(st)
		})
		return
	}
	if cc.fullWidth {
		// 整宽的自定义内容把标题放到上方，避免和内容挤在同一行。
		renderStackedSettingRow(s.ID, s.Title, func() { cc.renderFn(st) })
		return
	}
	renderSettingRow(s.ID, s.Title, func() { cc.renderFn(st) })
}
