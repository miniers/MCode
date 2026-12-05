# 开发文档

代码是实现事实来源。本目录只记录设计取舍、易错点和改动提示。

| 文档 | 必读内容 |
|---|---|
| [01-architecture.md](01-architecture.md) | 模块边界与依赖方向 |
| [02-session-runtime.md](02-session-runtime.md) | 排队、回合和汇报时序 |
| [03-providers.md](03-providers.md) | Provider 接入时的权限与事件约定 |
| [04-swarm.md](04-swarm.md) | 合并、审查和汇报时序 |
| [05-steward-attention.md](05-steward-attention.md) | 前台工具与决策边界 |
| [06-kanban-automation.md](06-kanban-automation.md) | 任务验收和自动化结算 |
| [07-mcp-context-memory.md](07-mcp-context-memory.md) | MCP 信任边界 |
| [08-remote-web.md](08-remote-web.md) | RPC 契约与 Web 构建提示 |
| [09-desktop-ui.md](09-desktop-ui.md) | mygo 1.0 界面约定 |
| [10-store-config.md](10-store-config.md) | 数据迁移与配置持久化 |
| [11-dev-guide.md](11-dev-guide.md) | 协作和开发入口 |

设置项改名与用词约定见 [settings-hints.md](settings-hints.md)。协议以 `docs/remote-control.schema.json` 为准。
