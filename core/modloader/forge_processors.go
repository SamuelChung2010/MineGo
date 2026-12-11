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

func planForgeProcessors(ctx context.Context, profile *forgeProfile, archive *zip.Reader, root, installer, temp, game string) ([]Processor, error) {
	jar, err := forgePath(root, "versions/"+game+"/"+game+".jar")
	if err != nil {
		return nil, err
	}
	values := map[string]string{"SIDE": "client", "ROOT": root, "MINECRAFT_VERSION": game, "LIBRARY_DIR": filepath.Join(root, "libraries"), "MINECRAFT_JAR": jar, "INSTALLER": installer}
	for key, d := range profile.Data {
		if _, reserved := values[key]; reserved {
			return nil, fmt.Errorf("reserved processor data key %q", key)
		}
		value := d.Client
		switch {
		case strings.HasPrefix(value, "/"):
			entry := strings.TrimPrefix(value, "/")
			target, err := forgePath(temp, "processor-data/"+entry)
			if err != nil {
				return nil, err
			}
			if err = extractForgeEntry(archive, entry, target, nil); err != nil {
				return nil, err
			}
			value = target
		case strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]"):
			value, err = forgeLibrary(root, value[1:len(value)-1])
			if err != nil {
				return nil, err
			}
		case len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'':
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}

	var steps []Processor
	for _, spec := range profile.Processors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !spec.client() || spec.downloadsMappings() {
			continue
		}
		jar, err := forgeLibrary(root, spec.Jar)
		if err != nil {
			return nil, err
		}
		step := Processor{Jar: jar}
		for _, coord := range spec.Classpath {
			path, err := forgeLibrary(root, coord)
			if err != nil {
				return nil, err
			}
			if path != jar && !slices.Contains(step.Classpath, path) {
				step.Classpath = append(step.Classpath, path)
			}
		}
		for _, arg := range spec.Args {
			value, err := expandForgeArg(arg, root, values)
			if err != nil {
				return nil, err
			}
			step.Args = append(step.Args, value)
		}
		for name, hash := range spec.Outputs {
			target, err := expandForgeArg(name, root, values)
			if err != nil {
				return nil, err
			}
			if !filepath.IsAbs(target) {
				return nil, fmt.Errorf("relative processor output %q", name)
			}
			rel, err := filepath.Rel(root, target)
			if err != nil {
				return nil, err
			}
			target, err = forgePath(root, filepath.ToSlash(rel))
			if err != nil {
				return nil, err
			}
			digest, err := expandForgeArg(hash, root, values)
			if err != nil {
				return nil, err
			}
			if !validForgeSHA1(digest) {
				return nil, fmt.Errorf("invalid processor output digest for %q", name)
			}
			if step.Outputs == nil {
				step.Outputs = make(map[string]string)
			}
			step.Outputs[target] = strings.ToLower(digest)
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func (proc forgeProcessor) client() bool {
	return len(proc.Sides) == 0 || slices.Contains(proc.Sides, "client")
}

func (proc forgeProcessor) downloadsMappings() bool {
	i := slices.Index(proc.Args, "--task")
	return i >= 0 && i+1 < len(proc.Args) && proc.Args[i+1] == "DOWNLOAD_MOJMAPS"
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

// RunForgeProcessors executes the planned client steps in order with the
// selected runtime. The caller keeps tempDir alive and owns the child's
// .incomplete marker until the last output has been verified.
func RunForgeProcessors(ctx context.Context, steps []Processor, javaPath, gameRoot, tempDir string, p platform.Platform, h task.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := filepath.Abs(gameRoot)
	if err != nil {
		return err
	}
	if err = instance.EnsureLauncherProfiles(root); err != nil {
		return err
	}
	if len(steps) == 0 {
		return nil
	}
	if javaPath == "" || tempDir == "" {
		return fmt.Errorf("missing processor Java executable or working directory")
	}
	javaPath, err = filepath.Abs(javaPath)
	if err != nil {
		return err
	}
	tempDir, err = filepath.Abs(tempDir)
	if err != nil {
		return err
	}
	h.SetStage("forge-processors")
	runner := launch.NewRunner(forgeLog{h}, launch.RunnerOptions{})
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := runForgeStep(ctx, runner, step, javaPath, tempDir, p); err != nil {
			return fmt.Errorf("Forge processor %s: %w", filepath.Base(step.Jar), err)
		}
	}
	return nil
}

func runForgeStep(ctx context.Context, runner launch.Runner, step Processor, javaPath, temp string, p platform.Platform) error {
	ok, err := forgeOutputsMatch(ctx, step.Outputs)
	if err != nil || ok {
		return err
	}
	main, err := forgeMainClass(step.Jar)
	if err != nil {
		return err
	}
	cp := append([]string{step.Jar}, step.Classpath...)
	args := []string{"-Djava.io.tmpdir=" + temp, "-cp", strings.Join(cp, p.ClasspathSeparator()), main}
	cmd := &launch.Command{Path: javaPath, Dir: temp, Args: append(args, step.Args...)}
	child, _, err := runner.Start(ctx, cmd, filepath.Base(step.Jar))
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
	if len(step.Outputs) > 0 {
		ok, err = forgeOutputsMatch(ctx, step.Outputs)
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
