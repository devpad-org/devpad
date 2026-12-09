package tools

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/ai/domain"
)

const (
	// run_command waits this long for a command to finish unless the call
	// asks for another timeout_seconds, at most maxRunCommandSeconds. A
	// command still running then is stopped.
	defaultRunCommandSeconds = 120
	maxRunCommandSeconds     = 600
	// commandWaitChunk is the longest one request to the agent waits, which
	// the agent holds to five minutes, below its client's request timeout.
	commandWaitChunk = 5 * time.Minute
	// minCommandPoll paces the waits on an agent that answers at once, as
	// one from before agents could wait does.
	minCommandPoll = 250 * time.Millisecond
	// defaultCommandReadBytes is what read_command_output returns unless
	// asked for less; it returns at most maxToolTextBytes.
	defaultCommandReadBytes = 12 * 1024
	// commandStopTimeout bounds stopping a command, which the agent kills
	// two seconds after asking it to end.
	commandStopTimeout = 10 * time.Second
)

// commandSecond is the unit timeout_seconds counts in, which tests shorten.
var commandSecond = time.Second

// runCommand runs a command as a managed command and waits for it to
// finish, so that output too long to return stays readable by cursor. A
// command that runs past maxToolWait runs on until its timeout, when the
// agent stops it, and the call returns for the agent to wait on it again.
func (e *WorkspaceExecutor) runCommand(ctx context.Context, userID, workspaceID int64, params map[string]any) domain.ToolResultPart {
	command, _ := params["command"].(string)
	if command == "" {
		return toolFailure("run_command", "Error: command is required")
	}
	cwd, _ := params["cwd"].(string)
	seconds := defaultRunCommandSeconds
	if value, ok := countParam(params, "timeout_seconds"); ok {
		seconds = min(value, maxRunCommandSeconds)
	}

	timeout := time.Duration(seconds) * commandSecond
	started, err := e.ws.StartForegroundCommand(ctx, userID, workspaceID, command, cwd, timeout)
	if err != nil {
		return commandStartFailure("run_command", err)
	}
	if started == nil {
		return toolFailure("run_command", "Error: empty command start response")
	}
	wait := min(timeout, maxToolWait)
	status, err := e.waitForExit(ctx, userID, workspaceID, started.CommandID, wait)
	if err != nil {
		// The command must not outlive the call that ran it, such as one
		// whose run was cancelled.
		e.stopCommandQuietly(ctx, userID, workspaceID, started.CommandID)
		return toolFailure("run_command", "Error: %v", err)
	}
	if commandActive(status.Status) && timeout > wait {
		if started.StopsAt == "" {
			// An agent from before it stopped commands at their timeout
			// leaves that to devpad, until its workspace restarts with a
			// new one.
			e.stopCommandAfter(userID, workspaceID, started.CommandID, timeout-wait)
		}
		output, err := e.commandOutput(ctx, userID, workspaceID, started.CommandID, 0, status.Cursor, maxToolTextBytes)
		if err != nil {
			// Nothing else knows the command's id to wait on it.
			e.stopCommandQuietly(ctx, userID, workspaceID, started.CommandID)
			return toolFailure("run_command", "Error reading the command's output: %v", err)
		}
		message := fmt.Sprintf("The command is still running after %s. It runs on until it ends, or until its timeout_seconds of %d are up, when it is stopped. Wait for it with read_command_output: command_id %q, wait_for_exit true, cursor %d for only the output after what is here.", waitText(wait), seconds, started.CommandID, status.Cursor)
		if output != "" {
			message += "\n" + output
		}
		return toolSuccess("run_command", message)
	}
	// Only its timeout stops a command before the call returns, as nothing
	// else knows its id yet: devpad here, or the agent as the wait ends.
	timedOut := commandActive(status.Status) || status.Status == "stopped"
	var stopErr error
	if commandActive(status.Status) {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandStopTimeout)
		stopped, err := e.ws.StopCommand(stopCtx, userID, workspaceID, started.CommandID)
		cancel()
		if err != nil {
			stopErr = err
		} else if stopped != nil {
			status = stopped
		}
	}

	output, err := e.commandOutput(ctx, userID, workspaceID, started.CommandID, 0, status.Cursor, maxToolTextBytes)
	if err != nil {
		return toolFailure("run_command", "Error reading the command's output: %v", err)
	}
	var message string
	switch {
	case timedOut && stopErr != nil:
		message = fmt.Sprintf("Command timed out after %s, and stopping it failed: %v. Stop it with stop_command, command_id %q.", plural(seconds, "second", "seconds"), stopErr, started.CommandID)
	case timedOut:
		message = fmt.Sprintf("Command timed out after %s and was stopped. Give a command that takes longer a higher timeout_seconds, at most %d, or run it with start_command.", plural(seconds, "second", "seconds"), maxRunCommandSeconds)
	case status.ExitCode == nil:
		message = "Command failed"
		if status.Error != "" {
			message += ": " + status.Error
		}
	case *status.ExitCode != 0:
		message = fmt.Sprintf("Command failed (exit code %d):", *status.ExitCode)
	default:
		return toolSuccess("run_command", output)
	}
	if output != "" {
		message += "\n" + output
	}
	return toolFailure("run_command", "%s", message)
}

