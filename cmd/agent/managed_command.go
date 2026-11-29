package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

const (
	defaultCommandReadBytes   = 12 * 1024
	maxCommandReadBytes       = 64 * 1024
	maxManagedCommandOutput   = 1024 * 1024
	maxManagedCommandSessions = 8
	// maxForegroundCommandSessions bounds the running commands whose caller
	// waits for them to finish, as run_command does. They count apart from
	// the long-running ones start_command starts, and each ends at its
	// caller's timeout.
	maxForegroundCommandSessions = 32
	// maxForegroundCommandRuntime is the longest a foreground command runs,
	// whatever timeout its caller gives, longer than any run_command gives.
	maxForegroundCommandRuntime = 30 * time.Minute
	managedCommandCleanupAfter  = 30 * time.Minute
	managedCommandStopGraceTime = 2 * time.Second
	// managedCommandStopTimeout bounds stopping a command at its timeout,
	// which kills it managedCommandStopGraceTime after asking it to end.
	managedCommandStopTimeout = 10 * time.Second
	// maxFinishedCommandSessions bounds the finished commands of each kind
	// whose output is kept, each up to maxManagedCommandOutput; the oldest
	// go first. The kinds count apart, so that many run_command calls never
	// push out the last output of a dev server that stopped.
	maxFinishedCommandSessions = 32
	// maxCommandWait bounds one wait for a command to finish, below the
	// host client's request timeout. The host waits longer in several.
	maxCommandWait = 5 * time.Minute
	// foregroundOutputDelay is how long a foreground command's output is
	// read after its shell exits. A process it leaves running, such as a
	// daemon started with setsid, may hold the output open for good, and
	// the command would run on, holding its place among
	// maxForegroundCommandSessions, for as long.
	foregroundOutputDelay = time.Second
)

var (
	errCommandSessionNotFound = errors.New("command session not found")
	errTooManyCommandSessions = errors.New("too many running command sessions")
	errNoWorkingDirectory     = errors.New("cannot run in that working directory")
	commandSessions           = newCommandSessionManager(maxManagedCommandOutput, maxManagedCommandSessions, managedCommandCleanupAfter)
)

type commandSessionManager struct {
	mu            sync.Mutex
	sessions      map[string]*managedCommand
	maxOutput     int
	maxSessions   int
	maxForeground int
	cleanupAfter  time.Duration
}

type managedCommand struct {
	mu            sync.Mutex
	id            string
	command       string
	cwd           string
	cmd           *exec.Cmd
	pid           int
	status        string
	exitCode      *int
	errorMessage  string
	startedAt     time.Time
	finishedAt    *time.Time
	stopRequested bool
	output        *commandOutputBuffer
	done          chan struct{}
	// foreground is a command its caller waits for, as run_command does.
	foreground bool
	// stopsAt is when a foreground command is stopped if it still runs,
	// which deadline does.
	stopsAt  *time.Time
	deadline *time.Timer
}

type commandSessionResult struct {
	CommandID  string `json:"command_id"`
	Command    string `json:"command"`
	CWD        string `json:"cwd"`
	Status     string `json:"status"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	// StopsAt is when a foreground command is stopped if it still runs,
	// which tells the host that the agent stops it.
	StopsAt string `json:"stops_at,omitempty"`
	Cursor  int64  `json:"cursor"`
}

type commandOutputResult struct {
	CommandID  string `json:"command_id"`
	Status     string `json:"status"`
	Output     string `json:"output"`
	Cursor     int64  `json:"cursor"`
	NextCursor int64  `json:"next_cursor"`
	Truncated  bool   `json:"truncated"`
	HasMore    bool   `json:"has_more"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Error      string `json:"error,omitempty"`
}

type commandOutputBuffer struct {
	mu     sync.Mutex
	data   []byte
	start  int64
	next   int64
	max    int
	notify chan struct{}
}

func newCommandSessionManager(maxOutput, maxSessions int, cleanupAfter time.Duration) *commandSessionManager {
	return &commandSessionManager{
		sessions:      make(map[string]*managedCommand),
		maxOutput:     maxOutput,
		maxSessions:   maxSessions,
		maxForeground: maxForegroundCommandSessions,
		cleanupAfter:  cleanupAfter,
	}
}

// Start starts a long-running command, such as a dev server, which counts
// against maxSessions while it runs.
func (m *commandSessionManager) Start(command, cwd string) (*commandSessionResult, error) {
	return m.start(command, cwd, false, 0)
}

// StartForeground starts a command its caller waits for, which counts
// against maxForeground while it runs and is stopped once timeout has
// passed, or maxForegroundCommandRuntime when that is shorter or timeout
// is not given. The agent stops it, so that it ends even when its caller
// is gone.
func (m *commandSessionManager) StartForeground(command, cwd string, timeout time.Duration) (*commandSessionResult, error) {
	if timeout <= 0 || timeout > maxForegroundCommandRuntime {
		timeout = maxForegroundCommandRuntime
	}
	return m.start(command, cwd, true, timeout)
}

