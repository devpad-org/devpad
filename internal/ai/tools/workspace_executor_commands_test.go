package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

// fakeCommand is one managed command in a stubbed workspace.
type fakeCommand struct {
	output   string
	exitCode int
	// running is how many waits the command is still running for; -1 is
	// every wait.
	running int
	// dropped is how much of the output's start the agent no longer keeps.
	dropped int64
	// late is output the command prints after each status it reports, so
	// that reads find more than the status counts.
	late string

	// agentStops is an agent that stops a foreground command at its
	// timeout itself, as one from before it did not.
	agentStops bool

	command, cwd string
	foreground   bool
	timeout      time.Duration
	stopped      bool
	waits        []time.Duration
	reads        []agent.CommandOutputOptions
}

func (f *fakeCommand) ops() *stubWorkspaceOps {
	start := func(command, cwd string, foreground bool, timeout time.Duration) (*agent.ManagedCommand, error) {
		f.command, f.cwd, f.foreground, f.timeout = command, cwd, foreground, timeout
		started := &agent.ManagedCommand{CommandID: "cmd_1", Command: command, Status: "running"}
		if foreground && f.agentStops {
			started.StopsAt = time.Now().Add(timeout).Format(time.RFC3339Nano)
		}
		return started, nil
	}
	return &stubWorkspaceOps{
		startCommandFn: func(_ context.Context, _, _ int64, command, cwd string) (*agent.ManagedCommand, error) {
			return start(command, cwd, false, 0)
		},
		startForegroundFn: func(_ context.Context, _, _ int64, command, cwd string, timeout time.Duration) (*agent.ManagedCommand, error) {
			return start(command, cwd, true, timeout)
		},
		waitCommandFn: func(ctx context.Context, _, _ int64, _ string, wait time.Duration) (*agent.ManagedCommand, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			f.waits = append(f.waits, wait)
			status := f.status()
			if f.running > 0 {
				f.running--
			}
			return status, nil
		},
		readCommandOutputFn: func(_ context.Context, _, _ int64, _ string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
			f.reads = append(f.reads, opts)
			output := f.output + f.late
			end := int64(len(output))
			cursor := min(max(opts.Cursor, f.dropped), end)
			next := min(cursor+int64(opts.MaxBytes), end)
			return &agent.CommandOutput{
				CommandID:  "cmd_1",
				Status:     f.status().Status,
				Output:     output[cursor:next],
				Cursor:     cursor,
				NextCursor: next,
				Truncated:  opts.Cursor < f.dropped,
				HasMore:    next < end,
			}, nil
		},
		stopCommandFn: func(context.Context, int64, int64, string) (*agent.ManagedCommand, error) {
			f.stopped = true
			return f.status(), nil
		},
	}
}

func (f *fakeCommand) status() *agent.ManagedCommand {
	status := &agent.ManagedCommand{CommandID: "cmd_1", Command: f.command, Cursor: int64(len(f.output))}
	switch {
	case f.stopped:
		status.Status = "stopped"
		code := -1
		status.ExitCode = &code
	case f.running != 0:
		status.Status = "running"
	default:
		status.Status = "exited"
		code := f.exitCode
		status.ExitCode = &code
	}
	return status
}

// numberedLines is output of n lines of ten bytes each, "line 0000\n" first.
func numberedLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %04d\n", i)
	}
	return b.String()
}

func shortenCommandSecond(t *testing.T) {
	t.Helper()
	saved := commandSecond
	commandSecond = time.Millisecond
	t.Cleanup(func() { commandSecond = saved })
}

