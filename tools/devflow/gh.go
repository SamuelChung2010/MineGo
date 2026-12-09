package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// ghPath finds the GitHub CLI, also where a fresh install has not reached
// the PATH of running shells yet.
func ghPath() (string, error) {
	if p, err := exec.LookPath("gh"); err == nil {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		for _, p := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "GitHub CLI", "gh.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "GitHub CLI", "gh.exe"),
		} {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	return "", errors.New("GitHub CLI (gh) not found: install it and run `gh auth login` (docs/WORKFLOW.md §1)")
}

func gh(dir string, args ...string) (string, error) {
	p, err := ghPath()
	if err != nil {
		return "", err
	}
	return run(dir, p, args...)
}

// Issue is the part of a GitHub issue devflow reads.
type Issue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // OPEN, CLOSED
	Body   string `json:"body"`
	URL    string `json:"url"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	UpdatedAt string `json:"updatedAt"`
}

func (i *Issue) labelNames() []string {
	var names []string
	for _, l := range i.Labels {
		names = append(names, l.Name)
	}
	return names
}

func (i *Issue) has(label string) bool { return slices.Contains(i.labelNames(), label) }

// labelWith returns the value of the issue's first label "prefix:value".
func (i *Issue) labelWith(prefix string) string {
	for _, n := range i.labelNames() {
		if v, ok := strings.CutPrefix(n, prefix+":"); ok {
			return v
		}
	}
	return ""
}

func viewIssue(dir string, n int) (*Issue, error) {
	out, err := gh(dir, "issue", "view", strconv.Itoa(n), "--json", "number,title,state,body,url,labels,updatedAt")
	if err != nil {
		return nil, err
	}
	var i Issue
	if err := json.Unmarshal([]byte(out), &i); err != nil {
		return nil, fmt.Errorf("issue #%d: %w", n, err)
	}
	return &i, nil
}

func listIssues(dir string, args ...string) ([]Issue, error) {
	out, err := gh(dir, append([]string{"issue", "list", "--limit", "200", "--json", "number,title,state,url,labels,updatedAt"}, args...)...)
	if err != nil {
		return nil, err
	}
	var list []Issue
	return list, json.Unmarshal([]byte(out), &list)
}

// PR is the part of a pull request devflow reads.
type PR struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"` // OPEN, CLOSED, MERGED
	IsDraft     bool   `json:"isDraft"`
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	MergedAt    string `json:"mergedAt"`
	URL         string `json:"url"`
	UpdatedAt   string `json:"updatedAt"`
}

// prsForBranch returns the pull requests whose head is branch, newest first.
func prsForBranch(dir, branch string) ([]PR, error) {
	out, err := gh(dir, "pr", "list", "--state", "all", "--head", branch, "--limit", "20",
		"--json", "number,title,state,isDraft,headRefName,headRefOid,mergedAt,url,updatedAt")
	if err != nil {
		return nil, err
	}
	var list []PR
	return list, json.Unmarshal([]byte(out), &list)
}

func listOpenPRs(dir string) ([]PR, error) {
	out, err := gh(dir, "pr", "list", "--state", "open", "--limit", "200",
		"--json", "number,title,state,isDraft,headRefName,headRefOid,mergedAt,url,updatedAt")
	if err != nil {
		return nil, err
	}
	var list []PR
	return list, json.Unmarshal([]byte(out), &list)
}

// setStatus replaces the issue's status:* label (and adds others).
func setStatus(dir string, i *Issue, status string, add ...string) error {
	args := []string{"issue", "edit", strconv.Itoa(i.Number), "--add-label", strings.Join(append([]string{"status:" + status}, add...), ",")}
	var remove []string
	for _, n := range i.labelNames() {
		if strings.HasPrefix(n, "status:") && n != "status:"+status {
			remove = append(remove, n)
		}
	}
	if len(remove) > 0 {
		args = append(args, "--remove-label", strings.Join(remove, ","))
	}
	_, err := gh(dir, args...)
	return err
}

func comment(dir string, n int, body string) error {
	_, err := gh(dir, "issue", "comment", strconv.Itoa(n), "--body", body)
	return err
}

var (
	depsSectionRE = regexp.MustCompile(`(?s)###\s*前置依赖[^\n]*\n(.*?)(?:\n###|\z)`)
	// depsLineRE matches the run of issue numbers a line starts with, after an
	// optional list marker: "- #12、#14 说明 #40" yields "#12、#14".
	depsLineRE = regexp.MustCompile(`^\s*(?:[-*+]\s+|\d+[.)]\s+)?((?:#\d+[\s,，、;；]*)+)`)
	issueRefRE = regexp.MustCompile(`#(\d+)`)
)

// dependencies returns the issue numbers listed under "### 前置依赖" in an
// issue body written by the task form. Only numbers at the start of a line
// (or of a list item) count; numbers inside explanations, such as
// "无（见 #3 的讨论）" or "#12（接口见 #40）", are not dependencies.
func dependencies(body string) []int {
	m := depsSectionRE.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	var deps []int
	for _, line := range strings.Split(m[1], "\n") {
		lead := depsLineRE.FindStringSubmatch(line)
		if lead == nil {
			continue
		}
		for _, r := range issueRefRE.FindAllStringSubmatch(lead[1], -1) {
			if n, err := strconv.Atoi(r[1]); err == nil && !slices.Contains(deps, n) {
				deps = append(deps, n)
			}
		}
	}
	return deps
}

// depDone reports whether a dependency counts as satisfied: its work is on
// main (merged, cleanup pending, or done).
func depDone(i *Issue) bool {
	return i.has("status:merged") || i.has("status:cleanup") || i.has("status:done") ||
		(i.State == "CLOSED" && !i.has("status:cancelled"))
}
