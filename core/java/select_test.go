package java

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func TestSelectPriorityOrder(t *testing.T) {
	win64 := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	win32 := platform.Platform{OS: platform.Windows, Arch: platform.X86}

	userRT := Runtime{Java: `C:\Custom\bin\java.exe`, Major: 21, Version: "21.0.1", Arch: platform.X86_64, Source: "user"}
	mojang21 := Runtime{Home: `C:\MineGo\runtimes\mojang\java-runtime-delta\windows-x64`, Java: `C:\MineGo\runtimes\mojang\java-runtime-delta\windows-x64\bin\java.exe`, Javaw: `C:\MineGo\runtimes\mojang\java-runtime-delta\windows-x64\bin\javaw.exe`, Major: 21, Version: "21.0.8", Arch: platform.X86_64, Source: "mojang"}
	disc21Old := Runtime{Java: `C:\Java\21.0.2\bin\java.exe`, Major: 21, Version: "21.0.2", Arch: platform.X86_64, Source: "discovered"}
	disc21New := Runtime{Java: `C:\Java\21.0.9\bin\java.exe`, Javaw: `C:\Java\21.0.9\bin\javaw.exe`, Major: 21, Version: "21.0.9", Arch: platform.X86_64, Source: "discovered"}
	disc21x86 := Runtime{Java: `C:\Java\21-x86\bin\java.exe`, Major: 21, Version: "21.0.9", Arch: platform.X86, Source: "discovered"}
	disc17 := Runtime{Java: `C:\Java\17\bin\java.exe`, Major: 17, Version: "17.0.12", Arch: platform.X86_64, Source: "discovered"}

	cases := []struct {
		name      string
		req       Requirement
		user      *Runtime
		available []Runtime
		wantOK    bool
		wantJava  string
	}{
		{
			name:      "user choice beats installed mojang and discovered",
			req:       RequirementFor(21, "java-runtime-delta", win64),
			user:      &userRT,
			available: []Runtime{mojang21, disc21New},
			wantOK:    true,
			wantJava:  userRT.Java,
		},
		{
			name:      "installed mojang beats newer discovered",
			req:       RequirementFor(21, "java-runtime-delta", win64),
			available: []Runtime{disc21New, mojang21},
			wantOK:    true,
			wantJava:  mojang21.Java,
		},
		{
			name:      "discovered matching major and arch picks newest version",
			req:       RequirementFor(21, "java-runtime-delta", win64),
			available: []Runtime{disc17, disc21Old, disc21New, disc21x86},
			wantOK:    true,
			wantJava:  disc21New.Java,
		},
		{
			name:      "32-bit java rejected for 64-bit requirement",
			req:       RequirementFor(21, "java-runtime-delta", win64),
			available: []Runtime{disc21x86, disc17},
			wantOK:    false,
		},
		{
			name:      "32-bit java accepted for 32-bit requirement",
			req:       RequirementFor(21, "", win32),
			available: []Runtime{disc21New, disc21x86},
			wantOK:    true,
			wantJava:  disc21x86.Java,
		},
		{
			name:      "missing major defaults to Java 8",
			req:       Requirement{Platform: win64},
			available: []Runtime{disc17, disc21New},
			wantOK:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Select(tc.req, tc.user, tc.available)
			if ok != tc.wantOK {
				t.Fatalf("Select ok = %v, want %v (got %+v)", ok, tc.wantOK, got)
			}
			if ok && got.Java != tc.wantJava {
				t.Errorf("Select Java = %q, want %q", got.Java, tc.wantJava)
			}
		})
	}
}

type fakeProvider struct {
	name          string
	supports      bool
	supportsErr   error
	installErr    error
	installedRT   Runtime
	supportsCalls int
	installCalls  int
	installDir    string
}

func (p *fakeProvider) Name() string { return p.name }

func (p *fakeProvider) Supports(context.Context, Requirement) (bool, error) {
	p.supportsCalls++
	return p.supports, p.supportsErr
}

