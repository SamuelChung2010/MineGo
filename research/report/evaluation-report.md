# MineGo Launcher 启动核心技术评估报告

> 评估对象：[`syaniclauncher/minecraft-lib-golang`](https://github.com/syaniclauncher/minecraft-lib-golang)（Go 版）与 [`JakobDev/minecraft-launcher-lib`](https://github.com/JakobDev/minecraft-launcher-lib)（Python 上游）
> 评估日期：2026-12-08 · 配套文档：[测试证据与后续验证清单](test-evidence.md) · [复用清单](reuse-checklist.md)
> 证据等级：**[实测]** 本次运行得到；**[代码]** 阅读源码确认（附 `文件:行号`）；**[推断]** 未直接验证的推理。“T”编号见测试证据文档。
> 更新（2026-12-08，研究阶段收尾）：用户确认 MyGo 即 `github.com/egoist/mygo`，以 **v1.0.0-beta.7** 为初始开发基线，采用 Native UI，正式开发期间锁定该版本（见 §6.1、§11、§12 与 [交接文档](../HANDOFF.md) §3.1）。

---

## 0. 结论摘要

**推荐方案：C —— 提取可靠模块，建立自己的 MineGo Core。** 不建议直接作为依赖（A），不建议 Fork 后整体维护（B），也没有必要完全放弃（D）。

判断依据（除特别标注外均为已验证事实）：

- **能用的部分确实可靠。** 在 Windows x64 上，原版 1.12.2 / 26.3、Fabric、Quilt、NeoForge 26.3、Forge 1.20.1、旧式 Forge 1.12.2、Modrinth 整合包均实测**安装并离线启动成功**（T23–T30）；7 个版本的启动命令与 Python 上游**逐项一致**（T32）；Go 装好的目录被上游自己的校验逻辑判定为**完整且校验正确**（T33）；零第三方依赖，12 个 OS/架构目标均可交叉编译（T04）；取消与续装工作正常（T13、T23）。
- **不能直接拿来做 PCL 级启动器的部分是结构性的。** 包级全局 HTTP 客户端且**不走代理**（T09）、无镜像、**下载卡死无超时**（T14）；进度回调**并发、无节流、计数有数据竞争、数值会倒退**（T11、T12），一次加载器安装触发上万次回调（T26）；Java 运行时**被强制绑定 Temurin**，在 Windows ARM64 上只有 Java 21 可用、macOS ARM64 没有 Java 8（T22），会导致这些平台上大量版本直接装不上 [代码+实测数据，未实机]。
- **存在已证实的正确性缺陷。** 微软登录的三种关键失败（应用未授权、未购买、刷新令牌失效）**无法按类型识别**，而上游可以（T07、T08）——这是移植错误；NeoForge 年份版本 **26.1.1 / 26.1.2 被判为不支持，26.1 会装成 26.1.2 的构建**（T19、T20）；`SkipChecks` 会把标记为未完成的安装当作成功（T15）；同一文件被多个库并发下载会冲突（T10，合成场景 60 次失败 3 次）；相对路径的游戏目录会让 Forge/NeoForge 安装失败（T16，继承自上游）。
- **项目成熟度**：35 个提交、3 天内由同一账号在 AI 辅助下完成（`.agent/PROMPT.md`，测试自述为 AI 生成），无版本标签，测试覆盖率 35.8%（T03）。这些事实**本身不是否定理由**（本评估不以 Star 数或 README 判断质量），但意味着不能指望上游在短期内修复上述缺陷 [推断]，而且这些缺陷恰好都落在 MineGo 本来就要重度改造的区域。

因此最合理的路线是：**把已被实测/对照证明正确的“确定性逻辑”（元数据、规则、继承、命令、natives、mrpack、Fabric/Quilt、Forge 处理器）摘取进 MineGo Core；把“有状态、有副作用”的部分（网络、任务事件、Java、账户、进程、编排）按 GUI 需求重新设计；把 Python 上游的 143 个测试和本次的对照工具作为一致性测试基线。** 复用细节见 [复用清单](reuse-checklist.md)，架构见 §10，阶段与优先级见 §11。

关键数字：

| 指标 | Go 版 | Python 上游 8.0 |
|---|---|---|
| 首次提交 → 最后提交 | 2026-11-07 → 2026-11-09（35 个提交） | 2019-11-18 → 2025-10-30（468 个提交） |
| 代码量 | `mcl/` 约 5,200 行 | 约 4,800 行（含 `mod_loader` 与内部类型子包） |
| 第三方依赖 | 无 | `requests` |
| 自带测试 / 覆盖率 | 41 个测试函数（另有 3 个仅编译的示例）/ **35.8%**（T03） | 143 个 + 40 子测试 / **98%**（T05） |
| 版本标签 | 无（只能用伪版本，T34） | 8.0 等（PyPI 同步） |
| 许可证 | BSD-2-Clause | BSD-2-Clause |
| CI | GitHub Actions，仅 ubuntu-latest：gofmt、vet、`go test -race` | Woodpecker：lint、typecheck、test |

---

## 1. 评估范围与方法

**一个重要发现：Go 版并非直接移植 JakobDev 上游。** 它的迁移提示词与映射文档（`.agent/PROMPT.md`、`.agent/MIGRATION.md`）指向 Syanic 团队自己的 Python 分叉 `syaniclauncher/minecraft-launcher-lib` 8.1。该分叉 = 上游 8.0 + 14 个提交：aiohttp 异步下载、用 Temurin 取代 Mojang Java 运行时（原实现被包进 `'''` 注释块，`syanic-python-fork/minecraft_launcher_lib/runtime.py:232-441`）、Fabric/Quilt 改用 meta API、Forge 版本过滤与排序、NeoForge 年份版本修正、`${clientid}`/`${auth_xuid}` 替换（`command.py:74`）。因此本报告区分三种来源的差异：**移植错误**、**继承自分叉的设计变化**、**继承自上游的共有问题**。

方法：

1. 逐文件阅读 Go 版全部源码与上游关键模块，对照上游公开 API 清单（T35）。
2. 编译、vet、竞态检测、覆盖率、12 目标交叉编译；运行上游测试套件。
3. 白盒故障注入（`go test -overlay`，不修改克隆）：微软登录错误映射、代理、同路径并发、进度回调、取消、卡死、`SkipChecks`、Forge 处理器。
4. 真实网络端到端：安装 → 生成命令 → 离线启动（检测 `Setting user` / `OpenAL initialized` 等日志标记后结束进程），覆盖原版新旧版本、四种加载器、整合包；Linux 在 WSL2 中运行。
5. 与上游差分：同一目录、同一选项下比较启动命令；让上游在 Go 的安装结果上再装一次，统计它补下载的文件。

约束：未使用真实账户凭据、未做付费操作、未修改三个克隆（结束时 `git status` 为空）。未覆盖 macOS 与 ARM64 实机（见测试证据 §6）。静态分析工具 staticcheck/govulncheck 因本次会话权限策略未运行（F05）。

---

## 2. 项目画像

| 项 | 事实 | 等级 |
|---|---|---|
| 开发过程 | 所有 35 个提交来自同一 GitHub 账号；`.agent/PROMPT.md` 是交给 AI 的完整迁移指令；`tests/README.md` 写明“All tests are generated with Claude or Copilot” | [代码] |
| 结构 | 单包 `mcl`，24 个源文件按功能划分；`examples/` 含 3 个命令行示例和 1 个 Fyne 桌面示例（独立 module） | [代码] |
| 依赖 | `go.mod` 无任何 require，`go 1.24` | [代码] |
| 文档 | `docs/` 为 mdBook，GoDoc 注释完整；`.agent/ROADMAP.md` 把 12 个阶段全部标为 done | [代码] |
| 占位代码 | 库代码中没有 TODO/FIXME/panic/“not implemented” | [代码] |
| 仓库卫生 | `examples/launcher/launcher core testing.zip`（18 MB，内含 45 MB 的 `launcher.exe`）被提交进仓库，本次未运行 | [代码] |
| 下游 | 同组织有 `syaniclauncher/syaniclauncher`（描述为“work in progress, Rewritten Syanic Launcher in Golang”），推测是该库的主要使用者 | [GitHub API]；使用关系为 [推断]，未核对其 go.mod |

---

## 3. 源码质量

### 3.1 架构与模块划分

优点：文件按功能划分清晰（安装、命令、规则、运行时、加载器、登录、整合包、新闻），公开 API 约 70 个符号，命名与 GoDoc 规范；`ModLoader` 接口把四种加载器统一起来；错误多用 `%w` 包装，部分错误为可 `errors.As` 的结构体。

问题（[代码]）：

- **全局可变状态贯穿网络层**：`httpClient`（`net.go:27-36`）与响应缓存（`net.go:41-86`）为包级变量，无法注入客户端、代理、镜像或测试替身；`ResourcesURL`/`LibrariesURL` 是可改的全局变量，而清单、Adoptium、Forge、NeoForge 等 URL 是常量。
- **平台判断写死在逻辑里**：规则引擎、natives 选择、类路径分隔符、Java 目录名都直接读取 `runtime.GOOS`/`strconv.IntSize`（`rules.go:11-49`、`install.go:439-461`、`command.go:236`、`runtime.go:231-278`），无法为其他平台计算结果，也就无法在 x64 CI 上测试 ARM64/macOS 行为。
- **职责耦合**：`Install` 必然安装 Temurin（`install.go:163-170`）；`Command` 会创建目录（`command.go:37-43`）；加载器安装把原版安装、加载器安装、再次安装串在一起（`modloader.go:85-130`）。

### 3.2 可维护性

代码可读性好、风格一致、零依赖、gofmt/vet 全通过（T01）。但：只有一名维护者、3 天完成、无发布版本、`Version = "1.0.0"` 与无 tag 的现实不符；测试主要是单元级正常路径（§3.7）。作为“参考实现”价值较高，作为“长期依赖”风险较高。

### 3.3 并发安全

| 问题 | 证据 |
|---|---|
| 进度计数器数据竞争：在锁外读取 `done` | **[实测] T11**：`-race` 报告 `install.go:185/187`、`install.go:325/327` |
| 回调并发执行、无节流、顺序不保证 | **[实测] T12**：400 个资源产生 806 次 Status、802 次 Download；最多 12 个回调同时运行；Done 数值倒退 43 次 |
| 多个库条目并发写同一文件 | **[实测] T10**：natives 条目的“尽力下载”与主库指向同一 jar（`install.go:206-234`），共享同一个 `.download` 临时文件（`net.go:189`）；合成场景 60 次失败 3 次（Windows 文件占用错误）。真实 26.3 Windows 安装未触发（T24）；Linux 26.3 启动失败疑似同因（T38，未确认，F01） |
| 两个安装同时作用于同一目录 | [推断] 与上一条同类冲突，未单独测试（F06） |
| `runParallel` 一次性为每个任务创建 goroutine，出错后不停止调度 | [代码] `net.go:386-414` |

### 3.4 错误处理

- 好：大多数错误带上下文；`InvalidChecksumError`、`FileOutsideMinecraftDirectoryError`、`ExternalProgramError`（带处理器输出）可按类型检查；Forge 处理器失败会报错（上游旧 `forge.py` 直接忽略失败）。
- **微软登录的类型化错误失效**（移植错误）：`getJSON`/`postForm`/`postJSON` 遇到非 2xx 一律返回普通字符串错误（`msa.go:396,429`、`net.go:134`），而 `ErrAzureAppNotPermitted`、`ErrAccountNotOwnMinecraft`、`ErrInvalidRefreshToken` 的判断写在其后（`msa.go:330,348,267`），真实服务以 403/404/400 返回时永远走不到。**[实测] T07**：三种情况 `errors.Is` 均为 false；**T08**：上游对同样的响应均抛出正确的类型化异常。
- 必需库的 HTTP 错误被吞掉（`install.go:247-257`，与上游一致），问题会推迟到启动时才以 `ClassNotFoundException` 之类的形式暴露 [推断]。
- “尽力下载”的错误全部忽略（`install.go:234`）。

### 3.5 网络请求

| 方面 | Go 版 | 证据 |
|---|---|---|
| 连接/响应头超时 | 30 秒（上游 `requests` 未设超时） | [代码] `net.go:28-36` |
| 下载体读取/停滞超时 | **无**，卡住会一直阻塞到调用方取消 | **[实测] T14**：45 秒仍阻塞 |
| 代理 | **完全不走代理**（`Transport.Proxy == nil`），也不读 Windows 系统代理；上游 `requests` 默认读取环境变量与系统代理 | **[实测] T09** |
| 镜像 | 无；仅资源与默认库地址可通过全局变量改写 | [代码] |
| 重试 | 4 次，指数退避；5xx/408/425/429 与网络错误可重试 | [代码] `net.go:191-227,325-347` |
| 断点续传 | 有，但不校验 `Content-Range` 起点、无 `If-Range` | [代码] `net.go:232-268` |
| 缓存 | 文档类响应进程内缓存 1 小时（全局） | [代码] `net.go:38-86` |

### 3.6 文件操作与安全

- 好：先写临时文件再原子替换；SHA-1 校验（Temurin 用 SHA-256）；路径防逃逸用 `Abs`+`Rel`，比上游的字符串前缀判断更严谨（上游 `_helper.py:43`）；**[实测] T31** 整合包的 `../` 穿越被拒绝。
- 不足：校验发生在替换之后（`net.go:213-224`）；Temurin tar 包的符号链接目标未校验（`runtime.go:359-364`，风险低：归档有 SHA-256 校验）；Forge/NeoForge 安装器下载无校验（`forge.go:179`、`neoforge.go:188`）；处理器 `outputs` 不校验（`forge.go:45-50` 无此字段）；示例启动器把含访问令牌的完整命令打印到标准输出（`examples/launcher/launch.go:151`）；仓库中提交了预编译 exe（§2）。

### 3.7 测试覆盖

- **[实测] T03**：覆盖率 35.8%。Forge/NeoForge/Fabric/Quilt 安装、微软登录网络流程、Java 发现、清单查询为 0%。
- 测试集中在正常路径：没有故障注入（卡死、校验失败、同路径并发）、没有取消测试、没有多平台规则测试（平台写死也导致无法测试）。
- 自带的 `-race` 能通过，是因为测试数据里只有 1 个库和 1 个资源，根本没有并发（T02 对比 T11）。
- CI 只在 ubuntu-latest 上运行，Windows/macOS 上的问题（如 T10 的文件占用）不会被 CI 发现。
- 对比：上游 98% 覆盖率（T05），大量使用 requests-mock 与 pytest-subprocess 覆盖错误路径——这些测试数据可以直接翻译成 MineGo Core 的一致性测试。

---

## 4. 功能完整性（以源码与实测为准）

| 功能 | Go 版状态 | 证据 |
|---|---|---|
| 版本清单、元数据、已安装版本 | ✅ 可用（含 26.x 年份版本） | [实测] T18 |
| 原版下载安装 | ✅ Windows x64、Linux x64 可用 | [实测] T23、T24、T36、T38（安装部分） |
| 取消 / 续装 / 未完成标记 | ✅ 可用；⚠️ `SkipChecks` 会忽略未完成标记 | [实测] T13、T23、T15 |
| 启动命令（新旧参数格式、继承、自定义分辨率） | ✅ 与上游逐项一致；QuickPlay、演示模式等特性规则仅代码确认 | [实测] T32；[代码] `rules.go:55-82` |
| 离线启动 | ✅ Windows x64 全部成功；⚠️ Linux 未证实（1.12.2 为环境问题，26.3 根因未确认） | [实测] T25–T29、T37、T38 |
| 游戏进程、实时日志、崩溃检测 | ❌ 库不提供（ROADMAP 明确留给调用方） | [代码] `.agent/ROADMAP.md` |
| 旧版虚拟资源（legacy/pre-1.6） | ❌ 两库都未实现 | [代码] |
| 微软登录：授权码 + PKCE + state | ✅ 请求形态与上游一致 | [实测] T06 |
| 微软登录：失败类型识别、XErr、设备码流程、账户存储 | ❌ 类型化错误失效；其余缺失 | [实测] T07；[代码] |
| 微软登录：真实账号全流程 | ⏳ 未测（按要求不用真实凭据） | F04 |
| Java：Temurin 自动安装（x64） | ✅ Java 8/17/25 实测可用（含 tar.gz 权限与符号链接） | [实测] T23、T24、T28、T36 |
| Java：Mojang 官方运行时 | ❌ 未移植（分叉把它注释掉了） | [代码] |
| Java：本机 Java 发现 | ⚠️ 只扫描 `C:\Program Files[ (x86)]\Java` 与 `/usr/lib/jvm`、`/usr/lib/sdk`；无 macOS、无注册表、无 PATH | [代码] `java.go:75-90`；[实测] T18 |
| Java：ARM64 | ❌ Windows ARM64 仅 Java 21、macOS ARM64 无 Java 8 | [实测] T22（数据）+ [代码]（`install.go:163-170` 失败即中止） |
| Fabric / Quilt | ✅ 安装 + 启动成功 | [实测] T26 |
| Forge 1.20.1（处理器）/ 1.12.2（旧安装器） | ✅ 安装 + 启动成功；❌ 相对路径失败；❌ <1.7.10 被过滤（上游 8.0 已修复 1.5.2 安装） | [实测] T28、T29、T16；[代码] |
| NeoForge | ✅ 26.3 安装 + 启动成功；❌ 26.1.1/26.1.2 不可用、26.1 装错构建 | [实测] T27、T19、T20 |
| Modrinth .mrpack 安装 | ✅ 可选文件、overrides、路径防护均正确 | [实测] T30、T31 |
| Modrinth API（搜索/更新）、CurseForge、CurseForge 整合包 | ❌ 两库均无 | [代码] 全文检索 |
| 镜像（如 BMCLAPI）、代理 | ❌ | [实测] T09；[代码] |
| 实例 / 版本隔离 | ❌ 库无此概念 | [代码] |
| 交叉编译 | ✅ 12 个目标 | [实测] T04 |
| Windows x64 | ✅ 全面实测 | [实测] |
| Linux x64 | ⚠️ 安装实测通过；启动未证实 | [实测] T36–T38 |
| macOS x64 / arm64 | ⏳ 未实测；arm64 上需要 Java 8 的版本（≤1.16.5）因无 Temurin 8 会安装失败；≤1.18.2 的旧式 natives 无 arm64（抽样 1.18.2 及更早版本） | [推断]，依据 T21、T22 |
| Windows ARM64 | ❌ 需要 Java 8/17/25 的版本会安装失败（大多数版本） | [推断]，依据 T22 + `install.go:163-170` |
| Linux ARM64 | ❌ Mojang JSON 不含 linux-arm64 natives，需 LWJGL 替换 | [推断]，依据 T21 |

---

## 5. 与 Python 上游对比

### 5.1 移植覆盖

对照 T35 的公开 API 清单：`utils`、`install`、`command`、`natives`、`java_utils`、`mod_loader`、`mrpack`、`vanilla_launcher`、`news`、`microsoft_account`、`exceptions` 的功能基本都有 Go 对应物，映射表见 `.agent/MIGRATION.md`。

**遗漏**（[代码]）：

1. Mojang 官方 Java 运行时安装 `runtime.install_jvm_runtime` / `get_executable_path`（上游 `runtime.py:80`，`install.py:187` 自动调用）。Go 文档称“Python 库里也被注释掉了”——这只对 Syanic 分叉成立，对 JakobDev 上游不成立。
2. `microsoft_account.get_store_information`（有意省略）。
3. 已弃用的 `forge`/`fabric`/`quilt` 模块（含 `run_forge_installer`、`supports_automatic_install` 等），由 `ModLoader` 替代。
4. Forge 1.7.10 以下版本（分叉的过滤）；上游 8.0 恰好修复了 Forge 1.5.2 的安装。

### 5.2 移植错误与行为不一致

| 问题 | 性质 | 证据 |
|---|---|---|
| 三种微软登录类型化错误失效 | **移植错误** | [实测] T07 / T08 |
| 不读取环境/系统代理（上游 `requests` 默认读取） | **行为回退** | [实测] T09 |
| `JavaInformation` 子进程不隐藏窗口（上游 8.0 已加 `SUBPROCESS_STARTUP_INFO`） | 上游修复未移植 | [代码] `java.go:35` vs 上游 `java_utils.py:41` |
| `SkipChecks` 忽略 `.incomplete` | Go 新增功能的缺陷 | [实测] T15 |
| natives 条目重复下载主 jar 并发写同一文件（上游同样会重复下载，但直接写目标文件、没有改名步骤；上游是否也会写坏未验证） | Go 的共享临时文件 + 改名在 Windows 上会直接报错 | [实测] T10；[代码] 上游 `_helper.py:47-88` |
| Java 默认为 Temurin（上游为 Mojang 运行时） | 继承自分叉 | [代码] |
| Fabric/Quilt 用 meta API 直接写 profile（上游运行安装器 jar，需 Java） | 继承自分叉（更好） | [实测] T26 |
| `Command` 创建目录、空 UUID 时生成离线 UUID | 有意差异（文档有记录） | [代码] |
| 整合包里的空文件也会写出（上游跳过 0 字节条目） | 微小差异 | [实测] T30 |

### 5.3 上游已解决、Go 版未解决

1. Mojang 官方 Java 运行时安装（上游 `runtime.py:80`）。注意上游把 Windows ARM64 识别为 `windows-x64`（`runtime.py` 的 `_get_jvm_platform_string`），会装 x64 运行时并依赖系统仿真，这对旧版本反而更兼容；macOS ARM64 上 `jre-legacy` 为空时上游直接跳过、回退到系统 `java`。Mojang 清单中另有 windows-arm64 的 17/21/25 原生运行时（T21），MineGo 可以利用。Go 版因缺少这一提供者，在 ARM64 上只能依赖 Temurin 而缺版本（T22）。
2. 隐藏子进程控制台窗口（上游 8.0 changelog “Hide cmd on Windows”）——Go 只在 Forge/NeoForge 安装器上做了，Java 探测未做。
3. Forge 1.5.2 安装修复（上游 `d855ea3`）——Go 直接不支持 1.7.10 以下。
4. 读取系统/环境代理（`requests` 默认行为）。

### 5.4 Go 版（经分叉）领先上游之处

1. `${clientid}`、`${auth_xuid}` 被替换（上游把字面量传给游戏）——**[实测] T32**。
2. 继承版本的 jar 复制方向正确（上游 `install.py:177-182` 从不存在的子版本 jar 复制到父版本，[代码]）。
3. NeoForge 年份版本 26.2/26.3 可用（上游把所有 `26.x` 映射成 `1.26.x`，`_neoforge.py:15,31`）——但 Go 仍有 26.1.x 截断问题。
4. 下载健壮性：临时文件、重试退避、续传、连接/响应头超时、`context` 取消（上游无超时、无重试、直接覆盖目标文件）。
5. 资源下载 HTTP 错误会报错（上游静默返回）；Forge 处理器失败会报错（旧 `forge.py` 忽略）。
6. 整合包并行下载；路径防逃逸更严谨。
7. Forge/NeoForge 版本列表排序、Forge 过滤预发布。

### 5.5 两者共有的问题（MineGo 必须自己解决）

只解析一层继承；不处理旧版虚拟资源；Forge/NeoForge 在临时目录运行导致相对路径失败（上游新 `mod_loader` 同样 `cwd=root_path`/`cwd=tempdir`，**T16 为 Go 实测，上游为代码确认**）；不校验 Forge 处理器 `outputs`；没有 ARM64 natives 处理；Windows ARM64 被当作 x64；没有 XSTS `XErr` 映射；没有设备码登录；没有 CurseForge/Modrinth API；没有镜像；只校验 SHA-1 而忽略 Modrinth 的 SHA-512。

---

## 6. MyGo 集成可行性

### 6.1 框架识别

MyGo 即 `github.com/egoist/mygo`（用户已确认）。**开发基线为 v1.0.0-beta.7，采用 Native UI；正式开发期间锁定该版本，仅当新版本修复了阻塞性问题时才升级。** 开发时严格以 v1.0.0-beta.7 对应的源码、文档与示例为准，不混用旧版 API（决定见 [交接文档](../HANDOFF.md) §3.1）。

下表是评估时（2026-12-08）从 pkg.go.dev 页面与仓库文档读到的信息（**[文档]**：未运行验证）。其中部分页面对应 v0.11.1 或 v1.0.0-beta.6，开发前须按 v1.0.0-beta.7 逐项核对：

| 方面 | 文档所述 |
|---|---|
| 版本与许可证 | 评估时读到的最新版本为 `v1.0.0-beta.6`（2026-12-08，预发布；beta.1–5 发布于 12-07），此前稳定标签为 `v0.11.1`（2026-12-02）；其后发布的 `v1.0.0-beta.7` 被定为开发基线（见表后说明）；MIT 许可证；约 7.9k Star |
| 平台 | 纯 Go、无 cgo。Windows 10/11 x64/arm64（Web 页面需 WebView2 Runtime，Win11 自带；原生 UI 用 Direct3D 11）；Linux x64/arm64（Web 页面需 GTK 4.14+ 与 WebKitGTK 6.0，原生 UI 只需 GTK 4.14+）；macOS 12+（原生 UI 用 Metal，CPU 架构未写明） |
| Web 模式 | `Bind(services ...any)` 暴露 Go 服务，`mygo generate` 生成 TypeScript 客户端；Go → 页面事件：`NewEvent(name)`、`Event.Emit(w, payload)`、`EmitPage`、`Broadcast`；流式数据：`Channel[T]`、`Source[T]` |
| 线程模型 | 绑定方法**每次调用在独立 goroutine 中执行**（不在 UI 线程）；除 `App.Run` 外的所有函数和方法都可从任意 goroutine 调用——非主线程的调用会被**转发到主线程并等待结果** |
| 原生模式 | 基于 signal（`ui.NewSignal`、`Set`、`Update`）；signal 归主线程所有，后台 goroutine 需通过 `ui.Current()` 取得上下文并 `c.Post(fn)` 回到主线程；部分原生模块标注为 experimental |
| 与启动器相关的内建能力 | 窗口进度条 `Window.SetProgressBar`；托盘 `NewTray`；文件对话框；打开外部链接 `ShellModule.OpenExternal`；自定义 URL Scheme 与深链接 `RegisterURLScheme` / `OnOpenURL`；单实例 `RequestSingleInstanceLock` / `OnSecondInstance`；签名校验的自动更新（含增量）、代码签名与公证；文档中还出现 `transfer`、`netproxy` 等模块名（未阅读其内容） |

**v1.0.0-beta.7 更新要点**（据用户提供的发布说明摘要，本次未另行核实，原文见 [release v1.0.0-beta.7](https://github.com/egoist/mygo/releases/tag/v1.0.0-beta.7)）：新增 ZStack、Intrinsic Sizing、响应式 Grid 等布局能力；布局基准测试性能提升约 37 倍，测试中零内存分配；修复动态组件焦点、布局缓存、滚动动画、菜单响应式绑定等问题；修复部分主线程死锁及跨平台窗口问题。这些改进集中在 Native UI，是选定 beta.7 作为基线的主要原因。

以下结论大多与具体 GUI 框架无关。

### 6.2 能否直接作为 Go Module 引入

**[实测] T34**：可以 `go get`，编译运行正常；零依赖，不会与任何 GUI 框架冲突。但没有版本标签，只能锁定伪版本 `v0.0.0-20261108184440-bcfeaa3584e4`。

### 6.3 GUI 所需能力逐项评估

| 能力 | 现状 | 证据 | MineGo 需要补的部分 |
|---|---|---|---|
| 下载进度 | ⚠️ 有 `Progress{Status, Download, Done, Max}` 回调，但并发、无节流、计数倒退且有数据竞争；没有预先可知的总字节数；加载器安装上万次回调；NeoForge 安装器运行期间无进度 | T11、T12、T26、T27 | 事件总线：串行化、按任务聚合、10–20 Hz 节流、字节级总进度 |
| 任务取消 | ✅ `context` 取消约 130 ms 内生效，未完成标记保留，可续装；外部 Java 进程随 `CommandContext` 结束 | T13、T23 | 取消后的清理策略、UI 状态 |
| 并发安装 | ⚠️ 不同目录可并行；同一目录内存在同文件冲突 | T10、F06 | 下载引擎层按文件去重与目录级锁 |
| 实时日志 | ❌ 库不启动游戏；处理器/安装器输出只在失败时一次性返回 | [代码] `forge.go:399-412` | 进程管理、逐行日志、编码识别（T27 中 NeoForge 日志的中文设备名乱码）、令牌脱敏 |
| 账户登录 UI | ⚠️ 只有授权码流程，需要本地回调或内嵌浏览器；错误无法分类 | T06、T07 | 设备码流程（最适合桌面 GUI）、错误分类到可读提示 |
| 网络设置 | ❌ 无代理/镜像入口 | T09 | 代理与镜像配置 |
| Windows 控制台窗口 | ⚠️ 启动命令返回 `java.exe`（T25），GUI 程序直接启动会弹控制台 | T25 | 用 `javaw.exe` 或隐藏窗口启动 |

### 6.4 结论

可以直接引入来做**技术原型**（跑通“选版本 → 下载 → 启动”的工作量很小 [推断]）；但要达到 PCL 式体验，必须在库外包一层任务/事件系统、下载引擎和进程管理——而这几层正是库内部全局状态与回调设计最难绕开的地方。这进一步支持方案 C。集成方式建议：MineGo Core 对外只暴露“命令 + 事件流”，GUI（无论 MyGo 的 Web 模式还是原生模式）只订阅事件、发出命令，二者之间不共享可变状态。

结合 MyGo 文档所述的线程模型 [推断]：

- 非主线程调用会**同步等待**主线程完成，因此下载 worker 不应逐文件直接调用 `Emit`（T12 中 400 个资源就有约 2,000 次回调），否则会把下载并发变成对 UI 线程的排队等待；应由 Core 的事件总线先在后台聚合、节流，再以固定频率批量推送（Web 模式可用 `Emit`/`Channel[T]`，原生模式用 `c.Post` 更新 signal）。
- 绑定方法本身在独立 goroutine 中执行，长时间安装不会卡住界面；但文档未说明绑定调用的取消方式，所以取消应设计成显式命令（如 `CancelTask(id)`），不依赖调用中断。
- `RegisterURLScheme`/`OnOpenURL` 可用作微软授权码流程的回调方式之一，`RequestSingleInstanceLock` 可满足启动器单实例需求；`transfer`、`netproxy` 模块能否替代或辅助 MineGo 的下载引擎与代理层，需要后续阅读其文档后判断。
- 据 beta.7 发布说明，部分主线程死锁已修复。无论跨线程调用模型在 beta.7 中是否有变化，后台聚合与 UI 限频都能降低主线程负载、避免下载等工作线程被界面阻塞，因此上述建议保持不变：**MineGo Core 独立于 UI 框架；事件在后台聚合；UI 侧按固定频率在主线程更新**。

---

## 7. 实测验证摘要

完整表格与原始日志见 [测试证据](test-evidence.md)。

| 类别 | 结果 |
|---|---|
| 构建与静态检查 | build / vet / gofmt / 自带测试全部通过；12 个交叉编译目标成功 |
| 端到端（Windows x64） | 原版 1.12.2、26.3，Fabric、Quilt、NeoForge 26.3，Forge 1.20.1、1.12.2，整合包：**全部安装并启动成功** |
| 与上游一致性 | 7 个版本启动命令逐项一致；安装结果经上游校验完整 |
| Linux x64（WSL2） | 安装成功（含 Temurin tar.gz）；1.12.2 启动失败为环境问题；26.3 启动失败根因未确认（F01） |
| 已证实缺陷 | 微软登录类型化错误 ×3、无代理、无卡死超时、同路径并发冲突、数据竞争、回调失序、`SkipChecks`、NeoForge 26.1.x、相对路径（继承）、ARM64 Java 缺失 |
| 未覆盖 | macOS、ARM64 实机、真实账号、staticcheck/govulncheck、中国大陆网络环境（F01–F10） |

---

## 8. 四个方案的比较与最终结论

| 方案 | 优点 | 缺点 / 风险 | 结论 |
|---|---|---|---|
| **A 直接作为依赖** | 零成本起步；端到端已可用 | 已证实缺陷都需要改库代码才能修；全局 HTTP 客户端、平台写死、回调模型、强制 Temurin 都无法从外部绕开；无版本标签与发布承诺；单人维护 | **不合理**（只适合一次性原型） |
| **B Fork 后继续维护** | 保留提交历史；许可证允许 | 要改的部分（网络、事件、Java、编排、账户）覆盖关键路径的大部分，改完后与上游差异巨大、无法合并上游；同时继承单包全局状态的结构 | **可行但不划算** |
| **C 提取可靠模块，自建核心** | 复用经实测/对照证明正确的确定性逻辑（约三分之一代码可直接迁移，约四成可作已验证参考改写）；新核心按 GUI 需求设计，可注入、可测试；保留 BSD 声明即可 | 需要投入自研下载引擎、任务模型、Java 管理等；需要自己维护一致性测试 | **推荐** |
| **D 放弃，参考其他成熟实现** | 可借鉴成熟启动器的完整行为 | 丢掉已验证可用的 Go 代码；本次未发现、也未评估其他可直接替代的 Go 库 [推断]；大型 Java/C++/TS 启动器多为 GPL 等许可证，只能参考行为不能复制代码 [需核实] | **不必整体放弃**；但对两库都缺失的子系统（镜像、CurseForge、ARM64 natives、崩溃分析、第三方验证）应参考成熟实现的行为 |

**最终结论：采用 C，并在缺失子系统上采用 D 的“行为参考”做法。** 决策依据是 §3–§7 的代码与实测证据，而不是 Star 数或 README：该库在其覆盖范围内的确定性逻辑质量是可信的（T32、T33），但其网络、并发与运行时设计与 MineGo 的目标（PCL 级体验、跨平台、ARM64、国内网络）存在结构性冲突。

---

## 9. 复用结论（概要）

逐项清单（含行号、证据、迁移改造）见 [复用清单](reuse-checklist.md)。

### 9.1 可直接复用（A 类，约 1,700 行）

元数据结构体与参数反序列化（`manifest.go:16-215`）；继承合并（`clientjson.go:69-143`）；类路径与参数构建（`command.go:121-232`）；离线 UUID；Maven 坐标到路径；旧式 natives 选择与解压；路径防逃逸；`.mrpack` 解析与过滤；`launcher_profiles.json` 读写；Fabric/Quilt meta 安装；版本自然排序；新闻；Windows 系统版本读取；错误类型写法；默认目录；启动选项字段；微软登录 URL/PKCE/state。

迁移时只需机械性改造：平台与客户端改为注入、去掉全局变量、换包名。

### 9.2 修复后复用（B 类，约 2,200 行）

规则引擎（平台注入、arch 匹配）；继承解析（多层 + 环检测）；单文件下载逻辑（并入新引擎）；库与资源安装（计划化、去重、必需文件报错）；安装编排（与 Java 解耦、`SkipChecks`、校验缓存）；Forge 安装与处理器（绝对路径、占位符、`outputs` 校验、流式日志、推荐版本）；NeoForge（年份版本映射、绝对路径）；`ModLoader` 接口与编排；微软令牌链（按状态码与内容映射错误、XErr、设备码）；Temurin 提供者；Java 探测；整合包安装编排（多源、SHA-512）；清单查询（注入缓存/镜像、校验 SHA-1）；`Command` 入口（纯函数化、javaw）。

### 9.3 必须重新设计（C 类）

网络层与下载引擎；任务/进度/事件模型；Java 运行时管理（提供者链 + 发现 + 选择策略）；账户系统；安装编排（计划 → 差异 → 执行）；游戏进程与日志；内容平台（Modrinth/CurseForge）；镜像与网络适配；ARM64 兼容策略；旧版资源；实例与版本隔离；崩溃分析。

---

## 10. MineGo Core 架构建议

### 10.1 设计原则

1. **核心与 GUI 解耦**：Core 是纯 Go 库，对外只暴露“命令式 API + 事件流”；GUI 不直接接触下载、文件与进程。
2. **无全局可变状态**：所有依赖（HTTP 客户端、镜像表、路径、平台、日志）通过一个 `Core` 实例注入；这直接解决可测试性与多实例问题。
3. **平台是参数而不是环境**：规则、natives、Java 选择都接收 `Platform`，因此可以在 x64 CI 上为 ARM64/macOS 写单元测试。
4. **先计划、后执行**：安装 = 生成声明式计划 → 与本地状态做差异 → 交给下载引擎执行 → 后处理（natives、处理器、虚拟资源）。计划可展示、可估算总字节数、可恢复。
5. **确定性逻辑与副作用分离**：命令构建、规则、继承等是纯函数（直接复用 A 类代码）；网络、文件、进程集中在少数可替换的组件里。
6. **一致性优先**：Python 上游测试数据 + 本次对照工具作为回归基线；每个版本的启动命令都要能与参考实现对比。

### 10.2 分层与包结构

```
┌──────────────────────────────── MyGo GUI（Web 或原生模式）────────────────────────────────┐
│   页面 / 视图：版本列表、下载中心、实例、账户、设置、日志控制台                              │
└───────────────▲ 事件流（已节流、可序列化）            │ 命令（Install/Launch/Cancel…）──────┘
                │                                        ▼
┌──────────────────────────────────── minego/core（门面）───────────────────────────────────┐
│ Core{Config, HTTP, Mirrors, Platform, Paths, Logger}  ·  TaskManager  ·  EventBus           │
├──────────────┬──────────────┬──────────────┬──────────────┬──────────────┬─────────────────┤
│ instance     │ install      │ launch       │ account      │ content      │ java            │
│ 实例/隔离/设置 │ 计划→差异→执行 │ 命令构建/进程  │ 微软/离线/第三方 │ Modrinth/CF   │ 发现/提供者/选择  │
│              │ 后处理步骤     │ 日志/崩溃分析  │ 凭据存储        │ 整合包导入导出  │ ARM64 策略       │
├──────────────┴──────┬───────┴──────────────┴──────────────┴──────────────┴─────────────────┤
│ modloader（Forge/NeoForge/Fabric/Quilt，产出安装计划）     meta（清单/版本 JSON/规则/继承/资源）│
├────────────────────────────────────────────────────────────────────────────────────────────┤
│ transfer（下载引擎：镜像路由、去重、校验、续传、停滞检测、限速）   net（可注入 http.Client、代理）   │
├────────────────────────────────────────────────────────────────────────────────────────────┤
│ platform（OS/架构/仿真检测、路径、隐藏窗口、文件锁）     fsutil（原子写、路径防逃逸、哈希）          │
└────────────────────────────────────────────────────────────────────────────────────────────┘
```

建议包布局（仅示意，暂不实现）：

| 包 | 职责 | 主要来源 |
|---|---|---|
| `core` | 门面、配置、任务管理、事件总线 | 新写 |
| `meta` | 清单、版本 JSON 模型、规则、继承、资源索引、Maven 坐标 | A1、A2、A5、B1、B2、B13 |
| `transfer` | 下载引擎 | B3 思路 + 新写 |
| `net` | HTTP 客户端构造、代理（环境/系统/手动）、UA | 新写 |
| `mirror` | URL 改写表（官方、BMCLAPI、自定义）与故障切换 | 新写 |
| `install` | 安装计划、差异、后处理（natives、虚拟资源、日志配置） | A6、B4、B5 + 新写 |
| `modloader` | 各加载器的版本列表与计划生成；Forge 处理器执行器 | A10、A11、B6、B7、B8 |
| `java` | 发现、Mojang/Temurin/其他提供者、选择策略 | B10、B11 + 新写 |
| `launch` | 命令构建、进程管理、日志流、崩溃分析 | A3、A4、A16、B14 + 新写 |
| `account` | 微软（设备码 + 授权码 PKCE）、离线、第三方验证、凭据存储 | A17、B9 + 新写 |
| `content` | Modrinth、CurseForge、`.mrpack`/CurseForge 整合包 | A8、B12 + 新写 |
| `instance` | 实例、版本隔离、设置、`launcher_profiles.json` 兼容 | A9 + 新写 |
| `platform`、`fsutil` | 平台信息、Windows 注册表、隐藏窗口、原子写、路径防护、哈希 | A7、A13、A15、A18 |

### 10.3 关键接口草图（示意代码，非实现）

```go
// 平台作为参数传入，规则/natives/Java 选择都依赖它。
type Platform struct {
	OS        string // "windows" | "osx" | "linux"
	Arch      string // "x86_64" | "arm64" | "x86"
	OSVersion string
	Emulation bool   // 例如 Windows ARM64 上运行 x64 进程、macOS 上的 Rosetta
}

// 下载引擎的最小单元：一个目标文件，多源，多种校验。
type FileTask struct {
	Path     string   // 绝对路径，进入引擎前统一 Abs
	Sources  []string // 已经过镜像改写、按优先级排列
	Size     int64
	SHA1     string
	SHA512   string
	Required bool // 必需文件失败即整体失败；可选文件只记录
}

type Engine interface {
	// 同一 Path 的多个任务只下载一次（single-flight）；校验通过后才原子替换。
	Run(ctx context.Context, tasks []FileTask, task TaskHandle) error
}

// 事件：由 Core 保证同一任务内有序、并按时间窗合并；可直接序列化给 WebView。
type Event struct {
	TaskID, ParentID string
	Kind             string // started | progress | log | finished | failed | cancelled
	Stage            string // "assets" | "libraries" | "forge-processors" | ...
	Items, ItemsTotal int64
	Bytes, BytesTotal int64 // 计划阶段即可得到总量
	BytesPerSec      int64
	Message          string
	Err              *ErrorInfo // 错误码 + 可读信息，便于 GUI 本地化
}

// Java：提供者链 + 选择策略。
type JavaProvider interface {
	Name() string                                         // "mojang" | "temurin" | ...
	Supports(major int, p Platform) bool                  // 先查可用性矩阵，避免 T22 那样直接失败
	Install(ctx context.Context, major int, dir string, t TaskHandle) (JavaRuntime, error)
}

// 加载器只负责“生成计划”，下载和执行交给统一管线，避免重复校验（T26）。
type ModLoader interface {
	ID() string
	Versions(ctx context.Context, minecraft string) ([]LoaderVersion, error) // 含 stable/recommended
	Plan(ctx context.Context, minecraft, loader string) (*InstallPlan, error)
}

// 账户：错误分类为可识别的类型（应用未授权、未购买、XErr…）。
type MicrosoftAuth interface {
	StartDeviceCode(ctx context.Context) (DeviceCode, error)
	WaitDeviceCode(ctx context.Context, dc DeviceCode) (*Account, error)
	Refresh(ctx context.Context, acc *Account) (*Account, error)
}
```

### 10.4 下载引擎要点

- **可注入客户端与代理**：默认读取环境变量代理，并在 Windows 上读取系统代理设置（Go 标准库不读注册表代理，需要自己实现）；支持手动配置。
- **镜像路由**：所有 Mojang/Forge/NeoForge/Fabric/Quilt/Adoptium 地址经统一改写表生成多源列表（具体映射以 BMCLAPI 等官方文档为准），失败或过慢时切换下一源。
- **按目标路径去重**：同一文件只下载一次，直接消除 T10 类冲突；临时文件名唯一。
- **停滞检测**：N 秒无数据或速度长期低于阈值即中止本次尝试并换源（修复 T14）。
- **校验后替换**：SHA-1/SHA-256/SHA-512 校验通过后再原子替换；续传时校验 `Content-Range` 并使用 `If-Range`。
- **调度**：全局与分主机并发上限可配置；小文件（资源）与大文件（客户端 jar、运行时）分队列；字节级总进度在计划阶段即确定。
- **快速校验**：维护“大小 + 修改时间 → 哈希”缓存，启动前只做快速检查，深度校验按需执行（解决 T26 的重复哈希）。

### 10.5 任务与事件模型（GUI 契约）

- 任务树：一次“安装 Forge 1.20.1”是父任务，下含“原版文件”“Java 运行时”“Forge 安装器”“处理器”等子任务；每个任务有状态机（等待 → 运行 → 成功/失败/取消）。
- 事件总线在 Core 内部串行化并节流（例如每任务 10–20 Hz），保证终态事件必达；GUI 侧无需加锁。
- 日志是事件的一种（来自处理器、安装器、游戏进程），逐行、带来源与级别；输出前对访问令牌脱敏。
- 取消：`context` 贯穿；外部进程随取消结束；取消后保留可续装状态（沿用 `.incomplete` 思路，但由 Core 统一管理）。

### 10.6 Java 运行时与 ARM64 策略

- **提供者优先级**：用户指定 → Mojang 官方运行时（与官方启动器一致；Windows ARM64 有原生 17/21/25，T21）→ Temurin（x64 全覆盖，T22）→ 其他发行版 [待核实可用性] → 已发现的本机 Java。
- **选择策略**：按版本 JSON 的 `javaVersion.majorVersion`（缺省 8，1.6.4 等无此字段，T21）+ 平台架构 + 该版本 natives 是否支持本机架构来选择。
- **ARM64**：
  - Windows/macOS ARM64 且 ≥1.19：版本 JSON 自带 arm64 natives，用原生 JVM（T21）。
  - macOS ARM64 且 ≤1.18.2、Windows ARM64 旧版本：替换 LWJGL natives，或回退到 x64 JVM（Rosetta / Windows x64 仿真）。
  - Linux ARM64：所有版本都需要 LWJGL natives 替换（Mojang JSON 无 linux-arm64，T21）。
- **发现**：Windows 注册表、`PATH`、`JAVA_HOME`、`Program Files` 下各发行版目录、各启动器的 runtime 目录；macOS `/Library/Java/JavaVirtualMachines` 与 `java_home`；Linux `/usr/lib/jvm` 等。探测时隐藏窗口、设超时、缓存结果。

### 10.7 账户与安全

- 微软登录首选**设备码流程**（GUI 只需显示代码与链接），保留授权码 + PKCE（本地回环）作为备选；Azure 应用需要获得 Minecraft API 权限（上游 `AzureAppNotPermitted` 即对应此场景）[流程需核实]。
- 错误分类：应用未授权、未购买、刷新令牌失效、XErr（无 Xbox 档案、地区不可用、未成年需家长同意等）都映射为类型，GUI 给出可读提示。
- 令牌存入系统凭据库（Windows 凭据管理器 / macOS 钥匙串 / Linux Secret Service），日志脱敏。
- 下载的安装器与运行时都要校验；处理器 `outputs` 必须校验；不在仓库中提交二进制。

### 10.8 测试与质量保障

- **一致性测试**：翻译上游 143 个测试与测试数据；把本次的 `command_parity.py` / `install_parity.py` 思路固化为“金标准”测试（每个支持的版本生成命令快照）。
- **故障注入**：本次 `_whitebox` 中的卡死、同路径并发、取消、校验失败、代理、处理器用例直接改写为回归测试。
- **多平台 CI**：Windows x64、Windows ARM64、macOS ARM64、Linux x64、Linux ARM64；全部开启 `-race`；平台相关逻辑用注入的 `Platform` 在单一 CI 上覆盖。
- **端到端冒烟**：每晚安装并启动一组代表版本（旧版、1.20.1、最新正式版，每种加载器各一）。
- **静态分析**：vet、staticcheck、govulncheck（F05）。

### 10.9 依赖策略（尽可能纯 Go）

标准库优先；可以接受 `golang.org/x/sys`（Windows 注册表、凭据 API）与 `golang.org/x/sync`（errgroup/singleflight）；XML 用 `encoding/xml` 取代正则；Mojang 运行时使用 raw 下载地址，避免引入 LZMA；凭据存储若引入第三方库需评估是否依赖 cgo。

---

## 11. 后续开发阶段与优先级

> 优先级：**P0** = MVP 必需；**P1** = 达到 PCL 主要体验所需；**P2** = 增强。工作量为粗略量级（S/M/L）[推断]。按要求，本阶段不开始任何修复或开发。

| 阶段 | 目标 | 主要内容 | 优先级 | 量级 | 完成标准 |
|---|---|---|---|---|---|
| 0 基础 | 可测试的骨架 | 仓库与包结构；多平台 CI（含 `-race`）；迁移 A 类代码并保留 BSD 声明；翻译上游测试数据；建立命令快照与差分测试 | P0 | M | A 类代码在新包中通过上游一致性测试与本次 T32 快照 |
| 1 核心管线 | 原版安装与启动可用 | `net`/`mirror`/`transfer` 下载引擎；任务与事件总线；安装计划与校验缓存；`Platform` 注入的规则/继承（多层）；Java：Mojang + Temurin 提供者、发现、选择；进程管理与日志流 | P0 | L | Windows x64 / macOS ARM64 / Linux x64 上 1.7.10 → 26.x 代表版本安装并启动；取消/续装/卡死/代理/镜像/同路径故障注入全部通过；`-race` 无报告 |
| 2 账户 | 正版登录 | 设备码 + PKCE；错误分类与 XErr；令牌刷新；凭据存储；离线账户 | P0 | M | 模拟服务的错误路径测试通过；测试账号手动验证（F04） |
| 3 加载器 | 主流加载器 | Fabric/Quilt（A10）；Forge 新旧安装器与处理器（B6，含 `outputs` 校验、推荐版本）；NeoForge（B7，年份版本）；版本列表 UI 所需元信息 | P1 | M | 四种加载器在代表版本上安装并启动；NeoForge 26.1/26.1.1/26.1.2 映射正确；相对路径与绝对路径均可 |
| 4 GUI 集成 | MyGo Native UI | 基于 MyGo v1.0.0-beta.7（版本锁定），先按该版本核对 API；Core 事件经后台聚合、限频后在主线程更新界面；下载中心、实例列表、日志控制台、设置、Java 管理 | P1 | M | 端到端操作全部经事件驱动完成，无 UI 卡顿；UI 代码只使用 beta.7 的 API |
| 5 内容生态 | 模组与整合包 | Modrinth 搜索/安装/更新；`.mrpack` 导入导出（多源、SHA-512）；CurseForge（需 API Key）；模组管理；版本隔离 | P1–P2 | L | 主流整合包可导入并启动 |
| 6 兼容与体验 | 对标 PCL | ARM64（LWJGL 替换、x64 回退）；旧版虚拟资源；崩溃分析；第三方验证（authlib-injector）；自动更新；性能优化 | P2 | L | ARM64 兼容矩阵内版本可启动；常见崩溃可自动诊断 |

建议的里程碑：阶段 0–2 完成即形成可内测的“原版 + 正版登录”启动器；阶段 3–4 完成后达到 MVP；阶段 5–6 逐步追平 PCL。

---

## 12. 风险与待决事项

| 事项 | 说明 | 状态 |
|---|---|---|
| MyGo 版本 | 已定为 `egoist/mygo` v1.0.0-beta.7、Native UI；仍是 1.0 预发布，部分原生模块标注 experimental，API 可能继续变化；Native UI 依赖（据评估时文档）：Windows Direct3D 11、macOS 12+ Metal、Linux GTK 4.14+ | 已决定：开发期锁定 beta.7，仅为阻塞性问题升级；`transfer`/`netproxy` 模块待开发阶段评估 |
| Azure 应用与 Minecraft API 权限 | 正版登录的前置条件，影响阶段 2 时间 | 需核实流程 |
| CurseForge API Key 与分发条款 | 部分模组禁止第三方分发 | 需核实 |
| 镜像服务（如 BMCLAPI）使用条款与限流 | 国内体验的关键 | 需核实 |
| 参考实现的许可证 | GPL 等许可证的启动器只能参考行为，不能复制代码 | 需逐项核实 |
| Linux 26.3 启动失败根因 | 可能是下载并发缺陷（F01） | 待验证 |
| macOS / ARM64 实机行为 | 本次全部为推断 | 待验证（F02、F03） |
| 上游动态 | Go 版若后续修复缺陷，可按复用清单逐项吸收 | 持续关注 |

---

## 附录 A：关键证据索引

| 结论 | 代码位置 | 实测 |
|---|---|---|
| 全局 HTTP 客户端、无代理 | `mcl/net.go:27-36` | T09 |
| 无停滞超时 | `mcl/net.go:232-300` | T14 |
| 同路径并发下载 | `mcl/install.go:206-234`、`mcl/net.go:189` | T10（T38 疑似相关，未确认） |
| 进度计数数据竞争 | `mcl/install.go:181-188`、`mcl/install.go:316-327` | T11 |
| `SkipChecks` 忽略未完成标记 | `mcl/install.go:57-67` | T15 |
| 强制 Temurin | `mcl/install.go:163-170`、`mcl/command.go:63-79` | T22 |
| Windows ARM64 目录名为 windows-x64 | `mcl/runtime.go:231-251` | — |
| 规则平台写死、arch 仅 x86 | `mcl/rules.go:11-49` | — |
| 仅一层继承 | `mcl/clientjson.go:52-67` | — |
| 微软登录错误映射失效 | `mcl/msa.go:251-355,373-439`、`mcl/net.go:100-144` | T07、T08 |
| Forge 处理器在临时目录运行 | `mcl/forge.go:390,399-412`；NeoForge `mcl/neoforge.go:194` | T16 |
| 处理器 `outputs` 未校验 | `mcl/forge.go:45-50` | — |
| NeoForge 版本截断 | `mcl/neoforge.go:26,33-47` | T19、T20 |
| 加载器安装重复校验 | `mcl/modloader.go:85-130` | T26 |
| Java 探测不隐藏窗口 | `mcl/java.go:35` | — |
| 示例打印含令牌的命令 | `examples/launcher/launch.go:151` | — |
| 上游 jar 复制方向错误 | 上游 `install.py:177-182` | — |
| 上游 NeoForge 年份版本全错 | 上游 `mod_loader/_neoforge.py:15,28-31` | T20 |
| 分叉注释掉 Mojang 运行时 | 分叉 `runtime.py:232-441` | — |

（T38 与同路径并发的关联尚未确认，见测试证据 F01。）
