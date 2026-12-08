# MineGo Core 复用清单

> 评估日期：2026-12-08 · 配套文档：[评估报告](evaluation-report.md) · [测试证据](test-evidence.md)
>
> 行号均指 `syaniclauncher/minecraft-lib-golang` 提交 `bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e`，本地路径 [`../upstream/minecraft-lib-golang/mcl/`](../upstream/minecraft-lib-golang/mcl/)。
> 永久链接格式：`https://github.com/syaniclauncher/minecraft-lib-golang/blob/bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e/mcl/<文件>#L<行>`。
> “T”编号见 [测试证据](test-evidence.md)。

## 0. 分类标准与合规前提

| 分类 | 含义 |
|---|---|
| **A 直接复用** | 逻辑已被实测或与上游逐项对照证明正确；迁移时只做机械性改造（换包名、把平台/HTTP 客户端改为注入、去掉全局变量）。 |
| **B 修复后复用** | 主体思路可用，但有**已证实**的缺陷或缺失，迁移时必须改逻辑。 |
| **C 必须重新设计** | 问题是结构性的（全局状态、并发模型、职责划分），在原代码上修补不划算；原代码最多作为参考。 |
| **D 不复用** | 与 MineGo 目标无关或存在风险。 |

- 许可证：Go 版与 Python 上游均为 **BSD-2-Clause**（已核对 LICENSE / pyproject 与 GitHub API）。复用代码须在 MineGo 仓库保留原版权声明（建议放 `THIRD_PARTY_NOTICES.md`）。
- 推荐做法是**按文件摘取并重组到 MineGo 自己的包结构中**，而不是整体依赖或整体 fork（理由见评估报告 §8）。

## A. 可直接复用

