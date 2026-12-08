# research/ —— MineGo Core 选型评估资料

| 路径 | 内容 |
|---|---|
| [HANDOFF.md](HANDOFF.md) | **交接状态**：用户要求、当前进度、核心决策、关键发现、环境重建、待决事项——新会话/新 Agent 先读这个 |
| [report/evaluation-report.md](report/evaluation-report.md) | **完整评估报告**：源码质量、功能完整性、与 Python 上游对比、MyGo 集成、方案结论、MineGo Core 架构与开发阶段 |
| [report/reuse-checklist.md](report/reuse-checklist.md) | **复用清单**：直接复用 / 修复后复用 / 必须重新设计 / 不复用，逐项附源码行号与证据 |
| [report/test-evidence.md](report/test-evidence.md) | **测试证据**：38 项测试结果、复现方法、后续验证清单（F01–F10）、资源清理说明 |
| [verify/results/](verify/results/) | 所有测试的原始输出、启动命令快照（`cmd-go-*.json`）、游戏日志、覆盖率文件 |
| [verify/cmd/mcverify/](verify/cmd/mcverify/) | 端到端验证程序（安装、命令、离线启动、加载器、整合包、Java 运行时） |
| [verify/_whitebox/](verify/_whitebox/) | 通过 `go test -overlay` 注入的白盒故障测试（不修改被测仓库） |
| [verify/python/](verify/python/) | 与 Python 上游的对照脚本与测试素材生成脚本 |
| `upstream/` | 三个只读克隆：Go 版、JakobDev 上游、Syanic 的 Python 分叉（评估结束时 `git status` 均为干净） |

注意：`upstream/` 内是嵌套的 git 仓库。若 MineGo 项目根目录将来初始化为 git 仓库，建议把 `research/upstream/` 加入 `.gitignore`。
