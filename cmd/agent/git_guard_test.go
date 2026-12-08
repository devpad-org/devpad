package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

var testJobs atomic.Int64

// newJobID names a job, as its caller does.
func newJobID() string {
	return fmt.Sprintf("test-job-%d", testJobs.Add(1))
}

// decodeJob reads the job a request answered with.
func decodeJob(t *testing.T, rec *httptest.ResponseRecorder) gitJobView {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var job gitJobView
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	return job
}

// startGitAction starts body's action as the job id, and returns the job as
// the start answers with it, which waits up to wait for it to end.
func startGitAction(t *testing.T, id, body string, wait time.Duration) gitJobView {
	t.Helper()
	rec := httptest.NewRecorder()
	target := fmt.Sprintf("/api/git/jobs?wait_ms=%d", wait.Milliseconds())
	handleStartGitJob(rec, httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"id":"`+id+`",`+strings.TrimPrefix(body, "{"))))
	return decodeJob(t, rec)
}

// readGitJob reads the job id, first waiting up to wait for it to end.
func readGitJob(t *testing.T, id string, wait time.Duration) gitJobView {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/git/jobs/%s?wait_ms=%d", id, wait.Milliseconds()), nil)
	req.SetPathValue("id", id)
	handleGitJob(rec, req)
	return decodeJob(t, rec)
}

// stopGitJob asks the job id to stop.
func stopGitJob(t *testing.T, id string) gitJobView {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/git/jobs/"+id+"/stop", nil)
	req.SetPathValue("id", id)
	handleStopGitJob(rec, req)
	return decodeJob(t, rec)
}

// jobResult is what a job that is done came to.
func jobResult(t *testing.T, job gitJobView) gitActionResult {
	t.Helper()
	if job.State != gitJobDone || job.Result == nil || job.FinishedAt == nil {
		t.Fatalf("job isn't done: %+v", job)
	}
	return *job.Result
}

// doGitAction runs body's action as a job, to its end.
func doGitAction(t *testing.T, body string) gitActionResult {
	t.Helper()
	return jobResult(t, startGitAction(t, newJobID(), body, time.Minute))
}

// branchedRepo makes a repo on feature, which adds b.txt to main's a.txt,
// with git's identity set for the agent's own commits.
func branchedRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	commitFile(t, repo, "a.txt", "a\n")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "b.txt", "b\n")
	withWorkspaceRoot(t, repo)
	return repo
}

func TestBlockedActions(t *testing.T) {
	no, op, conflicts, skip := reasonNoOperation, reasonOperationInProgress, reasonConflictsUnresolved, reasonNothingToSkip
	rebase := &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2}
	atEdit := &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2, Paused: true}
	atBreak := &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2, Paused: true, CommitFirst: true}
	apply := &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2, apply: true}
	applyMoved := &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2, Paused: true, apply: true}
	notBegun := &gitOperation{Kind: "rebase", Branch: "feature", Paused: true, NotBegun: true}
	merge := &gitOperation{Kind: "merge"}
	tests := []struct {
		name string
		st   gitRepoState
		want map[string]string
	}{
		{"nothing in progress", gitRepoState{}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no, "merge-abort": no,
		}},
		{"changes staged", gitRepoState{Staged: true}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no, "merge-abort": no,
			"rebase": reasonDirtyWorktree,
		}},
		{"changes not staged", gitRepoState{Unstaged: true}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no, "merge-abort": no,
			"rebase": reasonDirtyWorktree,
		}},
		{"rebase stopped at an edit", gitRepoState{Operation: atEdit}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase with every conflict resolved to nothing", gitRepoState{Operation: rebase}, map[string]string{
			"merge-abort": no, "commit": op,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped on a conflict", gitRepoState{Operation: rebase, Conflicted: []string{"a.txt"}}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": conflicts,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase with changes staged", gitRepoState{Operation: rebase, Staged: true}, map[string]string{
			"merge-abort": no, "commit": op,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase with changes not staged", gitRepoState{Operation: rebase, Unstaged: true}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": reasonUnstagedChanges,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped at a break", gitRepoState{Operation: atBreak}, map[string]string{
			"merge-abort": no, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped at a break with changes staged", gitRepoState{Operation: atBreak, Staged: true}, map[string]string{
			"merge-abort": no, "rebase-continue": reasonDirtyWorktree, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped at a break with changes not staged", gitRepoState{Operation: atBreak, Unstaged: true}, map[string]string{
			"merge-abort": no, "rebase-continue": reasonDirtyWorktree, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped at a break with a conflict", gitRepoState{Operation: atBreak, Conflicted: []string{"a.txt"}}, map[string]string{
			"merge-abort": no, "commit": conflicts, "rebase-continue": conflicts, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped on a conflict with changes not staged", gitRepoState{Operation: rebase, Conflicted: []string{"a.txt"}, Unstaged: true}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": conflicts,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"apply rebase with nothing staged", gitRepoState{Operation: apply}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": reasonNothingToCommit,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"apply rebase with changes staged", gitRepoState{Operation: apply, Staged: true}, map[string]string{
			"merge-abort": no, "commit": op,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"apply rebase with changes not staged", gitRepoState{Operation: apply, Unstaged: true}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": reasonUnstagedChanges,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"apply rebase stopped on a conflict", gitRepoState{Operation: apply, Conflicted: []string{"a.txt"}}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-continue": conflicts,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"apply rebase committed by hand", gitRepoState{Operation: applyMoved}, map[string]string{
			"merge-abort": no, "commit": op, "rebase-skip": skip,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped as it began", gitRepoState{Operation: notBegun}, map[string]string{
			"merge-abort": no, "commit": reasonRebaseNotBegun, "rebase-continue": reasonRebaseNotBegun, "rebase-skip": reasonRebaseNotBegun,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"rebase stopped as it began, with what it checked out staged", gitRepoState{Operation: notBegun, Staged: true, Unstaged: true}, map[string]string{
			"merge-abort": no, "commit": reasonRebaseNotBegun, "rebase-continue": reasonRebaseNotBegun, "rebase-skip": reasonRebaseNotBegun,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"merge with changes not staged", gitRepoState{Operation: merge, Unstaged: true}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"merge with every conflict staged", gitRepoState{Operation: merge}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
		{"merge stopped on a conflict", gitRepoState{Operation: merge, Conflicted: []string{"a.txt"}}, map[string]string{
			"rebase-continue": no, "rebase-skip": no, "rebase-abort": no, "commit": conflicts,
			"checkout": op, "checkout-new": op, "merge": op, "rebase": op, "pull": op, "push": op,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := blockedActions(tt.st); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("blockedActions = %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestGitSubcommand(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"git", "rebase", "-i", "main"}, "rebase"},
		{[]string{"/usr/bin/git", "-C", "/workspace", "-c", "core.editor=vi", "merge", "main"}, "merge"},
		{[]string{"git", "--git-dir", "/w/.git", "--no-pager", "pull"}, "pull"},
		{[]string{"git", "--no-pager", "log"}, "log"},
		{[]string{"git"}, ""},
		{[]string{"gitk", "rebase"}, ""},
		{[]string{"bash", "-c", "git rebase main"}, ""},
	}
	for _, tt := range tests {
		if got := gitSubcommand(tt.args); got != tt.want {
			t.Errorf("gitSubcommand(%q) = %q, want %q", tt.args, got, tt.want)
		}
	}
}

func TestGitActionOutcomes(t *testing.T) {
	t.Run("a merge with nothing to bring is unchanged", func(t *testing.T) {
		branchedRepo(t)
		res := doGitAction(t, `{"action":"merge","branch":"main"}`)
		if res.Outcome != outcomeUnchanged || !res.Success || res.ReloadFiles || res.HeadBefore != res.HeadAfter {
			t.Fatalf("merge: %+v", res)
		}
	})

	t.Run("a fast-forward merge is done and reloads files", func(t *testing.T) {
		repo := branchedRepo(t)
		feature := runGit(t, repo, "rev-parse", "feature")
		runGit(t, repo, "checkout", "-q", "main")
		res := doGitAction(t, `{"action":"merge","branch":"feature"}`)
		if res.Outcome != outcomeDone || !res.ReloadFiles || res.HeadAfter != feature {
			t.Fatalf("merge: %+v", res)
		}
	})

	t.Run("a conflicting merge stops", func(t *testing.T) {
		conflictingRepo(t)
		res := doGitAction(t, `{"action":"merge","branch":"main"}`)
		if res.Outcome != outcomeStopped || res.Success || !res.ReloadFiles || res.Operation == nil || res.Operation.Kind != "merge" {
			t.Fatalf("merge: %+v", res)
		}
	})

	// Files reload, as git that fails can have written some first.
	t.Run("a merge of no such branch fails", func(t *testing.T) {
		branchedRepo(t)
		res := doGitAction(t, `{"action":"merge","branch":"nope"}`)
		if res.Outcome != outcomeFailed || res.Success || !res.ReloadFiles || res.Operation != nil || res.HeadBefore != res.HeadAfter {
			t.Fatalf("merge: %+v", res)
		}
	})

	t.Run("a rebase with nothing to do is unchanged", func(t *testing.T) {
		branchedRepo(t)
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		if res.Outcome != outcomeUnchanged || res.ReloadFiles {
			t.Fatalf("rebase: %+v", res)
		}
	})

	// The IDE once read "up to date" in the output as a rebase with
	// nothing to do, and so missed reloading the files it rewrote.
	t.Run("a rebase that moves the branch is done whatever its hooks print", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "checkout", "-q", "feature")
		for _, hook := range []string{"post-checkout", "post-rewrite"} {
			path := filepath.Join(repo, ".git", "hooks", hook)
			if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'up to date, audited 412 packages'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		if !strings.Contains(res.Output, "up to date") {
			t.Fatalf("the hooks didn't run: %+v", res)
		}
		if res.Outcome != outcomeDone || !res.ReloadFiles || res.HeadBefore == res.HeadAfter {
			t.Fatalf("rebase: %+v", res)
		}
	})

	t.Run("a rebase over uncommitted changes is refused", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "checkout", "-q", "feature")
		before := runGit(t, repo, "rev-parse", "HEAD")
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if st := readGitStatus(t); st.Blocked["rebase"] != reasonDirtyWorktree {
			t.Fatalf("status doesn't say rebase is blocked: %v", st.Blocked)
		}
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		if res.Outcome != outcomeRefused || res.Reason != reasonDirtyWorktree || res.Error == "" {
			t.Fatalf("rebase: %+v", res)
		}
		if got := runGit(t, repo, "rev-parse", "HEAD"); got != before {
			t.Fatalf("HEAD moved to %s", got)
		}
	})

	t.Run("a checkout of the branch already out is unchanged", func(t *testing.T) {
		branchedRepo(t)
		if res := doGitAction(t, `{"action":"checkout","branch":"feature"}`); res.Outcome != outcomeUnchanged || res.ReloadFiles {
			t.Fatalf("checkout: %+v", res)
		}
	})

	t.Run("a checkout of another branch at the same commit leaves files", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "branch", "twin")
		if res := doGitAction(t, `{"action":"checkout","branch":"twin"}`); res.Outcome != outcomeDone || res.ReloadFiles {
			t.Fatalf("checkout: %+v", res)
		}
	})

	t.Run("a checkout of a branch with other files reloads them", func(t *testing.T) {
		branchedRepo(t)
		if res := doGitAction(t, `{"action":"checkout","branch":"main"}`); res.Outcome != outcomeDone || !res.ReloadFiles {
			t.Fatalf("checkout: %+v", res)
		}
	})

	t.Run("a new branch leaves files", func(t *testing.T) {
		branchedRepo(t)
		if res := doGitAction(t, `{"action":"checkout-new","branch":"next"}`); res.Outcome != outcomeDone || res.ReloadFiles {
			t.Fatalf("checkout-new: %+v", res)
		}
	})

	t.Run("a commit names its commit and leaves files", func(t *testing.T) {
		repo := branchedRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if res := doGitAction(t, `{"action":"stage","files":["a.txt"]}`); res.Outcome != outcomeDone || res.ReloadFiles {
			t.Fatalf("stage: %+v", res)
		}
		res := doGitAction(t, `{"action":"commit","message":"change a"}`)
		if res.Outcome != outcomeDone || res.ReloadFiles || res.Commit == "" || res.Commit != res.HeadAfter || res.HeadBefore == res.HeadAfter {
			t.Fatalf("commit: %+v", res)
		}
		if got := runGit(t, repo, "rev-parse", "HEAD"); got != res.Commit {
			t.Fatalf("HEAD = %s, commit = %s", got, res.Commit)
		}
	})

	t.Run("a discard reloads files", func(t *testing.T) {
		repo := branchedRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if res := doGitAction(t, `{"action":"discard","files":["a.txt"]}`); res.Outcome != outcomeDone || !res.ReloadFiles {
			t.Fatalf("discard: %+v", res)
		}
	})

	t.Run("an action that only moves config is done", func(t *testing.T) {
		branchedRepo(t)
		res := doGitAction(t, `{"action":"remote-add","remote":"other","url":"https://example.com/repo.git"}`)
		if res.Outcome != outcomeDone || !res.Success || res.HeadBefore != "" {
			t.Fatalf("remote-add: %+v", res)
		}
	})
}

func TestGitActionsRefusedWhileBusy(t *testing.T) {
	repo := branchedRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	unlock, held := lockGitWrites(context.Background(), "rebase", "")
	if held != nil {
		t.Fatalf("lock held by %+v", held)
	}
	// A failure below must not leave every later test refused as busy.
	t.Cleanup(unlock)
	res := doGitAction(t, `{"action":"stage","files":["a.txt"]}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonBusy || !strings.Contains(res.Error, "rebase") {
		t.Fatalf("stage while busy: %+v", res)
	}
	st := readGitStatus(t)
	if st.Busy == nil || st.Busy.Action != "rebase" || st.Busy.Since == nil || st.Busy.Terminal {
		t.Fatalf("status while busy: %+v", st.Busy)
	}
	// Status says which actions busy refuses, so the IDE greys out just
	// those.
	for a := range gitWriteActions {
		if st.Blocked[a] != reasonBusy {
			t.Errorf("status while busy blocks %s for %q", a, st.Blocked[a])
		}
	}
	for _, a := range []string{"fetch", "push", "remote-add", "delete-branch"} {
		if reason, ok := st.Blocked[a]; ok {
			t.Errorf("status while busy blocks %s for %q", a, reason)
		}
	}
	// What moves only refs or config doesn't wait on the work tree.
	if res := doGitAction(t, `{"action":"remote-add","remote":"other","url":"https://example.com/repo.git"}`); res.Outcome != outcomeDone {
		t.Fatalf("remote-add while busy: %+v", res)
	}
	unlock()

	if st := readGitStatus(t); st.Busy != nil || st.Blocked["stage"] != "" {
		t.Fatalf("status once free: %+v %v", st.Busy, st.Blocked)
	}
	if res := doGitAction(t, `{"action":"stage","files":["a.txt"]}`); res.Outcome != outcomeDone {
		t.Fatalf("stage once free: %+v", res)
	}
}

// waitGitJob waits for the job id to end, and returns what it came to.
func waitGitJob(t *testing.T, id string) gitActionResult {
	t.Helper()
	return jobResult(t, readGitJob(t, id, time.Minute))
}

// Staging one file and then another before the first has finished queues
// the second, rather than refusing it; nothing else queues.
func TestQuickGitActionsWaitForEachOther(t *testing.T) {
	repo := branchedRepo(t)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wait := gitLockWait
	t.Cleanup(func() { gitLockWait = wait })

	t.Run("a stage waits for a stage", func(t *testing.T) {
		gitLockWait = 10 * time.Second
		unlock, _ := lockGitWrites(context.Background(), "stage", "")
		t.Cleanup(unlock)
		id := newJobID()
		if job := startGitAction(t, id, `{"action":"stage","files":["b.txt"]}`, 100*time.Millisecond); job.State != gitJobRunning {
			t.Fatalf("didn't wait: %+v", job.Result)
		}
		unlock()
		if res := waitGitJob(t, id); res.Outcome != outcomeDone {
			t.Fatalf("stage after the wait: %+v", res)
		}
	})

	t.Run("only for so long", func(t *testing.T) {
		gitLockWait = 50 * time.Millisecond
		unlock, _ := lockGitWrites(context.Background(), "commit", "")
		t.Cleanup(unlock)
		if res := doGitAction(t, `{"action":"unstage","files":["b.txt"]}`); res.Outcome != outcomeRefused || res.Reason != reasonBusy {
			t.Fatalf("unstage behind a commit that doesn't end: %+v", res)
		}
	})

	for _, tc := range []struct{ holder, body string }{
		{"checkout", `{"action":"stage","files":["a.txt"]}`},
		{"stage", `{"action":"rebase-abort"}`},
		{"stage", `{"action":"checkout","branch":"main"}`},
	} {
		t.Run(tc.body+" never waits for "+tc.holder, func(t *testing.T) {
			gitLockWait = 10 * time.Second
			unlock, _ := lockGitWrites(context.Background(), tc.holder, "")
			t.Cleanup(unlock)
			start := time.Now()
			res := doGitAction(t, tc.body)
			if res.Outcome != outcomeRefused || res.Reason != reasonBusy || time.Since(start) > 5*time.Second {
				t.Fatalf("after %v: %+v", time.Since(start), res)
			}
		})
	}
}

// A quick action holding the repo blocks, in status, only what would be
// refused behind it: another quick action waits its turn instead. Git in a
// terminal blocks every action that writes the repo.
func TestStatusBlockedWhileBusy(t *testing.T) {
	for _, tc := range []struct {
		name string
		busy *gitBusy
		want map[string]bool
	}{
		{"a stage", &gitBusy{Action: "stage"}, map[string]bool{"checkout": true, "merge": true, "rebase-abort": true, "stage": false, "commit": false, "fetch": false}},
		{"a checkout", &gitBusy{Action: "checkout"}, map[string]bool{"stage": true, "commit": true, "checkout": true, "push": false}},
		{"a terminal", &gitBusy{Action: "rebase", Terminal: true}, map[string]bool{"stage": true, "commit": true, "pull": true, "fetch": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocked := statusBlocked(gitRepoState{}, tc.busy)
			for a, want := range tc.want {
				if got := blocked[a] == reasonBusy; got != want {
					t.Errorf("%s blocked as busy: %v, want %v", a, got, want)
				}
			}
		})
	}
	if blocked := statusBlocked(gitRepoState{Conflicted: []string{"a.txt"}}, nil); blocked["commit"] != reasonConflictsUnresolved {
		t.Errorf("free: %v", blocked)
	}
}

// Unstage all once ran git reset with no paths, which ended a merge in
// progress and turned each conflict into an ordinary change, markers and
// all, for the next commit.
func TestUnstageAllKeepsAMergeInProgress(t *testing.T) {
	repo := conflictingRepo(t)
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "c.txt", "c\n")
	runGit(t, repo, "checkout", "-q", "feature")
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}

	if res := doGitAction(t, `{"action":"unstage"}`); res.Outcome != outcomeDone {
		t.Fatalf("unstage all: %+v", res)
	}
	runGit(t, repo, "rev-parse", "--verify", "MERGE_HEAD")
	if got := runGit(t, repo, "status", "--porcelain"); got != "UU a.txt\n?? c.txt" {
		t.Fatalf("after unstage all:\n%s", got)
	}

	res := doGitAction(t, `{"action":"unstage","files":["a.txt"]}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonConflictsUnresolved || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("unstage a conflicted file: %+v", res)
	}
	if got := runGit(t, repo, "status", "--porcelain", "--", "a.txt"); got != "UU a.txt" {
		t.Fatalf("a.txt after the refusal: %s", got)
	}
}

// With a conflict to leave out, Stage all stages every other kind of change,
// and nothing git ignores.
func TestStageAllAroundAConflictStagesTheRest(t *testing.T) {
	repo := conflictingRepo(t)
	commitFile(t, repo, "gone.txt", "gone\n")
	commitFile(t, repo, "a*.txt", "glob\n")
	commitFile(t, repo, ".gitignore", "ignored.txt\n")
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}
	// Nothing but the conflict is there to stage yet.
	if res := doGitAction(t, `{"action":"stage"}`); res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all with only a conflict: %+v", res)
	}

	if err := os.Remove(filepath.Join(repo, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// "a*.txt" as a pattern would match the conflicted a.txt.
	for _, name := range []string{"a*.txt", "b.txt", "dir/new file.txt", "ignored.txt"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := doGitAction(t, `{"action":"stage"}`)
	if res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	got := map[string]string{}
	for _, f := range readGitStatus(t).Files {
		got[f.Path] = f.StatusCode
	}
	want := map[string]string{"a.txt": "UU", "a*.txt": "M ", "b.txt": "M ", "gone.txt": "D ", "dir/new file.txt": "A "}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after stage all: %v\nwant %v", got, want)
	}
}

// Files swapped for directories or symlinks and back, nested repos and a
// moved gitlink all stage as git add -A stages them.
func TestStageAllAroundAConflictStagesAsAddAllDoes(t *testing.T) {
	repo := conflictingRepo(t)
	path := func(name string) string { return filepath.Join(repo, name) }
	write := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path(name), []byte("written\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nestedRepo := func(name string) {
		t.Helper()
		must(os.Mkdir(path(name), 0o755))
		runGit(t, path(name), "init", "-q")
		runGit(t, path(name), "commit", "-q", "--allow-empty", "-m", "one")
	}
	for _, name := range []string{"file-to-dir", "file-to-link", "dir-to-file/x", "dir-to-link/x", "mode", "intent-gone", "touched"} {
		write(name)
	}
	must(os.Symlink("b.txt", path("link-to-file")))
	nestedRepo("gitlink")
	nestedRepo("gitlink-gone")
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-q", "-m", "more")
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}

	must(os.Remove(path("file-to-dir")))
	write("file-to-dir/x")
	must(os.Remove(path("file-to-link")))
	must(os.Symlink("b.txt", path("file-to-link")))
	must(os.RemoveAll(path("dir-to-file")))
	write("dir-to-file")
	must(os.Rename(path("dir-to-link"), path("moved")))
	must(os.Symlink("moved", path("dir-to-link")))
	must(os.Remove(path("link-to-file")))
	write("link-to-file")
	must(os.Chmod(path("mode"), 0o755))
	must(os.Chtimes(path("touched"), time.Unix(1, 0), time.Unix(1, 0)))
	write("intent-to-add")
	runGit(t, repo, "add", "-N", "intent-to-add")
	must(os.Remove(path("intent-gone")))
	runGit(t, path("gitlink"), "commit", "-q", "--allow-empty", "-m", "two")
	must(os.RemoveAll(path("gitlink-gone")))
	nestedRepo("nested")
	write("new\nline")

	if res := doGitAction(t, `{"action":"stage"}`); res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	if got := runGit(t, repo, "ls-files", "-u"); strings.Count(got, "\ta.txt") != 3 || strings.Count(got, "\n") != 2 {
		t.Fatalf("a.txt's conflict after stage all:\n%s", got)
	}
	staged := func() string {
		t.Helper()
		var rest []string
		for _, entry := range strings.Split(runGit(t, repo, "ls-files", "-s", "-z"), "\x00") {
			if !strings.HasSuffix(entry, "\ta.txt") {
				rest = append(rest, entry)
			}
		}
		return strings.Join(rest, "\n")
	}
	got := staged()
	runGit(t, repo, "add", "-A")
	if want := staged(); got != want {
		t.Fatalf("stage all staged:\n%s\n\ngit add -A stages:\n%s", got, want)
	}
}

// A conflict in a workspace with an un-ignored vendor directory: naming
// every file to git add takes longer than the action has, and the git that
// is killed leaves the index locked.
func TestStageAllAroundAConflictWithManyUntrackedFiles(t *testing.T) {
	repo := conflictingRepo(t)
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}
	const files = 40000
	if err := os.Mkdir(filepath.Join(repo, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		if err := os.WriteFile(filepath.Join(repo, "vendor", strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if out, err := stageAllBut(ctx, []string{"a.txt"}); err != nil {
		t.Fatalf("stage all: %v\n%s", err, out)
	}
	if got := strings.Count(runGit(t, repo, "ls-files", "vendor"), "\n") + 1; got != files {
		t.Fatalf("%d files staged, want %d", got, files)
	}
}

// git add refuses a path in an ignored directory when it is named, even one
// that is tracked.
func TestStageAllAroundAConflictStagesATrackedFileInAnIgnoredDirectory(t *testing.T) {
	repo := conflictingRepo(t)
	if err := os.Mkdir(filepath.Join(repo, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitFile(t, repo, "build/changed", "one\n")
	commitFile(t, repo, "build/gone", "one\n")
	commitFile(t, repo, ".gitignore", "build/\n")
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}
	for _, name := range []string{"build/changed", "build/untracked"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("two\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(repo, "build/gone")); err != nil {
		t.Fatal(err)
	}

	if res := doGitAction(t, `{"action":"stage"}`); res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "UU a.txt\nM  build/changed\nD  build/gone" {
		t.Fatalf("after stage all:\n%s", got)
	}
}

// A dev server's temporary file, listed and then gone before git stages it,
// stops nothing else from being staged.
func TestStageAllAroundAConflictPassesOverAFileThatVanishes(t *testing.T) {
	repo := conflictingRepo(t)
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}
	temp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b.txt", "new.txt", "tmp/123"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A git that loses the file as it starts to write the index.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nfor arg; do case $arg in add|update-index) rm -rf '" + temp + "' ;; esac; done\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	if res := doGitAction(t, `{"action":"stage"}`); res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("the temporary file is still there: %v", err)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "UU a.txt\nM  b.txt\nA  new.txt" {
		t.Fatalf("after stage all:\n%s", got)
	}
}

// Without -z, git status quotes a path with a space in it, which then
// matched neither what Stage all leaves out nor the file on disk, so Stage all
// staged its conflict markers.
func TestStageAllLeavesAConflictedFileWithASpace(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "my file.txt", "base\n")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "my file.txt", "feature\n")
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "my file.txt", "main\n")
	runGit(t, repo, "checkout", "-q", "feature")
	withWorkspaceRoot(t, repo)
	if res := doGitAction(t, `{"action":"merge","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}

	st := readGitStatus(t)
	if want := (gitStatusEntry{Path: "my file.txt", StatusCode: "UU", Status: "conflicted"}); len(st.Files) != 1 || st.Files[0] != want {
		t.Fatalf("status files: %+v", st.Files)
	}
	res := doGitAction(t, `{"action":"stage"}`)
	if res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"my file.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != `UU "my file.txt"` {
		t.Fatalf("after stage all: %s", got)
	}
	res = doGitAction(t, `{"action":"stage","files":["my file.txt"]}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonConflictMarkers {
		t.Fatalf("stage with markers: %+v", res)
	}
}

// A `git rebase -i` whose todo list is open in an editor looks to status
// just like a rebase stopped on a conflict, so it counts as busy.
func TestTerminalRebaseCountsAsBusy(t *testing.T) {
	repo := branchedRepo(t)
	cmd := exec.Command("git", "rebase", "-i", "main")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_SEQUENCE_EDITOR=sleep 60 #")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}
	t.Cleanup(stop)

	var busy *gitBusy
	for deadline := time.Now().Add(10 * time.Second); busy == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		busy = terminalGitOperation()
	}
	if busy == nil || busy.Action != "rebase" || !busy.Terminal {
		t.Fatalf("terminal rebase: %+v", busy)
	}
	if st := readGitStatus(t); st.Busy == nil || !st.Busy.Terminal {
		t.Fatalf("status: %+v", st.Busy)
	}
	res := doGitAction(t, `{"action":"checkout","branch":"main"}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonBusy || !strings.Contains(res.Error, "git rebase") {
		t.Fatalf("checkout during a terminal rebase: %+v", res)
	}

	stop()
	if busy := terminalGitOperation(); busy != nil {
		t.Fatalf("after the rebase ended: %+v", busy)
	}
}

// Git run from elsewhere on the workspace repo holds it as git run in it
// does, and git run in it on another repo doesn't: git moves into the repo
// it is told to work on before it runs.
func TestTerminalGitOnTheRepoFromElsewhere(t *testing.T) {
	tests := []struct {
		name string
		// run gives the rebase's directory, arguments and environment,
		// from the workspace repo and another.
		run func(repo, other string) (dir string, args, env []string)
		// onRepo is set when the rebase is of the workspace repo.
		onRepo bool
	}{
		{"-C the repo", func(repo, other string) (string, []string, []string) {
			return other, []string{"-C", repo, "rebase", "-i", "HEAD~1"}, nil
		}, true},
		{"GIT_DIR the repo", func(repo, other string) (string, []string, []string) {
			return other, []string{"rebase", "-i", "HEAD~1"}, []string{"GIT_DIR=" + filepath.Join(repo, ".git"), "GIT_WORK_TREE=" + repo}
		}, true},
		{"-C another repo from the repo", func(repo, other string) (string, []string, []string) {
			return repo, []string{"-C", other, "rebase", "-i", "HEAD~1"}, nil
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := branchedRepo(t)
			other := t.TempDir()
			runGit(t, other, "init", "-q", "-b", "main")
			commitFile(t, other, "a.txt", "a\n")
			commitFile(t, other, "b.txt", "b\n")

			dir, args, env := tt.run(repo, other)
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			cmd.Env = append(append(os.Environ(), "GIT_SEQUENCE_EDITOR=sleep 60 #"), env...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				_ = cmd.Wait()
			})
			// The rebase's todo list is open once its state is written.
			rebased := other
			if tt.onRepo {
				rebased = repo
			}
			state := filepath.Join(rebased, ".git", "rebase-merge", "git-rebase-todo")
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(state); err == nil {
					break
				}
			}
			if _, err := os.Stat(state); err != nil {
				t.Fatalf("the rebase never opened its todo list: %v", err)
			}
			busy := terminalGitOperation()
			if got := busy != nil && busy.Action == "rebase" && busy.Terminal; got != tt.onRepo {
				t.Fatalf("busy = %+v, want busy %v", busy, tt.onRepo)
			}
		})
	}
}

