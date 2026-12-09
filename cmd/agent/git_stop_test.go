package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// heldRepo makes a repo on main whose checkout of feature stops part-way, its
// lock held, in a filter that runs script. By then it has written a.txt as
// feature has it, and the filter's started file, which holds its PID.
func heldRepo(t *testing.T, script string) (repo, started string) {
	t.Helper()
	repo = branchedRepo(t)
	commitFile(t, repo, ".gitattributes", "*.held filter=held\n")
	commitFile(t, repo, "a.txt", "feature\n")
	commitFile(t, repo, "z.held", "z\n")
	runGit(t, repo, "checkout", "-q", "main")
	started = filepath.Join(t.TempDir(), "started")
	runGit(t, repo, "config", "filter.held.smudge", "echo $$ >'"+started+"'; "+script+"; cat")
	return repo, started
}

// until waits for what to come true.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
	}
}

func exists(path string) func() bool {
	return func() bool { _, err := os.Stat(path); return err == nil }
}

// filterPID waits for the filter to have started, and kills it once the test
// ends if it still runs.
func filterPID(t *testing.T, started string) int {
	t.Helper()
	var pid int
	until(t, "the filter to start", func() bool {
		data, _ := os.ReadFile(started)
		n, err := strconv.Atoi(strings.TrimSpace(string(data)))
		pid = n
		return err == nil
	})
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// checkoutAsync checks out feature under ctx, which a test ends to stop it.
func checkoutAsync(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := gitOutput(ctx, "checkout", "feature")
		done <- err
	}()
	return done
}

// waitStopped waits for a checkout to have been stopped.
func waitStopped(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stopped checkout reported no error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("checkout never stopped")
	}
}

