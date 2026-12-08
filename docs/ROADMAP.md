# MineGo 路线图：首个 Alpha

> 这是计划，不记录实时状态。谁在做、做到哪，看 GitHub Issues 与 Milestone “Alpha”。
> 时间均为新加坡时间（UTC+8）。改动本文件的范围或日期需项目负责人同意。

## 1. Alpha 做什么

**目标：Windows x64 上一个可靠、可用的原版启动器。** 2026-12-11 下午发布，核心功能可靠优先于功能多。

P0（缺一项就不发布）：

- 版本列表（正式版、快照），安装原版，安装时自动准备合适的 Java，用离线账户启动。
- 下载可靠：大小与哈希校验后才落盘、断点续传、取消后能继续、源卡住会换源或报错、走系统代理。
- 界面：启动、版本、下载（进度、取消）、设置（游戏目录、Java、内存、代理）；下载时界面不卡。
- Windows x64 安装包。其余 5 个目标（Windows ARM64、Linux、macOS）只保证能编译（L0），标为实验性。

P1（来不及就砍）：Fabric 与 Quilt。

不在 Alpha：微软登录（等 Azure 应用审批）、Forge/NeoForge、整合包与 Modrinth/CurseForge、BMCLAPI 等镜像
（等条款确认）、Temurin 提供者、macOS/Linux/ARM64 实机验证、自动更新。

## 2. 时间线

| 时间 | 节点 |
|---|---|
| 12/09 上午 | 项目负责人审核 Phase 0；批准后派出第一批：#1、#2、#3、#4 |
| 12/09 下午至夜间 | 第一批合并；空出的 Agent 接 #5、#8、#9；#3 合并后开始 #6，#2 与 #3 合并后开始 #7 |
| 12/10 白天 | #5–#9 合并；#10 门面与命令行工具；用命令行工具在 m1 上提前做一次安装与启动（L3） |
| 12/10 22:00 | 功能冻结：未合并的 P1 移出 Alpha，之后只修缺陷 |
| 12/11 上午 | #11 收尾；#12 打包与实机验收（§4） |
| 12/11 下午 | 项目负责人决定是否发布 |

## 3. 任务（Milestone “Alpha”，Issue 编号即任务编号）

**关键路径：#3 → #7 → #10 → #11 → #12。** 协调者优先保证关键路径上的任务有人做、先审先合。
任务的完整说明（范围、允许修改的文件、验收标准、必须执行的测试）在各自的 Issue 里。

| # | 任务（代码注释中的名称） | 依赖 | 建议 Agent · 机器 | 优先级 | 主要文件 |
|---|---|---|---|---|---|
| 1 | event bus and task manager：事件总线与任务管理器 | — | claude · m1 | P0 | `core/event`、`core/task` |
| 2 | download engine：下载引擎 | — | codex · m2 | P0 | `core/download`、`core/internal/fsutil/hash*.go` |
| 3 | meta: rules, inheritance and repository：规则、继承、版本仓库 | — | minimax · m2 | P0 | `core/meta` |
| 4 | gui: shell and fake core：PCL 风格界面骨架与假 Core | — | antigravity · m1 | P0 | `internal/gui` |
| 5 | java: discovery, selection and Mojang runtime：Java 发现、选择与官方运行时 | — | antigravity · m1（#4 之后） | P0 | `core/java` |
| 6 | launch: command builder：启动命令构建 | #3 | minimax · m2 | P0 | `core/launch/builder*`、`core/launch/testdata` |
| 7 | install: vanilla plan and executor：原版安装管线 | #2、#3 | codex · m2 | P0 | `core/install` |
| 8 | stores: settings, instances and accounts：设置、实例、离线账户的存储 | — | 先空出的 Agent | P0 | `core/settings`、`core/instance`、`core/account` |
| 9 | launch: process runner and logs：游戏进程与日志 | — | claude · m1（#1 之后） | P0 | `core/launch/runner*`、`process*`、`redact*` |
| 10 | core: facade wiring and CLI：门面组装与命令行工具 | #1、#2、#3、#5、#6、#7、#8、#9 | claude · m1 | P0 | `core/` 新文件、`cmd/minego-cli` |
| 11 | gui: wire to Core：界面接入真实 Core | #4、#10 | antigravity · m1 | P0 | `internal/gui`、`cmd/minego`、`internal/mygoadapter` |
| 12 | release: Alpha packaging and acceptance：打包与实机验收 | #11 | claude · m1 | P0 | `.github/workflows/release.yml`、`mygo.json`、`docs/` |
| 13 | modloader: Fabric and Quilt | #7 | minimax · m2 | P1 | `core/modloader`（新建） |