// A cherry-pick or revert stopped in a terminal holds back what a stopped
// merge does, until it is finished: committing the commit it stopped at
// leaves the rest of a cherry-pick of several to go on with.
func TestTerminalCherryPickAndRevertAreOperations(t *testing.T) {
	repo := conflictingRepo(t)
	mainHead := runGit(t, repo, "rev-parse", "main")

	cmd := exec.Command("git", "cherry-pick", mainHead)
	cmd.Dir = repo
	if err := cmd.Run(); err == nil {
		t.Fatal("the cherry-pick didn't stop on its conflict")
	}
	st := readGitStatus(t)
	if st.Operation == nil || st.Operation.Kind != "cherry-pick" || st.Blocked["checkout"] != reasonOperationInProgress || st.Blocked["commit"] != reasonConflictsUnresolved {
		t.Fatalf("during the cherry-pick: %+v", st)
	}
	res := doGitAction(t, `{"action":"checkout","branch":"main"}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonOperationInProgress || !strings.Contains(res.Error, "cherry-pick") {
		t.Fatalf("checkout during the cherry-pick: %+v", res)
	}
	runGit(t, repo, "cherry-pick", "--abort")

	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "revert", "--no-edit", "HEAD")
	commitFile(t, repo, "a.txt", "main again\n")
	cmd = exec.Command("git", "revert", "--no-edit", "HEAD~1")
	cmd.Dir = repo
	if err := cmd.Run(); err == nil {
		t.Fatal("the revert didn't stop on its conflict")
	}
	if st := readGitStatus(t); st.Operation == nil || st.Operation.Kind != "revert" {
		t.Fatalf("during the revert: %+v", st.Operation)
	}
	runGit(t, repo, "revert", "--abort")

	// Two commits picked onto main, the first of which conflicts.
	runGit(t, repo, "checkout", "-q", "-B", "main", mainHead)
	cmd = exec.Command("git", "cherry-pick", "main..feature")
	cmd.Dir = repo
	if err := cmd.Run(); err == nil {
		t.Fatal("the cherry-pick of two didn't stop on its conflict")
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("resolved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "a.txt")
	if res := doGitAction(t, `{"action":"commit","message":"pick the first"}`); res.Outcome != outcomeDone {
		t.Fatalf("committing the first: %+v", res)
	}
	if st := readGitStatus(t); st.Operation == nil || st.Operation.Kind != "cherry-pick" || st.Blocked["checkout"] != reasonOperationInProgress {
		t.Fatalf("with the second still to pick: %+v", st)
	}
	runGit(t, repo, "-c", "core.editor=true", "cherry-pick", "--continue")
	if st := readGitStatus(t); st.Operation != nil {
		t.Fatalf("after the cherry-pick finished: %+v", st.Operation)
	}
}

func TestStageAllLeavesConflictedFiles(t *testing.T) {
	repo := conflictingRepo(t)
	doGitAction(t, `{"action":"merge","branch":"main"}`)
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := doGitAction(t, `{"action":"stage"}`)
	if res.Outcome != outcomeDone || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage all: %+v", res)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "M  b.txt\nA  c.txt\nUU a.txt" && got != "UU a.txt\nM  b.txt\nA  c.txt" {
		t.Fatalf("after stage all:\n%s", got)
	}

	// Staging a.txt by name would mark its markers resolved.
	res = doGitAction(t, `{"action":"stage","files":["a.txt"]}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonConflictMarkers || !reflect.DeepEqual(res.Paths, []string{"a.txt"}) {
		t.Fatalf("stage a.txt with markers: %+v", res)
	}
	if res := doGitAction(t, `{"action":"commit","message":"merge"}`); res.Outcome != outcomeRefused || res.Reason != reasonConflictsUnresolved {
		t.Fatalf("commit with a conflict left: %+v", res)
	}
	if res := doGitAction(t, `{"action":"stage","files":["a.txt"],"force":true}`); res.Outcome != outcomeDone {
		t.Fatalf("stage a.txt anyway: %+v", res)
	}
	if res := doGitAction(t, `{"action":"commit","message":"merge"}`); res.Outcome != outcomeDone || res.Operation != nil {
		t.Fatalf("commit: %+v", res)
	}
}

// Keeping your own side of every conflict leaves nothing that differs from
// HEAD, and the merge still has to be committed.
func TestMergeResolvedToHeadCanBeCommitted(t *testing.T) {
	repo := conflictingRepo(t)
	doGitAction(t, `{"action":"merge","branch":"main"}`)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := doGitAction(t, `{"action":"stage","files":["a.txt"]}`); res.Outcome != outcomeDone {
		t.Fatalf("stage: %+v", res)
	}
	st := readGitStatus(t)
	if len(st.Files) != 0 || st.Operation == nil || st.Operation.Kind != "merge" || st.Blocked["commit"] != "" {
		t.Fatalf("status: %+v", st)
	}
	if res := doGitAction(t, `{"action":"commit","message":"merge main"}`); res.Outcome != outcomeDone || res.Operation != nil {
		t.Fatalf("commit: %+v", res)
	}
	if got := runGit(t, repo, "rev-list", "--parents", "-n", "1", "HEAD"); len(strings.Fields(got)) != 3 {
		t.Fatalf("HEAD isn't a merge: %s", got)
	}
}

func TestStoppedRebaseRefusesBranchActions(t *testing.T) {
	conflictingRepo(t)
	doGitAction(t, `{"action":"rebase","branch":"main"}`)

	res := doGitAction(t, `{"action":"checkout-new","branch":"handoff"}`)
	if res.Outcome != outcomeRefused || res.Reason != reasonOperationInProgress || !strings.Contains(res.Error, "rebase") ||
		res.Operation == nil || res.Operation.Kind != "rebase" {
		t.Fatalf("checkout-new: %+v", res)
	}
	if res := doGitAction(t, `{"action":"merge-abort"}`); res.Outcome != outcomeRefused || res.Reason != reasonNoOperation {
		t.Fatalf("merge-abort during a rebase: %+v", res)
	}
	st := readGitStatus(t)
	if st.Blocked["checkout-new"] != reasonOperationInProgress || st.Blocked["commit"] != reasonOperationInProgress ||
		st.Blocked["rebase-continue"] != reasonConflictsUnresolved || st.Blocked["rebase-abort"] != "" {
		t.Fatalf("blocked: %v", st.Blocked)
	}
}

// A repo route under gitWriteRoute is refused where the repo's state blocks
// the action it is named for: here a checkout's name on a route of the
// test's own, since none of devpad's is named for an action a merge blocks.
func TestRepoRouteRefusedWhileTheRepoIsHeld(t *testing.T) {
	called := false
	route := gitWriteRoute("checkout", func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	// post answers the route's status and, for a refusal, its reason, which
	// tells the host whether it is worth trying again.
	post := func() (int, string) {
		rec := httptest.NewRecorder()
		route(rec, httptest.NewRequest(http.MethodPost, "/api/repo/held", nil))
		var refused struct{ Reason string }
		_ = json.Unmarshal(rec.Body.Bytes(), &refused)
		return rec.Code, refused.Reason
	}

	conflictingRepo(t)
	doGitAction(t, `{"action":"merge","branch":"main"}`)
	if code, reason := post(); code != http.StatusConflict || reason != reasonOperationInProgress || called {
		t.Fatalf("a route during a merge: %d %s, called %v", code, reason, called)
	}
	doGitAction(t, `{"action":"merge-abort"}`)

	// A commit is quick, but a checkout never waits on one.
	unlock, _ := lockGitWrites(context.Background(), "commit", "")
	t.Cleanup(unlock)
	if code, reason := post(); code != http.StatusConflict || reason != reasonBusy || called {
		t.Fatalf("checkout while busy: %d %s, called %v", code, reason, called)
	}
	unlock()

	if code, _ := post(); code != http.StatusOK || !called {
		t.Fatalf("checkout: %d, called %v", code, called)
	}
}

func TestHasConflictMarkers(t *testing.T) {
	long := strings.Repeat("x", 100*1024)
	tests := []struct {
		name, content string
		want          bool
	}{
		{"ours", "a\n<<<<<<< HEAD\nb\n", true},
		{"theirs", "a\n>>>>>>> main\n", true},
		{"a bare marker at the end", "a\n<<<<<<<", true},
		{"a CRLF line", "<<<<<<<\r\n", true},
		{"the separator alone", "title\n=======\n", false},
		{"eight in a row", "<<<<<<<<\n", false},
		{"inside a line", "x <<<<<<< y\n", false},
		{"after a long line", long + "\n<<<<<<< HEAD\n", true},
		{"inside a long line", strings.Repeat("x", 64*1024) + "<<<<<<< y\n", false},
		{"none", "plain\n", false},
	}
	dir := t.TempDir()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, "f")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := hasConflictMarkers(path); got != tt.want {
				t.Fatalf("hasConflictMarkers = %v, want %v", got, tt.want)
			}
		})
	}
	if hasConflictMarkers(filepath.Join(dir, "missing")) {
		t.Fatal("a missing file has markers")
	}
}

