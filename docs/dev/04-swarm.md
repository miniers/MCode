# 04 编排

`internal/swarm` 管理派发、工作副本、合并和汇报；应用接线在 `internal/app/swarm_wiring.go`。

## 改动前必读

- bee 超时默认 60 分钟，定义在 `internal/config/config.go` 的 `DefaultSwarmBeeTimeoutMinutes`。
- bee 的 git 基线通常是启动时的 HEAD。未提交的用户改动不会自动进入 bee 任务。
- 只读限制由提示词和完成后的 `ReadOnlyViolation` 检查共同保证。不要假设子代理权限模式本身能拦截所有写操作。
- `orchestration.review_mode` 的 `ai` 和 `human` 模式会延迟整批汇报。补丁被拒或放弃后不在主工作区，返工要派新 bee。
- 合并前会检查用户工作区。冲突时必须保留用户未提交内容；改动落地逻辑前先读 `internal/swarm/automerge.go`。

## 汇报时序

`checkReports` 是本包最容易出错的部分。派发中、队列非空或仍有 bee 运行时，整批都不能汇报。审查模式下，所有审查和人工决定完成后才汇报，也不能提前触发 `OnBeesIdle` 或清空跟进队列。

主会话运行时，汇报只能排队。主会话停止后，汇报会暂扣到用户下一条消息。查询会话状态时不得持有 swarm 锁，避免反向取后端锁。

恢复逻辑不会自动合并中断的 bee。合并策略和重启恢复改动前，检查 `internal/swarm/manager.go` 与 `internal/swarm/automerge.go`。
