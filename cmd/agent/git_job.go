package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

// A git action runs as a job. The request that starts one only names it: the
// job, and what it came to, are kept here for any request since to read, so a
// connection that drops loses nothing, and a caller that got no answer asks
// again by the job's ID. Nothing stops a job for taking long. It ends when
// git does, when the user stops it, or as the agent stops.

const (
	gitJobRunning = "running"
	gitJobDone    = "done"

	// maxRunningGitJobs bounds the jobs running at once. Those that write
	// the repo run one at a time anyway, so this is for fetches and pushes
	// that hang with nobody stopping them.
	maxRunningGitJobs = 16
	// maxFinishedGitJobs bounds the finished jobs whose results are kept,
	// the oldest going first.
	maxFinishedGitJobs = 32
	// maxGitJobOutput bounds the output of git's kept with a result, which
	// keeps its end.
	maxGitJobOutput = 256 * 1024
	// maxGitJobWait bounds one wait for a job to end, below the host
	// client's request timeout. A caller waits longer in several.
	maxGitJobWait = 5 * time.Minute
)

var (
	// errGitJobStopped ends the context of a job the user stopped.
	errGitJobStopped = errors.New("stopped by the user")
	// errAgentStopping ends the context of a job as the agent stops.
	errAgentStopping = errors.New("the agent is stopping")

	errTooManyGitJobs = errors.New("too many git actions are running")

	// A job's ID is its caller's to choose, so that a caller whose start got
	// no answer can ask for the job by it.
	gitJobIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
)

// gitJob is one git action, running or done.
type gitJob struct {
	id        string
	action    string
	startedAt time.Time
	// cancel ends the job's context, for the cause given.
	cancel context.CancelCauseFunc
	// done is closed once result is set.
	done chan struct{}

	// The rest is guarded by the registry's lock.
	stopping   bool
	finishedAt time.Time
	result     *gitActionResult
}

// gitJobView is a job as a request reads it.
type gitJobView struct {
	ID        string    `json:"id"`
	Action    string    `json:"action"`
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt"`
	// FinishedAt and Result are set once the job is done.
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Stopping is set once a running job has been asked to stop.
	Stopping bool             `json:"stopping,omitempty"`
	Result   *gitActionResult `json:"result,omitempty"`
}

type gitJobRegistry struct {
	mu   sync.Mutex
	jobs map[string]*gitJob
	// finished are the IDs of the jobs that are done, oldest first.
	finished []string
	running  int
	// closed is set once the agent stops, after which no job starts.
	closed bool
	// idle is closed while no job runs, and replaced as one starts.
	idle chan struct{}
}

func newGitJobRegistry() *gitJobRegistry {
	idle := make(chan struct{})
	close(idle)
	return &gitJobRegistry{jobs: map[string]*gitJob{}, idle: idle}
}

var gitJobs = newGitJobRegistry()

// start runs fn as the job id, or returns the job that has that ID already,
// which a start sent twice finds. cleanup, if given, runs once the job is
// done, or at once where none starts.
func (r *gitJobRegistry) start(id string, req gitActionRequest, fn gitActionFunc, cleanup func()) (*gitJob, error) {
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		r.mu.Unlock()
		if cleanup != nil {
			cleanup()
		}
		return j, nil
	}
	var err error
	switch {
	case r.closed:
		err = errAgentStopping
	case r.running >= maxRunningGitJobs:
		err = errTooManyGitJobs
	}
	if err != nil {
		r.mu.Unlock()
		if cleanup != nil {
			cleanup()
		}
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	j := &gitJob{
		id:        id,
		action:    req.Action,
		startedAt: time.Now().UTC(),
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	r.jobs[id] = j
	if r.running == 0 {
		r.idle = make(chan struct{})
	}
	r.running++
	r.mu.Unlock()

	// As the agent stops, so does the job, as a request does.
	unhook := context.AfterFunc(agentStopping, func() { cancel(errAgentStopping) })
	req.job = id
	go func() {
		var res *gitActionResult
		defer func() {
			// A request's handler that panics takes down only its request, and
			// so a job only itself: the agent serves the workspace's terminals
			// too. What the action had written by then is anyone's guess.
			if p := recover(); p != nil {
				log.Printf("git job %s (%s) panicked: %v\n%s", id, req.Action, p, debug.Stack())
				res = &gitActionResult{Outcome: outcomeFailed, Error: "devpad's agent failed as it ran this", ReloadFiles: true}
			}
			unhook()
			cancel(nil)
			if cleanup != nil {
				cleanup()
			}
			r.finish(j, res)
		}()
		res = runGitAction(ctx, req, fn)
	}()
	return j, nil
}

// finish keeps what a job came to, and drops the oldest results beyond
// maxFinishedGitJobs.
func (r *gitJobRegistry) finish(j *gitJob, res *gitActionResult) {
	if len(res.Output) > maxGitJobOutput {
		res.Output = "[earlier output not kept]\n" + res.Output[len(res.Output)-maxGitJobOutput:]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j.result = res
	j.finishedAt = time.Now().UTC()
	close(j.done)
	r.finished = append(r.finished, j.id)
	for len(r.finished) > maxFinishedGitJobs {
		delete(r.jobs, r.finished[0])
		r.finished = r.finished[1:]
	}
	r.running--
	if r.running == 0 {
		close(r.idle)
	}
}

func (r *gitJobRegistry) get(id string) *gitJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.jobs[id]
}

// view reads a job as it stands.
func (r *gitJobRegistry) view(j *gitJob) gitJobView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.viewLocked(j)
}

