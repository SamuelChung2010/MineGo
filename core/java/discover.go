package java

import (
	"context"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

type candidate struct {
	path   string
	source string
}

type regSpec struct {
	path       string
	subSuffix  string   // optional relative subkey under each version key, e.g. `hotspot\MSI`
	valueNames []string // value names to try in order
}

var windowsRegSpecs = []regSpec{
	{path: `SOFTWARE\JavaSoft\Java Runtime Environment`, valueNames: []string{"JavaHome"}},
	{path: `SOFTWARE\JavaSoft\Java Development Kit`, valueNames: []string{"JavaHome"}},
	{path: `SOFTWARE\JavaSoft\JDK`, valueNames: []string{"JavaHome"}},
	{path: `SOFTWARE\JavaSoft\JRE`, valueNames: []string{"JavaHome"}},
	{path: `SOFTWARE\Eclipse Adoptium\JDK`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Eclipse Adoptium\JRE`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\AdoptOpenJDK\JDK`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\AdoptOpenJDK\JRE`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Eclipse Foundation\JDK`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Eclipse Foundation\JRE`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Microsoft\JDK`, subSuffix: `hotspot\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Azul Systems\Zulu`, valueNames: []string{"InstallationPath", "JavaHome"}},
	{path: `SOFTWARE\BellSoft\Liberica`, valueNames: []string{"InstallationPath", "JavaHome"}},
	{path: `SOFTWARE\Amazon\Corretto`, valueNames: []string{"JavaHome", "Path"}},
	{path: `SOFTWARE\Semeru\JDK`, subSuffix: `openj9\MSI`, valueNames: []string{"Path", "JavaHome"}},
	{path: `SOFTWARE\Semeru\JRE`, subSuffix: `openj9\MSI`, valueNames: []string{"Path", "JavaHome"}},
}

var windowsVendorDirs = []string{
	"Java",
	"Eclipse Adoptium",
	"AdoptOpenJDK",
	"Microsoft",
	"Zulu",
	"BellSoft",
	"Amazon Corretto",
	"Semeru",
	"SapMachine",
	"GraalVM",
}

func (m *DefaultManager) discover(ctx context.Context) ([]Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cands := m.collectCandidates()
	seen := make(map[string]bool, len(cands))
	var out []Runtime

	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cleaned := pClean(m.platform.OS, c.path)
		if cleaned == "" {
			continue
		}
		canon := cleaned
		if resolved, err := m.fs.EvalSymlinks(cleaned); err == nil && resolved != "" {
			canon = pClean(m.platform.OS, resolved)
		}
		k := pathKey(m.platform.OS, canon)
		if seen[k] {
			continue
		}
		seen[k] = true

		rt, err := probeExecutable(ctx, m.platform, m.fs, m.prober, m.cache, m.probeTimeout, canon, c.source)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		// Deduplicate again in case javaw.exe resolved to a sibling java.exe
		// already seen.
		rk := pathKey(m.platform.OS, rt.Java)
		if rk != k {
			if seen[rk] {
				continue
			}
			seen[rk] = true
		}
		out = append(out, rt)
	}

	slices.SortFunc(out, func(a, b Runtime) int {
		if a.Major != b.Major {
			if a.Major > b.Major {
				return -1
			}
			return 1
		}
		if cmp := CompareVersion(a.Version, b.Version); cmp != 0 {
			return -cmp
		}
		if a.Source != b.Source {
			if a.Source == "mojang" {
				return -1
			}
			if b.Source == "mojang" {
				return 1
			}
		}
		return strings.Compare(a.Java, b.Java)
	})
	return out, nil
}