func TestRunCommandWaitsForTheCommandAndReturnsItsOutput(t *testing.T) {
	f := &fakeCommand{output: "ok\n"}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./...","cwd":"backend"}`)))

	if result.IsError || result.Content != "ok\n" {
		t.Fatalf("expected the command's output, got %+v", result)
	}
	if !f.foreground {
		t.Fatal("started the command as a long-running one, which counts against start_command's limit")
	}
	if f.command != "go test ./..." || f.cwd != "backend" {
		t.Fatalf("started %q in %q", f.command, f.cwd)
	}
	if f.timeout != 120*time.Second {
		t.Fatalf("expected the agent told the default timeout of two minutes, got %s", f.timeout)
	}
	if len(f.waits) != 1 || f.waits[0] <= 119*time.Second || f.waits[0] > 120*time.Second {
		t.Fatalf("expected one wait of the default two minutes, got %v", f.waits)
	}
	if f.stopped {
		t.Fatal("stopped a command that finished")
	}
}

func TestRunCommandWaitsForTheTimeoutItIsGiven(t *testing.T) {
	f := &fakeCommand{}
	NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"make","timeout_seconds":30}`)))

	if len(f.waits) != 1 || f.waits[0] <= 29*time.Second || f.waits[0] > 30*time.Second {
		t.Fatalf("expected one wait of 30 seconds, got %v", f.waits)
	}
}

func TestRunCommandTakesATimeoutOfZeroAsTheDefault(t *testing.T) {
	// Some models fill each optional parameter, with 0 or null.
	for _, timeout := range []string{`0`, `null`, `-5`} {
		f := &fakeCommand{}
		NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"npm install","timeout_seconds":`+timeout+`}`)))

		if f.timeout != 120*time.Second {
			t.Fatalf("timeout_seconds %s: expected the agent told the default timeout of two minutes, got %s", timeout, f.timeout)
		}
	}
}

