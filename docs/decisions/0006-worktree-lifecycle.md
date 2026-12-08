# 0006 一任务一分支一工作树；devflow 管理；按 PR 判断合并

- 状态：已采纳
- 日期：2026-12-08
- 决定者：Phase 0（落实简报第 7 节）

## 决定

- 工作树只由 `devflow start` 创建或登记（`-adopt` 接收 Agent 工具自建的工作树），默认位置 `<主 clone>/../MineGo-worktrees/NNN-slug`。
- 创建时 `git worktree lock --reason "minego #N agent=A machine=M"`：防止误删和误 prune，锁原因即归属记录；
  分支归属另记在 clone 的 git config（`branch.<b>.minego-issue/agent/machine`）。
- 创建后立即推送分支：另一台机器 `devflow start` 看到 origin 上已有同号分支就拒绝，防止跨机器重复执行。
- 回收由 `devflow cleanup` 完成：**PR 已合并**且本地分支提交都在 PR head 之中、工作树干净、锁属于本任务，才 `git worktree remove`
  与 `git branch -D`。不使用“是否为 main 的祖先”（Squash Merge 后不成立）。从不使用 `--force`。
- 工具用 Go 编写（`tools/devflow`），因为每台开发机必然有 Go，Windows/macOS/Linux 一份实现；只调用 git 与 gh。

## 理由

PowerShell 与 bash 两套脚本难以保持一致（Windows PowerShell 5.1 还要求非 ASCII 脚本带 BOM）；Go 工具可单元测试（解析与安全判断都有测试）。
锁 + 推送占位 + Issue 记录三者组合，覆盖了本机误删、跨机重复、归属不明三类问题。

## 影响

Agent 必须通过 devflow 开始与结束任务；`devflow status` 是每日巡检入口。
