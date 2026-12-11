package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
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
	var project struct {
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
	// A project is read by its whole path as one escaped segment.
	_, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path), &project)
	if errors.Is(err, errNotFound) {
		return Repo{}, ErrRepoNotFound
	}
	if err != nil {
		return Repo{}, err
	}

	out := Repo{
		Path:          path,
		DefaultBranch: cleanText(project.DefaultBranch, 255),
		Visibility:    visibility(project.Visibility, true),
		Fork:          project.ForkedFrom != nil,
	}
	if validPath(project.PathWithNamespace) {
		out.Path = project.PathWithNamespace
	}
	if project.ForkedFrom != nil && validPath(project.ForkedFrom.PathWithNamespace) {
		out.Parent = project.ForkedFrom.PathWithNamespace
	}

	level := 0
	if a := project.Permissions.ProjectAccess; a != nil {
		level = a.AccessLevel
	}
	if a := project.Permissions.GroupAccess; a != nil && a.AccessLevel > level {
		level = a.AccessLevel
	}
	// Developer (30) may push, Maintainer (40) and Owner (50) maintain, and
	// Reporter (20) reads. Anyone who can see a public or internal project
	// can read it.
	switch {
	case level >= 40:
		out.Access = AccessAdmin
	case level >= 30:
		out.Access = AccessWrite
	case level >= 20 || out.Visibility != "private":
		out.Access = AccessRead
	default:
		out.Access = AccessNone
	}
	return out, nil
}