func (r *gitJobRegistry) viewLocked(j *gitJob) gitJobView {
	v := gitJobView{ID: j.id, Action: j.action, State: gitJobRunning, StartedAt: j.startedAt, Stopping: j.stopping}
	if j.result != nil {
		finished := j.finishedAt
		v.State, v.FinishedAt, v.Result, v.Stopping = gitJobDone, &finished, j.result, false
	}
	return v
}

// await reads a job once it is done, or as it stands once wait is over or
// ctx, its request's, ends. A request that ends because the agent is
// stopping waits on: the job is stopped with it and ends in moments, and its
// caller is the only one who will hear how.
func (r *gitJobRegistry) await(ctx context.Context, j *gitJob, wait time.Duration) gitJobView {
	if wait > 0 {
		timer := time.NewTimer(min(wait, maxGitJobWait))
		defer timer.Stop()
		select {
		case <-j.done:
		case <-timer.C:
		case <-ctx.Done():
			if agentStopping.Err() != nil {
				select {
				case <-j.done:
				case <-timer.C:
				case <-time.After(agentStopTimeout):
				}
			}
		}
	}
	return r.view(j)
}

// stop asks a running job to stop, which stops its git as ctrl-C would, and
// leaves one that is done as it is. The job ends once git has gone and what
// it left has been read.
func (r *gitJobRegistry) stop(j *gitJob) {
	r.mu.Lock()
	running := j.result == nil
	if running {
		j.stopping = true
	}
	r.mu.Unlock()
	if running {
		j.cancel(errGitJobStopped)
	}
}

// runningJobs lists the jobs that are running, oldest first, for status.
func (r *gitJobRegistry) runningJobs() []gitJobView {
	r.mu.Lock()
	defer r.mu.Unlock()
	views := []gitJobView{}
	for _, j := range r.jobs {
		if j.result == nil {
			views = append(views, r.viewLocked(j))
		}
	}
	slices.SortFunc(views, func(a, b gitJobView) int { return a.StartedAt.Compare(b.StartedAt) })
	return views
}

// close has no job start from here on, as the agent stops.
func (r *gitJobRegistry) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
}

// waitIdle waits until no job runs, or ctx ends.
func (r *gitJobRegistry) waitIdle(ctx context.Context) {
	for {
		r.mu.Lock()
		running, idle := r.running, r.idle
		r.mu.Unlock()
		if running == 0 {
			return
		}
		select {
		case <-idle:
		case <-ctx.Done():
			return
		}
	}
}

// gitJobWait reads how long a request waits for its job to end.
func gitJobWait(r *http.Request) (time.Duration, error) {
	ms, err := parseIntQuery(r.URL.Query(), "wait_ms", 0)
	if err != nil {
		return 0, err
	}
	return time.Duration(max(ms, 0)) * time.Millisecond, nil
}

// startGitJob starts a job for a request and answers with it, once it is
// done if that is within the request's wait.
func startGitJob(w http.ResponseWriter, r *http.Request, id string, req gitActionRequest, fn gitActionFunc, cleanup func()) {
	wait, err := gitJobWait(r)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := gitJobs.start(id, req, fn, cleanup)
	switch {
	case errors.Is(err, errTooManyGitJobs):
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, gitJobs.await(r.Context(), job, wait))
}

// handleStartGitJob starts a git action as a job named by its caller.
func handleStartGitJob(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGitRequestBody)

	var req struct {
		ID string `json:"id"`
		gitActionRequest
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !gitJobIDRE.MatchString(req.ID) {
		writeErr(w, http.StatusBadRequest, "id must be 8 to 64 letters, digits, - or _")
		return
	}
	if err := validateGitActionInputs(req.gitActionRequest); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	fn, ok := gitActions[req.Action]
	if !ok {
		writeErr(w, http.StatusBadRequest, "unknown action: "+req.Action)
		return
	}
	startGitJob(w, r, req.ID, req.gitActionRequest, fn, nil)
}

// handleGitJob reads a job, first waiting up to wait_ms for it to end.
func handleGitJob(w http.ResponseWriter, r *http.Request) {
	wait, err := gitJobWait(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job := gitJobs.get(r.PathValue("id"))
	if job == nil {
		writeErr(w, http.StatusNotFound, "no such git job")
		return
	}
	writeJSON(w, http.StatusOK, gitJobs.await(r.Context(), job, wait))
}

// handleStopGitJob asks a job to stop, and answers with it as it stands.
func handleStopGitJob(w http.ResponseWriter, r *http.Request) {
	job := gitJobs.get(r.PathValue("id"))
	if job == nil {
		writeErr(w, http.StatusNotFound, "no such git job")
		return
	}
	gitJobs.stop(job)
	writeJSON(w, http.StatusOK, gitJobs.view(job))
}
