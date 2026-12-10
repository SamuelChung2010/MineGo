# 0008 Alpha 前升级 MyGo 到 v1.0.0-beta.10 并锁定

- 状态：已采纳
- 日期：2026-12-10
- 决定者：项目负责人（2026-12-10 批准解除 beta.8 锁定；任务 #44）
- 修订：[0001](0001-mygo-native-ui-locked.md) 锁定的版本；0001 的其余决定不变

## 背景

ADR 0001 把 MyGo 锁定在 v1.0.0-beta.8，Alpha 发布前不再升级。Alpha 打包（#12）之前，上游发布了 v1.0.0-beta.10，
修复了几处 Windows 用户能直接看到的问题。

## 决定

- 在 Alpha 打包（#12）之前，`go.mod` 升级到 `github.com/egoist/mygo v1.0.0-beta.10`；
  `tool github.com/egoist/mygo/cmd/mygo` 随之使用同版本 CLI。
- 锁定 beta.10 直到 Alpha 发布；之后的升级仍按 ADR 0001 的规则。只参考 beta.10 的源码、文档与示例。

## 理由

- 兼容：对比 beta.8 和 beta.10，未发现 MineGo 使用的 API 有不兼容变化；新增接口包括 `PresentSheet`、`SheetOptions`/`Sheet`、`(*ui.Tester).SurfaceScrollsAt` 等（项目协调会话与 Codex 审查对比过两版源码；这几个新增接口在本机模块缓存中核对过）。
  两版 MyGo 的 `LICENSE` 与 `go.mod` 逐字节相同，依赖集合不变；`go mod tidy` 后 MineGo 的 `go.mod`/`go.sum` 只有 MyGo 自己的行变化。
- 修复（Windows）：首帧白闪（egoist/mygo#3234）、精确式触摸板滚动（egoist/mygo#3209）、Windows 10 隐藏标题栏时的窗口边缘
  （[发布说明](https://github.com/egoist/mygo/releases/tag/v1.0.0-beta.10)）。
- 外观：内置控件改为跟随 `Theme.Radius`；MineGo 没有设置 Theme，界面不应有可见变化。
- 验证：L0–L3 的命令与结果见 #44 的 PR。

## 放弃的方案

保持 beta.8 到 Alpha：首个 Alpha 会带着上游已修复的 Windows 问题发布。

## 影响

- 写明锁定版本的地方一并改为 beta.10：AGENTS.md、README.md、THIRD_PARTY_NOTICES.md、docs/ARCHITECTURE.md、
  `internal/gui` 的包注释、`devflow doctor` 的版本检查。
- 回滚：Alpha 前若发现回归，还原本次 PR（`go.mod`/`go.sum` 回到 beta.8），界面代码不需要改。
