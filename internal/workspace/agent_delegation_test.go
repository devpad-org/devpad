package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/encrypt"
)

func setupAgentBackedWorkspace(t *testing.T, agentHandler http.HandlerFunc) (Service, *Workspace) {
	t.Helper()

	db := setupTestDB(t)
	repo := NewRepository(db)

	agentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
		case "/api/version":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"version": "test"})
		default:
			agentHandler(w, r)
		}
	}))
	t.Cleanup(agentSrv.Close)

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(agentSrv.URL, "http://"))
	if err != nil {
		t.Fatalf("splitting test server host: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parsing test server port: %v", err)
	}

	userRepo := auth.NewUserRepository(db)
	key, err := encrypt.GenerateKey()
	if err != nil {
		t.Fatalf("generating encryption key: %v", err)
	}
	cipher, err := encrypt.NewCipher(key)
	if err != nil {
		t.Fatalf("creating cipher: %v", err)
	}

	svc := NewService(repo, &mockContainerManager{ipOverride: host}, userRepo, cipher)
	svc.(*service).agentPort = port

	ws, err := createLegacyWorkspace(context.Background(), svc, 1, "Agent Backed", "")
	if err != nil {
		t.Fatalf("creating workspace: %v", err)
	}
	return svc, ws
}

func TestFileHandlerListFilesDefaultsToWorkspacePath(t *testing.T) {
	var wantToken string
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/files" {
			t.Fatalf("unexpected agent path %q", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("expected GET, got %s", r.Method)
		}
		if got := r.URL.Query().Get("path"); got != "/workspace" {
			t.Fatalf("expected default path /workspace, got %q", got)
		}
		if got := r.Header.Get("X-Devpad-Agent-Token"); got != wantToken {
			t.Fatalf("expected agent token %q, got %q", wantToken, got)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"entries": []agent.FileEntry{
				{Name: "main.go", Path: "/workspace/main.go", Type: "file", Size: 12},
			},
		})
	})
	wantToken = ws.AgentToken

	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/1/files", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleListFiles(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Entries []agent.FileEntry `json:"entries"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(resp.Entries) != 1 || resp.Entries[0].Path != "/workspace/main.go" {
		t.Fatalf("unexpected entries: %+v", resp.Entries)
	}
}

func TestFileHandlerListFilesForwardsRecursiveOptions(t *testing.T) {
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/files" {
			t.Fatalf("unexpected agent path %q", r.URL.Path)
		}
		query := r.URL.Query()
		if got := query.Get("path"); got != "src" {
			t.Fatalf("expected path src, got %q", got)
		}
		if got := query.Get("recursive"); got != "true" {
			t.Fatalf("expected recursive=true, got %q", got)
		}
		if got := query.Get("max_depth"); got != "4" {
			t.Fatalf("expected max_depth=4, got %q", got)
		}
		if got := query.Get("max_entries"); got != "50" {
			t.Fatalf("expected max_entries=50, got %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agent.FileList{
			Entries:   []agent.FileEntry{{Name: "main.go", Path: "/workspace/src/main.go", Type: "file"}},
			Truncated: true,
		})
	})

	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/1/files?path=src&recursive=true&max_depth=4&max_entries=50", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleListFiles(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp agent.FileList
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if !resp.Truncated || len(resp.Entries) != 1 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestFileHandlerUploadFileProxiesMultipartToAgent(t *testing.T) {
	var wantToken string
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/file" {
			t.Fatalf("unexpected agent path %q", r.URL.Path)
		}
		if r.Method != http.MethodPut {
			t.Fatalf("expected PUT, got %s", r.Method)
		}
		if got := r.URL.Query().Get("path"); got != "/workspace/src/app.txt" {
			t.Fatalf("expected uploaded path /workspace/src/app.txt, got %q", got)
		}
		if got := r.Header.Get("X-Devpad-Agent-Token"); got != wantToken {
			t.Fatalf("expected agent token %q, got %q", wantToken, got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("reading agent request body: %v", err)
		}
		if string(body) != "uploaded content" {
			t.Fatalf("unexpected upload body %q", body)
		}

		w.WriteHeader(http.StatusNoContent)
	})
	wantToken = ws.AgentToken

	body, contentType := multipartUploadBody(t, "/workspace/src", "app.txt", "uploaded content")
	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/file/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleUploadFile(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if resp.Path != "/workspace/src/app.txt" {
		t.Fatalf("unexpected uploaded path %q", resp.Path)
	}
}

