# mygo 1.0 迁移计划

上游 egoist/mygo#2764 把 `ui` 改成 retained 引擎（视图只运行一次、状态用信号、无兼容层）。决定：现在基于草稿 PR 开分支迁移，main 的 `internal/ui` 冻结。

## 基线（PR 提交 `2dac40964c3530f241ecda402258b32a69148b08`）

- `mygo migrate-ui` 自动改写 675 个文件，剩 3987 条 `TODO(mygo 1.0)`（生产 3877）。
- 编译错误：生产 3552，含测试 5716（下限，`internal/app`、`cmd/mcode` 未进入类型检查）。
- TODO 分布：条件样式 1029、流程控制 891、事件轮询 704、动效 462、`c.Key`/`c.Shortcut` 323、`Services`/`Invalidate` 174、输入控件指针 111、`ListState`/`ScrollState`/`Local` 72、信号化状态 42、零值歧义 42。
- PR 删除了 `plugins/updater/native`，代码并入 `plugins/updater`（`cmd/mcode/main.go:21` 要改）。
- 当前锁定版本没有 `Signal`/`Show`/`For`/`Style`/`OnHover`，main 上无法预迁移。

## 规则

- 迁移只在 `mygo-1.0` 分支里做（主工作区直接切到该分支，不另开 worktree）；main 的 `internal/ui` 只修 bug，不加功能、不重构。
- 每周把 main 合进分支；冲突文件取 main 版本，重跑 `migrate-ui` 后按手册重写。
- 迁移中整包编译不过：bee 的验收用 `scripts/mygo1-errors.sh <文件...>`，所列文件错误数为 0 即通过。

## 步骤

- [x] 0. 从 main 新建 `mygo-1.0` 分支，主工作区切到该分支，后续 bee 都合入该分支。
- [ ] 1. 起步：go.mod 指向 PR 提交；改 `cmd/mcode` 的 updater import；跑 `go tool mygo migrate-ui -write ./internal/ui`；新增 `scripts/mygo1-errors.sh`（按文件统计 `go build -gcflags=-e` 和测试编译错误，带文件参数时有错误就退出 1）。
- [ ] 2. 迁移手册 `docs/mygo-1.0-migration.md`：每类 TODO 的改法，取自 PR 的 `docs/ui/migration.md`、`docs/rfc/porting.md`，配 mcode 实例。可与第 1 步并行。
- [ ] 3. 先迁共享基础（deep 级别）：`motion_presets.go`、`motion.go`、`tokens.go`、`theme.go`（`activeTheme` 改信号）、浮层封装（`appPopover`、`modalDragModal`）、`root.go`、`windows.go`、测试辅助。
- [ ] 4. 按文件分批并行（每批 10–15 个文件，按错误数排序）：先生产代码，后测试（`FramePending` → `FrameRequested`，`NewTester` 去 `c`、宽高 `float32`）。
- [ ] 5. 整包编译通过后：`go vet`、`go tool mygo vet`、`go test ./internal/ui`，修失败；`internal/app`、`cmd/mcode` 编译通过；跑 `bash scripts/check.sh --changed`。
- [ ] 6. 更新 AGENTS.md 第 10–12 条（第 11 条的 immediate-mode 规则按新引擎重写）。
- [ ] 7. 真机验收：动效与减少动效、浮层与弹窗、快捷键、输入法、读屏、滚动、空闲 CPU（`MCODE_PPROF`）。
- [ ] 8. PR 有新提交时升级到最新提交，重跑错误统计，按变化派 bee；1.0 正式发布后换成正式版本号，合回 main，解除冻结。
