package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// heldRebase makes a repo on feature whose four commits a rebase onto main
// replays one at a time. The third, held, changes a.txt and adds z.held,
// whose filter runs script once git has written a.txt; started is where the
// filter writes its pid. It returns held's ID.
func heldRebase(t *testing.T, script string) (repo, started, held string) {
	t.Helper()
	repo = branchedRepo(t)
	commitFile(t, repo, ".gitattributes", "*.held filter=held\n")
	for name, content := range map[string]string{"a.txt": "held\n", "z.held": "z\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo, "add", "a.txt", "z.held")
	runGit(t, repo, "commit", "-q", "-m", "held")
	held = runGit(t, repo, "rev-parse", "HEAD")
	commitFile(t, repo, "c.txt", "c\n")
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "m.txt", "m\n")
	runGit(t, repo, "checkout", "-q", "feature")
	started = filepath.Join(t.TempDir(), "started")
	runGit(t, repo, "config", "filter.held.smudge", "echo $$ >'"+started+"'; "+script+"; cat")
	return repo, started, held
}

// rebaseTodo is the steps a rebase in repo has still to do.
func rebaseTodo(t *testing.T, repo string) string {
	t.Helper()
	return readFile(t, filepath.Join(repo, ".git", "rebase-merge", "git-rebase-todo"))
}

// putBack fails the test unless the rebase in repo has held, once, as its
// next step, named in REBASE_HEAD, as git leaves a step it couldn't start on.
func putBack(t *testing.T, repo, held string) {
	t.Helper()
	todo := rebaseTodo(t, repo)
	steps := strings.Split(strings.TrimRight(todo, "\n"), "\n")
	if len(steps) != 2 || !strings.HasPrefix(steps[0], "pick "+held+" ") || strings.Contains(steps[1], held) {
		t.Fatalf("todo list:\n%s", todo)
	}
	if got := runGit(t, repo, "rev-parse", "REBASE_HEAD"); got != held {
		t.Fatalf("REBASE_HEAD is %s, not held's %s", got, held)
	}
	// Put back again, it's still there once.
	if err := rescheduleStoppedStep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := rebaseTodo(t, repo); got != todo {
		t.Fatalf("todo list put back twice:\n%s", got)
	}
}

// keptEveryCommit fails the test unless feature has been rebased onto main
// with all four of its commits, held's files too.
func keptEveryCommit(t *testing.T, repo string) {
	t.Helper()
	if got := runGit(t, repo, "log", "--format=%s", "main..feature"); got != "add c.txt\nheld\nadd .gitattributes\nadd b.txt" {
		t.Fatalf("feature's commits:\n%s", got)
	}
	if got := runGit(t, repo, "rev-parse", "feature~4"); got != runGit(t, repo, "rev-parse", "main") {
		t.Fatalf("feature~4 is %s, not main", got)
	}
	for name, want := range map[string]string{"a.txt": "held", "z.held": "z"} {
		if got := runGit(t, repo, "show", "feature:"+name); got != want {
			t.Fatalf("%s is %q", name, got)
		}
	}
}

// stoppedAtHeld fails the test unless repo's rebase waits at held, step 3 of
// 4, to begin it again, with a.txt as git wrote it before it was stopped.
// Continue waits until that's discarded, then replays held.
func stoppedAtHeld(t *testing.T, repo string) {
	t.Helper()
	op := readGitStatus(t).Operation
	if want := (gitOperation{Kind: "rebase", Branch: "feature", Step: 3, Total: 4, Paused: true, CommitFirst: true, Replays: true}); op == nil || *op != want {
		t.Fatalf("operation = %+v, want %+v", op, want)
	}
	if got := readFile(t, filepath.Join(repo, "a.txt")); got != "held\n" {
		t.Fatalf("a.txt is %q, so held was never begun", got)
	}
	runGit(t, repo, "config", "filter.held.smudge", "cat")
}

