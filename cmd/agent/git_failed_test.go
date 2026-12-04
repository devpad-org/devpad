package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shortenTimeout sets a timeout for the test's length.
func shortenTimeout(t *testing.T, timeout *time.Duration, to time.Duration) {
	t.Helper()
	was := *timeout
	*timeout = to
	t.Cleanup(func() { *timeout = was })
}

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

// An action stopped as its time runs out says so, and that it may have left
// files changed, which a checkout part-way has.
func TestActionStoppedAtItsTimeout(t *testing.T) {
	shortenTimeout(t, &gitLongTimeout, 500*time.Millisecond)

	t.Run("a checkout", func(t *testing.T) {
		repo, started := heldRepo(t, "sleep 60")
		res := doGitAction(t, `{"action":"checkout","branch":"feature"}`)
		filterPID(t, started)
		if res.Outcome != outcomeFailed || res.Reason != reasonTimedOut || !res.ReloadFiles || res.HeadBefore != res.HeadAfter {
			t.Fatalf("checkout: %+v", res)
		}
		switchedPartWay(t, repo)
	})

	t.Run("a fetch", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "remote", "add", "slow", repo)
		runGit(t, repo, "config", "remote.slow.uploadpack", "sleep 60; git-upload-pack")
		res := doGitAction(t, `{"action":"fetch","remote":"slow"}`)
		if res.Outcome != outcomeFailed || res.Reason != reasonTimedOut || res.ReloadFiles {
			t.Fatalf("fetch: %+v", res)
		}
	})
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
// files changed, which the 409 of a switch that never began doesn't.
func TestRepoCheckoutThatFailsPartWay(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		timeout            time.Duration
	}{
		{"as a filter fails", "echo 'cannot reach the server' >&2; exit 1", "cannot reach the server", 0},
		{"as it runs out of time", "sleep 60", "took too long", 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.timeout > 0 {
				shortenTimeout(t, &repoCheckoutTimeout, tc.timeout)
			}
			repo, started := heldRepo(t, tc.script)
			runGit(t, repo, "config", "filter.held.required", "true")
			bundle := bundleFrom(t, repo, "feature")
			runGit(t, repo, "branch", "-D", "feature")

			rec := repoRequest(t, repo, gitWriteRoute("checkout", handleRepoCheckout), http.MethodPost, "/api/repo/checkout?branch=feature", bytes.NewReader(bundle))
			filterPID(t, started)
			var body struct {
				Error       string `json:"error"`
				ReloadFiles bool   `json:"reloadFiles"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusConflict || !body.ReloadFiles || !strings.HasPrefix(body.Error, "switching to feature: ") || !strings.Contains(body.Error, tc.want) {
				t.Fatalf("switch: %d %s", rec.Code, rec.Body)
			}
			switchedPartWay(t, repo)
		})
	}

	t.Run("not where it never begins", func(t *testing.T) {
		repo, _ := heldRepo(t, "")
		bundle := bundleFrom(t, repo, "feature")
		runGit(t, repo, "branch", "-D", "feature")
		unlock, _ := lockGitWrites(t.Context(), "commit")
		defer unlock()
		rec := repoRequest(t, repo, gitWriteRoute("checkout", handleRepoCheckout), http.MethodPost, "/api/repo/checkout?branch=feature", bytes.NewReader(bundle))
		if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "reloadFiles") {
			t.Fatalf("switch while busy: %d %s", rec.Code, rec.Body)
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
	for _, tc := range []struct {
		name, script, want string
		timeout            time.Duration
	}{
		{"saying why", "echo 'git-lfs was not found' >&2\nexit 2", "git-lfs was not found", 0},
		{"saying nothing", "exit 2", "exit status 1", 0},
		{"as it runs out of time", "sleep 60", "it took too long, so devpad stopped it", time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.timeout > 0 {
				shortenTimeout(t, &gitLongTimeout, tc.timeout)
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
