# mygo 1.0 迁移计划

基线见 `go.mod` 中的 `github.com/egoist/mygo` 版本。

## 未完成步骤

- [ ] 5. 整包编译通过后运行 `go vet`、`go tool mygo vet`、`go test ./internal/ui`，修复失败；确认 `internal/app`、`cmd/mcode` 编译通过，运行 `bash scripts/check.sh --changed`。
- [ ] 7. 真机验收动效与减少动效、浮层与弹窗、快捷键、输入法、读屏、滚动和空闲 CPU（`MCODE_PPROF`）。
- [ ] 8. PR 有新提交时升级并重跑错误统计；1.0 正式发布后换成正式版本号，合回 main，解除冻结。
- [ ] 14. 将设置页、看板、审批、Git 面板和文件管理器剩余部分按预算从高到低迁移至原生信号；经验见 `docs/mygo-1.0-migration.md` 第 16 节。
- [ ] 15. 预算全为 0 后删除 `ui_rev.go`、`track()`、`invalidate()`；修复剩余失败与 panic，运行 `check.sh`。
