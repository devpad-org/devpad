package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// gitHub is GitHub's REST API.
type gitHub struct {
	c *apiClient
}

func newGitHub(h Host) *gitHub {
	return &gitHub{c: newAPIClient(h)}
}

func (g *gitHub) Host() Host { return g.c.host }

func (g *gitHub) Identity(ctx context.Context, token string) (Identity, error) {
	var user struct {
		Login string `json:"login"`
	}
	header, err := g.c.get(ctx, token, "/user", &user)
	if errors.Is(err, errNotFound) {
		return Identity{}, &APIError{Host: g.c.host.Name, Status: http.StatusNotFound}
	}
	if err != nil {
		return Identity{}, err
	}
	if !validName(user.Login) {
		return Identity{}, fmt.Errorf("%s named the token's account %q, which devpad can't read", g.c.host.Name, cleanText(user.Login, 40))
	}
	id := Identity{Login: user.Login}
	// A classic token's scopes come in this header, empty for none. A
	// fine-grained token's answer has no such header.
	if values, ok := header[http.CanonicalHeaderKey("X-OAuth-Scopes")]; ok {
		id.Scopes = splitScopes(strings.Join(values, ","))
	}
	id.ExpiresAt = gitHubExpiry(header.Get("GitHub-Authentication-Token-Expiration"))
	return id, nil
}

// gitHubRepo splits a repository path into its owner and name. GitHub has
// no subgroups, so a path of any other shape names no repository there.
func gitHubRepo(path string) (owner, name string, ok bool) {
	owner, name, ok = strings.Cut(path, "/")
	if !ok || strings.Contains(name, "/") || !validName(owner) || !validName(name) {
		return "", "", false
	}
	return owner, name, true
}

// gitHubRepoAPI is a repository's path in GitHub's API.
func gitHubRepoAPI(owner, name string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

// gitHubRepoAnswer is a repository as GitHub's API gives it.
type gitHubRepoAnswer struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Visibility    string `json:"visibility"`
	Fork          bool   `json:"fork"`
	Parent        *struct {
		FullName string `json:"full_name"`
	} `json:"parent"`
	Permissions *struct {
		Admin    bool `json:"admin"`
		Maintain bool `json:"maintain"`
		Push     bool `json:"push"`
	} `json:"permissions"`
}

// repo reads the answer about the repository devpad asked for at path.
func (a *gitHubRepoAnswer) repo(path string) Repo {
	out := Repo{
		Path:          path,
		DefaultBranch: cleanText(a.DefaultBranch, 255),
		Visibility:    visibility(a.Visibility, a.Private),
		Fork:          a.Fork,
		Access:        AccessRead,
	}
	// GitHub answers with the name as it now is, for a repo since renamed
	// or written in other case.
	if validPath(a.FullName) && strings.Count(a.FullName, "/") == 1 {
		out.Path = a.FullName
	}
	if a.Parent != nil && validPath(a.Parent.FullName) {
		out.Parent = a.Parent.FullName
	}
	if p := a.Permissions; p != nil {
		switch {
		case p.Admin || p.Maintain:
			out.Access = AccessAdmin
		case p.Push:
			out.Access = AccessWrite
		}
	}
	return out
}

func (g *gitHub) Repo(ctx context.Context, token, path string) (Repo, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok {
		return Repo{}, ErrRepoNotFound
	}
	var repo gitHubRepoAnswer
	_, err := g.c.get(ctx, token, gitHubRepoAPI(owner, name), &repo)
	if errors.Is(err, errNotFound) {
		return Repo{}, ErrRepoNotFound
	}
	if err != nil {
		return Repo{}, err
	}
	return repo.repo(path), nil
}

// visibility reads a repository's visibility, from the field where the
// forge gives it and from whether it's private where it doesn't.
func visibility(given string, private bool) string {
	switch given {
	case "public", "private", "internal":
		return given
	}
	if private {
		return "private"
	}
	return "public"
}

