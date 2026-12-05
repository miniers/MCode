# 02 会话运行内核

`internal/remote/memory_backend.go` 管理会话运行态；`internal/remote/persist.go` 接入持久化。

## 易错时序

- 会话忙时，新消息由 steer 插入当前回合，或进入后续队列。修改队列逻辑时，同时检查 `internal/remote/runtime_prompts.go` 的消息合并。
- 编排汇报和提问转交使用优先队列。改动前先读 `internal/swarm/manager.go` 的 `checkReports` 注释，确认主会话忙碌、停止和审查期间的汇报都能送达。
- 回调 Provider、driver 或 swarm 时不得持有后端锁。反向取锁会造成死锁。
- 改动 `runHarness` 时，确认 `/compact` 原样送达，并保留 `Transient` 回合的语义。
- 新增消息类型时，检查桌面时间线、Web 时间线和导出。

固定提示词由 `internal/harness/policy` 渲染。修改文案或顺序时递增 `policy.Version`。
