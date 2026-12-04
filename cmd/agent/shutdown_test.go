package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// servedAgent is an agent that serves until stop is called, which returns at
// once; stopped is closed when it has stopped.
type servedAgent struct {
	url     string
	stop    func()
	stopped chan struct{}
}

// serveAgent serves the routes a test uses, with a second server, as for the
// git bridge, whose requests last until they are ended.
func serveAgent(t *testing.T) servedAgent {
	t.Helper()
	stopping, stop, grace := agentStopping, stopRequests, gitFinishGrace
	agentStopping, stopRequests = context.WithCancel(context.Background())
	t.Cleanup(func() {
		stopRequests()
		agentStopping, stopRequests, gitFinishGrace = stopping, stop, grace
	})

	untilEnded := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/git/action", handleGitAction)
	mux.HandleFunc("POST /api/repo/checkout", gitWriteRoute("checkout", handleRepoCheckout))
	mux.HandleFunc("GET /poll", untilEnded)
	listen := func() net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln
	}
	ln, otherLn := listen(), listen()
	other := &http.Server{Handler: http.HandlerFunc(untilEnded), BaseContext: requestBaseContext}
	go other.Serve(otherLn)

	signals := make(chan os.Signal, 1)
	a := servedAgent{
		url:     "http://" + ln.Addr().String(),
		stop:    func() { signals <- syscall.SIGTERM },
		stopped: make(chan struct{}),
	}
	go func() {
		defer close(a.stopped)
		if err := serveUntil(signals, ln, &http.Server{Handler: mux, BaseContext: requestBaseContext}, other); err != nil {
			t.Errorf("serving: %v", err)
		}
	}()
	for _, url := range []string{a.url + "/poll", "http://" + otherLn.Addr().String()} {
		go func() {
			if res, err := http.Get(url); err == nil {
				res.Body.Close()
			}
		}()
	}
	return a
}

// waitStopped waits for the agent to have stopped, and returns how long that
// took.
func (a servedAgent) waitStopped(t *testing.T) time.Duration {
	t.Helper()
	start := time.Now()
	select {
	case <-a.stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("agent never stopped")
	}
	return time.Since(start)
}

// post sends a request, and returns its answer's status, 0 if none came.
func (a servedAgent) post(path, body string) <-chan int {
	status := make(chan int, 1)
	go func() {
		res, err := http.Post(a.url+path, "", strings.NewReader(body))
		if err != nil {
			status <- 0
			return
		}
		res.Body.Close()
		status <- res.StatusCode
	}()
	return status
}

func TestStoppingAgentWithNothingToWaitFor(t *testing.T) {
	a := serveAgent(t)
	time.Sleep(100 * time.Millisecond)
	a.stop()
	if took := a.waitStopped(t); took > time.Second {
		t.Fatalf("took %v", took)
	}
}

// What writes the workspace repo as the agent is told to stop is let finish.
func TestStoppingAgentLetsGitFinish(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	repo, started := heldRepo(t, "while [ ! -e '"+release+"' ]; do sleep 0.05; done")
	a := serveAgent(t)
	gitFinishGrace = 10 * time.Second

	status := a.post("/api/git/action", `{"action":"checkout","branch":"feature"}`)
	filterPID(t, started)
	a.stop()
	select {
	case <-a.stopped:
		t.Fatal("stopped with git running")
	case <-time.After(200 * time.Millisecond):
	}
	if res, err := http.Get(a.url + "/poll"); err == nil {
		res.Body.Close()
		t.Fatal("took a request once told to stop")
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.waitStopped(t)
	if got := <-status; got != http.StatusOK {
		t.Fatalf("checkout answered %d", got)
	}
	if branch := runGit(t, repo, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("on %s", branch)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("left changes: %s", got)
	}
}

// What doesn't finish in time is stopped, and leaves no lock for the next
// action, once the workspace is back, to fail on.
func TestStoppingAgentStopsGit(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		script     string
		body       func(t *testing.T, repo string) string
	}{
		{"an action", "/api/git/action", "sleep 60", func(*testing.T, string) string {
			return `{"action":"checkout","branch":"feature"}`
		}},
		{"a switch to a project branch", "/api/repo/checkout?branch=feature", "sleep 60", func(t *testing.T, repo string) string {
			return string(bundleFrom(t, repo, "feature"))
		}},
		{"one whose filter ignores it", "/api/git/action", "trap '' TERM; while :; do sleep 0.05; done", func(*testing.T, string) string {
			return `{"action":"checkout","branch":"feature"}`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grace := gitStopGrace
			gitStopGrace = time.Second
			t.Cleanup(func() { gitStopGrace = grace })
			repo, started := heldRepo(t, tc.script)
			body := tc.body(t, repo)
			a := serveAgent(t)
			gitFinishGrace = 200 * time.Millisecond

			status := a.post(tc.path, body)
			pid := filterPID(t, started)
			a.stop()
			if took := a.waitStopped(t); took > 5*time.Second {
				t.Fatalf("took %v", took)
			}
			if got := <-status; got == 0 {
				t.Fatal("the request got no answer")
			}
			if exists(filepath.Join(repo, ".git", "index.lock"))() {
				t.Fatal("left index.lock")
			}
			until(t, "the filter to stop", stopped(pid))
			if branch := runGit(t, repo, "branch", "--show-current"); branch != "main" {
				t.Fatalf("on %s", branch)
			}
		})
	}
}

