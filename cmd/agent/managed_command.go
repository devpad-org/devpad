package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultCommandReadBytes   = 12 * 1024
	maxCommandReadBytes       = 64 * 1024
	maxManagedCommandOutput   = 1024 * 1024
	maxManagedCommandSessions = 8
	// maxRunCommandSessions bounds the run configurations running at once,
	// which count apart from the commands agents and setup start, so that
	// neither keeps the other from starting.
	maxRunCommandSessions = 8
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
	errBadCommandName         = errors.New("a run configuration's command needs a name, and only it has one")
	commandSessions           = newCommandSessionManager(maxManagedCommandOutput, maxManagedCommandSessions, managedCommandCleanupAfter)
)

type commandSessionManager struct {
	mu            sync.Mutex
	sessions      map[string]*managedCommand
	maxOutput     int
	maxSessions   int
	maxForeground int
	maxRun        int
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
	// source says who started the command (commandSourceRun and the rest),
	// and name which run configuration it runs, for a run's command only.
	source string
	name   string
	// tty is the terminal a run configuration's command runs in, whose
	// output a goroutine copies into output until copied is closed.
	tty    *os.File
	copied chan struct{}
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
	// Source and Name are what the command was started with.
	Source string `json:"source,omitempty"`
	Name   string `json:"name,omitempty"`
}

// Who started a command, which the host says. A command started without
// one, as by a host from before sources, has none.
const (
	// commandSourceRun is a run configuration the user started, which has
	// a name, runs in a terminal and counts apart from the others.
	commandSourceRun = "run"
	// commandSourceAgent is a long-running command an AI agent started.
	commandSourceAgent = "agent"
	// commandSourceSetup is a project's setup script.
	commandSourceSetup = "setup"
)

// commandStart is what a command is started with.
type commandStart struct {
	command string
	cwd     string
	// foreground is a command its caller waits for, which is stopped
	// once timeout has passed.
	foreground bool
	timeout    time.Duration
	source     string
	name       string
	// tty, when set, is the size of the terminal the command runs in.
	tty *ttySize
}

// ttySize is the size of a command's terminal.
type ttySize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// commandPool is which limit a command counts against: foreground
// commands, run configurations and the rest each have their own.
type commandPool int

const (
	poolBackground commandPool = iota
	poolForeground
	poolRun
)

func (s *managedCommand) pool() commandPool {
	switch {
	case s.foreground:
		return poolForeground
	case s.source == commandSourceRun:
		return poolRun
	}
	return poolBackground
}

// runningError refuses a run configuration that is already running, naming
// the command that runs it.
type runningError struct {
	running commandSessionResult
}

func (e *runningError) Error() string {
	return fmt.Sprintf("%s is already running", e.running.Name)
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
	// ended is set once the command has ended, after which reads no
	// longer hold back a character that ends what has been written.
	ended bool
}

func newCommandSessionManager(maxOutput, maxSessions int, cleanupAfter time.Duration) *commandSessionManager {
	return &commandSessionManager{
		sessions:      make(map[string]*managedCommand),
		maxOutput:     maxOutput,
		maxSessions:   maxSessions,
		maxForeground: maxForegroundCommandSessions,
		maxRun:        maxRunCommandSessions,
		cleanupAfter:  cleanupAfter,
	}
}

// Start starts a long-running command, such as a dev server, which counts
// against maxSessions while it runs.
func (m *commandSessionManager) Start(command, cwd string) (*commandSessionResult, error) {
	return m.start(commandStart{command: command, cwd: cwd})
}

// StartRun starts a run configuration's command, named after it, in a
// terminal of the size given, refusing one whose configuration already
// runs (a *runningError). It counts against maxRun while it runs.
func (m *commandSessionManager) StartRun(name, command, cwd string, size ttySize) (*commandSessionResult, error) {
	return m.start(commandStart{command: command, cwd: cwd, source: commandSourceRun, name: name, tty: &size})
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
	return m.start(commandStart{command: command, cwd: cwd, foreground: true, timeout: timeout})
}

// maxListedCommandBytes bounds each command's text in List, which says
// what each is rather than repeating a long script; its status has it all.
const maxListedCommandBytes = 4 << 10

