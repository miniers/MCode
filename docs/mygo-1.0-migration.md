# mygo 1.0 迁移手册

面向在 `mygo-1.0` 分支并行处理 `// TODO(mygo 1.0):` 的迁移任务。

上游基线：`github.com/egoist/mygo` PR #2764（提交 `4b816c635fbc6a2b45648ff991cb5f25737c622f`）。视图函数 `func()` 在挂载时**只运行一次**；状态用 `*ui.Signal[T]` / `*ui.Memo[T]`，控制流用 `ui.Show` / `ui.For` / `ui.Dynamic`，样式用 `ui.Style` 与 `s "github.com/egoist/mygo/style"`，事件用 `.OnClick` 等回调，上下文改用 `ui.Current()`。上游迁移指南见 mygo 仓库 `docs-zh/ui/migration.md`（先读其「静默的变化」与「常见陷阱」）。

> 注意：`.Style` 调用现在会逐层合并到之前的样式之上（类似 `Style.With`），不再替换之前的样式。

> 说明：不要在视图 body 顶层直接调用 `sig.Get()` 后缓存成局部变量（只读一次、后续不刷新）；必须在属性闭包/信号参数、`ui.Show`/`ui.For`/`ui.Dynamic`、`ui.Watch`/`ui.Effect` 中读取，或在确实只读一次初始化时用 `sig.Peek()` / `ui.Untrack(...)`。

---

## 状态写法约定

- UI 展示的状态放进主线程持有的 `ui.Signal`（存值类型或结构体快照，不存可变结构体指针）。
- 后台 goroutine 不得直接 `Set` 信号；在启动它的处理函数中捕获 `c := ui.Current()`（或保存的窗口上下文），收尾通过 `c.Post(func() { ...Set... })` 回主线程写入，并在回调内用代数计数器（可在锁内检查）过滤过期结果。`ui.Current()` 在窗口外会直接 panic，从不返回 `nil`；可能被测试或非视图代码直接调用的函数，改用 `s.uiContext()`（可能为 `nil`，配合 `postFileManagerUI`）。
- 不得在持有互斥锁时 `Set` 信号或修改 `ui.Set`。
- 仅结构真变化时用 `ui.Dynamic`，并以单个小 `Memo` 为键，内部禁止调用 `s.track()`；文本、颜色、显隐放进 `Text`/`Style` 闭包和 `ui.Show`，列表用带稳定 key 的 `ui.For`，输入框、列表、滚动容器留在 `Dynamic` 外。
- 镜像同步状态的监听用 `watchChange`（`internal/ui/watch_change.go`），它会跳过挂载时的那次执行。

---

## 1. 条件样式

**TODO 原文**

- `// TODO(mygo 1.0): .<Method> is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state`（如 `.Background`、`.BorderColor`、`.Radius`、`.Opacity`）
- 常伴随：`// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })`

**改法规则**

- 仅随交互状态（悬停、按下、聚焦、禁用、勾选、校验失败）变化的外观，写入创建元素时的 `ui.Style` 字段：`Hover`、`Pressed`、`Focused`、`Disabled`、`Checked`、`Invalid`（均类型为 `*ui.Style`），不要再写 `if el.Hovered() { el.Background(...) }`。
- 随业务信号变化的外观，给 `.Style(...)` 传 `func() ui.Style`、`*ui.Signal[ui.Style]` 或 `*ui.Memo[ui.Style]`（`ui.StyleValue`），用 `baseStyle.With(ui.Style{...})` 合并。
- 固定样式尽量提为包级或组件初始化时的 `ui.Style` 变量；主题色优先用 `s.Palette.*` 或 `s.LightDark(light, dark)`，不要在样式里调 `c.Theme()`。

**示例**（`internal/ui/sidebar.go:1149-1151`）

```go
// Before
row := ui.Row(c.Key(key)).Radius(RowCornerRadius)
if row.Hovered() {
	row.Background(hoverBg)
}

// After
row := ui.Row().Key(key).Style(ui.Style{
	Radius: RowCornerRadius,
	Hover:  &ui.Style{Background: hoverBg},
})
```

随业务信号切换样式时：

```go
row.Style(func() ui.Style {
	if selected.Get() {
		return baseRowStyle.With(ui.Style{Background: selectedBg})
	}
	return baseRowStyle
})
```

---

## 2. 流程控制

**TODO 原文**

- `// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic`
- `// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic`
- `// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic`

**改法规则**

- 若 `if`/`for`/`switch` 只依赖组件挂载时不变的静态参数（props），保留原生控制流并删除 TODO 即可。
- 依赖可变状态的条件分支，改用 `ui.Show(cond, thenFn, otherwiseFn...)`，`cond` 支持 `bool`、`func() bool`、`*ui.Signal[bool]`、`*ui.Memo[bool]`。
- 依赖可变列表的循环，改用 `ui.For(items, keyFn, rowFn)`：`items` 为 `[]T`、`func() []T`、`*ui.Signal[[]T]` 或 `*ui.Memo[[]T]`；`keyFn` 必须返回稳定且唯一的 `comparable` key（禁止返回常量或切片元素地址）。行内可变属性放各自信号中，避免整行重建。
- 多分支 `switch` 或难以拆成 `Show`/`For` 的动态结构，用 `ui.Dynamic(func() { ... })`；保持子树尽量小，因为依赖变化会整块重挂载。

**示例**（`internal/ui/chat_header.go:131-145`）

```go
// Before
if editing {
	in := ui.TextInput(c.Key("chat-header-title-input"), &hs.editTitle).
		Placeholder(locale.T("cmpHeaderChatTitlePlaceholder")).
		AutoFocus()
}

// After
ui.Show(hs.editing, func() {
	ui.TextInput(hs.editTitle).
		Key("chat-header-title-input").
		Placeholder(locale.T("cmpHeaderChatTitlePlaceholder")).
		AutoFocus()
})
```

---

## 3. 事件轮询

**TODO 原文**

- `// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })`（若 `if` 含 `init`/`else`/`return`/`break`，后缀带 `(left as it is: the if has an init, an else, or leaves the function)`）
- `// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })`
- `// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer`
- `// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding`
- `// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })`
- `// TODO(mygo 1.0): .Chosen is not in 1.0: see docs/ui/migration.md`（兜底 TODO）

**改法规则**

- `Clicked()` → `.OnClick(func() { ... })`；`Hovered()` 交互逻辑 → `.OnHover(func(in bool) { ... })`；`Pressed()` 交互逻辑 → `.OnPress(func(down bool) { ... })` 或 `.OnPointer(func(ev ui.PointerEvent) { ... })`。
- `DoubleClicked()` / `RightClicked()` → `.OnPointer` 判断 `ev.Kind == ui.PointerPress && ev.Clicks == 2` 或 `.ContextMenu(func(m *ui.Menu) { ... })`。
- `Changed()` → 输入控件已直接更新传入的 `*ui.Signal[T]`；联动逻辑优先用 `ui.Watch(compute, apply)`（`compute` 读信号，`apply` 可写信号或调业务回调），外部纯副作用用 `ui.Effect(func() { ... })`（禁止在 `Effect` 里写信号）。
- `Chosen()` → 在 `m.Item(label)` 上链式调用 `.OnClick(func() { ... })`。
- `Submitted()` → `TextInput`/`TextArea` 改 `.OnSubmit(func() { ... })`；`List`/`Tree` 的激活事件（双击或按 Enter）改 `.OnActivate(func(item T) { ... })`。

