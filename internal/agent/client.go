package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultPort is the port the agent listens on inside workspace containers.
const DefaultPort = 9100

// FileEntry represents a file or directory returned by the agent.
type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Type    string `json:"type"` // "file" or "directory"
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

// ListFilesOptions controls how directory listings are produced.
type ListFilesOptions struct {
	Recursive  bool
	MaxDepth   int
	MaxEntries int
}

// FileList is the response returned by the workspace agent file listing API.
type FileList struct {
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
}

// Client communicates with the devpad-agent running inside a workspace container.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// CommandOutputOptions controls a read of a managed command's output.
type CommandOutputOptions struct {
	// Cursor is where to read from: 0, or the NextCursor of the last read.
	Cursor int64
	// MaxBytes bounds the output returned.
	MaxBytes int
	// WaitMS is how long to wait for new output when there is none yet.
	WaitMS int
}

// GitLogOptions controls which commits are returned from the git log.
type GitLogOptions struct {
	AllBranches bool
}

// NewClient creates a new agent Client for the given host, port, and auth token.
func NewClient(host string, port int, token string) *Client {
	return &Client{
		baseURL: fmt.Sprintf("http://%s:%d", host, port),
		token:   token,
		http:    &http.Client{Timeout: 6 * time.Minute},
	}
}

// setAuth adds the agent authentication header to a request.
func (c *Client) setAuth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("X-Devpad-Agent-Token", c.token)
	}
}

// Token returns the agent auth token.
func (c *Client) Token() string {
	return c.token
}

// do adds the auth header and performs the request.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	c.setAuth(req)
	return c.http.Do(req)
}

// Healthz checks if the agent is healthy.
// The health endpoint does not require authentication.
func (c *Client) Healthz(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("agent health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agent unhealthy: status %d", resp.StatusCode)
	}
	return nil
}

