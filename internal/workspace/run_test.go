package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/devpad-org/devpad/internal/agent"
)

// fakeRunAgent is a workspace agent with run files and commands.
type fakeRunAgent struct {
	mu       sync.Mutex
	files    map[string]string
	commands []agent.ManagedCommand
	// outdated answers the command list as an agent from before it did.
	outdated bool
	starts   []map[string]any
	stops    []string
}

func (f *fakeRunAgent) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/file":
		content, ok := f.files[r.URL.Query().Get("path")]
		if content == unreadableRunFile {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "path resolves outside the workspace"})
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "file not found"})
			return
		}
		_, _ = w.Write([]byte(content))
	case r.Method == http.MethodGet && r.URL.Path == "/api/commands":
		if f.outdated {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"commands": f.commands})
	case r.Method == http.MethodPost && r.URL.Path == "/api/commands":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.starts = append(f.starts, body)
		name, _ := body["name"].(string)
		for _, c := range f.commands {
			if c.Name == name && c.Status == "running" {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": name + " is already running", "reason": "running", "running": c})
				return
			}
		}
		command := agent.ManagedCommand{CommandID: "cmd_" + strconv.Itoa(len(f.starts)), Command: body["command"].(string), Status: "running", Source: agent.CommandSourceRun, Name: name}
		f.commands = append(f.commands, command)
		_ = json.NewEncoder(w).Encode(command)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/commands/"), "/stop")
		f.stops = append(f.stops, id)
		for i := range f.commands {
			if f.commands[i].CommandID == id {
				f.commands[i].Status = "stopped"
				_ = json.NewEncoder(w).Encode(f.commands[i])
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "command session not found"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// unreadableRunFile is a run file the fake agent refuses to read.
const unreadableRunFile = "\x00unreadable"

const devRunFile = `configurations:
  dev:
    run: npm run dev
    cwd: frontend
    port: 5173
  build:
    run: make build
`

func TestRunConfigurationsReadsTheRunFile(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  RunConfigurations
	}{
		"none": {nil, RunConfigurations{}},
		"yml":  {map[string]string{".devpad/run.yml": devRunFile}, RunConfigurations{File: ".devpad/run.yml"}},
		"yaml": {map[string]string{".devpad/run.yaml": devRunFile}, RunConfigurations{File: ".devpad/run.yaml"}},
		"both": {map[string]string{".devpad/run.yml": devRunFile, ".devpad/run.yaml": devRunFile}, RunConfigurations{
			File: ".devpad/run.yml", Error: "the workspace has both .devpad/run.yml and .devpad/run.yaml: keep one",
		}},
		"unreadable": {map[string]string{".devpad/run.yml": unreadableRunFile}, RunConfigurations{
			File: ".devpad/run.yml", Error: "can't read .devpad/run.yml: path resolves outside the workspace",
		}},
		"invalid": {map[string]string{".devpad/run.yml": "configurations:\n  dev: {}\n"}, RunConfigurations{
			File: ".devpad/run.yml", Error: "line 2: configuration dev has nothing to run: add run with its commands",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeRunAgent{files: tc.files}
			svc, ws := setupAgentBackedWorkspace(t, fake.serve)
			got, err := svc.RunConfigurations(context.Background(), 1, ws.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.File != tc.want.File || got.Error != tc.want.Error {
				t.Fatalf("got file %q error %q, want %q %q", got.File, got.Error, tc.want.File, tc.want.Error)
			}
			if got.Configurations == nil {
				t.Fatal("configurations is nil, which the IDE reads as missing")
			}
			if tc.want.Error == "" && tc.want.File != "" && len(got.Configurations) != 2 {
				t.Fatalf("got %+v", got.Configurations)
			}
		})
	}
}

func TestStartRunConfigurationStartsWhatTheFileSaysNow(t *testing.T) {
	fake := &fakeRunAgent{files: map[string]string{".devpad/run.yml": devRunFile}}
	svc, ws := setupAgentBackedWorkspace(t, fake.serve)

	command, err := svc.StartRunConfiguration(context.Background(), 1, ws.ID, "dev", RunStart{Size: agent.TTYSize{Cols: 100, Rows: 20}})
	if err != nil {
		t.Fatal(err)
	}
	if command.Name != "dev" {
		t.Fatalf("started %+v", command)
	}
	start := fake.starts[0]
	if start["command"] != "npm run dev" || start["cwd"] != "frontend" || start["source"] != "run" || start["name"] != "dev" {
		t.Fatalf("asked the agent for %+v", start)
	}
	if tty, _ := start["tty"].(map[string]any); tty["cols"] != float64(100) || tty["rows"] != float64(20) {
		t.Fatalf("asked for a terminal of %+v", start["tty"])
	}

	// Started again, it is refused, naming what runs it.
	_, err = svc.StartRunConfiguration(context.Background(), 1, ws.ID, "dev", RunStart{})
	var running *agent.RunningError
	if !errors.As(err, &running) || running.Running.CommandID != command.CommandID {
		t.Fatalf("second start: %v", err)
	}

	// Restarted, it is stopped first.
	restarted, err := svc.StartRunConfiguration(context.Background(), 1, ws.ID, "dev", RunStart{Restart: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.stops) != 1 || fake.stops[0] != command.CommandID || restarted.CommandID == command.CommandID {
		t.Fatalf("restart stopped %v and started %s", fake.stops, restarted.CommandID)
	}
}

func TestStartRunConfigurationRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		files    map[string]string
		outdated bool
		config   string
		want     error
	}{
		"unknown name":   {map[string]string{".devpad/run.yml": devRunFile}, false, "test", ErrRunConfigurationNotFound},
		"invalid name":   {map[string]string{".devpad/run.yml": devRunFile}, false, "../dev", ErrRunConfigurationNotFound},
		"no run file":    {nil, false, "dev", ErrRunConfigurationNotFound},
		"invalid file":   {map[string]string{".devpad/run.yml": "nope: 1\n"}, false, "dev", ErrRunFileInvalid},
		"outdated agent": {map[string]string{".devpad/run.yml": devRunFile}, true, "dev", ErrAgentOutdated},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeRunAgent{files: tc.files, outdated: tc.outdated}
			svc, ws := setupAgentBackedWorkspace(t, fake.serve)
			_, err := svc.StartRunConfiguration(context.Background(), 1, ws.ID, tc.config, RunStart{})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if len(fake.starts) != 0 {
				t.Fatalf("started %v", fake.starts)
			}
		})
	}
}

