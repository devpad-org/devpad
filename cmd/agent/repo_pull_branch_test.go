package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func (r *pushBranchRig) fetch(t *testing.T, branch, url string) (int, repoBranchResult, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"branch": branch, "url": url})
	rec := upstreamRequest(t, r.canonical, handleRepoFetchBranch, http.MethodPost, "/api/repo/fetch-branch", strings.NewReader(string(body)))
	var res repoBranchResult
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("decoding %s: %v", rec.Body, err)
		}
	}
	return rec.Code, res, rec.Body.String()
}

func (r *pushBranchRig) fastForward(t *testing.T, branch, from, to string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"branch": branch, "from": from, "to": to})
	rec := repoRequest(t, r.canonical, handleRepoFastForward, http.MethodPost, "/api/repo/fast-forward", strings.NewReader(string(body)))
	return rec.Code, rec.Body.String()
}

// pushOnTop commits on top of branch in the bare repo at remote, as a
// maintainer pushing to a pull request's branch, and returns the commit.
func pushOnTop(t *testing.T, remote, branch, name string) string {
	t.Helper()
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", "--branch", branch, remote, ".")
	sha := commitFile(t, clone, name, name)
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:"+branch)
	return sha
}

func TestRepoFetchBranchReadsTheForksBranch(t *testing.T) {
	rig := newPushBranchRig(t)
	allowLocalPushes(t)
	if code, body := rig.push(t, "task/1", rig.task, rig.fork); code != http.StatusOK {
		t.Fatalf("push: %d %s", code, body)
	}

	code, res, body := rig.fetch(t, "task/1", rig.fork)
	if code != http.StatusOK || res.SHA != rig.task {
		t.Fatalf("fetch as pushed: %d %s", code, body)
	}

	theirs := pushOnTop(t, rig.fork, "task/1", "theirs.txt")
	code, res, body = rig.fetch(t, "task/1", rig.fork)
	if code != http.StatusOK || res.SHA != theirs {
		t.Fatalf("fetch after a maintainer's push: %d %s, want %s", code, body, theirs)
	}
	if got := runGit(t, rig.canonical, "rev-parse", pullHeadRefPrefix+"task/1"); got != theirs {
		t.Fatalf("kept %s, want %s", got, theirs)
	}
	// Reading the branch moves none of devpad's.
	if got := runGit(t, rig.canonical, "rev-parse", "task/1"); got != rig.task {
		t.Fatalf("task/1 moved to %s", got)
	}

	// A branch the fork doesn't have is none, and nothing is kept for it.
	runGit(t, rig.fork, "branch", "-D", "task/1")
	code, res, body = rig.fetch(t, "task/1", rig.fork)
	if code != http.StatusOK || res.SHA != "" {
		t.Fatalf("fetch of a deleted branch: %d %s", code, body)
	}
	if out := runGit(t, rig.canonical, "for-each-ref", pullHeadRefPrefix); out != "" {
		t.Fatalf("kept %q for a branch that's gone", out)
	}
}

func TestRepoFetchBranchReadsTheUpstreamsBranch(t *testing.T) {
	rig := newPushBranchRig(t)
	if code, body := rig.push(t, "task/1", rig.task, ""); code != http.StatusOK {
		t.Fatalf("push: %d %s", code, body)
	}
	theirs := pushOnTop(t, rig.upstream, "task/1", "theirs.txt")
	if code, res, body := rig.fetch(t, "task/1", ""); code != http.StatusOK || res.SHA != theirs {
		t.Fatalf("fetch: %d %s, want %s", code, body, theirs)
	}

	// An origin other than the one devpad expects is never read.
	rec := repoRequest(t, rig.canonical, handleRepoFetchBranch, http.MethodPost, "/api/repo/fetch-branch", strings.NewReader(`{"branch":"task/1"}`))
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("without the upstream named: %d %s", rec.Code, rec.Body)
	}
}

func TestRepoFetchBranchRefusals(t *testing.T) {
	rig := newPushBranchRig(t)
	for _, tt := range []struct {
		name, branch, url string
		want              int
	}{
		{"an option for a branch", "--all", "", http.StatusBadRequest},
		{"a local path", "task/1", rig.fork, http.StatusBadRequest},
		{"an option for a URL", "task/1", "-oProxyCommand=x", http.StatusBadRequest},
		{"another transport", "task/1", "ext::sh -c x", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if code, _, body := rig.fetch(t, tt.branch, tt.url); code != tt.want {
				t.Fatalf("got %d %s, want %d", code, body, tt.want)
			}
		})
	}
}