// stopCommandAfter stops a command once after has passed: by then it may
// have ended, or been stopped already, which stopping again changes
// nothing about.
func (e *WorkspaceExecutor) stopCommandAfter(userID, workspaceID int64, commandID string, after time.Duration) {
	time.AfterFunc(after, func() {
		ctx, cancel := context.WithTimeout(context.Background(), commandStopTimeout)
		defer cancel()
		if _, err := e.ws.StopCommand(ctx, userID, workspaceID, commandID); err != nil {
			log.Printf("workspace %d: stopping command %s at its timeout: %v", workspaceID, commandID, err)
		}
	})
}

// waitText writes a wait in whole minutes when it is one, else in seconds.
func waitText(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return plural(int(d/time.Minute), "minute", "minutes")
	}
	return plural(int(d/time.Second), "second", "seconds")
}

// commandStartFailure reports a command that could not start, saying what
// to do when the workspace already runs as many commands of its kind as it
// may: run_command's and start_command's count apart.
func commandStartFailure(toolName string, err error) domain.ToolResultPart {
	var agentErr *agent.AgentError
	if errors.As(err, &agentErr) && agentErr.StatusCode == http.StatusTooManyRequests {
		if toolName == "run_command" {
			return toolFailure(toolName, "Error: %v. Commands run_command left running count until they finish or their timeout_seconds are up: wait for one with read_command_output's wait_for_exit, or stop one you no longer need with stop_command, then try again.", err)
		}
		return toolFailure(toolName, "Error: %v. Commands started with start_command count until they finish: stop one you no longer need with stop_command, then try again.", err)
	}
	return toolFailure(toolName, "Error: %v", err)
}

// commandActive reports whether a command with this status has yet to
// finish.
func commandActive(status string) bool {
	return status == "starting" || status == "running" || status == "stopping"
}

// waitForExit returns a command's status once it has finished, or once
// wait has passed while it still runs, waiting in requests short enough for
// the agent to hold each.
func (e *WorkspaceExecutor) waitForExit(ctx context.Context, userID, workspaceID int64, commandID string, wait time.Duration) (*agent.ManagedCommand, error) {
	deadline := time.Now().Add(wait)
	for {
		chunk := max(min(time.Until(deadline), commandWaitChunk), 0)
		began := time.Now()
		status, err := e.ws.WaitCommand(ctx, userID, workspaceID, commandID, chunk)
		if err != nil {
			return nil, err
		}
		if status == nil {
			return nil, errors.New("empty command status response")
		}
		if !commandActive(status.Status) || chunk == 0 {
			return status, nil
		}
		if pause := min(chunk, minCommandPoll) - time.Since(began); pause > 0 {
			timer := time.NewTimer(pause)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, fmt.Errorf("waiting for the command: %w", ctx.Err())
			case <-timer.C:
			}
		}
	}
}

// stopCommandQuietly stops a command even once ctx is done, logging a
// failure rather than returning it: the agent still stops the command at
// its timeout.
func (e *WorkspaceExecutor) stopCommandQuietly(ctx context.Context, userID, workspaceID int64, commandID string) {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandStopTimeout)
	defer cancel()
	if _, err := e.ws.StopCommand(stopCtx, userID, workspaceID, commandID); err != nil {
		log.Printf("workspace %d: stopping command %s after its call ended: %v", workspaceID, commandID, err)
	}
}

