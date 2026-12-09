package main

import (
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseWorktrees(t *testing.T) {
	// `git worktree list --porcelain -z`, as git 2.54 prints it.
	out := strings.Join([]string{
		"worktree C:/Users/u/Documents/MineGo Launcher", "HEAD 1111111111111111111111111111111111111111", "branch refs/heads/main", "",
		"worktree C:/Users/u/Documents/MineGo-worktrees/012-download-engine", "HEAD 2222222222222222222222222222222222222222", "branch refs/heads/task/012-download-engine", "locked minego #12 agent=codex machine=m2", "",
		"worktree C:/Users/u/.codex/worktrees/ab12/MineGo", "HEAD 3333333333333333333333333333333333333333", "detached", "",
		"worktree C:/gone", "HEAD 4444444444444444444444444444444444444444", "branch refs/heads/task/013-x", "locked", "prunable gitdir file points to non-existent location", "",
	}, "\x00")
	got := parseWorktrees(out)
	if len(got) != 4 {
		t.Fatalf("parsed %d worktrees: %+v", len(got), got)
	}
	if got[0].Path != filepath.Clean(filepath.FromSlash("C:/Users/u/Documents/MineGo Launcher")) || got[0].Branch != "main" {
		t.Errorf("main: %+v", got[0])
	}
	if w := got[1]; w.Branch != "task/012-download-engine" || !w.Locked || w.Reason != "minego #12 agent=codex machine=m2" {
		t.Errorf("task worktree: %+v", w)
	}
	if w := got[2]; !w.Detached || w.Branch != "" {
		t.Errorf("detached worktree: %+v", w)
	}
	if w := got[3]; w.Prunable == "" || !w.Locked || w.Reason != "" {
		t.Errorf("prunable worktree: %+v", w)
	}
}

func TestTaskBranchNames(t *testing.T) {
	if b := taskBranch(12, "download-engine"); b != "task/012-download-engine" {
		t.Errorf("taskBranch = %q", b)
	}
	if b := taskBranch(1234, "x"); b != "task/1234-x" {
		t.Errorf("taskBranch = %q", b)
	}
	good := map[string]int{"task/012-download-engine": 12, "task/001-a": 1, "task/1234-x1-y2": 1234}
	for b, want := range good {
		if n, _, ok := parseTaskBranch(b); !ok || n != want {
			t.Errorf("parseTaskBranch(%q) = %d, %v", b, n, ok)
		}
	}
	for _, b := range []string{"task/12-x", "task/012-", "task/012-Download", "feature/core", "task/012-a--b", "worktree-foo", "main"} {
		if _, _, ok := parseTaskBranch(b); ok {
			t.Errorf("parseTaskBranch(%q) accepted", b)
		}
	}
	if validSlug("Download") || validSlug("a_b") || !validSlug("java-discovery") {
		t.Error("validSlug misjudges")
	}
}

func TestDependencies(t *testing.T) {
	body := "### 目标\n做点事 #99 不算\n\n### 前置依赖\n#12, #14\n- #12 again\n\n### 范围\n#77 不算\n"
	if got := dependencies(body); !slices.Equal(got, []int{12, 14}) {
		t.Errorf("dependencies = %v", got)
	}
	if got := dependencies("### 前置依赖\n\n无\n"); len(got) != 0 {
		t.Errorf("no dependencies: %v", got)
	}
	if got := dependencies("### 前置依赖\n#3"); !slices.Equal(got, []int{3}) {
		t.Errorf("last section: %v", got)
	}
}

func TestDependenciesIgnoreExplanations(t *testing.T) {
	cases := map[string][]int{
		"### 前置依赖\n无（按 `event.Publisher` 接口编写，见 #1 的讨论）\n": nil,
		"### 前置依赖\n#2、#3、#5\n":                             {2, 3, 5},
		"### 前置依赖\n- #12（需要 #40 的接口）\n- #14: 见 #41\n":      {12, 14},
		"### 前置依赖\n1. #7\n2) #8 和 #9\n":                    {7, 8},
		"### 前置依赖\n#11，#15；#16\n说明：#99 只是参考\n":             {11, 15, 16},
		"### 前置依赖\n需要 #5 先合并\n":                            nil,
	}
	for body, want := range cases {
		if got := dependencies(body); !slices.Equal(got, want) {
			t.Errorf("dependencies(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestDepDone(t *testing.T) {
	mk := func(state string, labels ...string) *Issue {
		i := &Issue{State: state}
		for _, l := range labels {
			i.Labels = append(i.Labels, struct {
				Name string `json:"name"`
			}{l})
		}
		return i
	}
	cases := []struct {
		i    *Issue
		want bool
	}{
		{mk("OPEN", "status:merged"), true},
		{mk("OPEN", "status:cleanup"), true},
		{mk("CLOSED", "status:done"), true},
		{mk("OPEN", "status:review"), false},
		{mk("CLOSED", "status:cancelled"), false},
	}
	for _, c := range cases {
		if got := depDone(c.i); got != c.want {
			t.Errorf("depDone(%s %v) = %v", c.i.State, c.i.labelNames(), got)
		}
	}
}

// The cases that matter after squash merges: a merged PR whose head holds
// the local branch is safe; anything that could lose work is not.
func TestDecideCleanup(t *testing.T) {
	cases := []struct {
		name string
		f    cleanupFacts
		safe bool
	}{
		{"merged, local equals PR head", cleanupFacts{PRState: "MERGED", LocalTip: "a", LocalInPR: true}, true},
		{"merged, no local branch left", cleanupFacts{PRState: "MERGED"}, true},
		{"merged, local has extra commits", cleanupFacts{PRState: "MERGED", LocalTip: "b", LocalInPR: false}, false},
		{"merged, dirty worktree", cleanupFacts{PRState: "MERGED", LocalTip: "a", LocalInPR: true, Dirty: []string{"?? notes.txt"}}, false},
		{"merged, worktree in use", cleanupFacts{PRState: "MERGED", LocalInPR: true, InUse: true}, false},
		{"merged, foreign lock", cleanupFacts{PRState: "MERGED", ForeignLock: "codex app"}, false},
		{"open PR", cleanupFacts{PRState: "OPEN", LocalTip: "a", LocalInPR: true}, false},
		{"no PR", cleanupFacts{LocalTip: "a"}, false},
		{"closed, not cancelled", cleanupFacts{PRState: "CLOSED", LocalTip: "a", LocalInPR: true}, false},
		{"closed and cancelled", cleanupFacts{PRState: "CLOSED", Cancelled: true, LocalTip: "a", LocalInPR: true}, true},
	}
	for _, c := range cases {
		why := decideCleanup(c.f)
		if (len(why) == 0) != c.safe {
			t.Errorf("%s: safe=%v, reasons %q", c.name, len(why) == 0, why)
		}
	}
}

func TestCheckFile(t *testing.T) {
	cases := []struct {
		path    string
		size    int64
		content string
		want    int
	}{
		{"core/x.go", 10, "package x\n", 0},
		{"libs/lwjgl.jar", 10, "", 1},
		{"build/app.exe", 10, "", 1},
		{".env", 5, "A=1\n", 1},
		{"big.json", maxFileSize + 1, "", 1},
		{"leak.go", 60, "const t = \"ghp_" + strings.Repeat("a", 36) + "\"\n", 1},
		{"fixture_test.go", 60, "const t = \"ghp_" + strings.Repeat("a", 36) + "\" // devflow:allow-secret\n", 0},
		{"key.txt", 40, "-----BEGIN RSA PRIVATE KEY-----\n", 1}, // devflow:allow-secret (fake key header)
		{"cfg.json", 80, `{"client_secret": "` + strings.Repeat("Z", 30) + `"}`, 1},
		{"research/verify/results/cmd-go-26.3.json", 40, "\"--accessToken\",\n\"offline-token\",\n", 0},
	}
	for _, c := range cases {
		got := checkFile(c.path, c.size, []byte(c.content))
		if len(got) != c.want {
			t.Errorf("%s: %d findings %v, want %d", c.path, len(got), got, c.want)
		}
	}
}

func TestViolations(t *testing.T) {
	core := modulePath + "/core/download"
	if v := violations(core, []string{"context", modulePath + "/core/task", "golang.org/x/sync/errgroup"}); len(v) != 0 {
		t.Errorf("clean core package flagged: %v", v)
	}
	if v := violations(core, []string{"github.com/egoist/mygo/netproxy"}); len(v) != 1 {
		t.Errorf("mygo import not flagged: %v", v)
	}
	if v := violations(core, []string{modulePath + "/internal/gui"}); len(v) != 1 {
		t.Errorf("GUI import not flagged: %v", v)
	}
	if v := violations(modulePath+"/internal/gui", []string{"github.com/egoist/mygo/ui"}); len(v) != 0 {
		t.Errorf("the GUI may import MyGo: %v", v)
	}
	if !coreAllowedThirdParty("golang.org/x/sys/windows") || coreAllowedThirdParty("github.com/some/lib") {
		t.Error("coreAllowedThirdParty misjudges")
	}
}

func TestParseArgs(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	slug := fs.String("slug", "", "")
	apply := fs.Bool("apply", false, "")
	if err := parseArgs(fs, []string{"12", "-slug", "java-discovery", "-apply"}); err != nil {
		t.Fatal(err)
	}
	if *slug != "java-discovery" || !*apply || fs.NArg() != 1 || fs.Arg(0) != "12" {
		t.Errorf("slug %q apply %v args %v", *slug, *apply, fs.Args())
	}
}

func TestFromPR(t *testing.T) {
	for s, want := range map[string]bool{
		"#12: download engine (#45)":        true,
		"#12: download engine (#45) ":       true,
		"download: fix race":                false,
		"Merge branch 'main' (#3) into x y": false,
	} {
		if got := fromPR(s); got != want {
			t.Errorf("fromPR(%q) = %v", s, got)
		}
	}
}

func TestGitAtLeast(t *testing.T) {
	if !gitAtLeast("git version 2.54.0.windows.1", 2, 36) || gitAtLeast("git version 2.30.1", 2, 36) {
		t.Error("gitAtLeast misjudges")
	}
}

// Issue comments are public with the repository: a worktree is named after its
// task branch, never by its local path. That holds for worktrees outside the
// home directory (a custom MINEGO_WORKTREES or an adopted agent-tool worktree)
// and when the home directory is unknown (review of PR #16).
func TestWorktreeRefKeepsLocalPathsOut(t *testing.T) {
	cases := []struct{ path, root, want string }{
		{"C:/Users/example/Documents/MineGo-worktrees/014-x", "C:/Users/example/Documents/MineGo-worktrees", "014-x"},
		{"D:/Profiles/example/worktrees/014-x", "D:/Profiles/example/worktrees", "014-x"},
		{"/srv/example/worktrees/014-x", "/srv/example/worktrees", "014-x"},
		{"C:/Users/example/.codex/worktrees/ab12/MineGo", "C:/Users/example/Documents/MineGo-worktrees", "014-x (adopted)"},
		{"D:/Profiles/example/MineGo/.claude/worktrees/brave-fox", "D:/Profiles/example/worktrees", "014-x (adopted)"},
		{"/home/example/MineGo/.claude/worktrees/014-x", "/home/example/MineGo-worktrees", "014-x (adopted)"},
	}
	check := func(t *testing.T) {
		for _, c := range cases {
			got := worktreeRef("task/014-x", filepath.FromSlash(c.path), filepath.FromSlash(c.root))
			if got != c.want {
				t.Errorf("worktreeRef(%q) = %q, want %q", c.path, got, c.want)
			}
			for _, part := range []string{"example", "Users", "Profiles", "home", "srv", "codex", "claude", "worktrees", ":", "/", `\`} {
				if strings.Contains(got, part) {
					t.Errorf("worktreeRef(%q) = %q carries %q from the local path", c.path, got, part)
				}
			}
		}
	}
	t.Run("home known", check)
	t.Run("home unknown", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "")
		check(t)
	})
}