// stopped reports whether a process has ended, though nothing may have reaped
// it yet.
func stopped(pid int) func() bool {
	return func() bool {
		stat, err := parseProcStat(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
		return err != nil || stat.state == "Z"
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// stopOnceStarted runs body's action as a job, asks it to stop once the
// filter or hook that writes started has begun, and returns what it came to.
// An action that ends before then is returned as it ended.
func stopOnceStarted(t *testing.T, body, started string) gitActionResult {
	t.Helper()
	_ = os.Remove(started)
	id := newJobID()
	job := startGitAction(t, id, body, 0)
	for deadline := time.Now().Add(10 * time.Second); job.State != gitJobDone && !exists(started)(); {
		if time.Now().After(deadline) {
			t.Fatalf("%s neither ended nor got as far as %s", body, started)
		}
		job = readGitJob(t, id, 10*time.Millisecond)
	}
	if job.State != gitJobDone {
		filterPID(t, started)
		if asked := stopGitJob(t, id); asked.State == gitJobRunning && !asked.Stopping {
			t.Fatalf("asked to stop, the job says %+v", asked)
		}
		job = readGitJob(t, id, time.Minute)
	}
	return jobResult(t, job)
}

// A job belongs to no request: it runs to its end whatever becomes of the
// one that started it, as when the browser's connection drops, holds the repo
// until then, and is there to be read by its ID, which starting it again
// only finds.
func TestGitJobOutlivesItsRequest(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	repo, started := heldRepo(t, "while [ ! -e '"+release+"' ]; do sleep 0.05; done")
	const body = `{"id":"outlives-its-request","action":"checkout","branch":"feature"}`

	ctx, drop := context.WithCancel(context.Background())
	defer drop()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		handleStartGitJob(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/git/jobs?wait_ms=60000", strings.NewReader(body)))
		done <- rec
	}()
	filterPID(t, started)
	drop()
	var job gitJobView
	select {
	case rec := <-done:
		job = decodeJob(t, rec)
	case <-time.After(5 * time.Second):
		t.Fatal("the request waited on though it had gone")
	}
	if job.ID != "outlives-its-request" || job.Action != "checkout" || job.State != gitJobRunning || job.Result != nil {
		t.Fatalf("the job once its request is gone: %+v", job)
	}
	st := readGitStatus(t)
	if st.Busy == nil || st.Busy.Action != "checkout" || st.Busy.Job != job.ID {
		t.Fatalf("status once the request is gone: %+v", st.Busy)
	}
	if len(st.Jobs) != 1 || st.Jobs[0].ID != job.ID || st.Jobs[0].State != gitJobRunning {
		t.Fatalf("status lists %+v", st.Jobs)
	}

	// A start sent again, as by a caller that got no answer, finds the job.
	if again := startGitAction(t, job.ID, `{"action":"checkout","branch":"main"}`, 0); again.Action != "checkout" || !again.StartedAt.Equal(job.StartedAt) {
		t.Fatalf("started again: %+v", again)
	}

	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := waitGitJob(t, job.ID); res.Outcome != outcomeDone || !res.ReloadFiles {
		t.Fatalf("checkout: %+v", res)
	}
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("on %s", branch)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("left changes: %s", got)
	}
	if st := readGitStatus(t); st.Busy != nil || len(st.Jobs) != 0 {
		t.Fatalf("status once it is done: %+v, %+v", st.Busy, st.Jobs)
	}
	// It is still there to read, as often as asked.
	if res := waitGitJob(t, job.ID); res.Outcome != outcomeDone {
		t.Fatalf("read again: %+v", res)
	}
	if res := doGitAction(t, `{"action":"checkout","branch":"main"}`); res.Outcome != outcomeDone {
		t.Fatalf("the next action: %+v", res)
	}
}

// Nothing stops a job for taking long. One the user stops says so, and that
// it may have left files changed, which a checkout part-way has; its git is
// asked to stop, so it leaves no lock for the next action to fail on.
func TestStoppedGitJob(t *testing.T) {
	t.Run("a checkout", func(t *testing.T) {
		repo, started := heldRepo(t, "sleep 60")
		res := stopOnceStarted(t, `{"action":"checkout","branch":"feature"}`, started)
		if res.Outcome != outcomeFailed || res.Reason != reasonCancelled || !res.ReloadFiles || res.HeadBefore != res.HeadAfter {
			t.Fatalf("checkout: %+v", res)
		}
		switchedPartWay(t, repo)
		if exists(filepath.Join(repo, ".git", "index.lock"))() {
			t.Fatal("left index.lock")
		}
		runGit(t, repo, "config", "--unset", "filter.held.smudge")
		if res := doGitAction(t, `{"action":"discard","files":["a.txt"]}`); res.Outcome != outcomeDone {
			t.Fatalf("the next action: %+v", res)
		}
	})

	t.Run("a fetch", func(t *testing.T) {
		repo := branchedRepo(t)
		started := filepath.Join(t.TempDir(), "started")
		runGit(t, repo, "remote", "add", "slow", repo)
		runGit(t, repo, "config", "remote.slow.uploadpack", "echo $$ >'"+started+"'; sleep 60; git-upload-pack")
		res := stopOnceStarted(t, `{"action":"fetch","remote":"slow"}`, started)
		if res.Outcome != outcomeFailed || res.Reason != reasonCancelled || res.ReloadFiles {
			t.Fatalf("fetch: %+v", res)
		}
	})

	// One still waiting for the repo never runs.
	t.Run("as it waits for the repo", func(t *testing.T) {
		repo := branchedRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		unlock, _ := lockGitWrites(context.Background(), "commit", "")
		t.Cleanup(unlock)
		id := newJobID()
		if job := startGitAction(t, id, `{"action":"stage"}`, 50*time.Millisecond); job.State != gitJobRunning {
			t.Fatalf("stage behind a commit: %+v", job)
		}
		if asked := stopGitJob(t, id); asked.State == gitJobRunning && !asked.Stopping {
			t.Fatalf("asked to stop, the job says %+v", asked)
		}
		if res := waitGitJob(t, id); res.Outcome != outcomeRefused || res.Reason != reasonCancelled {
			t.Fatalf("stage: %+v", res)
		}
		unlock()
		if got := runGit(t, repo, "diff", "--cached", "--name-only"); got != "" {
			t.Fatalf("staged %s", got)
		}
	})

	// One that is done is left as it is.
	t.Run("once it is done", func(t *testing.T) {
		branchedRepo(t)
		id := newJobID()
		done := jobResult(t, startGitAction(t, id, `{"action":"checkout","branch":"main"}`, time.Minute))
		if after := stopGitJob(t, id); after.State != gitJobDone || after.Stopping || after.Result == nil || after.Result.Outcome != done.Outcome {
			t.Fatalf("stopped once done: %+v", after)
		}
	})
}

// A job is read and stopped by its ID, which its caller chooses.
func TestGitJobRequests(t *testing.T) {
	branchedRepo(t)
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		method  string
	}{
		{"reading", handleGitJob, http.MethodGet},
		{"stopping", handleStopGitJob, http.MethodPost},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, "/api/git/jobs/no-such-job", nil)
		req.SetPathValue("id", "no-such-job")
		tc.handler(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s a job there isn't: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{
		`{"action":"fetch"}`,
		`{"id":"short","action":"fetch"}`,
		`{"id":"has a space in it","action":"fetch"}`,
		`{"id":"no-such-action","action":"frobnicate"}`,
		`{"id":"flag-for-a-branch","action":"checkout","branch":"-f"}`,
		`not json`,
	} {
		rec := httptest.NewRecorder()
		handleStartGitJob(rec, httptest.NewRequest(http.MethodPost, "/api/git/jobs", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	handleStartGitJob(rec, httptest.NewRequest(http.MethodPost, "/api/git/jobs?wait_ms=soon", strings.NewReader(`{"id":"waits-for-soon","action":"fetch"}`)))
	if rec.Code != http.StatusBadRequest || gitJobs.get("waits-for-soon") != nil {
		t.Errorf("a wait that is no number: %d %s", rec.Code, rec.Body)
	}
}

// A job whose action panics ends as one that failed, and may have written
// files, leaving the agent up and the repo free for the next.
func TestGitJobThatPanics(t *testing.T) {
	branchedRepo(t)
	jobs := newGitJobRegistry()
	cleaned := false
	job, err := jobs.start("panics-0", gitActionRequest{Action: "checkout"}, func(context.Context, gitActionRequest) (string, error) {
		panic("out of range")
	}, func() { cleaned = true })
	if err != nil {
		t.Fatal(err)
	}
	<-job.done
	view := jobs.view(job)
	if res := view.Result; view.State != gitJobDone || res == nil || res.Success || res.Outcome != outcomeFailed || !res.ReloadFiles || res.Error == "" || strings.Contains(res.Error, "out of range") {
		t.Fatalf("a job that panicked: %+v, result %+v", view, view.Result)
	}
	if !cleaned {
		t.Fatal("a job that panicked wasn't cleaned up after")
	}
	if got := jobs.runningJobs(); len(got) != 0 {
		t.Fatalf("still running: %+v", got)
	}

	next, err := jobs.start("after-panic", gitActionRequest{Action: "checkout", Branch: "main"}, gitActions["checkout"], nil)
	if err != nil {
		t.Fatal(err)
	}
	<-next.done
	if res := jobs.view(next).Result; res.Outcome != outcomeDone {
		t.Fatalf("the checkout after one that panicked: %+v", res)
	}
}

// The registry keeps only so many results, and runs only so many jobs.
func TestGitJobRegistryBounds(t *testing.T) {
	branchedRepo(t)
	jobs := newGitJobRegistry()
	run := func(id string, fn gitActionFunc) *gitJob {
		t.Helper()
		job, err := jobs.start(id, gitActionRequest{Action: "fetch"}, fn, nil)
		if err != nil {
			t.Fatalf("starting %s: %v", id, err)
		}
		return job
	}
	quick := func(context.Context, gitActionRequest) (string, error) { return "ok", nil }

	first := run("kept-0", quick)
	<-first.done
	for i := 1; i <= maxFinishedGitJobs; i++ {
		<-run(fmt.Sprintf("kept-%d", i), quick).done
	}
	if jobs.get("kept-0") != nil || jobs.get("kept-1") == nil || jobs.get(fmt.Sprintf("kept-%d", maxFinishedGitJobs)) == nil {
		t.Fatal("kept the oldest result, or dropped a newer one")
	}

	// Output is kept from its end.
	long := run("long-output", func(context.Context, gitActionRequest) (string, error) {
		return strings.Repeat("x", maxGitJobOutput) + "the end", nil
	})
	<-long.done
	if out := jobs.view(long).Result.Output; len(out) > maxGitJobOutput+64 || !strings.HasSuffix(out, "the end") || !strings.HasPrefix(out, "[earlier output not kept]") {
		t.Fatalf("kept %d bytes of output, ending %q", len(out), out[len(out)-16:])
	}

	release := make(chan struct{})
	held := func(context.Context, gitActionRequest) (string, error) { <-release; return "", nil }
	var running []*gitJob
	for i := range maxRunningGitJobs {
		running = append(running, run(fmt.Sprintf("running-%d", i), held))
	}
	cleaned := false
	if _, err := jobs.start("one-too-many", gitActionRequest{Action: "fetch"}, held, func() { cleaned = true }); !errors.Is(err, errTooManyGitJobs) || !cleaned {
		t.Fatalf("one more than may run: %v, cleaned up %v", err, cleaned)
	}
	if got := jobs.runningJobs(); len(got) != maxRunningGitJobs || got[0].ID != "running-0" {
		t.Fatalf("running: %d, first %+v", len(got), got[0])
	}
	idle := make(chan struct{})
	go func() { jobs.waitIdle(context.Background()); close(idle) }()
	select {
	case <-idle:
		t.Fatal("idle with jobs running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	for _, job := range running {
		<-job.done
	}
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("never idle")
	}
	if len(jobs.runningJobs()) != 0 {
		t.Fatal("still lists running jobs")
	}

	// None starts once the agent stops.
	jobs.close()
	if _, err := jobs.start("after-the-stop", gitActionRequest{Action: "fetch"}, quick, nil); !errors.Is(err, errAgentStopping) {
		t.Fatalf("started as the agent stops: %v", err)
	}
}

// postCheckout starts a switch to a project branch, whose bundle is body, as
// the job id.
func postCheckout(ctx context.Context, id, branch string, body io.Reader, wait time.Duration) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	target := fmt.Sprintf("/api/git/jobs/checkout?branch=%s&job=%s&wait_ms=%d", branch, id, wait.Milliseconds())
	handleRepoCheckout(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, target, body))
	return rec
}

// Switching to a project branch is a job too, once its bundle is here.
func TestRepoCheckoutOutlivesItsRequest(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	repo, started := heldRepo(t, "while [ ! -e '"+release+"' ]; do sleep 0.05; done")
	bundle := bundleFrom(t, repo, "feature")
	runGit(t, repo, "branch", "-D", "feature")

	// A request that goes away before that starts nothing.
	body, send := io.Pipe()
	go func() {
		send.Write(bundle[:len(bundle)/2])
		send.CloseWithError(errors.New("connection dropped"))
	}()
	if rec := postCheckout(context.Background(), "half-a-bundle", "feature", body, time.Minute); rec.Code != http.StatusBadRequest {
		t.Fatalf("with half a bundle: %d %s", rec.Code, rec.Body)
	}
	if gitJobs.get("half-a-bundle") != nil {
		t.Fatal("half a bundle started a job")
	}
	if got := runGit(t, repo, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Fatalf("half a bundle left %s", got)
	}

	ctx, drop := context.WithCancel(context.Background())
	defer drop()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postCheckout(ctx, "whole-bundle", "feature", bytes.NewReader(bundle), time.Minute) }()
	filterPID(t, started)
	drop()
	var job gitJobView
	select {
	case rec := <-done:
		job = decodeJob(t, rec)
	case <-time.After(5 * time.Second):
		t.Fatal("the request waited on though it had gone")
	}
	if job.State != gitJobRunning || job.Action != "checkout" {
		t.Fatalf("the switch once its request is gone: %+v", job)
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	res := waitGitJob(t, job.ID)
	if res.Outcome != outcomeDone || !res.ReloadFiles || res.Checkout == nil || !res.Checkout.Created {
		t.Fatalf("switch: %+v, %+v", res, res.Checkout)
	}
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("on %s", branch)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("left changes: %s", got)
	}
}

// Git that is stopped removes its lock, and takes what it started with it, so
// the next command isn't refused.
func TestStoppedGitRemovesItsLock(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"while a filter runs", "sleep 60"},
		// As the terminal stops a group in the background that reads from it.
		{"while it and the filter are stopped", "kill -STOP $PPID $$"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, started := heldRepo(t, tc.script)
			lock := filepath.Join(repo, ".git", "index.lock")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := checkoutAsync(ctx)
			pid := filterPID(t, started)
			// Part-way: a file is switched already, and the lock held.
			until(t, "the lock", exists(lock))
			if got := readFile(t, filepath.Join(repo, "a.txt")); got != "feature\n" {
				t.Fatalf("a.txt is %q", got)
			}

			time.Sleep(100 * time.Millisecond)
			cancel()
			start := time.Now()
			waitStopped(t, done)
			if took := time.Since(start); took > gitStopGrace {
				t.Fatalf("took %v to stop", took)
			}
			if exists(lock)() {
				t.Fatal("left index.lock")
			}
			until(t, "the filter to stop", stopped(pid))
			runGit(t, repo, "config", "--unset", "filter.held.smudge")
			if res := doGitAction(t, `{"action":"discard","files":["a.txt"]}`); res.Outcome != outcomeDone {
				t.Fatalf("the next action: %+v", res)
			}
		})
	}
}

// What won't stop when asked is killed, and what left the group can't hold
// the repo by keeping git's output open.
func TestStoppedGitIsKilledAfterItsGrace(t *testing.T) {
	grace := gitStopGrace
	gitStopGrace = 300 * time.Millisecond
	t.Cleanup(func() { gitStopGrace = grace })

	for _, tc := range []struct{ name, script string }{
		{"a filter that ignores it", "trap '' TERM; while :; do sleep 0.05; done"},
		{"a process outside the group", "setsid sleep 15 & sleep 60"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath("setsid"); err != nil {
				t.Skip("no setsid")
			}
			_, started := heldRepo(t, tc.script)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := checkoutAsync(ctx)
			pid := filterPID(t, started)
			cancel()
			waitStopped(t, done)
			until(t, "the filter to stop", stopped(pid))
		})
	}
}
