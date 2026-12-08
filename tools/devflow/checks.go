package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// maxFileSize is the largest file the repository accepts. Larger evidence
// stays out of Git (research/HANDOFF.md says how to regenerate it).
const maxFileSize = 1 << 20

// forbiddenExt are file types that never belong in the repository: game
// files, runtimes, binaries, archives, keys.
var forbiddenExt = []string{
	".jar", ".class", ".exe", ".dll", ".so", ".dylib", ".msi", ".dmg",
	".zip", ".7z", ".rar", ".mrpack", ".pfx", ".p12", ".pem", ".key", ".keystore",
}

type secretRule struct {
	name string
	re   *regexp.Regexp
}

// secretRules find credentials. A line holding "devflow:allow-secret" is
// skipped, for test fixtures that need fake ones.
var secretRules = []secretRule{
	{"GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{"private key", regexp.MustCompile(`-----BEGIN ([A-Z]+ )?PRIVATE KEY-----`)},
	{"AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"Anthropic/OpenAI key", regexp.MustCompile(`\bsk-(ant-)?[A-Za-z0-9_-]{32,}\b`)},
	{"JSON Web Token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"CurseForge API key", regexp.MustCompile(`\$2a\$10\$[./A-Za-z0-9]{53}`)},
	{"Microsoft refresh token", regexp.MustCompile(`\bM\.C\d{3}_[A-Za-z0-9!*$]{40,}`)},
	{"assigned secret", regexp.MustCompile(`(?i)\b(client_secret|api_key|apikey|access_token|refresh_token|password)\b["']?\s*[:=]\s*["'][A-Za-z0-9+/_.\-]{24,}["']`)},
}

type finding struct{ path, what string }

// checkFile checks one tracked file's name, size and content.
func checkFile(path string, size int64, content []byte) []finding {
	var fs []finding
	ext := strings.ToLower(filepath.Ext(path))
	base := strings.ToLower(filepath.Base(path))
	if slices.Contains(forbiddenExt, ext) {
		fs = append(fs, finding{path, "forbidden file type " + ext + " (game files, binaries, archives and keys stay out of Git)"})
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		fs = append(fs, finding{path, "environment file (may hold secrets)"})
	}
	if size > maxFileSize {
		fs = append(fs, finding{path, fmt.Sprintf("%d bytes, over the %d-byte limit", size, maxFileSize)})
		return fs
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return fs // binary: names and sizes only
	}
	sc := bufio.NewScanner(bytes.NewReader(content))
	sc.Buffer(make([]byte, 0, 64*1024), maxFileSize)
	for ln := 1; sc.Scan(); ln++ {
		line := sc.Text()
		if strings.Contains(line, "devflow:allow-secret") {
			continue
		}
		for _, r := range secretRules {
			if r.re.MatchString(line) {
				fs = append(fs, finding{fmt.Sprintf("%s:%d", path, ln), "possible " + r.name})
			}
		}
	}
	return fs
}

// runCheckRepo checks every file Git tracks or has staged.
func runCheckRepo(args []string) error {
	fs := flag.NewFlagSet("check-repo", flag.ExitOnError)
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	top, err := git(wd, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	out, err := git(top, "ls-files", "-z", "--cached")
	if err != nil {
		return err
	}
	var all []finding
	n := 0
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		full := filepath.Join(top, filepath.FromSlash(p))
		st, err := os.Stat(full)
		if err != nil {
			continue // deleted in the worktree, staged removal
		}
		n++
		var content []byte
		if st.Size() <= maxFileSize {
			if content, err = os.ReadFile(full); err != nil {
				return err
			}
		}
		all = append(all, checkFile(p, st.Size(), content)...)
	}
	if len(all) == 0 {
		fmt.Printf("check-repo: %d files, no problems.\n", n)
		return nil
	}
	for _, f := range all {
		fmt.Printf("%s: %s\n", f.path, f.what)
	}
	fmt.Printf("check-repo: %d problem(s) in %d files. Remove the file, or mark a fake secret in a test with devflow:allow-secret.\n", len(all), n)
	return errFindings
}

// importRule forbids packages matching From to depend on packages matching
// any of Deny, directly or not.
type importRule struct {
	from string
	deny []string
	why  string
}

const modulePath = "github.com/SamuelChung2010/MineGo"

var importRules = []importRule{
	{modulePath + "/core", []string{"github.com/egoist/mygo", modulePath + "/internal/", modulePath + "/cmd/"},
		"Core is independent of the UI framework and of the app (ADR 0002)"},
}

// coreAllowedThirdParty are the non-standard modules Core may use without
// an ADR: the module itself and the Go project's x/ repositories.
func coreAllowedThirdParty(path string) bool {
	return strings.HasPrefix(path, modulePath+"/") || strings.HasPrefix(path, "golang.org/x/") || strings.HasPrefix(path, "vendor/golang.org/x/")
}

// violations checks one package's dependency list against the rules.
func violations(pkg string, deps []string) []string {
	var v []string
	for _, r := range importRules {
		if pkg != r.from && !strings.HasPrefix(pkg, r.from+"/") {
			continue
		}
		for _, d := range deps {
			for _, deny := range r.deny {
				if d == strings.TrimSuffix(deny, "/") || strings.HasPrefix(d, strings.TrimSuffix(deny, "/")+"/") {
					v = append(v, fmt.Sprintf("%s depends on %s: %s", pkg, d, r.why))
				}
			}
		}
	}
	return v
}

// runArchcheck enforces the import rules with `go list -deps`.
func runArchcheck(args []string) error {
	fs := flag.NewFlagSet("archcheck", flag.ExitOnError)
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	main, err := mainRoot()
	if err != nil {
		wd, _ := os.Getwd()
		main = wd
	}
	out, err := run(main, "go", "list", "-deps", "-json=ImportPath,Standard,Deps", "./core/...")
	if err != nil {
		return err
	}
	var bad []string
	dec := json.NewDecoder(strings.NewReader(out))
	for dec.More() {
		var p struct {
			ImportPath string
			Standard   bool
			Deps       []string
		}
		if err := dec.Decode(&p); err != nil {
			return err
		}
		if p.Standard {
			continue
		}
		if strings.HasPrefix(p.ImportPath, modulePath+"/core") {
			bad = append(bad, violations(p.ImportPath, p.Deps)...)
		} else if !coreAllowedThirdParty(p.ImportPath) {
			bad = append(bad, fmt.Sprintf("Core depends on %s: Core uses the standard library and golang.org/x only, unless an ADR adds a module", p.ImportPath))
		}
	}
	slices.Sort(bad)
	bad = slices.Compact(bad)
	if len(bad) == 0 {
		fmt.Println("archcheck: Core's imports follow the rules.")
		return nil
	}
	for _, b := range bad {
		fmt.Println(b)
	}
	return errFindings
}

// label is one entry of .github/labels.json.
type label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// runLabels creates or updates the repository's labels from
// .github/labels.json. Labels not in the file are reported, never deleted.
func runLabels(args []string) error {
	fs := flag.NewFlagSet("labels", flag.ExitOnError)
	apply := fs.Bool("apply", false, "create and update labels (default: show the plan)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	main, err := mainRoot()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(main, ".github", "labels.json"))
	if err != nil {
		return err
	}
	var want []label
	if err := json.Unmarshal(b, &want); err != nil {
		return fmt.Errorf("labels.json: %w", err)
	}
	out, err := gh(main, "label", "list", "--limit", "500", "--json", "name,color,description")
	if err != nil {
		return err
	}
	var have []label
	if err := json.Unmarshal([]byte(out), &have); err != nil {
		return err
	}
	byName := map[string]label{}
	for _, l := range have {
		byName[l.Name] = l
	}
	changes := 0
	for _, l := range want {
		h, ok := byName[l.Name]
		if ok && strings.EqualFold(h.Color, l.Color) && h.Description == l.Description {
			continue
		}
		changes++
		verb := "create"
		if ok {
			verb = "update"
		}
		fmt.Printf("%s %s (#%s) %s\n", verb, l.Name, l.Color, l.Description)
		if *apply {
			if _, err := gh(main, "label", "create", l.Name, "--color", l.Color, "--description", l.Description, "--force"); err != nil {
				return err
			}
		}
	}
	for _, h := range have {
		if !slices.ContainsFunc(want, func(l label) bool { return l.Name == h.Name }) {
			fmt.Printf("extra %s (not in labels.json; left as is)\n", h.Name)
		}
	}
	switch {
	case changes == 0:
		fmt.Println("labels: up to date.")
	case !*apply:
		fmt.Printf("labels: %d change(s); run with -apply.\n", changes)
	}
	return nil
}
