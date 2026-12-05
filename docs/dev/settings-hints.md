# 设置项改名与用词约定

文案以 `internal/locale/messages` 为准。

## 改名建议

| 行 ID | 当前标题 | 建议标题 | 理由 |
|---|---|---|---|
| row-automation-prevent-sleep | 保持唤醒 | 自动化运行时保持唤醒 | 只在自动化运行前后生效，不是一直防睡眠 |
| row-bee-message-retention | 压缩 30 天前的子代理消息 | 自动压缩历史消息 | 还会压缩主会话的工具和思考记录 |
| row-kanban-entry-ordinary | 普通会话暴露单一入口 | 普通会话可用看板 | 「暴露单一入口」是开发用语 |
| row-agy-channel | 通道 | 连接方式 | 「通道」不说明连接的对象 |
| row-provider-balance-breakdown | 明细 | 余额明细 | 「明细」未说明对象 |
| sec-agy-routing-sink | 冷却账号 | 冷却后的账号排到最后 | 原标题容易理解为手动冷却账号 |
| row-magpie-gateway-operations | 操作 | 管理 | 行内操作是刷新和删除 |
| row-remote-push-enabled | 应用关闭时也推送 | 手机离线时推送 | 「应用」容易指桌面端 |
| row-nowledge-working-memory-budget | 工作记忆预算 | Working Memory 字数上限 | 与相邻设置的用词统一 |

## 用词约定

- 用「打开后」「关闭后」描述开关行为。
- 「会话」指一次对话；「AI」指会话里的智能体；「模型」只用于选择模型。
- 只有代码确认该设置需要重启时，才写「必须重启应用」。
- 标题已清楚表达名称、密钥、接口地址、颜色、列表或跳转项时，不补悬停说明。
