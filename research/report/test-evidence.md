# 测试证据与后续验证清单

> 评估日期：2026-12-08 · 配套文档：[评估报告](evaluation-report.md) · [复用清单](reuse-checklist.md)
>
> 本文只记录**实际执行过**的测试及其原始输出位置。所有原始日志位于 [`../verify/results/`](../verify/results/)，验证代码位于 [`../verify/`](../verify/)。

## 1. 被测对象与环境

| 项 | 值 |
|---|---|
| Go 版（被测） | `syaniclauncher/minecraft-lib-golang` @ `bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e`（2026-11-09），本地克隆 [`../upstream/minecraft-lib-golang`](../upstream/minecraft-lib-golang) |
| Python 上游 | `JakobDev/minecraft-launcher-lib` 8.0 @ `2eec8cd52dcf0f9c5e1faa92edd642252d92de80`（2025-10-30，GitHub 镜像与 Codeberg 同步、PyPI 最新同为 8.0） |
| Go 版实际移植的参考 | `syaniclauncher/minecraft-launcher-lib` 8.1 @ `f20b304578c75619e0e59fcf075c03e5bebf77c8`（= 上游 8.0 + 14 个 Syanic 提交），克隆于 [`../upstream/syanic-python-fork`](../upstream/syanic-python-fork) |
| 主机 | Windows 11 Pro 10.0.26300，x64，8 线程 |
| 工具链 | Go 1.27.4 便携版（SHA-256 已校验，位于会话临时目录，未改系统 PATH）；gcc 15.2（MSYS2 ucrt64，用于 `-race`）；Python 3.14.7 独立 venv（requests、pytest、requests-mock 等）；Java 21.0.8 / javac 21.0.8 |
| Linux | WSL2 Ubuntu 26.04.1 LTS（内核 6.18，x86_64，WSLg），运行交叉编译的验证程序 |
| 未覆盖 | macOS、任何 ARM64 实机（见第 6 节） |

**源码未被修改**：测试结束时 `git status --short` 对三个克隆均为空（Go 版仍在 `bcfeaa3`）。白盒测试通过 `go test -overlay` 把测试文件“虚拟注入”包内，不落盘到克隆目录。

## 2. 证据等级

- **[实测]**：本次实际运行得到的结果，附日志文件。
- **[代码]**：通过阅读源码确认，附 `文件:行号`（均指上面列出的提交）。
- **[推断]**：基于事实的推理，未直接运行验证；报告中会显式标注。

## 3. 复现方法

```powershell
# 1) 便携 Go 环境（任意 Go ≥ 1.24 均可），在 research/upstream/minecraft-lib-golang 下：
go build ./... ; go vet ./... ; go test -count=1 ./...
go test -race -count=1 ./...            # 需要 CGO_ENABLED=1 与 gcc
# 2) 白盒测试（不修改克隆）：
python ..\..\verify\_whitebox\make_overlay.py
go test -overlay ..\..\verify\_whitebox\overlay.json -count=1 -v -run TestVerify ./mcl
# 3) 真实下载/安装/启动（在 research/verify 下）：
go build -o mcverify.exe ./cmd/mcverify
.\mcverify.exe info
.\mcverify.exe install  -dir D:\mc-test -version 26.3
.\mcverify.exe launch   -dir D:\mc-test -version 26.3
.\mcverify.exe modloader -dir D:\mc-test -loader neoforge -mc 26.3
# 4) Python 上游对照（PYTHONPATH 指向上游克隆，需用 LF 换行检出，见 T05）：
python research\verify\python\command_parity.py <mc目录> <版本> <Go命令JSON>
python research\verify\python\install_parity.py  <mc目录> <版本>
python research\verify\python\msa_parity.py
```

## 4. 测试结果总表

