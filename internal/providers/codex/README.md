# Codex Provider

本包通过 `codex app-server` 接入 Codex CLI。协议基线为 codex-cli 0.165.0；方法快照和契约测试位于 `testdata/app_server_methods_0165.json` 与 `schema_contract_test.go`。

## 未确认的假设

- Codex 将 `grantRoot` 标为 `[UNSTABLE]`。当前实现读取该字段用于文件变更审批摘要；其持久生效策略未确认。
- `TurnInterruptResponse` 的 schema 是空对象。当前实现允许等待超时后继续清理子进程；超时是否影响服务端状态未确认。

## 已知限制

- `Options.CodexHome` 已支持，但 `internal/app` 构造 Harness 时没有传入该值。运行时仍使用进程环境的默认 Codex home；额度读取使用独立配置。
- 首次进入新目录时不自动修改 Codex 的信任配置，Codex 仍可能要求用户确认目录。
- 审批只支持允许或拒绝，不支持「本会话允许」。
- 未实现 `thread/revert`。上层只能重建会话上下文。
- 重试若创建新的 `threadId`，不会把新 id 回传给调用方。
- `patchUpdated` 的补丁不含 `diff --git` 头；只有审批请求路径会补头。
- `mcpServer/elicitation/request` 固定拒绝；schema 不提供多选字段，提问按单选处理。

## 协议差异

- 取消时先发 `turn/interrupt`，再等待短暂宽限期并清理进程。
- 审批等待期间由独立 goroutine 回写响应，避免阻塞通知读取。
- token 用量转成标准 `harness.EventUsage`，而不是合并为文本备注。
- 服务端未知通知只按方法名记录一次；文件变更按 item 和路径去重。

协议升级时，先用目标 CLI 导出 schema，再更新方法快照和 `schema_contract_test.go`。不要把整份 schema 放入仓库。
