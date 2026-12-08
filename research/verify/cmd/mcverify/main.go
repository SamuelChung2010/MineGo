// Command mcverify exercises the public API of
// github.com/syaniclauncher/minecraft-lib-golang/mcl against the real
// Mojang / Adoptium / Fabric / Quilt / Forge / NeoForge services.
//
// It never logs in: games are started in offline mode with a made-up name.
//
//	mcverify info
//	mcverify install   -dir D -version V [-cancel-after 3s]
//	mcverify command   -dir D -version V [-java path] [-json out.json]
//	mcverify launch    -dir D -version V [-java path] [-timeout 120s]
//	mcverify modloader -dir D -loader fabric|quilt|forge|neoforge -mc V [-loader-version X]
//	mcverify mrpack    -dir D -file F [-optional a,b] [-skip-deps]
//	mcverify runtime   -dir D -major N
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/syaniclauncher/minecraft-lib-golang/mcl"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mcverify <info|install|command|launch|modloader|mrpack|runtime> [flags]")
		os.Exit(2)
	}
	sub, args := os.Args[1], os.Args[2:]
	var err error
	switch sub {
	case "info":
		err = cmdInfo()
	case "install":
		err = cmdInstall(args)
	case "command":
		err = cmdCommand(args)
	case "launch":
		err = cmdLaunch(args)
	case "modloader":
		err = cmdModLoader(args)
	case "mrpack":
		err = cmdMrpack(args)
	case "runtime":
		err = cmdRuntime(args)
	default:
		err = fmt.Errorf("unknown subcommand %q", sub)
	}
	if err != nil {
		fmt.Printf("ERROR: %v\n", err)
		var external *mcl.ExternalProgramError
		if errors.As(err, &external) {
			out := external.Output
			if len(out) > 4000 {
				out = "...\n" + out[len(out)-4000:]
			}
			fmt.Printf("---- external program output (tail) ----\n%s\n", out)
		}
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------

type progressStats struct {
	start      time.Time
	status     atomic.Int64
	downloads  atomic.Int64
	done       atomic.Int64
	maxCalls   atomic.Int64
	mu         sync.Mutex
	lastStatus string
	lastPrint  time.Time
	files      map[string]int64 // final size per downloaded file
	phases     []string
}

func newProgress() (*progressStats, *mcl.Progress) {
	s := &progressStats{start: time.Now(), files: map[string]int64{}}
	p := &mcl.Progress{
		Status: func(msg string) {
			s.status.Add(1)
			phase := msg
			for _, prefix := range []string{"Checking ", "Downloading "} {
				if strings.HasPrefix(msg, prefix) {
					// collapse per-file messages into their phase
					rest := strings.TrimPrefix(msg, prefix)
					if f := strings.Fields(rest); len(f) > 0 && (f[0] == "Assets" || f[0] == "Libraries") {
						phase = prefix + f[0]
					} else {
						phase = prefix + "<file>"
					}
				}
			}
			s.mu.Lock()
			if phase != s.lastStatus {
				s.phases = append(s.phases, fmt.Sprintf("%6.1fs %s", time.Since(s.start).Seconds(), msg))
				s.lastStatus = phase
			}
			s.mu.Unlock()
		},
		Download: func(name string, downloaded, total int64) {
			s.downloads.Add(1)
			s.mu.Lock()
			if total > 0 && downloaded == total {
				s.files[name] = total
			}
			if time.Since(s.lastPrint) > 5*time.Second {
				s.lastPrint = time.Now()
				var sum int64
				for _, v := range s.files {
					sum += v
				}
				fmt.Printf("  .. %5.0fs  %d files finished, %.1f MiB\n", time.Since(s.start).Seconds(), len(s.files), float64(sum)/(1<<20))
			}
			s.mu.Unlock()
		},
		Done: func(n int) { s.done.Add(1) },
		Max:  func(n int) {},
	}
	return s, p
}

func (s *progressStats) report() {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sum int64
	for _, v := range s.files {
		sum += v
	}
	fmt.Printf("progress: %d Status calls, %d Download calls, %d Done calls; %d files downloaded (%.1f MiB) in %.1fs\n",
		s.status.Load(), s.downloads.Load(), s.done.Load(), len(s.files), float64(sum)/(1<<20), time.Since(s.start).Seconds())
	fmt.Println("phase transitions:")
	for i, p := range s.phases {
		if i > 60 {
			fmt.Printf("  ... %d more\n", len(s.phases)-i)
			break
		}
		fmt.Println("  " + p)
	}
}

// ---------------------------------------------------------------------------

func cmdInfo() error {
	ctx := context.Background()
	latest, err := mcl.LatestVersions(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("latest release=%s snapshot=%s\n", latest.Release, latest.Snapshot)
	list, err := mcl.VersionList(ctx)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, v := range list {
		counts[v.Type]++
	}
	fmt.Printf("versions in manifest: %d %v\n", len(list), counts)
	fmt.Print("newest 12 ids: ")
	for i := 0; i < 12 && i < len(list); i++ {
		fmt.Print(list[i].ID, " ")
	}
	fmt.Println()
	fmt.Printf("IsPlatformSupported=%v DefaultMinecraftDirectory=%s\n", mcl.IsPlatformSupported(), mcl.DefaultMinecraftDirectory())
	fmt.Printf("DefaultJavaExecutable=%s\n", mcl.DefaultJavaExecutable())
	javas, _ := mcl.FindSystemJavaVersionsInformation(nil)
	fmt.Printf("FindSystemJavaVersionsInformation: %d found\n", len(javas))
	for _, j := range javas {
		fmt.Printf("  %s version=%s 64bit=%v openjdk=%v javaw=%s\n", j.Path, j.Version, j.Is64Bit, j.OpenJDK, j.JavawPath)
	}
	runtimes, err := mcl.JVMRuntimes(ctx)
	sort.Strings(runtimes)
	fmt.Printf("JVMRuntimes (Mojang names, informational only): %v err=%v\n", runtimes, err)
	news, err := mcl.GetMinecraftNews(ctx)
	if err == nil {
		fmt.Printf("news entries: %d\n", len(news.Entries))
	} else {
		fmt.Printf("news error: %v\n", err)
	}
	notes, err := mcl.GetJavaPatchNotes(ctx)
	if err == nil {
		fmt.Printf("java patch notes: %d\n", len(notes.Entries))
	} else {
		fmt.Printf("patch notes error: %v\n", err)
	}
	for _, id := range []string{"forge", "neoforge", "fabric", "quilt"} {
		loader, _ := mcl.GetModLoader(id)
		mcs, err := loader.MinecraftVersions(ctx, false)
		if err != nil {
			fmt.Printf("%s: MinecraftVersions error: %v\n", id, err)
			continue
		}
		head := mcs
		if len(head) > 8 {
			head = head[:8]
		}
		fmt.Printf("%s: %d Minecraft versions, newest: %v\n", id, len(mcs), head)
	}
	return nil
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	version := fs.String("version", "", "version")
	cancelAfter := fs.Duration("cancel-after", 0, "cancel the installation after this duration")
	fs.Parse(args)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if *cancelAfter > 0 {
		time.AfterFunc(*cancelAfter, func() {
			fmt.Printf("  >> cancelling after %v\n", *cancelAfter)
			cancel()
		})
	}
	stats, progress := newProgress()
	start := time.Now()
	err := mcl.Install(ctx, *version, *dir, progress)
	fmt.Printf("Install(%s) returned after %.1fs: err=%v\n", *version, time.Since(start).Seconds(), err)
	stats.report()
	installed, _ := mcl.InstalledVersions(*dir)
	ids := []string{}
	for _, v := range installed {
		ids = append(ids, v.ID)
	}
	fmt.Printf("InstalledVersions: %v\n", ids)
	_, markerErr := os.Stat(filepath.Join(*dir, "versions", *version, ".incomplete"))
	fmt.Printf(".incomplete marker present: %v\n", markerErr == nil)
	return err
}

func commandFor(dir, version, java, gameDir string) ([]string, error) {
	opts := mcl.Options{
		GameDirectory:    gameDir,
		Username:         "MineGoTest",
		UUID:             "a2e3c3c3-4a3b-4d2a-9e1b-2c3d4e5f6a7b",
		Token:            "offline-token",
		ExecutablePath:   java,
		LauncherName:     "MineGoVerify",
		LauncherVersion:  "0.1",
		CustomResolution: true,
		ResolutionWidth:  "854",
		ResolutionHeight: "480",
	}
	return mcl.Command(version, dir, opts)
}

func cmdCommand(args []string) error {
	fs := flag.NewFlagSet("command", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	version := fs.String("version", "", "version")
	java := fs.String("java", "", "java executable (empty: library default)")
	jsonOut := fs.String("json", "", "write the command as JSON to this file")
	gameDir := fs.String("game-dir", "", "game directory (empty: minecraft directory)")
	fs.Parse(args)
	command, err := commandFor(*dir, *version, *java, *gameDir)
	if err != nil {
		return err
	}
	if *jsonOut != "" {
		data, _ := json.MarshalIndent(command, "", "  ")
		if err := os.WriteFile(*jsonOut, data, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("executable: %s\nargs: %d\n", command[0], len(command)-1)
	missing := 0
	for _, part := range command {
		if strings.Contains(part, "${") {
			fmt.Printf("  unreplaced placeholder: %s\n", part)
		}
	}
	for i, part := range command {
		if part == "-cp" && i+1 < len(command) {
			for _, entry := range filepath.SplitList(command[i+1]) {
				if _, err := os.Stat(entry); err != nil {
					missing++
					fmt.Printf("  classpath entry missing: %s\n", entry)
				}
			}
			fmt.Printf("classpath entries: %d, missing: %d\n", len(filepath.SplitList(command[i+1])), missing)
		}
	}
	return nil
}

var (
	successMarkers = []*regexp.Regexp{
		regexp.MustCompile(`Sound engine started`),
		regexp.MustCompile(`Created: \d+x\d+x\d+ minecraft:textures/atlas`),
		regexp.MustCompile(`Created: \d+x\d+ textures-atlas`),
		regexp.MustCompile(`OpenAL initialized`),
		regexp.MustCompile(`SoundSystem started`),
		regexp.MustCompile(`\[Sound Library Loader/INFO\]: Sound engine started`),
	}
	failureMarkers = []*regexp.Regexp{
		regexp.MustCompile(`UnsatisfiedLinkError`),
		regexp.MustCompile(`ClassNotFoundException`),
		regexp.MustCompile(`NoClassDefFoundError`),
		regexp.MustCompile(`Could not find or load main class`),
		regexp.MustCompile(`#@!@# Game crashed!`),
		regexp.MustCompile(`Exception in thread "main"`),
		regexp.MustCompile(`has been compiled by a more recent version of the Java Runtime`),
	}
	infoMarkers = []*regexp.Regexp{
		regexp.MustCompile(`Setting user: `),
		regexp.MustCompile(`LWJGL Version|LWJGL version|Backend library: LWJGL`),
		regexp.MustCompile(`Loading Minecraft .* with Fabric Loader|Loading Minecraft .* with Quilt Loader|ModLauncher running|Forge mod loading|FML|NeoForge`),
	}
)

func cmdLaunch(args []string) error {
	fs := flag.NewFlagSet("launch", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	version := fs.String("version", "", "version")
	java := fs.String("java", "", "java executable (empty: library default = Temurin of the version)")
	timeout := fs.Duration("timeout", 150*time.Second, "give up after")
	logPath := fs.String("log", "", "write the game output to this file")
	gameDir := fs.String("game-dir", "", "game directory (empty: minecraft directory)")
	fs.Parse(args)

	command, err := commandFor(*dir, *version, *java, *gameDir)
	if err != nil {
		return err
	}
	fmt.Printf("java: %s\n", command[0])
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = defaultString(*gameDir, *dir)
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	var logFile io.Writer = io.Discard
	if *logPath != "" {
		f, err := os.Create(*logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		logFile = f
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	exited := make(chan error, 1)
	lines := make(chan string, 1024)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	go func() { exited <- cmd.Wait() }()

	verdict := ""
	var successAt time.Duration
	deadline := time.After(*timeout)
	lineCount := 0
loop:
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				lines = nil
				continue
			}
			lineCount++
			fmt.Fprintln(logFile, line)
			for _, re := range infoMarkers {
				if re.MatchString(line) {
					fmt.Printf("  [%5.1fs] %s\n", time.Since(start).Seconds(), truncate(line, 200))
				}
			}
			for _, re := range failureMarkers {
				if re.MatchString(line) {
					fmt.Printf("  [%5.1fs] FAILURE MARKER: %s\n", time.Since(start).Seconds(), truncate(line, 300))
					if verdict == "" {
						verdict = "failure marker"
					}
				}
			}
			for _, re := range successMarkers {
				if re.MatchString(line) && successAt == 0 {
					successAt = time.Since(start)
					fmt.Printf("  [%5.1fs] SUCCESS MARKER: %s\n", successAt.Seconds(), truncate(line, 200))
					time.AfterFunc(8*time.Second, func() { cmd.Process.Kill() })
				}
			}
		case err := <-exited:
			if successAt > 0 {
				verdict = fmt.Sprintf("started (success marker after %.1fs), then stopped by the harness", successAt.Seconds())
			} else if verdict == "" {
				verdict = fmt.Sprintf("exited before a success marker: %v", err)
			}
			break loop
		case <-deadline:
			cmd.Process.Kill()
			if successAt == 0 && verdict == "" {
				verdict = "timeout without success marker"
			}
		}
	}
	fmt.Printf("RESULT launch %s: %s (%d output lines)\n", *version, verdict, lineCount)
	if successAt == 0 {
		return errors.New("game did not reach the success marker")
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

func cmdModLoader(args []string) error {
	fs := flag.NewFlagSet("modloader", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	id := fs.String("loader", "", "fabric|quilt|forge|neoforge")
	mc := fs.String("mc", "", "minecraft version")
	loaderVersion := fs.String("loader-version", "", "loader version (empty: latest)")
	java := fs.String("java", "", "java for installers (empty: library default)")
	listOnly := fs.Bool("list-only", false, "only query the version lists")
	fs.Parse(args)
	ctx := context.Background()
	loader, err := mcl.GetModLoader(*id)
	if err != nil {
		return err
	}
	supported, err := loader.IsMinecraftVersionSupported(ctx, *mc)
	fmt.Printf("%s supports %s: %v (err=%v)\n", loader.Name(), *mc, supported, err)
	versions, err := loader.LoaderVersions(ctx, *mc, false)
	if err == nil {
		head := versions
		if len(head) > 6 {
			head = head[:6]
		}
		fmt.Printf("LoaderVersions(%s): %d, first: %v\n", *mc, len(versions), head)
	}
	latest, err := loader.LatestLoaderVersion(ctx, *mc)
	fmt.Printf("LatestLoaderVersion(%s) = %q err=%v\n", *mc, latest, err)
	url, _ := loader.InstallerURL(ctx, *mc, defaultString(*loaderVersion, latest))
	fmt.Printf("InstallerURL = %s\n", url)
	if *listOnly {
		return nil
	}

	stats, progress := newProgress()
	start := time.Now()
	installed, err := loader.Install(ctx, *mc, *dir, mcl.InstallOptions{LoaderVersion: *loaderVersion, Progress: progress, Java: *java})
	fmt.Printf("Install(%s %s) -> %q after %.1fs, err=%v\n", *id, *mc, installed, time.Since(start).Seconds(), err)
	stats.report()
	return err
}

func defaultString(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func cmdMrpack(args []string) error {
	fs := flag.NewFlagSet("mrpack", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	file := fs.String("file", "", ".mrpack file")
	modpackDir := fs.String("modpack-dir", "", "modpack directory (empty: minecraft directory)")
	optional := fs.String("optional", "", "comma separated optional files")
	skipDeps := fs.Bool("skip-deps", false, "skip Minecraft / loader installation")
	fs.Parse(args)
	info, err := mcl.GetMrpackInformation(*file)
	if err != nil {
		return err
	}
	fmt.Printf("mrpack: %+v\n", info)
	launch, err := mcl.MrpackLaunchVersion(*file)
	fmt.Printf("MrpackLaunchVersion: %q err=%v\n", launch, err)
	opts := mcl.MrpackInstallOptions{SkipDependenciesInstall: *skipDeps}
	if *optional != "" {
		opts.OptionalFiles = strings.Split(*optional, ",")
	}
	stats, progress := newProgress()
	err = mcl.InstallMrpack(context.Background(), *file, *dir, *modpackDir, opts, progress)
	fmt.Printf("InstallMrpack err=%v\n", err)
	stats.report()
	return err
}

func cmdRuntime(args []string) error {
	fs := flag.NewFlagSet("runtime", flag.ExitOnError)
	dir := fs.String("dir", "", "minecraft directory")
	major := fs.Int("major", 21, "java major version")
	fs.Parse(args)
	stats, progress := newProgress()
	start := time.Now()
	err := mcl.InstallJVMRuntime(context.Background(), *major, *dir, progress)
	fmt.Printf("InstallJVMRuntime(%d) err=%v after %.1fs\n", *major, err, time.Since(start).Seconds())
	stats.report()
	path := mcl.TemurinExecutablePath(*major, *dir)
	fmt.Printf("TemurinExecutablePath = %s\n", path)
	if path != "" {
		out, err := exec.Command(path, "-version").CombinedOutput()
		fmt.Printf("%s -version (err=%v):\n%s", path, err, out)
	}
	installed, _ := mcl.InstalledJVMRuntimes(*dir)
	fmt.Printf("InstalledJVMRuntimes = %v\n", installed)
	return err
}
