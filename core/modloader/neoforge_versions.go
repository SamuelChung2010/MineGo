package modloader

import (
	"strconv"
	"strings"
)

// neoGame decodes the game components before the build number. In the
// year scheme the patch is always present, even for releases named "26.1".
func neoGame(version string) string {
	numeric, _, _ := strings.Cut(version, "-")
	parts := strings.Split(numeric, ".")
	for _, p := range parts {
		if p == "" || len(digitRun(p)) != len(p) {
			return ""
		}
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return ""
	}
	// NeoForge's original 1.20.1 builds kept Forge's 47.x numbering.
	if major == 47 && len(parts) == 3 {
		return "1.20.1"
	}
	if major >= 26 {
		if len(parts) != 4 {
			return ""
		}
		if parts[2] == "0" {
			return strings.Join(parts[:2], ".")
		}
		return strings.Join(parts[:3], ".")
	}
	if len(parts) != 3 {
		return ""
	}
	if parts[1] == "0" {
		return "1." + parts[0]
	}
	return "1." + strings.Join(parts[:2], ".")
}