func TestFileHandlerUploadFileRejectsInvalidFilename(t *testing.T) {
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("agent should not be called for invalid filename")
	})

	body, contentType := multipartUploadBody(t, "/workspace", ".", "bad")
	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/file/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleUploadFile(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestFileHandlerUploadFileRejectsEscapingDirectory(t *testing.T) {
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("agent should not be called for escaping directory")
	})

	body, contentType := multipartUploadBody(t, "/workspace/../etc", "passwd", "bad")
	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/file/upload", body)
	req.Header.Set("Content-Type", contentType)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleUploadFile(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSanitizeUploadFilenameRejectsPathSeparators(t *testing.T) {
	tests := []string{"../evil.txt", `nested\evil.txt`, "", "."}
	for _, tt := range tests {
		t.Run(tt, func(t *testing.T) {
			if _, err := sanitizeUploadFilename(tt); err == nil {
				t.Fatalf("expected %q to be rejected", tt)
			}
		})
	}
}

func TestNormalizeUploadDirectory(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "workspace root", input: "/workspace", want: "/workspace"},
		{name: "nested absolute directory", input: "/workspace/src/", want: "/workspace/src"},
		{name: "relative directory", input: "src", want: "/workspace/src"},
		{name: "reject escaping directory", input: "/workspace/../etc", wantErr: true},
		{name: "reject sibling prefix", input: "/workspace2", wantErr: true},
		{name: "reject empty directory", input: " ", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeUploadDirectory(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizing directory: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func multipartUploadBody(t *testing.T, targetPath, filename, content string) (*bytes.Buffer, string) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("path", targetPath); err != nil {
		t.Fatalf("writing path field: %v", err)
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("creating file field: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("writing file content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing multipart writer: %v", err)
	}
	return body, writer.FormDataContentType()
}

func TestGitJobsDelegateAgentRequests(t *testing.T) {
	var wantToken string
	var asked []string
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Devpad-Agent-Token"); got != wantToken {
			t.Fatalf("expected agent token %q, got %q", wantToken, got)
		}
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/git/jobs":
			var req struct {
				ID string `json:"id"`
				agent.GitActionRequest
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decoding git job request: %v", err)
			}
			if req.ID != "job-12345678" || req.Action != "commit" || req.Message != "ship it" || len(req.Files) != 1 || req.Files[0] != "main.go" {
				t.Fatalf("unexpected git job request: %+v", req)
			}
			if req.UserName != "Dev Pad" || req.UserEmail != "devpad@example.com" {
				t.Fatalf("unexpected git user fields: %+v", req)
			}
			if req.OnBranch != "feature" {
				t.Fatalf("OnBranch = %q, want feature", req.OnBranch)
			}
			if !req.KeepPublished {
				t.Fatal("KeepPublished not passed on")
			}
			json.NewEncoder(w).Encode(agent.GitJob{ID: req.ID, Action: req.Action, State: "running"})
		case "GET /api/git/jobs/job-12345678":
			json.NewEncoder(w).Encode(agent.GitJob{ID: "job-12345678", Action: "commit", State: agent.GitJobDone, Result: &agent.GitActionResult{Success: true, Output: "committed"}})
		case "POST /api/git/jobs/job-12345678/stop":
			json.NewEncoder(w).Encode(agent.GitJob{ID: "job-12345678", Action: "commit", State: "running", Stopping: true})
		default:
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "no such git job"})
		}
	})
	wantToken = ws.AgentToken
	ctx := context.Background()

	job, err := svc.StartGitJob(ctx, 1, ws.ID, "job-12345678", GitActionRequest{
		Action:    "commit",
		Files:     []string{"main.go"},
		Message:   "ship it",
		UserName:  "Dev Pad",
		UserEmail: "devpad@example.com",
		OnBranch:  "feature",

		KeepPublished: true,
	}, 2*time.Second)
	if err != nil || job.Done() || job.Action != "commit" {
		t.Fatalf("starting: %+v %v", job, err)
	}
	job, err = svc.GitJob(ctx, 1, ws.ID, "job-12345678", time.Hour)
	if err != nil || !job.Done() || job.Result == nil || !job.Result.Success || job.Result.Output != "committed" {
		t.Fatalf("reading: %+v %v", job, err)
	}
	job, err = svc.StopGitJob(ctx, 1, ws.ID, "job-12345678")
	if err != nil || !job.Stopping {
		t.Fatalf("stopping: %+v %v", job, err)
	}
	// A wait is passed on, no longer than one request may take.
	want := []string{"POST /api/git/jobs?wait_ms=2000", "GET /api/git/jobs/job-12345678?wait_ms=300000", "POST /api/git/jobs/job-12345678/stop"}
	if !slices.Equal(asked, want) {
		t.Fatalf("asked the agent %v, want %v", asked, want)
	}

	// A job the agent doesn't have is its 404, which the IDE takes for one
	// lost as the workspace started again.
	var agentErr *agent.AgentError
	if _, err := svc.GitJob(ctx, 1, ws.ID, "job-87654321", 0); !errors.As(err, &agentErr) || agentErr.StatusCode != http.StatusNotFound {
		t.Fatalf("reading a job there isn't: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/1/git/jobs/job-87654321", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req.SetPathValue("job", "job-87654321")
	NewHandler(svc, nil).HandleGitJob(rec, authedRequest(req, testUser(1)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("reading a job there isn't: %d %s", rec.Code, rec.Body)
	}
}

// A workspace keeps its agent until it starts again. One from before git
// actions ran as jobs has no route to start one, and devpad runs none on it:
// it couldn't follow the action, nor stop it.
func TestGitJobsAreRefusedOnAnOutdatedAgent(t *testing.T) {
	asked := 0
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		asked++
		http.NotFound(w, r)
	})
	ctx := context.Background()
	if _, err := svc.StartGitJob(ctx, 1, ws.ID, "job-12345678", GitActionRequest{Action: "commit"}, 0); !errors.Is(err, ErrAgentOutdated) {
		t.Fatalf("starting a job: %v", err)
	}

	body := strings.NewReader(`{"id":"job-12345678","action":"commit","message":"m"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/git/jobs", body)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	rec := httptest.NewRecorder()
	NewHandler(svc, nil).HandleStartGitJob(rec, authedRequest(req, testUser(1)))
	var refused struct{ Error, Reason string }
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	if rec.Code != http.StatusConflict || refused.Reason != "agent_outdated" || !strings.Contains(refused.Error, "restart the workspace") {
		t.Fatalf("starting a job: %d %s", rec.Code, rec.Body)
	}
	if asked != 2 {
		t.Fatalf("asked the agent %d times, want once for each start", asked)
	}
}

// A job devpad has yet to hand the agent, as while a project branch's bundle
// is on its way, is said to be starting, never missing: its caller would take
// one that's missing for one that never ran.
func TestGitJobIsStartingUntilTheAgentHasIt(t *testing.T) {
	has := make(chan struct{})
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		select {
		case <-has:
			json.NewEncoder(w).Encode(agent.GitJob{ID: "job-12345678", Action: "checkout", State: "running"})
		default:
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "no such git job"})
		}
	})
	ctx := context.Background()

	_, started := svc.(*service).GitJobStarting(ctx, ws.ID, "job-12345678")
	job, err := svc.GitJob(ctx, 1, ws.ID, "job-12345678", 20*time.Millisecond)
	if err != nil || job.State != agent.GitJobStarting || job.ID != "job-12345678" {
		t.Fatalf("while it starts: %+v %v", job, err)
	}
	// Only that job, and only in that workspace.
	if _, err := svc.GitJob(ctx, 1, ws.ID, "job-87654321", time.Hour); !noSuchGitJob(err) {
		t.Fatalf("another job meanwhile: %v", err)
	}

	// A wait ends as soon as the agent has the job.
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(has)
		started()
	}()
	begin := time.Now()
	job, err = svc.GitJob(ctx, 1, ws.ID, "job-12345678", time.Minute)
	if err != nil || job.State != "running" || time.Since(begin) > 10*time.Second {
		t.Fatalf("once it has started, after %v: %+v %v", time.Since(begin), job, err)
	}
	started()
	if svc.(*service).gitJobStarted(ws.ID, "job-12345678") != nil {
		t.Fatal("still noted as starting")
	}
}

// The agent's answer that it has no such job is read against whether devpad
// was starting the job before it was asked: a start that ends between the
// answer and the reading leaves a job the agent has by then, which its
// caller would take for one that never ran.
func TestGitJobThatStartsAsItIsAskedForIsFound(t *testing.T) {
	ends := make(chan func(), 1)
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		select {
		case started := <-ends:
			// Answered from before the agent had the job, which devpad is
			// done starting by the time the answer is read.
			started()
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "no such git job"})
		default:
			json.NewEncoder(w).Encode(agent.GitJob{ID: "job-12345678", Action: "checkout", State: "running"})
		}
	})
	ctx := context.Background()

	_, started := svc.(*service).GitJobStarting(ctx, ws.ID, "job-12345678")
	ends <- started
	job, err := svc.GitJob(ctx, 1, ws.ID, "job-12345678", time.Minute)
	if err != nil || job.State != "running" {
		t.Fatalf("a job that started as it was asked for: %+v %v", job, err)
	}
}

// A job asked to stop while devpad is still handing it to the agent has its
// start given up, and is refused as stopped before it began. The agent has
// no such job yet, and a stop that only asked it would be lost: the job
// would then start, and run to its end.
func TestStoppingAGitJobGivesUpItsStart(t *testing.T) {
	arrived, gone := make(chan struct{}), make(chan struct{})
	stops := make(chan struct{}, 8)
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/git/jobs":
			// On its way, the start never gets as far as a job.
			io.Copy(io.Discard, r.Body)
			close(arrived)
			<-r.Context().Done()
			close(gone)
			return
		case "POST /api/git/jobs/job-12345678/stop":
			stops <- struct{}{}
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "no such git job"})
	})
	// Ended with the test, so that a start left waiting doesn't outlast it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rec := httptest.NewRecorder()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		body := strings.NewReader(`{"id":"job-12345678","action":"pull"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/git/jobs?wait_ms=60000", body).WithContext(ctx)
		req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
		NewHandler(svc, nil).HandleStartGitJob(rec, authedRequest(req, testUser(1)))
	}()
	<-arrived

	// The stop's answer is the agent's, once the start is over: no such job.
	if job, err := svc.StopGitJob(ctx, 1, ws.ID, "job-12345678"); !noSuchGitJob(err) {
		t.Fatalf("stopping a job still starting: %+v %v", job, err)
	}
	for _, c := range []chan struct{}{answered, gone} {
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatal("the start went on though its job was stopped")
		}
	}
	var refused struct{ Error, Reason string }
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	if rec.Code != http.StatusConflict || refused.Reason != "cancelled" || refused.Error != GitJobStoppedText {
		t.Fatalf("the start that was stopped: %d %s", rec.Code, rec.Body)
	}
	if len(stops) != 2 {
		t.Fatalf("asked the agent to stop %d times, want before and after the start was given up", len(stops))
	}
	if svc.(*service).gitJobStarted(ws.ID, "job-12345678") != nil {
		t.Fatal("still noted as starting")
	}
}

