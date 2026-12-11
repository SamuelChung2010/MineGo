# 开发机登记

静态信息在这里；**机器当前在跑什么**看 GitHub Issues（`machine:mN` + `status:in-progress`/`status:assigned`），
是否在线由协调者派单时确认。新增机器：在机器上运行 `go run ./tools/devflow doctor -set-machine mN`，
把输出的那一行和能力说明通过一个小 PR 加到下表，并在 `.github/labels.json` 增加 `machine:mN` 标签。

| ID | 主机名 | OS / 架构 | CPU / 内存 | 工具链（2026-12-08 实测，MyGo 2026-12-09 升级） | 能做的事 | 不适合 |
|---|---|---|---|---|---|---|
| m1 | Samuel-Laptop | Windows 11 Pro 10.0.26300，x64 | Intel Core Ultra 5 228V，8 核 8 线程；32 GB | go1.27.4、git 2.54.0、gh 2.106.1、gcc 15.2（MSYS2 ucrt64，可跑 `-race`）、mygo CLI 1.0.0-beta.8、Java 21（Oracle，PATH）、Python 3.14、Node 24；WSL2 Ubuntu；本机网络经本地代理 127.0.0.1:7897 | Windows x64 实机：GUI（MyGo 原生 UI 真实窗口）、真实 Minecraft 安装与启动（审计阶段 T23–T30 在本机完成）、Windows 注册表与 javaw 相关任务、代理场景；WSL2 中的 Linux x64 安装验证（GUI 启动受 WSLg 限制，见审计 T37/T38） | macOS、ARM64 |
| m2 | Mac mini | macOS，ARM64 | 10 核；内存未登记 | go1.27.4、git 2.54.0、gh 2.106.1（已登录）、CGO_ENABLED=1 与 Clang、mygo CLI 1.0.0-beta.8；`devflow doctor` 全部通过（2026-12-09，项目负责人提供） | 不需要真实 GUI/游戏的 Core 任务（下载引擎、元数据、存储等纯 Go 模块）；macOS ARM64 上的编译与测试 | `needs-real-machine` 的任务：GUI 与 Minecraft 实机运行尚未验证 |
| m3 | YM_Desktop | Windows，amd64 | 16 逻辑核；内存未登记 | go1.27.4、git 2.56.0、gh 2.106.0、mygo CLI 1.0.0-beta.10；race detector 不可用（CGO_ENABLED=0，没有 gcc）；没有 Java（`devflow doctor`，2026-12-11，项目负责人提供） | 不需要真实 GUI/游戏的 Core 任务；Windows 上的编译与测试（`-race` 由 CI 覆盖）；用户目录含非 ASCII 字符，可以顺带测试非 ASCII 路径 | `needs-real-machine` 的 L3 验收（交给 m1） |

派单约束（docs/WORKFLOW.md §3）：每台机器同时最多 2 个编码任务（`devflow assign` 检查）；`needs-real-machine` 的任务只派给能跑
GUI 与 Minecraft 的机器；同一时间一个任务只在一台机器上有工作树。

## 磁盘与目录约定

- 主 clone：m1 为 `%USERPROFILE%\Documents\MineGo Launcher`，任务工作树在旁边的 `MineGo-worktrees\`。
- 实机测试用独立的游戏目录（例如 `D:\minego-test\.minecraft`），不要用个人的 `.minecraft`；m1 的 C 盘剩余约 38 GB，D 盘约 123 GB，
  大量下载放 D 盘。
- 模型额度、各 Agent 在哪台机器上可用：由项目负责人补充在下面。

| Agent | m1 | m2 | m3 | 额度说明 |
|---|---|---|---|---|
| Claude | 可用（本仓库 Phase 0 即在 m1 完成） | 未提供 | 未提供 | 待补充 |
| Codex | 待定 | 可用 | 可用 | m3 额度充足 |
| Antigravity | 待定 | 暂时不可用（2026-12-11） | 未提供 | 待补充 |
| MiniMax（M4） | 待定 | 仅救急 | 仅救急 | 额度少，只在其他 Agent 不可用时使用 |
