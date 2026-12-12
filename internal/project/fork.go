package project

import (
	"context"
	"strings"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/forge"
)

// PushBranchInput is a branch devpad pushes for a pull request.
type PushBranchInput struct {
	Branch string
	// SHA is the commit the branch must be at, which is what is pushed.
	SHA string
	// Fork is the project's fork to push to, as the forge service named it
	// after checking it; empty pushes to the upstream itself.
	Fork string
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
// is still at; the push never forces, so a branch that has other commits
// there is refused.
func (s *service) PushBranch(ctx context.Context, userID, projectID int64, in PushBranchInput) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if p.UpstreamURL == "" {
		return nil, ErrNoUpstream
	}
	if !validBranchName(in.Branch) {
		return nil, invalid("invalid branch name")
	}
	if p.IsProtected(in.Branch) {
		return nil, invalid("%s is a protected branch, which no pull request pushes", in.Branch)
	}
	if !IsCommitHash(in.SHA) {
		return nil, invalid("sha must be a full commit hash")
	}
	if !strings.EqualFold(in.Fork, p.ForkPath) {
		return nil, invalid("the project's fork changed meanwhile; try again")
	}
	url := ""
	if p.ForkPath != "" {
		if url, err = forge.PushURL(p.UpstreamURL, p.ForkPath); err != nil {
			return nil, invalid("devpad can't push to the fork %s: %v", p.ForkPath, err)
		}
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
	return c.RepoPushBranch(ctx, p.UpstreamURL, agent.RepoPushBranchRequest{Branch: in.Branch, SHA: in.SHA, URL: url})
}
