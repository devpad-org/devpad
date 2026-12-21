package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func publishFF(t *testing.T, canonical, branch string, bundle []byte) *httptest.ResponseRecorder {
	t.Helper()
	return repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?ffOnly=true&branch="+branch, bytes.NewReader(bundle))
}

func TestRepoImportFastForwardOnly(t *testing.T) {
	canonical := initCanonical(t)
	work := seedSandbox(t, canonical, "feature")
	first := commitFile(t, work, "a.txt", "a")

	// A new branch is created.
	if rec := publishFF(t, canonical, "feature", bundleFrom(t, work, "feature")); rec.Code != http.StatusOK {
		t.Fatalf("first publish status %d: %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "feature"); got != first {
		t.Fatalf("canonical feature = %s, want %s", got, first)
	}

	// Adding commits fast-forwards it.
	second := commitFile(t, work, "b.txt", "b")
	if rec := publishFF(t, canonical, "feature", bundleFrom(t, work, "feature")); rec.Code != http.StatusOK {
		t.Fatalf("fast-forward status %d: %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "feature"); got != second {
		t.Fatalf("canonical feature = %s, want %s", got, second)
	}

	// Rewriting history is refused and leaves the branch alone.
	runGit(t, work, "reset", "--hard", first)
	commitFile(t, work, "c.txt", "c")
	rec := publishFF(t, canonical, "feature", bundleFrom(t, work, "feature"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a non-fast-forward, got %d: %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "feature"); got != second {
		t.Fatalf("rejected publish moved feature to %s", got)
	}
	if got := runGit(t, canonical, "for-each-ref", quarantineRefPrefix); got != "" {
		t.Fatalf("quarantine refs left behind: %s", got)
	}

	// Without ffOnly the import still force-updates, as sandboxes rely on.
	rec = repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=feature", bytes.NewReader(bundleFrom(t, work, "feature")))
	if rec.Code != http.StatusOK {
		t.Fatalf("forced import status %d: %s", rec.Code, rec.Body)
	}

	// The default branch stays refused.
	if rec := publishFF(t, canonical, "main", bundleFrom(t, work, "feature")); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for the default branch, got %d: %s", rec.Code, rec.Body)
	}
}

// checkout switches work to a branch of canonical's, as a job, and returns
// what the job came to.
func checkout(t *testing.T, canonical, work, branch string) gitActionResult {
	t.Helper()
	bundle := bundleFrom(t, canonical, branch)
	withWorkspaceRoot(t, work)
	return jobResult(t, decodeJob(t, postCheckout(t.Context(), newJobID(), branch, bytes.NewReader(bundle), time.Minute)))
}

func TestRepoCheckoutCreatesAndSwitchesBranch(t *testing.T) {
	canonical := initCanonical(t)
	agentWork := seedSandbox(t, canonical, "task/1")
	taskSHA := commitFile(t, agentWork, "task.txt", "agent work")
	if rec := repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=task/1", bytes.NewReader(bundleFrom(t, agentWork, "task/1"))); rec.Code != http.StatusOK {
		t.Fatalf("import status %d: %s", rec.Code, rec.Body)
	}

	// The project workspace is seeded onto main itself.
	work := seedSandbox(t, canonical, "main")
	result := checkout(t, canonical, work, "task/1")
	if result.Outcome != outcomeDone || !result.ReloadFiles || result.HeadAfter != taskSHA || result.Checkout == nil {
		t.Fatalf("checkout: %+v", result)
	}
	if want := (projectCheckout{Branch: "task/1", Upstream: "devpad/task/1", UpstreamSHA: taskSHA, Created: true}); *result.Checkout != want {
		t.Fatalf("checkout brought in %+v, want %+v", *result.Checkout, want)
	}
	if got := runGit(t, work, "branch", "--show-current"); got != "task/1" {
		t.Fatalf("expected task/1 checked out, got %q", got)
	}
	if got := runGit(t, work, "rev-parse", "refs/remotes/devpad/task/1"); got != taskSHA {
		t.Fatalf("devpad/task/1 = %s, want %s", got, taskSHA)
	}
	// The new branch tracks the project's copy, so git pull works.
	if remote, merge := runGit(t, work, "config", "branch.task/1.remote"), runGit(t, work, "config", "branch.task/1.merge"); remote != "devpad" || merge != "refs/heads/task/1" {
		t.Fatalf("task/1 tracks %s %s", remote, merge)
	}
}

func TestRepoCheckoutKeepsLocalWork(t *testing.T) {
	canonical := initCanonical(t)
	agentWork := seedSandbox(t, canonical, "task/1")
	commitFile(t, agentWork, "task.txt", "v1")
	importTask := func() string {
		t.Helper()
		if rec := repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=task/1", bytes.NewReader(bundleFrom(t, agentWork, "task/1"))); rec.Code != http.StatusOK {
			t.Fatalf("import status %d: %s", rec.Code, rec.Body)
		}
		return runGit(t, canonical, "rev-parse", "task/1")
	}
	importTask()

	work := seedSandbox(t, canonical, "main")
	if result := checkout(t, canonical, work, "task/1"); result.Outcome != outcomeDone {
		t.Fatalf("checkout: %+v", result)
	}
	local := commitFile(t, work, "mine.txt", "local commit")

	// The agent moves on; checking out again refreshes devpad/task/1 but
	// leaves the local branch and its commit alone.
	commitFile(t, agentWork, "more.txt", "v2")
	upstream := importTask()
	// On the branch already, there was nothing to switch.
	result := checkout(t, canonical, work, "task/1")
	if result.Outcome != outcomeUnchanged || result.Checkout == nil || result.Checkout.Created || result.HeadAfter != local || result.Checkout.UpstreamSHA != upstream {
		t.Fatalf("unexpected second checkout: %+v, %+v (local %s, upstream %s)", result, result.Checkout, local, upstream)
	}

	// Switching away with uncommitted changes that would be overwritten is
	// refused, and the changes survive.
	runGit(t, work, "switch", "main")
	if err := os.WriteFile(filepath.Join(work, "task.txt"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatalf("writing file: %v", err)
	}
	if result := checkout(t, canonical, work, "task/1"); result.Outcome != outcomeFailed || result.HeadBefore != result.HeadAfter {
		t.Fatalf("over uncommitted changes: %+v", result)
	}
	if got, _ := os.ReadFile(filepath.Join(work, "task.txt")); string(got) != "uncommitted" {
		t.Fatalf("uncommitted change lost: %q", got)
	}
	if got := runGit(t, work, "branch", "--show-current"); got != "main" {
		t.Fatalf("expected to stay on main, got %q", got)
	}
}

// Git switch exits as its post-checkout hook does, once it has switched. Git
// LFS's hook fails so where git-lfs isn't installed.
func TestRepoCheckoutWhosePostCheckoutHookFails(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"saying why", "echo 'git-lfs was not found' >&2\nexit 2", "git-lfs was not found"},
		{"saying nothing", "exit 2", "exit status 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			canonical := initCanonical(t)
			agentWork := seedSandbox(t, canonical, "task/1")
			taskSHA := commitFile(t, agentWork, "task.txt", "agent work")
			if rec := repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=task/1", bytes.NewReader(bundleFrom(t, agentWork, "task/1"))); rec.Code != http.StatusOK {
				t.Fatalf("import status %d: %s", rec.Code, rec.Body)
			}
			work := seedSandbox(t, canonical, "main")
			hook := filepath.Join(work, ".git", "hooks", "post-checkout")
			if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			// A switch git refuses never gets to its hook, and is refused.
			if err := os.WriteFile(filepath.Join(work, "task.txt"), []byte("uncommitted"), 0o644); err != nil {
				t.Fatal(err)
			}
			if result := checkout(t, canonical, work, "task/1"); result.Outcome != outcomeFailed || result.HookError != "" || !strings.Contains(result.Output, "would be overwritten") {
				t.Fatalf("over uncommitted changes: %+v", result)
			}
			if err := os.Remove(filepath.Join(work, "task.txt")); err != nil {
				t.Fatal(err)
			}

			result := checkout(t, canonical, work, "task/1")
			if result.Outcome != outcomeDone || result.HeadAfter != taskSHA || result.HookError != tc.want || !result.ReloadFiles {
				t.Fatalf("unexpected result: %+v", result)
			}
			if got := runGit(t, work, "branch", "--show-current"); got != "task/1" {
				t.Fatalf("on %q", got)
			}
			if got := runGit(t, work, "status", "--porcelain"); got != "" {
				t.Fatalf("left changes: %s", got)
			}

			// On it already, there is no switch for the hook to follow.
			if result := checkout(t, canonical, work, "task/1"); result.Outcome != outcomeUnchanged || result.HeadAfter != taskSHA || result.HookError != "" {
				t.Fatalf("on it already: %+v", result)
			}
		})
	}
}