func TestRunCommandLeavesTheTimeoutOfACommandItHandsOverToTheAgent(t *testing.T) {
	shortenCommandSecond(t)
	saved := maxToolWait
	maxToolWait = 20 * time.Millisecond
	t.Cleanup(func() { maxToolWait = saved })

	f := &fakeCommand{output: "running tests\n", running: -1, agentStops: true}
	ops := f.ops()
	stopped := make(chan struct{}, 1)
	ops.stopCommandFn = func(context.Context, int64, int64, string) (*agent.ManagedCommand, error) {
		stopped <- struct{}{}
		return &agent.ManagedCommand{CommandID: "cmd_1", Status: "stopped"}, nil
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./...","timeout_seconds":100}`)))

	if result.IsError || !strings.Contains(result.Content, "still running") {
		t.Fatalf("expected the command handed over, got %+v", result)
	}
	if f.timeout != 100*time.Millisecond {
		t.Fatalf("expected the agent told the timeout of 100 shortened seconds, got %s", f.timeout)
	}
	// The agent stops it at its timeout, so devpad never does.
	select {
	case <-stopped:
		t.Fatal("stopped a command the agent stops at its timeout")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRunCommandReportsACommandTheAgentStoppedAtItsTimeout(t *testing.T) {
	shortenCommandSecond(t)
	f := &fakeCommand{output: "still going\n", running: -1, agentStops: true}
	ops := f.ops()
	// The agent stopped it as the call's wait ended.
	ops.waitCommandFn = func(context.Context, int64, int64, string, time.Duration) (*agent.ManagedCommand, error) {
		f.stopped = true
		return f.status(), nil
	}
	stops := 0
	ops.stopCommandFn = func(context.Context, int64, int64, string) (*agent.ManagedCommand, error) {
		stops++
		return f.status(), nil
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"sleep 1000","timeout_seconds":1}`)))

	if !result.IsError || !strings.Contains(result.Content, "timed out after 1 second and was stopped") || !strings.Contains(result.Content, "still going") {
		t.Fatalf("expected a timeout with the output so far, got %q", result.Content)
	}
	if stops != 0 {
		t.Fatalf("stopped a command that was stopped already, %d times", stops)
	}
}

// An agent from before it stopped commands at their timeout leaves that to
// devpad.
func TestRunCommandHandsOverACommandThatOutlastsACall(t *testing.T) {
	shortenCommandSecond(t)
	saved := maxToolWait
	maxToolWait = 20 * time.Millisecond
	t.Cleanup(func() { maxToolWait = saved })

	f := &fakeCommand{output: "running tests\n", running: -1}
	ops := f.ops()
	stopped := make(chan time.Time, 1)
	ops.stopCommandFn = func(context.Context, int64, int64, string) (*agent.ManagedCommand, error) {
		stopped <- time.Now()
		return &agent.ManagedCommand{CommandID: "cmd_1", Status: "stopped"}, nil
	}
	began := time.Now()
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./...","timeout_seconds":300}`)))

	if result.IsError || !strings.Contains(result.Content, "still running") || !strings.Contains(result.Content, `command_id "cmd_1", wait_for_exit true, cursor 14`) || !strings.HasSuffix(result.Content, "\nrunning tests\n") {
		t.Fatalf("expected the command handed over, got %+v", result)
	}
	select {
	case <-stopped:
		t.Fatal("stopped a command handed over before its timeout")
	default:
	}
	// Its timeout of 300 shortened seconds is up 300ms after it started.
	select {
	case at := <-stopped:
		if at.Sub(began) < 250*time.Millisecond {
			t.Fatalf("stopped after %s, before its timeout", at.Sub(began))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never stopped the command at its timeout")
	}
}

func TestRunCommandReportsTheExitCode(t *testing.T) {
	f := &fakeCommand{output: "FAIL ./internal/auth\n", exitCode: 2}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./..."}`)))

	if !result.IsError || result.Name != "run_command" {
		t.Fatalf("expected a failed run_command, got %+v", result)
	}
	if !strings.Contains(result.Content, "exit code 2") || !strings.Contains(result.Content, "FAIL ./internal/auth") {
		t.Fatalf("expected the exit code and output, got %q", result.Content)
	}
}

func TestRunCommandStopsACommandThatTimesOut(t *testing.T) {
	shortenCommandSecond(t)
	f := &fakeCommand{output: "still going\n", running: -1}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"sleep 1000","timeout_seconds":1}`)))

	if !f.stopped {
		t.Fatal("left the command running")
	}
	if !result.IsError || !strings.Contains(result.Content, "timed out after 1 second and was stopped") || !strings.Contains(result.Content, "still going") {
		t.Fatalf("expected a timeout with the output so far, got %q", result.Content)
	}
}

func TestRunCommandStopsTheCommandWhenTheCallEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeCommand{running: -1}
	ops := f.ops()
	start := ops.startForegroundFn
	ops.startForegroundFn = func(ctx context.Context, userID, workspaceID int64, command, cwd string, timeout time.Duration) (*agent.ManagedCommand, error) {
		defer cancel()
		return start(ctx, userID, workspaceID, command, cwd, timeout)
	}
	NewWorkspaceExecutor(ops).ExecuteTool(ctx, toolReq(1, 2, "run_command", []byte(`{"command":"go test ./..."}`)))

	if !f.stopped {
		t.Fatal("left the command running after its call ended")
	}
}

func TestRunCommandKeepsTheStartAndEndOfLongOutput(t *testing.T) {
	f := &fakeCommand{output: numberedLines(3000), exitCode: 1}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./..."}`)))

	// The head is the first 4096 bytes cut after their last whole line; the
	// tail the last 12288 cut before their first.
	headEnd, tailStart := 4090, 17720
	marker := fmt.Sprintf("line 0408\n\n[… %d bytes of output left out here. Read them with read_command_output: command_id %q, cursor %d; they end at cursor %d.]\n\nline 1772\n", tailStart-headEnd, "cmd_1", headEnd, tailStart)
	if !strings.Contains(result.Content, marker) {
		t.Fatalf("expected the part left out marked %q, got %q", marker, result.Content)
	}
	if !strings.HasPrefix(result.Content, "Command failed (exit code 1):\nline 0000\n") || !strings.HasSuffix(result.Content, "line 2999\n") {
		t.Fatalf("expected the output's first and last lines, got %q", result.Content)
	}
	if strings.Contains(result.Content, "line 0409") || strings.Contains(result.Content, "line 1771") {
		t.Fatalf("expected the middle left out, got %q", result.Content)
	}
	if len(result.Content) > maxToolTextBytes+300 {
		t.Fatalf("returned %d bytes", len(result.Content))
	}
}

