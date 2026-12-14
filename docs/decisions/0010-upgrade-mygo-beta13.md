# 0010 MyGo 与 CLI 升级并锁定到 v1.0.0-beta.13

- 状态：已采纳
- 日期：2026-12-14
- 决定者：项目负责人（经协调会话转达，见 [任务 #89](https://github.com/SamuelChung2010/MineGo-Launcher/issues/89)）
- 修订：[0001](0001-mygo-native-ui-locked.md) 的锁定与升级规则、[0008](0008-upgrade-mygo-beta10.md) 的锁定版本

## 背景

alpha.1 使用 MyGo beta.10。启动游戏后，启动器可能长时间在后台空闲。上游已改进 Windows 空闲时的渲染和资源回收，
也修复了用户浏览长列表时可能遇到的滚动位置跳动。项目负责人批准在 alpha.2 采用这些修复。

## 决定

在 `go.mod` 中精确锁定 `github.com/egoist/mygo v1.0.0-beta.13`，保留现有的
`tool github.com/egoist/mygo/cmd/mygo`，让 CLI 使用同一版本。沿用原生 UI 和现有 API。
后续升级须项目负责人批准并附 ADR，按共享契约流程审查并做 UI 回归。

## 理由与证据

- Windows 空闲时[降低帧率](https://github.com/egoist/mygo/pull/3370)并[释放闲置纹理](https://github.com/egoist/mygo/pull/3628)，
  预期可减少空闲开销。实际节省幅度未经量化。
- 上游还加入了[窗口打开动画](https://github.com/egoist/mygo/pull/3638)，修复了[列表重新渲染后保持滚动位置](https://github.com/egoist/mygo/pull/3471)、
  缩放时文字对齐、焦点与 Esc 处理，以及 macOS 窗口最大化和隐藏后重显的问题。
- #89 记录的 Linux 预评估以 `923e130` 为基线，构建、`cmd/minego` 的 Windows 和 macOS 交叉编译、Go 与 MyGo 静态检查及测试均通过。
  本次升级的分级验证结果见 #89 关联 PR。
- 对比模块缓存，两个版本的 MIT 许可证文件相同。beta.13 要求 `golang.org/x/sys v0.50.0`，
  `go mod tidy` 后除 MyGo 外，只有该间接依赖从 v0.48.0 升至 v0.50.0。

## 放弃的方案

继续使用 beta.10 会把上述修复推迟到 alpha.2 之后。在启动器中自行实现空闲渲染策略还会让应用承担框架的资源管理职责。

## 影响与回滚

上游自 beta.11 起[要求 macOS 13](https://github.com/egoist/mygo/pull/3256)。MineGo 已在 `mygo.json` 中指定 13.0，
发布工作流和 macOS 打包脚本均未指定更低版本，现有最低系统要求不变。

若发现回归，回退 #89 的 squash 提交即可同时恢复 beta.10、原 CLI 和间接依赖版本。无需迁移界面代码或用户数据。