| # | 内容 | 源码位置 | 证据 | 迁移时的机械性改造 |
|---|---|---|---|---|
| A1 | 版本元数据结构体：`VersionManifest`、`ClientJSON`、`Library`、`Rule`、`OSRule`、`Arguments`，以及 `Argument.UnmarshalJSON`（兼容字符串/对象两种参数形态） | `manifest.go:16-215` | T24–T29 解析原版 1.12.2/1.20.1/26.3 与 Fabric、Quilt、Forge（新旧）、NeoForge 的 JSON 后全部启动成功；T32 | 移入 `meta` 包 |
| A2 | 继承合并 `mergeInherited` 与 `libraryNameWithoutVersion`（库按去掉最后一段坐标去重；列表子先父后、子列表父先子后，与上游一致） | `clientjson.go:69-143` | T32：Fabric/Quilt/Forge/NeoForge 的类路径与上游完全一致 | 保持纯函数；多层继承由新解析器负责（见 B2） |
| A3 | 类路径与参数构建：`buildClasspath`、`legacyArguments`、`replaceArguments`、`replaceArgument` | `command.go:121-232` | **T32：7 个版本类路径与参数逐项一致**；T25–T29 全部启动成功 | 分隔符与 OS 改为参数注入（`classpathSeparator` 在 `command.go:236` 读 `runtime.GOOS`）；占位符默认值（如 `${launcher_name}`）改为配置项 |
| A4 | 离线 UUID `OfflineUUID` | `command.go:12-22` | T34：`Steve` → `5627dd98-e6be-3c21-b8a8-e92344183641`（与官方离线 UUID 一致） | 无 |
| A5 | Maven 坐标到路径 `libraryPath`（支持 classifier 与 `@ext`） | `install.go:463-488` | T16：`[net.minecraft:client:…:mappings@txt]` → `…-mappings.txt`；T32 | 无 |
| A6 | 旧式 natives 选择与解压：`nativeClassifier`、`extractNativesFile`、`extractZipFile`、`writeZipFile` | `install.go:363-461` | T25/T29（1.12.2 与 Forge 1.12.2 启动成功）；T36（Linux natives 正确） | `nativeClassifier` 改为注入平台 |
| A7 | 路径防逃逸 `checkPathInsideMinecraftDirectory`（`Abs`+`Rel`，比上游的字符串前缀判断更严谨） | `net.go:349-369` | T31：.mrpack 文件列表与 overrides 中的 `../` 均被拒绝 | 可选：再加 `EvalSymlinks` 防符号链接逃逸 |
| A8 | `.mrpack` 索引解析、可选文件过滤、启动版本推导：`readMrpackIndex*`、`filterMrpackFiles`、`GetMrpackInformation`、`MrpackLaunchVersion` | `mrpack.go:13-88`、`mrpack.go:209-256` | T30：可选模组正确排除，启动版本 `fabric-loader-0.20.1-26.3` 正确 | 安装编排部分见 B12 |
| A9 | 官方启动器 `launcher_profiles.json` 读写（保持条目顺序与未知字段） | `vanilla.go` 全文 | 自带测试；T27 中 NeoForge 安装依赖 `EnsureVanillaLauncherProfiles` 成功 | 无 |
| A10 | Fabric/Quilt 通过 meta API 直接写入版本 profile（不运行安装器、不需要 Java） | `fabric.go:12-177` | T26：两者安装与启动成功；T32 一致 | 无（版本列表排序见 B8） |
| A11 | 版本号自然排序 `compareVersions` / `sortVersionsNewestFirst` | `modloader.go:176-249` | T19：Forge、NeoForge 列表顺序正确 | 小问题可顺手修：`1.21.11-rc1` 会排在 `1.21.11` 之前（预发布被当成更新） |
| A12 | Mojang 新闻与 Java 补丁说明 | `news.go` 全文 | T18：新闻 100 条、补丁说明 230 条解析成功 | 缓存改为注入 |
| A13 | Windows 系统版本读取（规则匹配用） | `platform_windows.go` 全文 | 规则匹配使用 | 可改用 `golang.org/x/sys/windows/registry` |
| A14 | 类型化错误的写法（`InvalidChecksumError`、`FileOutsideMinecraftDirectoryError`、`ExternalProgramError` 带 `Unwrap`） | `errors.go` 全文 | — | 扩展为 MineGo 统一错误码体系 |
| A15 | 默认 `.minecraft` 目录 | `utils.go:10-30` | T18（Windows）、T36（Linux） | 无 |
| A16 | 启动选项字段集合（含 QuickPlay、`clientid`、`auth_xuid`） | `types.go:5-73` | T32 | 建议拆成账户 / JVM / 游戏窗口子结构 |
| A17 | 微软登录 URL、`state`、PKCE、`ParseAuthCodeURL` | `msa.go:77-164`、`msa.go:357-371` | 自带测试；T06 请求形态与上游一致 | 无（令牌链见 B9） |
| A18 | SHA-1 文件哈希等小工具 | `net.go:371-384` | — | 统一到哈希工具包（加 SHA-256/512） |

## B. 修复后复用