**示例 1（菜单 `Chosen`）**（`internal/ui/git_pane_changes.go:203-206`）

```go
// Before
if m.Item(locale.T("gitFileHistory")).Chosen() {
	openGitFileHistory(ps, entry.Path)
	inspectorSelect(s, sidePaneGitID, false)
}

// After
m.Item(locale.T("gitFileHistory")).OnClick(func() {
	openGitFileHistory(ps, entry.Path)
	inspectorSelect(s, sidePaneGitID, false)
})
```

**示例 2（输入 `Changed` 与列表 `Submitted`）**（`internal/ui/settings_page_archive.go:551-556`、`internal/ui/git_pane_history.go:764-766`）

```go
// Before (Changed)
checked := picked[th.ID]
cb := ui.Checkbox(c.Key("archive-check-"+th.ID), &checked, "").Label("archive-check-" + th.ID)
if cb.Changed() {
	setArchivePicked(st, th.ID, checked)
}

// After (Changed)
checked := ui.NewSignal(picked[th.ID])
ui.Checkbox(checked, "").Key("archive-check-" + th.ID).Label("archive-check-" + th.ID)
ui.Watch(checked.Get, func(on, _ bool) {
	setArchivePicked(st, th.ID, on)
})

// Before (List.Submitted)
if list.Submitted() && h.selected >= 0 && h.selected < len(commits) {
	openGitCommitDetail(ps, commits[h.selected].SHA)
}

// After (List.OnActivate)
list.OnActivate(func(commit gitCommit) {
	openGitCommitDetail(ps, commit.SHA)
})
```

---

## 4. 动效

**TODO 原文**

- `// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition`（针对 `.Animate` / `.AnimateTo` / `.Spring`）
- `// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0`（针对 `.Transition`）
- `// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition`（针对 `.Translate` / `.Rotate` / `.Scale` / `.AnimatePose`）
- `// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md`（以及 `.Loop`、`.Keyframes`、Painter 上的 `.After`）

**改法规则**

- 属性/进出场过渡：把过渡声明放进 `ui.Style{Transition: &ui.Transition{...}, Enter: &ui.Style{...}, Exit: &ui.Style{...}}`。其中 `Transition` 控制状态与绑定变化、`Enter`/`Exit` 控制 `Show`/`For`/`Dynamic` 和浮层挂载与卸载；尽量复用 `internal/ui/motion_presets.go` 的封装。
- 数值动画：在组件初始化时**创建一次** `*ui.Animated`，通过包级函数：
  - `ui.NewAnimated(v, anim)`（手动 `.Set(target)` / `.Animate(target, anim)` / `.Jump(v)`）
  - `ui.AnimateTo(targetFn, anim)`（自动跟随信号目标）
  - `ui.Spring(targetFn, opts...)`
  - `ui.Keyframes(frames, opts...)` / `ui.Loop(period, ease)`
  在 `.Style(func() ui.Style { ... })` 中调用 `anim.Get()`，或在 `ui.Effect` 中读取并调 `el.Repaint()`。
- 持续自绘动画：在 `el.Draw(func(p *ui.Painter, r ui.Rect) { ... })` 里用 `p.Now()` 计算相位；需要逐帧重画调 `p.AnimationFrame()`，需要按较低帧率省电刷新调 `p.AnimationFrameRate(fps)`（代替已移除的 `p.After(...)`）。`Material` 内可调 `p.RepaintNext()`。注意 `Draw` 不追踪信号，外部信号变动要在 `ui.Effect` 中 `Untrack` 或读取后调用 `el.Repaint()`。
- 每帧更新信号状态可用 `ui.OnFrame(func(f ui.Frame) bool { ... })`（返回 `false` 停止；组件卸载自动清理）。

**示例 1（`Element.AnimateTo` 改包级 `ui.AnimateTo`）**（`internal/ui/root.go:86-96`）

```go
// Before
collapseTarget := float32(0)
if state.sidebarCollapsed {
	collapseTarget = 1
}
collapse := shell.AnimateTo("sidebar-collapse", collapseTarget, ui.Animation{
	Duration: animateDuration(c, sidebarSlideDuration),
	Ease:     ui.EaseOut,
})
slide := 1 - collapse
slideSettled := shell.Settled("sidebar-collapse")

// After
collapse := ui.AnimateTo(func() float32 {
	if state.sidebarCollapsed.Get() {
		return 1
	}
	return 0
}, ui.Animation{Duration: animateDuration(sidebarSlideDuration), Ease: ui.EaseOut})
// 读取进度用 collapse.Get()，是否落定用 collapse.Settled()
```

**示例 2（持续动画 `Painter.Now` + `AnimationFrameRate`）**（`internal/ui/sidebar_bees.go:641-652`）

```go
// Before
ui.Box(c.Key(key)).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
	const grid, period, frame = 3, 1200, 200
	reduced := reduceMotion(c)
	ms := 0
	if !reduced {
		ms = int(p.Now().UnixMilli() % period)
		p.After(time.Duration(frame-ms%frame) * time.Millisecond)
	}
	// ...
})

// After
box := ui.Box().Key(key).Style(ui.Style{Width: s.Px(size), Height: s.Px(size), NoShrink: true})
box.Draw(func(p *ui.Painter, r ui.Rect) {
	const period = 1200
	reduced := reduceMotionPeek() || p.ReduceMotion()
	ms := 0
	if !reduced {
		ms = int(p.Now().UnixMilli() % period)
		p.AnimationFrameRate(5) // 对应 200ms 步长
	}
	// ...
})
ui.Effect(func() { reduceMotion(); box.Repaint() })
```

### mcode 动效封装对照

`internal/ui/motion_presets.go` 与 `internal/ui/motion.go` 已迁到 1.0，常用封装对照如下：

| 封装（1.0 签名） | 说明与用法 |
|---|---|
| `motionCollapse() ui.Style`、`motionDialog() ui.Style`、`motionCapsule() ui.Style`、`motionFeedback() ui.Style`、`motionListItem() ui.Style`、`motionToast() ui.Style` | 替代旧的 `.Transition(motionCollapse())` 等；现在返回 `ui.Style`，用法：`.Style(ui.Style{...}.With(motionCollapse()))` |
| `motionPopover(offsetY float32) ui.Style`、`motionSidePanel(fromLeft bool) ui.Style` | 同上，用 `ui.Style{...}.With(...)` 合并 |
| `motionTransition(t ui.Transition, enter, exit *ui.Style) ui.Style` | 替代旧的 `ui.ElementTransition{... Enter/Exit: &ui.Motion{...}}`；只在构建时调用一次并用 `.With(...)` 合并 |
| `motionPressScale(pressed bool) ui.Style`、`motionHoverScale(hovered bool) ui.Style` | 在 `Style` 函数里调用，例：`btn.Style(func() ui.Style { return base.With(motionPressScale(btn.Pressed())) })` |
| `newMotionNumber() *motionNumber` + `(n *motionNumber) Play()` | 替代 `motionNumberProgress`；在组件里创建一次，变化时调 `n.Play()`；`Draw` 里读 `n.roll.Peek()`、`n.fade.Peek()`（`ui.Effect` 里读 `.Get()` 并 `Repaint`） |
| `motionEnter(index int) *ui.Animated` | 在组件里创建一次，无 `key`；在 `Style` 函数里读 `.Get()`；需要重播时重新创建或调 `Play` |
| `motionAnimateTo(target func() float32, d time.Duration, ease ui.Easing) *ui.Animated` | 替代 `e.AnimateTo(key, target, ui.Animation{...})`，用 `.Get()` 读取 |
| `motionUnfoldBody[V ui.BoolValue](key string, open V, fn func())` | `open` 可传 `*ui.Signal[bool]`、`*ui.Memo[bool]` 或 `func() bool` |
| `animateDuration(d time.Duration) time.Duration`、`staggerDelayFor(i int, step time.Duration) time.Duration` | 签名不变，只用于周期和延迟 |
| `motionLoop` | 已删除 |

