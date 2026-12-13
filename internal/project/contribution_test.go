package project

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

// A contribution project merges nothing locally: not a merge request, not
// automatically, and it pushes no protected branch upstream. Turning it on
// drops the branches it merged into automatically and tells the settings
// listeners, once the branch lock is free; turning it off lets merges in
// again.
func TestContributionProjectsNeverMergeLocally(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	const upstream = "git@github.com:acme/widget.git"
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: upstream})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}}
	list := func(b ...string) *[]string { return &b }
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{ProtectedBranches: []string{"develop"}, AutoMergeBranches: list("develop")}); err != nil {
		t.Fatal(err)
	}
	l := &recordingSettingsListener{svc: e.svc}
	e.svc.AddSettingsListener(l)

	got, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := e.svc.Get(ctx, e.userID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []*Project{got, stored} {
		if !q.LandsThroughPullRequests || q.MergesLocally() || len(q.AutoMergeBranches) != 0 || q.AutoMerges("develop") {
			t.Fatalf("turned on: %+v", q)
		}
	}
	told := l.told()
	if len(told) != 1 || told[0][0].LandsThroughPullRequests || strings.Join(told[0][0].AutoMergeBranches, ",") != "develop" || !told[0][1].LandsThroughPullRequests {
		t.Fatalf("told %+v", told)
	}
	// Asking again changes nothing, and tells nobody.
	if _, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if n := len(l.told()); n != 1 {
		t.Fatalf("an unchanged setting was told: %d", n)
	}

	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1", Target: "develop"}); !errors.Is(err, ErrNoLocalMerges) {
		t.Fatalf("merge: %v", err)
	}
	if _, err := e.svc.Push(ctx, e.userID, p.ID, "main"); !errors.Is(err, ErrNoLocalMerges) {
		t.Fatalf("push: %v", err)
	}
	if len(e.repoAgent.merges) != 0 || len(e.repoAgent.pushed) != 0 {
		t.Fatalf("refused work reached the repo: merges %+v, pushes %v", e.repoAgent.merges, e.repoAgent.pushed)
	}
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{ProtectedBranches: []string{"develop"}, AutoMergeBranches: list("develop")}); !errors.Is(err, ErrNoLocalMerges) {
		t.Fatalf("ticking a branch to merge automatically: %v", err)
	}
	// Branches that leave the ticks alone save as ever.
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{ProtectedBranches: []string{"develop"}, PipelineBranches: list("develop")}); err != nil {
		t.Fatalf("set branches: %v", err)
	}

	if got, err = e.svc.SetLandsThroughPullRequests(ctx, e.userID, p.ID, false); err != nil || !got.MergesLocally() {
		t.Fatalf("turning it off: %+v, %v", got, err)
	}
	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1", Target: "develop"}); err != nil {
		t.Fatalf("merge once it's off: %v", err)
	}
}

// Changes land through pull requests only where pull requests can open: on
// an upstream on a forge devpad works with, which the project then keeps.
func TestContributionNeedsAnUpstreamOnAKnownForge(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()

	local := e.createProject(t, CreateInput{Name: "local"})
	if _, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID, local.ID, true); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("without an upstream: %v", err)
	}
	elsewhere := e.createProject(t, CreateInput{Name: "elsewhere", UpstreamURL: "git@git.example.com:acme/widget.git"})
	if _, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID, elsewhere.ID, true); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("on another host: %v", err)
	}

	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: "git@github.com:acme/widget.git"})
	if _, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID+1, p.ID, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another user: %v", err)
	}
	if _, err := e.svc.SetLandsThroughPullRequests(ctx, e.userID, p.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"", "git@git.example.com:acme/widget.git"} {
		if _, err := e.svc.SetUpstream(ctx, e.userID, p.ID, url); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("moving to %q: %v", url, err)
		}
	}
	got, err := e.svc.SetUpstream(ctx, e.userID, p.ID, "https://gitlab.com/acme/widget.git")
	if err != nil || got.UpstreamURL != "https://gitlab.com/acme/widget.git" {
		t.Fatalf("moving to another forge: %+v, %v", got, err)
	}
}

