# 05 总管与收件箱

`internal/frontdesk` 为总管前台提供独立消息处理和工具；接线在 `internal/app/frontdesk_wiring.go`。`internal/attention` 管理需要用户处理的提醒。

前台每条用户消息只触发一次模型调用。它可以读写任务和记忆，但合并、发布、推送远端、修改设置等动作必须交给任务执行者，并经过硬锁决策。

任务与执行会话绑定。改任务重开、等待和决策卡流程时，检查 `internal/kanban/decisions.go` 与 `internal/kanban/waits.go`，避免丢失等待状态或把旧会话拆开。

工具结果须通过 `kanban_submit_result` 的结果契约收尾。决策卡回答最终作为主会话消息处理；修改快捷键、通知或手打答卡时，保持相同语义。
