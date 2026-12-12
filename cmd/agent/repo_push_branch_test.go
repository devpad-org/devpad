package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// pushBranchRig is a canonical repo with an upstream, a fork of it, and a
// branch task/1 a commit past main.
type pushBranchRig struct {
	upstream, fork, canonical, task string
}

func newPushBranchRig(t *testing.T) *pushBranchRig {
	t.Helper()
	upstream := t.TempDir()
	runGit(t, upstream, "init", "--quiet", "--bare", "--initial-branch=main")
	seed := t.TempDir()
	runGit(t, seed, "clone", "--quiet", upstream, ".")
	commitFile(t, seed, "README.md", "hello")
	runGit(t, seed, "push", "--quiet", "origin", "HEAD:main")
	fork := t.TempDir()
	runGit(t, fork, "clone", "--quiet", "--bare", upstream, ".")

	canonical := t.TempDir()
	if rec := repoRequest(t, canonical, handleRepoInit, http.MethodPost, "/api/repo/init", strings.NewReader(`{"defaultBranch":"main","upstreamUrl":"`+upstream+`"}`)); rec.Code != http.StatusOK {
		t.Fatalf("init: %d %s", rec.Code, rec.Body)
	}
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", canonical, ".")
	task := commitFile(t, clone, "fix.txt", "fixed")
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:task/1")
	return &pushBranchRig{upstream: upstream, fork: fork, canonical: canonical, task: task}
}

func (r *pushBranchRig) push(t *testing.T, branch, sha, url string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"branch": branch, "sha": sha, "url": url})
	rec := upstreamRequest(t, r.canonical, handleRepoPushBranch, http.MethodPost, "/api/repo/push-branch", strings.NewReader(string(body)))
	return rec.Code, rec.Body.String()
}

// allowLocalPushes lets the handler push to a local repo, as a test's fork.
func allowLocalPushes(t *testing.T) {
	t.Helper()
	pushURLAllowed = func(string) bool { return true }
	t.Cleanup(func() { pushURLAllowed = validPushURL })
}

func TestRepoPushBranchToTheFork(t *testing.T) {
	rig := newPushBranchRig(t)
	allowLocalPushes(t)

	if code, body := rig.push(t, "task/1", rig.task, rig.fork); code != http.StatusOK || !strings.Contains(body, rig.task) {
		t.Fatalf("push: %d %s", code, body)
	}
	if got := runGit(t, rig.fork, "rev-parse", "task/1"); got != rig.task {
		t.Fatalf("fork's task/1 = %s, want %s", got, rig.task)
	}
	// Only the fork: the upstream, and devpad's record of it, are as they were.
	if out := runGit(t, rig.upstream, "branch", "--list", "task/1"); out != "" {
		t.Fatalf("the upstream got the branch: %q", out)
	}
	if out := runGit(t, rig.canonical, "for-each-ref", upstreamRefPrefix+"task/1"); out != "" {
		t.Fatalf("recorded the fork's branch as the upstream's: %q", out)
	}
	// Pushing it again is nothing new.
	if code, body := rig.push(t, "task/1", rig.task, rig.fork); code != http.StatusOK {
		t.Fatalf("again: %d %s", code, body)
	}

	// Someone pushes to the fork's branch; devpad never pushes over it.
	other := t.TempDir()
	runGit(t, other, "clone", "--quiet", "--branch", "task/1", rig.fork, ".")
	commitFile(t, other, "theirs.txt", "theirs")
	runGit(t, other, "push", "--quiet", "origin", "HEAD:task/1")
	theirs := runGit(t, rig.fork, "rev-parse", "task/1")
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", "--branch", "task/1", rig.canonical, ".")
	next := commitFile(t, clone, "more.txt", "more")
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:task/1")
	code, body := rig.push(t, "task/1", next, rig.fork)
	if code != http.StatusConflict || !strings.Contains(body, "task/1 on the fork has commits devpad's task/1 lacks") {
		t.Fatalf("diverged: %d %s", code, body)
	}
	if got := runGit(t, rig.fork, "rev-parse", "task/1"); got != theirs {
		t.Fatal("pushed over the fork's commits")
	}
}

func TestRepoPushBranchToTheUpstream(t *testing.T) {
	rig := newPushBranchRig(t)

	if code, body := rig.push(t, "task/1", rig.task, ""); code != http.StatusOK {
		t.Fatalf("push: %d %s", code, body)
	}
	if got := runGit(t, rig.upstream, "rev-parse", "task/1"); got != rig.task {
		t.Fatalf("upstream's task/1 = %s, want %s", got, rig.task)
	}
	if got := runGit(t, rig.canonical, "rev-parse", upstreamRefPrefix+"task/1"); got != rig.task {
		t.Fatalf("recorded %s for the upstream's task/1", got)
	}

	// An origin other than the one devpad expects is never pushed to.
	rec := repoRequest(t, rig.canonical, handleRepoPushBranch, http.MethodPost, "/api/repo/push-branch",
		strings.NewReader(`{"branch":"task/1","sha":"`+rig.task+`"}`))
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("without the upstream named: %d %s", rec.Code, rec.Body)
	}
}

func TestRepoPushBranchRefusals(t *testing.T) {
	rig := newPushBranchRig(t)
	main := runGit(t, rig.canonical, "rev-parse", "main")
	for _, tt := range []struct {
		name, branch, sha, url string
		want                   int
	}{
		{"a branch that moved", "task/1", main, "", http.StatusConflict},
		{"an abbreviated commit", "task/1", rig.task[:12], "", http.StatusBadRequest},
		{"no such branch", "task/2", rig.task, "", http.StatusNotFound},
		{"an option for a branch", "--all", rig.task, "", http.StatusBadRequest},
		{"a local path", "task/1", rig.task, rig.fork, http.StatusBadRequest},
		{"an option for a URL", "task/1", rig.task, "-oProxyCommand=x", http.StatusBadRequest},
		{"another transport", "task/1", rig.task, "ext::sh -c x", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if code, body := rig.push(t, tt.branch, tt.sha, tt.url); code != tt.want {
				t.Fatalf("got %d %s, want %d", code, body, tt.want)
			}
		})
	}
	if out := runGit(t, rig.upstream, "branch", "--list", "task/1"); out != "" {
		t.Fatalf("a refused push reached the upstream: %q", out)
	}
}

func TestValidPushURL(t *testing.T) {
	for u, want := range map[string]bool{
		"git@github.com:me/widget.git":               true,
		"ssh://git@ssh.github.com:443/me/widget.git": true,
		"git@gitlab.com:me/tools/widget.git":         true,
		"/srv/git/widget.git":                        false,
		"https://github.com/me/widget.git":           false,
		"-oProxyCommand=x@y:z":                       false,
		"ext::ssh -oProxyCommand=x":                  false,
		"git@github.com:me/widget.git\n":             false,
		"git@github.com:":                            false,
		"ssh://":                                     false,
		"dir/git@host:path":                          false,
	} {
		if got := validPushURL(u); got != want {
			t.Errorf("validPushURL(%q) = %v, want %v", u, got, want)
		}
	}
}
