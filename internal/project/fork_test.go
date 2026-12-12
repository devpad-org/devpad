package project

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/agent"
)

func TestPushBranchGoesToTheForkOrTheUpstream(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	const upstream = "git@github.com:acme/widget.git"
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: upstream})
	sha := strings.Repeat("a", 40)

	if _, err := e.svc.SetFork(ctx, e.userID, p.ID, upstream, "me/widget"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PushBranch(ctx, e.userID, p.ID, PushBranchInput{Branch: "task/1", SHA: sha, Fork: "me/widget"}); err != nil {
		t.Fatalf("push to the fork: %v", err)
	}
	// The fork is reached over SSH on the upstream's host, whatever form
	// the upstream's own URL takes.
	want := agent.RepoPushBranchRequest{Branch: "task/1", SHA: sha, URL: "git@github.com:me/widget.git"}
	if len(e.repoAgent.branchPushes) != 1 || e.repoAgent.branchPushes[0] != want {
		t.Fatalf("pushed %+v", e.repoAgent.branchPushes)
	}

	for name, in := range map[string]PushBranchInput{
		"another fork":         {Branch: "task/1", SHA: sha, Fork: "me/other"},
		"the upstream instead": {Branch: "task/1", SHA: sha},
		"a protected branch":   {Branch: "main", SHA: sha, Fork: "me/widget"},
		"a short commit":       {Branch: "task/1", SHA: "abc", Fork: "me/widget"},
		"an option":            {Branch: "--all", SHA: sha, Fork: "me/widget"},
	} {
		if _, err := e.svc.PushBranch(ctx, e.userID, p.ID, in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if len(e.repoAgent.branchPushes) != 1 {
		t.Fatalf("a refused push reached the repo: %+v", e.repoAgent.branchPushes)
	}

	// Without a fork, to the upstream, which the repo checks is its origin.
	if _, err := e.svc.SetFork(ctx, e.userID, p.ID, upstream, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PushBranch(ctx, e.userID, p.ID, PushBranchInput{Branch: "task/1", SHA: sha}); err != nil {
		t.Fatalf("push to the upstream: %v", err)
	}
	if got := e.repoAgent.branchPushes[1]; got.URL != "" {
		t.Fatalf("pushed %+v", got)
	}

	// The repo's refusal, as a branch with other commits there, says what
	// happened as it is.
	e.repoAgent.pushErr, e.repoAgent.pushStatus = "task/1 on the upstream has commits devpad's task/1 lacks", http.StatusConflict
	_, err := e.svc.PushBranch(ctx, e.userID, p.ID, PushBranchInput{Branch: "task/1", SHA: sha})
	var agentErr *agent.AgentError
	if !errors.As(err, &agentErr) || agentErr.StatusCode != http.StatusConflict || !strings.Contains(agentErr.Message, "lacks") {
		t.Fatalf("got %v", err)
	}

	local := e.createProject(t, CreateInput{Name: "local"})
	if _, err := e.svc.PushBranch(ctx, e.userID, local.ID, PushBranchInput{Branch: "task/1", SHA: sha}); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("without an upstream: %v", err)
	}
}

func TestTheForkFollowsTheUpstream(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	const upstream = "git@github.com:acme/widget.git"
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: upstream})

	// A fork checked against an upstream the project no longer has.
	if _, err := e.svc.SetFork(ctx, e.userID, p.ID, "git@github.com:acme/old.git", "me/widget"); !errors.Is(err, ErrUpstreamChanged) {
		t.Fatalf("stale upstream: %v", err)
	}
	if _, err := e.svc.SetFork(ctx, e.userID, p.ID, upstream, "me/widget"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetFork(ctx, e.userID+1, p.ID, upstream, ""); !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user: %v", err)
	}

	// The same repository written another way keeps it.
	got, err := e.svc.SetUpstream(ctx, e.userID, p.ID, "https://github.com/acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	if got.ForkPath != "me/widget" {
		t.Fatalf("the same upstream lost the fork: %q", got.ForkPath)
	}
	// Another repository forgets it: it's no fork of that one.
	if got, err = e.svc.SetUpstream(ctx, e.userID, p.ID, "https://github.com/acme/gadget"); err != nil {
		t.Fatal(err)
	}
	if got.ForkPath != "" {
		t.Fatalf("another upstream kept the fork %q", got.ForkPath)
	}
}
