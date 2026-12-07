# UI 层写法规范（mygo 1.0）

依据 mygo 源码目录（`go list -m -f '{{.Dir}}' github.com/egoist/mygo`）下的 `docs/ui/views.md`、`docs/ui/data.md`、`docs/ui/testing.md`、`docs/ui/migration.md`，以及本仓库 `docs/mygo-1.0-migration-pitfalls.md`。

## 视图
1. 视图函数只在挂载时运行一次，视图体不得直接 `.Get()` 读会变化的状态。
2. 会变化的界面状态必须使用 `ui.NewSignal` 或 `ui.NewMemo`，不得用普通 Go 字段（踩坑第 12 节）。

## 局部更新
3. 文字、显隐与单一属性使用属性绑定（如 `ui.Text(sig)` 或传函数的样式属性），不包 `ui.Dynamic`。
4. 条件切换用 `ui.Show`，列表用 `ui.For` 配稳定业务 key 或 `ui.ForStore`，按键切换子树用 `ui.DynamicOn`。
5. `ui.Dynamic` 只包最小结构切换，不得包住输入框、滚动区、列表或整个面板（踩坑第 13、14 节）。
6. `ui.Dynamic` 内不得读与该块无关的高频信号（如流式内容、秒级 tick、草稿文本、滚动位置）。

## 状态与线程
7. 派生状态用 `ui.NewMemo`，副作用同步用 `ui.Watch`。
8. 不得在视图体、`ui.Effect`、`ui.NewMemo` 或属性绑定内写信号（踩坑第 17 节）。
9. 后台 goroutine 启动前捕获 `c := ui.Current()`，再通过 `c.Post` 回主线程写信号（踩坑第 15 节）。
10. 不得在窗口外或 `ui.NewMemo` 内调用 `ui.Current()`，也不得持业务互斥锁写信号或求值 `ui.NewMemo`（踩坑第 15、16 节）。

## 样式
11. 复用样式提为包级 `style.Of`，交互态使用 `style.Hover` 等状态样式。纯视觉悬停用 `style.Hover` / `style.GroupHover` + `style.Group`，仅当悬停控制 `ui.Show`、点击守卫、自定义 `Draw`、悬停卡片定时器或命中分区时保留 `OnHover` + `Signal`。
12. 主题色与字号采用零重建单属性绑定：主题色用 `style.Palette.*`（或 `.Alpha(...)`）和 `ThemeSurfaceMain`/`ThemeHover` 等函数值；字号/尺寸用 `uiFontBind`/`sidebarFontBind`/`scaledFontBind`/`uiSizeBind`/`uiSizeLen`。禁止在生产代码中调用 `style.Dynamic`，也不得在 `.Style(...)` 内静态调用 `Theme*()` 或 `uiFont()`（由 `TestNoStyleDynamicGuard` 和 `TestNoStaticThemeReadInStyleGuard` 守卫）。
13. `style.When` 与状态包装器（`Hover`、`Pressed`、`Focused`、`FocusVisible`、`GroupHover`、`GroupFocusWithin`、`Enter`、`Exit`）仅接受 `KindPlain`/`KindState` 属性，禁止传入响应式闭包或嵌套 `style.When`；带条件的自定义主题色改放进 `style.Background(func() style.Color { ... })` 等单属性闭包。
14. `ui.ShapeText`、`cachedShapeText`、`cachedMeasureText*`、`style.Resolve`、`ui.Span` 需传常量字号（`uiFont(...)`，不能用 `*Bind`）；动态 `style.Padding(func() style.Edges { ... })` 必须返回 `style.Pad(...)`（不可返回 `style.Edges{}` 零值字面量）。
15. 高频位移与透明度动画使用 `ui.LivePose` / `ui.LiveOpacity`；列表拖拽重排插入指示器使用 `OnDragMove`。

## 测试
16. 测试使用 headless `ui.NewTester` 与虚拟时钟 `tt.Advance` 推进，不得 sleep。
17. 改动模块的主要测试必须调用 `assertReactiveClean(t, tt, "<模块文件前缀>")`，断言 `tt.Untracked()`、`tt.OwnedWrites()`、`tt.StaticEffects()`、`tt.StoreWrites()` 为空。
18. 调用 `tt.SetLocale(...)` 的测试必须在 `t.Cleanup` 复位 `tt.SetLocale("")`；独立的 `ui.NewTester` 像素对比测试若比较应用主题调色板颜色，需调用 `applyAppTheme()`。

## 绕行
19. 为上游限制写的临时绕法必须附带 `shortcut:` 注释说明限制与清理时机（踩坑第 9 节）。
