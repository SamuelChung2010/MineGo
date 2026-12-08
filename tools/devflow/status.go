package main

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// problem is something `status` wants a person or agent to act on.
type problem struct {
	kind   string
	detail string
	fix    string
}

// runStatus inventories worktrees, task branches, issues and pull requests,
// and lists problems with the fix for each. It changes nothing (except
// -fetch updating remote-tracking refs).
func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	fetch := fs.Bool("fetch", true, "fetch origin first (git fetch --prune)")
	days := fs.Int("days", 2, "flag in-progress work without commits for this many days")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	main, err := mainRoot()
	if err != nil {
		return err
	}
	if *fetch {
		if _, err := git(main, "fetch", "origin", "--prune"); err != nil {
			fmt.Fprintln(os.Stderr, "warning: fetch failed, remote state may be stale:", err)
		}
	}
	machine := machineID(main)
	fmt.Printf("Repository: %s\nMachine: %s   Worktree root: %s\n\n", main, orDash(machine), worktreesRoot(main))

	var problems []problem
	wts, err := listWorktrees(main)
	if err != nil {
		return err
	}
	_, ghErr := ghPath()
	haveGH := ghErr == nil
	issues := map[int]*Issue{}
	issue := func(n int) *Issue {
		if !haveGH {
			return nil
		}
		if i, ok := issues[n]; ok {
			return i
		}
		i, err := viewIssue(main, n)
		if err != nil {
			i = nil
		}
		issues[n] = i
		return i
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKTREE\tBRANCH\tTASK\tSTATE")
	for _, w := range wts {
		state := []string{}
		task := "-"
		switch {
		case samePath(w.Path, main):
			task = "(main clone)"
			if w.Branch != "main" {
				problems = append(problems, problem{"main clone off main", fmt.Sprintf("%s is on %q", w.Path, w.Branch), "git -C <main clone> switch main (work happens in task worktrees)"})
			}
		case w.Prunable != "":
			state = append(state, "prunable")
			problems = append(problems, problem{"prunable worktree", w.Path + ": " + w.Prunable, "go run ./tools/devflow prune (dry run), then prune -apply"})
		case w.Detached:
			state = append(state, "detached")
			problems = append(problems, problem{"detached worktree", w.Path + " (agent tool worktree?)", "register it: devflow start <issue> -adopt <path>, or remove it after saving its work"})
		default:
			n, _, ok := parseTaskBranch(w.Branch)
			if !ok {
				state = append(state, "unregistered")
				problems = append(problems, problem{"worktree without task", fmt.Sprintf("%s on branch %s", w.Path, w.Branch), "adopt it into a task (devflow start <issue> -adopt <path>) or remove it after saving its work"})
				break
			}
			task = "#" + strconv.Itoa(n)
			if branchMeta(main, w.Branch, "issue") == "" {
				state = append(state, "no-record")
				problems = append(problems, problem{"unregistered task branch", w.Branch, "devflow start registers branches; ask the coordinator who owns it"})
			}
			if dirty, _ := dirtyFiles(w.Path); len(dirty) > 0 {
				state = append(state, fmt.Sprintf("dirty(%d)", len(dirty)))
			}
			state = append(state, branchState(main, w.Branch, *days, &problems)...)
			if i := issue(n); i != nil {
				state = append(state, "issue:"+strings.ToLower(i.State)+"/"+orDash(i.labelWith("status")))
				problems = append(problems, issueProblems(main, i, w.Branch, true)...)
			}
		}
		if w.Locked {
			state = append(state, "locked")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", w.Path, orDash(w.Branch), task, strings.Join(state, " "))
	}
	tw.Flush()

	// Task branches without a worktree here.
	lbs, _ := localBranches(main, "task/")
	rbs, _ := remoteBranches(main, "task/")
	inWT := func(b string) bool {
		return slices.ContainsFunc(wts, func(w Worktree) bool { return w.Branch == b })
	}
	fmt.Println()
	tw = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "BRANCH\tWHERE\tSTATE")
	for _, b := range lbs {
		if inWT(b) {
			continue
		}
		st := branchState(main, b, *days, &problems)
		problems = append(problems, problem{"branch without worktree", b, "resume it in a worktree (devflow start -resume) or clean it up (devflow cleanup)"})
		fmt.Fprintf(tw, "%s\tlocal\t%s\n", b, strings.Join(st, " "))
	}
	for _, b := range rbs {
		if slices.Contains(lbs, b) {
			continue
		}
		n, _, ok := parseTaskBranch(b)
		st := "other machine or handed off"
		if !ok {
			st = "NOT A TASK BRANCH NAME"
			problems = append(problems, problem{"stray remote branch", "origin/" + b, "rename to task/NNN-slug or delete after checking with its owner"})
		} else if i := issue(n); i != nil {
			st = "issue:" + strings.ToLower(i.State) + "/" + orDash(i.labelWith("status")) + " " + orDash(i.labelWith("machine"))
			problems = append(problems, issueProblems(main, i, b, false)...)
		}
		fmt.Fprintf(tw, "origin/%s\tremote only\t%s\n", b, st)
	}
	tw.Flush()

	problems = append(problems, directPushes(main)...)
	if haveGH {
		problems = append(problems, trackerProblems(main, rbs)...)
	} else {
		problems = append(problems, problem{"gh missing", "issues and PRs were not checked", "install the GitHub CLI and run gh auth login"})
	}

	fmt.Println()
	if len(problems) == 0 {
		fmt.Println("No problems found.")
		return nil
	}
	fmt.Printf("%d problem(s):\n", len(problems))
	for _, p := range problems {
		fmt.Printf("- [%s] %s\n    fix: %s\n", p.kind, p.detail, p.fix)
	}
	return nil
}