注意：

- `ui.Animation{Duration: 0}` 在 1.0 表示弹簧而不是立即（不要把 `animateDuration(d)` 直接填进 `ui.Animation.Duration`，改用 `motionAnimateTo` 或预设）。
- 业务代码不要直接调 `ui.Transition` / `ui.AnimateTo`，因为只有封装服从应用内减少动效开关（引擎自身只读系统偏好）。
- `Painter` 里的持续动画按 `p.Now()` 算相位，用 `p.AnimationFrame()` 或 `p.AnimationFrameRate(fps)` 请求下一帧（`p.After` 已删除），减少动效判断用 `reduceMotionPeek() || p.ReduceMotion()`。

---

## 5. c.Key / c.Shortcut

**TODO 原文**

- `// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For`
- `// TODO(mygo 1.0): <func> no longer takes a context: give the key to the element it makes with .Key`
- `// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })`

**改法规则**

- 删掉组件和构造函数的 `c *ui.Context` 参数及 `c.Key(k)`；需要标识元素时直接在返回的 `ui.Element` 上调用 `.Key(k)`，动态列表行由 `ui.For(items, keyFn, rowFn)` 提供 key。自定义辅助函数若仅需设置内部根元素 key，可将 `c *ui.Context` 改为传 `key any`。
- 窗口级快捷键从每帧轮询 `if c.Shortcut(mods, key) { ... }` 改为组件挂载时注册 `ui.Shortcut(mods, key, func() { ... })`（组件卸载自动注销）。原先写在 `if` 外的守卫条件（如状态判断、`!ui.Current().FocusTakesText()`）移进回调函数内部。
- 局部元素的快捷键（原 `el.Shortcut(...)`）改为 `el.OnKey(func(k ui.KeyEvent) bool { ... })`，`el.Shortcut` 已不在 1.0。

**示例**（`internal/ui/controls_chip.go:127-134`、`internal/ui/root.go:198-202`）

```go
// Before (Key)
func Badge(c *ui.Context, key any, text string, tone Tone) ui.Element {
	ctx := c
	if key != nil {
		ctx = c.Key(key)
	}
	return ui.Row(ctx).Label(text)
}

// After (Key)
func Badge(key any, text string, tone Tone) ui.Element {
	el := ui.Row().Label(text)
	if key != nil {
		el.Key(key)
	}
	return el
}

// Before (Shortcut)
if !terminalFocused(state) {
	if mods, key, ok := shortcutBindingFor("command-palette"); ok && c.Shortcut(mods, key) {
		togglePalette(state)
	}
}

// After (Shortcut)
if mods, key, ok := shortcutBindingFor("command-palette"); ok {
	ui.Shortcut(mods, key, func() {
		if !terminalFocused(state) {
			togglePalette(state)
		}
	})
}
```

---

## 6. Services / Invalidate / After

**TODO 原文**

- `// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post`
- `// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context`
- （注：`c.After(d)` 在 1.0 变为 `c.After(d time.Duration, fn func()) (cancel func())`，旧的无回调写法会报参数错误）

**改法规则**

- `ui.Services` 与 `Invalidate()` 已删除。数据改变时只需修改 `*ui.Signal[T]`，引擎会自动更新绑定元素。
- 从后台 goroutine 更新界面：在组件函数或事件处理器（主线程）先保存 `c := ui.Current()`，后台任务结束后调用 `c.Post(func() { sig.Set(...) })` 回到主线程写信号。严禁在 goroutine 中调用 `ui.Current()`。
- 延时执行：`c.After(d, func() { ... })` 返回取消函数 `cancel`，可配合 `ui.OnCleanup(cancel)` 在组件卸载时取消；测试中通过 `tt.Advance(d)` 触发。

**示例**（`internal/ui/kanban_modal.go:385, 405`、`internal/ui/timeline_rows_tool.go:21-23`）

```go
// Before (Services / Invalidate)
host := c.Services()
OnDismiss: func() {
	as.chooseProjectOpen = false
	host.Invalidate()
}

// After (Post + Signal)
c := ui.Current()
// 在后台回调或异步结束时：
c.Post(func() {
	chooseProjectOpen.Set(false)
})

// Before (After)
func afterNextSecond(c *ui.Context) {
	c.After(time.Second - time.Duration(c.Now().UnixNano()%int64(time.Second)))
}

// After (After 带回调与取消)
c := ui.Current()
delay := time.Second - time.Duration(c.Now().UnixNano()%int64(time.Second))
cancel := c.After(delay, func() {
	nowSig.Set(c.Now())
})
ui.OnCleanup(cancel)
```

---

## 7. 输入控件指针

**TODO 原文**

- `// TODO(mygo 1.0): ui.<Widget> takes a signal in 1.0, not a pointer: keep <expr> in a *ui.Signal and pass it`（如 `TextInput`、`TextArea`、`Checkbox`、`Switch`、`Slider`、`Select`）
- `// TODO(mygo 1.0): .Draggable takes a *ui.Signal[ui.Point] in 1.0, not a pointer: keep <expr> in a *ui.Signal and pass it`

**改法规则**

- 将传给输入控件的字段指针（`&state.text`、`&checked`、`&val`）替换为 `*ui.Signal[T]`，并直接传入：
  - `ui.TextInput(sig *ui.Signal[string])`、`ui.TextArea(sig *ui.Signal[string])`（已有 `*ui.TextBuffer` 则用 `ui.TextInputBuffer` / `ui.TextAreaBuffer`）
  - `ui.Checkbox(sig *ui.Signal[bool], label)`、`ui.CheckboxState(sig *ui.Signal[ui.CheckState], label)`、`ui.Switch(sig *ui.Signal[bool], label)`
  - `ui.Slider(sig *ui.Signal[float64], lo, hi)`、`ui.StepSlider(sig, lo, hi, step)`、`ui.RangeSlider(loSig, hiSig, lo, hi, step)`
  - `ui.Select(sig *ui.Signal[string], options)`、`ui.Combobox(sig *ui.Signal[string], options)`
- 控件内部会在用户编辑时自动 `.Set(...)` 该信号；外部更新状态也应改用 `.Set(...)`。

**示例**（`internal/ui/automation_schedule_ui.go:353, 358-360`）

```go
// Before
ui.TextInput(c.Key("automation-interval-input"), &as.intervalInput).Label(locale.T("swmAutoIntervalA11y")).Width(110)
unitLabel := automationIntervalUnitLabel(as.intervalUnit)
if ui.Select(c.Key("automation-interval-unit"), &unitLabel, []string{...}).MinWidth(100).Changed() {
	as.intervalUnit = automationIntervalUnitKey(unitLabel)
}

// After
ui.TextInput(as.intervalInput).Key("automation-interval-input").Label(locale.T("swmAutoIntervalA11y")).Style(ui.Style{Width: 110})
unitLabel := ui.NewSignal(automationIntervalUnitLabel(as.intervalUnit.Peek()))
ui.Select(unitLabel, []string{...}).Key("automation-interval-unit").Style(ui.Style{MinWidth: 100})
ui.Watch(unitLabel.Get, func(label, _ string) {
	as.intervalUnit.Set(automationIntervalUnitKey(label))
})
```

