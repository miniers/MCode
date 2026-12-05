# 09 桌面 UI

桌面界面位于 `internal/ui`。项目使用 mygo 1.0 retained 引擎：视图函数在挂载时只运行一次。新 UI 代码先读 [mygo 1.0 迁移说明](../mygo-1.0-migration.md)，不要按每帧重建界面的旧模型写代码。

改界面前先查现有组件和 `internal/ui/motion_presets.go`。状态变化要提供可见反馈；所有动效必须响应 `appearance.reduce_motion`，并在结束后停止请求帧。

`ui.Dynamic` 只包围小区域。输入框、滚动容器、列表、终端和 WebView 不得放进其中，以免重建丢失焦点或原生视图状态。

视图构建和绘制回调运行在 UI 线程。不得在其中执行文件、进程、SQLite 或配置读取，也不得对全部数据做排序。弹层打开、点击或数据变化时再计算，并按需缓存。

自绘弹窗使用 `ui.DialogBase`，自绘浮层使用 `ui.PopoverBase`。不要使用 `ui.Modal` 或 `ui.Popover`。