// commandOutput returns a command's output from cursor from to cursor end:
// all of it when it fits in budget bytes, else its start and its end, where
// builds and tests report what failed, with a note of the part left out,
// which read_command_output can read.
func (e *WorkspaceExecutor) commandOutput(ctx context.Context, userID, workspaceID int64, commandID string, from, end int64, budget int) (string, error) {
	// read returns size bytes from cursor, none of them past end: a command
	// still running has printed more since its status gave end, which the
	// caller's next read, from end, will show. It reports whether the text
	// is the bytes between the read's cursors, as exactRead does.
	read := func(cursor int64, size int) (*agent.CommandOutput, bool, error) {
		if size <= 0 {
			// A read of no bytes would get the agent's default size
			// instead, as a budget too small to share out asks for.
			return &agent.CommandOutput{CommandID: commandID, Cursor: cursor, NextCursor: cursor}, true, nil
		}
		out, err := e.ws.ReadCommandOutput(ctx, userID, workspaceID, commandID, agent.CommandOutputOptions{Cursor: cursor, MaxBytes: size})
		if err == nil && out == nil {
			err = errors.New("empty command output response")
		}
		if err != nil {
			return nil, false, err
		}
		if out.NextCursor > end && exactRead(out) {
			keep := max(end-out.Cursor, 0)
			out.Output = out.Output[:keep]
			out.NextCursor = out.Cursor + keep
		}
		return out, boundOutput(out, size), nil
	}
	if end <= from {
		// Nothing to read, and a read of no bytes would get the agent's
		// default size instead.
		return "", nil
	}
	if end-from <= int64(budget) {
		out, _, err := read(from, int(end-from))
		if err != nil {
			return "", err
		}
		return lostOutputNote(out) + out.Output, nil
	}

	headSize := budget / 4
	tailSize := budget - headSize
	head, headExact, err := read(from, headSize)
	if err != nil {
		return "", err
	}
	tail, tailExact, err := read(end-int64(tailSize), tailSize)
	if err != nil {
		return "", err
	}
	headText, headEnd := headLines(head, headExact)
	tailText, tailStart := tailLines(tail, tailExact)
	// Output the agent no longer keeps moves a read past where it was
	// asked to start, even past end, and an agent may send any cursors.
	headEnd = min(max(headEnd, from), end)
	tailStart = min(max(tailStart, from), end)
	if tailStart < headEnd {
		// The head started late, at the oldest output the agent keeps,
		// and ran on into the tail.
		if tailExact {
			tailText = tailText[min(headEnd-tailStart, int64(len(tailText))):]
		}
		tailStart = headEnd
	}
	tailNote := ""
	if tail.Truncated && (!head.Truncated || tail.Cursor > head.Cursor) {
		tailNote = lostOutputNote(tail)
	}
	gap := "\n"
	if tailStart > headEnd {
		gap = fmt.Sprintf("\n\n[… %d bytes of output left out here. Read them with read_command_output: command_id %q, cursor %d; they end at cursor %d.]\n\n", tailStart-headEnd, commandID, headEnd, tailStart)
	}
	return lostOutputNote(head) + strings.TrimSuffix(headText, "\n") + gap + tailNote + tailText, nil
}

// boundOutput keeps a read's text within size bytes, which an agent that
// ignores max_bytes would send more than, as would output that is not
// UTF-8, whose every such byte the agent sends as a three-byte U+FFFD. It
// reports whether the read was exact (exactRead) before the cut, as a read
// that was not can look exact once cut.
func boundOutput(out *agent.CommandOutput, size int) bool {
	exact := exactRead(out)
	if len(out.Output) > size {
		out.Output = domain.CutText(out.Output, size)
		if exact {
			out.NextCursor = out.Cursor + int64(len(out.Output))
		}
	}
	return exact
}

// lostOutputNote says when a read starts later than asked because the agent
// no longer keeps the output before it.
func lostOutputNote(out *agent.CommandOutput) string {
	if !out.Truncated {
		return ""
	}
	return fmt.Sprintf("[Output before cursor %d is no longer kept.]\n", out.Cursor)
}

// headLines cuts an exact read after its last whole line, when that keeps
// at least half of it, and returns the cursor where what it keeps ends.
func headLines(out *agent.CommandOutput, exact bool) (string, int64) {
	text := out.Output
	if !exact {
		return text, out.NextCursor
	}
	if i := strings.LastIndexByte(text, '\n'); i >= len(text)/2 {
		return text[:i+1], out.Cursor + int64(i+1)
	}
	return text, out.NextCursor
}

