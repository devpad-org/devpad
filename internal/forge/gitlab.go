package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// GitLab's access levels, as its API gives them.
const (
	gitLabReporter   = 20
	gitLabDeveloper  = 30
	gitLabMaintainer = 40
)

// gitLab is GitLab's REST API, version 4.
type gitLab struct {
	c *apiClient
}

func newGitLab(h Host) *gitLab {
	return &gitLab{c: newAPIClient(h)}
}

func (g *gitLab) Host() Host { return g.c.host }

func (g *gitLab) Identity(ctx context.Context, token string) (Identity, error) {
	var user struct {
		Username string `json:"username"`
	}
	_, err := g.c.get(ctx, token, "/user", &user)
	if errors.Is(err, errNotFound) {
		return Identity{}, &APIError{Host: g.c.host.Name, Status: http.StatusNotFound}
	}
	if err != nil {
		return Identity{}, err
	}
	if !validName(user.Username) {
		return Identity{}, fmt.Errorf("%s named the token's account %q, which devpad can't read", g.c.host.Name, cleanText(user.Username, 40))
	}
	id := Identity{Login: user.Username}

	// An access token can say its own scopes and expiry. Other tokens, such
	// as OAuth ones, can't, which leaves both unknown.
	var self struct {
		Scopes    []string `json:"scopes"`
		ExpiresAt string   `json:"expires_at"`
	}
	if _, err := g.c.get(ctx, token, "/personal_access_tokens/self", &self); err == nil {
		id.Scopes = []string{}
		for _, s := range self.Scopes {
			if validName(s) {
				id.Scopes = append(id.Scopes, s)
			}
		}
		// GitLab gives the date a token expires on; it stops working as
		// that day begins.
		if t, err := time.Parse(time.DateOnly, self.ExpiresAt); err == nil {
			id.ExpiresAt = &t
		}
	}
	return id, nil
}

func (g *gitLab) Repo(ctx context.Context, token, path string) (Repo, error) {
	if !validPath(path) {
		return Repo{}, ErrRepoNotFound
	}
	var project gitLabProject
	// A project is read by its whole path as one escaped segment.
	_, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path), &project)
	if errors.Is(err, errNotFound) {
		return Repo{}, ErrRepoNotFound
	}
	if err != nil {
		return Repo{}, err
	}

	out := project.repo(path)

	level := 0
	if a := project.Permissions.ProjectAccess; a != nil {
		level = a.AccessLevel
	}
	if a := project.Permissions.GroupAccess; a != nil && a.AccessLevel > level {
		level = a.AccessLevel
	}
	// Those count only the user's own membership of the project and of its
	// group and the group's ancestors, never a group the project is shared
	// with, so a level below maintainer may not be all the user has.
	if level < gitLabMaintainer {
		ref := url.PathEscape(path)
		if project.ID > 0 {
			ref = strconv.FormatInt(project.ID, 10)
		}
		effective, err := g.effectiveAccess(ctx, token, ref)
		if err != nil {
			return Repo{}, err
		}
		level = max(level, effective)
	}
	// Developer may push, Maintainer and Owner maintain, and Reporter reads.
	// Anyone who can see a public or internal project can read it.
	switch {
	case level >= gitLabMaintainer:
		out.Access = AccessAdmin
	case level >= gitLabDeveloper:
		out.Access = AccessWrite
	case level >= gitLabReporter || out.Visibility != "private":
		out.Access = AccessRead
	default:
		out.Access = AccessNone
	}
	return out, nil
}

// gitLabProject is a project as GitLab's API gives it.
type gitLabProject struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	DefaultBranch     string `json:"default_branch"`
	Visibility        string `json:"visibility"`
	ForkedFrom        *struct {
		PathWithNamespace string `json:"path_with_namespace"`
	} `json:"forked_from_project"`
	Permissions struct {
		ProjectAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"project_access"`
		GroupAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"group_access"`
	} `json:"permissions"`
}

// repo reads the answer about the project devpad asked for at path, all
// but the user's access to it, which takes more than this answer says.
func (p *gitLabProject) repo(path string) Repo {
	out := Repo{
		Path:          path,
		DefaultBranch: cleanText(p.DefaultBranch, 255),
		Visibility:    visibility(p.Visibility, true),
		Fork:          p.ForkedFrom != nil,
	}
	if validPath(p.PathWithNamespace) {
		out.Path = p.PathWithNamespace
	}
	if p.ForkedFrom != nil && validPath(p.ForkedFrom.PathWithNamespace) {
		out.Parent = p.ForkedFrom.PathWithNamespace
	}
	return out
}

