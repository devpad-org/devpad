package workspace

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

// GitActionRequest aliases the agent request model so handlers and services
// share the same wire shape without duplicating fields.
type GitActionRequest = agent.GitActionRequest

func (s *service) GitStatus(ctx context.Context, userID, workspaceID int64) (*agent.GitStatus, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitStatus(ctx)
}

func (s *service) GitLog(ctx context.Context, userID, workspaceID int64, count int, opts agent.GitLogOptions) ([]agent.GitCommit, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitLog(ctx, count, opts)
}

func (s *service) GitCommitFiles(ctx context.Context, userID, workspaceID int64, commit string) ([]agent.GitCommitFile, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitCommitFiles(ctx, commit)
}

func (s *service) GitCommitFileDiff(ctx context.Context, userID, workspaceID int64, commit, path, oldPath string) (*agent.GitFileDiff, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitCommitFileDiff(ctx, commit, path, oldPath)
}

func (s *service) GitFileDiff(ctx context.Context, userID, workspaceID int64, path string, staged bool) (*agent.GitFileDiff, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitFileDiff(ctx, path, staged)
}

func (s *service) GitBranches(ctx context.Context, userID, workspaceID int64) (*agent.GitBranches, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitBranches(ctx)
}

func (s *service) GitDiff(ctx context.Context, userID, workspaceID int64, path string, staged bool) (string, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return "", err
	}
	return c.GitDiff(ctx, path, staged)
}

func (s *service) GitRemotes(ctx context.Context, userID, workspaceID int64) ([]agent.GitRemote, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.GitRemotes(ctx)
}

// Git actions run as jobs in the workspace's agent, which keeps each one and
// what it came to: the request that starts one needn't last as long as git
// does, and a caller that got no answer reads the job by the ID it chose.

// outdated turns the agent client's refusal of an agent from before jobs
// into the workspace's.
func outdated(err error) error {
	if errors.Is(err, agent.ErrAgentOutdated) {
		return ErrAgentOutdated
	}
	return err
}

// StartGitJob starts a git action in a workspace as the job id, and returns
// the job, once it has ended if that is within wait. If ctx ends first, the
// job runs on.
func (s *service) StartGitJob(ctx context.Context, userID, workspaceID int64, id string, req GitActionRequest, wait time.Duration) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer s.GitJobStarting(workspaceID, id)()
	job, err := c.StartGitJob(ctx, id, req, wait)
	return job, outdated(err)
}

// GitJob reads a workspace's job id, first waiting up to wait for it to
// end. One the agent doesn't have, but that devpad is still starting, as
// while a project branch's bundle is on its way, is answered as starting.
func (s *service) GitJob(ctx context.Context, userID, workspaceID int64, id string, wait time.Duration) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	job, err := c.GitJob(ctx, id, wait)
	started := s.gitJobStarted(workspaceID, id)
	if started == nil || !noSuchGitJob(err) {
		return job, err
	}
	timer := time.NewTimer(min(max(wait, 0), agent.MaxGitJobWait))
	defer timer.Stop()
	select {
	case <-started:
	case <-timer.C:
		return &agent.GitJob{ID: id, State: agent.GitJobStarting}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Started, or given up: the agent now says which.
	return c.GitJob(ctx, id, 0)
}

// noSuchGitJob reports whether err is the agent saying it has no such job.
func noSuchGitJob(err error) bool {
	var agentErr *agent.AgentError
	return errors.As(err, &agentErr) && agentErr.StatusCode == http.StatusNotFound
}

// StopGitJob asks a workspace's job id to stop.
func (s *service) StopGitJob(ctx context.Context, userID, workspaceID int64, id string) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return c.StopGitJob(ctx, id)
}

type gitJobKey struct {
	workspaceID int64
	id          string
}

// GitJobStarting notes that devpad is about to start the job id in a
// workspace, until the returned done is called, so that a caller asking for
// the job meanwhile isn't told there is none. It is for what takes time
// before the agent has the job: making a project branch's bundle and
// sending it.
func (s *service) GitJobStarting(workspaceID int64, id string) (done func()) {
	key := gitJobKey{workspaceID, id}
	s.gitJobsMu.Lock()
	defer s.gitJobsMu.Unlock()
	if s.gitJobsStarting == nil {
		s.gitJobsStarting = map[gitJobKey]*startingGitJob{}
	}
	starting := s.gitJobsStarting[key]
	if starting == nil {
		starting = &startingGitJob{done: make(chan struct{})}
		s.gitJobsStarting[key] = starting
	}
	starting.count++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.gitJobsMu.Lock()
			defer s.gitJobsMu.Unlock()
			if starting.count--; starting.count == 0 {
				delete(s.gitJobsStarting, key)
				close(starting.done)
			}
		})
	}
}

// startingGitJob is a job devpad is starting, by as many callers as count.
type startingGitJob struct {
	count int
	done  chan struct{}
}

// gitJobStarted returns a channel closed once devpad is done starting the
// job id, or nil if it isn't starting it.
func (s *service) gitJobStarted(workspaceID int64, id string) <-chan struct{} {
	s.gitJobsMu.Lock()
	defer s.gitJobsMu.Unlock()
	if starting := s.gitJobsStarting[gitJobKey{workspaceID, id}]; starting != nil {
		return starting.done
	}
	return nil
}
