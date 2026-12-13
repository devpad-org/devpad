package forge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Devpad follows the pull requests it opened: in the background, with the
// token of the user who opened each, it reads whether it is open, closed
// or merged, what the upstream's maintainers decided of it, and what its
// checks came to. That is only ever a read: devpad writes to a forge only
// at the user's own request.
//
// Each read asks the forge only whether what devpad read last time changed
// (If-None-Match), which GitHub doesn't count against its rate limit, and a
// token the forge rejected isn't sent again until the user saves another.

// PullRequestState is whether a pull request is open, closed or merged.
type PullRequestState string

const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestClosed PullRequestState = "closed"
	PullRequestMerged PullRequestState = "merged"
)

// ReviewDecision is what a repository's maintainers decided of a pull
// request: the latest word of each who reviewed it, where any one asks for
// changes, else where any one approved it.
type ReviewDecision string

const (
	ReviewNone             ReviewDecision = ""
	ReviewApproved         ReviewDecision = "approved"
	ReviewChangesRequested ReviewDecision = "changes_requested"
)

// ChecksState is what a pull request's checks came to.
type ChecksState string

const (
	// ChecksNone is a pull request with no checks reported.
	ChecksNone    ChecksState = ""
	ChecksPending ChecksState = "pending"
	// ChecksWaiting is checks that wait for a maintainer to let them run,
	// as GitHub Actions does for a first-time contributor's pull request
	// from a fork, or GitLab for a pipeline's manual job.
	ChecksWaiting ChecksState = "waiting"
	ChecksPassed  ChecksState = "passed"
	ChecksFailed  ChecksState = "failed"
)

// Checks sums up a pull request's checks at its head: never their output.
type Checks struct {
	State ChecksState
	// Total counts the checks devpad read, Failed those that failed and
	// Pending those still to finish.
	Total   int
	Failed  int
	Pending int
}

// PullRequestStatus is a pull request as its forge has it now.
type PullRequestStatus struct {
	State PullRequestState
	Draft bool
	// HeadSHA is the commit its branch is at on the forge, which a
	// maintainer's push can move past the one devpad pushed.
	HeadSHA string
	// MergeSHA is the commit the forge merged it as, and Merger the login
	// of who merged it, once it merged.
	MergeSHA string
	Merger   string
	// EndedAt is when it merged or closed.
	EndedAt *time.Time
	Review  ReviewDecision
	Checks  Checks
	// Discussion is its reviews and comments; nil where devpad couldn't
	// read them, as where the token may not.
	Discussion *Discussion
}

// ErrPullRequestNotFound is a pull request that doesn't exist or that the
// token can't see.
var ErrPullRequestNotFound = errors.New("no such pull request, or the token can't see it")

// RepoPullRequestNotFound is a pull request the repository doesn't have, or
// that the token can't see.
const RepoPullRequestNotFound ProjectRepoStatus = "pull_request_not_found"

// Conditional keeps answers a forge gave with their tags, to ask it next
// time only whether they changed: an answer that hasn't comes back as a 304
// with no body, and devpad uses the one it kept. It keeps what devpad
// decoded of an answer, not the answer itself. Answers no read asked for
// since the last Sweep are dropped then.
type Conditional struct {
	mu      sync.Mutex
	answers map[string]*conditionalAnswer
	// memos are answers devpad trusts for a while without asking again,
	// such as whether a commenter is a member of a GitLab project. Sweep
	// leaves them.
	memos map[string]memo
}

type conditionalAnswer struct {
	etag  string
	value any
	used  bool
}

// NewConditional returns an empty Conditional.
func NewConditional() *Conditional {
	return &Conditional{answers: make(map[string]*conditionalAnswer)}
}

// Sweep drops the answers no read has asked for since the last Sweep, such
// as the checks of a commit the pull request is no longer at.
func (c *Conditional) Sweep() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for path, a := range c.answers {
		if !a.used {
			delete(c.answers, path)
		}
		a.used = false
	}
}

func (c *Conditional) lookup(path string) (*conditionalAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.answers[path]
	if ok {
		a.used = true
	}
	return a, ok
}

func (c *Conditional) keep(path, etag string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if etag == "" {
		delete(c.answers, path)
		return
	}
	c.answers[path] = &conditionalAnswer{etag: etag, value: value, used: true}
}