// A stop that reaches the agent just before the job it is for does can find
// the agent has the job once the start is given up. The start then answers
// with the job, for its caller to follow, and the stop stops it.
func TestStoppingAGitJobAsItStartsStopsIt(t *testing.T) {
	arrived := make(chan struct{})
	stops := make(chan struct{}, 8)
	running := agent.GitJob{ID: "job-12345678", Action: "pull", State: "running"}
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/git/jobs":
			// The agent has the job, and its request waits for it to end.
			io.Copy(io.Discard, r.Body)
			close(arrived)
			<-r.Context().Done()
		case "GET /api/git/jobs/job-12345678":
			json.NewEncoder(w).Encode(running)
		case "POST /api/git/jobs/job-12345678/stop":
			stops <- struct{}{}
			// The first stop came before the job.
			if len(stops) == 1 {
				w.WriteHeader(http.StatusNotFound)
				json.NewEncoder(w).Encode(map[string]string{"error": "no such git job"})
				return
			}
			stopping := running
			stopping.Stopping = true
			json.NewEncoder(w).Encode(stopping)
		}
	})
	// Ended with the test, so that a start left waiting doesn't outlast it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type started struct {
		job *agent.GitJob
		err error
	}
	start := make(chan started, 1)
	go func() {
		job, err := svc.StartGitJob(ctx, 1, ws.ID, "job-12345678", GitActionRequest{Action: "pull"}, time.Minute)
		start <- started{job, err}
	}()
	<-arrived

	job, err := svc.StopGitJob(ctx, 1, ws.ID, "job-12345678")
	if err != nil || !job.Stopping {
		t.Fatalf("stopping a job as it starts: %+v %v", job, err)
	}
	select {
	case got := <-start:
		if got.err != nil || got.job.ID != "job-12345678" || got.job.Done() {
			t.Fatalf("the start: %+v %v", got.job, got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the start went on waiting though its job was stopped")
	}
}

func TestListProcessesDelegatesAgentRequest(t *testing.T) {
	var wantToken string
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/processes" {
			t.Fatalf("unexpected agent path %q", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Fatalf("expected GET, got %s", r.Method)
		}
		if got := r.Header.Get("X-Devpad-Agent-Token"); got != wantToken {
			t.Fatalf("expected agent token %q, got %q", wantToken, got)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agent.ProcessList{
			Processes: []agent.ProcessInfo{
				{PID: 42, PPID: 1, User: "dev", State: "S", Command: "node server.js", MemoryBytes: 1024, Killable: true},
			},
		})
	})
	wantToken = ws.AgentToken

	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/workspaces/1/processes", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleListProcesses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp agent.ProcessList
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(resp.Processes) != 1 || resp.Processes[0].PID != 42 {
		t.Fatalf("unexpected process list: %+v", resp.Processes)
	}
}

func TestKillProcessDelegatesAgentRequest(t *testing.T) {
	var wantToken string
	svc, ws := setupAgentBackedWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/processes/42/kill" {
			t.Fatalf("unexpected agent path %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", r.Method)
		}
		if got := r.Header.Get("X-Devpad-Agent-Token"); got != wantToken {
			t.Fatalf("expected agent token %q, got %q", wantToken, got)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "signaled"})
	})
	wantToken = ws.AgentToken

	handler := NewHandler(svc, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/1/processes/42/kill", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req.SetPathValue("pid", "42")
	req = authedRequest(req, testUser(1))
	rec := httptest.NewRecorder()

	handler.HandleKillProcess(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
