package forge

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// issuePageSize is how many issues one page lists.
	issuePageSize = 30
	// maxIssuePage is the last of a forge's pages devpad asks for.
	maxIssuePage = 100
	// maxIssueTitleRunes bounds an issue's title; GitHub's are 256 at most.
	maxIssueTitleRunes = 300
	// maxIssueBodyRunes is how much of an issue's description devpad keeps,
	// and so quotes in a new task's description.
	maxIssueBodyRunes = 8000
	// maxIssueLabels and maxLabelRunes bound the labels shown for an issue.
	maxIssueLabels = 20
	maxLabelRunes  = 60
	// maxSearchRunes and maxLabelFilterRunes bound what the user can search
	// issues for.
	maxSearchRunes      = 200
	maxLabelFilterRunes = 100
	// issueFresh is how long devpad answers with an issue it read before
	// asking the forge again, which it then does with the issue's tag.
	issueFresh = time.Minute
	// maxCachedIssues bounds the issues kept, for all users.
	maxCachedIssues = 1000
)

// cleaned makes an issue safe to keep and show: its title one line, its
// body cleaned and cut (or dropped, without withBody), its author a login
// or nothing, and its labels a few short lines. It reports false where the
// number is none.
func (i Issue) cleaned(withBody bool) (Issue, bool) {
	if i.Number <= 0 {
		return Issue{}, false
	}
	i.Title = cleanText(i.Title, maxIssueTitleRunes)
	if withBody {
		i.Body, i.BodyCut = cleanBody(i.Body, maxIssueBodyRunes)
	} else {
		i.Body, i.BodyCut = "", false
	}
	if !validLogin(i.Author) {
		i.Author = ""
	}
	labels := make([]string, 0, min(len(i.Labels), maxIssueLabels))
	for _, l := range i.Labels {
		if l = cleanText(l, maxLabelRunes); l != "" && len(labels) < maxIssueLabels {
			labels = append(labels, l)
		}
	}
	i.Labels = labels
	i.Comments = max(i.Comments, 0)
	return i, true
}

// IssueRef names an issue: its number in a repository on a forge host.
type IssueRef struct {
	Host   string
	Repo   string
	Number int64
}

// Tasks reads the issues tasks were made from, for the forge service.
type Tasks interface {
	// IssueOf returns the issue a task the user owns was made from, nil
	// when it wasn't made from one. It fails with ErrTaskNotFound for a
	// task that doesn't exist or isn't the user's.
	IssueOf(ctx context.Context, userID, projectID, taskID int64) (*IssueRef, error)
}

