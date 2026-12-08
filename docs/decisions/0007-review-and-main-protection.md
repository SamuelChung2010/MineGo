# 0007 共用 GitHub 身份下的审查记录；私有仓库的 main 保护替代流程

- 状态：已采纳
- 日期：2026-12-08
- 决定者：Phase 0（落实简报第 3、8 节）

## 背景

- 多个 Agent 很可能使用项目负责人的同一个 GitHub 账号推送与开 PR。GitHub 不允许 PR 作者批准自己的 PR，同一账号的“Approve”也不代表独立审查。
- 仓库为私有。按 GitHub 文档，GitHub Free 只在公开仓库提供分支保护与规则集，私有仓库需要 Pro/Team/Enterprise
  （[About protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)）。
  Phase 0 的实际结果记录在 docs/PHASE0-REPORT.md。

## 决定

- 审查以 PR 中的“审查记录”为准：审核 Agent（与作者不同）、检查范围、结论；项目负责人或集成负责人最终确认并点合并。不把 GitHub Approve 当作独立审查，也不要求它。
- 仓库设置：只允许 Squash Merge；合并后自动删除分支。
- 平台无法提供强制保护时的等效流程：只有集成负责人合并；合并前核对 CI 与审查记录；除首次初始化外不直接推送 main；
  `devflow status` 列出 main 上不是来自 PR 的提交（检测性控制）。
- 仓库公开或账号升级后，立即用规则集：要求 PR、要求 CI 检查通过、禁止 force push 与删除 main。

## 理由

记录可追溯、与平台能力无关；检测性控制弥补无法强制的部分。