func TestRunCommandKeepsCursorsExactWhenItCannotCutAtALine(t *testing.T) {
	// The agent sends a read cut through a character with U+FFFD in place
	// of its bytes, so the text is longer than the bytes it stands for.
	ops := (&fakeCommand{output: strings.Repeat("x", 30000)}).ops()
	read := ops.readCommandOutputFn
	ops.readCommandOutputFn = func(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
		out, err := read(ctx, userID, workspaceID, commandID, opts)
		if err == nil {
			// Newlines near both ends invite a cut at a line.
			out.Output = "�\n" + out.Output[2:len(out.Output)-1] + "\n"
		}
		return out, err
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"cat"}`)))

	if !strings.Contains(result.Content, "cursor 4096; they end at cursor 17712.") {
		t.Fatalf("expected the cursors of the reads, got %q", result.Content)
	}
}

func TestRunCommandSaysWhenTheStartOfItsOutputIsGone(t *testing.T) {
	f := &fakeCommand{output: numberedLines(20), dropped: 100}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"make"}`)))

	if !strings.HasPrefix(result.Content, "[Output before cursor 100 is no longer kept.]\nline 0010\n") {
		t.Fatalf("expected a note of the output lost, got %q", result.Content)
	}
}

func TestRunCommandSaysWhatToDoWhenTooManyCommandsRun(t *testing.T) {
	tooMany := func(context.Context, int64, int64, string, string) (*agent.ManagedCommand, error) {
		return nil, &agent.AgentError{StatusCode: http.StatusTooManyRequests, Message: "too many running command sessions"}
	}
	ops := &stubWorkspaceOps{
		startCommandFn: tooMany,
		startForegroundFn: func(ctx context.Context, userID, workspaceID int64, command, cwd string, _ time.Duration) (*agent.ManagedCommand, error) {
			return tooMany(ctx, userID, workspaceID, command, cwd)
		},
	}
	for tool, hint := range map[string]string{"run_command": "wait_for_exit", "start_command": "stop_command"} {
		result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, tool, []byte(`{"command":"make"}`)))
		if !result.IsError || !strings.Contains(result.Content, hint) {
			t.Fatalf("%s: expected a hint naming %s, got %q", tool, hint, result.Content)
		}
	}
}

func TestReadCommandOutputWaitsForTheCommandToExit(t *testing.T) {
	f := &fakeCommand{output: "building\ndone\n", running: 1}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","wait_for_exit":true,"wait_ms":60000}`)))

	if result.IsError {
		t.Fatalf("expected success, got %+v", result)
	}
	var payload agent.CommandOutput
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if payload.Status != "exited" || payload.ExitCode == nil || *payload.ExitCode != 0 || payload.Output != "building\ndone\n" || payload.NextCursor != 14 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if len(f.waits) != 2 || f.waits[0] <= 59*time.Second || f.waits[0] > 60*time.Second {
		t.Fatalf("expected a wait of a minute, asked again while it ran, got %v", f.waits)
	}
}

func TestReadCommandOutputAtExitStopsWhereTheStatusCounted(t *testing.T) {
	// The command prints more after its status is taken. The next read,
	// from next_cursor, shows that, so this one must not show it too.
	f := &fakeCommand{output: "building\n", late: "still going\n", running: -1}
	exec := NewWorkspaceExecutor(f.ops())
	result := exec.ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","wait_for_exit":true,"wait_ms":1}`)))

	var payload agent.CommandOutput
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if payload.Output != "building\n" || payload.NextCursor != 9 {
		t.Fatalf("expected the output up to the status's cursor 9, got %+v", payload)
	}
	if len(f.reads) != 1 || f.reads[0].MaxBytes != 9 {
		t.Fatalf("expected one read of the 9 bytes counted, got %+v", f.reads)
	}

	// From where the status counts to, there is nothing to read.
	f.reads = nil
	result = exec.ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","cursor":9,"wait_for_exit":true,"wait_ms":1}`)))
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if payload.Output != "" || payload.NextCursor != 9 || len(f.reads) != 0 {
		t.Fatalf("expected no output and no read, got %+v after reads %+v", payload, f.reads)
	}
}