| # | 内容 | 源码位置 | 问题（证据） | 必须的修复 |
|---|---|---|---|---|
| B1 | 规则引擎 `ruleAllows` / `ruleListAllows` / `matchOSVersion` | `rules.go` 全文 | [代码] 直接读取 `runtime.GOOS` 与 `strconv.IntSize`（`rules.go:11-19,33-49`），无法为其他平台计算，也无法对 ARM64/macOS 写单元测试；`arch` 只识别 `"x86"`（`rules.go:47`） | 注入 `Platform{OS, Arch, OSVersion}` 与特性集合；支持任意 `arch` 值匹配 |
| B2 | 继承解析 `resolveInheritance` | `clientjson.go:52-67` | [代码] 只解析一层（注释 `clientjson.go:52-56`）；无环检测——版本若继承自身，`installVersion` 会递归调用 `Install` 自身（`install.go:117-123`）[推断：无限递归] | 递归多层 + 环检测 + 深度上限 |
| B3 | 单文件下载 `downloadFile` / `downloadOnce`（临时文件、重试退避、断点续传、原子替换） | `net.go:146-347` | T10 同路径冲突；T14 无停滞超时；[代码] 临时文件名对并发不唯一（`net.go:189`）、续传不校验 `Content-Range`（`net.go:253-268`）、先 `rename` 后校验（`net.go:213-224`） | 纳入新下载引擎：按目标路径 single-flight 去重、唯一临时名、`If-Range`/`Content-Range` 校验、先校验后替换、空闲/最低速度超时 |
| B4 | 库与资源安装 `installLibraries` / `installLibrary` / `installAssets` | `install.go:176-330` | T10/T11/T12；[代码] natives 条目也会“尽力下载”主 jar（`install.go:232-234`）；必需库的 HTTP 错误被吞掉（`install.go:247-257`） | 改成“生成计划 → 与本地差异比对 → 引擎执行”；文件任务去重；必需文件缺失必须报错；计数用原子量并在锁内读取 |
| B5 | 安装编排 `InstallWithOptions` / `installVersion` / `withIncomplete` | `install.go:25-174` | T15 `SkipChecks` 忽略 `.incomplete`（`install.go:61-63`）；[代码] 无条件安装 Temurin（`install.go:163-170`）；T26 加载器安装时原版被完整校验 3 遍 | Java 运行时与安装解耦（交给 Java 模块按策略决定）；`SkipChecks` 检查标记；引入校验缓存（大小+修改时间）避免重复哈希 |
| B6 | Forge 安装与处理器：`installForge`、`readForgeInstallProfile`、`writeForgeVersionJSON`、`runForgeProcessors`、`runCommand`、`javaExecutable` | `forge.go:155-432` | T16 相对目录失败（处理器在临时目录运行：`forge.go:390,401`）；缺 `{MINECRAFT_VERSION}`、`{LIBRARY_DIR}`（T17：当前客户端处理器不使用，属潜在风险）；[代码] 不读取/校验处理器 `outputs`（结构体 `forge.go:45-50` 无此字段）；安装器下载无校验（`forge.go:179`）；`CombinedOutput` 无实时日志；`LoaderVersions` 忽略 `stableOnly`（`forge.go:91-107`） | 所有入口 `filepath.Abs`；补齐占位符；实现 `outputs` 校验与“已存在则跳过”；处理器输出逐行流式上报；校验安装器 `.sha1`；接入 promotions（推荐版本） |
| B7 | NeoForge 安装与版本映射：`neoForgeVersionPattern`、`normalizeMinecraftVersion`、`MinecraftVersions`、`LoaderVersions`、`installNeoForge` | `neoforge.go:25-195` | T19/T20：年份版本 `26.1.1.x`、`26.1.2.x` 被正则 `^\d+\.\d+`（`neoforge.go:26`）截成 `26.1`，导致 26.1.1/26.1.2 “不支持”、26.1 装到 26.1.2 的构建；相对目录同 B6（`neoforge.go:194`）；安装器运行约 38 秒无进度（T27） | 解析完整版本号：旧格式 `21.1.x` → `1.21.1`，年份格式 `26.1.2.x` → `26.1.2`（`.0` 补丁位映射为 `26.1`）；入口 `Abs`；安装器输出流式上报 |
| B8 | `ModLoader` 接口与 `installModLoader`、Maven 元数据解析 | `modloader.go:12-174` | T26 重复校验；T19 `IsMinecraftVersionSupported` 与 `LoaderVersions` 结果不一致（Forge 1.5.2）；[代码] 用正则解析 XML（`modloader.go:157-174`） | 接口增加版本元信息（stable/recommended/发布时间）；安装编排交给计划器；改用 `encoding/xml` |
| B9 | 微软令牌链：`CompleteLogin`、`CompleteRefresh`、`getAuthorizationToken`、`refreshAuthorizationToken`、`getMinecraftToken`、`getProfile`、`getJSON`、`postForm` | `msa.go:166-355`、`msa.go:373-439` | **T07/T08：应用未授权（403）、未购买（404）、刷新令牌失效（400）三种类型化错误全部失效**，因为非 2xx 一律被转成字符串错误（`msa.go:396,429`、`net.go:134`），而判断逻辑在其后（`msa.go:267,330,348`）；XSTS 的 `XErr` 未映射 | 先读响应体再按“状态码 + 内容”映射错误；把常见 `XErr`（无 Xbox 档案、地区不可用、未成年需家长同意等）映射为类型化错误；返回令牌过期时间；增加设备码流程 |
| B10 | Temurin 运行时：`InstallJVMRuntime`、`TemurinExecutablePath`、`adoptiumPlatform`、`extractRuntimeArchive`、`writeTarEntry` | `runtime.go:56-400` | T22：Windows ARM64 只有 Java 21、macOS ARM64 无 Java 8；[代码] Windows ARM64 的目录名写成 `windows-x64`（`runtime.go:231-251`）；tar 符号链接目标未校验（`runtime.go:359-364`） | 作为 Java 提供者之一（见 C3）；校验链接目标；按架构可用性回退到其他提供者 |
| B11 | Java 信息探测 `JavaInformation` | `java.go:18-69` | [代码] 子进程未隐藏窗口（`java.go:35`；上游 8.0 已加 `SUBPROCESS_STARTUP_INFO`）；无超时 | 隐藏窗口 + 超时 + 结果缓存；读取 `os.arch` 以判断 JVM 架构 |
| B12 | `.mrpack` 安装编排 `InstallMrpack` | `mrpack.go:90-207` | [代码] 只用 `downloads[0]`、不校验 `sha512` 与 `fileSize` | 接入新引擎（多源、SHA-512、大小校验） |
| B13 | 版本清单与查询：`Manifest`、`VersionList`、`InstalledVersions`、`VersionMetadata` | `manifest.go:217-371`、`clientjson.go:158-181` | [代码] 全局缓存；清单 URL 为常量无法走镜像；`VersionMetadata` 远程获取时不校验清单给出的 SHA-1（`clientjson.go:174-178`） | 缓存与镜像改为注入；远程 JSON 校验 SHA-1 |
| B14 | 启动命令入口 `Command` | `command.go:24-119` | [代码] 有建目录的副作用（`command.go:37-43`）；默认 Java 绑定 Temurin 路径（`command.go:63-79`）；T25 中返回的是 `java.exe`（GUI 下会弹控制台窗口） | 拆成纯函数 `Build` + 显式的目录准备；Java 由 Java 模块选择；Windows 使用 `javaw.exe` 或隐藏窗口启动 |