func (p *fakeProvider) Install(_ context.Context, _ Requirement, dir string, _ task.Handle) (Runtime, error) {
	p.installCalls++
	p.installDir = dir
	if p.installErr != nil {
		return Runtime{}, p.installErr
	}
	return p.installedRT, nil
}

func TestEnsureProviderChain(t *testing.T) {
	plat := platform.Platform{OS: platform.Linux, Arch: platform.ARM64}
	fsys := newMemFS(platform.Linux)

	// First provider does not support the platform (T22): must not call Install.
	p1 := &fakeProvider{name: "mojang", supports: false}
	p2 := &fakeProvider{
		name:     "fallback",
		supports: true,
		installedRT: Runtime{
			Home:    "/managed/fallback/java-21",
			Java:    "/managed/fallback/java-21/bin/java",
			Major:   21,
			Version: "21.0.8",
			Arch:    platform.ARM64,
			Source:  "fallback",
		},
	}

	managedDir := filepath.Join(t.TempDir(), "runtimes")
	mgr, err := NewManager(Config{
		Platform:   plat,
		ManagedDir: managedDir,
		FS:         fsys,
		Getenv:     func(string) string { return "" },
		Providers:  []Provider{p1, p2},
	})
	if err != nil {
		t.Fatal(err)
	}

	rt, err := mgr.Ensure(t.Context(), RequirementFor(21, "java-runtime-delta", plat), task.Nop(t.Context()))
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if p1.supportsCalls != 1 || p1.installCalls != 0 {
		t.Errorf("unsupported provider p1: supports=%d install=%d, want 1 and 0", p1.supportsCalls, p1.installCalls)
	}
	if p2.supportsCalls != 1 || p2.installCalls != 1 {
		t.Errorf("supporting provider p2: supports=%d install=%d, want 1 and 1", p2.supportsCalls, p2.installCalls)
	}
	if rt.Java != p2.installedRT.Java {
		t.Errorf("Ensure returned %+v, want %+v", rt, p2.installedRT)
	}

	// When no provider supports req, Ensure returns ErrUnsupportedRuntime & ErrNoRuntimeFound.
	mgrNone, err := NewManager(Config{
		Platform:   plat,
		ManagedDir: managedDir,
		FS:         fsys,
		Getenv:     func(string) string { return "" },
		Providers:  []Provider{&fakeProvider{name: "mojang", supports: false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = mgrNone.Ensure(t.Context(), RequirementFor(8, "jre-legacy", plat), task.Nop(t.Context()))
	if !errors.Is(err, ErrUnsupportedRuntime) || !errors.Is(err, ErrNoRuntimeFound) {
		t.Errorf("Ensure with no supporting provider = %v, want ErrUnsupportedRuntime and ErrNoRuntimeFound", err)
	}
}

func TestEnsureUsesUserChoiceFirst(t *testing.T) {
	plat := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	fsys := newMemFS(platform.Windows)
	addFakeJDK(fsys, `C:\UserJava`, "21.0.7", "amd64", "Custom", true)

	p := &fakeProvider{name: "mojang", supports: true}
	mgr, err := NewManager(Config{
		Platform:   plat,
		ManagedDir: t.TempDir(),
		UserJava:   `C:\UserJava\bin\java.exe`,
		FS:         fsys,
		Getenv:     func(string) string { return "" },
		Providers:  []Provider{p},
	})
	if err != nil {
		t.Fatal(err)
	}

	rt, err := mgr.Ensure(t.Context(), RequirementFor(17, "java-runtime-gamma", plat), task.Nop(t.Context()))
	if err != nil {
		t.Fatalf("Ensure with UserJava: %v", err)
	}
	if rt.Source != "user" || rt.Java != `C:\UserJava\bin\java.exe` {
		t.Errorf("got %+v, want user runtime", rt)
	}
	if p.supportsCalls != 0 || p.installCalls != 0 {
		t.Error("provider should not be queried when UserJava is valid")
	}
}