// branchState describes a local branch against origin and flags stale work.
func branchState(main, b string, days int, problems *[]problem) []string {
	var st []string
	if !refExists(main, "refs/remotes/origin/"+b) {
		st = append(st, "not-pushed")
		*problems = append(*problems, problem{"not pushed", b, "git push -u origin " + b + " (unpushed work is invisible to the other machine)"})
	} else if out, err := git(main, "rev-list", "--left-right", "--count", "refs/heads/"+b+"...refs/remotes/origin/"+b); err == nil {
		var ahead, behind int
		fmt.Sscanf(out, "%d %d", &ahead, &behind)
		if ahead > 0 {
			st = append(st, fmt.Sprintf("ahead(%d)", ahead))
			*problems = append(*problems, problem{"unpushed commits", fmt.Sprintf("%s is %d commit(s) ahead of origin", b, ahead), "git push"})
		}
		if behind > 0 {
			st = append(st, fmt.Sprintf("behind(%d)", behind))
		}
	}
	if ts, err := git(main, "log", "-1", "--format=%ct", "refs/heads/"+b); err == nil {
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil {
			age := time.Since(time.Unix(sec, 0))
			if age > time.Duration(days)*24*time.Hour {
				st = append(st, fmt.Sprintf("idle(%dd)", int(age.Hours()/24)))
				*problems = append(*problems, problem{"stale branch", fmt.Sprintf("%s: last commit %d days ago", b, int(age.Hours()/24)), "post progress on the issue, hand it off, or cancel it"})
			}
		}
	}
	return st
}

// issueProblems checks a task's issue against its branch.
func issueProblems(main string, i *Issue, branch string, local bool) []problem {
	var ps []problem
	st := i.labelWith("status")
	prs, _ := prsForBranch(main, branch)
	merged := slices.ContainsFunc(prs, func(p PR) bool { return p.State == "MERGED" })
	switch {
	case merged && local:
		ps = append(ps, problem{"merged, needs cleanup", fmt.Sprintf("#%d %s", i.Number, branch), "go run ./tools/devflow cleanup " + strconv.Itoa(i.Number) + " -apply"})
	case i.State == "CLOSED" && !merged:
		ps = append(ps, problem{"closed issue, live branch", fmt.Sprintf("#%d is closed but %s exists", i.Number, branch), "if the work is cancelled: close its PR, then devflow cleanup"})
	case st == "backlog" || st == "ready":
		ps = append(ps, problem{"work before assignment", fmt.Sprintf("#%d is status:%s but %s exists", i.Number, st, branch), "the coordinator assigns first (devflow assign); ask who started it"})
	}
	if local && i.labelWith("machine") != "" && i.labelWith("machine") != machineID(main) {
		ps = append(ps, problem{"wrong machine", fmt.Sprintf("#%d belongs to machine:%s, but its worktree is here", i.Number, i.labelWith("machine")), "hand off or ask the coordinator; one writer per task"})
	}
	return ps
}