// A rebase stopped part-way through a commit, by devpad or in a terminal,
// replays that commit once continued, where git would go on without it.
func TestRebaseStoppedPartWayKeepsItsCommit(t *testing.T) {
	t.Run("as its time runs out", func(t *testing.T) {
		shortenTimeout(t, &gitLongTimeout, 2*time.Second)
		repo, started, held := heldRebase(t, "sleep 60")
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		filterPID(t, started)
		if res.Outcome != outcomeStopped || res.Reason != reasonTimedOut || !res.ReloadFiles {
			t.Fatalf("rebase: %+v", res)
		}
		stoppedAtHeld(t, repo)
		putBack(t, repo, held)
		// Git's own Continue replays it too, as from a terminal.
		runGit(t, repo, "checkout", "--", "a.txt")
		runGit(t, repo, "rebase", "--continue")
		keptEveryCommit(t, repo)
	})

	t.Run("as the workspace stops", func(t *testing.T) {
		grace := gitStopGrace
		gitStopGrace = time.Second
		t.Cleanup(func() { gitStopGrace = grace })
		repo, started, held := heldRebase(t, "sleep 60")
		a := serveAgent(t)
		gitFinishGrace = 200 * time.Millisecond

		status := a.post("/api/git/action", `{"action":"rebase","branch":"main"}`)
		filterPID(t, started)
		a.stop()
		a.waitStopped(t)
		if got := <-status; got == 0 {
			t.Fatal("the request got no answer")
		}
		stoppedAtHeld(t, repo)
		putBack(t, repo, held)
		runGit(t, repo, "checkout", "--", "a.txt")
		runGit(t, repo, "rebase", "--continue")
		keptEveryCommit(t, repo)
	})

	t.Run("in a terminal", func(t *testing.T) {
		repo, started, held := heldRebase(t, "sleep 60")
		interruptRebase(t, repo, started)
		stoppedAtHeld(t, repo)
		if strings.Contains(rebaseTodo(t, repo), held) {
			t.Fatal("git put held back itself")
		}

		// It says to discard what git wrote, not to commit it.
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonDirtyWorktree ||
			res.Operation == nil || !res.Operation.Replays || res.Error != replayDirtyText {
			t.Fatalf("rebase-continue with a.txt changed: %+v, operation %+v", res, res.Operation)
		}
		if res := doGitAction(t, `{"action":"discard","files":["a.txt"]}`); res.Outcome != outcomeDone {
			t.Fatalf("discard: %+v", res)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone || res.Operation != nil {
			t.Fatalf("rebase-continue: %+v, operation %+v", res, res.Operation)
		}
		keptEveryCommit(t, repo)
	})
}

// interruptRebase runs git rebase main in repo, as in a terminal, and stops
// it as ctrl-C does once a filter or hook has written its pid to started.
func interruptRebase(t *testing.T, repo, started string) {
	t.Helper()
	cmd := exec.Command("git", "rebase", "main")
	cmd.Dir = repo
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	filterPID(t, started)
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("the rebase finished")
	}
}

// ontoHeld makes a repo on feature, two commits on from main's first, whose
// rebase onto main checks out main's a.txt, then its z.held, whose filter
// runs script; started is where the filter writes its pid. It returns
// feature's tip.
func ontoHeld(t *testing.T, script string) (repo, started, tip string) {
	t.Helper()
	repo = branchedRepo(t)
	tip = commitFile(t, repo, "c.txt", "c\n")
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "a.txt", "main\n")
	commitFile(t, repo, ".gitattributes", "*.held filter=held\n")
	commitFile(t, repo, "z.held", "z\n")
	runGit(t, repo, "checkout", "-q", "feature")
	started = filepath.Join(t.TempDir(), "started")
	runGit(t, repo, "config", "filter.held.smudge", "echo $$ >'"+started+"'; "+script+"; cat")
	return repo, started, tip
}

