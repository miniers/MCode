# 2026-11-27 全仓审查剩余项

## 第 2 轮

- [ ] kanban：`CheckWaits` / `WakeParents` 加锁

## 第 3 轮

- [ ] UI 渲染期无锁读写（`composer_quick_replies`、`automation_shell`、`kanban_modal`、`session_stats_popover`、`steward_model_picker`、`swarm.go`、`sidebar.go` 的 `bulkPopoverProjectID`、settings backup、`composer_pr_bar` 的 `s.closed`）
- [ ] UI 设置保存失败时保留草稿或回滚（`settings_page_open_in`、`settings_page_swarm`、`settings_swarm_tiers`、`settings_page_mcp` 工具策略）
