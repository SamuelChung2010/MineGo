package modloader

import (
	"archive/zip"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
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
			if err = extractForgeEntry(ctx, archive, entry, target, nil); err != nil {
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
