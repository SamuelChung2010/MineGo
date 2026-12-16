// Package version holds MineGo Launcher's version for both commands
// (cmd/minego and cmd/minego-cli), which pass it to Core as
// core.Deps.LauncherVersion: it names MineGo to servers in the User-Agent
// registered with MCIM, "MineGo/<version>" (ADR 0009).
package version

// MicrosoftClientID is the public Azure application ID, supplied at link time
// with -X github.com/SamuelChung2010/MineGo/internal/version.MicrosoftClientID=...
// Leave empty until the project owner supplies MineGo's own registration.
var MicrosoftClientID = ""

// Launcher is the app's version. It must equal "version" in mygo.json, which
// names the installer; a test checks that they match, so change both together.
const Launcher = "0.1.0-alpha.1"
