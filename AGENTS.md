# AGENTS.md

## 通用

- 对话与文档用简体中文；代码、标识符、路径和命令保持原文。
- 像 Linear 官网或 Apple Notes 一样保持简单；不加标语、辅助说明和次要标签，让布局自己说明。每个决定同时改善 UX、DX 和 AX，且不破坏现有功能。
- 没有明确需求、真实报告、日志、事故或可复现失败等证据，不加臆想的场景、限制、防护、路径、测试或验收标准。本文件要求、信任边界校验、防止数据丢失的错误处理、安全，以及覆盖本次改动行为的测试不在此限。
- 不得自行 `git push` 或修改远程分支，只在当前工作副本内改动。
- 远程、网络与大范围遍历命令必须设超时或限定范围；不再需要的后台任务立即结束，回合结束前确认没有遗留。
- 日常检查用 `bash scripts/check.sh --changed`；全量检查 `bash scripts/check.sh` 只在发版前或用户要求时运行。

## Go 与协议

- 禁止 cgo；平台 API 只能用 purego、预置动态库或独立的 Swift CLI 子进程。
- 远程控制遵循 `docs/remote-control.schema.json` 的 JSON-RPC 2.0 契约。

## 桌面 UI

- UI 规则由 `internal/ui/*_guard_test.go` 与 `uirev_budget_test.go` 执行，失败信息即修复说明。
- 自绘卡片弹窗外层用 `ui.DialogBase` 或 `modalDragModal`，浮层外层用 `ui.PopoverBase` 或 `appPopover`；面板只设尺寸上限，不设外观。
- 新组件先查 CrychicUI（https://github.com/ELY-Open-Source/CrychicUI）是否有合适实现，有就复用。引入时关闭其 `sound` 包或接入 mcode 提示音配置；不用其 `overlay` 包；确认减少动效时关闭动效；变更说明写明包路径与版本。
- 状态变化要有动效，复用 `internal/ui/motion_presets.go`、`internal/ui/motion.go`、`internal/ui/tokens.go`。动效须尊重 `appearance.reduce_motion`：响应式作用域用 `reduceMotion()`，视图体与 `Draw` 内用 `reduceMotionPeek()`，开启时关闭或直接到终点。
- 显示不变时动画目标值必须不变；连续变化的值先按像素量化。
- 持续性动画在 `Draw` 回调按 `p.Now()` 算相位，用 `p.AnimationFrameRate` 请求重画；减少动效时停在静态帧。参考 `internal/ui/sidebar_bees.go` 的 `renderRunningGlyph`。
- 循环动画或持续帧请求只在状态进行时挂载或请求，结束即停止。
- 新增或改动动画时，在 headless 测试里用 `Advance` 推进到结束，断言 `FrameRequested()` 为 `false`。怀疑空闲重绘时用 `MCODE_PPROF` 抓 CPU profile。
- 新 UI 代码先读 `docs/mygo-1.0-migration.md`。
- `Signal.Set` 只在主线程调用；后台更新先在主线程取得 `ui.Current()`，再用 `c.Post` 写信号。
