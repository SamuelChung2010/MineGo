# MineGo Launcher

轻量、跨平台、开源的 Minecraft Java 版启动器，体验向 PCL 看齐。Go + [MyGo](https://github.com/egoist/mygo)
v1.0.0-beta.10 原生 UI，Core（`core/...`）独立于界面框架。

**现状：首个 Alpha 预览版 v0.1.0-alpha.1。** 只提供 Windows x64 安装包，实机验收也在 Windows x64 上进行，已验证的范围见发版说明；其余平台目前只保证能编译。
本版本的功能、已知问题和安装校验步骤见 [发版说明](docs/releases/v0.1.0-alpha.1.md)，后续计划见 [docs/ROADMAP.md](docs/ROADMAP.md)。

## 已有功能

- **原版**：浏览正式版与快照，安装并用离线账户启动；按版本需求自动发现或下载合适的 Java（Mojang 官方运行时），也可在设置中手动指定。
- **加载器**：安装 Fabric、Quilt、Forge、NeoForge。
- **社区资源**：搜索并下载 Mod、整合包、数据包、资源包、光影，来源为 Modrinth 与 CurseForge。搜索等 API 请求经 [MCIM](https://mod.mcimirror.top) 镜像（CurseForge API 只走 MCIM，Modrinth 可回退官方 API）；
  文件先从官方 CDN 下载，`cdn.modrinth.com` 与 `edge.forgecdn.net` 失败时再试 MCIM，其他 CDN 只直连；
  可按分类、游戏版本、加载器筛选，下载到实例时可一并下载必需的依赖；Mod 简介可显示 MCIM 提供的中文译文。
- **整合包**：Modrinth（.mrpack）与 CurseForge 整合包安装为新实例，也可从本地文件导入。
- **版本与内容管理**：卸载游戏版本和整合包实例；管理实例中的模组、光影、资源包和数据包（启用/禁用、删除、打开文件夹）。
- **下载**：按元数据提供的大小与哈希校验后才落盘，支持断点续传、游戏版本安装取消后续装、源卡住时换源或报错，走系统代理或手动设置的代理。
  游戏本体、依赖库、资源文件与 Mojang Java 运行时默认优先通过 [BMCLAPI](https://bmclapidoc.bangbang93.com)（bangbang93）下载，失败时自动回退至 Mojang 官方服务器。
- **界面**：自绘标题栏与像素字标题、页面切换动效；启动、版本、下载、任务、设置页；任务页显示总进度、速度、剩余文件与分步骤清单，下载结束弹出提示；外观可选跟随系统、浅色、深色。
- **命令行**：`minego-cli` 可列出版本与 Java、安装原版、启动实例，用于测试与排错。

**尚未提供**：微软（正版）账户登录（界面只有占位入口）、自动更新、代码签名、Windows x64 以外平台的安装包。

## 账户与认证的限制

- 目前只有**离线账户**，用于本地开发与测试；微软账户登录已提交 Minecraft API 权限申请，审批通过后在后续版本提供。
- 离线账户不验证游戏所有权：不能进入开启正版验证的服务器和 Realms，也没有正版皮肤。
- 请使用已购买的 Minecraft: Java Edition。MineGo 不分发游戏文件。

## 安装

发布后可从 GitHub Releases 下载 `minego-launcher-setup-0.1.0-alpha.1-amd64.exe` 与 `SHA256SUMS.txt`，校验后运行安装包（每用户安装，无需管理员权限）。
安装包未签名，Windows SmartScreen 可能提示“未知发布者”。详细步骤见[发版说明](docs/releases/v0.1.0-alpha.1.md#安装校验与卸载)。

## 构建与运行

需要 Go 1.27.4（`go.mod` 的 `toolchain` 会自动获取）与 git。

```powershell
go build ./...                       # 编译全部包
go test ./...                        # 单元测试（-race 需要 cgo 与 gcc）
go tool mygo dev                     # 运行桌面应用（./cmd/minego；MyGo CLI 由 go.mod 的 tool 指令锁定版本）
go run ./cmd/minego-cli versions     # 命令行工具：versions、java、install、launch
go run ./tools/devflow doctor        # 检查开发环境
```

## 文档

| 文件 | 内容 |
|---|---|
| [AGENTS.md](AGENTS.md) | 开发规范（所有 Agent 与开发者必须遵守） |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | 架构、模块边界、线程模型 |
| [docs/WORKFLOW.md](docs/WORKFLOW.md) | 任务、分支、工作树、审查与合并的操作手册 |
| [docs/TESTING.md](docs/TESTING.md) | 验证级别 L0–L3 与 CI |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Alpha 范围、任务与时间线 |
| [docs/decisions/](docs/decisions/) | 架构决定记录（ADR） |
| [research/](research/) | 启动器库源码审计的归档（只读证据） |

## 许可证

MineGo 自有代码以 [MIT 许可证](LICENSE) 发布。少量文件改编自 BSD-2-Clause 的第三方代码，文件头写明来源；
第三方代码与依赖的许可证见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。二进制发行包须同时附带这两个文件。

## 声明

MineGo Launcher 不是 Minecraft 官方产品，未经 Mojang 或 Microsoft 批准，也与其无关。
NOT AN OFFICIAL MINECRAFT PRODUCT. NOT APPROVED BY OR ASSOCIATED WITH MOJANG OR MICROSOFT.
