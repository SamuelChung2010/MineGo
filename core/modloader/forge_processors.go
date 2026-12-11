package modloader

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

type processorPaths struct {
	root, installer, temp, game, java string
	platform                          platform.Platform
}

func (p processorPaths) run(ctx context.Context, profile *forgeProfile, h task.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validBuildID(p.game) {
		return fmt.Errorf("invalid processor game version %q", p.game)
	}
	for _, field := range []*string{&p.root, &p.installer, &p.temp} {
		abs, err := filepath.Abs(*field)
		if err != nil {
			return err
		}
		*field = abs
	}
	if err := instance.EnsureLauncherProfiles(p.root); err != nil {
		return err
	}
	if len(profile.Processors) == 0 {
		return nil
	}
	if p.java == "" {
		return fmt.Errorf("missing processor Java executable")
	}
	var err error
	p.java, err = filepath.Abs(p.java)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(p.temp, 0700); err != nil {
		return err
	}
	p.temp, err = os.MkdirTemp(p.temp, "forge-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(p.temp)
	archive, err := zip.OpenReader(p.installer)
	if err != nil {
		return err
	}
	defer archive.Close()
	jar, err := forgePath(p.root, "versions/"+p.game+"/"+p.game+".jar")
	if err != nil {
		return err
	}
	values := map[string]string{"SIDE": "client", "ROOT": p.root, "MINECRAFT_VERSION": p.game, "LIBRARY_DIR": filepath.Join(p.root, "libraries"), "MINECRAFT_JAR": jar, "INSTALLER": p.installer}
	for key, d := range profile.Data {
		if _, reserved := values[key]; reserved {
			return fmt.Errorf("reserved processor data key %q", key)
		}
		value := d.Client
		switch {
		case strings.HasPrefix(value, "/"):
			entry := strings.TrimPrefix(value, "/")
			target, err := forgePath(p.temp, entry)
			if err != nil {
				return err
			}
			if err = extractForgeEntry(&archive.Reader, entry, target, nil); err != nil {
				return err
			}
			value = target
		case strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]"):
			value, err = forgeLibrary(p.root, value[1:len(value)-1])
			if err != nil {
				return err
			}
		case len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'':
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	for _, proc := range profile.Processors {
		if !proc.client() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.runOne(ctx, proc, values, h); err != nil {
			return fmt.Errorf("Forge processor %s: %w", proc.Jar, err)
		}
	}
	return nil
}

func (proc forgeProcessor) client() bool {
	return len(proc.Sides) == 0 || slices.Contains(proc.Sides, "client")
}

func expandForgeArg(s, root string, values map[string]string) (string, error) {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return forgeLibrary(root, s[1:len(s)-1])
	}
	var b strings.Builder
	for {
		prefix, rest, ok := strings.Cut(s, "{")
		b.WriteString(prefix)
		if !ok {
			return b.String(), nil
		}
		key, tail, closed := strings.Cut(rest, "}")
		value, found := values[key]
		if !closed || !found {
			return "", fmt.Errorf("unknown processor placeholder {%s}", key)
		}
		b.WriteString(value)
		s = tail
	}
}

func (p processorPaths) runOne(ctx context.Context, proc forgeProcessor, values map[string]string, h task.Handle) error {
	var args []string
	for _, arg := range proc.Args {
		value, err := expandForgeArg(arg, p.root, values)
		if err != nil {
			return err
		}
		args = append(args, value)
	}
	if slices.Contains(args, "DOWNLOAD_MOJMAPS") {
		// The plan fetches client_mappings through the download engine. Never
		// let the Java tool open its own connection for this processor.
		output, err := forgeMappingOutput(args, p.root)
		if err != nil {
			return err
		}
		info, err := os.Stat(output)
		if err != nil {
			return fmt.Errorf("planned client mappings: %w", err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("missing client mappings")
		}
		return nil
	}
	outputs := map[string]string{}
	for name, hash := range proc.Outputs {
		file, err := expandForgeArg(name, p.root, values)
		if err != nil {
			return err
		}
		target, err := fsutil.Within(p.root, file)
		if err != nil {
			return err
		}
		digest, err := expandForgeArg(hash, p.root, values)
		if err != nil {
			return err
		}
		if !validForgeSHA1(digest) {
			return fmt.Errorf("invalid output digest for %q", name)
		}
		outputs[target] = digest
	}
	ok, err := forgeOutputsMatch(ctx, outputs)
	if err != nil || ok {
		return err
	}
	procJar, err := forgeLibrary(p.root, proc.Jar)
	if err != nil {
		return err
	}
	main, err := forgeMainClass(procJar)
	if err != nil {
		return err
	}
	cp := []string{procJar}
	for _, coord := range proc.Classpath {
		file, err := forgeLibrary(p.root, coord)
		if err != nil {
			return err
		}
		if !slices.Contains(cp, file) {
			cp = append(cp, file)
		}
	}
	cmd := &launch.Command{Path: p.java, Dir: p.temp, Args: append([]string{"-Djava.io.tmpdir=" + p.temp, "-cp", strings.Join(cp, p.platform.ClasspathSeparator()), main}, args...)}
	h.SetStage("forge-processors")
	runner := launch.NewRunner(forgeLog{h}, launch.RunnerOptions{})
	child, _, err := runner.Start(ctx, cmd, proc.Jar)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = child.Kill() })
	err = child.Wait()
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if len(outputs) > 0 {
		ok, err = forgeOutputsMatch(ctx, outputs)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("processor output missing or incorrect")
		}
	}
	return nil
}

type forgeLog struct{ h task.Handle }

func (l forgeLog) Publish(e event.Event) {
	if e.Kind == event.GameLog && e.Log != nil {
		l.h.Log(e.Log.Level, "forge-processor", e.Log.Text)
	}
}

func forgeOutputsMatch(ctx context.Context, outputs map[string]string) (bool, error) {
	for file, want := range outputs {
		got, err := fsutil.HashFile(ctx, file)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !strings.EqualFold(got.SHA1, want) {
			return false, nil
		}
	}
	return len(outputs) > 0, nil
}

func forgeMappingOutput(args []string, root string) (string, error) {
	i := slices.Index(args, "--output")
	if i < 0 || i+1 >= len(args) {
		return "", fmt.Errorf("DOWNLOAD_MOJMAPS has no output")
	}
	rel, err := filepath.Rel(root, args[i+1])
	if err != nil {
		return "", err
	}
	return forgePath(root, filepath.ToSlash(rel))
}

func forgeMainClass(path string) (string, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("open processor jar: %w", err)
	}
	defer z.Close()
	b, err := forgeEntry(&z.Reader, "META-INF/MANIFEST.MF", 1<<20)
	if err != nil {
		return "", err
	}
	manifest := strings.ReplaceAll(string(b), "\r\n", "\n")
	main, _, _ := strings.Cut(manifest, "\n\n")
	for _, line := range strings.Split(strings.ReplaceAll(main, "\n ", ""), "\n") {
		name, value, ok := strings.Cut(line, ": ")
		if ok && strings.EqualFold(name, "Main-Class") && value != "" && !strings.HasPrefix(value, "-") && !strings.HasPrefix(value, "@") {
			return value, nil
		}
	}
	return "", fmt.Errorf("processor jar has no Main-Class")
}