| ID | 测试 | 方法 | 结果 | 证据 |
|---|---|---|---|---|
| T01 | 编译 / vet / gofmt / 自带测试 | `go build`、`go vet`、`gofmt -l`、`go test ./...` | 全部通过 | [01](../verify/results/01-baseline-build-vet-test.txt) |
| T02 | 竞态检测（自带测试） | `go test -race ./...` | 通过（自带测试不触发并发路径） | [02](../verify/results/02-race-and-coverage.txt) |
| T03 | 测试覆盖率 | `-coverpkg=./mcl` | **35.8%**；Forge/NeoForge/Fabric/Quilt 安装、微软登录网络流程、Java 发现、清单函数均为 0% | [02](../verify/results/02-race-and-coverage.txt)、[cover.out](../verify/results/cover.out) |
| T04 | 交叉编译 12 个目标 | `CGO_ENABLED=0 GOOS/GOARCH` | windows/amd64、arm64、386，linux/amd64、arm64、arm、386、riscv64、loong64，darwin/amd64、arm64，freebsd/amd64 **全部成功**（仅证明可编译） | [03](../verify/results/03-cross-compile.txt) |
| T05 | Python 上游自带测试 | pytest + coverage | LF 检出：**143 通过 + 40 子测试通过，覆盖率 98%**。首次在本机 `core.autocrlf=true` 检出下有 23 个失败，原因是测试数据被转成 CRLF 导致 SHA-1 不符，与库无关 | [05](../verify/results/05-python-upstream-pytest.txt) |
| T06 | 微软登录请求格式 | 白盒：替换 `httpClient.Transport` 返回模拟响应 | 授权码换令牌表单、PKCE、`RpsTicket=d=<token>`、XSTS、`XBL3.0 x=<uhs>;<token>`、Bearer 头均与上游一致 | [06](../verify/results/06-whitebox-msa-proxy.txt) |
| T07 | 微软登录类型化错误 | 同上，分别模拟 403（应用未授权）、404（未购买）、400 invalid_grant（刷新令牌失效） | **3 种均无法用 `errors.Is` 识别**（Go 对非 2xx 直接返回普通字符串错误） | [06](../verify/results/06-whitebox-msa-proxy.txt) |
| T08 | 同场景 Python 上游 | requests-mock 相同响应 | 上游**3 种均抛出对应类型化异常**；XSTS 401（无 Xbox 档案）两边都没有专门处理（Python 为 KeyError） | [07](../verify/results/07-python-msa-parity.txt) |
| T09 | 系统代理 | 白盒：设置 `HTTP(S)_PROXY`，对照 `ProxyFromEnvironment` 客户端 | 对照客户端经代理成功；**库的 `Transport.Proxy == nil`，完全不走代理** | [06](../verify/results/06-whitebox-msa-proxy.txt) |
| T10 | 多个库映射到同一文件的并发下载 | 白盒：本地慢速服务器 + LWJGL 主库与 3 个 natives 库 | 25 次中 1 次失败；60 次中 **3 次失败**：“The process cannot access the file because it is being used by another process.”；服务器观测到同一 jar 最多 4 个并发 GET | [08](../verify/results/08-whitebox-install.txt)、[08b](../verify/results/08b-whitebox-samepath-60.txt) |
| T11 | 进度计数数据竞争 | `-race` 运行 T10/T12 | **DATA RACE**：`install.go:185` 写 / `:187` 读，`install.go:325` 写 / `:327` 读 | [09](../verify/results/09-whitebox-race.txt) |
| T12 | 进度回调形态 | 400 个资源的本地安装 | Status 806 次、Download 802 次、Done 400 次；**最多 12 个回调同时执行**；Done 数值**倒退 43 次** | [08](../verify/results/08-whitebox-install.txt) |
| T13 | 取消 | 400ms 时 cancel | 534ms 返回 `context.Canceled`；`.incomplete` 保留、不列为已安装；再次运行 3.97s 完成并移除标记 | [08](../verify/results/08-whitebox-install.txt) |
| T14 | 下载卡死 | 服务器发 7 字节后停止 | **45 秒后仍阻塞**（无读/停滞超时）；cancel 后 1ms 返回 | [11](../verify/results/11-whitebox-stalled-download.txt) |
| T15 | `SkipChecks` | 版本 JSON + `.incomplete` 标记 + 缺失库 | **返回 nil**，但库缺失、`InstalledVersions` 不列出该版本 | [08](../verify/results/08-whitebox-install.txt) |
| T16 | Forge 处理器（伪造安装器 + 真实 javac/java） | 白盒：本地服务器提供 install_profile 与处理器 jar | 绝对路径：成功，占位符替换正确（`{MINECRAFT_JAR}`、`{SIDE}`、`{ROOT}`、`{BINPATCH}`、`[maven坐标@ext]`）；`{MINECRAFT_VERSION}`、`{LIBRARY_DIR}` 未替换。**相对路径 `.minecraft`：失败** `Could not find or load main class Proc` | [10](../verify/results/10-whitebox-forge-processors.txt) |
| T17 | 真实安装器的占位符使用 | 解析 Forge 1.20.1/1.12.2/26.3、NeoForge 21.1/26.3 的 install_profile | 上述两个占位符**只出现在 `serverJarPath`**，客户端处理器未使用 → 目前不影响客户端 | [23](../verify/results/23-real-installer-placeholders.txt) |
| T18 | 实时元数据 | `mcverify info` | 最新正式版 26.3、快照 26.4-rc-2；清单 930 个版本；本机发现 3 个 Java；新闻 100 条、补丁说明 230 条 | [12](../verify/results/12-info.txt) |
| T19 | 加载器版本列表 | `modloader -list-only` | **NeoForge：`26.1.1`、`26.1.2` 判定为不支持；`26.1` 的最新版本返回 `26.1.2.130`（属于 26.1.2）**；Forge 1.5.2 判为不支持但仍返回 50 个加载器版本 | [13](../verify/results/13-modloader-listing.txt) |
| T20 | 原始 NeoForge 版本号 | 直接查询 NeoForge API | 年份版本为 `26.1.0.x`/`26.1.1.x`/`26.1.2.x`/`26.2.0.x`/`26.3.0.x`，证实 T19 是正则 `^\d+\.\d+` 截断所致 | [35](../verify/results/35-neoforge-raw-versions.txt) |
| T21 | 版本元数据事实 | 解析 Mojang 实时 JSON | 26.3 需 Java 25；1.19+ natives 为独立库（含 windows-arm64、macos-arm64，无 linux-arm64）；≤1.18.2 为旧式 natives 无 ARM64；1.6.4 无 `javaVersion` | [14](../verify/results/14-version-facts.txt) |
| T22 | Temurin 可用性矩阵 | 与库完全相同的 Adoptium 查询 | **Windows aarch64 仅有 Java 21**；macOS aarch64 无 Java 8；Linux aarch64 齐全 | [15](../verify/results/15-adoptium-matrix.txt) |
| T23 | 安装 1.12.2 + 中途取消 + 续装 | 真实下载 | 6s 取消即返回；续装 93.7s 完成（1294 文件，188.2 MiB，含 Temurin 8） | [16](../verify/results/16-install-1.12.2.txt) |
| T24 | 安装 26.3 | 真实下载 | 214.3s 成功（5214 文件，644.1 MiB，含 Temurin 25），未触发并发错误 | [17](../verify/results/17-install-26.3.txt) |
| T25 | 离线启动 1.12.2 / 26.3 | 生成命令并启动，检测日志标记后结束进程 | 两者均成功（`Setting user`、LWJGL、`OpenAL initialized`） | [18](../verify/results/18-launch-1.12.2.txt)、[24](../verify/results/24-launch-26.3.txt)、[game-logs](../verify/results/game-logs/) |
| T26 | Fabric / Quilt（26.3） | 安装 + 启动 | 安装 15.5s / 8.2s，启动均成功；**一次加载器安装触发约 1.58 万次 Done 回调**（原版文件被完整校验 3 遍） | [25](../verify/results/25-fabric-26.3.txt)、[27](../verify/results/27-quilt-26.3.txt) |
| T27 | NeoForge 26.3 | 安装（官方安装器）+ 启动 | 安装 53.9s，其中约 38s 无任何进度回调；启动成功；日志中中文设备名出现乱码（编码问题，需启动器处理） | [26](../verify/results/26-neoforge-26.3.txt) |
| T28 | Forge 1.20.1 | 安装（处理器）+ 启动 | 186.4s 成功（含原版 1.20.1 与 Temurin 17，共 2476 文件 584.2 MiB），启动成功 | [29](../verify/results/29-forge-1.20.1.txt) |
| T29 | Forge 1.12.2（旧式安装器 spec 0） | 安装 + 启动 | 12.8s 成功，FML 14.23.5.2864 启动成功 | [31](../verify/results/31-forge-1.12.2.txt) |
| T30 | Modrinth 整合包 | 自制 .mrpack（Modrinth CDN 真实文件） | 必需模组 SHA-1 校验下载、可选模组正确排除、overrides/client-overrides 解压；启动后 Fabric 报告加载 50 个模组（含 fabric-api） | [20](../verify/results/20-mrpack-build.txt)、[28](../verify/results/28-mrpack.txt) |
| T31 | 整合包路径穿越 | 文件列表与 overrides 各含 `../` | 两者均被 `FileOutsideMinecraftDirectoryError` 拒绝，目录外无文件 | [21](../verify/results/21-mrpack-path-guard.txt) |
| T32 | 启动命令与 Python 上游逐项对比 | 同一安装目录、同一选项 | 1.12.2、26.3、Fabric、Quilt、NeoForge、Forge 1.20.1、Forge 1.12.2 共 7 个版本：**类路径与参数完全一致**；唯一差异是 Go 把 `${clientid}`、`${auth_xuid}` 替换为 `0`，上游原样传字面量 | [19](../verify/results/19-command-parity.txt)、`cmd-go-*.json` |
| T33 | 差分安装（Go 装完后让 Python 上游再装） | 记录上游实际重新下载的文件 | 1.12.2：仅 192 个、26.3：仅 411 个，**全部是上游自己的 Mojang Java 运行时**；库、资源、客户端 jar 全部被上游判定为完整且校验正确 | [22a](../verify/results/22-install-parity-1.12.2.txt)、[22b](../verify/results/22-install-parity-26.3.txt) |
| T34 | 作为 Go Module 引入 | 干净模块中 `go get ...@latest` 并运行 | 成功，但只能拿到伪版本 `v0.0.0-20261108184440-bcfeaa3584e4`（无 tag） | [34](../verify/results/34-module-import-and-not-run.txt) |
| T35 | 公开 API 清单 | Python `inspect` / `go doc -short` | 用于移植对照（见报告 §5） | [30](../verify/results/30-api-inventory.txt) |
| T36 | Linux：安装 1.12.2 + Temurin tar.gz | WSL 中运行 linux/amd64 验证程序 | 安装 83.1s 成功；tar.gz 解压后可执行位与符号链接正确、`java -version` 正常、Linux natives 正确解压 | [32](../verify/results/32-linux-wsl.txt) |
| T37 | Linux：启动 1.12.2 | WSLg | 崩溃于 LWJGL 2 `LinuxDisplay.getAvailableDisplayModes`（WSL 缺 `xrandr` 命令），**属环境问题** | [32](../verify/results/32-linux-wsl.txt) |
| T38 | Linux：安装并启动 26.3 | WSLg | 安装 220.0s 报告成功（5206 文件）；**启动崩溃 `ClassNotFoundException: org.lwjgl.sdl.SDLPlatform`**。同一 jar 在 Windows 上可正常加载该类，根因**未确认**（WSL `/tmp` 在发行版停机后被清空，崩溃报告与 jar 已丢失），见 F01 | [33](../verify/results/33-linux-wsl-26.3.txt) |