---

## 8. ListState / ScrollState / Local

**TODO 原文**

- `// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]`
- `// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)`
- `// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup`
- 关联旧 API：`// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)`、`// TODO(mygo 1.0): OnUnmount is gone: call ui.OnCleanup(fn) in the component`

**改法规则**

- `ui.ListState` 删除：直接构造 `ui.List(items, keyFn, func(item T, r ui.ListRow) { ... })`。单选传 `.Select(sel *ui.Signal[K])`，多选传 `.SelectMany(set *ui.Set[K])`（`ui.NewSet[K]()`）。行内通过 `r.Selected()`、`r.Index()`、`r.Element()` 访问选中态和元素。
- `ui.ScrollState` 改用 `st := ui.NewScrollState()` 创建，再用 `.TrackScroll(st)` 绑定到 `ScrollView` / `List` / `GridView`；读取偏移用 `st.X()`、`st.Y()`、`st.MaxX()`、`st.MaxY()`、`st.Scrolling()`，编程滚动用 `st.ScrollTo(x, y, anim...)`（滚动到末尾用 `math.MaxFloat32`）。
- `ui.Local` 删除：组件函数只跑一次，局部变量和 `ui.NewSignal(...)` 在组件生命周期内持久存在；释放逻辑用 `ui.OnCleanup(func() { ... })`。若需拿到原生节点调用 `Focus()`、`Bounds()` 等，直接 `var el ui.Element` 配合 `.Ref(&el)`（替代 `ui.Handle`）。

**示例**（`internal/ui/git_pane_history.go:71, 761-763`、`internal/ui/attachment_preview.go:127, 552`、`internal/ui/composer_downloads.go:217-221`）

```go
// Before (ListState + ScrollState + Local)
type gitHistoryState struct {
	list ui.ListState
}
ui.List(c.Key("git-history-list"), &h.list, len(commits), func(i int) { ... })
st.bodyScroll = ui.ScrollState{}
localExpanded := ui.Local(panel, "composer-downloads-expanded", func() bool { return true })

// After
selectedSHA := ui.NewSignal("")
ui.List(commitsSig, func(it gitCommit) string { return it.SHA }, func(it gitCommit, r ui.ListRow) {
	// ...
}).Key("git-history-list").Select(selectedSHA)

st.bodyScroll = ui.NewScrollState()
ui.ScrollView().TrackScroll(st.bodyScroll)
// 滚到底部：st.bodyScroll.ScrollTo(0, math.MaxFloat32)

localExpanded := ui.NewSignal(true)
```

---

## 9. 包级 atomic/map 状态改信号（以 `internal/ui/theme.go` 的 `activeTheme` 为例）

**TODO 原文**

- 若 handler 修改包级状态，会产生：`// TODO(mygo 1.0): this handler changes <expr>, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function`
- 即使 `migrate-ui` 未标 TODO，视图直接读取 `atomic.Load` / `sync.Map` 也会在 1.0 下只读一次而不再刷新（且违反 `AGENTS.md` 第 12 条）。

**改法规则**

- 能由 1.0 主题系统接管的调色板颜色，应通过 `c.SetTheme(...)` / `c.SetThemes(light, dark)` 配合 `s.Palette.*` 和 `s.LightDark(...)` 在绘制阶段自动响应，不必用信号驱动。
- 业务视图仍需读取并响应变化的包级共享状态（如 `internal/ui/theme.go:300` 的 `activeTheme`、`themeDark`）：
  1. 用 `*ui.Signal[T]`（结构体/指针/切片需自定义比较时用 `ui.NewSignalFunc`）替代 `atomic.Pointer` / `atomic.Bool` / `sync.Map` 供 UI 读取。
  2. 非 UI 线程或无上下文的全局写入点（如配置热加载回调）更新信号时，必须通过登记的窗口 `*ui.Context` 调用 `c.Post(func() { sig.Set(next) })`（多窗口需分别向各窗口 `Post`；或由全局只读快照配合窗口级本地信号，在各窗口 `Post` 中同步）。
  3. 组件里只在 `.Style(func() ui.Style { ... })`、`ui.Watch`、`ui.Effect` 等响应式函数内调用 `sig.Get()`。

**示例**（`internal/ui/theme.go:300-301, 369, 483-492`）

```go
// Before
var activeTheme atomic.Pointer[resolvedTheme]
var themeDark atomic.Bool

func setActiveTheme(cfg config.AppearanceConfig) {
	// ...
	activeTheme.Store(next)
}

func paletteOf(c *ui.Context) themePalette {
	theme := activeTheme.Load()
	if theme.fixed != nil {
		return *theme.fixed
	}
	if isDark(c) {
		return theme.dark
	}
	return theme.light
}

// After
var activeThemeSig = ui.NewSignal[*resolvedTheme](initialResolvedTheme())

// 由主线程或通过已注册窗口的 c.Post(...) 调用
func applyActiveThemeOnUIThread(next *resolvedTheme) {
	activeThemeSig.Set(next)
}

// 必须在 .Style(func() ui.Style { ... }) 或 Memo/Effect 等绑定作用域内调用
func paletteCurrent() themePalette {
	theme := activeThemeSig.Get()
	if theme.fixed != nil {
		return *theme.fixed
	}
	if ui.Current().Theme().Dark {
		return theme.dark
	}
	return theme.light
}
```

### mcode 主题

`internal/ui/theme.go` 已按「信号 + 原子镜像」迁移：

- **读写函数**：
  - `activeThemeSig`（`*ui.Signal[*resolvedTheme]`）为响应式信号，`activeThemeNow`（`atomic.Pointer[resolvedTheme]`）为同一值的原子镜像，`themeHost`（`atomic.Pointer[ui.Context]`）保存最近窗口上下文。
  - `activeTheme() *resolvedTheme` 调 `activeThemeSig.Get()`，为追踪读，只在 `.Style(func() ui.Style { ... })`、`ui.Effect`、`ui.Watch` 内调用，不要在视图体直接读。
  - `activeThemePeek() *resolvedTheme` 调 `activeThemeNow.Load()`，为非追踪读，`Draw` 回调和后台线程均可调用。
  - `setActiveTheme(cfg config.AppearanceConfig)` 内部会先更新原子镜像 `activeThemeNow.Store(next)`，再通过 `themeHost` 的 `c.Post(...)` 切回主线程写入 `storeReduceMotion` 与 `activeThemeSig.Set(next)`（无窗口时直接写入），因此调用方可在任何线程调用。
- **主题色追踪读**：`ThemeSurface*` 等主题色访问函数内部通过 `paletteOf()` 调 `activeTheme()`，属于追踪读。只有放在 `.Style(func() ui.Style { ... })`、Text 函数或 `ui.Effect` 里调用，切换主题时才会更新；若写在视图体顶层，只在构建时取一次：
  ```go
  ui.Box().Style(func() ui.Style { return ui.Style{Background: ThemeSurfaceCard()} })
  ```