// Git that a terminal or a command runs is stopped in the same way, with what
// runs it, so nothing goes on as if git had finished.
func TestStoppingAgentStopsGitItDidNotStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		// start runs script, and returns a process to kill as the test ends.
		start func(t *testing.T, repo, script string) int
		// script runs git, where %s is what it does after. A suspended git's
		// shell survives, or the kernel would have git go on as it ends.
		script string
	}{
		{"a command", startCommand, "git checkout feature; %s"},
		{"a command's script", startCommand, "sh -c 'git checkout feature; %s'; %s"},
		{"a terminal", startTerminal, "git checkout feature; %s"},
		{"a script in a terminal", startTerminal, "sh -c 'git checkout feature; %s'; %s"},
		{"a command that suspended it", startCommand, "trap : TERM; git checkout feature & sleep 0.5; kill -STOP $!; wait; wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, started := heldRepo(t, "sleep 60")
			a := serveAgent(t)
			wentOn := filepath.Join(t.TempDir(), "went-on")
			pid := tc.start(t, repo, strings.ReplaceAll(tc.script, "%s", "touch "+wentOn))
			t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
			lock := filepath.Join(repo, ".git", "index.lock")
			filterPID(t, started)
			until(t, "the lock", exists(lock))
			if strings.Contains(tc.script, "STOP") {
				until(t, "git to be suspended", func() bool { return len(suspendedGit()) > 0 })
			}

			a.stop()
			if took := a.waitStopped(t); took > 3*time.Second {
				t.Fatalf("took %v", took)
			}
			if exists(lock)() {
				t.Fatal("left index.lock")
			}
			time.Sleep(200 * time.Millisecond)
			if exists(wentOn)() {
				t.Fatal("went on without git")
			}
		})
	}
}

// Git the agent has nothing to do with is left alone, as where the agent runs
// outside a container.
func TestStoppingAgentLeavesOtherGit(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	repo, started := heldRepo(t, "sleep 60")
	a := serveAgent(t)
	// Its shell ends, so it is no longer below this process.
	cmd := exec.Command("sh", "-c", "setsid git checkout feature >/dev/null 2>&1 & echo $!")
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	filter := filterPID(t, started)

	a.stop()
	a.waitStopped(t)
	if stopped(filter)() || stopped(pid)() {
		t.Fatal("stopped git that isn't the agent's")
	}
}

func startCommand(t *testing.T, repo, script string) int {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = repo
	cmd.SysProcAttr = commandSysProcAttr()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	return cmd.Process.Pid
}

// startTerminal types script into a terminal's shell.
func startTerminal(t *testing.T, repo, script string) int {
	t.Helper()
	cmd := exec.Command("bash", "--norc", "--noprofile", "-i")
	cmd.Dir = repo
	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ptmx.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := ptmx.Read(buf); err != nil {
				return
			}
		}
	}()
	go cmd.Wait()
	if _, err := ptmx.Write([]byte(script + "\r")); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// suspendedGit lists the git below this process that is suspended.
func suspendedGit() []int {
	var pids []int
	for _, g := range runningGit() {
		if _, ok := processesBetween(os.Getpid(), g.pid); !ok {
			continue
		}
		if stat, err := parseProcStat(filepath.Join(procRoot, strconv.Itoa(g.pid), "stat")); err == nil && stat.state == "T" {
			pids = append(pids, g.pid)
		}
	}
	return pids
}
