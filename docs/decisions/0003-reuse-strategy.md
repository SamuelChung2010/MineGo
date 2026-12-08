# 0003 方案 C：摘取已验证的 BSD-2 代码，自建 MineGo Core

- 状态：已采纳
- 日期：2026-12-08
- 决定者：项目负责人（采纳评估报告 §8 推荐；Phase 0 简报“选择性复用经过审计验证的开源模块，建立独立维护的 MineGo Core”）

## 背景

源码审计（research/）对比了 `syaniclauncher/minecraft-lib-golang`（Go，`bcfeaa3`）与 `JakobDev/minecraft-launcher-lib`（Python，`2eec8cd`）。
确定性逻辑（元数据、继承、命令、natives、mrpack、Fabric/Quilt）经实测与上游逐项一致；网络、事件、Java、账户存在结构性问题（T07–T16、T22）。

## 决定

- 不直接依赖、不 Fork。按复用清单把 A 类（直接复用）与 B 类（修复后复用）代码**按文件摘取**到 Core 对应的包，C 类重新设计。
- 每个迁移文件的文件头注明：来源仓库、文件与行号、提交号、BSD-2-Clause、改动概述；在 THIRD_PARTY_NOTICES.md 汇总。
- Python 上游的测试与测试数据翻译成 Go 一致性测试；审计的对照脚本与命令快照作为金标准。
- GPL 等许可证的启动器（HMCL、PCL 等）只参考行为，不复制代码。

## 理由与证据

见评估报告 §0、§8 与复用清单。Phase 0 已按此迁移 A1（`core/meta/types.go`）作为公共数据结构。

## 影响

Core 中新写的代码量会超过复用部分（下载引擎、任务模型、Java 管理等）；一致性测试是防止回归的主要手段。
