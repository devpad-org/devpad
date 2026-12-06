package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// readAllCommandOutput reads a command's output from the start.
func readAllCommandOutput(t *testing.T, manager *commandSessionManager, commandID string) string {
	t.Helper()
	var out strings.Builder
	cursor := int64(0)
	for {
		result, err := manager.ReadOutput(context.Background(), commandID, cursor, maxCommandReadBytes, 0)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		out.WriteString(result.Output)
		// A running command's read can stop short of a character it has
		// yet to finish writing, which is more to come but not yet.
		if !result.HasMore || result.NextCursor == cursor {
			return out.String()
		}
		cursor = result.NextCursor
	}
}

func TestRunConfigurationRunsInATerminal(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)

	session, err := manager.StartRun("dev", `if [ -t 1 ]; then echo "tty $TERM"; fi; stty size`, t.TempDir(), ttySize{Cols: 90, Rows: 25})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if session.Source != commandSourceRun || session.Name != "dev" {
		t.Fatalf("started %q from %q, want dev from run", session.Name, session.Source)
	}
	status := waitForCommandStatus(t, manager, session.CommandID, "exited")
	if status.ExitCode == nil || *status.ExitCode != 0 {
		t.Fatalf("exit code = %v, want 0", status.ExitCode)
	}
	output := readAllCommandOutput(t, manager, session.CommandID)
	if !strings.Contains(output, "tty xterm-256color") {
		t.Fatalf("output %q does not show a terminal", output)
	}
	if !strings.Contains(output, "25 90") {
		t.Fatalf("output %q does not show the terminal's size", output)
	}
}

