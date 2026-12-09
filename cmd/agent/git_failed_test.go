package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// switchedPartWay fails the test unless repo is still on main with a.txt as
// feature has it, which a checkout of feature writes before z.held.
func switchedPartWay(t *testing.T, repo string) {
	t.Helper()
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "main" {
		t.Fatalf("on %s", branch)
	}
	if got := readFile(t, filepath.Join(repo, "a.txt")); got != "feature\n" {
		t.Fatalf("a.txt is %q, so the checkout never began", got)
	}
}

// Git that fails part-way leaves the files it had written by then, as where
// Git LFS's filter, which is required, can't reach its server.
func TestFailedActionReloadsFiles(t *testing.T) {
	t.Run("a checkout a filter fails", func(t *testing.T) {
		repo, _ := heldRepo(t, "exit 1")
		runGit(t, repo, "config", "filter.held.required", "true")
		res := doGitAction(t, `{"action":"checkout","branch":"feature"}`)
		if res.Outcome != outcomeFailed || res.Reason != "" || !res.ReloadFiles || res.HeadBefore != res.HeadAfter {
			t.Fatalf("checkout: %+v", res)
		}
		switchedPartWay(t, repo)
	})

	// Its status is as it was, though a.txt is not.
	t.Run("a merge abort a filter fails", func(t *testing.T) {
		repo := branchedRepo(t)
		commitFile(t, repo, ".gitattributes", "*.held filter=held\n")
		commitFile(t, repo, "a.txt", "feature\n")
		commitFile(t, repo, "z.held", "feature\n")
		runGit(t, repo, "checkout", "-q", "-b", "other", "HEAD~2")
		commitFile(t, repo, "a.txt", "other\n")
		commitFile(t, repo, "z.held", "other\n")
		runGit(t, repo, "checkout", "-q", "feature")
		if res := doGitAction(t, `{"action":"merge","branch":"other"}`); res.Outcome != outcomeStopped {
			t.Fatalf("merge: %+v", res)
		}
		status := runGit(t, repo, "status", "--porcelain")
		runGit(t, repo, "config", "filter.held.smudge", "exit 1")
		runGit(t, repo, "config", "filter.held.required", "true")

		res := doGitAction(t, `{"action":"merge-abort"}`)
		if res.Outcome != outcomeFailed || !res.ReloadFiles || res.Operation == nil || res.Operation.Kind != "merge" {
			t.Fatalf("merge abort: %+v", res)
		}
		if got := runGit(t, repo, "status", "--porcelain"); got != status {
			t.Fatalf("status was\n%s\nand is\n%s", status, got)
		}
		if got := readFile(t, filepath.Join(repo, "a.txt")); got != "feature\n" {
			t.Fatalf("a.txt is %q, so the abort never began", got)
		}
	})
}

// A switch to a project branch that git fails part-way says it may have left
// files changed, which one that never began doesn't.
func TestRepoCheckoutThatFailsPartWay(t *testing.T) {
	t.Run("as a filter fails", func(t *testing.T) {
		repo, _ := heldRepo(t, "echo 'cannot reach the server' >&2; exit 1")
		runGit(t, repo, "config", "filter.held.required", "true")
		bundle := bundleFrom(t, repo, "feature")
		runGit(t, repo, "branch", "-D", "feature")

		res := jobResult(t, decodeJob(t, postCheckout(t.Context(), newJobID(), "feature", bytes.NewReader(bundle), time.Minute)))
		if res.Outcome != outcomeFailed || res.Reason != "" || !res.ReloadFiles || !strings.Contains(res.Output, "cannot reach the server") {
			t.Fatalf("switch: %+v", res)
		}
		switchedPartWay(t, repo)
	})

	t.Run("as it is stopped", func(t *testing.T) {
		repo, started := heldRepo(t, "sleep 60")
		bundle := bundleFrom(t, repo, "feature")
		runGit(t, repo, "branch", "-D", "feature")

		id := newJobID()
		if job := decodeJob(t, postCheckout(t.Context(), id, "feature", bytes.NewReader(bundle), 0)); job.State != gitJobRunning {
			t.Fatalf("switch: %+v", job)
		}
		filterPID(t, started)
		stopGitJob(t, id)
		res := waitGitJob(t, id)
		if res.Outcome != outcomeFailed || res.Reason != reasonCancelled || !res.ReloadFiles {
			t.Fatalf("switch: %+v", res)
		}
		switchedPartWay(t, repo)
	})

	t.Run("not where it never begins", func(t *testing.T) {
		repo, _ := heldRepo(t, "")
		bundle := bundleFrom(t, repo, "feature")
		runGit(t, repo, "branch", "-D", "feature")
		unlock, _ := lockGitWrites(t.Context(), "commit", "")
		defer unlock()
		res := jobResult(t, decodeJob(t, postCheckout(t.Context(), newJobID(), "feature", bytes.NewReader(bundle), time.Minute)))
		if res.Outcome != outcomeRefused || res.Reason != reasonBusy || res.ReloadFiles || res.Checkout != nil {
			t.Fatalf("switch while busy: %+v", res)
		}
		if got := runGit(t, repo, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
			t.Fatalf("a switch that was refused left %s", got)
		}
	})

	// Nor where the bundle hasn't the branch, which fails before git writes
	// a file.
	t.Run("nor where its bundle lacks the branch", func(t *testing.T) {
		repo, _ := heldRepo(t, "")
		bundle := bundleFrom(t, repo, "main")
		res := jobResult(t, decodeJob(t, postCheckout(t.Context(), newJobID(), "feature-2", bytes.NewReader(bundle), time.Minute)))
		if res.Outcome != outcomeFailed || !strings.HasPrefix(res.Output, "fetching bundle: ") || res.HeadBefore != res.HeadAfter {
			t.Fatalf("switch: %+v", res)
		}
		if got := runGit(t, repo, "branch", "--show-current"); got != "main" {
			t.Fatalf("on %s", got)
		}
	})
}