func TestReadCommandOutputAtExitKeepsTheStartAndEndFromItsCursor(t *testing.T) {
	f := &fakeCommand{output: numberedLines(300)}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","cursor":100,"max_bytes":1000,"wait_for_exit":true}`)))

	var payload agent.CommandOutput
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if !strings.HasPrefix(payload.Output, "line 0010\n") || !strings.HasSuffix(payload.Output, "line 0299\n") || !strings.Contains(payload.Output, "left out here") {
		t.Fatalf("expected the start and end of the output after cursor 100, got %q", payload.Output)
	}
	if payload.Cursor != 100 || payload.NextCursor != 3000 {
		t.Fatalf("expected cursors 100 to 3000, got %+v", payload)
	}
	if len(f.waits) != 1 || f.waits[0] <= 3*time.Minute || f.waits[0] > maxToolWait {
		t.Fatalf("expected one wait of as long as a tool call waits, got %v", f.waits)
	}
}

func TestReadCommandOutputCapsMaxBytes(t *testing.T) {
	f := &fakeCommand{output: "x"}
	NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","max_bytes":1000000}`)))

	if len(f.reads) != 1 || f.reads[0].MaxBytes != maxToolTextBytes {
		t.Fatalf("expected a read of at most %d bytes, got %+v", maxToolTextBytes, f.reads)
	}
}

func TestReadCommandOutputTakesAMaxBytesOfZeroAsTheDefault(t *testing.T) {
	for _, maxBytes := range []string{`0`, `null`} {
		f := &fakeCommand{output: "x"}
		NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","max_bytes":`+maxBytes+`}`)))

		if len(f.reads) != 1 || f.reads[0].MaxBytes != defaultCommandReadBytes {
			t.Fatalf("max_bytes %s: expected a read of the default %d bytes, got %+v", maxBytes, defaultCommandReadBytes, f.reads)
		}
	}
}

func TestReadCommandOutputAtExitKeepsToATinyMaxBytes(t *testing.T) {
	f := &fakeCommand{output: numberedLines(300)}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","max_bytes":2,"wait_for_exit":true}`)))

	var payload agent.CommandOutput
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if !strings.HasSuffix(payload.Output, "]\n\n9\n") || !strings.Contains(payload.Output, "2998 bytes of output left out") {
		t.Fatalf("expected only the last 2 bytes and a note, got %q", payload.Output)
	}
	// A read of no bytes would get the agent's default size.
	for _, read := range f.reads {
		if read.MaxBytes <= 0 {
			t.Fatalf("asked the agent for %d bytes, which it reads as its default; reads %+v", read.MaxBytes, f.reads)
		}
	}
}

// maxCommandNotes is room for the notes run_command writes around a
// command's output.
const maxCommandNotes = 512

func TestRunCommandKeepsOutputThatIsNotUTF8WithinItsBudget(t *testing.T) {
	ops := (&fakeCommand{output: strings.Repeat("\x00", 30000)}).ops()
	read := ops.readCommandOutputFn
	// The agent sends each byte that is not UTF-8 as a three-byte U+FFFD.
	ops.readCommandOutputFn = func(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
		out, err := read(ctx, userID, workspaceID, commandID, opts)
		if err == nil {
			out.Output = strings.Repeat("�", len(out.Output))
		}
		return out, err
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"cat image.png"}`)))

	if result.IsError || len(result.Content) > maxToolTextBytes+maxCommandNotes {
		t.Fatalf("expected at most %d bytes of output, got %d", maxToolTextBytes, len(result.Content))
	}
}

func TestRunCommandBoundsAnAgentThatIgnoresMaxBytes(t *testing.T) {
	f := &fakeCommand{output: numberedLines(50000)}
	ops := f.ops()
	ops.readCommandOutputFn = func(_ context.Context, _, _ int64, _ string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
		return &agent.CommandOutput{CommandID: "cmd_1", Status: "exited", Output: f.output[opts.Cursor:], Cursor: opts.Cursor, NextCursor: int64(len(f.output))}, nil
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"make"}`)))

	if result.IsError || len(result.Content) > maxToolTextBytes+maxCommandNotes {
		t.Fatalf("expected at most %d bytes of output, got %d", maxToolTextBytes, len(result.Content))
	}
	if !strings.HasPrefix(result.Content, "line 0000\n") || !strings.HasSuffix(result.Content, "line 49999\n") {
		t.Fatalf("expected the start and end of the output, got %q…%q", result.Content[:20], result.Content[len(result.Content)-20:])
	}
}