// getConditional is get asking only for an answer other than the one cond
// kept for path, and using the kept one when the forge says it's current.
// A nil cond asks plainly.
func getConditional[T any](ctx context.Context, c *apiClient, token, path string, cond *Conditional) (T, error) {
	var out T
	if cond == nil {
		_, err := c.get(ctx, token, path, &out)
		return out, err
	}
	etag := ""
	kept, ok := cond.lookup(path)
	if ok {
		etag = kept.etag
	}
	header, err := c.getIfChanged(ctx, token, path, etag, &out)
	if errors.Is(err, errNotModified) {
		if v, ok := kept.value.(T); ok {
			return v, nil
		}
		// What was kept is of another type, which no caller does; ask
		// again plainly rather than use it.
		cond.keep(path, "", nil)
		_, err = c.get(ctx, token, path, &out)
		return out, err
	}
	if err != nil {
		return out, err
	}
	cond.keep(path, cleanETag(header.Get("ETag")), out)
	return out, nil
}

// secondary reports whether err, from reading a pull request's reviews or
// checks, is one the read can go on without, as a forge refusing a token
// the scope to read checks: what it says of the pull request itself counts
// for more than the rest.
func secondary(err error) bool {
	var apiErr *APIError
	return errors.Is(err, errNotFound) || (errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500)
}

// validSHA reports whether s is a commit's full hash as a forge gives one,
// which devpad puts in a path.
func validSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

// cleanSHA is s where it is a commit's full hash, else empty.
func cleanSHA(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if validSHA(s) {
		return s
	}
	return ""
}

// cleanLogin is s where it is an account's login, else empty.
func cleanLogin(s string) string {
	if validLogin(s) {
		return s
	}
	return ""
}

// maxReviewPages bounds the pages of a pull request's reviews devpad reads.
const maxReviewPages = 3

type gitHubPull struct {
	Number         int64      `json:"number"`
	State          string     `json:"state"`
	Merged         bool       `json:"merged"`
	Draft          bool       `json:"draft"`
	MergedAt       *time.Time `json:"merged_at"`
	ClosedAt       *time.Time `json:"closed_at"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	MergedBy       *struct {
		Login string `json:"login"`
	} `json:"merged_by"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type gitHubReview struct {
	ID                int64              `json:"id"`
	User              *gitHubCommentUser `json:"user"`
	Body              string             `json:"body"`
	State             string             `json:"state"`
	AuthorAssociation string             `json:"author_association"`
	CommitID          string             `json:"commit_id"`
	SubmittedAt       time.Time          `json:"submitted_at"`
}

type gitHubCheckRuns struct {
	CheckRuns []struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		App        *struct {
			Slug string `json:"slug"`
		} `json:"app"`
	} `json:"check_runs"`
}

type gitHubCheckSuites struct {
	CheckSuites []struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		App        *struct {
			Slug string `json:"slug"`
		} `json:"app"`
	} `json:"check_suites"`
}

type gitHubCombinedStatus struct {
	TotalCount int `json:"total_count"`
	Statuses   []struct {
		State string `json:"state"`
	} `json:"statuses"`
}

