# mygo 1.0 迁移手册

基线见 `go.mod` 中的 `github.com/egoist/mygo` 版本。视图函数在挂载时只运行一次。可变状态使用 `ui.Signal` 或 `ui.Memo`；只在响应式闭包内用 `Get()` 订阅，初始化时用 `Peek()`。`.Style` 逐层合并，而不是替换已有样式。

## 1. 条件样式

- 旧的 `.Background`、`.Radius` 等链式样式改为 `ui.Style` 字段；悬停、按下和聚焦外观分别放在 `Hover`、`Pressed`、`Focused`。
- 业务状态变化驱动的样式改为 `.Style(func() ui.Style { ... })`，用 `With` 合并底座样式。

## 2. 流程控制

- 依赖挂载后不变参数的 `if`、`for`、`switch` 可以保留。依赖可变状态的条件改为 `ui.Show`，列表改为 `ui.For` 并提供稳定且唯一的 key。
- 多分支结构可用 `ui.Dynamic`；只包需要重建的小区域，见第 15 节。

## 3. 事件轮询

- `Clicked()`、`Hovered()`、`Pressed()` 改为 `OnClick`、`OnHover`、`OnPress` 或 `OnPointer` 回调。
- `Changed()` 改为读取输入控件写入的信号；联动使用 `ui.Watch`，纯副作用使用 `ui.Effect`。`Chosen()` 改为菜单项的 `OnClick`；`Submitted()` 改为 `OnSubmit` 或列表的 `OnActivate`。
- `ui.Watch` 挂载时会执行一次；镜像同步的监听用 `watchChange`，见 `internal/ui/watch_change.go`。

## 4. 动效

- 元素上的动画和过渡改为信号驱动的样式与动画值；业务代码复用 `internal/ui/motion_presets.go`、`internal/ui/motion.go` 和 `internal/ui/tokens.go`。
- 持续自绘动画用 `Draw` 内的 `p.Now()` 计算相位，用 `p.AnimationFrameRate` 请求重画；状态结束或减少动效时停止请求。参考 `internal/ui/sidebar_bees.go` 的 `renderRunningGlyph`。
- `Draw` 不追踪信号；外部信号变化需要显式请求重绘。动画目标值在显示不变时保持不变，连续值先按像素量化。

## 5. c.Key / c.Shortcut

- `c.Key(k)` 改为元素的 `.Key(k)`；动态列表行的 key 由 `ui.For` 提供。
- `c.Shortcut` 改为挂载时注册的 `ui.Shortcut`，原来的状态守卫移入回调；局部快捷键改用 `OnKey`。

## 6. Services / Invalidate / After

- 旧的 `ui.Services` 和 `c.Invalidate` 改为信号更新。后台任务启动前在主线程取得 `c := ui.Current()`，再用 `c.Post` 回主线程调用 `Set`；窗口外调用 `ui.Current()` 会 panic。
- `c.After` 改为接收延时和回调，并返回取消函数；组件卸载时可用 `ui.OnCleanup` 取消。测试用 `Advance` 推进时间。

## 7. 输入控件指针

- 输入控件的字段指针改为 `*ui.Signal[T]`，直接传给 `ui.TextInput`、`ui.Checkbox`、`ui.Slider` 等控件。控件写入信号，外部更新也用 `Set`。
- 已有 `ui.TextBuffer` 时用对应的 buffer 控件；拖拽位置改为 `*ui.Signal[ui.Point]`。

## 8. ListState / ScrollState / Local

- `ui.ListState` 改为 `ui.List(items, keyFn, rowFn)`，单选使用信号，多选使用 `ui.Set`。
- `ui.ScrollState` 改用 `ui.NewScrollState()` 创建，用 `TrackScroll` 绑定，用 `ScrollTo` 滚动。
- `ui.Local` 改为组件内的局部变量或信号，清理用 `ui.OnCleanup`；`ui.Handle` 改为元素的 `Ref`。

## 9. 包级 atomic/map 状态改信号

- 视图直接读包级 `atomic` 或 map 不会随写入自动刷新。把需响应的值发布为 `ui.Signal`，在响应式作用域读取；后台写入经窗口上下文 `Post` 回主线程。
- `internal/ui/theme.go` 的主题状态同时提供追踪读 `activeTheme()` 和非追踪读 `activeThemePeek()`。主题色放在 `Style` 或 `Text` 闭包内读取，避免只取挂载时的值。

## 10. 零值歧义

- `ui.Style` 的 Go 零值表示未设置，合并时不会覆盖底座。默认值本来为零时省略字段；必须显式覆盖为零时使用 `s.Px(0)`、`s.Pad(0)`、`s.Frac(0)`、`s.Round(0)` 或 `s.Transparent` 等对应哨兵。

## 11. 浮层

- 弹窗和浮层的 `open *bool` 改为 `*ui.Signal[bool]`；关闭时写入 `false`，不再轮询 `Dismissed()`。
- 自绘卡片弹窗用 `ui.DialogBase` 或 `modalDragModal`，浮层用 `ui.PopoverBase` 或 `appPopover`。面板只设尺寸上限；直接使用 `DialogBase` 时自行设置遮罩居中。
- 浮层内容只在打开时挂载；清理使用 `ui.OnCleanup` 或监听关闭。`OnDismiss` 在调用方主动关闭时也会触发，回调须幂等。
- `modalDragPanel` 的面板样式传入该函数，避免覆盖拖动位移。`BaseStyle` 会重置此前样式，须在底座之后合并样式。

