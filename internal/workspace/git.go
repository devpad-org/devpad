package workspace

import (
	"context"
	"errors"
	"fmt"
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

// ErrGitJobStopped refuses the start of a git job that was asked to stop
// while devpad was still starting it, before the workspace's agent had it:
// nothing ran.
var ErrGitJobStopped = errors.New("it was stopped before it began")

// GitJobStoppedText is what a handler says of ErrGitJobStopped, in the
// agent's words for a job stopped before git ran, with the reason
// GitJobStoppedReason.
const (
	GitJobStoppedText   = "It was stopped before it began."
	GitJobStoppedReason = "cancelled"
)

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
// job runs on. One asked to stop before the agent had it is refused with
// ErrGitJobStopped.
func (s *service) StartGitJob(ctx context.Context, userID, workspaceID int64, id string, req GitActionRequest, wait time.Duration) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	ctx, started := s.GitJobStarting(ctx, workspaceID, id)
	defer started()
	job, err := c.StartGitJob(ctx, id, req, wait)
	if err != nil {
		return startedOrStopped(ctx, c, id, err)
	}
	return job, nil
}

const (
	// gitJobReadTimeout bounds the reading of a job whose start was given
	// up.
	gitJobReadTimeout = 10 * time.Second
	// gitJobGiveUpTimeout bounds a stop that gave up a start: the start's
	// end, which reads the job, and the stop sent after it.
	gitJobGiveUpTimeout = 2 * gitJobReadTimeout
)

// startedOrStopped is what a start that failed with err came to. Where the
// job was asked to stop while devpad was starting it, which ended ctx, its
// start's (GitJobStarting), that is the job, if the agent has it all the
// same, as where the stop came just as it started: the stop then stops it,
// and its caller follows it to its end. Else nothing ran, which is
// ErrGitJobStopped.
func startedOrStopped(ctx context.Context, c *agent.Client, id string, err error) (*agent.GitJob, error) {
	if !GitJobStartStopped(ctx) {
		return nil, outdated(err)
	}
	// The start has ended, and its context with it: this only reads what it
	// left.
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitJobReadTimeout)
	defer cancel()
	job, err := c.GitJob(readCtx, id, 0)
	switch {
	case err == nil:
		return job, nil
	case noSuchGitJob(err):
		return nil, ErrGitJobStopped
	default:
		// Whether there is a job is still unknown, so its caller asks.
		return nil, fmt.Errorf("reading a git job stopped as it started: %w", err)
	}
}

// GitJobStartStopped reports whether ctx, from GitJobStarting, ended because
// its job was asked to stop before the agent had it.
func GitJobStartStopped(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), ErrGitJobStopped)
}

// GitJob reads a workspace's job id, first waiting up to wait for it to
// end. One the agent doesn't have, but that devpad is still starting, as
// while a project branch's bundle is on its way, is answered as starting.
func (s *service) GitJob(ctx context.Context, userID, workspaceID int64, id string, wait time.Duration) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	// Read before the agent is asked. Read after, a start that ended between
	// the agent's answer and the reading would leave a job the agent has by
	// then answered as missing.
	started := s.gitJobStarted(workspaceID, id)
	job, err := c.GitJob(ctx, id, wait)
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

// StopGitJob asks a workspace's job id to stop. One the agent doesn't have,
// but that devpad is still starting, as while a project branch's bundle is
// on its way, has its start given up, so that it never begins. The agent may
// have it by then all the same, so it is asked again once the start is over:
// its answer is the job, stopping, or that there is none.
func (s *service) StopGitJob(ctx context.Context, userID, workspaceID int64, id string) (*agent.GitJob, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	// Read before the agent is asked, as in GitJob.
	started := s.gitJobStarted(workspaceID, id)
	job, err := c.StopGitJob(ctx, id)
	if started == nil || !noSuchGitJob(err) {
		return job, err
	}
	s.giveUpGitJobStart(workspaceID, id)
	// With the start given up, the stop is seen through whatever becomes of
	// its request: a job the agent has by now would run on with nobody
	// following it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitJobGiveUpTimeout)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		return nil, ctx.Err()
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
// sending it. What starts the job runs on the returned context, which is
// ctx, but that it also ends, with ErrGitJobStopped as its cause, once the
// job is asked to stop while the agent has yet to hear of it (StopGitJob).
func (s *service) GitJobStarting(ctx context.Context, workspaceID int64, id string) (_ context.Context, done func()) {
	ctx, giveUp := context.WithCancelCause(ctx)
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
	starting.giveUp = append(starting.giveUp, giveUp)
	if starting.stopped {
		giveUp(ErrGitJobStopped)
	}
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			giveUp(nil)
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
	// giveUp ends each caller's context, and stopped is set once the job has
	// been asked to stop, so that a caller since is given up too.
	giveUp  []context.CancelCauseFunc
	stopped bool
}

// giveUpGitJobStart ends the context of whatever is starting the job id,
// with ErrGitJobStopped, if devpad still is.
func (s *service) giveUpGitJobStart(workspaceID int64, id string) {
	s.gitJobsMu.Lock()
	defer s.gitJobsMu.Unlock()
	starting := s.gitJobsStarting[gitJobKey{workspaceID, id}]
	if starting == nil || starting.stopped {
		return
	}
	starting.stopped = true
	for _, giveUp := range starting.giveUp {
		giveUp(ErrGitJobStopped)
	}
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