## C. 必须重新设计

| # | 模块 | 原因（证据） | 设计要点（详见评估报告 §10） | 可参考 |
|---|---|---|---|---|
| C1 | 网络层与下载引擎 | 全局 `httpClient` 不可注入（`net.go:27-36`）；不走代理（T09）；URL 全为常量、无镜像；无停滞超时（T14）；同路径竞争（T10）；无全局并发/限速策略 | 可注入 `*http.Client`；代理（系统/环境/手动）；镜像路由与故障切换；按路径去重；分主机并发；停滞检测；校验后原子替换；字节级总进度 | BMCLAPI 文档；HMCL/PCL 的下载行为（仅参考行为，不复制代码） |
| C2 | 任务 / 进度 / 事件模型 | T11/T12/T26：回调并发、数据竞争、计数倒退、一次加载器安装上万次回调、没有预先可知的总字节数 | 任务树（父子任务、状态机）；节流事件总线（如 10–20 Hz 合并）；事件可序列化（供 WebView 前端） | — |
| C3 | Java 运行时管理 | 强制 Temurin（`install.go:163-170`）；ARM64 缺版本（T22）；未移植上游的 Mojang 运行时；发现范围只有两个 Windows 目录与两个 Linux 目录（`java.go:75-90`），无 macOS、无注册表、无 PATH | 提供者链：Mojang 运行时 → Temurin/Zulu 等 → 镜像；发现：注册表、`PATH`、`JAVA_HOME`、常见安装目录、各启动器 runtime 目录、macOS `/Library/Java/JavaVirtualMachines`；按“版本要求 + 架构 + natives 兼容性”选择 | 上游 `runtime.py` 的 Mojang 运行时安装逻辑（BSD-2） |
| C4 | 账户系统 | B9 之外：无设备码流程、无账户存储与凭据加密、无第三方验证（authlib-injector） | 账户存储（系统凭据库）；令牌自动刷新；离线/微软/第三方三类账户 | — |
| C5 | 安装编排（计划 → 差异 → 执行） | B4/B5/B8 的问题叠加，且没有“只校验、不下载”的快速路径 | 声明式安装计划；可恢复；增量校验缓存 | — |
| C6 | 游戏进程与日志 | 库不负责启动（`.agent/ROADMAP.md` 明确留给调用方）；T27 日志编码混杂；示例启动器把含访问令牌的完整命令打印到标准输出（`examples/launcher/launch.go:151`） | 进程管理（启动/退出码/强制结束）、逐行日志流与编码识别、令牌脱敏、崩溃检测 | — |
| C7 | 内容平台 | 两库均无 CurseForge、无 Modrinth API（全文检索确认） | Modrinth 搜索/版本/依赖；CurseForge（需 API Key）；整合包导入导出；模组管理 | Modrinth / CurseForge 官方 API 文档 |
| C8 | 镜像与网络环境适配 | 两库均无 | 官方源 / BMCLAPI / 自定义源的统一 URL 改写层 | BMCLAPI 文档 |
| C9 | ARM64 兼容策略 | T21/T22：≤1.18.2 无 ARM64 natives、Linux 无 arm64 natives、Temurin 在 ARM64 缺版本 | LWJGL natives 替换；必要时回退到 x64 JVM（Rosetta / Windows x64 仿真）；兼容性矩阵 | — |
| C10 | 旧版资源（`legacy`/`pre-1.6`） | 两库都未把资源复制到 `assets/virtual/legacy` 或 `resources/`（上游仅替换 `${game_assets}`） | 安装后处理步骤 | — |
| C11 | 实例与版本隔离、设置 | 库无此概念 | PCL 式“版本隔离”与每实例设置 | — |
| C12 | 崩溃分析 | 库无 | 日志与崩溃报告规则库 | — |

