package forge

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/devpad-org/devpad/internal/auth"
)

// Handler holds the HTTP handlers for forge accounts.
type Handler struct {
	service Service
}

// NewHandler creates a forge Handler.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// HandleListAccounts lists every known forge host with the user's account
// on it.
func (h *Handler) HandleListAccounts(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	accounts, err := h.service.Accounts(r.Context(), user.ID)
	if err != nil {
		h.writeServiceError(w, err, "list forge accounts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

// HandleConnect checks a token with the forge and saves it.
func (h *Handler) HandleConnect(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	account, err := h.service.Connect(r.Context(), user.ID, r.PathValue("host"), req.Token)
	if err != nil {
		h.writeServiceError(w, err, "save the forge token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": account})
}

// HandleCheck asks the forge again about the user's saved token.
func (h *Handler) HandleCheck(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	account, err := h.service.Check(r.Context(), user.ID, r.PathValue("host"))
	if err != nil {
		h.writeServiceError(w, err, "check the forge token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": account})
}

// HandleDisconnect deletes the user's token for a host.
func (h *Handler) HandleDisconnect(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if err := h.service.Disconnect(r.Context(), user.ID, r.PathValue("host")); err != nil {
		h.writeServiceError(w, err, "remove the forge token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleProjectRepo reads a project's upstream from its forge.
func (h *Handler) HandleProjectRepo(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	repo, err := h.service.ProjectRepo(r.Context(), user.ID, id)
	if err != nil {
		h.writeServiceError(w, err, "read the project's forge repository")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": repo})
}

// HandleSetProjectFork makes a repository the project's fork, once the
// forge says it is a fork of the upstream the user can push to, or leaves
// the project with none for an empty one.
func (h *Handler) HandleSetProjectFork(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	var req struct {
		Fork string `json:"fork"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	repo, err := h.service.SetProjectFork(r.Context(), user.ID, id, req.Fork)
	if err != nil {
		h.writeServiceError(w, err, "set the project's fork")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": repo})
}

// HandleCreateProjectFork forks the project's upstream into the user's own
// account and makes it the project's fork.
func (h *Handler) HandleCreateProjectFork(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	repo, err := h.service.CreateProjectFork(r.Context(), user.ID, id)
	if err != nil {
		h.writeServiceError(w, err, "fork the upstream")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": repo})
}

// HandleUseParent makes the project's upstream, the user's fork, the
// project's fork, and the repository it is a fork of the upstream.
func (h *Handler) HandleUseParent(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	repo, err := h.service.UseParentAsUpstream(r.Context(), user.ID, id)
	if err != nil {
		h.writeServiceError(w, err, "contribute to the fork's parent")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": repo})
}

// HandleProjectIssues lists the open issues of a project's upstream: a page
// of them, for a search or a label when given.
func (h *Handler) HandleProjectIssues(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	query := r.URL.Query()
	q := IssueQuery{Search: query.Get("search"), Label: query.Get("label"), Page: 1}
	if p := query.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid page")
			return
		}
		q.Page = n
	}
	issues, err := h.service.ProjectIssues(r.Context(), user.ID, id, q)
	if err != nil {
		h.writeServiceError(w, err, "list the project's issues")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": issues})
}

// HandleProjectIssue reads one issue of a project's upstream, with a new
// task's description quoting it.
func (h *Handler) HandleProjectIssue(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	number, ok := pathID(w, r, "number", "invalid issue number")
	if !ok {
		return
	}
	issue, err := h.service.ProjectIssue(r.Context(), user.ID, id, number)
	if err != nil {
		h.writeServiceError(w, err, "read the issue")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": issue})
}

// HandleTaskIssue reads the issue a task was made from as it is now.
func (h *Handler) HandleTaskIssue(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	id, ok := pathID(w, r, "id", "invalid project id")
	if !ok {
		return
	}
	taskID, ok := pathID(w, r, "taskId", "invalid task id")
	if !ok {
		return
	}
	issue, err := h.service.TaskIssue(r.Context(), user.ID, id, taskID)
	if err != nil {
		h.writeServiceError(w, err, "read the task's issue")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forge": issue})
}

// pathID reads a positive id from the path, answering with message when
// there's none.
func pathID(w http.ResponseWriter, r *http.Request, name, message string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, message)
		return 0, false
	}
	return id, true
}

// writeServiceError answers with what the service's error means to the
// user; what it can't, it logs and answers as a server error.
func (h *Handler) writeServiceError(w http.ResponseWriter, err error, doing string) {
	var (
		limit  *RateLimitError
		apiErr *APIError
	)
	switch {
	case errors.Is(err, ErrUnknownHost):
		writeError(w, http.StatusNotFound, ErrUnknownHost.Error())
	case errors.Is(err, ErrProjectNotFound), errors.Is(err, ErrTaskNotFound), errors.Is(err, ErrIssueNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrNoIssue):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInvalidQuery), errors.Is(err, ErrInvalidFork), errors.Is(err, ErrInvalidPullRequest):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrUpstreamChanged), errors.Is(err, ErrForkChanged), errors.Is(err, ErrProjectBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrRepoNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrNotConnected):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrNoToken):
		writeError(w, http.StatusBadRequest, "enter a token")
	case errors.Is(err, ErrInvalidToken):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrTokenUnreadable):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrTokenRejected):
		// The request was fine; the forge refused the token in it.
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.As(err, &limit):
		until := limit.Until.UTC()
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(time.Until(until).Seconds()))))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":   fmt.Sprintf("%s is refusing calls for its rate limit until %s", limit.Host, until.Format("15:04 MST")),
			"retryAt": until,
		})
	case errors.As(err, &apiErr), errors.Is(err, ErrUnavailable):
		log.Printf("forge: failed to %s: %v", doing, err)
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		log.Printf("forge: failed to %s: %v", doing, err)
		writeError(w, http.StatusInternalServerError, "failed to "+doing)
	}
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
