# MineGo Launcher

轻量、跨平台、开源的 Minecraft Java 版启动器，体验向 PCL 看齐。Go + [MyGo](https://github.com/egoist/mygo)
v1.0.0-beta.7 原生 UI，Core（`core/...`）独立于界面框架。

**现状：Phase 0（工程骨架）。** 还不能安装或启动游戏；首个 Alpha 的范围与计划见 [docs/ROADMAP.md](docs/ROADMAP.md)。

## 构建与运行

需要 Go 1.27.4（`go.mod` 的 `toolchain` 会自动获取）与 git。

```powershell
go build ./...                       # 编译全部包
go test ./...                        # 单元测试（-race 需要 cgo 与 gcc）
go tool mygo dev                     # 运行桌面应用（MyGo CLI 由 go.mod 的 tool 指令锁定版本）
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

许可证尚未确定，发布前补充。第三方代码与依赖的许可证见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