func TestRepoCheckoutRejections(t *testing.T) {
	canonical := initCanonical(t)
	bundle := bundleFrom(t, canonical, "main")

	// What is wrong with the request starts no job.
	withWorkspaceRoot(t, t.TempDir())
	if rec := postCheckout(t.Context(), "without-a-repo", "main", bytes.NewReader(bundle), time.Minute); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 without a repo, got %d: %s", rec.Code, rec.Body)
	}
	work := seedSandbox(t, canonical, "main")
	for _, branch := range []string{"-f", "a..b", ""} {
		if rec := postCheckout(t.Context(), "invalid-branch", branch, bytes.NewReader(bundle), time.Minute); rec.Code != http.StatusBadRequest {
			t.Fatalf("branch %q: expected 400, got %d: %s", branch, rec.Code, rec.Body)
		}
	}
	for _, id := range []string{"", "short", "has%20a%20space"} {
		if rec := postCheckout(t.Context(), id, "main", bytes.NewReader(bundle), time.Minute); rec.Code != http.StatusBadRequest {
			t.Fatalf("job %q: expected 400, got %d: %s", id, rec.Code, rec.Body)
		}
	}
	for _, id := range []string{"without-a-repo", "invalid-branch"} {
		if gitJobs.get(id) != nil {
			t.Fatalf("%s started a job", id)
		}
	}

	// A branch the bundle lacks fails the job, with the workspace as it was.
	result := checkoutFrom(t, work, "elsewhere", bundle)
	if result.Outcome != outcomeFailed || !strings.HasPrefix(result.Output, "fetching bundle: ") {
		t.Fatalf("a branch missing from the bundle: %+v", result)
	}
	if got := runGit(t, work, "branch", "--show-current"); got != "main" {
		t.Fatalf("on %q", got)
	}
}