func (m *DefaultManager) collectCandidates() []candidate {
	var cands []candidate
	addExe := func(p, source string) {
		if strings.TrimSpace(p) != "" {
			cands = append(cands, candidate{path: p, source: source})
		}
	}
	addHome := func(home, source string) {
		if strings.TrimSpace(home) == "" {
			return
		}
		if m.hasIncompleteMarker(home) {
			return
		}
		for _, exe := range homeJavaCandidates(m.platform, home) {
			addExe(exe, source)
		}
	}

	// 1. MineGo managed runtimes (kept first so Source=="mojang" wins dedup).
	if m.managedDir != "" {
		m.scanRuntimeTree(m.managedDir, "mojang", 4, addExe)
	}

	// 2. JAVA_HOME.
	if javaHome := m.getenv("JAVA_HOME"); javaHome != "" {
		addHome(javaHome, "discovered")
	}

	// 3. PATH.
	exeName := javaExeName(m.platform)
	for _, dir := range pSplitList(m.platform.OS, m.getenv("PATH")) {
		addExe(pJoin(m.platform.OS, dir, exeName), "discovered")
	}

	// 4. Platform-specific sources.
	switch m.platform.OS {
	case platform.Windows:
		m.collectWindows(addHome, addExe)
	case platform.MacOS:
		m.collectMacOS(addHome, addExe)
	case platform.Linux:
		m.collectLinux(addHome, addExe)
	}

	return cands
}