- **颜色过渡**：`themeColor(_ any, target s.Color) s.Color` 已改为直接返回目标色，不再按 key 做颜色过渡。需要平滑切换的元素，在自己的 `Style` 上合并 motion 预设（如 `motionFeedback()`）的 `Transition`：
  ```go
  ui.Box().Style(func() ui.Style { return ui.Style{Background: ThemeSurfaceCard()}.With(motionFeedback()) })
  ```

---

## 10. 零值歧义

**TODO 原文**

- `// TODO(mygo 1.0): a <Field> of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own <Field> stays`（如 `Gap`、`Radius`、`BorderWidth`、`Opacity`）

**改法规则**

- `ui.Style` 中每个字段的 Go 零值统一代表「未设置」，`Style.With` 合并时会被底座样式保留。因此 `mygo vet` 也会拒绝在 `ui.Style` 中写字面量 `0`。
- 若容器本身默认就是 0（如普通 `Box`/`Column` 的 `Gap: 0`、`Radius: 0`），直接删除该字段即可。
- 若确实需要**显式设为 0**（覆盖组件或底座的默认非零值），必须使用 `style` 包提供的显式零值哨兵：
  - 长度（`Width`、`Height`、`MinWidth`、`MaxWidth`、`Top`、`Left` 等）：`s.Px(0)`
  - 边距与分边边框（`Padding`、`Margin`、`Borders`）：`s.Pad(0)`
  - 透明度（`Opacity`）：`s.Frac(0)`
  - 圆角（需把有默认圆角的控件改为直角）：`Corners: s.Round(0)`（不能写 `Radius: 0`）
  - 透明色（`Background`、`BorderColor`、`TextColor`）：`s.Transparent`（不能写 `ui.Color{}` / `style.Color{}`）
  - 清除变换（`Pose`）：`s.Pose{Scale: 1}`
  - 清除默认边框：用 `Borders: s.Pad(0)` 或无外观 `*Base` 组件（`ButtonBase` 等），不要写 `BorderWidth: 0`。

**示例**（`internal/ui/kanban_modal.go:53`、`internal/ui/file_manager_tree.go:1666`）

```go
// Before
panel.Label("kanban-modal-panel").Width(width).Height(height).Padding(0).Gap(0)
treeEl.Radius(RadiusXS).BorderWidth(1.5).BorderColor(ui.Color{})

// After
panel.Label("kanban-modal-panel").Style(ui.Style{
	Width:   s.Px(width),
	Height:  s.Px(height),
	Padding: s.Pad(0), // DialogBase 默认无 Gap，直接省略 Gap
})
treeEl.Style(ui.Style{
	Radius:      RadiusXS,
	BorderWidth: 1.5,
	BorderColor: s.Transparent,
})
```

---

## 11. 浮层

**TODO 原文**

- `// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })`
- `// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal`
- 传入 `*bool` 指针的 `DialogBase` / `PopoverBase` / `Popover` 会产生参数类型或 `*ui.Signal[bool]` 编译错误。

**改法规则**

- `ui.Modal` 已删除，弹窗改用 `ui.Dialog(open, fn)` 或无外观底座 `ui.DialogBase(open, func(backdrop, panel ui.Element) { ... })`（见第 13 节 mcode 约定）。`open` 改为 `*ui.Signal[bool]`，移除 `c *ui.Context` 参数。
- `ui.PopoverBase(anchor, open, func(panel ui.Element) { ... }, place...)` 和 `ui.Popover(anchor, open, fn, place...)` 同样接受 `open *ui.Signal[bool]`；位置通过可变参数 `ui.Placement{Side: ..., Offset: ...}` 传入（不用在回调里再调 `AttachTo`）。点击外部或按 Esc 时框架自动 `open.Set(false)`，点锚点也由框架协调不会触发“先关后开”。
- 浮层面板内容仅在 `open` 为 true 时挂载、关闭时销毁；不要在浮层回调内部手写 `if !open { return }`，清理逻辑用 `ui.OnCleanup` 或 `ui.Watch(open.Get, ...)`。
- 其他浮层同步改传 `*ui.Signal[bool]`：`ui.AlertDialog`、`ui.MenuBase`、`ui.ContextMenuBase`、`ui.SelectBaseOpen`。

**示例**（`internal/ui/modal_drag.go:83-94`、`internal/ui/controls_popover.go:139-149`）

```go
// Before (DialogBase)
func modalDragModal(c *ui.Context, key string, open *bool, fn func()) {
	if open == nil || !*open {
		modalDragReset(key)
		return
	}
	modalDragPanel(c, key, ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.Color{}.Alpha(ScrimOpacity))
		winW, winH := c.Size()
		panel.MaxWidth(winW - modalDragPanelInset).MaxHeight(winH - modalDragPanelInset)
		fn()
	}))
}

// After (DialogBase)
func modalDragModal(key string, open *ui.Signal[bool], fn func()) {
	if open == nil {
		return
	}
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			modalDragReset(key)
		}
	})
	size := ui.Current().Size()
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(ui.Style{Background: s.RGBA(0, 0, 0, ScrimOpacity)})
		panel.Style(func() ui.Style {
			sz := size.Get()
			return ui.Style{
				MaxWidth:  s.Px(max(0, sz.Width-modalDragPanelInset)),
				MaxHeight: s.Px(max(0, sz.Height-modalDragPanelInset)),
			}
		})
		modalDragPanel(key, panel)
		fn()
	})
}
```

### mcode 浮层封装对照

`internal/ui/popover.go`、`internal/ui/controls_popover.go` 与 `internal/ui/modal_drag.go` 已迁到 1.0：

- **调用方状态改信号**：调用方的 `open bool` 字段改为 `*ui.Signal[bool]`，创建用 `ui.NewSignal(false)`，追踪读用 `.Get()`、非追踪读用 `.Peek()`，写入用 `.Set(...)`，关闭调 `open.Set(false)`。
- **浮层封装签名**：
  - `appPopover(anchor ui.Element, open *ui.Signal[bool], onDismiss func(), fn func())`、`appPopoverAbove(anchor ui.Element, open *ui.Signal[bool], onDismiss func(), fn func())`：`open` 为信号，无返回值。
  - `anchoredPopover(anchor ui.Element, p anchoredPopoverProps, content func(ui.Element))`（`anchoredPopoverProps{Key, Open: sig, Align, ...}`）与 `PopoverCard(anchor ui.Element, p PopoverProps, content func())`（`PopoverProps{Open: sig, ...}`）：无返回值。
  - `anchoredMenu(key string, trigger ui.Element, open *ui.Signal[bool], onDismiss func(), minWidth, maxWidth, maxHeight float32, children func())`。
  - `togglePopoverOpen(open *ui.Signal[bool]) bool`。
  - `popoverRiseOffset(align PopoverAlign) float32`。
- **弹窗拖拽与缩放**：
  - `modalDragModal(key string, open *ui.Signal[bool], fn func())`：关闭时自动重置拖动状态。
  - `modalDragPanel(key string, panel ui.Element, style func() ui.Style)`：第三个参数可为 `nil`；面板自己的样式必须放进该函数中，不要再单独调 `panel.Style`（会覆盖拖动位移）。
  - `modalDragHandle(key string, handle ui.Element) ui.Element`：不再设置光标，调用方把 `modalDragHandleStyle` 并进标题行的 `Style`。
  - `modalResizeSize` / `modalResizeUserHeight`：内部读取尺寸信号，必须在 `.Style(func() ui.Style { ... })` 函数里调用。
