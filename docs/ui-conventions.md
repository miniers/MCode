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
11. 复用样式提为包级 `style.Of`，交互态使用 `style.Hover` 等状态样式。
12. 主题色走 `style.Palette` 或 `style.LightDark` 并用 `style.Dynamic` 响应主题切换，避免构建期静态读取。

## 测试
13. 测试使用 headless `ui.NewTester` 与虚拟时钟 `tt.Advance` 推进，不得 sleep。
14. 改动模块的主要测试必须调用 `assertReactiveClean(t, tt, "<模块文件前缀>")`，断言 `tt.Untracked()`、`tt.OwnedWrites()`、`tt.StaticEffects()`、`tt.StoreWrites()` 为空。

## 绕行
15. 为上游限制写的临时绕法必须附带 `shortcut:` 注释说明限制与清理时机（踩坑第 9 节）。