func TestRunConfigurationKeepsOutputWrittenAsItExits(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(256*1024, 4, time.Minute)

	session, err := manager.StartRun("build", `seq 1 20000; exit 3`, t.TempDir(), ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	status := waitForCommandStatus(t, manager, session.CommandID, "exited")
	if status.ExitCode == nil || *status.ExitCode != 3 {
		t.Fatalf("exit code = %v, want 3", status.ExitCode)
	}
	output := readAllCommandOutput(t, manager, session.CommandID)
	if !strings.HasSuffix(strings.TrimRight(output, "\r\n"), "\n20000") {
		t.Fatalf("output ends %q, want the last line written", output[max(len(output)-40, 0):])
	}
}

func TestRunConfigurationEndsWhenSomethingItLeftHoldsTheTerminal(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)

	// The child ignores the hangup its shell's exit sends, so it keeps the
	// terminal open after the shell has gone.
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	session, err := manager.StartRun("daemon", `(trap '' HUP; echo $BASHPID > `+pidFile+`; exec sleep 30) & sleep 0.2; echo started`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	t.Cleanup(func() {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	began := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	status, err := manager.Wait(ctx, session.CommandID, 5*time.Second)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if status.Status != "exited" {
		t.Fatalf("status = %q, want exited once its shell has", status.Status)
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Fatalf("took %s to end", took)
	}
	if _, err := os.Stat(pidFile); err != nil {
		t.Fatalf("the child never started: %v", err)
	}
	if output := readAllCommandOutput(t, manager, session.CommandID); !strings.Contains(output, "started") {
		t.Fatalf("output %q lacks what the shell wrote", output)
	}
}

func TestRunConfigurationRunsOnceAtATime(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	dir := t.TempDir()

	first, err := manager.StartRun("dev", `while true; do sleep 1; done`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	t.Cleanup(func() { _, _ = manager.Stop(context.Background(), first.CommandID) })

	_, err = manager.StartRun("dev", `true`, dir, ttySize{})
	var running *runningError
	if !errors.As(err, &running) {
		t.Fatalf("second start: %v, want a runningError", err)
	}
	if running.running.CommandID != first.CommandID {
		t.Fatalf("refusal names %s, want %s", running.running.CommandID, first.CommandID)
	}

	other, err := manager.StartRun("test", `true`, dir, ttySize{})
	if err != nil {
		t.Fatalf("another configuration: %v", err)
	}
	waitForCommandStatus(t, manager, other.CommandID, "exited")

	if _, err := manager.Stop(context.Background(), first.CommandID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	again, err := manager.StartRun("dev", `true`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start once stopped: %v", err)
	}
	waitForCommandStatus(t, manager, again.CommandID, "exited")
}

func TestRunConfigurationsCountApartFromOtherCommands(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 1, time.Minute)
	manager.maxRun = 1
	dir := t.TempDir()

	background, err := manager.Start(`while true; do sleep 1; done`, dir)
	if err != nil {
		t.Fatalf("start background: %v", err)
	}
	t.Cleanup(func() { _, _ = manager.Stop(context.Background(), background.CommandID) })

	run, err := manager.StartRun("dev", `while true; do sleep 1; done`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start run beside a background command: %v", err)
	}
	t.Cleanup(func() { _, _ = manager.Stop(context.Background(), run.CommandID) })

	if _, err := manager.StartRun("other", `true`, dir, ttySize{}); !errors.Is(err, errTooManyCommandSessions) {
		t.Fatalf("second run: %v, want %v", err, errTooManyCommandSessions)
	}
}

func TestStoppingARunConfigurationStopsWhatItStarted(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	dir := t.TempDir()
	marker := filepath.Join(dir, "child-alive")

	session, err := manager.StartRun("dev", `sh -c 'while true; do touch `+marker+`; sleep 0.05; done' & wait`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	status, err := manager.Stop(context.Background(), session.CommandID)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if status.Status != "stopped" {
		t.Fatalf("status = %q, want stopped", status.Status)
	}
	assertProcessGroupGone(t, marker)
}

func TestListCommandsLeavesOutForegroundOnes(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	dir := t.TempDir()

	background, err := manager.start(commandStart{command: `true`, cwd: dir, source: commandSourceAgent})
	if err != nil {
		t.Fatalf("start background: %v", err)
	}
	waitForCommandStatus(t, manager, background.CommandID, "exited")
	foreground, err := manager.StartForeground(`true`, dir, time.Minute)
	if err != nil {
		t.Fatalf("start foreground: %v", err)
	}
	waitForCommandStatus(t, manager, foreground.CommandID, "exited")
	run, err := manager.StartRun("dev", `true`, dir, ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	waitForCommandStatus(t, manager, run.CommandID, "exited")

	list := manager.List()
	if len(list) != 2 {
		t.Fatalf("listed %d commands, want 2: %+v", len(list), list)
	}
	if list[0].CommandID != background.CommandID || list[0].Source != commandSourceAgent {
		t.Fatalf("first = %+v, want the agent's command", list[0])
	}
	if list[1].CommandID != run.CommandID || list[1].Name != "dev" || list[1].Source != commandSourceRun {
		t.Fatalf("second = %+v, want the run configuration", list[1])
	}
}

func TestStartCommandRefusesANameWithoutARun(t *testing.T) {
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	for _, opts := range []commandStart{
		{command: "true", source: commandSourceRun},
		{command: "true", source: commandSourceAgent, name: "dev"},
		{command: "true", name: "dev"},
		{command: "true", source: commandSourceRun, name: "dev", foreground: true, timeout: time.Second},
	} {
		if _, err := manager.start(opts); !errors.Is(err, errBadCommandName) {
			t.Errorf("start(%+v) = %v, want %v", opts, err, errBadCommandName)
		}
	}
}

func TestHandleStartCommandAnswersARunningConfiguration(t *testing.T) {
	requireCommandShell(t)
	withWorkspaceRoot(t, t.TempDir())
	previous := commandSessions
	commandSessions = newCommandSessionManager(64*1024, 4, time.Minute)
	t.Cleanup(func() { commandSessions = previous })

	start := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handleStartCommand(rec, httptest.NewRequest(http.MethodPost, "/api/commands", bytes.NewBufferString(body)))
		return rec
	}

	rec := start(`{"command":"while true; do sleep 1; done","source":"run","name":"dev","tty":{"cols":100,"rows":30}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	var first commandSessionResult
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = commandSessions.Stop(context.Background(), first.CommandID) })
	if first.Name != "dev" || first.Source != "run" {
		t.Fatalf("started %+v", first)
	}

	rec = start(`{"command":"true","source":"run","name":"dev"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second start = %d %s, want 409", rec.Code, rec.Body)
	}
	var refusal struct {
		Reason  string               `json:"reason"`
		Running commandSessionResult `json:"running"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Reason != "running" || refusal.Running.CommandID != first.CommandID {
		t.Fatalf("refusal = %+v", refusal)
	}

	for _, body := range []string{
		`{"command":"true","source":"nobody"}`,
		`{"command":"true","source":"agent","name":"dev"}`,
		`{"command":"true","source":"run","name":"a\u0007b"}`,
	} {
		if rec := start(body); rec.Code != http.StatusBadRequest {
			t.Errorf("start %s = %d, want 400", body, rec.Code)
		}
	}

	rec = httptest.NewRecorder()
	handleListCommands(rec, httptest.NewRequest(http.MethodGet, "/api/commands", nil))
	var list struct {
		Commands []commandSessionResult `json:"commands"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Commands) != 1 || list.Commands[0].CommandID != first.CommandID {
		t.Fatalf("listed %+v", list.Commands)
	}
}

// assertProcessGroupGone fails unless whatever kept touching marker has
// stopped.
func assertProcessGroupGone(t *testing.T, marker string) {
	t.Helper()
	before, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("the child never ran: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	after, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("a process the run started still runs after it stopped")
	}
}

func TestListCommandsClipsLongCommands(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	command := "true # " + strings.Repeat("é", maxListedCommandBytes)
	session, err := manager.start(commandStart{command: command, cwd: t.TempDir(), source: commandSourceAgent})
	if err != nil {
		t.Fatal(err)
	}
	waitForCommandStatus(t, manager, session.CommandID, "exited")
	listed := manager.List()[0].Command
	if len(listed) > maxListedCommandBytes+len("…") || !strings.HasSuffix(listed, "…") || !utf8.ValidString(listed) {
		t.Fatalf("listed %d bytes ending %q", len(listed), listed[max(len(listed)-8, 0):])
	}
	if status, _ := manager.Wait(context.Background(), session.CommandID, 0); status.Command != command {
		t.Fatal("the status no longer has the whole command")
	}
}

func TestCommandOutputReadsEndOnWholeCharacters(t *testing.T) {
	buffer := newCommandOutputBuffer(1024)
	text := "ab✓cd€é"
	if _, err := buffer.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	cursor := int64(0)
	for reads := 0; ; reads++ {
		if reads > len(text) {
			t.Fatal("reads never reached the end")
		}
		chunk, _, next, _, hasMore, _ := buffer.snapshot(cursor, 3)
		if !utf8.ValidString(chunk) {
			t.Fatalf("read %q from %d cuts a character", chunk, cursor)
		}
		got.WriteString(chunk)
		cursor = next
		if !hasMore {
			break
		}
	}
	if got.String() != text {
		t.Fatalf("read %q, want %q", got.String(), text)
	}

	// Bytes that are no character still move the reads on.
	invalid := newCommandOutputBuffer(1024)
	_, _ = invalid.Write([]byte{0xe2, 0x9c, 0xe2, 0x9c, 'x'})
	chunk, _, next, _, _, _ := invalid.snapshot(0, 1)
	if chunk == "" || next != 1 {
		t.Fatalf("read %q up to %d, want to move on", chunk, next)
	}
}

func TestCommandOutputStartsAtACharacterOnceTruncated(t *testing.T) {
	buffer := newCommandOutputBuffer(5)
	_, _ = buffer.Write([]byte("ab✓✓")) // 8 bytes: the buffer keeps the last 5, cutting the first ✓
	chunk, cursor, _, truncated, _, _ := buffer.snapshot(0, 100)
	if !truncated || chunk != "✓" || cursor != 5 {
		t.Fatalf("read %q from %d (truncated %v), want ✓ from 5", chunk, cursor, truncated)
	}
}

// startCommandIgnoringStop starts a run that ignores SIGTERM, so that a
// stop takes managedCommandStopGraceTime, and waits until it runs.
func startCommandIgnoringStop(t *testing.T, manager *commandSessionManager) string {
	t.Helper()
	session, err := manager.StartRun("dev", `trap '' TERM; echo ready; while :; do sleep 0.1; done`, t.TempDir(), ttySize{})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(readAllCommandOutput(t, manager, session.CommandID), "ready") {
		if time.Now().After(deadline) {
			t.Fatal("the command never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return session.CommandID
}

func TestStoppingACommandAnotherStopIsEndingWaitsForItToEnd(t *testing.T) {
	requireCommandShell(t)
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	id := startCommandIgnoringStop(t, manager)

	first := make(chan error, 1)
	go func() {
		_, err := manager.Stop(context.Background(), id)
		first <- err
	}()
	waitForCommandStatus(t, manager, id, "stopping")

	// A read waits until the command has ended, rather than answering at
	// once all the while it stops.
	cursor := readAllCommandOutputCursor(t, manager, id)
	read := make(chan *commandOutputResult, 1)
	go func() {
		result, err := manager.ReadOutput(context.Background(), id, cursor, maxCommandReadBytes, 5000)
		if err != nil {
			t.Errorf("read output: %v", err)
		}
		read <- result
	}()

	status, err := manager.Stop(context.Background(), id)
	if err != nil {
		t.Fatalf("second stop: %v", err)
	}
	if status.Status != "stopped" {
		t.Fatalf("the second stop returned with the command %s, want stopped", status.Status)
	}
	if err := <-first; err != nil {
		t.Fatalf("first stop: %v", err)
	}
	if result := <-read; result == nil || result.Status != "stopped" {
		t.Fatalf("the read answered %+v while the command stopped, want it to wait for the end", result)
	}
}

// readAllCommandOutputCursor is where a command's output ends so far.
func readAllCommandOutputCursor(t *testing.T, manager *commandSessionManager, commandID string) int64 {
	t.Helper()
	cursor := int64(0)
	for {
		result, err := manager.ReadOutput(context.Background(), commandID, cursor, maxCommandReadBytes, 0)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		if !result.HasMore || result.NextCursor == cursor {
			return result.NextCursor
		}
		cursor = result.NextCursor
	}
}

func TestCommandOutputHoldsBackAPartCharacterUntilTheCommandEnds(t *testing.T) {
	buffer := newCommandOutputBuffer(1024)
	text := "ab✓"
	_, _ = buffer.Write([]byte(text[:3])) // "ab" and the first byte of ✓

	chunk, _, next, _, hasMore, _ := buffer.snapshot(0, 100)
	if chunk != "ab" || next != 2 || !hasMore {
		t.Fatalf("read %q up to %d (more %v), want ab up to 2 with more to come", chunk, next, hasMore)
	}
	_, _ = buffer.Write([]byte(text[3:4]))
	if chunk, _, next, _, _, _ := buffer.snapshot(2, 100); chunk != "" || next != 2 {
		t.Fatalf("read %q up to %d, want nothing while ✓ is still partly written", chunk, next)
	}
	_, _ = buffer.Write([]byte(text[4:]))
	if chunk, _, next, _, hasMore, _ := buffer.snapshot(2, 100); chunk != "✓" || next != 5 || hasMore {
		t.Fatalf("read %q up to %d (more %v), want ✓ up to 5", chunk, next, hasMore)
	}

	// Once the command has ended, nothing will complete a part character.
	ended := newCommandOutputBuffer(1024)
	_, _ = ended.Write([]byte{'x', 0xe2, 0x9c})
	ended.end()
	if chunk, _, next, _, hasMore, _ := ended.snapshot(0, 100); next != 3 || hasMore || !strings.HasPrefix(chunk, "x") {
		t.Fatalf("read %q up to %d (more %v), want everything once ended", chunk, next, hasMore)
	}
}

func TestListCommandsOrdersByWhenEachStarted(t *testing.T) {
	manager := newCommandSessionManager(64*1024, 4, time.Minute)
	second := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	// As text, …00.1Z sorts after …00.12Z, and …00Z after …00.5Z.
	for i, at := range []time.Duration{0, 100 * time.Millisecond, 120 * time.Millisecond, 500 * time.Millisecond} {
		id := "cmd_" + strconv.Itoa(3-i)
		manager.sessions[id] = &managedCommand{id: id, status: "running", startedAt: second.Add(at), output: newCommandOutputBuffer(16)}
	}

	var got []string
	for _, command := range manager.List() {
		got = append(got, command.CommandID)
	}
	if strings.Join(got, " ") != "cmd_3 cmd_2 cmd_1 cmd_0" {
		t.Fatalf("listed %v, want them in the order they started", got)
	}
}