- **已删除**：`markPopoverOpen`（调用处直接删掉）、`markPopoverAnchorDismissed`。
- **行为变化**：
  - `BaseStyle` 会重置元素此前设置的 `.Style`：`popoverCard(ui.Column().Key(k).Style(X)).Style(Y)` 要改成 `popoverCard(ui.Column().Key(k)).Style(X.With(Y))`。
  - `OnDismiss` 现在在 `open` 由开变关时都会触发（包括调用方自己关闭），回调要幂等。
  - 1.0 没有 `Dismissed()`，靠返回值判断关闭的调用方改用 `OnDismiss` 或 `ui.Watch`。
  - `DialogBase` 遮罩没有自带居中，直接用 `DialogBase` 时要自己加上 `Align: s.Center`、`Justify: s.Center`。

---

## 12. 测试

**TODO 原文**

- `mygo vet` 默认跳过 `_test.go`，但 `mygo migrate-ui` 会移除 `c *ui.Context` 并留下类似：`// TODO(mygo 1.0): .FramePending is not in 1.0: see docs/ui/migration.md` 等遗留标记。

**改法规则**

- `ui.NewTester(view func(), width, height float32)` 与 `ui.NewTesterWith(view func(), width, height float32, o ui.TesterOptions)`：
  - `view` 闭包去掉 `c *ui.Context` 参数；
  - `width`、`height` 改为 `float32`（去掉不必要的 `int(...)` 转换）。
- `tt.FramePending()` 改为 `tt.FrameRequested()`（是否还有动画或帧循环在跑可用 `tt.Animating()`）。
- 测试系统级减少动效时，直接设置 `ui.TesterOptions{ReduceMotion: true}` 或调用 `tt.SetReduceMotion(true)`；测试其他桌面偏好（`Accent`、`HighContrast`、`TextScale`）仍使用 `TesterOptions.Preferences` 或 `tt.SetPreferences(...)`。
- 交互测试结束时断言 `len(tt.Untracked()) == 0` 和 `len(tt.OwnedWrites()) == 0`，时间推进统一用 `tt.Advance(d)`。

**示例**（`internal/ui/motion_system_test.go:25-32`）

```go
// Before
tester := ui.NewTesterWith(func(c *ui.Context) {
	phase = motionLoop(c, ui.Box(c.Key("loop")), "phase", tc.period, ui.Linear)
}, 100, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: tc.reduced}})
tester.Frame()
if tester.FramePending() != tc.active {
	t.Fatalf("待处理帧 = %v，期望 %v", tester.FramePending(), tc.active)
}

// After
var loop *ui.Animated
tester := ui.NewTesterWith(func() {
	loop = ui.Loop(tc.period, ui.Linear)
}, 100, 100, ui.TesterOptions{ReduceMotion: tc.reduced})
tester.Frame()
if tester.FrameRequested() != tc.active {
	t.Fatalf("待处理帧 = %v，期望 %v", tester.FrameRequested(), tc.active)
}
_ = loop
```

---

## 13. mcode 约定

1. **减少动效开关（`reduceMotion`）**：
   - `internal/ui/motion.go` 中 `appReduceMotion` 是 `*ui.Signal[bool]`，另有 `appReduceMotionNow`（`atomic.Bool`）作为镜像；应用有意不读系统偏好（见 `internal/ui/motion_test.go:17-30`）。
   - 写入必须在主线程调用 `storeReduceMotion(on bool)`（同步更新 `appReduceMotionNow` 和 `appReduceMotion`）。
   - `reduceMotion() bool` 执行追踪读，只在 `Style` 函数 / `ui.Effect` / `ui.Watch` 里使用；`reduceMotionPeek() bool` 不追踪读，在视图体、`Draw`、后台线程中使用。
   - 测试里的 `appReduceMotion.Store` / `Swap` / `Load` 要改成 `storeReduceMotion` / `reduceMotionPeek`。
2. **动效封装继续走 `internal/ui/motion_presets.go`**：
   - 业务代码不得散写裸 `&ui.Transition{...}`、`ui.Animation{...}` 或重复动画参数，继续统一调用 `internal/ui/motion_presets.go` 与 `internal/ui/motion.go` 提供的 preset 和时长/曲线 token。
3. **弹窗与浮层外层继续用 `DialogBase` / `PopoverBase`**：
   - 遵守 `AGENTS.md` 第 8 条：自绘卡片弹窗与浮层外层必须使用 `ui.DialogBase`（含 `modalDragModal`）和 `ui.PopoverBase`（含 `appPopover` / `anchoredPopover`），面板只设尺寸上限、不设外观。禁止使用 `ui.Popover` 或已删除的 `ui.Modal`。
4. **单文件验收命令**：
   - 整包未完全迁移前，各 bee 改完自己负责的文件后，运行以下命令检查（错误数为 0 即通过；该脚本由迁移计划第 1 步新增）：
     ```bash
     bash scripts/mygo1-errors.sh <文件...>
     ```
5. **清理 TODO 注释**：
   - 每完成一个文件（或一处调用）的迁移，必须删除对应已解决的 `// TODO(mygo 1.0): ...` 注释；不允许留着失效的 TODO 合并。

---

## 14. 试点踩坑

1. **`ui.Watch` 挂载即执行一次**：
   - `ui.Watch` 在挂载时会立即执行一次 `compute` 与 `apply`，业务回调（如 `OnEffort`）需要用首帧标志跳过首次调用（参考 `internal/ui/effort_slider.go`）。
2. **`ui.SliderBase` 离散吸附**：
   - `ui.SliderBase` 的 `OnPointer` 不按 `.Step` 吸附，`OnKey` 固定步长 `(hi-lo)/20`，`.Step` 只写无障碍属性；离散滑块要自己设 `OnPointer` 和 `OnKey`（参考 `internal/ui/effort_slider.go`）。
3. **Tree / Outline 迁移**：
   - `ui.OutlineState`、`ui.Selection`、`ui.Outline` 改为 `ui.TreeBase` + `*ui.Set[K]`（展开集）+ `*ui.Signal[K]`（选中；多选另配 `*ui.Set[K]`），参考 `internal/ui/file_manager_tree.go`。
   - 非响应式或加锁路径用 `PeekHas` / `PeekLen` / `PeekKeys`（不要在非追踪路径调 `Has` 等追踪方法）。
4. **`style.Auto` 边距常量**：
   - `migrate-ui` 生成的 `style.Pad(style.Auto)` 要改为 `style.AutoMargin`。
5. **绘图与文本 API 变化**：
   - `Painter.TextLayout` 改 `Painter.Text` / `Painter.TextColored`。
   - `Painter.Stroke` 改 `Painter.Border`，参数顺序由 `(radius, width)` 变为 `(width, radius)`（`func (p *Painter) Border(r Rect, c style.Color, width, radius float32)`）。
   - `text.Layout.Size()` 改为字段 `Width` / `Height`。
   - `ShapeText` 第二个参数改为 `ui.Style`。
6. **链式类型退化**：
   - 在 `*ui.TreeElement` 等具体类型上先调 `.Key(...)` 会返回通用的 `ui.Element`；类型专属方法（如 `.Expanded`）必须在 `.Key` 之前调用。