// failingHook gives repo a post-checkout hook that runs script, as Git LFS's
// fails where git-lfs isn't installed.
func failingHook(t *testing.T, repo, script string) {
	t.Helper()
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Git checkout exits as its post-checkout hook does, once it has switched, so
// a checkout that moved HEAD to its branch is done, and says the hook failed.
func TestCheckoutWhosePostCheckoutHookFails(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	for _, tc := range []struct {
		name, script, want string
		// stop has the test stop each action once its hook runs.
		stop bool
	}{
		{"saying why", "echo 'git-lfs was not found' >&2\nexit 2", "git-lfs was not found", false},
		{"saying nothing", "exit 2", "exit status 1", false},
		{"as it is stopped", "echo $$ >'" + started + "'\nsleep 60", "it was stopped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doGitAction := doGitAction
			if tc.stop {
				doGitAction = func(t *testing.T, body string) gitActionResult {
					t.Helper()
					return stopOnceStarted(t, body, started)
				}
			}
			repo := branchedRepo(t)
			feature := runGit(t, repo, "rev-parse", "feature")
			runGit(t, repo, "checkout", "-q", "main")
			failingHook(t, repo, tc.script)

			// A checkout git refuses never gets to its hook, and fails.
			if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("untracked\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if res := doGitAction(t, `{"action":"checkout","branch":"feature"}`); res.Outcome != outcomeFailed || res.HookError != "" || !strings.Contains(res.Output, "would be overwritten") {
				t.Fatalf("over an untracked file: %+v", res)
			}
			if err := os.Remove(filepath.Join(repo, "b.txt")); err != nil {
				t.Fatal(err)
			}

			res := doGitAction(t, `{"action":"checkout","branch":"feature"}`)
			if res.Outcome != outcomeDone || res.HookError != tc.want || res.Reason != "" || res.HeadAfter != feature || !res.ReloadFiles {
				t.Fatalf("checkout: %+v", res)
			}
			if got := runGit(t, repo, "branch", "--show-current"); got != "feature" {
				t.Fatalf("on %q", got)
			}

			// On it already, there is nothing to switch.
			if res := doGitAction(t, `{"action":"checkout","branch":"feature"}`); res.Outcome != outcomeUnchanged || res.HookError != "" || !res.Success {
				t.Fatalf("on it already: %+v", res)
			}

			// A new branch is where HEAD was, so only the branch HEAD names
			// says it switched.
			res = doGitAction(t, `{"action":"checkout-new","branch":"new"}`)
			if res.Outcome != outcomeDone || res.HookError != tc.want || res.HeadBefore != feature || res.HeadAfter != feature {
				t.Fatalf("checkout-new: %+v", res)
			}
			if got := runGit(t, repo, "branch", "--show-current"); got != "new" {
				t.Fatalf("on %q", got)
			}

			// A remote's branch is checked out as a new branch tracking it.
			runGit(t, repo, "remote", "add", "origin", repo)
			runGit(t, repo, "fetch", "-q", "origin")
			runGit(t, repo, "branch", "-D", "feature")
			res = doGitAction(t, `{"action":"checkout","branch":"feature","remote":"origin"}`)
			if res.Outcome != outcomeDone || res.HookError != tc.want || res.HeadAfter != feature {
				t.Fatalf("checkout of a remote's branch: %+v", res)
			}
			if got := runGit(t, repo, "rev-parse", "--abbrev-ref", "feature@{upstream}"); got != "origin/feature" {
				t.Fatalf("tracking %q", got)
			}
		})
	}
}