// jsonPaths lists every key in a JSON document, nested ones as a.b and an
// array's elements' as a[].b.
func jsonPaths(t *testing.T, data []byte) map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				paths[prefix+k] = true
				walk(prefix+k+".", child)
			}
		case []any:
			for _, child := range v {
				walk(strings.TrimSuffix(prefix, ".")+"[].", child)
			}
		}
	}
	walk("", v)
	return paths
}

// roundTrip decodes what the agent sent into the host's type and encodes
// it again, as the host does on its way to the IDE.
func roundTrip[T any](t *testing.T, data []byte) []byte {
	t.Helper()
	var host T
	if err := json.Unmarshal(data, &host); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(host)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertSamePaths(t *testing.T, what string, sent, passed []byte) {
	t.Helper()
	kept := jsonPaths(t, passed)
	for p := range jsonPaths(t, sent) {
		if !kept[p] {
			t.Errorf("%s: the host drops %s", what, p)
		}
	}
}

// The host passes an action's request on by decoding it into its own type,
// so a field that lacks never reaches the agent. An expected HEAD of no
// commit yet is one the host must keep, as it is not the same as none.
func TestHostPassesEveryActionField(t *testing.T) {
	var req gitActionRequest
	v := reflect.ValueOf(&req).Elem()
	for i := range v.NumField() {
		field, f := v.Type().Field(i), v.Field(i)
		if !field.IsExported() {
			continue
		}
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Slice:
			f.Set(reflect.ValueOf([]string{"x"}))
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		default:
			t.Fatalf("the test can't fill %s", field.Name)
		}
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	passed := roundTrip[agent.GitActionRequest](t, encoded)
	assertSamePaths(t, "action request", encoded, passed)
	var got gitActionRequest
	if err := json.Unmarshal(passed, &got); err != nil {
		t.Fatal(err)
	}
	if got.ExpectedHead == nil || *got.ExpectedHead != "" {
		t.Fatalf("the host passes an expected HEAD of none yet as %v", got.ExpectedHead)
	}
}

// The host passes git status and action results on by decoding them into
// its own types, so a field those lack never reaches the IDE.
// The IDE holds back what an action it is running would make the agent
// refuse, so its list of the actions that write the repo is the agent's.
func TestFrontendKnowsWhichActionsWriteTheRepo(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "api", "git.ts"))
	if err != nil {
		t.Fatalf("reading the frontend's git API: %v", err)
	}
	block := regexp.MustCompile(`(?s)export const REPO_WRITE_ACTIONS\b.*?\(\[(.*?)\]\)`).FindSubmatch(source)
	if block == nil {
		t.Fatal("cannot find REPO_WRITE_ACTIONS in frontend/src/api/git.ts")
	}
	var frontend []string
	for _, m := range regexp.MustCompile(`'([\w-]+)'`).FindAllSubmatch(block[1], -1) {
		frontend = append(frontend, string(m[1]))
	}
	slices.Sort(frontend)
	if agent := slices.Sorted(maps.Keys(gitWriteActions)); !slices.Equal(frontend, agent) {
		t.Errorf("the frontend's REPO_WRITE_ACTIONS are %v, but gitWriteActions are %v", frontend, agent)
	}
}

