# 0011 MyGo 与 CLI 升级并锁定到 v1.0.0-beta.14

- 状态：已采纳
- 日期：2026-12-18
- 决定者：项目负责人（经协调会话转达，见 [任务 #115](https://github.com/SamuelChung2010/MineGo-Launcher/issues/115)）
- 修订：[0001](0001-mygo-native-ui-locked.md) 的锁定版本、[0010](0010-upgrade-mygo-beta13.md) 的锁定版本

## 背景

MineGo 用 MyGo 的 Secrets 保存微软账号令牌，并在游戏运行时隐藏启动器窗口。beta.14 在这两处都有改进，
另外还修复了 Windows 窗口打开和隐藏标题栏下的问题。项目负责人批准在下一个版本中采用 beta.14。

## 决定

在 `go.mod` 中精确锁定 `github.com/egoist/mygo v1.0.0-beta.14`，保留
`tool github.com/egoist/mygo/cmd/mygo`，让 CLI 使用同一版本。本次升级不使用新 API。
后续升级仍须项目负责人批准并附 ADR，按共享契约流程审查并做 UI 回归。

## 理由与证据

- 凭据：Windows 和 macOS 上，Secrets 读写令牌用过的缓冲区会先清零再释放（[egoist/mygo#3985](https://github.com/egoist/mygo/pull/3985)）。
- 隐藏窗口：窗口不可见时，移除的节点和样式在空闲时就会释放，不必等到下一帧（[#3902](https://github.com/egoist/mygo/pull/3902)）。
  这样游戏运行、启动器隐藏期间，界面的内存不会一直增长。
- Windows：首帧会等待 GPU 绘制完成，窗口打开时不再先显示白屏或黑屏（[#3814](https://github.com/egoist/mygo/pull/3814)、[#3768](https://github.com/egoist/mygo/pull/3768)）；
  Win10 上隐藏标题栏的窗口，左右两侧的缩放热区收窄一半，贴边内容更容易点到（[#3943](https://github.com/egoist/mygo/pull/3943)）。
- 列表：`ui.Reconcile` 不再改写调用方传入的切片（[#3837](https://github.com/egoist/mygo/pull/3837)，任务页的行列表使用了它）；
  虚拟列表在行移动时复用已测量的高度（[#3991](https://github.com/egoist/mygo/pull/3991)）。
- 兼容性：beta.13 到 beta.14 共 279 个提交。对 MineGo 用到的 6 个 MyGo 包运行 apidiff，只有一处不兼容：
  `SecretsModule.Set` 增加了可变参数 `...SecretOptions`（[#3958](https://github.com/egoist/mygo/pull/3958)）。
  调用处不受影响，但 `internal/mygoadapter` 用来替换测试后端的接口需要加上这个参数。不传选项时，存储行为与之前相同。
- 依赖与许可证：两个版本的 LICENSE 和 MyGo 自己的 `go.mod` 都没有变化。MineGo 的 `go.mod`/`go.sum` 只有 MyGo 一行变化。
- 验证：分级验证结果见 #115 关联的 PR。

## 放弃的方案

继续使用 beta.13：上述修复会被推迟，而且凭据缓冲区清零属于安全改进。
借这次升级启用 `SecretOptions.ThisDeviceOnly`：在 macOS 上需要配置签名的钥匙串访问组，否则会失败。这不属于本次升级的范围，以后另开任务评估。

## 影响与回滚

最低系统要求不变（macOS 13）。已保存的凭据格式不变，不需要迁移。

如果发现回归，revert #115 的 squash 提交，即可同时恢复 beta.13、原来的 CLI 和适配代码。
