# 03 Provider

`internal/harness` 定义 Provider 与会话内核之间的接口；适配器位于 `internal/providers`。

新增 Provider 时，先确认原生协议能否满足权限模式、审批、提问和取消语义。没有审批协议的 CLI 不能把 `supervised` 描述成真实门禁。

事件错误类型会影响内核的恢复和提醒。映射原生错误时应保留可识别的分类。子进程要使用 `loginenv` 和 `NonInteractiveEnv`，避免 GUI 环境差异和交互等待。

新增能力时按需实现 `Steerer`、`TurnStopper` 等可选接口，并在 `internal/app` 注册。涉及模型目录、额度或配置时，分别检查 `internal/remote/models.go`、`internal/remote/quota.go` 和 `internal/config`。

Codex、omp、Command Code、credits 和 Cline 的未实现项及协议差异见各自目录的 README。
