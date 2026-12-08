# Phase 0 报告：工程初始化与多 Agent 开发体系

> 2026-12-09，Claude 在 m1 上完成。证据标注：**[实测]** 实际运行，**[代码]** 读代码确认，**[推断]** 未验证。
> 这是 Phase 0 的一次性记录；之后的实时状态看 GitHub Issues 与 PR。

## 1. 结论

Phase 0 的交付物已完成并推送，**等待项目负责人审核**。批准后，协调者可以按 [ROADMAP.md](ROADMAP.md) 派出第一批 4 个任务（#1–#4）。
期间按项目负责人“控制工程复杂度”的要求收敛：不再扩建管理工具，任务合并为 13 个。

## 2. 交付物对照

| 要求 | 结果 | 位置 | 验证 |
|---|---|---|---|
| Git 仓库与远程 | 私有仓库 `SamuelChung2010/MineGo`，`main` 为唯一长期分支，首次提交直接推送（初始化允许） | — | [实测] |
| 目录与骨架 | Core 各包、`internal/gui`、`cmd/minego`、`tools/devflow` | [ARCHITECTURE.md](ARCHITECTURE.md) §3 | [实测] 编译与测试 |
| 锁定依赖 | Go 1.27.4（`toolchain`），MyGo v1.0.0-beta.7（`require` + `tool`，CLI 用 `go tool mygo`） | `go.mod` | [实测] CI 检查工具链一致 |
| 架构与接口 | Core 契约包与 `core.API`；已实现 `platform`、`netx`（客户端与代理）、`fsutil`（路径防护、原子写）、A1 版本类型、GUI 骨架与事件泵 | ARCHITECTURE.md、各包 doc 注释 | [实测] L1 |
| 统一规范 | AGENTS.md 是唯一规则来源；CLAUDE.md 只引用它 | [AGENTS.md](../AGENTS.md) | — |
| 双机派单与工作树 | `devflow`：doctor、status、ready、assign、start、handoff、cleanup、prune、check-repo、archcheck、labels | [WORKFLOW.md](WORKFLOW.md) | [实测] 单元测试；`ready` 对 #6 的依赖检查实际拒绝；start/handoff/cleanup 尚未真实运行（还没有任务开工） |
| CI | gofmt、tidy、三平台 vet、`mygo vet`、Core 导入规则、仓库检查、govulncheck、Linux 与 Windows 的 `-race` 测试、6 个目标交叉编译、PR 记录检查；macOS 手动触发 | `.github/workflows/ci.yml` | 首次运行结果见第 3 节 |
| 路线与任务 | Alpha 范围、时间线、验收矩阵、降级方案；13 个任务 Issue（#1–#13，全部 Backlog）；里程碑 Alpha | [ROADMAP.md](ROADMAP.md) | [实测] Issue 已创建 |
| 任务字段与状态 | Issue 表单（目标、范围、依赖、文件范围、验收、测试、参考）；11 个状态标签；PR 事件自动改状态 | `.github/` | 状态工作流未真实触发过 |

## 3. 验证记录

本地（m1，Windows 11 x64，2026-12-09）：

- gofmt、`go mod tidy -diff`、windows/linux/darwin 的 `go vet`、`go tool mygo vet ./internal/gui`、`devflow archcheck`：全部通过 [实测]。
- `go test -race -count=1 ./...`：通过 [实测]。有测试的包：platform、netx、fsutil、meta、internal/gui、devflow；其余包只有契约，还没有测试。
- `CGO_ENABLED=0` 交叉编译 `./...` 与 `cmd/minego`，6 个目标全部通过，应用大小 15.6–17.8 MB [实测]。
- Windows x64 构建打开标题为 “MineGo Launcher” 的窗口，工作集约 140 MB [实测]。
- `devflow check-repo`：首次提交的全部文件无凭据、无大于 1 MiB 的文件、无 jar/exe/zip 等 [实测]。research 的上游克隆（39.8 MB）不进仓库。

GitHub（2026-12-09）：

- 项目标签 32 个（GitHub 默认标签保留未动）、里程碑 Alpha、13 个任务 Issue [实测]。
- 只允许 Squash Merge、合并后自动删除分支、关闭自动合并 [实测]。
- 分支保护：创建规则集与读取分支保护都返回 HTTP 403（私有仓库需要 GitHub Pro 或公开）[实测]。按 [WORKFLOW.md](WORKFLOW.md) §8 的手工流程执行；规则已写好在 `.github/ruleset-main.json`，可用时一条命令启用。
- 首次 CI：结果在推送后记录于项目线程与 GitHub Actions。

## 4. 与要求不同的地方及原因

| 做法 | 原因 |
|---|---|
| 没有启用分支保护 | GitHub 对私有仓库（Free）不提供，实测 403；用手工流程 + `devflow status` 检测直接推送代替 |
| macOS 测试只手动触发；交叉编译合并成一个作业 | 私有仓库的 Actions 分钟有限，macOS 按 10 倍计费；Actions 按作业计费，合并更省 |
| Cleanup 只是 `devflow cleanup` 运行中的短暂状态 | 回收由工具一步完成，不需要人工停留在这个状态 |
| 不用 GitHub 的 “Approve” 作为审查依据 | 多个 Agent 共用一个账号，GitHub 不允许作者批准自己的 PR；以 PR 中的审查记录为准（ADR 0007） |
| 没有 LICENSE 文件 | 许可证由项目负责人决定 |
| Java 两个任务合并、离线账户并入存储任务、微软登录与 Forge 不建 Issue | 控制复杂度，Alpha 只建要做的任务 |

## 5. 遗留问题与风险

1. **时间**：关键路径 #3 → #7 → #10 → #11 → #12 串行，12/11 下午很紧 [推断]。降级顺序见 ROADMAP §5。
2. **私有仓库的成本与保护**：没有分支保护；每次完整 CI 都消耗 Windows（2 倍计费）与 Linux 分钟，Alpha 期间可能接近 Free 每月额度 [推断]。
3. **m2 未登记**，各 Agent 的额度未知，影响派单。m2 若是 Windows，跑 `-race` 需要 gcc。
4. **devflow 的 start/handoff/cleanup 只经过单元测试**，第一次真实使用是 #1–#4 开工时；出问题时先停下报告，不手工绕过。
5. research 的日志里有本机路径（含 Windows 用户名）；仓库公开前确认是否接受。
6. 微软登录（Azure 应用）、BMCLAPI 条款、许可证都在等决定（ROADMAP §6）。

## 6. 开始并行开发的条件

1. 项目负责人审核通过本报告与 ROADMAP（任务可以直接在 Issue 上修改）。
2. `main` 的首次 CI 全绿。
3. 每台参与的机器：clone 仓库、`gh auth login`、`go run ./tools/devflow doctor -set-machine mN`；m2 登记到 [MACHINES.md](MACHINES.md)（也可以先只用 m1）。
4. 协调者对 #1–#4 运行 `devflow ready` 与 `devflow assign`；每个 Agent 会话设置 `MINEGO_AGENT`，先读 AGENTS.md §0，再 `devflow start`。

## 7. 需要项目负责人决定

1. 是否批准进入并行开发，以及是否调整任务或分工。
2. 仓库可见性：公开（有分支保护、公开仓库的 Actions 免费）还是保持私有。
3. 许可证（公开前必须确定）。
4. m2 的信息与各 Agent 的额度。
5. Alpha 之后：Azure 应用注册（微软登录）、BMCLAPI 的使用条款。
