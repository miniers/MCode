# 01 架构

`cmd/mcode`、`cmd/mcode-server` 和 `web/` 共用会话内核；应用装配层连接 UI、远程协议与业务子系统。

## 边界

- `internal/app` 负责接线。业务子系统通过接口和回调协作，避免彼此直接依赖。
- `internal/remote` 提供会话运行内核和 JSON-RPC 服务。桌面端经 `internal/app/client.go` 调用同一内核。
- `internal/ui` 与 `web/` 是两种客户端。新增两端能力时，分别检查客户端接口和 RPC 契约。
- 运行时保持纯 Go。平台 API 通过 purego、预置动态库或独立 Swift CLI 调用。

依赖边界由 `scripts/check-deps.sh` 检查。改边界前先检查该脚本和相关包的导入。
