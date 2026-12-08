// Package mygoadapter implements Core's injection points with MyGo's
// non-UI modules, so that Core itself never imports the UI framework
// (ADR 0002, decision D5 of research/HANDOFF.md §3.1).
//
// Only cmd/minego and cmd/minego-cli import this package.
//
// Evaluated in Phase 0 (docs/ARCHITECTURE.md §7):
//   - netproxy: adopted. It resolves the system proxy (environment first,
//     then WinHTTP / CFNetwork / GIO settings with PAC and WPAD), which the
//     evaluated library ignored (T09). Standard library and purego only.
//   - transfer: not applicable. It is the clipboard and drag-and-drop data
//     model (MyGo docs/data-transfer.md), not a download engine; Core's
//     download engine stays in core/download.
//   - secrets (mygo.Secrets…): candidate for account.SecretStore when
//     Microsoft login lands; evaluate in that task.
package mygoadapter

import (
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/egoist/mygo/netproxy"
)

// SystemProxy is the system proxy resolver to pass as core.Deps.Proxy.
var SystemProxy netx.ProxyFunc = netproxy.Proxy