// List returns the commands that are not foreground ones, running or kept
// since they finished, oldest first, each command's text cut short past
// maxListedCommandBytes.
func (m *commandSessionManager) List() []commandSessionResult {
	m.mu.Lock()
	m.pruneLocked(time.Now().UTC())
	sessions := make([]*managedCommand, 0, len(m.sessions))
	for _, session := range m.sessions {
		if !session.foreground {
			sessions = append(sessions, session)
		}
	}
	m.mu.Unlock()

	// By when each started, not its text: RFC 3339 drops trailing zeros
	// from fractions of a second, so the text sorts .1 after .12.
	slices.SortFunc(sessions, func(a, b *managedCommand) int {
		if c := a.startedAt.Compare(b.startedAt); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	list := make([]commandSessionResult, 0, len(sessions))
	for _, session := range sessions {
		result := session.snapshot()
		result.Command = clipCommandText(result.Command, maxListedCommandBytes)
		list = append(list, result)
	}
	return list
}

func (m *commandSessionManager) start(opts commandStart) (*commandSessionResult, error) {
	command, cwd, foreground := opts.command, opts.cwd, opts.foreground
	if command == "" {
		return nil, errors.New("command is required")
	}
	if (opts.source == commandSourceRun) != (opts.name != "") || foreground && opts.source == commandSourceRun {
		return nil, errBadCommandName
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
		source:     opts.source,
		name:       opts.name,
	}
	pool := session.pool()
	limit := m.maxSessions
	switch pool {
	case poolForeground:
		limit = m.maxForeground
	case poolRun:
		limit = m.maxRun
	}

	m.mu.Lock()
	m.pruneLocked(time.Now().UTC())
	if running := m.runningConfigurationLocked(opts.name); running != nil {
		m.mu.Unlock()
		return nil, &runningError{running: running.snapshot()}
	}
	if m.runningSessionsLocked(pool) >= limit {
		m.mu.Unlock()
		return nil, errTooManyCommandSessions
	}
	m.sessions[id] = session
	m.mu.Unlock()

	cmd := exec.Command(commandShell, "-lc", command)
	cmd.Dir = cwd
	if foreground {
		cmd.WaitDelay = foregroundOutputDelay
	}

	if opts.tty != nil {
		if err := session.startInTerminal(cmd, *opts.tty); err != nil {
			m.remove(id)
			return nil, fmt.Errorf("starting command with %s: %w", commandShell, err)
		}
	} else {
		cmd.Env = processEnv()
		cmd.SysProcAttr = commandSysProcAttr()
		cmd.Stdout = session.output
		cmd.Stderr = session.output
		if err := cmd.Start(); err != nil {
			m.remove(id)
			return nil, fmt.Errorf("starting command with %s: %w", commandShell, err)
		}
	}

	session.mu.Lock()
	session.cmd = cmd
	session.pid = cmd.Process.Pid
	session.status = "running"
	if foreground {
		stopsAt := time.Now().UTC().Add(opts.timeout)
		session.stopsAt = &stopsAt
		session.deadline = time.AfterFunc(opts.timeout, session.stopAtDeadline)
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
		// A command waits for output until it has ended: one stopping
		// may still write, and one asked for its output only to answer
		// at once would be asked again at once.
		if result.Output != "" || !commandStatusActive(result.Status) || waitMS == 0 {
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

// runningSessionsLocked counts the running commands of a pool.
func (m *commandSessionManager) runningSessionsLocked(pool commandPool) int {
	running := 0
	for _, session := range m.sessions {
		if session.pool() == pool && session.isActive() {
			running++
		}
	}
	return running
}

// runningConfigurationLocked is the command that runs the run
// configuration name, nil when none does or name is empty. One stopping
// still runs: a restart waits for it to end.
func (m *commandSessionManager) runningConfigurationLocked(name string) *managedCommand {
	if name == "" {
		return nil
	}
	for _, session := range m.sessions {
		if session.source == commandSourceRun && session.name == name && session.isActive() {
			return session
		}
	}
	return nil
}

// pruneLocked drops the finished commands kept longer than cleanupAfter,
// and of each kind all but the newest maxFinishedCommandSessions.
func (m *commandSessionManager) pruneLocked(now time.Time) {
	type finished struct {
		id string
		at time.Time
	}
	kept := map[commandPool][]finished{}
	for id, session := range m.sessions {
		finishedAt := session.finishedAtTime()
		switch {
		case finishedAt == nil:
		case now.Sub(*finishedAt) > m.cleanupAfter:
			delete(m.sessions, id)
		default:
			kept[session.pool()] = append(kept[session.pool()], finished{id, *finishedAt})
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

// clipCommandText cuts command short at a character's start once it is
// longer than limit bytes, marking where with an ellipsis.
func clipCommandText(command string, limit int) string {
	if len(command) <= limit {
		return command
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(command[cut]) {
		cut--
	}
	return command[:cut] + "…"
}