func TestRunHandlersAnswer(t *testing.T) {
	fake := &fakeRunAgent{files: map[string]string{".devpad/run.yml": devRunFile}}
	svc, ws := setupAgentBackedWorkspace(t, fake.serve)
	handler := NewHandler(svc, nil)
	wsID := strconv.FormatInt(ws.ID, 10)

	call := func(handle http.HandlerFunc, method, body string, values map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/", bytes.NewBufferString(body))
		req.SetPathValue("id", wsID)
		for k, v := range values {
			req.SetPathValue(k, v)
		}
		rec := httptest.NewRecorder()
		handle(rec, authedRequest(req, testUser(1)))
		return rec
	}

	rec := call(handler.HandleRunConfigurations, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"port":5173`) {
		t.Fatalf("configurations = %d %s", rec.Code, rec.Body)
	}

	rec = call(handler.HandleStartRunConfiguration, http.MethodPost, `{"cols":80,"rows":24}`, map[string]string{"name": "dev"})
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	rec = call(handler.HandleStartRunConfiguration, http.MethodPost, `{}`, map[string]string{"name": "dev"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"reason":"running"`) || !strings.Contains(rec.Body.String(), `"command_id":"cmd_1"`) {
		t.Fatalf("second start = %d %s", rec.Code, rec.Body)
	}
	rec = call(handler.HandleStartRunConfiguration, http.MethodPost, `{}`, map[string]string{"name": "nope"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown start = %d %s", rec.Code, rec.Body)
	}

	rec = call(handler.HandleListCommands, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"dev"`) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}

	rec = call(handler.HandleStopCommand, http.MethodPost, `{}`, map[string]string{"commandId": "../../api/file"})
	if rec.Code != http.StatusNotFound || len(fake.stops) != 0 {
		t.Fatalf("stop of a bad id = %d, stopped %v", rec.Code, fake.stops)
	}

	fake.mu.Lock()
	fake.files[".devpad/run.yml"] = "configurations: []\n"
	fake.mu.Unlock()
	rec = call(handler.HandleStartRunConfiguration, http.MethodPost, `{}`, map[string]string{"name": "build"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "configurations must be a mapping") {
		t.Fatalf("start with an invalid file = %d %s", rec.Code, rec.Body)
	}

	fake.mu.Lock()
	fake.outdated = true
	fake.mu.Unlock()
	rec = call(handler.HandleListCommands, http.MethodGet, "", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"reason":"agent_outdated"`) {
		t.Fatalf("list from an outdated agent = %d %s", rec.Code, rec.Body)
	}
}