## 12. 测试

- `ui.NewTester` 和 `ui.NewTesterWith` 的视图闭包不再接收 `c *ui.Context`，宽高使用 `float32`。
- `FramePending()` 改为 `FrameRequested()`；用 `Advance` 推进时钟。测试减少动效可用 `ui.TesterOptions{ReduceMotion: true}`。
- 交互测试可检查 `Untracked()` 与 `OwnedWrites()`；新增或改动动画须推进到结束并确认不再请求帧。

## 13. mcode 约定

- 应用内减少动效使用 `reduceMotion()` 追踪读取，视图体、`Draw` 和后台读取用 `reduceMotionPeek()`；`storeReduceMotion` 在主线程写入。
- 动效复用项目封装；弹窗和浮层遵守 `AGENTS.md` 的桌面 UI 规则。
- 每完成一处迁移，删除对应的 `TODO(mygo 1.0)` 注释。

## 14. 试点踩坑

- `ui.Watch` 挂载时立即执行；不应触发首次业务回调时使用 `watchChange`。
- `ui.SliderBase` 的指针操作不会按 `.Step` 吸附，离散滑块须自行处理指针与按键，参考 `internal/ui/effort_slider.go`。
- 旧的 Outline 改用 `ui.TreeBase`、展开集 `ui.Set` 和选中信号；非追踪或持锁路径用 `PeekHas`、`PeekLen`、`PeekKeys`，参考 `internal/ui/file_manager_tree.go`。
- `style.Pad(style.Auto)` 改为 `style.AutoMargin`。`Painter.TextLayout` 改为 `Painter.Text` 或 `Painter.TextColored`；`Painter.Stroke` 改为 `Painter.Border`，宽度与圆角参数顺序相反。
- 具体元素先调用 `.Key` 会退化为通用 `ui.Element`；专属方法须在 `.Key` 之前调用。
- 依赖未迁移文件时按现有签名做最小适配，并标记 `TODO(mygo 1.0)`；依赖迁移后清理标记。

## 15. 状态刷新桥接（uiRev）

本节已废弃，新代码不得新增 `uiRev` 或调用 `track()`。`ui.Dynamic` 区域要小：重建会丢失焦点、滚动位置和原生视图状态。现存用法按第 16 节迁移。

## 16. 原生信号迁移（替换 uiRev）

### 做法

1. 为界面数据定义值类型快照。字段可比较时用 `ui.NewSignal`；含切片或 map 时用 `ui.NewSignalFunc` 和比较函数。
2. 在业务锁内取快照和递增序号，解锁后投递到主线程；写入前丢弃过期序号。不要持锁调用 `Set`。
3. 在所有写入点发布快照。迁移期间保留原有 `invalidate()`，避免未迁移的读取方漏刷新。
4. 文字、颜色和显隐使用 `Text`、`Style`、`ui.Show`；列表用稳定 key 的 `ui.For`；仅结构变化使用小范围 `ui.Dynamic`。
5. 文件中的 `track()` 清零后，下调 `internal/ui/testdata/uirev_budget.txt` 中的预算。测试无关状态变化不会重建该模块。

### 已知的坑和经验

- `ui.Current()` 在窗口外 panic。可能从测试或非视图代码调用的路径使用 `s.uiContext()`；后台发布可参考 `postFileManagerUI`。
- 不要在 `Style`、`Text`、`Draw` 或 `Memo` 回调里调用 `ui.Current()`；视图体内先取得上下文并捕获。
- `ui.Watch` 首次执行、监听自身读取的信号并再次写入，可能形成循环；镜像同步使用 `watchChange`，并避免在回调中写回自身依赖。
- `ui.Show` 替换整行或标签会丢失交互状态；保持元素不变，只替换内部区域。`ui.Dynamic` 重建时新旧树会共存，旧树 `OnCleanup` 不得清理新旧树共用的对象，固定 key 放在外层容器。
- 持锁 `Set` 会同步触发依赖并可能自锁；先解锁再发布。视图体内创建信号时直接传初值，变化响应使用 `ui.Watch`。
- 自定义 `OnClick` 会覆盖 `TabsBase.Tab()` 自带的选中行为；回调须自行切换。标签无障碍选中状态检查 `Checked`。
- 用 `ui.Watch` 读取 `LayoutBounds()` 计算尺寸会滞后一帧；优先使用样式约束。输入框测试 `Label` 与静态文本重名时，查找可能命中文本。
- 去掉 `track()` 前列出该区域的全部状态写入点，包括跨文件写入；加载开始和结束均须发布。测试通过状态方法修改数据，直接写未信号化字段不会刷新视图。
- 有内部状态的控件不要放在依赖频繁变化信号的 `ui.Dynamic` 中，也不要把版本号放入控件 key。
- headless 测试没有原生主循环；浮窗调用可参考 `internal/ui/swarm_bee_floats.go` 的 `flyoutRunOnMain` 注入方式。