## 5. 关键测试的补充说明

- **T10 的意义**：自 1.19 起，natives 是独立库条目（如 `org.lwjgl:lwjgl:3.3.3:natives-windows`）。`installLibrary` 只用坐标前三段构造“尽力下载”URL（`install.go:206-234`），于是每个 natives 条目都会**并发地**再下载一次主 jar 到同一个 `.download` 临时文件（`net.go:189`）。真实 26.3 Windows 安装（T24）没有触发，但合成场景可稳定复现，且对平台和网速敏感。
- **T12/T11 的意义**：回调来自多个 goroutine、可并发、无节流、顺序不保证，且计数器本身存在数据竞争。GUI 必须自建串行化与节流层。
- **T26 的意义**：`installModLoader`（`modloader.go:85-130`）会对原版做 `Install` → 加载器自身流程内再 `Install` 父版本 → 最后 `installVersion(installedVersion)` 再次解析继承并 `Install` 父版本，原版文件被逐一哈希 3 次（整合包场景 4 次）。
- **T32/T33 的意义**：这是“移植是否正确”最有力的证据——在 7 个真实版本上，Go 生成的命令与上游逐项相同；安装结果被上游自身的校验逻辑判定为完整。

## 6. 未完成 / 未验证项（后续验证清单）

| ID | 内容 | 原因 | 建议做法 |
|---|---|---|---|
| F01 | 确认 T38 的根因（是否为同路径并发下载写坏 `lwjgl-sdl-3.4.3.jar`） | 证据被 WSL tmpfs 清空；按要求停止新增测试 | 在持久目录重跑 Linux 26.3 安装，安装后对全部库做 SHA-1 复核并保存 jar 与崩溃报告；再用 `GOMAXPROCS=1` 或串行下载对照 |
| F02 | macOS（x64 / Apple Silicon）实机安装与启动 | 无 Mac 设备 | CI 使用 macOS arm64 runner；重点验证 Java 8 缺失路径与旧版 natives |
| F03 | Windows ARM64、Linux ARM64 实机 | 无设备 | CI ARM runner 或实体机；验证 T22 推断（多数版本因 Temurin 缺失直接安装失败） |
| F04 | 真实微软账号登录全流程 | 按要求不使用真实凭据 | 由团队用测试账号和已获 Mojang 批准的 Azure 应用手动验证 |
| F05 | staticcheck / govulncheck | 本次会话权限策略拒绝下载运行第三方分析工具 | 在开发机或 CI 中运行；库无第三方依赖，漏洞面主要是 Go 工具链版本 |
| F06 | 两个 `Install` 并发作用于同一目录 | 未单独测试（由 T10 推断存在同类冲突） | 并发安装同一原版的不同加载器，统计失败率 |
| F07 | 中国大陆网络环境（官方源速度、Adoptium/GitHub 下载、BMCLAPI） | 测试机网络环境不同 | 在目标用户网络下测吞吐与失败率 |
| F08 | 旧版本（≤1.5.2、legacy 资源）启动 | 未测；代码确认两库都不处理 `virtual`/`map_to_resources` 资源 | 安装 1.5.2 / 1.6.4 并检查声音、语言文件 |
| F09 | Forge 处理器 `outputs` 校验缺失的实际影响 | 代码确认未实现，未构造损坏场景 | 构造处理器输出被篡改的场景 |
| F10 | GUI 程序中调用 `JavaInformation` 是否弹出控制台窗口 | 需要 windowsgui 子系统的宿主程序 | 用 `-ldflags -H=windowsgui` 构建的小程序调用验证 |

## 7. 资源占用与清理

- 会话临时目录（`C:\Users\Zhong\AppData\Local\Temp\claude\s\298040556736\scratchpad`）：游戏文件约 2.4 GB、Go 构建缓存 1.4 GB、Go 工具链 268 MB、Python venv 37 MB。可整体删除，不影响本报告。
- 项目内 `research/upstream`（三个只读克隆，约 39 MB）与 `research/verify`（验证代码与日志）。若 MineGo 仓库将来 `git init`，建议把 `research/upstream/` 加入 `.gitignore`，避免把嵌套仓库提交进去。
- WSL 中的 `/tmp/minego-verify` 已随发行版停机自动清除；未改动 WSL 系统包与用户目录。