// A switch to a project branch is a checkout, so it is refused as one is
// while a merge is stopped, before anything of the bundle is fetched.
func TestRepoCheckoutRefusedDuringAMerge(t *testing.T) {
	bundle := bundleFrom(t, initCanonical(t), "main")
	work := conflictingRepo(t)
	doGitAction(t, `{"action":"merge","branch":"main"}`)

	result := checkoutFrom(t, work, "main", bundle)
	if result.Outcome != outcomeRefused || result.Reason != reasonOperationInProgress || result.ReloadFiles {
		t.Fatalf("a switch during a merge: %+v", result)
	}
	if got := runGit(t, work, "branch", "--show-current"); got != "feature" {
		t.Fatalf("on %q", got)
	}
	if got := runGit(t, work, "for-each-ref", "refs/remotes/devpad"); got != "" {
		t.Fatalf("fetched %s", got)
	}
}

// checkoutFrom switches work to branch from a bundle that may not hold it.
func checkoutFrom(t *testing.T, work, branch string, bundle []byte) gitActionResult {
	t.Helper()
	withWorkspaceRoot(t, work)
	return jobResult(t, decodeJob(t, postCheckout(t.Context(), newJobID(), branch, bytes.NewReader(bundle), time.Minute)))
}

// A project with no upstream starts from devpad's empty initial commit, and
// its project workspace is seeded on the default branch itself: a scratch
// project the user can commit to and publish from straight away.
func TestScratchProjectWorkspaceSeedsFromInitialCommit(t *testing.T) {
	canonical := initCanonical(t)
	initial := runGit(t, canonical, "rev-parse", "main")

	work := t.TempDir()
	rec := repoRequest(t, work, handleRepoSeed, http.MethodPost, "/api/repo/seed?base=main&branch=main&name=User&email=user@example.com", bytes.NewReader(bundleFrom(t, canonical, "main")))
	if rec.Code != http.StatusOK {
		t.Fatalf("seed status %d: %s", rec.Code, rec.Body)
	}
	if got := runGit(t, work, "branch", "--show-current"); got != "main" {
		t.Fatalf("expected main checked out, got %q", got)
	}
	if got := runGit(t, work, "rev-parse", "HEAD"); got != initial {
		t.Fatalf("workspace HEAD = %s, want the initial commit %s", got, initial)
	}

	runGit(t, work, "switch", "-c", "first-feature")
	sha := commitFile(t, work, "main.go", "package main")
	if rec := publishFF(t, canonical, "first-feature", bundleFrom(t, work, "first-feature")); rec.Code != http.StatusOK {
		t.Fatalf("publish status %d: %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "first-feature"); got != sha {
		t.Fatalf("canonical first-feature = %s, want %s", got, sha)
	}
}

func branchStatus(t *testing.T, work, branch string) (int, repoBranchStatus) {
	t.Helper()
	rec := repoRequest(t, work, handleRepoBranchStatus, http.MethodGet, "/api/repo/branch-status?branch="+branch, nil)
	var result repoBranchStatus
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatalf("decoding branch status: %v", err)
		}
	}
	return rec.Code, result
}