func TestHostTypesKeepEveryGitField(t *testing.T) {
	repo := conflictingRepo(t)
	doGitAction(t, `{"action":"rebase","branch":"main"}`)
	// A job that is running, for status to list.
	started := filepath.Join(t.TempDir(), "started")
	runGit(t, repo, "remote", "add", "slow", repo)
	runGit(t, repo, "config", "remote.slow.uploadpack", "echo $$ >'"+started+"'; sleep 60; git-upload-pack")
	id := newJobID()
	startGitAction(t, id, `{"action":"fetch","remote":"slow"}`, 0)
	filterPID(t, started)
	unlock, _ := lockGitWrites(context.Background(), "rebase-continue", "a-job")
	t.Cleanup(unlock)
	rec := httptest.NewRecorder()
	handleGitStatus(rec, httptest.NewRequest(http.MethodGet, "/api/git/status", nil))
	unlock()
	stopping := stopGitJob(t, id)
	status := rec.Body.Bytes()
	for _, p := range []string{"head", "operation.step", "busy.since", "busy.job", "blocked.commit", "files[].statusCode", "jobs[].id", "jobs[].startedAt"} {
		if !jsonPaths(t, status)[p] {
			t.Fatalf("status lacks %s, so the test can't check it: %s", p, status)
		}
	}
	assertSamePaths(t, "status", status, roundTrip[agent.GitStatus](t, status))

	result := gitActionResult{
		Success: true, Outcome: outcomeStopped, Reason: reasonBusy, Output: "o", Error: "e",
		HeadBefore: "a", HeadAfter: "b", ReloadFiles: true, Commit: "c", HookError: "h", Paths: []string{"p"},
		Operation:  &gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2, Paused: true, CommitFirst: true, Replays: true, NotBegun: true},
		Checkout:   &projectCheckout{Branch: "b", Upstream: "devpad/b", UpstreamSHA: "u", Created: true},
		SSHHostKey: &sshHostKeyPrompt{Host: "h", KeyType: "k", Fingerprint: "f", RawOutput: "r"},
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	assertSamePaths(t, "action result", encoded, roundTrip[agent.GitActionResult](t, encoded))

	// A job, as it runs once asked to stop, and once it is done.
	if !stopping.Stopping || stopping.State != gitJobRunning {
		t.Fatalf("the job asked to stop: %+v", stopping)
	}
	finished := time.Now()
	for name, job := range map[string]gitJobView{
		"running job": stopping,
		"done job":    {ID: "i", Action: "a", State: gitJobDone, StartedAt: finished, FinishedAt: &finished, Result: &result},
	} {
		encoded, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		assertSamePaths(t, name, encoded, roundTrip[agent.GitJob](t, encoded))
	}
	if agent.GitJobDone != gitJobDone {
		t.Fatalf("the host takes a job to be done at %q, the agent at %q", agent.GitJobDone, gitJobDone)
	}
	waitGitJob(t, id)
}