7. **依赖未迁移文件时的临时适配**：
   - 依赖未迁移文件时，按对方当前签名做最小临时适配，并留注释 `// TODO(mygo 1.0): 等待 <文件> 迁移`；待对方迁移后，由负责该文件的批次一并清理这些 TODO（可用 `grep -rn '等待 <文件名> 迁移' internal/ui` 排查）。

---

## 15. 状态刷新桥接（uiRev）

本节已废弃，新代码不得调用 `track()` 或新增 `uiRev`；现存用法按第 16 节迁移，`TestUIRevBudget` 全部清零后删除 `ui_rev.go` 与 `invalidate()`。

`chatState` 与 `SettingsState` 是由后台 goroutine 加锁修改的大结构体，不拆成细粒度信号。`internal/ui/ui_rev.go` 的 `uiRev` 给每个状态一个「修订号信号」，把旧的 immediate 模式 `invalidate()` 桥接到 1.0（粗粒度，过渡用）。

**规则**

- `s.invalidate()` 照常调用，任意 goroutine、持有 `s.mu` 时也可调用：它只递增原子计数，并把 `Set` 用 `ui.Context.Post` 投递到主线程（连续的调用合并为一次投递）。
- 视图里依赖 `chatState` / `SettingsState` 可变字段的区域，写成 `ui.Dynamic(func() { s.track(); ... })`；只影响文字或颜色时，在 `Style` / `Text` 函数里先调 `s.track()`，不必重建元素。
- `track()` 只在 `ui.Dynamic` / `Style` / `Text` / `Effect` / `Watch` 内调用；在视图顶层调用什么也订阅不到。
- Dynamic 区域要尽量小：输入框、滚动容器等有本地状态的元素放在 Dynamic 之外，重建会丢焦点和滚动位置。需要随状态变化的子区域，才单独包一层 Dynamic。
- 窗口首次渲染时绑定上下文：`s.bindUIContext(ui.Current())`（`chatState.init()` 已做；子窗口与嵌入的子状态自行绑定）。需要窗口句柄的比较用 `s.uiContext()`（原 `uiServices() == host`）。未绑定时 `invalidate()` 只递增计数。
- 修订号信号在全局信号图上，不属于某个窗口：同一个状态可被多个窗口的视图同时 `track()`。投递用 `Post`，窗口关闭后该窗口的 `Post` 会被静默丢弃，所以 `uiRev` 向最近绑定的最多 8 个上下文都投递（重复 `Set` 同一修订号会被相等判断吞掉）。
- `SettingsState.navSearch` 这类给输入控件用的字段仍按第 7 节改成 `*ui.Signal[T]`；信号只在主线程 `Set`，且不要在持有业务锁时 `Set`（订阅它的 Dynamic 会同步重跑并再取该锁）。

**示例**（`internal/ui/settings.go` 的设置导航）

```go
// Before：每帧重算，侧栏当前页、搜索结果随 invalidate 自动更新
func renderSettingsNav(st *SettingsState) {
	visible, hitsByPage := ... // 读 st.navSearch、st.currentPage
	ui.ScrollView().Children(func() {
		for _, item := range visible {
			renderSettingsNavItem(st, item, hitsByPage[item.id])
		}
	})
}

// After：搜索框与滚动容器在 Dynamic 之外；只有导航行随修订号与搜索词重建
func renderSettingsNav(st *SettingsState) {
	SearchField(TextFieldProps{Value: st.navSearch /* *ui.Signal[string] */, ...})
	ui.ScrollView().Children(func() {
		ui.Dynamic(func() {
			visible, hitsByPage := settingsNavVisible(st) // 内部先调 st.track()，并读 st.navSearch.Get()
			for _, item := range visible {
				renderSettingsNavItem(st, item, hitsByPage[item.id])
			}
		})
	})
}

// 只影响文字时：不重建元素
ui.Text(func() string { st.track(); return st.configWarning })
```

后台代码保持不变：

```go
s.mu.Lock()
s.threads = threads
s.mu.Unlock()
s.invalidate() // bump 修订号 → Post → 主线程 Set → 订阅了 track() 的区域更新
```

---

## 16. 原生信号迁移（替换 uiRev）

### 做法（每个模块）

1. **定义只读快照**：后台加锁修改的业务字段保持不变；为本模块界面需要的数据定义值类型快照 `xView`，字段全可比较时用 `ui.NewSignal`，含切片或 map 时用 `ui.NewSignalFunc(v, equal)`（`ui.NewMemoFunc` 同理）。
2. **加快照信号与 `publishX()`**：在模块状态上增加快照信号与 `publishX()`；在业务锁内取快照，解锁后再经 `postFileManagerUI(s, nil, func() { sig.Set(v) })`（`internal/ui/file_manager.go:260`，无窗口上下文时直接执行）回主线程写入，不得在持锁时 `Set`。
3. **写路径旁挂 `publishX()`**：在每个修改这些字段的地方，在原 `invalidate()` 旁加 `publishX()`，`invalidate()` 暂不删除。
4. **视图只读快照信号**：文字、颜色、显隐放进 `Text`/`Style`/`ui.Show`；`ui.Dynamic` 只以小的可比较 `Memo` 为键，内部不调 `track()`。
5. **清零与下调预算**：本模块文件 `track()` 清零后，在 `internal/ui/testdata/uirev_budget.txt` 中随之下调对应预算。
6. **防无关重建测试**：加一个测试验证与本模块无关的 `s.invalidate()` 不会让本模块重建（可用渲染计数钩子，参考 `internal/ui/file_manager_layout_test.go` 的 `TestFileManagerContentNotRebuiltByUnrelatedInvalidate`）。
7. **发布快照带序号**：锁内取递增序号与快照、投递回主线程后校验序号，过期就丢弃（参考 `internal/ui/inspector.go` 的 `publishInspectorTabs`）。
8. **列表拆分**：列表拆成「模式 Memo（加载/空态/列表）+ 带稳定 key 的 `ui.For`」，行内用 `ui.Show` 切换局部（参考 `internal/ui/scripts_sheet.go`）。

### 已知的坑