// WaitReady polls the agent's health endpoint until it responds successfully
// or the context is cancelled. It uses exponential backoff starting at 250ms
// and capping at 2s, suitable for waiting on a container that was just started
// or restarted.
func (c *Client) WaitReady(ctx context.Context) error {
	backoff := 250 * time.Millisecond
	maxBackoff := 2 * time.Second

	for {
		err := c.Healthz(ctx)
		if err == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("agent not ready: %w", ctx.Err())
		case <-time.After(backoff):
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// Version returns the version string of the running agent.
// If the endpoint is not available (old agent), it returns an empty string and no error.
// The version endpoint does not require authentication.
func (c *Client) Version(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("agent version check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("agent version: unexpected status %d", resp.StatusCode)
	}
	var result struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decoding version: %w", err)
	}
	return result.Version, nil
}

// ListFiles lists the contents of a directory inside the workspace.
func (c *Client) ListFiles(ctx context.Context, path string, opts ListFilesOptions) (*FileList, error) {
	values := url.Values{}
	values.Set("path", path)
	if opts.Recursive {
		values.Set("recursive", "true")
	}
	if opts.MaxDepth > 0 {
		values.Set("max_depth", fmt.Sprintf("%d", opts.MaxDepth))
	}
	if opts.MaxEntries > 0 {
		values.Set("max_entries", fmt.Sprintf("%d", opts.MaxEntries))
	}

	u := fmt.Sprintf("%s/api/files?%s", c.baseURL, values.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("listing files: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	var result FileList
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}

// ReadFile reads the contents of a file inside the workspace.
func (c *Client) ReadFile(ctx context.Context, path string) ([]byte, error) {
	u := fmt.Sprintf("%s/api/file?path=%s", c.baseURL, url.QueryEscape(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20)) // 10MB limit
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}
	return data, nil
}

// WriteFile writes content to a file inside the workspace.
func (c *Client) WriteFile(ctx context.Context, path string, content []byte) error {
	return c.UploadFile(ctx, path, bytes.NewReader(content))
}

// UploadFile streams file content into a file inside the workspace.
func (c *Client) UploadFile(ctx context.Context, path string, content io.Reader) error {
	u := fmt.Sprintf("%s/api/file?path=%s", c.baseURL, url.QueryEscape(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, content)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("uploading file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// DeleteFile deletes a file or directory inside the workspace.
func (c *Client) DeleteFile(ctx context.Context, path string) error {
	u := fmt.Sprintf("%s/api/file?path=%s", c.baseURL, url.QueryEscape(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("deleting file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// CreateDirectory creates a directory inside the workspace.
func (c *Client) CreateDirectory(ctx context.Context, path string) error {
	u := fmt.Sprintf("%s/api/file/mkdir?path=%s", c.baseURL, url.QueryEscape(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("creating directory: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// RenameFile renames or moves a file or directory inside the workspace.
func (c *Client) RenameFile(ctx context.Context, oldPath, newPath string) error {
	payload, err := json.Marshal(map[string]string{
		"oldPath": oldPath,
		"newPath": newPath,
	})
	if err != nil {
		return fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/file/rename", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("renaming file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return parseError(resp)
	}
	return nil
}

// TerminalURL returns the WebSocket URL for a terminal session on this agent.
func (c *Client) TerminalURL() string {
	return strings.Replace(c.baseURL, "http://", "ws://", 1) + "/ws/terminal"
}

// SearchResult represents a single matching line from a search, with the
// lines around it that the search asked for.
type SearchResult struct {
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Content string   `json:"content"`
	Before  []string `json:"before,omitempty"`
	After   []string `json:"after,omitempty"`
}

// SearchOptions is what a search looks for.
type SearchOptions struct {
	// Pattern is a Go regular expression lines must match. It may be empty
	// only with FilesOnly, which then lists the files PathFilter picks.
	Pattern string
	// PathFilter limits the search to the paths it picks: a glob, or text
	// they contain.
	PathFilter string
	MaxResults int
	// ContextLines asks for this many lines before and after each match.
	ContextLines int
	// FilesOnly asks for the paths of matching files instead of lines.
	FilesOnly bool
}

// SearchResponse is what a search found: matching lines, or with FilesOnly
// the files. Truncated says it stopped at its most results with more to
// find.
type SearchResponse struct {
	Results   []SearchResult `json:"results"`
	Files     []string       `json:"files"`
	Truncated bool           `json:"truncated"`
}

// maxSearchResponse bounds a search response read from the workspace,
// which may not keep to the results and context asked for.
const maxSearchResponse = 4 << 20

// SearchFiles searches for a regex pattern across files in the workspace.
func (c *Client) SearchFiles(ctx context.Context, opts SearchOptions) (*SearchResponse, error) {
	payload, err := json.Marshal(map[string]any{
		"pattern":       opts.Pattern,
		"path_filter":   opts.PathFilter,
		"max_results":   opts.MaxResults,
		"context_lines": opts.ContextLines,
		"files_only":    opts.FilesOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/search", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("searching files: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	var result SearchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSearchResponse)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}

// CommandResult holds the output of a command execution.
type CommandResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
}

// ManagedCommand represents a background command session inside the workspace container.
type ManagedCommand struct {
	CommandID  string `json:"command_id"`
	Command    string `json:"command"`
	CWD        string `json:"cwd"`
	Status     string `json:"status"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	// StopsAt is when the agent stops a foreground command that still
	// runs. An agent from before it did leaves it empty.
	StopsAt string `json:"stops_at,omitempty"`
	Cursor  int64  `json:"cursor"`
	// Source says who started the command, empty for one started without
	// one or by an agent from before sources.
	Source CommandSource `json:"source,omitempty"`
	// Name is the run configuration the command runs, for a run's only.
	Name string `json:"name,omitempty"`
}

// CommandSource says who started a long-running command.
type CommandSource string

const (
	// CommandSourceRun is a run configuration the user started from the
	// IDE, which runs in a terminal, one at a time for each name.
	CommandSourceRun CommandSource = "run"
	// CommandSourceAgent is a command an AI agent started.
	CommandSourceAgent CommandSource = "agent"
	// CommandSourceSetup is a project's setup script.
	CommandSourceSetup CommandSource = "setup"
)

// TTYSize is the size of the terminal a run configuration runs in.
type TTYSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// RunningError refuses to start a run configuration that already runs,
// naming the command that runs it.
type RunningError struct {
	Running ManagedCommand
}

func (e *RunningError) Error() string {
	return fmt.Sprintf("%s is already running", e.Running.Name)
}

// CommandOutput holds buffered output read from a managed command session.
type CommandOutput struct {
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

// RunCommand executes a shell command in the workspace container.
func (c *Client) RunCommand(ctx context.Context, command string) (*CommandResult, error) {
	payload, err := json.Marshal(map[string]string{
		"command": command,
	})
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/command", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("running command: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	var result CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}

// StartCommand starts a long-running command, such as a dev server, saying
// who starts it. The agent runs only a few of them at once.
func (c *Client) StartCommand(ctx context.Context, source CommandSource, command, cwd string) (*ManagedCommand, error) {
	return c.startCommand(ctx, startCommandRequest{Command: command, CWD: cwd, Source: source})
}

// StartForegroundCommand starts a command the caller waits for, as
// run_command does, which the agent stops once timeout has passed. The
// agent counts these apart from long-running ones, so that dev servers
// leave room for them. The status it returns has StopsAt set, except from
// an agent from before it stopped them, which leaves that to its caller.
func (c *Client) StartForegroundCommand(ctx context.Context, command, cwd string, timeout time.Duration) (*ManagedCommand, error) {
	return c.startCommand(ctx, startCommandRequest{Command: command, CWD: cwd, Foreground: true, TimeoutMS: timeout.Milliseconds()})
}

// StartRunCommand starts the run configuration name's command in a
// terminal of the size given. One that already runs is refused with a
// *RunningError. An agent from before run configurations would start it
// as any other command, so the caller first lists the agent's commands
// (ListCommands), which such an agent refuses.
func (c *Client) StartRunCommand(ctx context.Context, name, command, cwd string, size TTYSize) (*ManagedCommand, error) {
	return c.startCommand(ctx, startCommandRequest{Command: command, CWD: cwd, Source: CommandSourceRun, Name: name, TTY: &size})
}

type startCommandRequest struct {
	Command    string        `json:"command"`
	CWD        string        `json:"cwd"`
	Foreground bool          `json:"foreground,omitempty"`
	TimeoutMS  int64         `json:"timeout_ms,omitempty"`
	Source     CommandSource `json:"source,omitempty"`
	Name       string        `json:"name,omitempty"`
	TTY        *TTYSize      `json:"tty,omitempty"`
}

func (c *Client) startCommand(ctx context.Context, body startCommandRequest) (*ManagedCommand, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/commands", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("starting command: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusConflict && body.Source == CommandSourceRun {
		var refusal struct {
			Error   string         `json:"error"`
			Reason  string         `json:"reason"`
			Running ManagedCommand `json:"running"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxCommandStatusResponse)).Decode(&refusal); err != nil {
			return nil, fmt.Errorf("decoding response: %w", err)
		}
		if refusal.Reason == "running" {
			return nil, &RunningError{Running: refusal.Running}
		}
		return nil, &AgentError{StatusCode: resp.StatusCode, Message: refusal.Error}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	return decodeCommandStatus(resp.Body)
}

// maxCommandListResponse bounds the list of a workspace's commands. The
// agent keeps at most a few dozen, each repeating a command a model may
// have written.
const maxCommandListResponse = 16 << 20

// ListCommands lists the workspace's long-running commands, running or
// kept since they finished, oldest first. An agent from before it listed
// them is refused with ErrAgentOutdated.
func (c *Client) ListCommands(ctx context.Context) ([]ManagedCommand, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/commands", nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("listing commands: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, ErrAgentOutdated
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	var result struct {
		Commands []ManagedCommand `json:"commands"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCommandListResponse)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	if result.Commands == nil {
		result.Commands = []ManagedCommand{}
	}
	return result.Commands, nil
}

// maxCommandStatusResponse bounds a command's status read from the
// workspace. A status repeats its command, which a model wrote, so this
// leaves room for a long script with every byte escaped.
const maxCommandStatusResponse = 4 << 20

// decodeCommandStatus reads a command's status from the workspace, which
// is refused unread past maxCommandStatusResponse.
func decodeCommandStatus(body io.Reader) (*ManagedCommand, error) {
	var result ManagedCommand
	if err := json.NewDecoder(io.LimitReader(body, maxCommandStatusResponse)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}

// CommandStatus returns metadata for a managed command session.
func (c *Client) CommandStatus(ctx context.Context, commandID string) (*ManagedCommand, error) {
	return c.WaitCommand(ctx, commandID, 0)
}

// WaitCommand returns a managed command's status once it has finished, or
// once wait has passed while it still runs. The agent waits at most five
// minutes per request; an agent from before it could wait answers at once.
func (c *Client) WaitCommand(ctx context.Context, commandID string, wait time.Duration) (*ManagedCommand, error) {
	u := c.baseURL + "/api/commands/" + url.PathEscape(commandID)
	if wait > 0 {
		u += fmt.Sprintf("?wait_ms=%d", wait.Milliseconds())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting command status: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	return decodeCommandStatus(resp.Body)
}

// maxCommandOutputResponse bounds a command output response read from the
// workspace, which may not respect max_bytes.
const maxCommandOutputResponse = 6*64*1024 + 64*1024

// ReadCommandOutput reads buffered output from a managed command session.
func (c *Client) ReadCommandOutput(ctx context.Context, commandID string, opts CommandOutputOptions) (*CommandOutput, error) {
	u := fmt.Sprintf("%s/api/commands/%s/output?cursor=%d&max_bytes=%d&wait_ms=%d", c.baseURL, url.PathEscape(commandID), opts.Cursor, opts.MaxBytes, opts.WaitMS)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("reading command output: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	// The agent returns at most 64 KB of output per read. JSON can escape
	// each byte into six, so anything much larger is refused unread.
	var result CommandOutput
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCommandOutputResponse)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}

// StopCommand stops a managed command session and its process group.
func (c *Client) StopCommand(ctx context.Context, commandID string) (*ManagedCommand, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/commands/"+url.PathEscape(commandID)+"/stop", nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("stopping command: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}

	return decodeCommandStatus(resp.Body)
}

// GitStatus represents the status of a git repository.
type GitStatus struct {
	IsRepo bool   `json:"isRepo"`
	Branch string `json:"branch"`
	// Head is HEAD's commit, empty before the first commit, and nil from
	// an agent older than expected heads (GitActionRequest.ExpectedHead).
	Head      *string         `json:"head,omitempty"`
	Files     []GitFileStatus `json:"files"`
	Ahead     int             `json:"ahead"`
	Behind    int             `json:"behind"`
	Remotes   []string        `json:"remotes"`
	UserName  string          `json:"userName"`
	UserEmail string          `json:"userEmail"`
	// Operation is a rebase or merge stopped part-way, nil when there is
	// none.
	Operation *GitOperation `json:"operation,omitempty"`
	// Blocked maps each action the repo's state blocks to the reason, which
	// the agent also refuses the action for.
	Blocked map[string]string `json:"blocked,omitempty"`
	// Busy is work holding the repo, nil when there is none.
	Busy *GitBusy `json:"busy,omitempty"`
	// Jobs are the git actions running in the workspace, none an empty
	// list. It is nil, and sent as null, for an agent from before git
	// actions ran as jobs, on which devpad runs none (ErrAgentOutdated).
	Jobs []GitJob `json:"jobs"`
}

// GitBusy is work holding a workspace repo: one of devpad's git actions,
// or git run outside them, such as a rebase in a terminal.
type GitBusy struct {
	Action   string     `json:"action"`
	Terminal bool       `json:"terminal,omitempty"`
	Since    *time.Time `json:"since,omitempty"`
	// Job is the job running devpad's action, by which it can be stopped.
	Job string `json:"job,omitempty"`
}

// GitJob is a git action running in a workspace, or one that has ended,
// with what it came to. The agent keeps it, so that the request that
// started it needn't last as long as git does: a caller reads it by the ID
// it chose for it.
type GitJob struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	// State is "running" or "done", or "starting" for one devpad has yet
	// to hand the agent.
	State      string     `json:"state"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Stopping is set once a running job has been asked to stop.
	Stopping bool `json:"stopping,omitempty"`
	// Result is what a job that is done came to.
	Result *GitActionResult `json:"result,omitempty"`
}

// Done reports whether the job has ended.
func (j *GitJob) Done() bool { return j.State == GitJobDone }

const (
	// GitJobDone is the state of a job that has ended.
	GitJobDone = "done"
	// GitJobStarting is the state devpad gives a job it is still starting,
	// which the agent doesn't have yet.
	GitJobStarting = "starting"
)

// ErrAgentOutdated is returned for a git action in a workspace whose agent
// is from before they ran as jobs. A workspace keeps its agent until it
// starts again, and devpad runs no action it couldn't follow or stop.
var ErrAgentOutdated = errors.New("the workspace's agent is from before this version of devpad: restart the workspace to update it")

// MaxGitJobWait is the longest one request waits for a job to end, inside
// the client's own timeout. A caller waits longer in several.
const MaxGitJobWait = 5 * time.Minute

// GitOperation is a rebase, merge, cherry-pick or revert that has stopped
// part-way, usually on a conflict. The workspace reports it, so it is fit
// only for showing.
type GitOperation struct {
	// Kind is "rebase", "merge", "cherry-pick" or "revert".
	Kind string `json:"kind"`
	// Branch is the branch being rebased, since HEAD is detached meanwhile.
	Branch string `json:"branch,omitempty"`
	// Step is the commit a rebase stopped at, counting from 1, of Total.
	Step  int `json:"step,omitempty"`
	Total int `json:"total,omitempty"`
	// Paused is set when a rebase waits with no commit half-applied, as at
	// an edit step of an interactive one.
	Paused bool `json:"paused,omitempty"`
	// CommitFirst is set when a rebase won't go on until what's staged has
	// been committed, as at a break step of an interactive one.
	CommitFirst bool `json:"commitFirst,omitempty"`
	// Replays is set when a rebase paused before a step it begins again on
	// Continue, as one git was stopped part-way through.
	Replays bool `json:"replays,omitempty"`
	// NotBegun is set when a rebase was stopped before its first step, as it
	// checked out the commit it rebases onto: only Abort puts it right.
	NotBegun bool `json:"notBegun,omitempty"`
}

// GitFileStatus represents a single file in git status.
type GitFileStatus struct {
	Path       string `json:"path"`
	StatusCode string `json:"statusCode"`
	Status     string `json:"status"`
	Staged     bool   `json:"staged"`
}

// GitCommit represents a single commit from git log.
type GitCommit struct {
	Hash      string   `json:"hash"`
	ShortHash string   `json:"shortHash"`
	Parents   []string `json:"parents"`
	Author    string   `json:"author"`
	Email     string   `json:"email"`
	Timestamp string   `json:"timestamp"`
	Message   string   `json:"message"`
}

// GitCommitFile represents a file changed by a commit.
type GitCommitFile struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
}

// GitFileDiff represents the before/after contents for a changed file.
type GitFileDiff struct {
	Path        string `json:"path"`
	OldPath     string `json:"oldPath,omitempty"`
	Status      string `json:"status"`
	OldContent  string `json:"oldContent"`
	NewContent  string `json:"newContent"`
	OldFileName string `json:"oldFileName"`
	NewFileName string `json:"newFileName"`
}

// GitBranches represents the branch listing.
type GitBranches struct {
	Branches []GitBranch `json:"branches"`
	Current  string      `json:"current"`
}

// GitBranch represents a single git branch.
type GitBranch struct {
	Name         string `json:"name"`
	Hash         string `json:"hash"`
	Upstream     string `json:"upstream"`
	Current      bool   `json:"current"`
	Remote       bool   `json:"remote"`
	RemoteName   string `json:"remoteName,omitempty"`
	RemoteBranch string `json:"remoteBranch,omitempty"`
}

// GitRemote represents a single git remote with fetch and push URLs.
type GitRemote struct {
	Name     string `json:"name"`
	FetchURL string `json:"fetchUrl"`
	PushURL  string `json:"pushUrl"`
}

// GitActionRequest holds the parameters for a git action sent to the agent.
type GitActionRequest struct {
	Action      string   `json:"action"`
	Files       []string `json:"files,omitempty"`
	Message     string   `json:"message,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Remote      string   `json:"remote,omitempty"`
	URL         string   `json:"url,omitempty"`
	NewName     string   `json:"newName,omitempty"`
	UserName    string   `json:"userName,omitempty"`
	UserEmail   string   `json:"userEmail,omitempty"`
	Host        string   `json:"host,omitempty"`
	KeyType     string   `json:"keyType,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	// Force stages conflicted files that still hold conflict markers,
	// once the user has confirmed it.
	Force bool `json:"force,omitempty"`
	// OnBranch is the branch the action was started for: the agent refuses
	// it once another is checked out.
	OnBranch string `json:"onBranch,omitempty"`
	// ExpectedHead, when set, is the commit HEAD must be at, empty for none
	// yet: the agent refuses the action (head_moved) once HEAD has moved.
	// An agent older than it ignores it.
	ExpectedHead *string `json:"expectedHead,omitempty"`
	// KeepPublished refuses a rebase that would rewrite commits the
	// project's copy of the branch already has.
	KeepPublished bool `json:"keepPublished,omitempty"`
}

// GitSSHHostKeyPrompt describes an SSH host key that needs user approval.
type GitSSHHostKeyPrompt struct {
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	RawOutput   string `json:"rawOutput,omitempty"`
}

// GitActionResult represents the result of a git action. The workspace
// reports what the action did, worked out from its repo before and after
// (Outcome, Reason, the heads, ReloadFiles), so it is fit only for showing;
// Output is git's own text. An agent older than outcomes sends only
// Success, Output, Error and SSHHostKey.
type GitActionResult struct {
	Success bool `json:"success"`
	// Outcome is "done", "unchanged", "stopped", "refused" or "failed".
	Outcome string `json:"outcome,omitempty"`
	// Reason says why an action was refused or failed, when known.
	Reason      string        `json:"reason,omitempty"`
	Output      string        `json:"output"`
	Error       string        `json:"error,omitempty"`
	HeadBefore  string        `json:"headBefore,omitempty"`
	HeadAfter   string        `json:"headAfter,omitempty"`
	ReloadFiles bool          `json:"reloadFiles,omitempty"`
	Operation   *GitOperation `json:"operation,omitempty"`
	Commit      string        `json:"commit,omitempty"`
	// HookError is what the post-checkout hook said, or how it ended, where
	// it failed once a checkout had switched branches, which is done all the
	// same.
	HookError string `json:"hookError,omitempty"`
	// Paths are the files the outcome is about: those Stage all left out
	// because they conflict, or those a conflict_markers refusal names.
	Paths []string `json:"paths,omitempty"`
	// Checkout is what a switch to a project branch brought in.
	Checkout   *GitProjectCheckout  `json:"checkout,omitempty"`
	SSHHostKey *GitSSHHostKeyPrompt `json:"sshHostKey,omitempty"`
}

// GitProjectCheckout is what a switch to a project branch brought into a
// project workspace's repo.
type GitProjectCheckout struct {
	Branch string `json:"branch"`
	// Upstream is the local ref holding devpad's copy, devpad/<branch>,
	// and UpstreamSHA its commit, which differs from the result's HeadAfter
	// when the local branch already existed and has diverged.
	Upstream    string `json:"upstream"`
	UpstreamSHA string `json:"upstreamSha,omitempty"`
	// Created is set when the workspace had no such branch.
	Created bool `json:"created,omitempty"`
}

// GitStatus returns the current git status of the workspace.
func (c *Client) GitStatus(ctx context.Context) (*GitStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/git/status", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result GitStatus
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git status: %w", err)
	}
	return &result, nil
}

// GitLog returns the commit log.
func (c *Client) GitLog(ctx context.Context, count int, opts GitLogOptions) ([]GitCommit, error) {
	u, err := url.Parse(fmt.Sprintf("%s/api/git/commits", c.baseURL))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("count", fmt.Sprintf("%d", count))
	if opts.AllBranches {
		q.Set("all", "true")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git log: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result struct {
		Commits []GitCommit `json:"commits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git log: %w", err)
	}
	return result.Commits, nil
}

// GitCommitFiles returns the files changed by a commit.
func (c *Client) GitCommitFiles(ctx context.Context, commit string) ([]GitCommitFile, error) {
	u, err := url.Parse(fmt.Sprintf("%s/api/git/commit-files", c.baseURL))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("commit", commit)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git commit files: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result struct {
		Files []GitCommitFile `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git commit files: %w", err)
	}
	return result.Files, nil
}

// GitCommitFileDiff returns the before/after contents for one file in a commit.
func (c *Client) GitCommitFileDiff(ctx context.Context, commit, path, oldPath string) (*GitFileDiff, error) {
	u, err := url.Parse(fmt.Sprintf("%s/api/git/commit-diff", c.baseURL))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("commit", commit)
	q.Set("path", path)
	if oldPath != "" {
		q.Set("oldPath", oldPath)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git commit diff: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result GitFileDiff
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git commit diff: %w", err)
	}
	return &result, nil
}

// GitFileDiff returns before/after contents for one staged or unstaged file.
func (c *Client) GitFileDiff(ctx context.Context, path string, staged bool) (*GitFileDiff, error) {
	u, err := url.Parse(fmt.Sprintf("%s/api/git/file-diff", c.baseURL))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("path", path)
	if staged {
		q.Set("staged", "true")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git file diff: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result GitFileDiff
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git file diff: %w", err)
	}
	return &result, nil
}

// GitBranches returns the list of branches.
func (c *Client) GitBranches(ctx context.Context) (*GitBranches, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/git/branches", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git branches: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result GitBranches
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git branches: %w", err)
	}
	return &result, nil
}

// GitDiff returns the diff for the workspace or a specific file.
func (c *Client) GitDiff(ctx context.Context, path string, staged bool) (string, error) {
	u := fmt.Sprintf("%s/api/git/diff?path=%s&staged=%t", c.baseURL, url.QueryEscape(path), staged)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("git diff: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", parseError(resp)
	}
	var result struct {
		Diff string `json:"diff"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decoding git diff: %w", err)
	}
	return result.Diff, nil
}

// GitRemotes returns the list of remotes with their URLs.
func (c *Client) GitRemotes(ctx context.Context) ([]GitRemote, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/git/remotes", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("git remotes: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var result struct {
		Remotes []GitRemote `json:"remotes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding git remotes: %w", err)
	}
	return result.Remotes, nil
}

// StartGitJob starts a git action (stage, commit, push, pull and the rest)
// as the job id, which the caller chooses, and returns the job, once it has
// ended if that is within wait. Starting an ID again only finds its job. An
// agent from before jobs is refused with ErrAgentOutdated, having run
// nothing.
func (c *Client) StartGitJob(ctx context.Context, id string, req GitActionRequest, wait time.Duration) (*GitJob, error) {
	payload, err := json.Marshal(struct {
		ID string `json:"id"`
		GitActionRequest
	}{id, req})
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/git/jobs"+gitJobWait(wait), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	return c.doGitJob(httpReq, "starting git job", true)
}

// GitJob reads the job id, first waiting up to wait for it to end. A job
// the agent doesn't have, as once the workspace has started again, is a 404
// AgentError.
func (c *Client) GitJob(ctx context.Context, id string, wait time.Duration) (*GitJob, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/git/jobs/"+url.PathEscape(id)+gitJobWait(wait), nil)
	if err != nil {
		return nil, err
	}
	return c.doGitJob(req, "reading git job", false)
}

// StopGitJob asks the job id to stop, which stops its git as ctrl-C would,
// and returns the job as it stands: it ends once git has gone.
func (c *Client) StopGitJob(ctx context.Context, id string) (*GitJob, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/git/jobs/"+url.PathEscape(id)+"/stop", nil)
	if err != nil {
		return nil, err
	}
	return c.doGitJob(req, "stopping git job", false)
}

// gitJobWait is the query that has a request wait for its job.
func gitJobWait(wait time.Duration) string {
	if wait <= 0 {
		return ""
	}
	return fmt.Sprintf("?wait_ms=%d", min(wait, MaxGitJobWait).Milliseconds())
}

// doGitJob sends a request the agent answers with a job. Where it starts
// one, a 404 is an agent with no such route, from before jobs.
func (c *Client) doGitJob(req *http.Request, what string, starts bool) (*GitJob, error) {
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer resp.Body.Close()
	if starts && resp.StatusCode == http.StatusNotFound {
		return nil, ErrAgentOutdated
	}
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	var job GitJob
	if err := json.NewDecoder(resp.Body).Decode(&job); err != nil {
		return nil, fmt.Errorf("decoding git job: %w", err)
	}
	return &job, nil
}

// RunGitAction runs a git action to its end, for devpad's own use, and
// returns what it came to. If ctx ends first, the action is asked to stop.
func (c *Client) RunGitAction(ctx context.Context, req GitActionRequest) (*GitActionResult, error) {
	id, err := NewGitJobID()
	if err != nil {
		return nil, err
	}
	job, err := c.StartGitJob(ctx, id, req, MaxGitJobWait)
	for err == nil && !job.Done() {
		job, err = c.GitJob(ctx, id, MaxGitJobWait)
	}
	if err != nil {
		if ctx.Err() != nil {
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_, _ = c.StopGitJob(stopCtx, id)
		}
		return nil, err
	}
	if job.Result == nil {
		return nil, errors.New("the git job ended with no result")
	}
	return job.Result, nil
}

// NewGitJobID makes an ID for a job devpad starts itself.
func NewGitJobID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("naming a git job: %w", err)
	}
	return "devpad-" + hex.EncodeToString(b), nil
}

// AgentError represents an error response from the workspace agent,
// preserving the HTTP status code so callers can forward it appropriately.
type AgentError struct {
	StatusCode int
	Message    string
	SSHHostKey *GitSSHHostKeyPrompt
	// Conflicts lists the conflicting paths when a merge is refused: all
	// of them, or the first of the ConflictCount there are.
	Conflicts []string
	// ConflictCount is how many paths conflict when the repo agent names
	// only the first of them, and otherwise 0.
	ConflictCount int
	// Reason says why a workspace agent refused a repo route that writes
	// its repo, such as ReasonBusy; empty for any other error.
	Reason string
	// ReloadFiles is set where a workspace agent's git failed part-way, as a
	// switch to a project branch can, and may have rewritten files on disk.
	ReloadFiles bool
}

// ReasonBusy is the Reason of a refusal because other git work held the
// workspace repo at the time: unlike the route's other 409s, it is worth
// trying again.
const ReasonBusy = "busy"

// Busy reports whether the agent refused because other git work held the
// workspace repo.
func (e *AgentError) Busy() bool {
	return e.Reason == ReasonBusy
}

// ConflictsLeftOut is how many of a refused merge's conflicting paths
// Conflicts leaves out.
func (e *AgentError) ConflictsLeftOut() int {
	return max(e.ConflictCount-len(e.Conflicts), 0)
}

func (e *AgentError) Error() string {
	return fmt.Sprintf("agent error (%d): %s", e.StatusCode, e.Message)
}

// maxErrorResponse bounds an error read from the workspace. The largest
// devpad's agents send is a refused merge's, whose list of conflicting
// paths the repo agent keeps well inside this.
const maxErrorResponse = 1 << 20

func parseError(resp *http.Response) error {
	var errResp struct {
		Error         string               `json:"error"`
		SSHHostKey    *GitSSHHostKeyPrompt `json:"sshHostKey,omitempty"`
		Conflicts     []string             `json:"conflicts,omitempty"`
		ConflictCount int                  `json:"conflict_count,omitempty"`
		Reason        string               `json:"reason,omitempty"`
		ReloadFiles   bool                 `json:"reloadFiles,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxErrorResponse)).Decode(&errResp); err != nil {
		return &AgentError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("unexpected status %d", resp.StatusCode)}
	}
	return &AgentError{
		StatusCode: resp.StatusCode, Message: errResp.Error, SSHHostKey: errResp.SSHHostKey, Conflicts: errResp.Conflicts,
		ConflictCount: errResp.ConflictCount, Reason: errResp.Reason, ReloadFiles: errResp.ReloadFiles,
	}
}