## D. 不复用

| 内容 | 原因 |
|---|---|
| `examples/launcher/`（Fyne 示例启动器） | 与 MyGo 无关；且仓库内提交了预编译二进制 `examples/launcher/launcher core testing.zip`（18,346,216 字节，内含 45,075,194 字节的 `launcher.exe`）——本次未运行，属于仓库卫生与供应链风险 |
| `.agent/*` | AI 迁移过程文档，仅作背景资料（说明该库是 3 天内由 AI 辅助移植，见报告 §2） |
| 包级全局缓存与客户端（`net.go:27-86`） | 全局可变状态，无法注入与测试 |
| `JVMRuntimes` / `JVMRuntimeInformation` / `InstalledJVMRuntimes`（`runtime.go:156-228`） | 列出的是 Mojang 运行时名称，但库无法安装它们，接口语义误导；在新 Java 模块中重做 |
| `TestOptions` | 仅用于开发测试 |

## E. 来自 Python 上游的可复用资产

| 资产 | 价值 |
|---|---|
| 上游测试用例与 `tests/data`（BSD-2） | 143 个测试、98% 覆盖率（T05），可翻译为 Go 一致性测试，尤其是规则、继承、命令、natives、mrpack、微软登录错误路径 |
| `runtime.py` 的 Mojang 运行时安装逻辑 | Mojang 运行时提供者的行为参考（每个文件都有 raw 下载地址，可不引入 LZMA 依赖） |
| 本次编写的对照工具：[`command_parity.py`](../verify/python/command_parity.py)、[`install_parity.py`](../verify/python/install_parity.py)、[`msa_parity.py`](../verify/python/msa_parity.py) | 可直接作为 MineGo Core 的回归“对照神谕” |
| 本次编写的白盒测试：[`../verify/_whitebox/`](../verify/_whitebox/) | 竞争、取消、卡死、代理、Forge 处理器等故障注入用例，可改写为 MineGo Core 的回归测试 |

## F. 复用量估算 [推断]

Go 版 `mcl/` 共约 5,200 行（含注释与空行，不含测试）。按上表粗略统计：A 类约 1,700 行可基本原样迁移；B 类约 2,200 行需要改逻辑后迁移；其余约 1,300 行（全局网络状态、Java 发现、运行时列表、进度类型等）不建议沿用。换言之，**约三分之一可直接用，约四成作为“已验证的参考实现”改写，约四分之一放弃**；而 MineGo Core 需要的下载引擎、任务模型、Java 管理、账户、内容平台、镜像、ARM64 等新代码量会明显超过可复用部分。
