package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

func (g *gitHub) Repo(ctx context.Context, token, path string) (Repo, error) {
	owner, name, ok := strings.Cut(path, "/")
	if !ok || strings.Contains(name, "/") || !validName(owner) || !validName(name) {
		// GitHub has no subgroups: a path of any other shape is no repo.
		return Repo{}, ErrRepoNotFound
	}
	var repo struct {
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
	_, err := g.c.get(ctx, token, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name), &repo)
	if errors.Is(err, errNotFound) {
		return Repo{}, ErrRepoNotFound
	}
	if err != nil {
		return Repo{}, err
	}

	out := Repo{
		Path:          path,
		DefaultBranch: cleanText(repo.DefaultBranch, 255),
		Visibility:    visibility(repo.Visibility, repo.Private),
		Fork:          repo.Fork,
		Access:        AccessRead,
	}
	// GitHub answers with the name as it now is, for a repo since renamed
	// or written in other case.
	if validPath(repo.FullName) && strings.Count(repo.FullName, "/") == 1 {
		out.Path = repo.FullName
	}
	if repo.Parent != nil && validPath(repo.Parent.FullName) {
		out.Parent = repo.Parent.FullName
	}
	if p := repo.Permissions; p != nil {
		switch {
		case p.Admin || p.Maintain:
			out.Access = AccessAdmin
		case p.Push:
			out.Access = AccessWrite
		}
	}
	return out, nil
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
