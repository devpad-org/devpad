package workspace

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
)

// HandleGitStatus returns the git status of a workspace.
func (h *Handler) HandleGitStatus(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	status, err := h.service.GitStatus(r.Context(), user.ID, id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, status)
}

// HandleGitLog returns the commit log of a workspace.
func (h *Handler) HandleGitLog(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	count := 50
	if c := r.URL.Query().Get("count"); c != "" {
		if n, err := strconv.Atoi(c); err == nil && n > 0 && n <= 200 {
			count = n
		}
	}

	commits, err := h.service.GitLog(r.Context(), user.ID, id, count, agent.GitLogOptions{
		AllBranches: r.URL.Query().Get("all") == "true",
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"commits": commits})
}

// HandleGitCommitFiles returns the files changed by a commit.
func (h *Handler) HandleGitCommitFiles(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	commit := r.URL.Query().Get("commit")
	if commit == "" {
		writeError(w, http.StatusBadRequest, "commit is required")
		return
	}

	files, err := h.service.GitCommitFiles(r.Context(), user.ID, id, commit)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

// HandleGitCommitFileDiff returns before/after contents for a file changed by a commit.
func (h *Handler) HandleGitCommitFileDiff(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	commit := r.URL.Query().Get("commit")
	path := r.URL.Query().Get("path")
	oldPath := r.URL.Query().Get("oldPath")
	if commit == "" {
		writeError(w, http.StatusBadRequest, "commit is required")
		return
	}
	if path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	diff, err := h.service.GitCommitFileDiff(r.Context(), user.ID, id, commit, path, oldPath)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, diff)
}

// HandleGitFileDiff returns before/after contents for a staged or unstaged file.
func (h *Handler) HandleGitFileDiff(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	path := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "true"
	if path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	diff, err := h.service.GitFileDiff(r.Context(), user.ID, id, path, staged)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, diff)
}

// HandleGitBranches returns the branches of a workspace.
func (h *Handler) HandleGitBranches(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	branches, err := h.service.GitBranches(r.Context(), user.ID, id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, branches)
}

// HandleGitDiff returns the diff for a workspace or specific file.
func (h *Handler) HandleGitDiff(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	path := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "true"

	diff, err := h.service.GitDiff(r.Context(), user.ID, id, path, staged)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"diff": diff})
}

// HandleGitRemotes returns the list of remotes with their URLs.
func (h *Handler) HandleGitRemotes(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}

	remotes, err := h.service.GitRemotes(r.Context(), user.ID, id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"remotes": remotes})
}

// gitJobWait reads how long a request waits for its job to end.
func gitJobWait(r *http.Request) (time.Duration, bool) {
	raw := r.URL.Query().Get("wait_ms")
	if raw == "" {
		return 0, true
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms < 0 {
		return 0, false
	}
	return min(time.Duration(ms)*time.Millisecond, agent.MaxGitJobWait), true
}

// HandleStartGitJob starts a git action (stage, commit, push and the rest)
// as a job the caller names, and answers with the job, once it has ended if
// that is within wait_ms.
func (h *Handler) HandleStartGitJob(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	wait, ok := gitJobWait(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid wait_ms")
		return
	}

	var req struct {
		ID string `json:"id"`
		GitActionRequest
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ID == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	if req.Action == "" {
		writeError(w, http.StatusBadRequest, "action is required")
		return
	}

	job, err := h.service.StartGitJob(r.Context(), user.ID, id, req.ID, req.GitActionRequest, wait)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// HandleGitJob reads a git job, first waiting up to wait_ms for it to end.
func (h *Handler) HandleGitJob(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	wait, ok := gitJobWait(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid wait_ms")
		return
	}
	job, err := h.service.GitJob(r.Context(), user.ID, id, r.PathValue("job"), wait)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// HandleStopGitJob asks a git job to stop, and answers with it as it
// stands.
func (h *Handler) HandleStopGitJob(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, err := parseID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workspace id")
		return
	}
	job, err := h.service.StopGitJob(r.Context(), user.ID, id, r.PathValue("job"))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}