// splitScopes reads a comma- or space-separated list of scopes.
func splitScopes(s string) []string {
	scopes := []string{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if validName(strings.ReplaceAll(f, ":", "_")) {
			scopes = append(scopes, f)
		}
	}
	return scopes
}

// gitHubExpiry reads when a token expires from GitHub's header, as in
// "2026-03-01 08:00:00 UTC"; nil when it's absent or unreadable.
func gitHubExpiry(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

const (
	// gitHubSearchCap is how many results GitHub's search API gives for
	// one search, however many pages are asked for.
	gitHubSearchCap = 1000
	// gitHubListPages bounds the pages of GitHub's issue list one page of
	// devpad's reads, looking past pull requests for issues.
	gitHubListPages = 5
)

// gitHubIssue is an issue, or a pull request, as GitHub's API gives it.
type gitHubIssue struct {
	Number int64   `json:"number"`
	Title  string  `json:"title"`
	Body   *string `json:"body"`
	State  string  `json:"state"`
	User   *struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Comments  int       `json:"comments"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// PullRequest is there only for a pull request, which GitHub counts as
	// an issue too.
	PullRequest   json.RawMessage `json:"pull_request"`
	RepositoryURL string          `json:"repository_url"`
}

func (it *gitHubIssue) isPullRequest() bool {
	return len(it.PullRequest) > 0 && string(it.PullRequest) != "null"
}

func (it *gitHubIssue) issue(withBody bool) (Issue, bool) {
	i := Issue{Number: it.Number, Title: it.Title, State: IssueOpen, Comments: it.Comments, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt}
	if it.State == "closed" {
		i.State = IssueClosed
	}
	if it.Body != nil {
		i.Body = *it.Body
	}
	if it.User != nil {
		i.Author = it.User.Login
	}
	for _, l := range it.Labels {
		i.Labels = append(i.Labels, l.Name)
	}
	return i.cleaned(withBody)
}

func (g *gitHub) Issues(ctx context.Context, token, path string, q IssueQuery) (IssuePage, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok {
		return IssuePage{}, ErrRepoNotFound
	}
	// The issues list can't search, and reads labels as a comma-separated
	// list, so a search, or a label with a comma in its name, goes to the
	// search API, which allows fewer calls a minute.
	if q.Search != "" || strings.Contains(q.Label, ",") {
		return g.searchIssues(ctx, token, owner, name, q)
	}
	// The list counts pull requests as issues, which devpad leaves out, so
	// a page of GitHub's can have few of the repository's issues or none,
	// as where bots keep many pull requests open. Devpad reads GitHub's
	// pages in turn until it has a page's worth, or has read
	// gitHubListPages of them.
	page := IssuePage{Issues: []Issue{}}
	seen := make(map[int64]bool)
	for n, read := q.Page, 0; ; n++ {
		items, more, err := g.listIssues(ctx, token, owner, name, q.Label, n)
		if err != nil {
			return IssuePage{}, err
		}
		read++
		for i := range items {
			if items[i].isPullRequest() {
				continue
			}
			// An issue opened between two reads moves the rest down one.
			if issue, ok := items[i].issue(false); ok && !seen[issue.Number] {
				seen[issue.Number] = true
				page.Issues = append(page.Issues, issue)
			}
		}
		if !more || len(page.Issues) >= issuePageSize || read == gitHubListPages || n >= maxIssuePage {
			page.Next = nextPage(n, more)
			return page, nil
		}
	}
}

// listIssues reads one page of GitHub's list of a repository's open issues
// and pull requests, and whether another follows.
func (g *gitHub) listIssues(ctx context.Context, token, owner, name, label string, n int) ([]gitHubIssue, bool, error) {
	v := url.Values{}
	v.Set("state", "open")
	v.Set("per_page", strconv.Itoa(issuePageSize))
	v.Set("page", strconv.Itoa(n))
	if label != "" {
		v.Set("labels", label)
	}
	var items []gitHubIssue
	header, err := g.c.get(ctx, token, gitHubRepoAPI(owner, name)+"/issues?"+v.Encode(), &items)
	var apiErr *APIError
	switch {
	case errors.Is(err, errNotFound):
		return nil, false, ErrRepoNotFound
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusGone:
		return nil, false, ErrIssuesDisabled
	case err != nil:
		return nil, false, err
	}
	return items, hasNextPage(header), nil
}

// searchIssues lists a repository's open issues through GitHub's search API.
func (g *gitHub) searchIssues(ctx context.Context, token, owner, name string, q IssueQuery) (IssuePage, error) {
	if (q.Page-1)*issuePageSize >= gitHubSearchCap {
		return IssuePage{Issues: []Issue{}}, nil
	}
	terms := []string{"repo:" + owner + "/" + name, "is:issue", "is:open"}
	if q.Label != "" {
		terms = append(terms, `label:"`+strings.ReplaceAll(q.Label, `"`, "")+`"`)
	}
	// Each word goes in quotes, so none is read as a qualifier: repo:other
	// would search another repository besides this one.
	for _, word := range strings.Fields(strings.ReplaceAll(q.Search, `"`, " ")) {
		terms = append(terms, `"`+word+`"`)
	}
	v := url.Values{}
	v.Set("q", strings.Join(terms, " "))
	v.Set("per_page", strconv.Itoa(issuePageSize))
	v.Set("page", strconv.Itoa(q.Page))
	if q.Search == "" {
		v.Set("sort", "created")
		v.Set("order", "desc")
	}
	var answer struct {
		TotalCount int           `json:"total_count"`
		Items      []gitHubIssue `json:"items"`
	}
	_, err := g.c.get(ctx, token, "/search/issues?"+v.Encode(), &answer)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity {
		// GitHub won't search a repository that doesn't exist or that the
		// token can't see.
		return IssuePage{}, ErrRepoNotFound
	}
	if err != nil {
		return IssuePage{}, err
	}
	want := strings.ToLower(gitHubRepoAPI(owner, name))
	page := IssuePage{Issues: []Issue{}, Next: nextPage(q.Page, q.Page*issuePageSize < min(answer.TotalCount, gitHubSearchCap))}
	for i := range answer.Items {
		it := &answer.Items[i]
		// Only this repository's issues, however GitHub read the search.
		if it.isPullRequest() || !strings.HasSuffix(strings.ToLower(it.RepositoryURL), want) {
			continue
		}
		if issue, ok := it.issue(false); ok {
			page.Issues = append(page.Issues, issue)
		}
	}
	return page, nil
}

func (g *gitHub) Issue(ctx context.Context, token, path string, number int64, etag string) (Issue, string, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok || number <= 0 {
		return Issue{}, "", ErrIssueNotFound
	}
	var it gitHubIssue
	header, err := g.c.getIfChanged(ctx, token, gitHubRepoAPI(owner, name)+"/issues/"+strconv.FormatInt(number, 10), etag, &it)
	var apiErr *APIError
	switch {
	case errors.Is(err, errNotModified):
		return Issue{}, etag, err
	case errors.Is(err, errNotFound), errors.As(err, &apiErr) && apiErr.Status == http.StatusGone:
		// Gone is a deleted issue, or a repository with issues turned off.
		return Issue{}, "", ErrIssueNotFound
	case err != nil:
		return Issue{}, "", err
	}
	// GitHub redirects a transferred issue to its new repository, where it
	// has another number.
	if it.isPullRequest() || it.Number != number {
		return Issue{}, "", ErrIssueNotFound
	}
	issue, ok := it.issue(true)
	if !ok {
		return Issue{}, "", ErrIssueNotFound
	}
	return issue, cleanETag(header.Get("ETag")), nil
}
