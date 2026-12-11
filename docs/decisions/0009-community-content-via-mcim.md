# 0009 社区资源只经 MCIM 访问

- 状态：已采纳
- 日期：2026-12-11
- 决定者：项目负责人（2026-12-11 决定 Alpha 包含社区资源，并向 MCIM 登记 MineGo；任务 #49）

## 背景

项目负责人 2026-12-11 决定 Alpha 包含社区资源：Mod、整合包、数据包、资源包、光影的搜索与下载，来源是 Modrinth 与 CurseForge。

- Modrinth 的 API 公开、不需要密钥，但在国内访问慢、不稳定。
- CurseForge 的官方 API 需要 API Key，开源客户端无法安全地内置密钥。
- MCIM 是两者的镜像（`mod.mcimirror.top/modrinth/...`、`mod.mcimirror.top/curseforge/...`），国内可用，客户端不需要
  CurseForge 的 API Key。使用条款（见 #49）：先在 MCIM 的 `mcim-rust-api` 仓库 #12 登记客户端名称与 User-Agent；
  不改写 API；不改写 `mediafilez.forgecdn.net`；其余按 MCIM 文档。

## 决定

- 社区资源的搜索、分类、项目、文件与依赖都经 MCIM：Modrinth 走 `/modrinth/...`，CurseForge 走 `/curseforge/...`。
- Modrinth：经 MCIM 失败时回退官方（`api.modrinth.com`，文件用官方 CDN）。
- CurseForge：不回退官方 API（没有可以公开的 API Key）。只搜 CurseForge 时失败即报错；搜全部来源时返回 Modrinth 的结果，
  并在 `content.SearchResult.Failed` 中写明失败的来源与原因，由界面提示。
- User-Agent 为 `MineGo/<版本>`（`netx.UserAgent`）。版本来自 `core.Deps.LauncherVersion`，即 `internal/version.Launcher`，
  与 `mygo.json` 的 `version` 一致；项目负责人已于 2026-12-11 按此格式登记。用户在设置里填写了 User-Agent 时用用户填写的。
- 图标等图片也由 Core 获取（`core.API.Image`，磁盘缓存），前端不直接联网。

## 理由

- 一套接口覆盖两个平台，国内速度有保障，开源代码里不放密钥。
- Modrinth 有官方回退，MCIM 不可用时仍能用。CurseForge 没有合规的官方回退，部分失败要让用户看到，而不是静默地少一些结果。
- 固定、可识别的 User-Agent 是 MCIM 的登记要求。

## 放弃的方案

- 只用官方 API：国内访问 Modrinth 慢；CurseForge 需要内置密钥。
- 在客户端内置 CurseForge API Key：开源后必然泄露。
- 自建代理：要运维服务器并保管密钥，Alpha 前做不完。

## 影响

- 实现在 #51（`core/content`：MCIM 客户端、分类表 `category.go`、图标缓存、安装到实例）；整合包 #54 复用它。
- `netx.DefaultUserAgent` 改为 `netx.UserAgent(version)`。发版时 `mygo.json` 与 `internal/version` 一起改，测试检查两者一致。
- 界面要显示 `SearchResult.Failed`。
- MCIM 的条款或登记信息变化时，更新本 ADR。