func (m *DefaultManager) collectWindows(addHome func(home, source string), addExe func(path, source string)) {
	// Registry: HKLM and HKCU, 64-bit and 32-bit views.
	if m.registry != nil {
		roots := []RegRoot{RegLocalMachine, RegCurrentUser}
		views := []RegView{RegView64, RegView32}
		for _, root := range roots {
			for _, view := range views {
				for _, spec := range windowsRegSpecs {
					subkeys, err := m.registry.Subkeys(root, spec.path, view)
					if err != nil {
						continue
					}
					for _, sub := range subkeys {
						baseKey := spec.path + `\` + sub
						if spec.subSuffix != "" {
							if val := m.readFirstRegValue(root, baseKey+`\`+spec.subSuffix, spec.valueNames, view); val != "" {
								addHome(val, "discovered")
								continue
							}
						}
						if val := m.readFirstRegValue(root, baseKey, spec.valueNames, view); val != "" {
							addHome(val, "discovered")
						}
					}
				}
			}
		}
	}

	// Common install directories.
	pf := m.getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	pf86 := m.getenv("ProgramFiles(x86)")
	if pf86 == "" {
		pf86 = `C:\Program Files (x86)`
	}
	for _, base := range []string{pf, pf86} {
		for _, vendor := range windowsVendorDirs {
			m.scanChildHomes(pJoin(platform.Windows, base, vendor), addHome)
		}
	}

	if userProfile := m.getenv("USERPROFILE"); userProfile != "" {
		m.scanChildHomes(pJoin(platform.Windows, userProfile, ".jdks"), addHome)
	}

	// Official launcher & .minecraft/runtime directories.
	var runtimeRoots []string
	if m.gameRoot != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.Windows, m.gameRoot, "runtime"))
	}
	if appData := m.getenv("APPDATA"); appData != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.Windows, appData, ".minecraft", "runtime"))
	}
	if localAppData := m.getenv("LOCALAPPDATA"); localAppData != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.Windows, localAppData, "Packages", "Microsoft.4297127D64EC6_8wekyb3d8bbwe", "LocalCache", "Local", "runtime"))
	}
	runtimeRoots = append(runtimeRoots, pJoin(platform.Windows, pf86, "Minecraft Launcher", "runtime"))

	for _, root := range runtimeRoots {
		m.scanRuntimeTree(root, "discovered", 4, addExe)
	}
}

func (m *DefaultManager) collectMacOS(addHome func(home, source string), addExe func(path, source string)) {
	home := m.getenv("HOME")
	jvmRoots := []string{"/Library/Java/JavaVirtualMachines"}
	if home != "" {
		jvmRoots = append(jvmRoots,
			pJoin(platform.MacOS, home, "Library", "Java", "JavaVirtualMachines"),
			pJoin(platform.MacOS, home, ".sdkman", "candidates", "java"),
			pJoin(platform.MacOS, home, ".jdks"),
		)
	}
	for _, root := range jvmRoots {
		m.scanChildHomes(root, addHome)
	}

	// Homebrew openjdk installations.
	for _, brewOpt := range []string{"/opt/homebrew/opt", "/usr/local/opt"} {
		entries, err := m.fs.ReadDir(brewOpt)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "openjdk") {
				continue
			}
			addHome(pJoin(platform.MacOS, brewOpt, e.Name(), "libexec", "openjdk.jdk", "Contents", "Home"), "discovered")
		}
	}

	var runtimeRoots []string
	if m.gameRoot != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.MacOS, m.gameRoot, "runtime"))
	}
	if home != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.MacOS, home, "Library", "Application Support", "minecraft", "runtime"))
	}
	for _, root := range runtimeRoots {
		m.scanRuntimeTree(root, "discovered", 4, addExe)
	}
}

func (m *DefaultManager) collectLinux(addHome func(home, source string), addExe func(path, source string)) {
	home := m.getenv("HOME")
	jvmRoots := []string{
		"/usr/lib/jvm",
		"/usr/lib64/jvm",
		"/usr/java",
		"/opt/java",
		"/opt/jdk",
	}
	if home != "" {
		jvmRoots = append(jvmRoots,
			pJoin(platform.Linux, home, ".sdkman", "candidates", "java"),
			pJoin(platform.Linux, home, ".jdks"),
		)
	}
	for _, root := range jvmRoots {
		m.scanChildHomes(root, addHome)
	}

	var runtimeRoots []string
	if m.gameRoot != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.Linux, m.gameRoot, "runtime"))
	}
	if home != "" {
		runtimeRoots = append(runtimeRoots, pJoin(platform.Linux, home, ".minecraft", "runtime"))
	}
	for _, root := range runtimeRoots {
		m.scanRuntimeTree(root, "discovered", 4, addExe)
	}
}

func (m *DefaultManager) readFirstRegValue(root RegRoot, key string, names []string, view RegView) string {
	for _, name := range names {
		if val, err := m.registry.StringValue(root, key, name, view); err == nil && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func (m *DefaultManager) scanChildHomes(parent string, addHome func(home, source string)) {
	entries, err := m.fs.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			// Symlinks to directories report IsDir()==false on DirEntry; check Stat.
			child := pJoin(m.platform.OS, parent, e.Name())
			info, err := m.fs.Stat(child)
			if err != nil || !info.IsDir() {
				continue
			}
		}
		addHome(pJoin(m.platform.OS, parent, e.Name()), "discovered")
	}
}

// scanRuntimeTree walks a managed or launcher runtime tree up to maxDepth
// looking for runtime roots (bin/java, jre.bundle/Contents/Home/bin/java,
// Contents/Home/bin/java), skipping any directory marked ".incomplete".
func (m *DefaultManager) scanRuntimeTree(dir, source string, maxDepth int, addExe func(path, source string)) {
	if maxDepth < 0 || dir == "" {
		return
	}
	if m.hasIncompleteMarker(dir) {
		return
	}
	foundHere := false
	for _, exe := range homeJavaCandidates(m.platform, dir) {
		if info, err := m.fs.Stat(exe); err == nil && !info.IsDir() {
			addExe(exe, source)
			foundHere = true
		}
	}
	if foundHere || maxDepth == 0 {
		return
	}
	entries, err := m.fs.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "bin" || name == "lib" || name == "conf" || name == "legal" {
			continue
		}
		m.scanRuntimeTree(pJoin(m.platform.OS, dir, name), source, maxDepth-1, addExe)
	}
}

func (m *DefaultManager) hasIncompleteMarker(dir string) bool {
	_, err := m.fs.Stat(pJoin(m.platform.OS, dir, ".incomplete"))
	return err == nil
}

func javaExeName(p platform.Platform) string {
	return "java" + p.ExecutableSuffix()
}

func homeJavaCandidates(p platform.Platform, home string) []string {
	exe := javaExeName(p)
	cands := []string{pJoin(p.OS, home, "bin", exe)}
	if p.OS == platform.MacOS {
		cands = append(cands,
			pJoin(p.OS, home, "Contents", "Home", "bin", exe),
			pJoin(p.OS, home, "jre.bundle", "Contents", "Home", "bin", exe),
		)
	}
	return cands
}
