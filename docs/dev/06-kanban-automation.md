# 06 看板与自动化

`internal/kanban` 管理任务、目标和验收；`internal/automation` 管理定时运行。

## 看板验收

验收规则在 `internal/kanban/acceptance.go`。验收标准标签是协议：`[命令]` 由宿主执行只读命令，`[审阅]` 阻止自动接受并要求人阅读，`[你验]` 必须询问用户。规划提示必须保留标签原文。

只有 `[命令]` 会自动执行。检查命令必须只读；不要把会改工作区或外部状态的命令放进验收条件。`[审阅]` 和 `[你验]` 不得自动通过。

任务被驳回后会回到待办状态，反馈进入后续执行上下文。变更状态流转或验收时，检查 `internal/kanban/service.go`、`internal/kanban/acceptance.go` 和 `internal/kanban/waits.go`。

## 自动化结算

`dedicated` 和 `heartbeat` 会向已有会话投递消息。投递后到实际开跑前存在空档；结算逻辑必须留出调度间隔，避免把尚未开始的任务误判为成功。

等待输入不代表运行成功。修改结算条件时检查 `internal/automation` 中的运行状态更新与 `OnRunSettled` 接线。
