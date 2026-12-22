# 2026-11-27 全仓审查剩余项

## 第 3 轮

- [ ] `internal/ui/steward_model_picker.go`：`renderStewardComposerModel` 渲染时读 `st.cfg` 未持 `cfgMu`
- [ ] `internal/ui/swarm.go`：`resolveSwarmReportTier` 读 `st.cfg.Orchestration.Tiers` 未持 `cfgMu`
- [ ] `internal/ui/kanban_state.go`（看板弹窗渲染路径）：`kanbanConfiguredDefaultView` 持 `st.mu` 读 `st.cfg.Workbench.KanbanDefaultView`，后台 `saveSnapshot` 只持 `cfgMu` 回写
