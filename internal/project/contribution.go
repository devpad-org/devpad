package project

import (
	"context"
	"fmt"
	"time"

	"github.com/devpad-org/devpad/internal/forge"
)

// Contribution projects. A project whose changes land through pull
// requests (Project.LandsThroughPullRequests) contributes to an upstream it
// doesn't merge into itself: each merge request ends in a pull request,
// which the upstream's maintainers merge, and the project's protected
// branches move only by syncing from the upstream. Project.MergesLocally is
// the one rule each merge path, automatic merge and push asks.

// UpstreamSyncError is a sync from the upstream that a task's start waited
// for, which failed, or was still running when the wait ended. The task
// doesn't start: the user tries again, or starts it from its base as last
// synced, which StartInput.WithoutSync asks for.
type UpstreamSyncError struct {
	// Running says the sync was still running.
	Running bool
	// Reason says why it failed, as the user sees it.
	Reason string
}

func (e *UpstreamSyncError) Error() string {
	if e.Running {
		return "devpad is still syncing from the upstream"
	}
	return fmt.Sprintf("devpad couldn't sync from the upstream: %s", e.Reason)
}

// opensPullRequests reports whether pull requests can open on upstream: it
// names a repository on a forge devpad works with.
func opensPullRequests(upstream string) bool {
	return upstream != "" && forge.OnKnownHost(upstream)
}

// pullRequestHosts names the hosts opensPullRequests takes, for refusals.
const pullRequestHosts = "github.com or gitlab.com"

// SetLandsThroughPullRequests records the setting under the project's
// branch lock, which SetBranches takes too, so a branch can't be ticked to
// merge automatically as it turns on, then tells the settings listeners,
// which decide again on approvals waiting to merge, once it is released.
func (s *service) SetLandsThroughPullRequests(ctx context.Context, userID, projectID int64, on bool) (*Project, error) {
	before, after, err := s.setLandsThroughPullRequests(ctx, userID, projectID, on)
	if err != nil {
		return nil, err
	}
	if before != nil {
		s.settingsChanged(ctx, before, after)
	}
	return after, nil
}

// setLandsThroughPullRequests is SetLandsThroughPullRequests' work under
// the branch lock. before is nil when the setting was already as asked.
func (s *service) setLandsThroughPullRequests(ctx context.Context, userID, projectID int64, on bool) (before, after *Project, err error) {
	unlock := s.lockBranches(projectID)
	defer unlock()
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, nil, err
	}
	if p.LandsThroughPullRequests == on {
		return nil, p, nil
	}
	if on && !opensPullRequests(p.UpstreamURL) {
		return nil, nil, invalid("changes land through pull requests only in a project whose upstream is on %s", pullRequestHosts)
	}
	if err := s.repo.SetLandsThroughPullRequests(ctx, p.ID, on); err != nil {
		return nil, nil, err
	}
	was := *p
	p.LandsThroughPullRequests = on
	if on {
		p.AutoMergeBranches = []string{}
	}
	return &was, p, nil
}

func (s *service) MoveUpstream(ctx context.Context, userID, projectID int64, from, upstreamURL, fork string) (*Project, error) {
	p, err := s.setUpstream(ctx, userID, projectID, upstreamURL, &upstreamMove{from: from, fork: fork})
	if err != nil {
		return nil, err
	}
	// The user asked for this, so the sync may use their key.
	s.startUpstreamSync(p, 0, false)
	return p, nil
}

// SyncBeforeTask reuses a sync under upstreamStaleAfter old, as git fetch
// devpad does, but not one that failed, so trying the start again syncs
// again.
func (s *service) SyncBeforeTask(ctx context.Context, userID, projectID int64, wait time.Duration) error {
	p, err := s.upstreamProject(ctx, userID, projectID)
	if err != nil {
		return err
	}
	run := s.startUpstreamSync(p, upstreamStaleAfter, false)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-run.done:
	case <-timer.C:
		return &UpstreamSyncError{Running: true}
	case <-ctx.Done():
		return ctx.Err()
	}
	if run.err != nil {
		return &UpstreamSyncError{Reason: upstreamErrorText(run.err)}
	}
	return nil
}