// effectiveAccess reads the access level that applies to the token's user in
// a project, by its id or escaped path: the highest of their membership of
// the project, of its group or an ancestor group, and of a group the project
// is shared with, capped at the role the share gives. It is 0 for a user who
// is a member in none of these ways, or who may not read the project's
// members, which leaves the project's own permissions as all devpad knows.
func (g *gitLab) effectiveAccess(ctx context.Context, token, project string) (int, error) {
	var user struct {
		ID int64 `json:"id"`
	}
	_, err := g.c.get(ctx, token, "/user", &user)
	if errors.Is(err, errNotFound) {
		return 0, &APIError{Host: g.c.host.Name, Status: http.StatusNotFound}
	}
	if err != nil {
		return 0, err
	}
	if user.ID <= 0 {
		return 0, fmt.Errorf("%s gave no id for the token's account", g.c.host.Name)
	}

	var member struct {
		AccessLevel int `json:"access_level"`
	}
	_, err = g.c.get(ctx, token, "/projects/"+project+"/members/all/"+strconv.FormatInt(user.ID, 10), &member)
	var apiErr *APIError
	switch {
	case err == nil:
		return member.AccessLevel, nil
	case errors.Is(err, errNotFound):
		return 0, nil
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden:
		return 0, nil
	default:
		return 0, err
	}
}

// gitLabIssue is an issue as GitLab's API gives it.
type gitLabIssue struct {
	IID         int64   `json:"iid"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
	State       string  `json:"state"`
	Author      *struct {
		Username string `json:"username"`
	} `json:"author"`
	Labels         []string  `json:"labels"`
	UserNotesCount int       `json:"user_notes_count"`
	Confidential   bool      `json:"confidential"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (it *gitLabIssue) issue(withBody bool) (Issue, bool) {
	i := Issue{
		Number:       it.IID,
		Title:        it.Title,
		State:        IssueOpen,
		Labels:       it.Labels,
		Comments:     it.UserNotesCount,
		Confidential: it.Confidential,
		CreatedAt:    it.CreatedAt,
		UpdatedAt:    it.UpdatedAt,
	}
	if it.State == "closed" {
		i.State = IssueClosed
	}
	if it.Description != nil {
		i.Body = *it.Description
	}
	if it.Author != nil {
		i.Author = it.Author.Username
	}
	return i.cleaned(withBody)
}

func (g *gitLab) Issues(ctx context.Context, token, path string, q IssueQuery) (IssuePage, error) {
	if !validPath(path) {
		return IssuePage{}, ErrRepoNotFound
	}
	v := url.Values{}
	v.Set("state", "opened")
	v.Set("order_by", "created_at")
	v.Set("sort", "desc")
	v.Set("per_page", strconv.Itoa(issuePageSize))
	v.Set("page", strconv.Itoa(q.Page))
	if q.Search != "" {
		v.Set("search", q.Search)
	}
	if q.Label != "" {
		v.Set("labels", q.Label)
	}
	var items []gitLabIssue
	header, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path)+"/issues?"+v.Encode(), &items)
	if errors.Is(err, errNotFound) {
		return IssuePage{}, ErrRepoNotFound
	}
	if err != nil {
		return IssuePage{}, err
	}
	page := IssuePage{Issues: []Issue{}, Next: nextPage(q.Page, strings.TrimSpace(header.Get("X-Next-Page")) != "" || hasNextPage(header))}
	for i := range items {
		if issue, ok := items[i].issue(false); ok {
			page.Issues = append(page.Issues, issue)
		}
	}
	return page, nil
}

func (g *gitLab) Issue(ctx context.Context, token, path string, number int64, etag string) (Issue, string, error) {
	if !validPath(path) || number <= 0 {
		return Issue{}, "", ErrIssueNotFound
	}
	var it gitLabIssue
	header, err := g.c.getIfChanged(ctx, token, "/projects/"+url.PathEscape(path)+"/issues/"+strconv.FormatInt(number, 10), etag, &it)
	switch {
	case errors.Is(err, errNotModified):
		return Issue{}, etag, err
	case errors.Is(err, errNotFound):
		return Issue{}, "", ErrIssueNotFound
	case err != nil:
		return Issue{}, "", err
	}
	if it.IID != number {
		return Issue{}, "", ErrIssueNotFound
	}
	issue, ok := it.issue(true)
	if !ok {
		return Issue{}, "", ErrIssueNotFound
	}
	return issue, cleanETag(header.Get("ETag")), nil
}