func (g *gitHub) PullRequestStatus(ctx context.Context, token, path string, number int64, cond *Conditional) (PullRequestStatus, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok || number <= 0 {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	api := gitHubRepoAPI(owner, name)
	n := strconv.FormatInt(number, 10)
	pull, err := getConditional[gitHubPull](ctx, g.c, token, api+"/pulls/"+n, cond)
	if errors.Is(err, errNotFound) {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	if err != nil {
		return PullRequestStatus{}, err
	}
	if pull.Number != number {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	st := PullRequestStatus{State: PullRequestOpen, Draft: pull.Draft, HeadSHA: cleanSHA(pull.Head.SHA)}
	switch {
	case pull.Merged || pull.MergedAt != nil:
		st.State, st.EndedAt, st.MergeSHA = PullRequestMerged, pull.MergedAt, cleanSHA(pull.MergeCommitSHA)
		if pull.MergedBy != nil {
			st.Merger = cleanLogin(pull.MergedBy.Login)
		}
	case pull.State == "closed":
		st.State, st.EndedAt = PullRequestClosed, pull.ClosedAt
	}

	reviews, complete, err := g.reviews(ctx, token, api+"/pulls/"+n+"/reviews", cond)
	switch {
	case err == nil:
		st.Review = reviewDecision(reviews, pull.User.Login)
		discussion, err := g.discussion(ctx, token, path, api, number, pull.User.Login, reviews, complete, cond)
		switch {
		case err == nil:
			st.Discussion = discussion
		case !secondary(err):
			return PullRequestStatus{}, err
		}
	case !secondary(err):
		return PullRequestStatus{}, err
	}
	if st.HeadSHA != "" {
		checks, err := g.checks(ctx, token, api+"/commits/"+st.HeadSHA, cond)
		switch {
		case err == nil:
			st.Checks = checks
		case !secondary(err):
			return PullRequestStatus{}, err
		}
	}
	return st, nil
}

// maintainer reports whether GitHub's author_association names one of the
// repository's own people, rather than anyone who reviewed it.
func maintainer(association string) bool {
	switch association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// reviews reads a pull request's reviews, oldest first, up to
// maxReviewPages pages of them, and reports whether that was all of them.
func (g *gitHub) reviews(ctx context.Context, token, path string, cond *Conditional) ([]gitHubReview, bool, error) {
	var all []gitHubReview
	for page := 1; page <= maxReviewPages; page++ {
		reviews, err := getConditional[[]gitHubReview](ctx, g.c, token, fmt.Sprintf("%s?per_page=100&page=%d", path, page), cond)
		if err != nil {
			return nil, false, err
		}
		all = append(all, reviews...)
		if len(reviews) < 100 {
			return all, true, nil
		}
	}
	return all, false, nil
}

// reviewDecision keeps each maintainer's latest word of a pull request's
// reviews, oldest first: an approval, a request for changes, or a
// dismissal, which takes back the one before. A comment says neither.
func reviewDecision(reviews []gitHubReview, author string) ReviewDecision {
	latest := map[string]string{}
	var order []string
	for _, rv := range reviews {
		if rv.User == nil || rv.User.Login == "" || strings.EqualFold(rv.User.Login, author) || !maintainer(rv.AuthorAssociation) {
			continue
		}
		login := strings.ToLower(rv.User.Login)
		switch rv.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if _, ok := latest[login]; !ok {
				order = append(order, login)
			}
			latest[login] = rv.State
		}
	}
	decision := ReviewNone
	for _, login := range order {
		switch latest[login] {
		case "CHANGES_REQUESTED":
			return ReviewChangesRequested
		case "APPROVED":
			decision = ReviewApproved
		}
	}
	return decision
}

// checks reads what the checks of a commit came to: its check runs, the
// statuses set on it, and whether GitHub Actions waits for a maintainer to
// approve running its workflows, which GitHub shows as a check suite of
// theirs needing action. A read the token may not make, as a fine-grained
// token without the permission for commit statuses, leaves out only what it
// would have read; where the token may make none, checks fails with the
// first of those errors.
func (g *gitHub) checks(ctx context.Context, token, commit string, cond *Conditional) (Checks, error) {
	var sum checkSum
	var refused error
	reads := 0
	// tally says whether a read came back, keeping the first the token may
	// not make; any other error fails the checks.
	tally := func(err error) (bool, error) {
		switch {
		case err == nil:
			reads++
			return true, nil
		case secondary(err):
			if refused == nil {
				refused = err
			}
			return false, nil
		}
		return false, err
	}

	runs, err := getConditional[gitHubCheckRuns](ctx, g.c, token, commit+"/check-runs?per_page=100", cond)
	ok, err := tally(err)
	if err != nil {
		return Checks{}, err
	}
	if ok {
		for _, run := range runs.CheckRuns {
			actions := run.App != nil && run.App.Slug == "github-actions"
			switch {
			case run.Status != "completed":
				sum.add(ChecksPending)
			case run.Conclusion == "success", run.Conclusion == "neutral", run.Conclusion == "skipped":
				sum.add(ChecksPassed)
			case run.Conclusion == "action_required" && actions:
				sum.add(ChecksWaiting)
			default:
				sum.add(ChecksFailed)
			}
		}
	}
	statuses, err := getConditional[gitHubCombinedStatus](ctx, g.c, token, commit+"/status?per_page=100", cond)
	if ok, err = tally(err); err != nil {
		return Checks{}, err
	}
	if ok {
		for _, s := range statuses.Statuses {
			switch s.State {
			case "success":
				sum.add(ChecksPassed)
			case "pending":
				sum.add(ChecksPending)
			default:
				sum.add(ChecksFailed)
			}
		}
	}
	suites, err := getConditional[gitHubCheckSuites](ctx, g.c, token, commit+"/check-suites?per_page=100", cond)
	if ok, err = tally(err); err != nil {
		return Checks{}, err
	}
	if ok {
		for _, suite := range suites.CheckSuites {
			if suite.App != nil && suite.App.Slug == "github-actions" && suite.Conclusion == "action_required" {
				sum.waiting = true
			}
		}
	}
	if reads == 0 {
		return Checks{}, refused
	}
	return sum.checks(), nil
}

// checkSum counts checks as they are read.
type checkSum struct {
	total, failed, pending int
	waiting                bool
}

func (s *checkSum) add(state ChecksState) {
	s.total++
	switch state {
	case ChecksFailed:
		s.failed++
	case ChecksPending:
		s.pending++
	case ChecksWaiting:
		s.waiting = true
	}
}

// checks is what the checks came to: failed where any failed, else
// waiting where some wait for a maintainer, else pending where any is
// still to finish, else passed where there are any.
func (s *checkSum) checks() Checks {
	c := Checks{Total: s.total, Failed: s.failed, Pending: s.pending}
	switch {
	case s.failed > 0:
		c.State = ChecksFailed
	case s.waiting:
		c.State = ChecksWaiting
	case s.pending > 0:
		c.State = ChecksPending
	case s.total > 0:
		c.State = ChecksPassed
	}
	return c
}

type gitLabUser struct {
	Username string `json:"username"`
}

type gitLabMergeRequest struct {
	IID             int64       `json:"iid"`
	Author          *gitLabUser `json:"author"`
	State           string      `json:"state"`
	Draft           bool        `json:"draft"`
	WorkInProgress  bool        `json:"work_in_progress"`
	SHA             string      `json:"sha"`
	MergeCommitSHA  *string     `json:"merge_commit_sha"`
	SquashCommitSHA *string     `json:"squash_commit_sha"`
	MergedAt        *time.Time  `json:"merged_at"`
	ClosedAt        *time.Time  `json:"closed_at"`
	MergeUser       *gitLabUser `json:"merge_user"`
	MergedBy        *gitLabUser `json:"merged_by"`
	HeadPipeline    *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
	DetailedMergeStatus string `json:"detailed_merge_status"`
}

type gitLabReviewer struct {
	State string `json:"state"`
}

type gitLabApprovals struct {
	ApprovedBy []struct {
		User *gitLabUser `json:"user"`
	} `json:"approved_by"`
}

func (g *gitLab) PullRequestStatus(ctx context.Context, token, path string, number int64, cond *Conditional) (PullRequestStatus, error) {
	if !validPath(path) || number <= 0 {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	mrPath := "/projects/" + url.PathEscape(path) + "/merge_requests/" + strconv.FormatInt(number, 10)
	mr, err := getConditional[gitLabMergeRequest](ctx, g.c, token, mrPath, cond)
	if errors.Is(err, errNotFound) {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	if err != nil {
		return PullRequestStatus{}, err
	}
	if mr.IID != number {
		return PullRequestStatus{}, ErrPullRequestNotFound
	}
	st := PullRequestStatus{State: PullRequestOpen, Draft: mr.Draft || mr.WorkInProgress, HeadSHA: cleanSHA(mr.SHA)}
	switch mr.State {
	case "merged":
		st.State, st.EndedAt = PullRequestMerged, mr.MergedAt
		// A squashed merge request merged by fast-forward has no merge
		// commit, only the squashed one.
		if mr.MergeCommitSHA != nil {
			st.MergeSHA = cleanSHA(*mr.MergeCommitSHA)
		}
		if st.MergeSHA == "" && mr.SquashCommitSHA != nil {
			st.MergeSHA = cleanSHA(*mr.SquashCommitSHA)
		}
		switch {
		case mr.MergeUser != nil:
			st.Merger = cleanLogin(mr.MergeUser.Username)
		case mr.MergedBy != nil:
			st.Merger = cleanLogin(mr.MergedBy.Username)
		}
	case "closed":
		st.State, st.EndedAt = PullRequestClosed, mr.ClosedAt
	}
	// "locked" is a merge request GitLab is merging: still open.

	if mr.HeadPipeline != nil {
		var sum checkSum
		switch mr.HeadPipeline.Status {
		case "success":
			sum.add(ChecksPassed)
		case "failed", "canceled":
			sum.add(ChecksFailed)
		case "manual":
			sum.add(ChecksWaiting)
		case "skipped":
		default:
			sum.add(ChecksPending)
		}
		st.Checks = sum.checks()
	}

	review, err := g.reviewDecision(ctx, token, mrPath, mr.DetailedMergeStatus, cond)
	switch {
	case err == nil:
		st.Review = review
	case !secondary(err):
		return PullRequestStatus{}, err
	}
	author := ""
	if mr.Author != nil {
		author = mr.Author.Username
	}
	discussion, err := g.discussion(ctx, token, path, mrPath, st.HeadSHA, number, author, cond)
	switch {
	case err == nil:
		st.Discussion = discussion
	case !secondary(err):
		return PullRequestStatus{}, err
	}
	return st, nil
}

// reviewDecision reads whether a reviewer asked for changes on a merge
// request, which GitLab also says as its merge status when nothing else
// keeps it from merging first, else whether anyone approved it.
func (g *gitLab) reviewDecision(ctx context.Context, token, mrPath, mergeStatus string, cond *Conditional) (ReviewDecision, error) {
	if mergeStatus == "requested_changes" {
		return ReviewChangesRequested, nil
	}
	reviewers, err := getConditional[[]gitLabReviewer](ctx, g.c, token, mrPath+"/reviewers", cond)
	if err != nil {
		return ReviewNone, err
	}
	for _, r := range reviewers {
		if r.State == "requested_changes" {
			return ReviewChangesRequested, nil
		}
	}
	approvals, err := getConditional[gitLabApprovals](ctx, g.c, token, mrPath+"/approvals", cond)
	if err != nil {
		return ReviewNone, err
	}
	for _, a := range approvals.ApprovedBy {
		if a.User != nil && a.User.Username != "" {
			return ReviewApproved, nil
		}
	}
	return ReviewNone, nil
}

// pullRequestChecksURL is the forge's page of a pull request's checks,
// built from the host's own address.
func pullRequestChecksURL(h Host, path string, number int64) string {
	if h.Kind == KindGitLab {
		return pullRequestURL(h, path, number) + "/pipelines"
	}
	return pullRequestURL(h, path, number) + "/checks"
}

// FollowedPullRequest is a pull request devpad opened, as its forge has it
// now, or why devpad couldn't read it.
type FollowedPullRequest struct {
	// Reach is the repository the pull request is on, and how far devpad
	// got reading it.
	Reach
	// PullRequest is the pull request, set where Reach's status is ok.
	PullRequest *PullRequestStatus
	// ChecksURL is the forge's page of its checks.
	ChecksURL string
}

// pullKey is one user's view of a pull request.
type pullKey struct {
	userID int64
	host   string
	path   string
	number int64
}

// maxFollowedPullRequests bounds the pull requests whose answers devpad
// keeps, for all users; past it, it starts again empty.
const maxFollowedPullRequests = 1000

func (s *service) PullRequestStatus(ctx context.Context, userID int64, host, path string, number int64) (FollowedPullRequest, error) {
	t, reach, err := s.target(ctx, userID, host, path)
	out := FollowedPullRequest{Reach: reach}
	if err != nil || t == nil {
		return out, err
	}
	out.ChecksURL = pullRequestChecksURL(t.host, t.path, number)
	key := limitKey{userID, t.host.Name}
	if s.wasRejected(key, t.sealed) {
		// Devpad reads this in the background, unasked, so a token the
		// forge rejected waits for the user to save another.
		out.Status = RepoTokenRejected
		return out, nil
	}
	cond := s.pullConditional(pullKey{userID: userID, host: t.host.Name, path: strings.ToLower(t.path), number: number})
	st, err := call(s, userID, t.host.Name, func() (PullRequestStatus, error) {
		return t.forge.PullRequestStatus(ctx, t.token, t.path, number, cond)
	})
	if errors.Is(err, ErrTokenRejected) {
		s.markRejected(key, t.sealed)
	}
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading pull request %d of %s/%s", number, t.host.Name, t.path))
	}
	cond.Sweep()
	out.Status, out.PullRequest = RepoOK, &st
	return out, nil
}

// pullConditional is the answers kept for one user's view of a pull
// request.
func (s *service) pullConditional(key pullKey) *Conditional {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.pulls[key]; ok {
		return c
	}
	if len(s.pulls) >= maxFollowedPullRequests {
		s.pulls = make(map[pullKey]*Conditional)
	}
	c := NewConditional()
	s.pulls[key] = c
	return c
}

// forgetPulls drops the answers kept for the user's pull requests on host,
// as when their token changes, which may be another account's.
func (s *service) forgetPulls(userID int64, host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.pulls {
		if key.userID == userID && key.host == host {
			delete(s.pulls, key)
		}
	}
	delete(s.rejected, limitKey{userID, host})
}

// wasRejected reports whether the forge rejected the user's token for
// host, sealed as it is saved now.
func (s *service) wasRejected(key limitKey, sealed string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sealed != "" && s.rejected[key] == sealed
}

func (s *service) markRejected(key limitKey, sealed string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rejected[key] != sealed {
		log.Printf("forge: %s rejected user %d's token; following their pull requests there waits for another", key.host, key.userID)
	}
	s.rejected[key] = sealed
}