// Moving the upstream to the fork's parent keeps the old upstream as the
// fork, in one change that the upstream must not have moved before, and
// syncs from the new upstream.
func TestMoveUpstreamToTheForksParent(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	const fork, parent = "git@github.com:me/widget.git", "git@github.com:acme/widget.git"
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: fork})
	hook := &fakeUpstreamHook{}
	e.svc.SetUpstreamHook(hook)
	pointed := len(e.repoAgent.setUpstreams)

	if _, err := e.svc.MoveUpstream(ctx, e.userID, p.ID, "git@github.com:me/other.git", parent, "me/widget"); !errors.Is(err, ErrUpstreamChanged) {
		t.Fatalf("from an upstream the project doesn't have: %v", err)
	}
	if len(e.repoAgent.setUpstreams) != pointed || e.upstreamFetchCount() != 0 {
		t.Fatalf("a refused move reached the repo: %v, %d fetches", e.repoAgent.setUpstreams, e.upstreamFetchCount())
	}

	got, err := e.svc.MoveUpstream(ctx, e.userID, p.ID, fork, parent, "me/widget")
	if err != nil {
		t.Fatal(err)
	}
	if got.UpstreamURL != parent || got.ForkPath != "me/widget" || got.UpstreamVersion != p.UpstreamVersion+1 {
		t.Fatalf("moved to %+v", got)
	}
	if last := e.repoAgent.setUpstreams[len(e.repoAgent.setUpstreams)-1]; last != parent {
		t.Fatalf("the repo points at %q", last)
	}
	if changes := hook.changes(); len(changes) != 1 || changes[0] != p.ID {
		t.Fatalf("hook told %v", changes)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.upstreamFetchCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := e.upstreamFetchCount(); n != 1 {
		t.Fatalf("expected a sync from the new upstream, got %d fetches", n)
	}
}

// A task's start waits for a sync it can reuse or starts one, and says when
// it failed, or was still running when the wait ended. A failed sync isn't
// reused, so trying again syncs again.
func TestSyncBeforeTask(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: "git@github.com:acme/widget.git"})

	if err := e.svc.SyncBeforeTask(ctx, e.userID, p.ID, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncBeforeTask(ctx, e.userID, p.ID, time.Second); err != nil || e.upstreamFetchCount() != 1 {
		t.Fatalf("a recent sync wasn't reused: %v, %d fetches", err, e.upstreamFetchCount())
	}

	e.svc.mu.Lock()
	e.svc.upstreamSyncs[p.ID].at = time.Now().Add(-2 * upstreamStaleAfter)
	e.svc.mu.Unlock()
	e.repoAgent.mu.Lock()
	e.repoAgent.upstreamErr = "fetching from upstream: Permission denied (publickey)"
	e.repoAgent.mu.Unlock()
	err := e.svc.SyncBeforeTask(ctx, e.userID, p.ID, time.Second)
	var syncErr *UpstreamSyncError
	if !errors.As(err, &syncErr) || syncErr.Running || !strings.Contains(syncErr.Reason, "Permission denied") {
		t.Fatalf("a failed sync: %v", err)
	}

	gate := make(chan struct{})
	e.repoAgent.mu.Lock()
	e.repoAgent.upstreamErr, e.repoAgent.fetchGate = "", gate
	e.repoAgent.mu.Unlock()
	err = e.svc.SyncBeforeTask(ctx, e.userID, p.ID, 10*time.Millisecond)
	if !errors.As(err, &syncErr) || !syncErr.Running {
		t.Fatalf("a sync still running: %v", err)
	}
	if n := e.upstreamFetchCount(); n != 3 {
		t.Fatalf("expected the failed sync tried again, got %d fetches", n)
	}
	close(gate)
	if err := e.svc.SyncBeforeTask(ctx, e.userID, p.ID, 5*time.Second); err != nil {
		t.Fatalf("the sync that was running: %v", err)
	}

	local := e.createProject(t, CreateInput{Name: "local"})
	if err := e.svc.SyncBeforeTask(ctx, e.userID, local.ID, time.Second); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("without an upstream: %v", err)
	}
}
