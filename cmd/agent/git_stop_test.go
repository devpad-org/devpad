package main

import (
	"bytes"
	"context"
	"errors"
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

// An action whose request goes away, as when the browser's connection drops,
// runs to its end, and holds the repo until then.
func TestGitActionOutlivesItsRequest(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	repo, started := heldRepo(t, "while [ ! -e '"+release+"' ]; do sleep 0.05; done")

	ctx, drop := context.WithCancel(context.Background())
	defer drop()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		handleGitAction(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/git/action", strings.NewReader(`{"action":"checkout","branch":"feature"}`)))
		done <- rec
	}()
	filterPID(t, started)
	drop()
	select {
	case rec := <-done:
		t.Fatalf("checkout ended with its request: %s", rec.Body)
	case <-time.After(200 * time.Millisecond):
	}
	if st := readGitStatus(t); st.Busy == nil || st.Busy.Action != "checkout" {
		t.Fatalf("status once the request is gone: %+v", st.Busy)
	}

	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := decodeGitResult(t, <-done); res.Outcome != outcomeDone || !res.ReloadFiles {
		t.Fatalf("checkout: %+v", res)
	}
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("on %s", branch)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("left changes: %s", got)
	}
	if res := doGitAction(t, `{"action":"checkout","branch":"main"}`); res.Outcome != outcomeDone {
		t.Fatalf("the next action: %+v", res)
	}
}

// One still waiting for the repo when its request goes away never runs.
func TestGitActionGivesUpWaitingWithItsRequest(t *testing.T) {
	repo := branchedRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, _ := lockGitWrites(context.Background(), "commit")
	t.Cleanup(unlock)

	ctx, drop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer drop()
	rec := httptest.NewRecorder()
	handleGitAction(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/git/action", strings.NewReader(`{"action":"stage"}`)))
	if res := decodeGitResult(t, rec); res.Outcome != outcomeRefused || res.Reason != reasonBusy {
		t.Fatalf("stage: %+v", res)
	}
	unlock()
	if got := runGit(t, repo, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("staged %s", got)
	}
}

// Switching to a project branch runs to its end too, once its bundle is here.
func TestRepoCheckoutOutlivesItsRequest(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	repo, started := heldRepo(t, "while [ ! -e '"+release+"' ]; do sleep 0.05; done")
	bundle := bundleFrom(t, repo, "feature")
	runGit(t, repo, "branch", "-D", "feature")
	route := gitWriteRoute("checkout", handleRepoCheckout)
	const target = "/api/repo/checkout?branch=feature"

	// One that goes away before that does nothing.
	body, send := io.Pipe()
	go func() {
		send.Write(bundle[:len(bundle)/2])
		send.CloseWithError(errors.New("connection dropped"))
	}()
	if rec := repoRequest(t, repo, route, http.MethodPost, target, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("with half a bundle: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, repo, "for-each-ref", "--format=%(refname)"); got != "refs/heads/main" {
		t.Fatalf("half a bundle left %s", got)
	}

	ctx, drop := context.WithCancel(context.Background())
	defer drop()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		route(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(bundle)))
		done <- rec
	}()
	filterPID(t, started)
	drop()
	select {
	case rec := <-done:
		t.Fatalf("switch ended with its request: %s", rec.Body)
	case <-time.After(200 * time.Millisecond):
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != http.StatusOK {
		t.Fatalf("switch: %d %s", rec.Code, rec.Body)
	}
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("on %s", branch)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("left changes: %s", got)
	}
}

// Git stopped for taking too long removes its lock, and takes what it started
// with it, so the next command isn't refused.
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
