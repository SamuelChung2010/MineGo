package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// run runs a program in dir and returns its trimmed standard output. The
// error carries the program's standard error.
func run(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return strings.TrimSpace(out.String()), fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, msg)
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

func git(dir string, args ...string) (string, error) { return run(dir, "git", args...) }

// gitOK runs git and reports whether it exited with status 0, for commands
// whose exit status is the answer (merge-base --is-ancestor, show-ref).
func gitOK(dir string, args ...string) (bool, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git %s: %v", strings.Join(args, " "), err)
}

// mainRoot returns the main working tree of the repository containing the
// current directory, whichever worktree the command runs in.
func mainRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	common, err := git(wd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("not inside a Git repository: %w", err)
	}
	common = filepath.Clean(filepath.FromSlash(common))
	if filepath.Base(common) != ".git" {
		return "", fmt.Errorf("unexpected Git directory %s (bare repositories are not supported)", common)
	}
	return filepath.Dir(common), nil
}

// worktreesRoot returns where new task worktrees go.
func worktreesRoot(main string) string {
	if v := env("MINEGO_WORKTREES", ""); v != "" {
		return filepath.Clean(v)
	}
	return filepath.Join(filepath.Dir(main), "MineGo-worktrees")
}

// Worktree is one entry of `git worktree list --porcelain -z`.
type Worktree struct {
	Path     string
	HEAD     string
	Branch   string // short name, "" when detached or bare
	Bare     bool
	Detached bool
	Locked   bool
	Reason   string // lock reason
	Prunable string // prunable reason, "" when not prunable
}

// parseWorktrees parses NUL-terminated porcelain output: attributes end with
// NUL, records end with an empty attribute.
func parseWorktrees(out string) []Worktree {
	var list []Worktree
	var cur *Worktree
	for _, f := range strings.Split(out, "\x00") {
		if f == "" {
			if cur != nil {
				list = append(list, *cur)
				cur = nil
			}
			continue
		}
		key, val, _ := strings.Cut(f, " ")
		switch key {
		case "worktree":
			if cur != nil {
				list = append(list, *cur)
			}
			cur = &Worktree{Path: filepath.Clean(filepath.FromSlash(val))}
		case "HEAD":
			cur.HEAD = val
		case "branch":
			cur.Branch = strings.TrimPrefix(val, "refs/heads/")
		case "bare":
			cur.Bare = true
		case "detached":
			cur.Detached = true
		case "locked":
			cur.Locked, cur.Reason = true, val
		case "prunable":
			cur.Prunable = val
			if cur.Prunable == "" {
				cur.Prunable = "prunable"
			}
		}
	}
	if cur != nil {
		list = append(list, *cur)
	}
	return list
}

func listWorktrees(main string) ([]Worktree, error) {
	out, err := git(main, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return parseWorktrees(out), nil
}

var taskBranchRE = regexp.MustCompile(`^task/(\d{3,})-([a-z0-9]+(?:-[a-z0-9]+)*)$`)

// taskBranch returns the branch name of a task: task/012-download-engine.
func taskBranch(issue int, slug string) string { return fmt.Sprintf("task/%03d-%s", issue, slug) }

// parseTaskBranch returns the issue number and slug of a task branch.
func parseTaskBranch(b string) (issue int, slug string, ok bool) {
	m := taskBranchRE.FindStringSubmatch(b)
	if m == nil {
		return 0, "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, "", false
	}
	return n, m[2], true
}

var slugRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validSlug(s string) bool { return len(s) <= 40 && slugRE.MatchString(s) }

// dirtyFiles lists uncommitted changes and untracked files (ignored files
// excluded) of a worktree.
func dirtyFiles(path string) ([]string, error) {
	out, err := git(path, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// samePath compares paths as the file system does (case-insensitively on
// Windows and macOS's default volumes).
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// localBranches returns the short names of local branches under prefix.
func localBranches(main, prefix string) ([]string, error) {
	out, err := git(main, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+prefix)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// remoteBranches returns the short names (without "origin/") of
// remote-tracking branches under prefix.
func remoteBranches(main, prefix string) ([]string, error) {
	out, err := git(main, "for-each-ref", "--format=%(refname)", "refs/remotes/origin/"+prefix)
	if err != nil || out == "" {
		return nil, err
	}
	var list []string
	for _, r := range strings.Split(out, "\n") {
		list = append(list, strings.TrimPrefix(r, "refs/remotes/origin/"))
	}
	return list, nil
}

func refExists(dir, ref string) bool {
	ok, _ := gitOK(dir, "show-ref", "--verify", "--quiet", ref)
	return ok
}

// branchMeta reads devflow's records of a branch from the clone's config
// (shared by all its worktrees): minego-issue, minego-agent, minego-machine.
func branchMeta(main, branch, key string) string {
	v, _ := git(main, "config", "--get", "branch."+branch+".minego-"+key)
	return v
}

func setBranchMeta(main, branch, key, value string) error {
	_, err := git(main, "config", "branch."+branch+".minego-"+key, value)
	return err
}