func TestRepoFastForwardMovesABranchOnlyForward(t *testing.T) {
	rig := newPushBranchRig(t)
	allowLocalPushes(t)
	rig.push(t, "task/1", rig.task, rig.fork)
	theirs := pushOnTop(t, rig.fork, "task/1", "theirs.txt")
	if code, _, body := rig.fetch(t, "task/1", rig.fork); code != http.StatusOK {
		t.Fatalf("fetch: %d %s", code, body)
	}
	main := runGit(t, rig.canonical, "rev-parse", "main")

	for _, tt := range []struct {
		name, branch, from, to string
		want                   int
	}{
		{"from where it isn't", "task/1", main, theirs, http.StatusConflict},
		{"back", "task/1", rig.task, main, http.StatusConflict},
		{"to a commit the repo lacks", "task/1", rig.task, strings.Repeat("ab", 20), http.StatusNotFound},
		{"an abbreviated commit", "task/1", rig.task[:12], theirs, http.StatusBadRequest},
		{"the default branch", "main", main, theirs, http.StatusForbidden},
		{"no such branch", "task/2", rig.task, theirs, http.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if code, body := rig.fastForward(t, tt.branch, tt.from, tt.to); code != tt.want {
				t.Fatalf("got %d %s, want %d", code, body, tt.want)
			}
			if got := runGit(t, rig.canonical, "rev-parse", "task/1"); got != rig.task {
				t.Fatalf("a refused fast-forward moved task/1 to %s", got)
			}
		})
	}

	if code, body := rig.fastForward(t, "task/1", rig.task, theirs); code != http.StatusOK || !strings.Contains(body, theirs) {
		t.Fatalf("fast-forward: %d %s", code, body)
	}
	if got := runGit(t, rig.canonical, "rev-parse", "task/1"); got != theirs {
		t.Fatalf("task/1 = %s, want %s", got, theirs)
	}
	// Where it is already, it stays.
	if code, body := rig.fastForward(t, "task/1", theirs, theirs); code != http.StatusOK {
		t.Fatalf("again: %d %s", code, body)
	}
}

// catchUp asks the sandbox to catch task/1 up with the canonical repo's.
func catchUp(t *testing.T, sandbox, canonical string) repoCatchUp {
	t.Helper()
	rec := repoRequest(t, sandbox, handleRepoCatchUp, http.MethodPost, "/api/repo/catch-up?branch=task/1", bytes.NewReader(bundleFrom(t, canonical, "task/1")))
	if rec.Code != http.StatusOK {
		t.Fatalf("catch-up: %d %s", rec.Code, rec.Body)
	}
	var res repoCatchUp
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	return res
}

func TestRepoCatchUpFastForwardsTheSandboxsBranch(t *testing.T) {
	rig := newPushBranchRig(t)
	sandbox := t.TempDir()
	if rec := repoRequest(t, sandbox, handleRepoSeed, http.MethodPost, "/api/repo/seed?base=task/1&branch=task/1", bytes.NewReader(bundleFrom(t, rig.canonical, "task/1"))); rec.Code != http.StatusOK {
		t.Fatalf("seed: %d %s", rec.Code, rec.Body)
	}

	if res := catchUp(t, sandbox, rig.canonical); res.Moved || res.Reason != "" || res.SHA != rig.task {
		t.Fatalf("up to date: %+v", res)
	}

	// Devpad's task/1 gets a maintainer's commit; the sandbox catches up,
	// keeping what it hasn't committed.
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", "--branch", "task/1", rig.canonical, ".")
	theirs := commitFile(t, clone, "theirs.txt", "theirs")
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:task/1")
	commitFile(t, sandbox, "README.md", "edited")
	runGit(t, sandbox, "reset", "--quiet", "--soft", "HEAD~1")
	res := catchUp(t, sandbox, rig.canonical)
	if !res.Moved || res.Before != rig.task || res.SHA != theirs || res.Target != theirs {
		t.Fatalf("catch-up: %+v", res)
	}
	if got := runGit(t, sandbox, "rev-parse", "HEAD"); got != theirs {
		t.Fatalf("HEAD = %s, want %s", got, theirs)
	}
	if got := runGit(t, sandbox, "status", "--porcelain"); got != "M  README.md" {
		t.Fatalf("uncommitted changes: %q", got)
	}
	runGit(t, sandbox, "reset", "--quiet", "--hard")

	// A sandbox with commits of its own past devpad's has them all.
	mine := commitFile(t, sandbox, "mine.txt", "mine")
	if res := catchUp(t, sandbox, rig.canonical); res.Moved || res.Reason != "" || res.SHA != mine {
		t.Fatalf("ahead: %+v", res)
	}

	// One that diverged from devpad's stays as it is.
	clone2 := t.TempDir()
	runGit(t, clone2, "clone", "--quiet", "--branch", "task/1", rig.canonical, ".")
	commitFile(t, clone2, "more.txt", "more")
	runGit(t, clone2, "push", "--quiet", "origin", "HEAD:task/1")
	if res := catchUp(t, sandbox, rig.canonical); res.Moved || res.Reason != catchUpDiverged || res.SHA != mine {
		t.Fatalf("diverged: %+v", res)
	}

	// So does one checked out on another branch.
	runGit(t, sandbox, "checkout", "--quiet", "-b", "other")
	if res := catchUp(t, sandbox, rig.canonical); res.Moved || res.Reason != catchUpNotOnBranch {
		t.Fatalf("on another branch: %+v", res)
	}
	if got := runGit(t, sandbox, "rev-parse", "task/1"); got != mine {
		t.Fatalf("task/1 moved to %s while not checked out", got)
	}
}