// trackerProblems checks open issues and PRs for missing owners.
func trackerProblems(main string, remoteTask []string) []problem {
	var ps []problem
	open, err := listIssues(main, "--state", "open")
	if err != nil {
		return []problem{{"gh failed", err.Error(), "check gh auth status"}}
	}
	hasBranch := func(n int) bool {
		return slices.ContainsFunc(remoteTask, func(b string) bool { m, _, ok := parseTaskBranch(b); return ok && m == n })
	}
	for _, i := range open {
		st := i.labelWith("status")
		switch {
		case st == "":
			ps = append(ps, problem{"issue without status", fmt.Sprintf("#%d %s", i.Number, i.Title), "add one status:* label (docs/WORKFLOW.md §2)"})
		case (st == "in-progress" || st == "review") && !hasBranch(i.Number):
			ps = append(ps, problem{"in progress without branch", fmt.Sprintf("#%d %s", i.Number, i.Title), "its owner pushes the branch, or the coordinator pauses it"})
		case (st == "assigned" || st == "in-progress") && (i.labelWith("agent") == "" || i.labelWith("machine") == ""):
			ps = append(ps, problem{"no owner", fmt.Sprintf("#%d is %s without agent:/machine: labels", i.Number, st), "devflow assign"})
		}
	}
	prs, err := listOpenPRs(main)
	if err == nil {
		for _, p := range prs {
			n, _, ok := parseTaskBranch(p.HeadRefName)
			if !ok {
				ps = append(ps, problem{"PR without task", fmt.Sprintf("PR #%d from %s", p.Number, p.HeadRefName), "every change comes from a task branch task/NNN-slug"})
				continue
			}
			if !slices.ContainsFunc(open, func(i Issue) bool { return i.Number == n }) {
				ps = append(ps, problem{"PR of a closed task", fmt.Sprintf("PR #%d for #%d", p.Number, n), "close the PR or reopen the task"})
			}
		}
	}
	return ps
}

// directPushes flags recent commits on origin/main that did not come from a
// pull request. Squash merges end their subject with "(#<PR>)"; a commit
// pushed directly with the project owner's approval carries the trailer
// "Direct-Push-Approved: <reason>". This is the detective half of main's
// protection while GitHub's rulesets are unavailable (docs/WORKFLOW.md §8).
func directPushes(main string) []problem {
	out, err := git(main, "log", "refs/remotes/origin/main", "-n", "100", "--format=%H%x1f%s%x1f%(trailers:key=Direct-Push-Approved,valueonly)%x1e")
	if err != nil {
		return nil // no origin/main yet
	}
	var ps []problem
	for _, rec := range strings.Split(out, "\x1e") {
		f := strings.Split(strings.TrimSpace(rec), "\x1f")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		if !fromPR(f[1]) && (len(f) < 3 || strings.TrimSpace(f[2]) == "") {
			ps = append(ps, problem{"direct push to main", fmt.Sprintf("%.10s %s", f[0], f[1]), "the integrator checks it; changes reach main through task PRs only"})
		}
	}
	return ps
}

var prSuffixRE = regexp.MustCompile(`\(#\d+\)$`)

// fromPR reports whether a commit subject is GitHub's squash-merge subject.
func fromPR(subject string) bool { return prSuffixRE.MatchString(strings.TrimSpace(subject)) }

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// runPrune shows (and with -apply performs) git's own pruning of stale
// worktree records and remote-tracking branches.
func runPrune(args []string) error {
	fs := flag.NewFlagSet("prune", flag.ExitOnError)
	apply := fs.Bool("apply", false, "prune for real (default: dry run)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	main, err := mainRoot()
	if err != nil {
		return err
	}
	wt := []string{"worktree", "prune", "--verbose"}
	rp := []string{"remote", "prune", "origin"}
	if !*apply {
		wt = append(wt, "--dry-run")
		rp = append(rp, "--dry-run")
	}
	for _, c := range [][]string{wt, rp} {
		fmt.Println("$ git", strings.Join(c, " "))
		out, err := git(main, c...)
		if err != nil {
			return err
		}
		if out == "" {
			out = "(nothing)"
		}
		fmt.Println(out)
	}
	if !*apply {
		fmt.Println("\n(dry run: run with -apply to prune)")
	}
	return nil
}
