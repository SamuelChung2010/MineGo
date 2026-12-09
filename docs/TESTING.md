# 测试与质量门槛

## 1. 四个验证级别

| 级别 | 含义 | 怎么证明 | 谁/哪里 |
|---|---|---|---|
| **L0 编译通过** | 6 个桌面目标都能编译（windows/linux/darwin × amd64/arm64，`CGO_ENABLED=0`） | CI `Cross-build` | CI |
| **L1 单元测试通过** | 包内逻辑在注入的假依赖下正确；不联网、不启动游戏 | `go test -race ./...`（CI：Linux + Windows） | 本机 + CI |
| **L2 集成测试通过** | 多个 Core 包一起工作：本地 `httptest` 服务器模拟 Mojang/镜像/Adoptium，真实文件系统，真实子进程（如假的 Java 程序） | `go test -race ./...` 中带 `Integration` 前缀的测试；需要外网的用 `MINEGO_ONLINE=1` 开启 | 本机 + CI（离线部分） |
| **L3 实机运行验证通过** | 真实网络、真实 Java、真实 Minecraft：安装并启动到**游戏主菜单**（截图为证），再从主菜单正常退出（退出码 0、日志有 `Stopping!`、没有新的崩溃报告）；只出现 `Setting user` 不算通过；GUI 在真实窗口中可用 | 按 §5 的验收步骤，在 Issue/PR 中附日志或截图位置 | 指定开发机（MACHINES.md） |

规则：

- PR 与 Issue 中**只勾选实际执行过的级别**，写明平台与命令；没执行的写“未执行”及原因。CI 绿 ≠ L3。
- 功能“完成”至少需要任务验收标准中列出的级别。Alpha 的 P0 功能都要求 Windows x64 的 L3（ROADMAP §4）。
- 发现缺陷时记录是在哪一级发现的（缺陷模板），用于改进前面的测试。

## 2. CI 门槛（`.github/workflows/ci.yml`）

每个非草稿 PR 与每次推送 main：

| 作业 | 内容 |
|---|---|
| Checks | 工具链与 go.mod 一致；`gofmt`；`go mod tidy -diff`；windows/linux/darwin 三平台 `go vet`；`go tool mygo vet ./internal/gui`；`devflow archcheck`（Core 导入规则）；`devflow check-repo`（凭据、>1 MiB 文件、jar/exe/zip 等禁止文件）；govulncheck |
| Test (Linux)、Test (Windows) | `go build ./...`；`go test -race -count=1 ./...`（含 MyGo 原生 UI 的 `ui.NewTester` 测试） |
| Cross-build | 一个作业依次为 6 个目标编译全部包与 `cmd/minego`（Actions 按作业计费，合并成一个作业更省） |
| Test (macOS) | 仅手动触发（私有仓库的 macOS 分钟按 10 倍计） |
| Task record | PR 来自 `task/NNN-slug`、正文 `Refs #NNN`、填写 Agent 与 Machine、不用关闭关键字 |

本地提交前至少运行：`gofmt -l .`、`go vet ./...`、`go test -race ./...`（改了 GUI 再加 `go tool mygo vet ./internal/gui`）。
Windows 上 `-race` 需要 cgo 与 gcc（m1 使用 MSYS2 ucrt64 的 gcc）。

## 3. 测试约定

- 单元测试不访问网络：用 `httptest.Server` 模拟服务，数据放在包内 `testdata/`（`.gitattributes` 保证字节不被改动）。
- 不用 `time.Sleep` 等待：等通道、条件或事件；超时只用来把挂起变成失败。MyGo 界面测试用 `Tester.Advance` 推进虚拟时钟。
- 平台相关逻辑用注入的 `platform.Platform` 为 Windows/macOS/Linux × x64/ARM64 各写用例，不依赖运行测试的机器。
- jar、zip、natives 等在测试里于临时目录生成；仓库不放二进制。
- 并发代码必须有 `-race` 下的并发测试；审计中的故障场景要变成回归测试：
  T10（同一文件被多个库并发下载）、T11/T12（进度计数竞争与回调乱序）、T13（取消与续装）、T14（下载卡死）、
  T15（`.incomplete` 标记）、T09（代理）、T16（相对路径的游戏目录）、T07（微软登录错误分类，登录任务开始时）。
  参考实现在 `research/verify/_whitebox/`。
- 启动命令金标准：`research/verify/results/cmd-go-*.json`（7 个版本，T32 已与 Python 上游逐项一致）。命令构建任务把它们
  规范化（路径替换为占位符）后放入 `core/launch/testdata/`，逐项比较。
- Python 上游（BSD-2）的 143 个测试与 `tests/data` 可翻译为规则、继承、natives、mrpack 的一致性测试；翻译时注明来源。

## 4. MyGo 原生 UI 测试

- 每个页面有 `ui.NewTester` 测试：点击、输入、断言文本，结尾检查 `tt.Untracked()` 为空。
- 页面依赖 `core.API` 的假实现，模拟进度、失败、取消，不启动真实 Core。
- `go tool mygo vet ./internal/gui` 在 CI 中运行，必须干净。
- 真实窗口（L3）：在 m1（Windows x64）上 `go tool mygo dev` 或安装包运行，检查布局、高 DPI、深浅色、下载中界面不卡顿。

## 5. 实机验收（L3）步骤

在指定机器的**干净游戏目录**中（不要用个人的 `.minecraft`），用离线账户（只用于本地测试，不连接需要正版验证的服务器）：

1. 安装并启动 Alpha 验收矩阵中的每个版本（ROADMAP §4），每个版本：安装耗时、文件数、字节数、进入主菜单的截图；在主菜单点“退出游戏”后的退出码、日志末尾（含 `Stopping!`）、`crash-reports/` 中有无新文件。
2. 安装中途取消，再继续，确认完成且未重复下载已校验文件。
3. 断网/卡住的源：确认停滞检测在设定时间内换源或报错，界面不卡死。
4. 系统代理开启时（m1 本机使用本地代理）安装成功。
5. 结果写在验收 Issue 的评论中，附日志文件位置（不提交到仓库，除非是脱敏后的小文本证据）。

## 6. 依赖与敏感信息检查

- `govulncheck`（CI）：只报告代码实际可达的漏洞；工具链自身的漏洞通过升级 `go.mod` 的 `toolchain` 修复（共享契约，需协调者同意）。
- `devflow check-repo`（CI、提交前）：凭据模式（GitHub/AWS/Anthropic/OpenAI 密钥、JWT、私钥、CurseForge 密钥、微软刷新令牌、
  赋值形式的 secret/password）、大于 1 MiB 的文件、jar/exe/dll/zip/mrpack/pfx 等禁止类型、`.env`。测试中的假凭据在同一行写
  `devflow:allow-secret`。
- 新增依赖：在 PR 中列出模块、版本、许可证，更新 THIRD_PARTY_NOTICES.md；Core 只能用标准库与 `golang.org/x/*`（archcheck）。
