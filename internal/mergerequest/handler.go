package mergerequest

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// Handler holds HTTP handlers for merge request endpoints.
type Handler struct {
	service Service
}

// NewHandler creates a new merge request Handler.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// HandleList returns a project's merge requests.
func (h *Handler) HandleList(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	projectID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	mrs, err := h.service.List(r.Context(), user.ID, projectID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	items := make([]map[string]any, 0, len(mrs))
	for _, mr := range mrs {
		items = append(items, mergeRequestResponse(mr))
	}
	writeJSON(w, http.StatusOK, map[string]any{"mergeRequests": items})
}

// HandleCreate opens a merge request for a published branch.
func (h *Handler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	projectID, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Title        string `json:"title"`
		Description  string `json:"description"`
		SourceBranch string `json:"sourceBranch"`
		TargetBranch string `json:"targetBranch"`
	}
	if !decode(w, r, &req) {
		return
	}
	mr, err := h.service.Create(r.Context(), user.ID, projectID, CreateInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"mergeRequest": mergeRequestResponse(mr)})
}

// HandleGet returns a merge request with its reviews and comments.
func (h *Handler) HandleGet(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	d, err := h.service.Get(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	reviews := make([]map[string]any, 0, len(d.Reviews))
	for _, rv := range d.Reviews {
		reviews = append(reviews, reviewResponse(rv))
	}
	comments := make([]map[string]any, 0, len(d.Comments))
	for _, c := range d.Comments {
		comments = append(comments, commentResponse(c))
	}
	body := mergeRequestResponse(d.MergeRequest)
	pushes := make([]map[string]any, 0, len(d.Pushes))
	for _, p := range d.Pushes {
		pushes = append(pushes, pushResponse(p))
	}
	body["reviews"], body["comments"], body["pushes"] = reviews, comments, pushes
	// Its pull request's reviews and comments, as devpad last read them
	// from the forge.
	forgeComments := make([]map[string]any, 0, len(d.PullRequestComments))
	for _, c := range d.PullRequestComments {
		forgeComments = append(forgeComments, pullRequestCommentResponse(c))
	}
	body["pullRequestComments"] = forgeComments
	body["ahead"], body["behind"] = d.Ahead, d.Behind
	// How the branch stands against its pull request's, null unless both
	// are open.
	body["pullRequestBranch"] = nil
	if b := d.PullRequestBranch; b != nil {
		// The commits replacing the pull request's branch would drop, as
		// the commits route lists them.
		var dropped any
		if b.Dropped != nil {
			dropped = b.Dropped
		}
		body["pullRequestBranch"] = map[string]any{
			"ahead":      b.Ahead,
			"behind":     b.Behind,
			"uncounted":  b.Uncounted,
			"forgeMoved": b.ForgeMoved,
			"dropped":    dropped,
		}
	}
	body["task"] = nil
	if d.Task != nil {
		body["task"] = taskSummaryResponse(d.Task)
	}
	if d.MergeRequest.PullRequest != nil {
		// The page reads its merge request every few seconds while it
		// shows, so devpad reads the pull request more often meanwhile.
		h.service.WatchPullRequest(r.Context(), user.ID, projectID, mrID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mergeRequest": body})
}

// HandlePullRequestSeen records that the user has seen what happened to a
// merge request's pull request, which then no longer needs them.
func (h *Handler) HandlePullRequestSeen(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	if err := h.service.PullRequestSeen(r.Context(), user.ID, projectID, mrID); err != nil {
		handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandlePullRequestAttention lists the user's merge requests, in every
// project, whose pull request needs them.
func (h *Handler) HandlePullRequestAttention(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	mrs, err := h.service.PullRequestsNeedingYou(r.Context(), user.ID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	items := make([]map[string]any, 0, len(mrs))
	for _, mr := range mrs {
		items = append(items, map[string]any{
			"projectId":      mr.ProjectID,
			"mergeRequestId": mr.ID,
			"taskId":         mr.TaskID,
			"title":          mr.Title,
			"status":         mr.Status,
			"pullRequest":    pullRequestResponse(mr.PullRequest),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// HandlePullRequestDraft says where a pull request from a merge request
// goes, whether one can open, and the title and description it starts from.
func (h *Handler) HandlePullRequestDraft(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	d, err := h.service.PullRequestDraft(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	t := d.Target
	var issue any
	if d.Issue != 0 {
		issue = d.Issue
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": map[string]any{
		"title": d.Title,
		"body":  d.Body,
		// The upstream's issue the description says the pull request fixes.
		"issue": issue,
		"target": map[string]any{
			"ready":       t.Ready,
			"problem":     t.Problem,
			"host":        t.Host,
			"label":       t.Label,
			"repo":        t.Repo,
			"repoUrl":     t.RepoURL,
			"headRepo":    t.HeadRepo,
			"headRepoUrl": t.HeadRepoURL,
			"viaFork":     t.ViaFork,
			"login":       t.Login,
			// The most characters of a title and of a description devpad
			// sends the forge, 0 where it reaches none.
			"titleMax": t.TitleMax,
			"bodyMax":  t.BodyMax,
		},
	}})
}

// HandleOpenPullRequest pushes a merge request's branch and opens a pull
// request from it on the project's upstream: 201 for one the forge opened,
// 200 with existing set for the user's own that was open from the branch
// already, which the merge request keeps as it is.
func (h *Handler) HandleOpenPullRequest(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		Title   string `json:"title"`
		Body    string `json:"body"`
		Draft   bool   `json:"draft"`
		HeadSHA string `json:"headSha"`
	}
	if !decode(w, r, &req) {
		return
	}
	pr, err := h.service.OpenPullRequest(r.Context(), user.ID, projectID, mrID, OpenPullRequestInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	status := http.StatusCreated
	if pr.Existing {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"pullRequest": pullRequestResponse(pr), "existing": pr.Existing})
}

// HandlePullRequestText reads the title and description of a merge
// request's open pull request as its forge has them, for the user to edit.
func (h *Handler) HandlePullRequestText(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	t, err := h.service.PullRequestText(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": map[string]any{
		// Why devpad couldn't read them, as a sentence; the rest is empty
		// then.
		"problem": t.Problem,
		"title":   t.Title,
		"body":    t.Body,
		// The description was cut to the most devpad sends.
		"bodyCut":  t.BodyCut,
		"draft":    t.Draft,
		"titleMax": t.TitleMax,
		"bodyMax":  t.BodyMax,
		// The merge request's title and description, as opening the pull
		// request now would start from.
		"mergeRequestTitle": t.MergeRequestTitle,
		"mergeRequestBody":  t.MergeRequestBody,
	}})
}

// HandleUpdatePullRequest brings a merge request's open pull request up to
// date: it pushes the merge request's new commits to the pull request's
// branch, brings in commits pushed there that only add to the merge
// request's, or, where the request names the commit it replaces, replaces
// the branch with the merge request's rewritten one, and replaces the pull
// request's title and description where the request names them.
func (h *Handler) HandleUpdatePullRequest(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		HeadSHA string  `json:"headSha"`
		Title   *string `json:"title"`
		Body    *string `json:"body"`
		Replace string  `json:"replace"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, err := h.service.UpdatePullRequest(r.Context(), user.ID, projectID, mrID, UpdatePullRequestInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pullRequest": pullRequestResponse(u.PullRequest),
		"pushed":      u.Pushed,
		"broughtIn":   u.BroughtIn,
		"replaced":    u.Replaced,
		"textUpdated": u.TextUpdated,
	})
}

// HandleDiff lists the files a merge request changes, and those of them
// devpad marks for a closer look (lookClosely). File contents come from the
// project file endpoint at the returned mergeBase and headSha.
func (h *Handler) HandleDiff(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	diff, err := h.service.Diff(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// HandleCommits lists the commits a merge request proposes.
func (h *Handler) HandleCommits(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	commits, err := h.service.Commits(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, commits)
}

// HandleReview records the user's review.
func (h *Handler) HandleReview(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		Verdict  Verdict `json:"verdict"`
		Body     string  `json:"body"`
		Comments []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Body string `json:"body"`
		} `json:"comments"`
		SendToAgent bool `json:"sendToAgent"`
	}
	if !decode(w, r, &req) {
		return
	}
	in := ReviewInput{Verdict: req.Verdict, Body: req.Body, SendToAgent: req.SendToAgent}
	for _, c := range req.Comments {
		in.Comments = append(in.Comments, CommentInput(c))
	}
	rv, err := h.service.Review(r.Context(), user.ID, projectID, mrID, in)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"review": reviewResponse(rv)})
}

// HandleComment leaves the user's comment at once, outside a review: a
// reply in a thread, or a new thread on a line or on the whole change.
func (h *Handler) HandleComment(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		ReplyTo int64  `json:"replyTo"`
		Path    string `json:"path"`
		Line    int    `json:"line"`
		Body    string `json:"body"`
	}
	if !decode(w, r, &req) {
		return
	}
	c, err := h.service.Comment(r.Context(), user.ID, projectID, mrID, UserCommentInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"comment": commentResponse(c)})
}

// HandleResolveThread resolves the thread a comment is in, or opens it
// again, and returns the thread's first comment.
func (h *Handler) HandleResolveThread(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	commentID, ok := pathID(w, r, "commentId")
	if !ok {
		return
	}
	var req struct {
		Resolved bool `json:"resolved"`
	}
	if !decode(w, r, &req) {
		return
	}
	c, err := h.service.ResolveThread(r.Context(), user.ID, projectID, mrID, commentID, req.Resolved)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comment": commentResponse(c)})
}

// HandleAgentReview starts a review agent.
func (h *Handler) HandleAgentReview(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		AgentID string `json:"agentId"`
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		AutoFix bool   `json:"autoFix"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	rv, err := h.service.StartAgentReview(r.Context(), user.ID, projectID, mrID, AgentReviewInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"review": reviewResponse(rv)})
}

// HandleContinueReview starts an agent review that stopped before
// submitting again, raising its budget or its task's first when asked to.
func (h *Handler) HandleContinueReview(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	reviewID, ok := pathID(w, r, "reviewId")
	if !ok {
		return
	}
	var req struct {
		BudgetUSD     *float64 `json:"budgetUsd"`
		TaskBudgetUSD *float64 `json:"taskBudgetUsd"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	rv, err := h.service.ContinueReview(r.Context(), user.ID, projectID, mrID, reviewID, ContinueInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"review": reviewResponse(rv)})
}

// HandleMerge merges a merge request into its target branch.
func (h *Handler) HandleMerge(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		Strategy string `json:"strategy"`
		Message  string `json:"message"`
		Push     bool   `json:"push"`
		// OverridePipeline is the pipeline gate as the user saw it when
		// they confirmed merging over it; absent leaves the gate to decide.
		OverridePipeline *struct {
			State      GateState `json:"state"`
			PipelineID int64     `json:"pipelineId"`
			HeadSHA    string    `json:"headSha"`
			TargetSHA  string    `json:"targetSha"`
		} `json:"overridePipeline"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	in := MergeInput{Strategy: req.Strategy, Message: req.Message, Push: req.Push}
	if o := req.OverridePipeline; o != nil {
		in.OverridePipeline = &GateConfirmation{State: o.State, PipelineID: o.PipelineID, HeadSHA: o.HeadSHA, TargetSHA: o.TargetSHA}
	}
	result, err := h.service.Merge(r.Context(), user.ID, projectID, mrID, in)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mergeRequest": mergeRequestResponse(result.MergeRequest),
		"pushed":       result.Pushed,
		"pushError":    result.PushError,
	})
}

// HandleClose closes a merge request without merging it.
func (h *Handler) HandleClose(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	mr, err := h.service.Close(r.Context(), user.ID, projectID, mrID)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mergeRequest": mergeRequestResponse(mr)})
}

// HandleResolveConflicts sends merge conflicts to the task's agent.
func (h *Handler) HandleResolveConflicts(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		Files []string `json:"files"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	if err := h.service.ResolveConflicts(r.Context(), user.ID, projectID, mrID, req.Files); err != nil {
		handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleSendBack starts the task's agent again on the merge request's
// feedback.
func (h *Handler) HandleSendBack(w http.ResponseWriter, r *http.Request) {
	user, projectID, mrID, ok := params(w, r)
	if !ok {
		return
	}
	var req struct {
		Message string `json:"message"`
		// PullRequestComments are the comments of the merge request's pull
		// request the user picked for the agent.
		PullRequestComments []int64 `json:"pullRequestComments"`
		// Rebase asks the agent to rebase onto the latest of the target,
		// after a sync from the upstream unless WithoutSync.
		Rebase      bool `json:"rebase"`
		WithoutSync bool `json:"withoutSync"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	t, err := h.service.SendBack(r.Context(), user.ID, projectID, mrID, SendBackInput(req))
	if err != nil {
		handleServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": taskSummaryResponse(t)})
}

func params(w http.ResponseWriter, r *http.Request) (*auth.User, int64, int64, bool) {
	projectID, ok := pathID(w, r, "id")
	if !ok {
		return nil, 0, 0, false
	}
	mrID, ok := pathID(w, r, "mrId")
	if !ok {
		return nil, 0, 0, false
	}
	return auth.UserFromContext(r.Context()), projectID, mrID, true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid "+name)
		return 0, false
	}
	return id, true
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func handleServiceError(w http.ResponseWriter, err error) {
	var agentErr *agent.AgentError
	var gateErr *GateError
	var syncErr *project.UpstreamSyncError
	switch {
	case errors.As(err, &syncErr):
		// Sending back for a rebase waited for a sync that failed or is
		// still running, for the user to try again or send it without one
		// (withoutSync), as starting a task does.
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "upstreamSync": map[string]any{
			"running": syncErr.Running,
			"reason":  syncErr.Reason,
		}})
	case errors.As(err, &gateErr):
		// How the gate stands, for the merge card to ask the user again.
		g := gateErr.Gate
		var pipelineID any
		if g.PipelineID != 0 {
			pipelineID = g.PipelineID
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "pipelineGate": map[string]any{
			"state":       g.State,
			"reason":      g.Reason,
			"overridable": g.Overridable,
			"changed":     gateErr.Changed,
			"pipelineId":  pipelineID,
			"headSha":     g.HeadSHA,
			"targetSha":   g.TargetSHA,
		}})
	case errors.Is(err, ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, task.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, project.ErrForbidden):
		writeError(w, http.StatusForbidden, "access denied")
	case errors.Is(err, ErrInvalidInput), errors.Is(err, project.ErrInvalidInput), errors.Is(err, task.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrPullRequestRefused), errors.Is(err, project.ErrNoLocalMerges):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrPullRequestUnrecorded):
		// Devpad's failure, which the service logged, but the pull request
		// is open: the message names it and says what to do.
		writeError(w, http.StatusInternalServerError, err.Error())
	case errors.Is(err, ErrInvalidState), errors.Is(err, task.ErrInvalidState),
		errors.Is(err, project.ErrNotReady), errors.Is(err, project.ErrSandboxLimit),
		errors.Is(err, project.ErrBranchInUse), errors.Is(err, project.ErrBranchPublishing), errors.Is(err, project.ErrDeleting):
		writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &agentErr):
		project.WriteAgentError(w, agentErr)
	default:
		log.Printf("merge request handler: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func mergeRequestResponse(mr *MergeRequest) map[string]any {
	return map[string]any{
		"id":             mr.ID,
		"projectId":      mr.ProjectID,
		"taskId":         mr.TaskID,
		"openedBy":       mr.OpenedBy,
		"title":          mr.Title,
		"description":    mr.Description,
		"sourceBranch":   mr.SourceBranch,
		"targetBranch":   mr.TargetBranch,
		"status":         mr.Status,
		"headSha":        mr.HeadSHA,
		"baseSha":        mr.BaseSHA,
		"mergeSha":       mr.MergeSHA,
		"mergedAt":       mr.MergedAt,
		"mergedBy":       mr.MergedBy,
		"createdAt":      mr.CreatedAt,
		"updatedAt":      mr.UpdatedAt,
		"agentReviewing": mr.AgentReviewing,
		// The pipeline gate's state the user merged over, and the pipeline
		// that stood then; null when the merge overrode nothing.
		"pipelineOverride": pipelineOverrideResponse(mr.PipelineOverride),
		// The project's automatic review waits for the pipeline to pass.
		"reviewAwaitsPipeline": mr.ReviewAwaitsPipeline,
		// The files of its change devpad marks for a closer look, null
		// while it hasn't worked them out for the head.
		"lookClosely": mr.LookClosely,
		// The pull request it became on the project's upstream, null for
		// none.
		"pullRequest": pullRequestResponse(mr.PullRequest),
	}
}

func pullRequestResponse(pr *PullRequest) map[string]any {
	if pr == nil {
		return nil
	}
	return map[string]any{
		"host":       pr.Host,
		"repo":       pr.Repo,
		"number":     pr.Number,
		"url":        pr.URL,
		"headRepo":   pr.HeadRepo,
		"headBranch": pr.HeadBranch,
		"headSha":    pr.HeadSHA,
		"baseBranch": pr.BaseBranch,
		"draft":      pr.Draft,
		"openedAt":   pr.OpenedAt,
		// What follows is as devpad last read it from the forge.
		"state":        pr.State,
		"forgeHeadSha": pr.ForgeHeadSHA,
		"mergeSha":     pr.MergeSHA,
		"merger":       pr.Merger,
		"endedAt":      pr.EndedAt,
		"review":       pr.Review,
		"checks": map[string]any{
			"state":   pr.Checks.State,
			"total":   pr.Checks.Total,
			"failed":  pr.Checks.Failed,
			"pending": pr.Checks.Pending,
			"url":     pr.Checks.URL,
		},
		"checkedAt": pr.CheckedAt,
		// Why devpad couldn't read it last time it tried, as a sentence.
		"followProblem": pr.FollowProblem,
		// The merge request's commits it merged without.
		"unmergedCommits": pr.UnmergedCommits,
		// What happened to it that needs the user, until they open the
		// merge request.
		"needsYou": pr.NeedsYou,
	}
}

func pipelineOverrideResponse(o *PipelineOverride) any {
	if o == nil {
		return nil
	}
	var pipelineID any
	if o.PipelineID != 0 {
		pipelineID = o.PipelineID
	}
	return map[string]any{"state": o.State, "pipelineId": pipelineID}
}

func reviewResponse(rv *Review) map[string]any {
	return map[string]any{
		"id":          rv.ID,
		"author":      rv.Author,
		"status":      rv.Status,
		"verdict":     rv.Verdict,
		"body":        rv.Body,
		"headSha":     rv.HeadSHA,
		"workspaceId": rv.WorkspaceID,
		"runId":       rv.RunID,
		"agentId":     rv.AgentID,
		"model":       rv.Model,
		"effort":      rv.Effort,
		"autoFix":     rv.AutoFix,
		"round":       rv.Round,
		"budgetUsd":   rv.BudgetUSD,
		"costUsd":     rv.CostUSD,
		"error":       rv.Error,
		// Why the review's approval did not merge the change automatically.
		"autoMergeError": rv.AutoMergeError,
		"finishing":      rv.Finishing(),
		"createdAt":      rv.CreatedAt,
		"updatedAt":      rv.UpdatedAt,
	}
}

func commentResponse(c *Comment) map[string]any {
	return map[string]any{
		"id":         c.ID,
		"reviewId":   c.ReviewID,
		"replyTo":    c.ReplyTo,
		"author":     c.Author,
		"path":       c.Path,
		"line":       c.Line,
		"body":       c.Body,
		"headSha":    c.HeadSHA,
		"blocking":   c.Blocking,
		"createdAt":  c.CreatedAt,
		"resolvedBy": c.ResolvedBy,
		"resolvedAt": c.ResolvedAt,
	}
}

// pullRequestCommentResponse is a review or comment of a merge request's
// pull request, as devpad last read it from the forge. Everything in it but
// its ids, kind, flags and times was written by someone on the forge, so
// the browser shows it only as text.
func pullRequestCommentResponse(c *PullRequestComment) map[string]any {
	return map[string]any{
		"id":          c.ID,
		"kind":        c.Kind,
		"reviewState": c.ReviewState,
		// The review a line comment was left in, and the first comment of
		// the thread a reply answers, by devpad's ids; 0 for none.
		"reviewId":   c.ReviewID,
		"replyTo":    c.ReplyTo,
		"author":     c.Author,
		"maintainer": c.Maintainer,
		"own":        c.Own,
		"bot":        c.Bot,
		"body":       c.Body,
		"bodyCut":    c.BodyCut,
		"path":       c.Path,
		"line":       c.Line,
		"oldSide":    c.OldSide,
		"outdated":   c.Outdated,
		"resolved":   c.Resolved,
		"commitSha":  c.CommitSHA,
		"url":        c.URL,
		"createdAt":  c.CreatedAt,
		"updatedAt":  c.UpdatedAt,
		"readAt":     c.ReadAt,
		// When the user last sent it to the task's agent, null before.
		"sentAt": c.SentAt,
	}
}

func pushResponse(p *Push) map[string]any {
	return map[string]any{
		"id":        p.ID,
		"source":    p.Source,
		"beforeSha": p.BeforeSHA,
		"headSha":   p.HeadSHA,
		"createdAt": p.CreatedAt,
	}
}

// taskSummaryResponse is what a merge request shows of its task.
func taskSummaryResponse(t *task.Task) map[string]any {
	return map[string]any{
		"id":          t.ID,
		"status":      t.Status,
		"workspaceId": t.WorkspaceID,
		"error":       t.Error,
		"budgetUsd":   t.BudgetUSD,
		"costUsd":     t.CostUSD,
		// How many times in a row devpad sent the task back for its
		// pipeline, and why the latest failure waits for the user, if it does.
		"pipelineRounds": task.RoundsResponse(t.PipelineRounds),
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
