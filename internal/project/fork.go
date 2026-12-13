package project

import (
	"context"
	"strings"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/workspace"
)

// PushBranchInput is a branch devpad pushes for a pull request.
type PushBranchInput struct {
	Branch string
	// SHA is the commit the branch must be at, which is what is pushed.
	SHA string
	// Fork is the project's fork to push to, as the forge service named it
	// after checking it; empty pushes to the upstream itself.
	Fork string
	// Lease, where set, is the commit devpad last pushed or read the
	// branch at there, which the push replaces, as after a rebase, only
	// while the branch is still at it there.
	Lease string
}

func (s *service) SetFork(ctx context.Context, userID, projectID int64, upstream, fork string) (*Project, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if fork != "" && p.UpstreamURL == "" {
		return nil, ErrNoUpstream
	}
	set, err := s.repo.SetFork(ctx, p.ID, upstream, fork)
	if err != nil {
		return nil, err
	}
	if !set {
		return nil, ErrUpstreamChanged
	}
	return s.Get(ctx, userID, projectID)
}

// PushBranch pushes a branch to the project's fork, or to the upstream, so
// a pull request can be opened from it. Only a branch that isn't protected
// goes, and only at the commit the caller names, which the repo checks it
// is still at. Without a lease the push never forces, so a branch that has
// other commits there is refused; with one it replaces the branch there
// only while it is still at the lease, so commits someone pushed there
// since devpad last pushed or read it are never lost.
func (s *service) PushBranch(ctx context.Context, userID, projectID int64, in PushBranchInput) (*agent.RepoBranch, error) {
	if !IsCommitHash(in.SHA) {
		return nil, invalid("sha must be a full commit hash")
	}
	if in.Lease != "" && !IsCommitHash(in.Lease) {
		return nil, invalid("lease must be a full commit hash")
	}
	p, url, err := s.pullBranchRemote(ctx, userID, projectID, in.Branch, in.Fork)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := s.writeUpstreamKeys(ctx, c, p); err != nil {
		return nil, err
	}
	// The repo's refusals, such as a branch that moved or has other
	// commits where it goes, say what happened as they are.
	return c.RepoPushBranch(ctx, p.UpstreamURL, agent.RepoPushBranchRequest{Branch: in.Branch, SHA: in.SHA, URL: url, Lease: in.Lease})
}

// FetchBranchInput is a pull request's branch devpad reads where it pushed
// it.
type FetchBranchInput struct {
	Branch string
	// Fork is the project's fork the branch was pushed to, as the forge
	// service named it; empty reads the upstream itself.
	Fork string
}

// FetchBranch reads a branch that isn't protected from the project's fork,
// or from its upstream, where devpad pushed it for a pull request: it
// brings the branch's commits there into the canonical repo, moving none of
// its branches, and returns the commit the branch is at there, with an
// empty SHA where the branch isn't there. It uses the user's SSH key, so
// only the user's own request reads one.
func (s *service) FetchBranch(ctx context.Context, userID, projectID int64, in FetchBranchInput) (*agent.RepoBranch, error) {
	p, url, err := s.pullBranchRemote(ctx, userID, projectID, in.Branch, in.Fork)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := s.writeUpstreamKeys(ctx, c, p); err != nil {
		return nil, err
	}
	return c.RepoFetchBranch(ctx, p.UpstreamURL, agent.RepoFetchBranchRequest{Branch: in.Branch, URL: url})
}

// pullBranchRemote checks that a pull request's branch can be pushed to or
// read from the project's fork, or its upstream where fork is empty, and
// returns the project and the fork's SSH URL, empty for the upstream.
func (s *service) pullBranchRemote(ctx context.Context, userID, projectID int64, branch, fork string) (*Project, string, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, "", err
	}
	if p.UpstreamURL == "" {
		return nil, "", ErrNoUpstream
	}
	if !validBranchName(branch) {
		return nil, "", invalid("invalid branch name")
	}
	if p.IsProtected(branch) {
		return nil, "", invalid("%s is a protected branch, which no pull request pushes", branch)
	}
	if !strings.EqualFold(fork, p.ForkPath) {
		return nil, "", invalid("the project's fork changed meanwhile; try again")
	}
	url := ""
	if p.ForkPath != "" {
		if url, err = forge.PushURL(p.UpstreamURL, p.ForkPath); err != nil {
			return nil, "", invalid("devpad can't reach the fork %s: %v", p.ForkPath, err)
		}
	}
	return p, url, nil
}

// FastForwardInput moves Branch from From to To, a commit devpad brought
// into the canonical repo that descends from it.
type FastForwardInput struct {
	Branch string
	From   string
	To     string
}

// FastForwardBranch moves a branch that isn't protected forward in the
// canonical repo, from the commit it must be at to a later one the repo
// has, as to commits a pull request's maintainers pushed to its branch,
// which FetchBranch brought in. Branch listeners aren't told: its caller,
// the merge request service, moves the merge request from the branch
// itself, and a task's next round catches its sandbox up (CatchUpSandbox).
func (s *service) FastForwardBranch(ctx context.Context, userID, projectID int64, in FastForwardInput) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validBranchName(in.Branch) {
		return nil, invalid("invalid branch name")
	}
	if p.IsProtected(in.Branch) {
		return nil, ErrProtectedBranch
	}
	if !IsCommitHash(in.From) || !IsCommitHash(in.To) {
		return nil, invalid("from and to must be full commit hashes")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoFastForward(ctx, agent.RepoFastForwardRequest{Branch: in.Branch, From: in.From, To: in.To})
}

// CatchUpSandbox brings a task sandbox's branch, as the canonical repo has
// it, into the sandbox, and fast-forwards the sandbox's checkout to it
// where it has nothing the canonical branch lacks, so its agent builds on
// commits that came to the branch without it. The answer comes from the
// sandbox, so it is only fit for telling the sandbox's agent, and for
// deciding what the agent's own round may do to its branch, which the
// agent could steer anyway (task.Task.CaughtUpSHA).
func (s *service) CatchUpSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoCatchUp, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	ws, err := s.getSandbox(ctx, userID, p, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Kind != workspace.KindTask || ws.Branch == "" || p.IsProtected(ws.Branch) {
		return nil, invalid("only a task sandbox catches up with its branch")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	bundle, err := c.RepoBundle(ctx, ws.Branch)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	return s.workspaces.CatchUpSandbox(ctx, userID, ws.ID, bundle)
}
