# omp Provider

本包将 omp 的 RPC UI 协议适配为 `harness.Harness`。

## 安全与协议差异

- omp 以 `--approval-mode yolo` 启动。实际门禁由 `mcode-gate` 扩展执行；扩展未配置时，除 `fullAccess` 外的权限模式拒绝启动。没有门禁直接运行会放行工具。
- 交互请求的新格式把题面放在帧顶层。适配器也兼容旧 `params` 包法；只解析旧格式会丢失题面。
- `select` 只能回写原始选项值。自填答案需先选择 omp 的自填项，再等待后续 `input` 请求。
- `agent_end` 不是一轮结束信号。需等携带同一 prompt id 的 `prompt_result`。
- `notice`、自动重试和扩展错误帧不会直接映射为回合失败，避免把可重试通知当成最终错误。

## 尚未实现

- 会话回退、压缩、标题生成和单个子代理取消。
- 子代理生命周期与进度事件、用量限额重置通知。
- `get_state` 的当前模型窗口未映射到 `harness.Usage.ContextWindow`。
- 工具执行的部分输出、完整编辑前后文本及退出码未完整上报。
- slash 命令列表未上报；`steer` 的实机行为仍待联调。

真实 omp 的端到端审批尚未联调。模型目录窗口已从 `omp models --json` 读取；运行时当前模型窗口仍有上述限制。