func TestReadCommandOutputBoundsAnAgentThatIgnoresMaxBytes(t *testing.T) {
	f := &fakeCommand{output: strings.Repeat("x", 10000)}
	ops := f.ops()
	ops.readCommandOutputFn = func(_ context.Context, _, _ int64, _ string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
		return &agent.CommandOutput{CommandID: "cmd_1", Status: "running", Output: f.output, NextCursor: int64(len(f.output))}, nil
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "read_command_output", []byte(`{"command_id":"cmd_1","max_bytes":100}`)))

	var payload agent.CommandOutput
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatalf("unmarshal result content: %v", err)
	}
	if len(payload.Output) != 100 || payload.NextCursor != 100 {
		t.Fatalf("expected the first 100 bytes and a cursor after them, got %d bytes and cursor %d", len(payload.Output), payload.NextCursor)
	}
}

// A command that prints more than the agent keeps between its status and
// the reads leaves nothing of the output the status counted.
func TestRunCommandSaysWhenAllTheOutputItCountedIsGone(t *testing.T) {
	f := &fakeCommand{output: numberedLines(3000), late: numberedLines(200), dropped: 30100}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"make"}`)))

	if result.IsError || !strings.HasPrefix(result.Content, "[Output before cursor 30100 is no longer kept.]") {
		t.Fatalf("expected a note of the output lost, got %q", result.Content)
	}
	if strings.Contains(result.Content, "left out") || strings.Contains(result.Content, "-") {
		t.Fatalf("expected no note of output left out between the reads, got %q", result.Content)
	}
}

// A head read that starts at the oldest output the agent keeps can run on
// past where the tail starts.
func TestRunCommandShowsOutputOnceWhenItsStartIsGone(t *testing.T) {
	f := &fakeCommand{output: numberedLines(3000), dropped: 15000}
	result := NewWorkspaceExecutor(f.ops()).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"make"}`)))

	if result.IsError || !strings.HasPrefix(result.Content, "[Output before cursor 15000 is no longer kept.]\nline 1500\n") || !strings.HasSuffix(result.Content, "line 2999\n") {
		t.Fatalf("expected the output the agent keeps, got %q", result.Content)
	}
	if strings.Contains(result.Content, "left out") {
		t.Fatalf("expected no note of output left out between the reads, got %q", result.Content)
	}
	for _, line := range []string{"line 1800\n", "line 1908\n", "line 1909\n"} {
		if n := strings.Count(result.Content, line); n != 1 {
			t.Fatalf("expected %q once, got it %d times in %q", line, n, result.Content)
		}
	}
}

func TestRunCommandStopsACommandWhoseOutputItCannotRead(t *testing.T) {
	shortenCommandSecond(t)
	saved := maxToolWait
	maxToolWait = 20 * time.Millisecond
	t.Cleanup(func() { maxToolWait = saved })

	f := &fakeCommand{output: "running tests\n", running: -1, agentStops: true}
	ops := f.ops()
	ops.readCommandOutputFn = func(context.Context, int64, int64, string, agent.CommandOutputOptions) (*agent.CommandOutput, error) {
		return nil, context.Canceled
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "run_command", []byte(`{"command":"go test ./...","timeout_seconds":100}`)))

	if !result.IsError || !f.stopped {
		t.Fatalf("expected the command stopped once its output could not be read, got stopped=%v, %+v", f.stopped, result)
	}
}