// IssueInfo is an issue as the browser shows it. Its title, author and
// labels were written on the forge by anyone at all, and are shown as text.
type IssueInfo struct {
	Number int64      `json:"number"`
	Title  string     `json:"title"`
	URL    string     `json:"url"`
	State  IssueState `json:"state"`
	Author string     `json:"author,omitempty"`
	// AuthorURL is the author's page on the forge.
	AuthorURL    string    `json:"authorUrl,omitempty"`
	Labels       []string  `json:"labels"`
	Comments     int       `json:"comments"`
	Confidential bool      `json:"confidential,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	// Draft is a new task's description quoting the issue, given when the
	// issue is read to make a task from.
	Draft string `json:"draft,omitempty"`
}

// ProjectIssues is a page of the open issues of a project's upstream.
type ProjectIssues struct {
	Reach
	Issues []IssueInfo `json:"issues"`
	// Next is the page to ask for the page after this one, 0 when none
	// follows. A page can be short, even empty, and still have a Next.
	Next int `json:"next,omitempty"`
}

// ProjectIssue is one issue of a repository.
type ProjectIssue struct {
	Reach
	// Number is the issue asked for.
	Number int64      `json:"number"`
	Issue  *IssueInfo `json:"issue,omitempty"`
}

// Problem says, as a sentence for the user, why devpad got no further than
// reach says: empty when it got all the way.
func (r Reach) Problem() string {
	name := r.Label
	if name == "" {
		name = r.Host
	}
	switch r.Status {
	case RepoNoUpstream:
		return "the project has no upstream"
	case RepoUnrecognized:
		return "the upstream URL doesn't name a repository on a forge"
	case RepoUnsupportedHost:
		return fmt.Sprintf("devpad doesn't work with %s, the upstream's host", r.Host)
	case RepoNotConnected:
		return fmt.Sprintf("connect your %s account under Settings > Forges first", name)
	case RepoTokenUnreadable:
		return fmt.Sprintf("your %s token can no longer be read; enter it again under Settings > Forges", name)
	case RepoTokenRejected:
		return fmt.Sprintf("%s rejected your token; replace it under Settings > Forges", name)
	case RepoNotFound:
		return fmt.Sprintf("%s has no repository %s that your account can see", name, r.Path)
	case RepoIssuesDisabled:
		return fmt.Sprintf("%s has issues turned off", r.Path)
	case RepoIssueNotFound:
		return fmt.Sprintf("%s has no such issue that your account can see", r.Path)
	case RepoPullRequestNotFound:
		return fmt.Sprintf("%s has no such pull request that your account can see", r.Path)
	case RepoRateLimited:
		if r.RetryAt != nil {
			return fmt.Sprintf("%s is refusing devpad's calls for its rate limit until %s", name, r.RetryAt.UTC().Format("15:04 MST"))
		}
		return fmt.Sprintf("%s is refusing devpad's calls for its rate limit", name)
	case RepoUnavailable:
		return fmt.Sprintf("couldn't reach %s: %s", name, r.Message)
	case RepoNoPushAccess:
		return fmt.Sprintf("your %s account %s can't push to %s, so a pull request needs a fork: set it, or create one, on the project's Project page", name, r.Login, r.Path)
	case RepoForkInvalid:
		return r.Message + "; change it on the project's Project page"
	case RepoPullRequestExists:
		return r.Message
	case RepoRefused:
		return fmt.Sprintf("%s refused: %s", name, r.Message)
	}
	return ""
}

func (s *service) ProjectIssues(ctx context.Context, userID, projectID int64, q IssueQuery) (ProjectIssues, error) {
	q, err := cleanQuery(q)
	if err != nil {
		return ProjectIssues{}, err
	}
	_, t, reach, err := s.projectTarget(ctx, userID, projectID)
	out := ProjectIssues{Reach: reach, Issues: []IssueInfo{}}
	if err != nil || t == nil {
		return out, err
	}
	page, err := call(s, userID, t.host.Name, func() (IssuePage, error) { return t.forge.Issues(ctx, t.token, t.path, q) })
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("listing the issues of %s/%s for project %d", t.host.Name, t.path, projectID))
	}
	out.Status = RepoOK
	out.Next = page.Next
	for _, issue := range page.Issues {
		out.Issues = append(out.Issues, issueInfo(t, issue))
	}
	return out, nil
}

func (s *service) ProjectIssue(ctx context.Context, userID, projectID, number int64) (ProjectIssue, error) {
	if number <= 0 {
		return ProjectIssue{}, ErrIssueNotFound
	}
	_, t, reach, err := s.projectTarget(ctx, userID, projectID)
	out := ProjectIssue{Reach: reach, Number: number}
	if err != nil || t == nil {
		return out, err
	}
	issue, err := s.issue(ctx, userID, t, number)
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading issue %d of %s/%s for project %d", number, t.host.Name, t.path, projectID))
	}
	out.Status = RepoOK
	info := issueInfo(t, issue)
	info.Draft = issueDraft(t.host, issue, info.URL)
	out.Issue = &info
	return out, nil
}

func (s *service) TaskIssue(ctx context.Context, userID, projectID, taskID int64) (ProjectIssue, error) {
	ref, err := s.tasks.IssueOf(ctx, userID, projectID, taskID)
	if err != nil {
		return ProjectIssue{}, err
	}
	if ref == nil {
		return ProjectIssue{}, ErrNoIssue
	}
	// The repository the task was made in, which stays the task's issue's
	// home if the project's upstream changes since.
	t, reach, err := s.target(ctx, userID, ref.Host, ref.Repo)
	out := ProjectIssue{Reach: reach, Number: ref.Number}
	if err != nil || t == nil {
		return out, err
	}
	issue, err := s.issue(ctx, userID, t, ref.Number)
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading issue %d of %s/%s for task %d", ref.Number, t.host.Name, t.path, taskID))
	}
	out.Status = RepoOK
	info := issueInfo(t, issue)
	out.Issue = &info
	return out, nil
}

// issueKey is one user's view of an issue: tokens see different issues.
type issueKey struct {
	userID int64
	host   string
	path   string
	number int64
}

type cachedIssue struct {
	issue  Issue
	etag   string
	readAt time.Time
}

// issueRead is what the forge answers for one issue.
type issueRead struct {
	issue Issue
	etag  string
}

// issue reads an issue with the user's token: as devpad read it within
// issueFresh, else from the forge, asking with the tag of the answer kept
// whether it changed since.
func (s *service) issue(ctx context.Context, userID int64, t *target, number int64) (Issue, error) {
	key := issueKey{userID: userID, host: t.host.Name, path: strings.ToLower(t.path), number: number}
	s.mu.Lock()
	cached, ok := s.issues[key]
	s.mu.Unlock()
	if ok && s.now().Sub(cached.readAt) < issueFresh {
		return cached.issue, nil
	}
	etag := ""
	if ok {
		etag = cached.etag
	}
	read, err := call(s, userID, t.host.Name, func() (issueRead, error) {
		issue, tag, err := t.forge.Issue(ctx, t.token, t.path, number, etag)
		return issueRead{issue: issue, etag: tag}, err
	})
	switch {
	case ok && etag != "" && errors.Is(err, errNotModified):
		read = issueRead{issue: cached.issue, etag: cached.etag}
	case err != nil:
		s.mu.Lock()
		delete(s.issues, key)
		s.mu.Unlock()
		return Issue{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, kept := s.issues[key]; !kept && len(s.issues) >= maxCachedIssues {
		s.dropOldestIssue()
	}
	s.issues[key] = cachedIssue{issue: read.issue, etag: read.etag, readAt: s.now()}
	return read.issue, nil
}

// dropOldestIssue forgets the issue read longest ago. s.mu is held.
func (s *service) dropOldestIssue() {
	var (
		oldest issueKey
		at     time.Time
		found  bool
	)
	for k, c := range s.issues {
		if !found || c.readAt.Before(at) {
			oldest, at, found = k, c.readAt, true
		}
	}
	if found {
		delete(s.issues, oldest)
	}
}

// forgetIssues drops the issues a user read on a host, when their token
// for it changes or goes.
func (s *service) forgetIssues(userID int64, host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.issues {
		if k.userID == userID && k.host == host {
			delete(s.issues, k)
		}
	}
}

// issueInfo is an issue of the target's repository as the browser shows it,
// its links built from the host's own address.
func issueInfo(t *target, issue Issue) IssueInfo {
	info := IssueInfo{
		Number:       issue.Number,
		Title:        issue.Title,
		URL:          issueURL(t.host, t.path, issue.Number),
		State:        issue.State,
		Author:       issue.Author,
		Labels:       issue.Labels,
		Comments:     issue.Comments,
		Confidential: issue.Confidential,
		CreatedAt:    issue.CreatedAt,
		UpdatedAt:    issue.UpdatedAt,
	}
	if info.Labels == nil {
		info.Labels = []string{}
	}
	if issue.Author != "" {
		info.AuthorURL = webURL(t.host, issue.Author)
	}
	return info
}

// issueURL is an issue's page on its forge.
func issueURL(h Host, path string, number int64) string {
	n := strconv.FormatInt(number, 10)
	if h.Kind == KindGitLab {
		return webURL(h, path) + "/-/issues/" + n
	}
	return webURL(h, path) + "/issues/" + n
}

// issueDraft is a new task's description quoting an issue: a line naming
// the issue, linked, and its author, then its description quoted line by
// line, so nothing in it can end the quote, and a note where devpad cut it.
func issueDraft(h Host, issue Issue, url string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Issue #%d](%s)", issue.Number, url)
	if issue.Author != "" {
		fmt.Fprintf(&b, " by @%s", issue.Author)
	}
	body := strings.TrimSpace(issue.Body)
	if body == "" {
		b.WriteString(" has no description.")
		return b.String()
	}
	b.WriteString(":\n\n")
	for i, line := range strings.Split(body, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if line = strings.TrimRight(line, " \t"); line == "" {
			b.WriteString(">")
		} else {
			b.WriteString("> " + line)
		}
	}
	if issue.BodyCut {
		fmt.Fprintf(&b, "\n\n_The issue goes on past what devpad quotes; the rest is on %s._", h.Label)
	}
	return b.String()
}

// nextPage is the page after page n of a forge's list, where more says
// another follows: 0 for none, and for one past the last devpad asks for.
func nextPage(n int, more bool) int {
	if !more || n >= maxIssuePage {
		return 0
	}
	return n + 1
}

// cleanQuery checks what the user searches issues for: one line each, of
// text a forge can be sent, on a page devpad asks for.
func cleanQuery(q IssueQuery) (IssueQuery, error) {
	var err error
	if q.Search, err = cleanQueryText(q.Search, maxSearchRunes); err != nil {
		return IssueQuery{}, fmt.Errorf("%w: the search %w", ErrInvalidQuery, err)
	}
	if q.Label, err = cleanQueryText(q.Label, maxLabelFilterRunes); err != nil {
		return IssueQuery{}, fmt.Errorf("%w: the label %w", ErrInvalidQuery, err)
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Page < 1 || q.Page > maxIssuePage {
		return IssueQuery{}, fmt.Errorf("%w: pages go from 1 to %d", ErrInvalidQuery, maxIssuePage)
	}
	return q, nil
}

func cleanQueryText(s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("is longer than %d characters", max)
	}
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", errors.New("has a character devpad can't send")
		}
	}
	return s, nil
}
