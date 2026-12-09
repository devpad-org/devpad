package workspace

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
)

const (
	// maxCommandOutputWaitMS is the longest a read of a command's output
	// waits for more, as the agent's own limit.
	maxCommandOutputWaitMS = 5000
	// commandOutputReadBytes is how much of a command's output one read
	// returns, the most the agent gives.
	commandOutputReadBytes = 64 * 1024
)

// commandIDPattern is the agent's command ids, which a path's must match
// before it goes to the agent.
var commandIDPattern = regexp.MustCompile(`^cmd_[0-9a-f]{1,64}$`)

// HandleRunConfigurations returns what the workspace's run file says.
func (h *Handler) HandleRunConfigurations(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	configs, err := h.service.RunConfigurations(r.Context(), user.ID, id)
	if err != nil {
		handleRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, configs)
}

// HandleStartRunConfiguration starts a run configuration by its name,
// reading its command from the run file as it is now.
func (h *Handler) HandleStartRunConfiguration(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	var req struct {
		Cols    uint16 `json:"cols"`
		Rows    uint16 `json:"rows"`
		Restart bool   `json:"restart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	command, err := h.service.StartRunConfiguration(r.Context(), user.ID, id, r.PathValue("name"), RunStart{
		Size:    agent.TTYSize{Cols: req.Cols, Rows: req.Rows},
		Restart: req.Restart,
	})
	if err != nil {
		handleRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, command)
}

// HandleListCommands lists the workspace's long-running commands.
func (h *Handler) HandleListCommands(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	commands, err := h.service.ListCommands(r.Context(), user.ID, id)
	if err != nil {
		handleRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": commands})
}

// HandleReadCommandOutput reads a command's output from a cursor, waiting
// up to wait_ms for more while it runs.
func (h *Handler) HandleReadCommandOutput(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	commandID := r.PathValue("commandId")
	if !commandIDPattern.MatchString(commandID) {
		writeError(w, http.StatusNotFound, "command not found")
		return
	}
	query := r.URL.Query()
	opts := agent.CommandOutputOptions{MaxBytes: commandOutputReadBytes}
	if raw := query.Get("cursor"); raw != "" {
		cursor, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 0 {
			writeError(w, http.StatusBadRequest, "invalid cursor")
			return
		}
		opts.Cursor = cursor
	}
	if raw := query.Get("wait_ms"); raw != "" {
		wait, err := strconv.Atoi(raw)
		if err != nil || wait < 0 {
			writeError(w, http.StatusBadRequest, "invalid wait_ms")
			return
		}
		opts.WaitMS = min(wait, maxCommandOutputWaitMS)
	}
	output, err := h.service.ReadCommandOutput(r.Context(), user.ID, id, commandID, opts)
	if err != nil {
		handleRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, output)
}

// HandleStopCommand stops a command and everything it started, answering
// once it has ended.
func (h *Handler) HandleStopCommand(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	commandID := r.PathValue("commandId")
	if !commandIDPattern.MatchString(commandID) {
		writeError(w, http.StatusNotFound, "command not found")
		return
	}
	command, err := h.service.StopCommand(r.Context(), user.ID, id, commandID)
	if err != nil {
		handleRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, command)
}

// handleRunError maps the errors of run configurations and commands, and
// any other as handleServiceError does.
func handleRunError(w http.ResponseWriter, err error) {
	var running *agent.RunningError
	switch {
	case errors.As(err, &running):
		writeJSON(w, http.StatusConflict, map[string]any{"error": running.Error(), "reason": "running", "running": running.Running})
	case errors.Is(err, ErrRunConfigurationNotFound):
		writeError(w, http.StatusNotFound, ErrRunConfigurationNotFound.Error())
	case errors.Is(err, ErrRunFileInvalid):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		handleServiceError(w, err)
	}
}