func TestRepoBranchStatusCountsAheadAndBehind(t *testing.T) {
	canonical := initCanonical(t)
	work := seedSandbox(t, canonical, "main")
	fetchBase := func(branch string) {
		t.Helper()
		rec := repoRequest(t, work, handleRepoFetchBase, http.MethodPost, "/api/repo/fetch-base?branch="+branch, bytes.NewReader(bundleFrom(t, canonical, branch)))
		if rec.Code != http.StatusOK {
			t.Fatalf("fetch-base status %d: %s", rec.Code, rec.Body)
		}
	}
	fetchBase("main")

	if code, st := branchStatus(t, work, "main"); code != http.StatusOK || st.Ahead != 0 || st.Behind != 0 || st.UpstreamSHA != st.SHA {
		t.Fatalf("fresh main: %d %+v", code, st)
	}

	// Local main gets a commit; the project's main gets two others.
	commitFile(t, work, "local.txt", "local")
	other := seedSandbox(t, canonical, "side")
	commitFile(t, other, "x.txt", "x")
	commitFile(t, other, "y.txt", "y")
	runGit(t, canonical, "fetch", other, "side:main")
	fetchBase("main")
	if code, st := branchStatus(t, work, "main"); code != http.StatusOK || st.Ahead != 1 || st.Behind != 2 {
		t.Fatalf("diverged main: %d %+v", code, st)
	}

	// A branch the project does not have counts only its own commits.
	runGit(t, work, "switch", "-c", "mine")
	commitFile(t, work, "mine.txt", "mine")
	if code, st := branchStatus(t, work, "mine"); code != http.StatusOK || st.Ahead != 2 || st.UpstreamSHA != "" {
		t.Fatalf("unpublished branch: %d %+v", code, st)
	}

	if code, _ := branchStatus(t, work, "nope"); code != http.StatusNotFound {
		t.Fatalf("expected 404 for an unknown branch, got %d", code)
	}
	if code, _ := branchStatus(t, work, "--all"); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a flag, got %d", code)
	}
}

