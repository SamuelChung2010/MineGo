# MineGo Launcher

> MineGo Launcher 不是 Minecraft 官方产品，未经 Mojang 或 Microsoft 批准，也与其无关。
> NOT AN OFFICIAL MINECRAFT PRODUCT. NOT APPROVED BY OR ASSOCIATED WITH MOJANG OR MICROSOFT.

轻量、跨平台、开源的 Minecraft Java 版启动器，体验向 PCL 看齐。Go + [MyGo](https://github.com/egoist/mygo)
v1.0.0-beta.13 原生 UI，Core（`core/...`）独立于界面框架。

**已发布的预览版 v0.1.0-alpha.1** 提供 Windows x64 安装包和 macOS Apple Silicon 安装包（实验性）。实机验收主要在 Windows x64 上进行，已验证的范围见发版说明；其余平台目前只保证能编译。
该历史版本的功能、已知问题和安装校验步骤见 [发版说明](docs/releases/v0.1.0-alpha.1.md)，后续计划见 [docs/ROADMAP.md](docs/ROADMAP.md)。

## 账户与正版验证

**当前源码构建的版本尚未获得 Minecraft API 授权，暂时无法进入游戏。** MineGo 使用自己的微软应用 ID。在授权获批前，微软登录预计会在向 Minecraft 服务换取游戏令牌时失败。

1. 在首页选择“正版”并点击“微软登录”。MineGo 使用微软官方 OAuth 设备代码流程。请只在微软官方页面输入设备代码并登录。MineGo 不会看到或保存你的密码。
2. 授权后，MineGo 依次通过 Xbox Live 和 XSTS 认证，向 Minecraft 服务换取访问令牌，再检查账户是否拥有 Minecraft: Java Edition 并读取游戏档案。两项都通过后才标记为已验证。
3. 微软刷新令牌和 Minecraft 访问令牌只保存在本机系统凭据库中。使用微软账户启动时，MineGo 会在令牌即将过期时自动续期并重新验证。

每个离线玩家名都需要绑定到一个已验证的微软账户。首次使用或升级后，请登录拥有游戏的微软账户，打开「离线」，输入或选择玩家名，确认所属账户后点击「绑定」。只有一个已验证账户时会自动选中它。旧版保存的名字在绑定前不能启动。命令行 `--name` 只能选择已经绑定的名字。

离线身份验证只检查本机凭据，不联网刷新令牌。移除所属账户或验证失效后，该玩家名会锁定，重新登录原账户才能恢复。其他已验证账户无法解锁或接管它。离线账户无法加入要求正版验证的服务器或 Realms。

MineGo 不支持 authlib-injector 或其他第三方认证服务，不提供或启用第三方披风，也不分发游戏文件。

## 已有功能

- **原版**：浏览正式版与快照，安装游戏并在通过正版验证后启动；按版本需求自动发现或下载合适的 Java（Mojang 官方运行时），也可在设置中手动指定。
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

**尚未提供**：自动更新、代码签名与 Apple 公证、Linux 与 Intel Mac 的安装包。

## 安装

安装包发布在 GitHub Releases，详细步骤与校验方法见[发版说明](docs/releases/v0.1.0-alpha.1.md#安装校验与卸载)。

### Windows x64

下载 `minego-launcher-setup-0.1.0-alpha.1-amd64.exe` 与 `SHA256SUMS.txt`，校验后运行安装包（每用户安装，无需管理员权限）。
安装包未签名，Windows SmartScreen 可能提示“未知发布者”，点“更多信息 → 仍要运行”。

### macOS（Apple Silicon，实验性）

1. 下载 `minego-launcher-0.1.0-alpha.1-arm64.dmg` 与 `SHA256SUMS-macos.txt`，在终端校验：
   ```bash
   shasum -a 256 -c SHA256SUMS-macos.txt --ignore-missing
   ```
2. 双击打开 dmg，把 `MineGo Launcher` 拖到“应用程序”文件夹。
3. 安装包只有 ad hoc 签名、没有经过 Apple 公证，第一次打开时 macOS 会提示无法验证开发者。确认上一步 SHA-256 校验一致后，按 [Apple 的说明](https://support.apple.com/zh-cn/102445)放行（只需一次）：先双击打开一次并关闭提示，再到“系统设置 → 隐私与安全性”，在页面下方找到 MineGo Launcher，点“仍要打开”并输入密码确认。（macOS 15 起右键“打开”已不能绕过这个提示。）
   **如果系统提示应用“已损坏”、检测到恶意软件，或 SHA-256 校验不一致，请不要打开，删除安装包并在 Issues 中报告。**
4. 需要 macOS 13（Ventura）或更高版本、Apple Silicon（M 系列）芯片。没有 Apple Silicon 原生库的旧版 Minecraft（如 1.12.2）会用 x86_64 的 Java 与本地库运行，需要 Rosetta 2（首次需要时系统会提示安装，也可运行 `softwareupdate --install-rosetta`）。
5. 卸载：把 `MineGo Launcher` 从“应用程序”移到废纸篓即可。

## 打包

- Windows x64：在 GitHub Actions 手动运行 `Release (Alpha Packaging)` 工作流（`.github/workflows/release.yml`），产物与 SHA256 在工作流的 artifact 中。
- macOS Apple Silicon：在 Mac 上于仓库根目录运行 `bash release/build-macos.sh`，产物在 `dist/macos-arm64/`。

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