func (m *commandSessionManager) start(command, cwd string, foreground bool, timeout time.Duration) (*commandSessionResult, error) {
	if command == "" {
		return nil, errors.New("command is required")
	}
	if cwd == "" {
		cwd = workspaceRoot
	}
	if info, err := os.Stat(cwd); err != nil {
		return nil, fmt.Errorf("%w: %w", errNoWorkingDirectory, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", errNoWorkingDirectory, cwd)
	}

	id, err := newCommandSessionID()
	if err != nil {
		return nil, fmt.Errorf("generating command session id: %w", err)
	}

	session := &managedCommand{
		id:         id,
		command:    command,
		cwd:        cwd,
		status:     "starting",
		startedAt:  time.Now().UTC(),
		output:     newCommandOutputBuffer(m.maxOutput),
		done:       make(chan struct{}),
		foreground: foreground,
	}
	limit := m.maxSessions
	if foreground {
		limit = m.maxForeground
	}

	m.mu.Lock()
	m.pruneLocked(time.Now().UTC())
	if m.runningSessionsLocked(foreground) >= limit {
		m.mu.Unlock()
		return nil, errTooManyCommandSessions
	}
	m.sessions[id] = session
	m.mu.Unlock()

	cmd := exec.Command(commandShell, "-lc", command)
	cmd.Dir = cwd
	cmd.Env = processEnv()
	cmd.SysProcAttr = commandSysProcAttr()
	cmd.Stdout = session.output
	cmd.Stderr = session.output
	if foreground {
		cmd.WaitDelay = foregroundOutputDelay
	}

	if err := cmd.Start(); err != nil {
		m.remove(id)
		return nil, fmt.Errorf("starting command with %s: %w", commandShell, err)
	}

	session.mu.Lock()
	session.cmd = cmd
	session.pid = cmd.Process.Pid
	session.status = "running"
	if foreground {
		stopsAt := time.Now().UTC().Add(timeout)
		session.stopsAt = &stopsAt
		session.deadline = time.AfterFunc(timeout, session.stopAtDeadline)
	}
	session.mu.Unlock()

	go session.wait()

	result := session.snapshot()
	return &result, nil
}

// Wait returns a command's status once it has finished, or once wait
// (at most maxCommandWait) has passed while it is still running.
func (m *commandSessionManager) Wait(ctx context.Context, commandID string, wait time.Duration) (*commandSessionResult, error) {
	session, err := m.get(commandID)
	if err != nil {
		return nil, err
	}
	if wait > 0 {
		timer := time.NewTimer(min(wait, maxCommandWait))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for command: %w", ctx.Err())
		case <-session.done:
		case <-timer.C:
		}
	}
	result := session.snapshot()
	return &result, nil
}

func (m *commandSessionManager) ReadOutput(ctx context.Context, commandID string, cursor int64, maxBytes, waitMS int) (*commandOutputResult, error) {
	session, err := m.get(commandID)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = defaultCommandReadBytes
	}
	if maxBytes > maxCommandReadBytes {
		maxBytes = maxCommandReadBytes
	}
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > 5000 {
		waitMS = 5000
	}

	deadline := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
	defer deadline.Stop()

	for {
		result, notify := session.outputSnapshot(cursor, maxBytes)
		if result.Output != "" || result.Status != "running" || waitMS == 0 {
			return &result, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("reading command output: %w", ctx.Err())
		case <-notify:
		case <-session.done:
		case <-deadline.C:
			result, _ := session.outputSnapshot(cursor, maxBytes)
			return &result, nil
		}
	}
}

func (m *commandSessionManager) Stop(ctx context.Context, commandID string) (*commandSessionResult, error) {
	session, err := m.get(commandID)
	if err != nil {
		return nil, err
	}
	if err := session.stop(ctx); err != nil {
		return nil, err
	}
	result := session.snapshot()
	return &result, nil
}

func (m *commandSessionManager) get(commandID string) (*managedCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[commandID]
	if !ok {
		return nil, errCommandSessionNotFound
	}
	return session, nil
}

func (m *commandSessionManager) remove(commandID string) {
	m.mu.Lock()
	delete(m.sessions, commandID)
	m.mu.Unlock()
}

// runningSessionsLocked counts the running commands that are foreground
// ones, or that are not.
func (m *commandSessionManager) runningSessionsLocked(foreground bool) int {
	running := 0
	for _, session := range m.sessions {
		if session.foreground == foreground && session.isActive() {
			running++
		}
	}
	return running
}

// pruneLocked drops the finished commands kept longer than cleanupAfter,
// and of each kind all but the newest maxFinishedCommandSessions.
func (m *commandSessionManager) pruneLocked(now time.Time) {
	type finished struct {
		id string
		at time.Time
	}
	kept := map[bool][]finished{}
	for id, session := range m.sessions {
		finishedAt := session.finishedAtTime()
		switch {
		case finishedAt == nil:
		case now.Sub(*finishedAt) > m.cleanupAfter:
			delete(m.sessions, id)
		default:
			kept[session.foreground] = append(kept[session.foreground], finished{id, *finishedAt})
		}
	}
	for _, list := range kept {
		if len(list) <= maxFinishedCommandSessions {
			continue
		}
		slices.SortFunc(list, func(a, b finished) int { return a.at.Compare(b.at) })
		for _, f := range list[:len(list)-maxFinishedCommandSessions] {
			delete(m.sessions, f.id)
		}
	}
}
