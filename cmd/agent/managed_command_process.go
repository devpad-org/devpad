package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// terminalOutputDelay is how long a terminal's output is read after its
// command exits, before the terminal is closed: a process the command left
// running may hold it open for good.
const terminalOutputDelay = time.Second

// The sizes a command's terminal may have: any other is brought inside.
const (
	defaultTTYCols = 120
	defaultTTYRows = 30
	minTTYCols     = 20
	maxTTYCols     = 500
	minTTYRows     = 5
	maxTTYRows     = 200
)

// startInTerminal starts cmd in a terminal of its own, as a shell in the
// terminal panel runs, so that it colours its output and shows progress as
// it would there. What it writes to the terminal goes to the command's
// output until the terminal is closed. The terminal makes it a session
// leader, so its process group is its pid, as with commandSysProcAttr.
func (s *managedCommand) startInTerminal(cmd *exec.Cmd, size ttySize) error {
	cmd.Env = processEnv("TERM=xterm-256color", "COLORTERM=truecolor")
	cols, rows := size.Cols, size.Rows
	if cols == 0 || rows == 0 {
		cols, rows = defaultTTYCols, defaultTTYRows
	}
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: min(max(cols, minTTYCols), maxTTYCols),
		Rows: min(max(rows, minTTYRows), maxTTYRows),
	})
	if err != nil {
		return err
	}
	if tty, err = pollableFile(tty); err != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		return fmt.Errorf("reading the command's terminal: %w", err)
	}
	s.tty = tty
	s.copied = make(chan struct{})
	go func() {
		defer close(s.copied)
		// Reading ends with an error once the terminal is closed, or every
		// process that had it open has gone (EIO).
		_, _ = io.Copy(s.output, tty)
	}()
	return nil
}

// pollableFile is f made non-blocking, so that closing it ends a read that
// waits on it. The pty package leaves its terminal blocking, where a read
// would wait for as long as something the command left keeps the terminal
// open. f is closed; the file returned has a descriptor of its own, closed
// on exec, so that no other command inherits the terminal.
func pollableFile(f *os.File) (*os.File, error) {
	syscall.ForkLock.RLock()
	fd, err := syscall.Dup(int(f.Fd()))
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), f.Name()), nil
}

func (s *managedCommand) wait() {
	err := s.cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command exited 0, and something it left running held its
		// output open past foregroundOutputDelay.
		err = nil
	}
	if s.tty != nil {
		select {
		case <-s.copied:
		case <-time.After(terminalOutputDelay):
		}
		_ = s.tty.Close()
		<-s.copied
	}

	s.output.end()

	s.mu.Lock()
	defer s.mu.Unlock()

	finishedAt := time.Now().UTC()
	s.finishedAt = &finishedAt
	if s.deadline != nil {
		s.deadline.Stop()
	}
	if s.stopRequested {
		s.status = "stopped"
	} else {
		s.status = "exited"
	}

	if err == nil {
		code := 0
		s.exitCode = &code
	} else if exitErr, ok := err.(*exec.ExitError); ok {
		code := exitErr.ExitCode()
		s.exitCode = &code
	} else {
		s.errorMessage = err.Error()
	}

	close(s.done)
	s.output.signal()
}

// stop asks the command to end, kills it if it has not after
// managedCommandStopGraceTime, and returns once it has ended. A command
// another stop is already ending is not asked again, but this stop still
// waits for it to end, and kills it in its turn, since the other stop may
// have given up: so a stop that returns nil has always seen the command end.
func (s *managedCommand) stop(ctx context.Context) error {
	s.mu.Lock()
	ask := false
	switch s.status {
	case "running", "starting":
		s.stopRequested = true
		s.status = "stopping"
		ask = true
	case "stopping":
	default:
		s.mu.Unlock()
		return nil
	}
	pid := s.pid
	done := s.done
	s.mu.Unlock()

	if ask {
		if err := signalProcessGroup(pid, syscall.SIGTERM); err != nil {
			return fmt.Errorf("stopping command: %w", err)
		}
	}

	timer := time.NewTimer(managedCommandStopGraceTime)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return fmt.Errorf("stopping command: %w", ctx.Err())
	case <-done:
		return nil
	case <-timer.C:
	}

	if err := signalProcessGroup(pid, syscall.SIGKILL); err != nil {
		return fmt.Errorf("killing command: %w", err)
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("waiting for killed command: %w", ctx.Err())
	case <-done:
		return nil
	}
}

// stopAtDeadline stops a foreground command whose timeout is up.
func (s *managedCommand) stopAtDeadline() {
	ctx, cancel := context.WithTimeout(context.Background(), managedCommandStopTimeout)
	defer cancel()
	if err := s.stop(ctx); err != nil {
		log.Printf("stopping command %s at its timeout: %v", s.id, err)
	}
}

func (s *managedCommand) isActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return commandStatusActive(s.status)
}

// commandStatusActive is whether a command with this status has yet to end.
func commandStatusActive(status string) bool {
	return status == "starting" || status == "running" || status == "stopping"
}

func (s *managedCommand) finishedAtTime() *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finishedAt == nil {
		return nil
	}
	finishedAt := *s.finishedAt
	return &finishedAt
}

func (s *managedCommand) snapshot() commandSessionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := commandSessionResult{
		CommandID: s.id,
		Command:   s.command,
		CWD:       s.cwd,
		Status:    s.status,
		ExitCode:  cloneInt(s.exitCode),
		Error:     s.errorMessage,
		StartedAt: s.startedAt.Format(time.RFC3339Nano),
		Cursor:    s.output.nextCursor(),
		Source:    s.source,
		Name:      s.name,
	}
	if s.finishedAt != nil {
		result.FinishedAt = s.finishedAt.Format(time.RFC3339Nano)
	}
	if s.stopsAt != nil {
		result.StopsAt = s.stopsAt.Format(time.RFC3339Nano)
	}
	return result
}

func (s *managedCommand) outputSnapshot(cursor int64, maxBytes int) (commandOutputResult, <-chan struct{}) {
	output, effectiveCursor, nextCursor, truncated, hasMore, notify := s.output.snapshot(cursor, maxBytes)
	status := s.snapshot()

	return commandOutputResult{
		CommandID:  s.id,
		Status:     status.Status,
		Output:     output,
		Cursor:     effectiveCursor,
		NextCursor: nextCursor,
		Truncated:  truncated,
		HasMore:    hasMore,
		ExitCode:   status.ExitCode,
		Error:      status.Error,
	}, notify
}

func commandSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

func signalProcessGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return errors.New("command process has not started")
	}
	err := syscall.Kill(-pid, sig)
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

func killCommandProcessGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return signalProcessGroup(cmd.Process.Pid, sig)
}

func newCommandSessionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "cmd_" + hex.EncodeToString(raw[:]), nil
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}
