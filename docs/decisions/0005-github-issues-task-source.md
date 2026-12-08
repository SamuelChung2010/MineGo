# 0005 GitHub Issues 是任务唯一来源；Issue 号即任务号；状态用标签

- 状态：已采纳
- 日期：2026-12-08
- 决定者：Phase 0（落实简报第 5 节）

## 决定

- 每个任务一个 Issue；**Issue 号就是任务编号**（分支 `task/012-…`、工作树 `012-…`、PR 标题 `#12: …`）。不另设编号体系，两台机器、多个 Agent 不会撞号。
- 状态流转 Backlog → Ready → Assigned → In Progress → Review → Merged → Cleanup → Done，另有 Blocked、Paused、Cancelled，
  每个状态是一个 `status:*` 标签，任务恰好有一个。负责 Agent、执行机器用 `agent:*`、`machine:*` 标签。
- 状态的自动部分由工作流完成（PR ready → Review，合并 → Merged），其余由 `devflow` 命令完成并在 Issue 留言（开始、交接、清理记录）。
- PR 用 `Refs #N` 不用关闭关键字：合并后 Issue 保持打开，直到 `devflow cleanup` 回收工作树、改为 Done 并关闭。
- Claude Projects 的协调会话负责拆分与派单，但任何状态都写回 GitHub；会话中的说法不作为状态。

## 理由

标签能被 `gh issue list --label` 直接查询，所有 Agent 都能用 gh 读写；GitHub Projects 看板需要额外的 token 权限与 GraphQL，
对 2 台机器、约 20 个任务的规模收益不足。合并即关闭会让“已合并但工作树未回收”的任务从视野中消失（Agent_Co-op 的工作树堆积问题）。

## 放弃的方案

GitHub Projects 看板（以后需要时可以在标签之上加视图）；仓库内的任务 Markdown（会与 Issue 重复维护）。