// tailLines cuts an exact read before its first whole line, when that
// keeps at least half of it, and returns the cursor where what it keeps
// starts.
func tailLines(out *agent.CommandOutput, exact bool) (string, int64) {
	text := out.Output
	if !exact {
		return text, out.Cursor
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 && i < len(text)/2 {
		return text[i+1:], out.Cursor + int64(i+1)
	}
	return text, out.Cursor
}

// exactRead reports whether a read's text is the bytes between its cursors.
// The agent replaces bytes that are not UTF-8, as a read cut through a
// character starts or ends with, which shifts the text against the cursors.
func exactRead(out *agent.CommandOutput) bool {
	return int64(len(out.Output)) == out.NextCursor-out.Cursor
}

func (e *WorkspaceExecutor) startCommand(ctx context.Context, userID, workspaceID int64, params map[string]any) domain.ToolResultPart {
	command, _ := params["command"].(string)
	if command == "" {
		return toolFailure("start_command", "Error: command is required")
	}
	cwd, _ := params["cwd"].(string)

	result, err := e.ws.StartCommand(ctx, userID, workspaceID, agent.CommandSourceAgent, command, cwd)
	if err != nil {
		return commandStartFailure("start_command", err)
	}
	return marshalToolResponse("start_command", result)
}

func (e *WorkspaceExecutor) readCommandOutput(ctx context.Context, userID, workspaceID int64, params map[string]any) domain.ToolResultPart {
	commandID, _ := params["command_id"].(string)
	if commandID == "" {
		return toolFailure("read_command_output", "Error: command_id is required")
	}

	opts := agent.CommandOutputOptions{MaxBytes: defaultCommandReadBytes}
	if value, ok := params["cursor"].(float64); ok {
		opts.Cursor = max(int64(value), 0)
	}
	if value, ok := countParam(params, "max_bytes"); ok {
		opts.MaxBytes = min(value, maxToolTextBytes)
	}
	if value, ok := params["wait_ms"].(float64); ok {
		opts.WaitMS = int(value)
	}
	if untilExit, _ := params["wait_for_exit"].(bool); untilExit {
		return e.readCommandOutputAtExit(ctx, userID, workspaceID, commandID, opts)
	}

	result, err := e.ws.ReadCommandOutput(ctx, userID, workspaceID, commandID, opts)
	if err != nil {
		return toolFailure("read_command_output", "Error: %v", err)
	}
	if result == nil {
		return toolFailure("read_command_output", "Error: empty command output response")
	}
	boundOutput(result, opts.MaxBytes)
	return marshalToolResponse("read_command_output", result)
}

// readCommandOutputAtExit waits for a command to exit, for up to the call's
// wait_ms, and returns its output since the call's cursor as run_command
// would: its start and end when it is too long.
func (e *WorkspaceExecutor) readCommandOutputAtExit(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) domain.ToolResultPart {
	wait := maxToolWait
	if opts.WaitMS > 0 {
		wait = min(time.Duration(opts.WaitMS)*time.Millisecond, maxToolWait)
	}
	status, err := e.waitForExit(ctx, userID, workspaceID, commandID, wait)
	if err != nil {
		return toolFailure("read_command_output", "Error: %v", err)
	}
	from := min(opts.Cursor, status.Cursor)
	output, err := e.commandOutput(ctx, userID, workspaceID, commandID, from, status.Cursor, opts.MaxBytes)
	if err != nil {
		return toolFailure("read_command_output", "Error: %v", err)
	}
	return marshalToolResponse("read_command_output", agent.CommandOutput{
		CommandID:  commandID,
		Status:     status.Status,
		Output:     output,
		Cursor:     from,
		NextCursor: status.Cursor,
		ExitCode:   status.ExitCode,
		Error:      status.Error,
	})
}

func (e *WorkspaceExecutor) commandStatus(ctx context.Context, userID, workspaceID int64, params map[string]any) domain.ToolResultPart {
	commandID, _ := params["command_id"].(string)
	if commandID == "" {
		return toolFailure("command_status", "Error: command_id is required")
	}

	result, err := e.ws.CommandStatus(ctx, userID, workspaceID, commandID)
	if err != nil {
		return toolFailure("command_status", "Error: %v", err)
	}
	return marshalToolResponse("command_status", result)
}

func (e *WorkspaceExecutor) stopCommand(ctx context.Context, userID, workspaceID int64, params map[string]any) domain.ToolResultPart {
	commandID, _ := params["command_id"].(string)
	if commandID == "" {
		return toolFailure("stop_command", "Error: command_id is required")
	}

	result, err := e.ws.StopCommand(ctx, userID, workspaceID, commandID)
	if err != nil {
		return toolFailure("stop_command", "Error: %v", err)
	}
	return marshalToolResponse("stop_command", result)
}