// A rebase stopped as it checks out what it rebases onto has begun no step,
// and HEAD is still on the branch: Continue or a skip would replay the
// branch's commits onto the branch itself, dropping them as applied already,
// and a commit would put the checkout's changes on it. Only Abort is open,
// and puts the branch back.
func TestRebaseStoppedAsItBeganOnlyAborts(t *testing.T) {
	onlyAborts := func(t *testing.T, repo, tip string) {
		t.Helper()
		st := readGitStatus(t)
		if want := (gitOperation{Kind: "rebase", Branch: "feature", Paused: true, NotBegun: true}); st.Operation == nil || *st.Operation != want {
			t.Fatalf("operation = %+v, want %+v", st.Operation, want)
		}
		if st.Branch != "feature" || readFile(t, filepath.Join(repo, "a.txt")) != "main\n" {
			t.Fatalf("on %q with a.txt %q, so the checkout of main never began", st.Branch, readFile(t, filepath.Join(repo, "a.txt")))
		}
		runGit(t, repo, "config", "filter.held.smudge", "cat")
		for action, body := range map[string]string{
			"rebase-continue": `{"action":"rebase-continue"}`,
			"rebase-skip":     `{"action":"rebase-skip"}`,
			"commit":          `{"action":"commit","message":"m"}`,
		} {
			if st.Blocked[action] != reasonRebaseNotBegun {
				t.Errorf("status blocks %s for %q", action, st.Blocked[action])
			}
			if res := doGitAction(t, body); res.Outcome != outcomeRefused || res.Reason != reasonRebaseNotBegun || res.Error != rebaseNotBegunText {
				t.Errorf("%s: %+v", action, res)
			}
		}
		if res := doGitAction(t, `{"action":"rebase-abort"}`); res.Outcome != outcomeDone || res.Operation != nil {
			t.Fatalf("rebase-abort: %+v, operation %+v", res, res.Operation)
		}
		if got := runGit(t, repo, "rev-parse", "feature"); got != tip {
			t.Fatalf("feature is at %s, not %s", got, tip)
		}
		if got := runGit(t, repo, "status", "--porcelain", "--untracked-files=no"); got != "" {
			t.Fatalf("aborted, tracked files still changed:\n%s", got)
		}
	}

	t.Run("as its time runs out", func(t *testing.T) {
		shortenTimeout(t, &gitLongTimeout, 2*time.Second)
		repo, started, tip := ontoHeld(t, "sleep 60")
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		filterPID(t, started)
		if res.Outcome != outcomeStopped || res.Reason != reasonTimedOut || !res.ReloadFiles || res.Operation == nil || !res.Operation.NotBegun {
			t.Fatalf("rebase: %+v, operation %+v", res, res.Operation)
		}
		onlyAborts(t, repo, tip)
	})

	t.Run("in a terminal", func(t *testing.T) {
		repo, started, tip := ontoHeld(t, "sleep 60")
		interruptRebase(t, repo, started)
		onlyAborts(t, repo, tip)
	})

	// Git moves HEAD once the checkout is written, before its post-checkout
	// hook: Continue begins the first step from there.
	t.Run("once HEAD is at what it rebases onto", func(t *testing.T) {
		repo, _, tip := ontoHeld(t, "true")
		runGit(t, repo, "config", "filter.held.smudge", "cat")
		started := filepath.Join(t.TempDir(), "started")
		hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
		if err := os.WriteFile(hook, []byte("#!/bin/sh\necho $$ >'"+started+"'\nsleep 60\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		interruptRebase(t, repo, started)
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
		st := readGitStatus(t)
		if want := (gitOperation{Kind: "rebase", Branch: "feature", Paused: true, CommitFirst: true}); st.Operation == nil || *st.Operation != want {
			t.Fatalf("operation = %+v, want %+v", st.Operation, want)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone || res.Operation != nil {
			t.Fatalf("rebase-continue: %+v, operation %+v", res, res.Operation)
		}
		if got := runGit(t, repo, "rev-parse", "feature~2"); got != runGit(t, repo, "rev-parse", "main") {
			t.Fatalf("feature~2 is %s, not main", got)
		}
		if got := runGit(t, repo, "rev-parse", "feature^{tree}"); got == runGit(t, repo, "rev-parse", tip+"^{tree}") {
			t.Fatal("feature wasn't rebased")
		}
	})
}

// What a rebase stopped at by itself is no step stopped part-way, and is left
// as it is: so is a step git put back, even once the todo list has been
// edited since. Status says Continue begins a step again only where it does,
// so that changes made at a break, say, aren't taken for what git wrote.
func TestRescheduleLeavesWhatGitStoppedAt(t *testing.T) {
	leftAlone := func(t *testing.T, repo string) *gitOperation {
		t.Helper()
		todo := rebaseTodo(t, repo)
		if err := rescheduleStoppedStep(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := rebaseTodo(t, repo); got != todo {
			t.Fatalf("todo list was\n%s\nand is\n%s", todo, got)
		}
		op := readGitStatus(t).Operation
		if op == nil {
			t.Fatal("the rebase is gone")
		}
		return op
	}
	notReplayed := func(t *testing.T, op *gitOperation) {
		t.Helper()
		if op.Replays {
			t.Fatalf("operation = %+v, so Continue would begin its step again", op)
		}
	}

	for _, tt := range []struct{ name, editor string }{
		{"a break", "sed -i '1a break'"},
		{"an exec that failed", "sed -i '1a exec false'"},
		{"an edit", "sed -i '1s/^pick/edit/'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := linearRepo(t)
			interactiveRebase(t, tt.editor, "HEAD~2")
			notReplayed(t, leftAlone(t, repo))
		})
	}

	t.Run("a conflict", func(t *testing.T) {
		repo := conflictingRepo(t)
		if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped {
			t.Fatalf("rebase: %+v", res)
		}
		notReplayed(t, leftAlone(t, repo))
	})

	// Git puts it back itself, and names it in REBASE_HEAD.
	untrackedInTheWay := func(t *testing.T) string {
		t.Helper()
		repo := branchedRepo(t)
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "rm", "-q", "c.txt")
		runGit(t, repo, "commit", "-q", "-m", "drop c.txt")
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "m.txt", "m\n")
		runGit(t, repo, "checkout", "-q", "feature")
		if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped || res.Operation == nil || !res.Operation.Paused {
			t.Fatalf("rebase: %+v", res)
		}
		return repo
	}
	t.Run("a commit an untracked file is in the way of", func(t *testing.T) {
		// Git 2.47 leaves no message for a step it puts back, so Continue
		// waits until changes are committed or discarded, and begins it
		// again; 2.39 leaves one, and Continue commits what's staged with it.
		if op := leftAlone(t, untrackedInTheWay(t)); op.Replays != op.CommitFirst {
			t.Fatalf("operation = %+v", op)
		}
	})
	t.Run("a commit put back, then dropped from the todo list", func(t *testing.T) {
		repo := untrackedInTheWay(t)
		path := filepath.Join(repo, ".git", "rebase-merge", "git-rebase-todo")
		_, rest, _ := strings.Cut(readFile(t, path), "\n")
		if err := os.WriteFile(path, []byte(rest), 0o644); err != nil {
			t.Fatal(err)
		}
		notReplayed(t, leftAlone(t, repo))
	})
}

// The commit a step replays, for REBASE_HEAD, is only ever an ID.
func TestStepCommit(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef01234567"
	for line, want := range map[string]string{
		"pick " + id + " subject":           id,
		"p " + id:                           id,
		"edit 0123456 subject":              "0123456",
		"fixup " + id + " subject":          id,
		"fixup -C " + id + " subject":       id,
		"merge -C " + id + " topic # Merge": id,
		"merge topic # Merge":               "",
		"reset onto":                        "",
		"label onto":                        "",
		"update-ref refs/heads/topic":       "",
		"pick HEAD~1":                       "",
		"pick --stdin":                      "",
		"pick":                              "",
	} {
		if got := stepCommit(strings.Fields(line)); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}
