# 交接状态（Handoff）—— MineGo Core 选型评估

> 最后更新：2026-12-08。本文件让任何新会话或新 Agent 在**不依赖对话上下文**的情况下继承本轮工作。
> 先读本文件，再按需读：[评估报告](report/evaluation-report.md) → [复用清单](report/reuse-checklist.md) → [测试证据](report/test-evidence.md)。

## 1. 任务背景与用户要求（按时间顺序）

1. **原始任务**：深入分析 Go 版 [`syaniclauncher/minecraft-lib-golang`](https://github.com/syaniclauncher/minecraft-lib-golang) 与 Python 上游 [`JakobDev/minecraft-launcher-lib`](https://github.com/JakobDev/minecraft-launcher-lib)，为“基于 MyGo、对标 PCL、尽量纯 Go 的跨平台 Minecraft Java 版启动器 **MineGo Launcher**”做技术选型。要求覆盖：源码质量、功能完整性（逐项看源码）、与上游对比、MyGo 集成可行性、独立目录中的实际验证；最终在“直接依赖 / Fork 维护 / 提取模块自建核心 / 放弃参考其他实现”中给出判断；**不修改原项目源码、不做付费操作、不用真实账户凭据**；不因 Star 少而否定、不因 README 丰富而高估；**明确区分已验证事实与推测**。
2. **中途指示**：停止新增测试，整理已有结果，进入最终报告；未完成测试记入后续验证清单；重点给出“直接复用 / 修复后复用 / 必须重新设计 / MineGo Core 架构 / 开发阶段与优先级”；以本地 Markdown 保存；**暂不开始修复或开发**。
3. **再次指示**：确认所有成果已持久化到本地文件，以便上下文压缩或更换 Agent 后无损继承；**无需新增测试**。
4. **研究阶段收尾时用户确认的决定（2026-12-08）**：MyGo 即 [`github.com/egoist/mygo`](https://github.com/egoist/mygo)；本机已安装其 v1.0.0-beta.6 CLI，初期采用 Native UI；认同“事件总线 + 后台事件聚合 + UI 限频”的架构方向；后续开发可评估 MyGo 自带的 `transfer`、`netproxy` 模块以避免重复造轮子，但 **MineGo Core 必须独立于 UI 框架**；后续开发以 **v1.0.0-beta.6** 对应的源码与文档为准，不混用 v0.x API（版本基线已被第 5 条更新为 v1.0.0-beta.7）；**研究阶段到此结束，不再新增测试或开发任务**。详见 §3.1。
5. **确定 MyGo 开发基线（2026-12-08）**：以 [v1.0.0-beta.7](https://github.com/egoist/mygo/releases/tag/v1.0.0-beta.7) 作为 MineGo 初始开发基线，采用 Native UI；后续开发严格参考该版本的源码、文档与示例，避免混用旧版 API；**正式开发期间锁定框架版本**，除非新版本修复了阻塞性问题，否则不频繁升级；保留 Core 独立、事件聚合、UI 主线程限频的架构建议。本次只更新文档（评估报告与本文件），不开展额外研究、测试或开发，完成后结束会话。

## 2. 当前状态

| 项 | 状态 |
|---|---|
| 源码审计（Go 版全部文件 + 上游关键模块 + Syanic 分叉差异） | ✅ 完成 |
| 编译 / vet / race / 覆盖率 / 交叉编译 / 上游测试 | ✅ 完成（staticcheck、govulncheck 因权限策略未运行 → F05） |
| 白盒故障注入、端到端安装与启动、与上游差分 | ✅ 完成（38 项，见测试证据） |
| 三份报告 | ✅ 已定稿：`report/evaluation-report.md`、`report/reuse-checklist.md`、`report/test-evidence.md` |
| MyGo 框架 | ✅ 用户已确认为 `github.com/egoist/mygo`，**开发基线 v1.0.0-beta.7（开发期锁定）**，采用 Native UI（§3.1 D2、D3、D7）。文档要点见评估报告 §6.1/§6.4（来自官方文档，未运行验证；部分内容需按 beta.7 核对）；`transfer`/`netproxy` 模块留待开发阶段评估 |
| 研究阶段 | ✅ 已于 2026-12-08 结束（用户确认），不再新增测试 |
| 后续验证清单 F01–F10 | ⏳ 未执行（按用户要求不再新增测试） |
| 修复 / 开发 | ⛔ 未开始。研究阶段已结束，用户明确不再新增开发任务；须由用户另行发起，届时从阶段 0 开始 |

## 3. 核心决策

**选择方案 C：提取可靠模块，建立自己的 MineGo Core**；对两库都缺失的子系统（镜像、CurseForge、ARM64 natives、崩溃分析、第三方验证）参考成熟启动器的**行为**（注意许可证，不复制 GPL 等代码）。不直接依赖（A），不整体 Fork（B），不整体放弃（D）。理由与比较见评估报告 §8。

### 3.1 用户已确认的决定（2026-12-08）

本节是 MineGo 技术决定的权威记录；评估报告 §6.1、§6.4、§11、§12 已同步到 v1.0.0-beta.7。

| # | 决定 | 对后续开发的约束 |
|---|---|---|
| D1 | GUI 框架为 `github.com/egoist/mygo` | 评估报告 §6.1 的“假定”即为事实 |
| D2 | 开发基线为 **v1.0.0-beta.7**（取代此前记录的 v1.0.0-beta.6） | 严格以 beta.7 对应的源码、文档与示例为准，不混用旧版 API。提醒：评估时读到的 pkg.go.dev `ui` 包页面是 **v0.11.1**，其中“每帧重建视图”、`Window.Invalidate`、`RunOnMain` 等写法与当时仓库文档（视图只运行一次、signal、`ui.Current()` + `c.Post`）不同；评估报告 §6.1 的表格也可能含 beta.6 时期的信息——开发前须按 beta.7 逐项核对 |
| D3 | 采用 **Native UI** | 按评估时文档，signal 归主线程所有，后台 goroutine 须经 `ui.Current()` 取得上下文再 `c.Post(fn)` 回到主线程（以 beta.7 核对）；Core 事件在后台聚合后以固定频率批量投递，不逐条投递 |
| D4 | 认同“事件总线 + 后台事件聚合 + UI 限频”方向 | 对应评估报告 §10.5 与 §6.4 |
| D5 | 可评估 MyGo 自带的 `transfer`、`netproxy` 模块，但 **MineGo Core 必须独立于 UI 框架** | 建议做法：Core 不导入 mygo；Core 定义下载/代理等接口，若采用 mygo 模块，在 Core 之外的适配层实现这些接口并注入 |
| D6 | 研究阶段结束 | 不再新增测试或开发任务；F01–F10 保留为将来开发阶段的验证项 |
| D7 | **正式开发期间锁定 MyGo 版本**（v1.0.0-beta.7） | 依赖中固定为 `v1.0.0-beta.7`，不跟随 `@latest`；只有新版本修复了阻塞性问题时才升级，升级时记录所修复的阻塞问题并对 UI 做回归验证 |

**选择 beta.7 的理由**（据用户提供的发布说明摘要，未另行核实）：新增 ZStack、Intrinsic Sizing、响应式 Grid 等布局能力；布局基准测试性能提升约 37 倍，测试中零内存分配；修复动态组件焦点、布局缓存、滚动动画、菜单响应式绑定等问题；修复部分主线程死锁及跨平台窗口问题。

**保持不变的架构建议**：MineGo Core 独立于 UI 框架（不导入 mygo）；进度、日志等事件在 Core 后台聚合；UI 侧按固定频率在主线程更新（评估报告 §6.4、§10.1、§10.5）。

## 4. 关键发现（按影响排序，括号为测试编号）

1. 正向：Windows x64 上原版 1.12.2/26.3、Fabric、Quilt、NeoForge 26.3、Forge 1.20.1、Forge 1.12.2、.mrpack 全部**安装并启动成功**（T23–T30）；7 个版本启动命令与上游**逐项一致**（T32）；安装结果经上游校验完整（T33）。
2. 微软登录三种类型化错误（应用未授权 403、未购买 404、刷新令牌失效 400）在 Go 版**全部失效**，上游正常——移植错误（T07/T08；`mcl/msa.go:251-355,373-439`）。
3. 网络层：全局 `httpClient`、**不走代理**（T09）、无镜像、**下载卡死无超时**（T14）。
4. 并发与进度：同一文件被多个 natives 库并发下载冲突（T10，60 次失败 3 次）；进度计数**数据竞争**（T11，`install.go:185/187,325/327`）；回调并发、无节流、倒序（T12）；加载器安装原版被校验 3 遍（T26）。
5. Java：**强制 Temurin**（`install.go:163-170`），Temurin 在 Windows ARM64 只有 Java 21、macOS ARM64 无 Java 8（T22）→ 这些平台大量版本将无法安装 [推断，未实机]；未移植上游的 Mojang 运行时。
6. NeoForge 年份版本：`26.1.1`/`26.1.2` 判为不支持，`26.1` 会装成 `26.1.2.130`（T19/T20；`neoforge.go:26`）。上游 8.0 更糟（全部映射成 `1.26.x`）。
7. `SkipChecks` 把标记未完成的安装当作成功（T15）；相对路径游戏目录使 Forge/NeoForge 安装失败（T16，**继承自上游**）。
8. Linux（WSL2）：安装成功；1.12.2 启动失败是缺 `xrandr`（环境）；26.3 启动 `ClassNotFoundException: org.lwjgl.sdl.SDLPlatform`，**根因未确认**，疑与第 4 条有关（F01）。
9. 项目画像：3 天内由同一账号 AI 辅助完成、无 tag（只能用伪版本）、覆盖率 35.8%；上游 98%。Go 版实际移植的是 Syanic 的 Python 分叉 8.1，而非 JakobDev 8.0。

## 5. 文件地图

| 路径 | 内容 |
|---|---|
| `research/report/evaluation-report.md` | 完整报告（§10 架构、§11 阶段与优先级、附录 A 证据索引） |
| `research/report/reuse-checklist.md` | A/B/C/D 复用清单（文件:行号、证据、迁移改造），E 节为上游可复用测试资产 |
| `research/report/test-evidence.md` | T01–T38 测试表、复现命令、F01–F10 后续验证清单、清理说明 |
| `research/verify/results/` | 全部原始日志（编号与测试表对应）、`cmd-go-*.json` 命令快照、`game-logs/`、`cover.out` |
| `research/verify/cmd/mcverify/main.go` | 端到端验证程序（info/install/command/launch/modloader/mrpack/runtime） |
| `research/verify/_whitebox/*.go` + `make_overlay.py` | 白盒故障注入测试（`go test -overlay` 注入，不改克隆） |
| `research/verify/python/` | `command_parity.py`、`install_parity.py`、`msa_parity.py`、`make_mrpack.py`、`version_facts.py` |
| `research/upstream/` | 只读克隆：Go 版 `bcfeaa3`、JakobDev 上游 `2eec8cd`（8.0）、Syanic 分叉 `f20b304`（8.1） |

## 6. 恢复工作环境（会话临时目录可能已被清理）

以下内容**只存在于会话临时目录**，丢失后按需重建；结论与日志不受影响：

| 资源 | 重建方法 |
|---|---|
| Go 工具链（评估用 1.27.4） | 安装任意 Go ≥ 1.24；`-race` 还需 `CGO_ENABLED=1` 与 gcc（本机有 `C:\msys64\ucrt64\bin\gcc.exe`） |
| Python venv | `python -m venv venv`；`pip install requests pytest pytest-cov requests-mock pytest-subtests pytest-subprocess` |
| 上游的 LF 检出 | 本机 git 全局 `core.autocrlf=true` 会让上游测试数据变成 CRLF 导致 23 个假失败；用 `git clone -c core.autocrlf=false https://github.com/JakobDev/minecraft-launcher-lib.git` |
| 测试游戏目录、安装器、`.mrpack` 素材 | 由 `mcverify` 与 `make_mrpack.py` 重新生成（约 2.4 GB 下载） |
| WSL 测试目录 | `/tmp` 在发行版停机后会被清空；需要保留证据时改用持久目录（F01 的教训） |

具体命令见 [测试证据 §3](report/test-evidence.md)。

## 7. 约定（继续工作时请遵守）

- 不修改 `research/upstream/` 下的克隆；白盒测试一律走 `-overlay`。
- 报告用中文；每个论断标注 **[实测] / [代码] / [推断]**，代码引用写 `文件:行号`（基于上述提交）。
- 不使用真实账户凭据、不做付费操作。
- 未经用户批准不开始修复或开发；用户已要求停止新增测试。
- MyGo 锁定 v1.0.0-beta.7、Native UI；只参考该版本的源码、文档与示例（§3.1 D2、D7）。

## 8. 待团队决定的事项

MyGo 相关事项已决定（§3.1）。仍待决定：

1. 何时发起开发并进入阶段 0（见评估报告 §11）。
2. Azure 应用注册与 Minecraft API 权限申请（正版登录前置条件）。
3. CurseForge API Key 与镜像服务（如 BMCLAPI）的使用条款。
4. 开发阶段是否在实机/CI 上执行 F01–F03（Linux 26.3 根因、macOS、ARM64）。

## 9. 下一步

研究阶段已于 2026-12-08 结束，当前**没有进行中的任务**。将来由用户发起开发时：

1. 从评估报告 §11 的阶段 0 开始：建仓库骨架与多平台 CI → 迁移 A 类代码并保留 BSD-2 声明 → 翻译上游测试数据 → 把 `cmd-go-*.json` 命令快照与差分脚本固化为回归测试。
2. 遵守 §3.1：Core 独立于 UI 框架；MyGo 锁定 v1.0.0-beta.7、采用 Native UI；先按 beta.7 的源码、文档与示例核对 API 再写 UI 代码。
3. 设计下载引擎与代理层（评估报告 §10.4）时，先评估 MyGo 的 `transfer`、`netproxy` 模块能否通过适配层复用。
