# 08 远程协议与 Web

`internal/remote` 提供 JSON-RPC 服务和事件推送；契约以 `docs/remote-control.schema.json` 为准。Web 客户端位于 `web/`，构建产物嵌入 `internal/webassets/dist`。

新增 RPC 时，同步服务端方法、schema、生成类型和 Web 调用。不要只改服务端实现，否则客户端契约会漂移。

远程事件通过带序号的会话流传递。新增事件或改变重同步行为时，检查桌面端和 Web 端的订阅者及恢复逻辑。

Web 构建产物不会因源码变化自动更新。修改 `web/` 后，运行 `cd web && npm run build` 才会更新嵌入资源。