说明：

- 建议分工只是起点，派单以协调者设置的 `agent:*`、`machine:*` 标签为准。需要真实窗口或 Minecraft 的验收（#11、#12）只在 m1。
- #5、#8、#9 不依赖其他任务的实现：它们按已定义的接口编写，测试里用假实现。
- 同时进行的任务文件范围互不重叠。#6 与 #9 同在 `core/launch`，按文件名前缀分开；需要共享的小函数由先合并的一方提供。
- 审核者由协调者指定，必须与作者不同（AGENTS.md §6）。

## 4. Alpha 验收矩阵（L3）

在 m1（Windows 11 x64）上，用**干净的游戏目录与数据目录**、离线账户，按 [TESTING.md](TESTING.md) §5 执行，结果写在 #12。

| 项目 | 内容 | 要求 |
|---|---|---|
| 版本 | 当时的最新正式版（审计时为 26.3）、1.20.1、1.12.2：安装 → 启动到日志出现 `Setting user` → 正常退出 | P0 |
| Java | 三个版本都由 Mojang 官方运行时自动准备（数据目录中没有 Java 时）；手动指定 Java 也能启动 | P0 |
| 取消与续装 | 安装中途取消 → 再次安装：完成，已校验的文件不重复下载 | P0 |
| 网络 | 系统代理下安装成功；源卡住时在设定时间内换源或报错，界面不卡 | P0 |
| 界面 | 下载时界面可操作、进度不倒退；游戏用 javaw 启动，没有控制台窗口 | P0 |
| 其他平台 | 6 个目标交叉编译（CI）；Linux 与 Windows 单元测试（CI） | L0/L1 |
| Fabric、Quilt | 最新正式版上各安装并启动一次 | P1 |

## 5. 集成顺序与降级

- 按依赖顺序合并；同时有多个可合并时关键路径优先。每次合并后 main 的 CI 必须是绿的。
- 共享契约的改动单独成小 PR 先合并，其他任务再 `git merge origin/main`。

来不及时按顺序降级（项目负责人决定）：

1. 12/10 22:00 前没合并的 P1 移出 Alpha。
2. Mojang 运行时没通过 L3：Alpha 只用已安装或手动指定的 Java，界面提示如何安装 Java。
3. 1.12.2（旧版 natives）有问题：验收矩阵缩到最新正式版与 1.20.1，发布说明写明。
4. 安装、启动、取消续装中任一项没通过 L3：推迟发布，不发布未验证的功能（AGENTS.md §8）。

## 6. 阻塞项与待决定

| 事项 | 影响 | 需要谁做什么 |
|---|---|---|
| 微软登录 | 正版账户（不在 Alpha） | 项目负责人注册 Azure 应用并申请 Minecraft API 权限 |
| BMCLAPI 等镜像 | 国内下载速度（不在 Alpha） | 项目负责人确认使用条款与署名要求 |
| 开源许可证 | 公开仓库和发布前必须有 | 项目负责人选择 |
| 仓库可见性 | 私有仓库 + GitHub Free：没有分支保护，Actions 分钟有限 | 项目负责人决定公开或升级（见 [PHASE0-REPORT.md](PHASE0-REPORT.md)） |
| m2 与各 Agent 额度 | 派单 | 在 [MACHINES.md](MACHINES.md) 登记 |

## 7. Alpha 之后（到时再拆成 Issue）

- 微软登录（B9、C4、T07/T08），凭据存 `mygo.Secrets`。
- Forge/NeoForge（安装器处理器、T16 相对路径、T19/T20 年份版本号）。
- 镜像与下载源（`netx.Mirror`）、整合包（.mrpack）、Modrinth、CurseForge（需 API Key）。
- Temurin 提供者；macOS、Linux、ARM64 实机验证（F01–F03）。
- 自动更新、单实例、托盘。
