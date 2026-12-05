# Provider credits

本包读取 Provider 余额和方案额度，并统一为 `credits.Window`。

## 限制与差异

- 不支持的 Provider 返回 `ErrUnsupported`。Zai 没有余额读取路径。
- 不执行 Zai 重置卡的核销写操作。本包只读取额度。
- Cline OAuth 令牌过期时不自动刷新，也不写回令牌文件；调用方需重新登录。
- Factory 令牌不自动刷新。配置 key 优先，文件凭据只作为环境变量缺失时的后备来源。
- Factory 的额外余额展示字段没有对应的 `Window` 字段。
- 货币符号表之外的三字母货币代码按代码原文显示。

测试通过 `httptest.Server` 和录制样本模拟服务，不访问真实网络或真实 home 目录。
