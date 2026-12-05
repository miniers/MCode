# 07 MCP、项目 Context 与记忆

`internal/mcp` 提供内置 MCP 服务，并代理用户配置的上游服务。`internal/agentconf` 扫描 agent 配置；`internal/projctx` 管理项目文档；`internal/nmem` 与 `internal/memspace` 接入 Nowledge Mem。

## MCP 信任边界

来自仓库配置文件的 MCP 服务属于未信任服务。用户确认信任前不得执行其命令。外部 agent 可能自行读取工作目录配置并启动命令，因此必须在会话配置中强制关闭未信任服务；只在 MCode UI 隐藏服务不构成安全边界。

新增有写操作的内置工具时，检查 `internal/mcp/idempotency.go` 的幂等要求，并确认入口工具与实际内部工具使用同一套校验。

## 项目 Context 和记忆

`internal/projctx` 的文档写入使用哈希比较并交换。遇到冲突时应向调用方报告冲突，不能覆盖并发编辑。

记忆提议由用户审核后写入；用户明确要求记住的内容走直接写入路径。修改提议流程时，保持这两种来源的确认语义。