| 坑 | 改法 |
|---|---|
| `ui.Current()` 在窗口外 panic | 可能被测试或非视图代码调用的地方用 `s.uiContext()` |
| `ui.Watch` 挂载即执行一次，镜像同步时会形成重建循环 | 用 `internal/ui/watch_change.go` 的 `watchChange` |
| 用 `ui.Show` 包住整行/整个标签来切换形态会换掉元素，悬停、点击、双击、焦点丢失 | 元素保持不变，只替换内部一段 |
| 依赖整片重建碰巧清掉焦点或状态 | 写显式条件（如用 `FocusVisible` 代替 `FocusWithin`） |
| `Dynamic` 重建先建新树、后清旧树，旧树 `OnCleanup` 会清掉新旧树共用的对象（编辑器 `ed.c` 被置 `nil` 的事故） | `OnCleanup` 不清理共享对象 |
| `Memo`/`Text` 闭包里取业务锁，调用方持锁时同步触发会死锁（提交 `bb0c2007f`） | 不在持锁时 `Set` 信号 |
| 全量跑测试容易撞上平台时间上限 | 验收要先在主干单独测基线，跳过已知失败的用例，避免撞上平台时间上限 |
| 固定 `.Key(...)` 放在 `ui.Dynamic` 内部的元素上，重建时新旧树共存触发 `given twice` | 把固定 key 放在 `Dynamic` 外层容器上（`internal/ui/inspector_header.go` 的 `inspector-tabs`） |
| `Element.OnClick` 会覆盖 `TabsBase.Tab()` 自带的点击选中 | 自定义 `OnClick` 里自己切换选中索引 |
| mygo 1.0 的 `TabsBase` 用 `Checked` 而不是 `Selected` 报告当前标签 | 无障碍断言检查 `node.Checked` |
| `ui.Effect` 与视图体里不能 `Set` 信号（`go tool mygo vet` 拦截） | 创建信号时传初值；变化响应用 `ui.Watch` / `watchChange` |
| 视图体里直接写 `Style(ui.Style{... Theme*()/uiFont() ...})` 会在挂载期未追踪地读主题信号 | 改成 `.Style(func() ui.Style { ... })` |
| 静态 `ui.Text` 与输入框 `Label` 同名时 `tt.Find` / `tt.Focused` 先命中文字 | 输入框用独立测试 `Label`，用 `LabelledBy` 关联可见标题 |
| 用 `ui.Watch` 读 `LayoutBounds()` 算尺寸会滞后一帧（脚本面板点击落到面板外而关闭） | 用 `MinHeight` / `MaxHeight` 样式约束 |
| 测试直接写未信号化的字段不会刷新视图 | 测试调用状态方法（如 `selectThreadState`） |
| 加新函数前未查同包 `_test.go`，重名导致测试编译失败 | 先 grep 同包测试文件 |
| 去掉 `track()` 后，原来「靠全局重跑顺带触发」的副作用会停止（右栏跟随 tick 不再执行） | 迁移前列出该闭包读到的全部状态，在每个变化点发布 |
| 两个模块在同一组写入点各加一行调用会合并冲突 | 共享的写入点只调一个钩子（如 `s.afterSelectionChange()`），各模块在钩子里登记 |
| 验收命令如果只打印 grep 结果，平台会判为没跑测试 | 验收里加 `tail -3 日志` |

### 经验记录

供后续每个模块迁移后追加：

| 模块 | 可复用做法 | 坑与改法 | 来源提交 |
|---|---|---|---|
| 右栏标签区（`inspector_header.go`） | `tabsSig` + 序号发布 | `TabsBase` 用 `Checked`、`OnClick` 覆盖选中、key 放 `Dynamic` 外层 | `83ff5f36f` |
| 脚本面板（`scripts_sheet.go`） | 快照信号 + 模式 `Memo` + `ui.For` | `LayoutBounds` 滞后、`Label` 同名、测试直接写字段 | `83ff5f36f` |
| 对话区响应式副作用（`chat.go`） | 把会产生副作用的同步（看板 `watch`、转发上下文加载）拆到只按选中会话变化触发的独立 `watch` | `watchChange`/`Effect` 回调里不得 `publish` 或 `Set` 自己 key 读到的信号；`snapPub` 每次发布都会推高 `rev` 导致 `reactive.flush` 死循环（`Tester` 首帧卡死、goroutine 一直 `running`） | `5d2936048` |
| 底部悬浮区重排（`chat.go`） | 用 `postFileManagerUI` 投递，并在窗口尺寸为 0 时不再重排 | `Effect` 里不要用 `c.After(0)` 直接 `Set` 信号；`Tester.Frame` 先跑 `runTimers` 再布局，首帧 `Bounds` 为 0 时会在 `runTimers` 里无限重排 | `5d2936048` |
| 主题与减少动效上下文（`theme.go`、`motion.go`） | 在视图体里取一次 `c` 后捕获使用 | `Style`/`Text` 闭包、`Draw` 和 `Memo` 里不要调用 `ui.Current()`；全局信号可能在窗口外被 `Set`（如测试 `Cleanup` 恢复减少动效），绑定重算会 panic | `5d2936048` |
| 原生浮窗主循环隔离（`swarm_bee_floats.go`、`main_test.go`） | 浮窗代码通过 `flyoutRunOnMain` 变量注入，`TestMain` 默认替换为空桩 | headless 测试里的 `mygo.RunOnMain` 没有主循环，直接调用会永久阻塞 | `5d2936048` |
| 验收命令与基线过滤（验收规范） | 验收命令输出 `go test` 最后几行（`tail -3`），用 `-skip` 跳过基线已知失败，并用 `grep '--- PASS: 新测试名'` 确认测试确实跑了 | `-run` 匹配不到测试也会通过，必须确认 `--- PASS` 命中新测试 | `5d2936048` |
| 卡死测试堆栈排查（测试调试） | 先用 `kill -QUIT` 拿 goroutine 堆栈；若显示 `running` 但无堆栈，改用 `GOTRACEBACK=crash` 单独跑该用例 | 常规 `SIGQUIT` 看不到正在 `running` 的 goroutine 堆栈时需切 `GOTRACEBACK=crash` | `5d2936048` |

验收 UI 测试时，使用 `bash scripts/ui-accept.sh '<go test -run 正则>'` 分块运行，并跳过单独运行已失败的用例。可用 `CHUNK`、`REQUIRE` 和 `KNOWN_FILE` 调整验收范围。

### 第 3 轮经验（composer、看板、Git、设置）

- 私有修订号信号只有在它保护的状态的全部写方都发布它时才成立。迁移读点前先 grep 这块状态的所有写方（包括 automation、侧栏等跨文件写方）；只调 `s.invalidate()` 的写方会让读方停在旧值（看板停在「正在加载自动化…」）。
- 发布函数在没有绑定窗口上下文时也必须写入信号：用 `postFileManagerUI(s, nil, fn)`（有上下文 `Post`，否则直接执行）；挂载根视图时在视图体里 `c := ui.Current()` 后绑定上下文，让后台 goroutine 的发布能投递到主线程。测试里直接起的 `Tester` 往往没有绑定上下文。
- loading 置为真的那一刻也要发布，不能只在加载完成时发布，否则首帧看不到加载态。
- 承载有内部状态控件（`DiffView`、编辑器、输入框）的 `ui.Dynamic` 不要订阅频繁变化的信号（如宽度）；把依赖它的小部件放进单独的小 `Dynamic` 或 `Style` 闭包，控件 `Key` 不要带 version，否则重建会丢悬停、选择等内部状态。
- 过渡期把旧的 `invalidate()` 实现为发布全部领域信号，已迁移读方就不会因未迁移写方漏刷新；写方逐步改成只发布自己的领域。
- 不在持有 `s.mu`、`cfgMu` 等业务锁时调用会同步刷新信号的函数（例如 `setActiveTheme`），否则自锁。
- 视图体里读当前值用 `Peek`，只在 `Style`/`Text`/`ui.Show`/`Dynamic` 闭包里用 `Get` 订阅。
- 发送中与输入禁用是两个状态：`isSendingDisabled = isInputDisabled || sending`，分开发布。
- 测试按模块过滤 `tt.Untracked()` 与 `tt.OwnedWrites()`，根视图迁完后去掉过滤。
- UI 测试分组验收用 `bash scripts/ui-accept.sh '<run 正则>'`：分块逐进程运行，失败与可疑项单独重跑；`REQUIRE` 指定必须通过的测试，`KNOWN_FILE` 默认 `internal/ui/testdata/known_failures.txt`（列出主干上单独运行也失败的测试）；输出 `ui-accept pass=N order-only=M regressions=K`，有回归时退出码 1。
- 只读诊断蜂的题目要小：一次只给 4~6 个失败测试，只单独跑这些测试，不跑整组验收，限时交已有结论。