func TestRepoImportWithALease(t *testing.T) {
	canonical := initCanonical(t)
	work := seedSandbox(t, canonical, "feature")
	first := commitFile(t, work, "a.txt", "a")
	second := commitFile(t, work, "b.txt", "b")
	if rec := publishFF(t, canonical, "feature", bundleFrom(t, work, "feature")); rec.Code != http.StatusOK {
		t.Fatalf("first publish status %d: %s", rec.Code, rec.Body)
	}
	importWith := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		return repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=feature"+query, bytes.NewReader(bundleFrom(t, work, "feature")))
	}

	// A rebase rewrites the branch.
	runGit(t, work, "reset", "--hard", first)
	rewritten := commitFile(t, work, "c.txt", "c")

	// The lease names a commit the branch isn't at: nothing moves.
	if rec := importWith("&lease=" + first); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "has moved since devpad looked at it") {
		t.Fatalf("a stale lease: %d %s", rec.Code, rec.Body)
	}
	// The bundle's branch isn't at the commit devpad was asked to publish.
	if rec := importWith("&lease=" + second + "&sha=" + second); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "look at it again") {
		t.Fatalf("another commit to publish: %d %s", rec.Code, rec.Body)
	}
	// Fast-forward only still refuses the rewrite, lease or not.
	if rec := importWith("&ffOnly=true&lease=" + second); rec.Code != http.StatusConflict {
		t.Fatalf("a lease with ffOnly: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "feature"); got != second {
		t.Fatalf("a refused import moved feature to %s", got)
	}

	// The lease and the commit are right: the branch is replaced.
	if rec := importWith("&lease=" + second + "&sha=" + rewritten); rec.Code != http.StatusOK {
		t.Fatalf("replacing: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "feature"); got != rewritten {
		t.Fatalf("canonical feature = %s, want %s", got, rewritten)
	}

	// A lease names a branch that is there: one that isn't is refused.
	runGit(t, work, "branch", "other")
	rec := repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=other&lease="+second, bytes.NewReader(bundleFrom(t, work, "other")))
	if rec.Code != http.StatusConflict {
		t.Fatalf("a lease on a new branch: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"&lease=" + second[:12], "&sha=HEAD"} {
		if rec := importWith(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if got := runGit(t, canonical, "for-each-ref", quarantineRefPrefix); got != "" {
		t.Fatalf("quarantine refs left behind: %s", got)
	}
}

// A push devpad took from the IDE leaves the branch as git push does:
// devpad/<branch> at the commit pushed, and the branch tracking it unless
// it tracks something else already.
func TestRepoPushedLeavesTheBranchAsGitPushDoes(t *testing.T) {
	canonical := initCanonical(t)
	work := seedSandbox(t, canonical, "main")
	// The devpad remote as a project workspace has it.
	runGit(t, work, "config", "remote.devpad.url", devpadRemoteURL)
	runGit(t, work, "config", "--replace-all", "remote.devpad.fetch", "+refs/heads/*:refs/remotes/devpad/*")
	pushed := func(branch, sha string) int {
		t.Helper()
		q := url.Values{"branch": {branch}, "sha": {sha}}
		return repoRequest(t, work, handleRepoPushed, http.MethodPost, "/api/repo/pushed?"+q.Encode(), nil).Code
	}
	config := func(key string) string {
		t.Helper()
		out, _ := gitIn(work, "config", "--get", key)
		return strings.TrimSpace(out)
	}

	runGit(t, work, "switch", "-c", "feature")
	sha := commitFile(t, work, "f.txt", "f")
	if code := pushed("feature", sha); code != http.StatusOK {
		t.Fatalf("pushed status %d", code)
	}
	if got := runGit(t, work, "rev-parse", "refs/remotes/devpad/feature"); got != sha {
		t.Fatalf("devpad/feature = %s, want %s", got, sha)
	}
	if remote, merge := config("branch.feature.remote"), config("branch.feature.merge"); remote != "devpad" || merge != "refs/heads/feature" {
		t.Fatalf("feature tracks %q %q, want devpad refs/heads/feature", remote, merge)
	}
	if out := runGit(t, work, "status", "--short", "--branch"); !strings.Contains(out, "feature...devpad/feature") {
		t.Fatalf("git status doesn't compare with devpad/feature:\n%s", out)
	}

	// A branch that tracks something already keeps it.
	runGit(t, work, "switch", "-c", "elsewhere")
	runGit(t, work, "config", "branch.elsewhere.remote", "origin")
	runGit(t, work, "config", "branch.elsewhere.merge", "refs/heads/elsewhere")
	other := commitFile(t, work, "e.txt", "e")
	if code := pushed("elsewhere", other); code != http.StatusOK {
		t.Fatalf("pushed status %d", code)
	}
	if got := config("branch.elsewhere.remote"); got != "origin" {
		t.Fatalf("elsewhere now tracks %q, want origin kept", got)
	}
	if got := runGit(t, work, "rev-parse", "refs/remotes/devpad/elsewhere"); got != other {
		t.Fatalf("devpad/elsewhere = %s, want %s", got, other)
	}

	// A commit the workspace doesn't have moves no ref.
	runGit(t, work, "switch", "-c", "gone")
	if code := pushed("gone", strings.Repeat("a", 40)); code != http.StatusOK {
		t.Fatalf("pushed status %d", code)
	}
	if _, err := gitIn(work, "rev-parse", "--verify", "--quiet", "refs/remotes/devpad/gone"); err == nil {
		t.Fatal("devpad/gone was made for a commit the workspace doesn't have")
	}
	if got := config("branch.gone.remote"); got != "devpad" {
		t.Fatalf("gone tracks %q, want devpad", got)
	}

	for _, tc := range []struct {
		branch, sha string
		want        int
	}{
		{"nope", sha, http.StatusNotFound},
		{"--all", sha, http.StatusBadRequest},
		{"feature", "abc123", http.StatusBadRequest},
	} {
		if code := pushed(tc.branch, tc.sha); code != tc.want {
			t.Fatalf("pushed(%q, %q) = %d, want %d", tc.branch, tc.sha, code, tc.want)
		}
	}
}
