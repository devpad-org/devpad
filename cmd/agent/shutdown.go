package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Docker kills what is left in a container ten seconds after it asks the
// agent to stop, and everything there goes with the agent once it exits. Git
// killed part-way leaves its locks behind, so the agent sees that git is done
// before it exits, and makes sure to within those ten seconds: what its
// requests do gets until requestsStopTimeout, which covers gitFinishGrace and
// then gitStopGrace, and git it didn't start itself until agentStopTimeout.
const (
	requestsStopTimeout = 8500 * time.Millisecond
	agentStopTimeout    = 9500 * time.Millisecond
)

// gitFinishGrace is how long git that is writing the workspace repo gets to
// finish once the agent is told to stop, before it is asked to stop too. Most
// does in that time, and leaves none of its work half done.
var gitFinishGrace = 2 * time.Second

// agentStopping ends once the agent stops what its requests do, and every
// request's context with it.
var agentStopping, stopRequests = context.WithCancel(context.Background())

// requestBaseContext has a server's requests end with agentStopping.
func requestBaseContext(net.Listener) context.Context { return agentStopping }

// outliveRequest is a context for work that runs to its end or its timeout
// whatever becomes of ctx, which is its request's, unless the agent stops.
func outliveRequest(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	stop := context.AfterFunc(agentStopping, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// serveUntil serves srv on ln until told to stop, and returns once it and
// the other servers have stopped, with the git they and terminals ran.
func serveUntil(told <-chan os.Signal, ln net.Listener, srv *http.Server, others ...*http.Server) error {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-told
		log.Println("shutting down agent...")
		stopAgent(append(others, srv)...)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// Serve returns as the stop begins.
	<-stopped
	return nil
}

func stopAgent(servers ...*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), agentStopTimeout)
	defer cancel()
	requestsCtx, cancelRequests := context.WithTimeout(ctx, requestsStopTimeout)
	defer cancelRequests()

	// From here no request comes in, and Shutdown returns once those that
	// had are done, so once their git is.
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Go(func() {
			if err := srv.Shutdown(requestsCtx); err != nil {
				log.Printf("stopping requests: %v", err)
			}
		})
	}
	finishCtx, cancelFinish := context.WithTimeout(requestsCtx, gitFinishGrace)
	waitGitWrites(finishCtx)
	cancelFinish()
	stopRequests()
	wg.Wait()
	stopRunningGit(ctx)
}

// stopRunningGit stops the git that is running below the agent, as in a
// terminal or an assistant's command, and returns once it has gone or ctx
// ends. Like stopGit it asks git's whole group, which is the script's where a
// script runs git. A shell that gives its jobs groups of their own is hung up
// first, as its terminal closing would, or it would go on to what follows git.
func stopRunningGit(ctx context.Context) {
	self, ownGroup := os.Getpid(), syscall.Getpgrp()
	asked := map[int]bool{}
	for {
		left := false
		for _, g := range runningGit() {
			between, ok := processesBetween(self, g.pid)
			// Git run as root can't be asked.
			if !ok || syscall.Kill(g.pid, 0) != nil {
				continue
			}
			left = true
			if asked[g.pid] {
				continue
			}
			asked[g.pid] = true
			pgid, err := syscall.Getpgid(g.pid)
			if err != nil {
				continue
			}
			for _, pid := range between {
				if group, err := syscall.Getpgid(pid); err == nil && group != pgid {
					_ = syscall.Kill(pid, syscall.SIGHUP)
				}
			}
			target := -pgid
			if pgid == ownGroup {
				target = g.pid
			}
			_ = syscall.Kill(target, syscall.SIGTERM)
			// One suspended with ctrl-Z acts on it once it goes on.
			_ = syscall.Kill(target, syscall.SIGCONT)
		}
		if !left {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// processesBetween lists the processes through which ancestor started pid, or
// reports that it didn't.
func processesBetween(ancestor, pid int) (between []int, ok bool) {
	// Bounded, as the processes read come and go meanwhile.
	for range 1000 {
		stat, err := parseProcStat(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
		if err != nil {
			return nil, false
		}
		if stat.ppid == ancestor {
			return between, true
		}
		if stat.ppid <= 1 {
			return nil, false
		}
		pid = stat.ppid
		between = append(between, pid)
	}
	return nil, false
}
