package java

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

type fakeRegistry struct {
	subkeys map[regLookup][]string
	values  map[regValueLookup]string
}

type regLookup struct {
	root RegRoot
	view RegView
	path string
}

type regValueLookup struct {
	root RegRoot
	view RegView
	path string
	name string
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{
		subkeys: make(map[regLookup][]string),
		values:  make(map[regValueLookup]string),
	}
}

func (r *fakeRegistry) add(root RegRoot, view RegView, base, sub, suffix, name, val string) {
	lk := regLookup{root: root, view: view, path: strings.ToLower(base)}
	if !slices.Contains(r.subkeys[lk], sub) {
		r.subkeys[lk] = append(r.subkeys[lk], sub)
	}
	full := base + `\` + sub
	if suffix != "" {
		full += `\` + suffix
	}
	r.values[regValueLookup{root: root, view: view, path: strings.ToLower(full), name: strings.ToLower(name)}] = val
}

func (r *fakeRegistry) Subkeys(root RegRoot, path string, view RegView) ([]string, error) {
	list, ok := r.subkeys[regLookup{root: root, view: view, path: strings.ToLower(path)}]
	if !ok {
		return nil, errors.New("key not found")
	}
	return slices.Clone(list), nil
}

func (r *fakeRegistry) StringValue(root RegRoot, path, name string, view RegView) (string, error) {
	v, ok := r.values[regValueLookup{root: root, view: view, path: strings.ToLower(path), name: strings.ToLower(name)}]
	if !ok {
		return "", errors.New("value not found")
	}
	return v, nil
}

func addFakeJDK(fsys *memFS, home, version, arch, vendor string, withJavaw bool) {
	exe := "java"
	if fsys.os == platform.Windows {
		exe = "java.exe"
	}
	fsys.addFile(pJoin(fsys.os, home, "bin", exe), "fake-java-"+version)
	if withJavaw && fsys.os == platform.Windows {
		fsys.addFile(pJoin(fsys.os, home, "bin", "javaw.exe"), "fake-javaw-"+version)
	}
	rel := "IMPLEMENTOR=\"" + vendor + "\"\nJAVA_VERSION=\"" + version + "\"\nOS_ARCH=\"" + arch + "\"\n"
	fsys.addFile(pJoin(fsys.os, home, "release"), rel)
}

func TestDiscoverWindows(t *testing.T) {
	plat := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	fsys := newMemFS(platform.Windows)
	reg := newFakeRegistry()

	// 1. MineGo managed runtime (complete) + incomplete runtime (must be skipped).
	addFakeJDK(fsys, `C:\MineGo\runtimes\mojang\java-runtime-delta\windows-x64`, "21.0.13", "amd64", "Mojang", true)
	addFakeJDK(fsys, `C:\MineGo\runtimes\mojang\java-runtime-gamma\windows-x64`, "17.0.21", "amd64", "Mojang", true)
	fsys.addFile(`C:\MineGo\runtimes\mojang\java-runtime-gamma\windows-x64\.incomplete`, "incomplete")

	// 2. Registry entries across JavaSoft, Eclipse Adoptium, Microsoft, Zulu, BellSoft, plus 32-bit view.
	addFakeJDK(fsys, `C:\Reg\Oracle8`, "1.8.0_451", "amd64", "Oracle", true)
	reg.add(RegLocalMachine, RegView64, `SOFTWARE\JavaSoft\Java Development Kit`, "1.8", "", "JavaHome", `C:\Reg\Oracle8`)

	addFakeJDK(fsys, `C:\Reg\Temurin17`, "17.0.12", "x86_64", "Eclipse Adoptium", true)
	reg.add(RegLocalMachine, RegView64, `SOFTWARE\Eclipse Adoptium\JDK`, "17.0.12", `hotspot\MSI`, "Path", `C:\Reg\Temurin17`)

	addFakeJDK(fsys, `C:\Reg\Microsoft21`, "21.0.5", "amd64", "Microsoft", true)
	reg.add(RegLocalMachine, RegView64, `SOFTWARE\Microsoft\JDK`, "21.0.5", `hotspot\MSI`, "Path", `C:\Reg\Microsoft21`)

	addFakeJDK(fsys, `C:\Reg\Zulu11`, "11.0.24", "amd64", "Azul Systems", true)
	reg.add(RegLocalMachine, RegView64, `SOFTWARE\Azul Systems\Zulu`, "zulu-11", "", "InstallationPath", `C:\Reg\Zulu11`)

	addFakeJDK(fsys, `C:\Reg\BellSoft8x86`, "1.8.0_402", "i586", "BellSoft", true)
	reg.add(RegLocalMachine, RegView32, `SOFTWARE\BellSoft\Liberica`, "1.8.0_402", "", "InstallationPath", `C:\Reg\BellSoft8x86`)

	// 3. JAVA_HOME, PATH (duplicate with different casing to test case-insensitive dedup), Program Files, .minecraft/runtime.
	addFakeJDK(fsys, `C:\Program Files\Java\jdk-25`, "25.0.1", "amd64", "Oracle", true)
	addFakeJDK(fsys, `C:\Users\Player\AppData\Roaming\.minecraft\runtime\jre-legacy\windows-x64\jre-legacy`, "1.8.0_51", "amd64", "Mojang", true)

	env := map[string]string{
		"JAVA_HOME":         `C:\Reg\Microsoft21`,
		"PATH":              `c:\reg\microsoft21\bin;C:\NotAJavaDir`,
		"ProgramFiles":      `C:\Program Files`,
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
		"APPDATA":           `C:\Users\Player\AppData\Roaming`,
		"LOCALAPPDATA":      `C:\Users\Player\AppData\Local`,
		"USERPROFILE":       `C:\Users\Player`,
	}

	mgr, err := NewManager(Config{
		Platform:   plat,
		ManagedDir: `C:\MineGo\runtimes`,
		FS:         fsys,
		Registry:   reg,
		Getenv:     func(k string) string { return env[k] },
		Prober: funcProber{fn: func(context.Context, string, ...string) (string, error) {
			return "", errors.New("should not probe when release files exist")
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Discover(t.Context())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	byJava := make(map[string]Runtime, len(got))
	for _, rt := range got {
		k := strings.ToLower(rt.Java)
		if _, dup := byJava[k]; dup {
			t.Errorf("duplicate runtime returned: %s", rt.Java)
		}
		byJava[k] = rt
		if rt.Javaw == "" {
			t.Errorf("Windows runtime %s missing Javaw", rt.Java)
		}
	}

	wantPaths := []string{
		`c:\minego\runtimes\mojang\java-runtime-delta\windows-x64\bin\java.exe`,
		`c:\reg\oracle8\bin\java.exe`,
		`c:\reg\temurin17\bin\java.exe`,
		`c:\reg\microsoft21\bin\java.exe`,
		`c:\reg\zulu11\bin\java.exe`,
		`c:\reg\bellsoft8x86\bin\java.exe`,
		`c:\program files\java\jdk-25\bin\java.exe`,
		`c:\users\player\appdata\roaming\.minecraft\runtime\jre-legacy\windows-x64\jre-legacy\bin\java.exe`,
	}
	for _, wp := range wantPaths {
		if _, ok := byJava[wp]; !ok {
			t.Errorf("missing expected Windows runtime %s (got %d runtimes: %+v)", wp, len(got), got)
		}
	}
	if _, ok := byJava[`c:\minego\runtimes\mojang\java-runtime-gamma\windows-x64\bin\java.exe`]; ok {
		t.Error("incomplete managed runtime must not be discovered")
	}
	if rt := byJava[`c:\minego\runtimes\mojang\java-runtime-delta\windows-x64\bin\java.exe`]; rt.Source != "mojang" {
		t.Errorf("managed runtime source = %q, want mojang", rt.Source)
	}
	if rt := byJava[`c:\reg\bellsoft8x86\bin\java.exe`]; rt.Arch != platform.X86 {
		t.Errorf("32-bit registry runtime arch = %q, want x86", rt.Arch)
	}
}

func TestDiscoverMacOS(t *testing.T) {
	plat := platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}
	fsys := newMemFS(platform.MacOS)

	addFakeJDK(fsys, "/Library/Java/JavaVirtualMachines/temurin-21.jdk/Contents/Home", "21.0.8", "aarch64", "Eclipse Adoptium", false)
	addFakeJDK(fsys, "/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home", "17.0.12", "aarch64", "Homebrew", false)
	addFakeJDK(fsys, "/Users/dev/Library/Application Support/minecraft/runtime/java-runtime-delta/mac-os-arm64/java-runtime-delta/jre.bundle/Contents/Home", "21.0.13", "aarch64", "Mojang", false)

	env := map[string]string{"HOME": "/Users/dev"}
	mgr, err := NewManager(Config{
		Platform: plat,
		FS:       fsys,
		Getenv:   func(k string) string { return env[k] },
		Prober:   funcProber{fn: func(context.Context, string, ...string) (string, error) { return "", errors.New("unexpected") }},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Discover(t.Context())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d macOS runtimes, want 3: %+v", len(got), got)
	}
	for _, rt := range got {
		if rt.Javaw != "" {
			t.Errorf("macOS runtime should have empty Javaw, got %q", rt.Javaw)
		}
		if rt.Arch != platform.ARM64 {
			t.Errorf("macOS runtime arch = %q, want arm64", rt.Arch)
		}
	}
}

func TestDiscoverLinuxAndSymlinkDedup(t *testing.T) {
	plat := platform.Platform{OS: platform.Linux, Arch: platform.X86_64}
	fsys := newMemFS(platform.Linux)

	addFakeJDK(fsys, "/usr/lib/jvm/java-21-openjdk", "21.0.8", "x86_64", "Debian", false)
	addFakeJDK(fsys, "/home/user/.minecraft/runtime/java-runtime-gamma/linux/java-runtime-gamma", "17.0.21", "x86_64", "Mojang", false)
	// /usr/bin/java symlinks to /usr/lib/jvm/java-21-openjdk/bin/java: must be deduplicated.
	fsys.addSymlink("/usr/bin/java", "/usr/lib/jvm/java-21-openjdk/bin/java")

	env := map[string]string{
		"HOME": "/home/user",
		"PATH": "/usr/bin:/bin",
	}
	mgr, err := NewManager(Config{
		Platform: plat,
		FS:       fsys,
		Getenv:   func(k string) string { return env[k] },
		Prober:   funcProber{fn: func(context.Context, string, ...string) (string, error) { return "", errors.New("unexpected") }},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Discover(t.Context())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d Linux runtimes, want 2 (deduped symlink): %+v", len(got), got)
	}
	if got[0].Major != 21 || got[0].Java != "/usr/lib/jvm/java-21-openjdk/bin/java" {
		t.Errorf("first runtime = %+v, want java-21-openjdk", got[0])
	}
	if got[1].Major != 17 {
		t.Errorf("second runtime = %+v, want Java 17", got[1])
	}
}
