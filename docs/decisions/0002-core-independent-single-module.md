# 0002 Core 独立于 UI：单 Go module + 导入规则检查

- 状态：已采纳
- 日期：2026-12-08
- 决定者：Phase 0（落实项目负责人决定 D5：“MineGo Core 必须独立于 UI 框架”）

## 背景

Core 必须能脱离 MyGo 单独测试、单独作为库使用，也要能被无界面的 CLI 驱动。需要在“多个 Go module”与“单 module + 规则检查”之间选择。

## 决定

- 一个 Go module：`github.com/SamuelChung2010/MineGo`。Core 在 `core/...`，界面在 `internal/gui`，入口在 `cmd/...`。
- `core/...` 不得依赖 `github.com/egoist/mygo/...`、`internal/...`、`cmd/...`，第三方依赖只允许 `golang.org/x/...`；
  `go run ./tools/devflow archcheck` 用 `go list -deps` 检查，CI 每次运行。
- 需要 MyGo 非 UI 能力（系统代理、凭据库）时，Core 定义接口或函数类型，`internal/mygoadapter` 用 MyGo 实现，由 `cmd/...` 注入。

## 理由

单 module 让 4 个 Agent 共用一个 `go.mod`、一条 `go test ./...`、一次 CI，不需要 `replace`、`go.work` 或跨 module 版本号；
独立性由自动检查保证，比目录约定可靠。

## 放弃的方案

`core/` 单独成 module：独立性由编译器保证，但每次 Core 接口变更都要同步两个 module，多 Agent 并行时容易出现版本/`replace` 不一致。
若将来要把 Core 作为独立库发布，再拆分（届时导入规则已保证可以直接拆）。

## 影响

`go.mod` 中会出现 MyGo 及其依赖，但 Core 的依赖图里没有它们（archcheck 证明）。
