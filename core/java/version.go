package java

import (
	"bufio"
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

var (
	// versionBannerRe matches `openjdk version "21.0.8"` or `java version "1.8.0_451"`.
	versionBannerRe = regexp.MustCompile(`(?i)\bversion\s+"([^"]+)"`)
	// versionSplitRe splits version strings into numeric/alphanumeric segments.
	versionSplitRe = regexp.MustCompile(`[._\-+u]+`)
)

// ParseMajor extracts the Java feature/major version from a version string.
//
// Supported forms include legacy "1.8.0_412" / "1.8" (-> 8), modern "17.0.12" /
// "21.0.8" / "25.0.5.1-1" / "21-ea" (-> 17, 21, 25), and Mojang manifest
// legacy tags like "8u51-cacert462b08" / "8u202" (-> 8). Returns 0 when the
// string does not begin with a valid Java version.
func ParseMajor(version string) int {
	v := strings.TrimSpace(version)
	if v == "" {
		return 0
	}
	parts := versionSplitRe.Split(v, -1)
	if len(parts) == 0 || parts[0] == "" {
		return 0
	}
	first, err := strconv.Atoi(parts[0])
	if err != nil || first <= 0 {
		return 0
	}
	if first == 1 {
		if len(parts) < 2 {
			return 0
		}
		second, err := strconv.Atoi(parts[1])
		if err != nil || second <= 0 {
			return 0
		}
		return second
	}
	return first
}

// ParseArch normalizes JVM / OS architecture strings into platform.Arch.
// Unknown values return "".
func ParseArch(s string) platform.Arch {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "x86_64", "amd64", "x64", "x86-64":
		return platform.X86_64
	case "aarch64", "arm64":
		return platform.ARM64
	case "x86", "i386", "i486", "i586", "i686", "386", "x32":
		return platform.X86
	default:
		return ""
	}
}

// CompareVersion compares two Java version strings by their numeric segments,
// returning -1, 0 or +1.
func CompareVersion(a, b string) int {
	if a == b {
		return 0
	}
	pa := versionSplitRe.Split(strings.TrimSpace(a), -1)
	pb := versionSplitRe.Split(strings.TrimSpace(b), -1)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		if sa == sb {
			continue
		}
		na, erra := strconv.Atoi(sa)
		nb, errb := strconv.Atoi(sb)
		if erra == nil && errb == nil {
			if na < nb {
				return -1
			}
			if na > nb {
				return 1
			}
			continue
		}
		if sa < sb {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	return 1
}

// parseRelease parses a JDK/JRE "release" file into version, major, arch and
// vendor. Missing fields are left at their zero values.
func parseRelease(data []byte) (version string, major int, arch platform.Arch, vendor string) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val := unquoteReleaseValue(strings.TrimSpace(raw))
		switch key {
		case "JAVA_VERSION":
			version = val
			major = ParseMajor(val)
		case "OS_ARCH":
			arch = ParseArch(val)
		case "IMPLEMENTOR":
			vendor = val
		}
	}
	return version, major, arch, vendor
}

func unquoteReleaseValue(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	return s
}

// parseProbeOutput extracts version, major, arch, vendor and java.home from
// the combined output of `java -XshowSettings:properties -version`.
func parseProbeOutput(out string) (version string, major int, arch platform.Arch, vendor, home string, ok bool) {
	var osArch, dataModel string
	var saw32Bit, saw64Bit bool

	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if k, v, hasEq := strings.Cut(line, "="); hasEq {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			switch k {
			case "java.version":
				version = v
			case "java.vendor":
				vendor = v
			case "java.home":
				home = v
			case "os.arch":
				osArch = v
			case "sun.arch.data.model":
				dataModel = v
			}
			continue
		}
		if version == "" {
			if m := versionBannerRe.FindStringSubmatch(line); len(m) == 2 {
				version = strings.TrimSpace(m[1])
			}
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "64-bit") {
			saw64Bit = true
		} else if strings.Contains(lower, "32-bit") || strings.Contains(lower, "client vm") {
			saw32Bit = true
		}
	}

	major = ParseMajor(version)
	if major <= 0 {
		return "", 0, "", "", "", false
	}

	arch = ParseArch(osArch)
	if dataModel == "32" || (arch == "" && saw32Bit) {
		arch = platform.X86
	} else if arch == "" && (dataModel == "64" || saw64Bit) {
		arch = platform.X86_64
	}
	return version, major, arch, vendor, home, true
}
