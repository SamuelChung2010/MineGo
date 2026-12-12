package content

import (
	"archive/zip"
	"cmp"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Only inspect small, named entries. No archive member is extracted, and
// malformed metadata never prevents the user from managing the file.
func readLocalMetadata(root *os.Root, t ProjectType, file *LocalFile) {
	var source fs.FS
	if file.IsDir {
		pack, err := childDir(root, file.FileName, false)
		if err != nil {
			return
		}
		defer pack.Close()
		source = pack.FS()
	} else {
		if file.Size > 512<<20 {
			return
		}
		f, err := root.Open(file.FileName)
		if err != nil {
			return
		}
		defer f.Close()
		z, err := zip.NewReader(f, file.Size)
		if err != nil {
			return
		}
		source = z
	}
	read := func(name string) []byte {
		const limit = 1 << 20
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
			return nil
		}
		// An unpacked pack only supplies two fixed, single-component names.
		if file.IsDir {
			info, err := fs.Lstat(source, name)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		f, err := source.Open(name)
		if err != nil {
			return nil
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil || len(data) > limit {
			return nil
		}
		return data
	}
	if t != Mod {
		var doc struct {
			Pack struct {
				Name, Version                string
				Author, Authors, Description any
			}
		}
		if json.Unmarshal(read("pack.mcmeta"), &doc) == nil {
			p := doc.Pack
			file.Name = cmp.Or(p.Name, packDescription(p.Description))
			file.Version = p.Version
			file.Author = cmp.Or(authorNames(p.Authors), authorNames(p.Author))
		}
		file.Icon = read("pack.png")
		return
	}
	for _, name := range []string{"fabric.mod.json", "quilt.mod.json", "META-INF/mods.toml", "META-INF/neoforge.mods.toml", "mcmod.info"} {
		data := read(name)
		if len(data) == 0 {
			continue
		}
		var meta modMetadata
		if strings.HasSuffix(name, ".toml") {
			meta = forgeMetadata(data)
		} else {
			meta = jsonModMetadata(data)
		}
		if meta.Name == "" && meta.Version == "" && meta.Author == "" && meta.Icon == "" {
			continue
		}
		file.Name, file.Version, file.Author = meta.Name, meta.Version, meta.Author
		if meta.Icon != "" {
			file.Icon = read(meta.Icon)
		}
		return
	}
}

func packDescription(v any) string {
	var b strings.Builder
	var appendText func(any)
	appendText = func(v any) {
		switch x := v.(type) {
		case string:
			b.WriteString(x)
		case []any:
			for _, part := range x {
				appendText(part)
			}
		case map[string]any:
			appendText(x["text"])
			appendText(x["extra"])
		}
	}
	appendText(v)
	return strings.TrimSpace(b.String())
}

type modMetadata struct{ Name, Version, Author, Icon string }

func jsonModMetadata(data []byte) modMetadata {
	var raw any
	if json.Unmarshal(data, &raw) != nil {
		return modMetadata{}
	}
	obj, _ := raw.(map[string]any)
	// Legacy mcmod.info is either an array or a modList wrapper.
	if list, ok := obj["modList"]; ok {
		raw = list
	}
	if mods, ok := raw.([]any); ok && len(mods) > 0 {
		obj, _ = mods[0].(map[string]any)
	}
	if q, ok := obj["quilt_loader"].(map[string]any); ok {
		obj, _ = q["metadata"].(map[string]any)
		if obj != nil {
			obj["version"] = q["version"]
		}
	}
	str := func(key string) string { v, _ := obj[key].(string); return v }
	icon := cmp.Or(str("icon"), str("logoFile"))
	if sizes, ok := obj["icon"].(map[string]any); ok {
		largest := 0
		for key, value := range sizes {
			size, _ := strconv.Atoi(key)
			if path, ok := value.(string); ok && size > largest {
				icon, largest = path, size
			}
		}
	}
	return modMetadata{cmp.Or(str("name"), str("id"), str("modid")), str("version"), cmp.Or(authorNames(obj["authors"]), authorNames(obj["authorList"]), authorNames(obj["contributors"])), icon}
}

func authorNames(v any) string {
	var names []string
	switch x := v.(type) {
	case string:
		return x
	case []any:
		for _, entry := range x {
			if obj, ok := entry.(map[string]any); ok {
				entry = obj["name"]
			}
			if name, ok := entry.(string); ok && name != "" {
				names = append(names, name)
			}
		}
	case map[string]any:
		for name := range x {
			names = append(names, name)
		}
		slices.Sort(names)
	}
	return strings.Join(names, ", ")
}

// Forge and NeoForge use the first [[mods]] table for the primary mod.
// Read only simple quoted fields and ignore multiline descriptions.
func forgeMetadata(data []byte) modMetadata {
	var meta modMetadata
	var multiline string
	inMod := false
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if multiline != "" {
			if strings.Contains(line, multiline) {
				multiline = ""
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			if inMod {
				break
			}
			inMod = strings.HasPrefix(line, "[[mods]]")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, "\"\"\"") || strings.HasPrefix(value, "'''") {
			if !strings.Contains(value[3:], value[:3]) {
				multiline = value[:3]
			}
			continue
		}
		if !inMod || len(value) < 2 {
			continue
		}
		switch value[0] {
		case '"':
			quoted, err := strconv.QuotedPrefix(value)
			if err != nil {
				continue
			}
			value, _ = strconv.Unquote(quoted)
		case '\'':
			value, _, ok = strings.Cut(value[1:], "'")
			if !ok {
				continue
			}
		default:
			continue
		}
		switch strings.TrimSpace(key) {
		case "displayName":
			meta.Name = value
		case "version":
			if !strings.Contains(value, "${") {
				meta.Version = value
			}
		case "authors":
			meta.Author = value
		case "logoFile":
			meta.Icon = value
		}
	}
	return meta
}
