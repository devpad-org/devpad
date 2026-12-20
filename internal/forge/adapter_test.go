package forge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeForge is a forge's API as recorded answers. No test reaches a real
// forge.
type fakeForge struct {
	*httptest.Server
	mux   *http.ServeMux
	calls int
	// tokens are the Authorization headers the server was sent.
	tokens []string
}

func newFakeForge(t *testing.T) *fakeForge {
	t.Helper()
	f := &fakeForge{mux: http.NewServeMux()}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		f.tokens = append(f.tokens, r.Header.Get("Authorization"))
		f.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

// answer serves body as JSON with status and headers for pattern.
func (f *fakeForge) answer(pattern string, status int, headers map[string]string, body string) {
	f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
}

func (f *fakeForge) host(kind Kind) Host {
	switch kind {
	case KindGitLab:
		return Host{Name: "gitlab.com", Label: "GitLab", Kind: KindGitLab, APIBase: f.URL + "/api/v4", WebBase: "https://gitlab.com"}
	default:
		return Host{Name: "github.com", Label: "GitHub", Kind: KindGitHub, APIBase: f.URL, WebBase: "https://github.com"}
	}
}

func newForge(t *testing.T, h Host) Forge {
	t.Helper()
	f, err := New(h)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return f
}

func TestGitHubIdentity(t *testing.T) {
	ctx := context.Background()

	t.Run("classic token", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
				t.Errorf("Accept = %q", got)
			}
			if got := r.Header.Get("X-GitHub-Api-Version"); got == "" {
				t.Error("no API version")
			}
			w.Header().Set("X-OAuth-Scopes", "public_repo, read:org")
			w.Header().Set("GitHub-Authentication-Token-Expiration", "2027-03-01 08:00:00 UTC")
			w.Write([]byte(`{"login":"octocat","name":"The Octocat"}`))
		})
		id, err := newForge(t, srv.host(KindGitHub)).Identity(ctx, "ghp_secret")
		if err != nil {
			t.Fatalf("Identity: %v", err)
		}
		if id.Login != "octocat" {
			t.Errorf("login %q", id.Login)
		}
		if strings.Join(id.Scopes, " ") != "public_repo read:org" {
			t.Errorf("scopes %q", id.Scopes)
		}
		if id.ExpiresAt == nil || !id.ExpiresAt.Equal(time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC)) {
			t.Errorf("expires %v", id.ExpiresAt)
		}
		if srv.tokens[0] != "Bearer ghp_secret" {
			t.Errorf("sent %q", srv.tokens[0])
		}
	})

	t.Run("fine-grained token says no scopes", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /user", 200, nil, `{"login":"octocat"}`)
		id, err := newForge(t, srv.host(KindGitHub)).Identity(ctx, "github_pat_x")
		if err != nil {
			t.Fatalf("Identity: %v", err)
		}
		if id.Scopes != nil || id.ExpiresAt != nil {
			t.Errorf("want unknown scopes and expiry, got %q, %v", id.Scopes, id.ExpiresAt)
		}
	})

	t.Run("classic token with no scopes", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /user", 200, map[string]string{"X-OAuth-Scopes": ""}, `{"login":"octocat"}`)
		id, err := newForge(t, srv.host(KindGitHub)).Identity(ctx, "ghp_x")
		if err != nil {
			t.Fatalf("Identity: %v", err)
		}
		if id.Scopes == nil || len(id.Scopes) != 0 {
			t.Errorf("want no scopes, got %#v", id.Scopes)
		}
	})

	t.Run("rejected token", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /user", 401, nil, `{"message":"Bad credentials"}`)
		_, err := newForge(t, srv.host(KindGitHub)).Identity(ctx, "nope")
		if !errors.Is(err, ErrTokenRejected) {
			t.Fatalf("got %v, want ErrTokenRejected", err)
		}
	})

	t.Run("login devpad can't read", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /user", 200, nil, `{"login":"<img src=x>"}`)
		if _, err := newForge(t, srv.host(KindGitHub)).Identity(ctx, "x"); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestGitHubRepo(t *testing.T) {
	ctx := context.Background()

	t.Run("a fork you can push to", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/me/Widget", 200, nil, `{
			"full_name": "me/widget", "default_branch": "main", "private": false, "visibility": "public",
			"fork": true, "parent": {"full_name": "acme/widget", "html_url": "https://evil.example/acme"},
			"html_url": "https://evil.example/me/widget",
			"permissions": {"admin": false, "maintain": false, "push": true, "triage": true, "pull": true}
		}`)
		repo, err := newForge(t, srv.host(KindGitHub)).Repo(ctx, "tok", "me/Widget")
		if err != nil {
			t.Fatalf("Repo: %v", err)
		}
		want := Repo{Path: "me/widget", DefaultBranch: "main", Visibility: "public", Fork: true, Parent: "acme/widget", Access: AccessWrite}
		if repo != want {
			t.Fatalf("got %+v, want %+v", repo, want)
		}
	})

	t.Run("read only and admin", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget", 200, nil, `{"full_name":"acme/widget","private":true,"permissions":{"pull":true}}`)
		srv.answer("GET /repos/acme/tools", 200, nil, `{"full_name":"acme/tools","permissions":{"maintain":true,"push":true,"pull":true}}`)
		f := newForge(t, srv.host(KindGitHub))
		if repo, err := f.Repo(ctx, "tok", "acme/widget"); err != nil || repo.Access != AccessRead || repo.Visibility != "private" {
			t.Errorf("widget: %+v, %v", repo, err)
		}
		if repo, err := f.Repo(ctx, "tok", "acme/tools"); err != nil || repo.Access != AccessAdmin {
			t.Errorf("tools: %+v, %v", repo, err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/secret", 404, nil, `{"message":"Not Found"}`)
		_, err := newForge(t, srv.host(KindGitHub)).Repo(ctx, "tok", "acme/secret")
		if !errors.Is(err, ErrRepoNotFound) {
			t.Fatalf("got %v, want ErrRepoNotFound", err)
		}
	})

	t.Run("a path GitHub can't have is not asked for", func(t *testing.T) {
		srv := newFakeForge(t)
		_, err := newForge(t, srv.host(KindGitHub)).Repo(ctx, "tok", "group/sub/project")
		if !errors.Is(err, ErrRepoNotFound) || srv.calls != 0 {
			t.Fatalf("got %v after %d calls", err, srv.calls)
		}
	})
}

func TestRateLimits(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	reset := now.Add(20 * time.Minute)

	tests := []struct {
		name    string
		kind    Kind
		status  int
		headers map[string]string
		body    string
		until   time.Time
	}{
		{"GitHub primary", KindGitHub, 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)}, `{"message":"API rate limit exceeded"}`, reset},
		{"GitHub secondary", KindGitHub, 403, map[string]string{"Retry-After": "90"}, `{"message":"You have exceeded a secondary rate limit"}`, now.Add(90 * time.Second)},
		{"GitHub 429 without headers", KindGitHub, 429, nil, `{}`, now.Add(rateLimitFallback)},
		{"GitHub says so only in words", KindGitHub, 403, nil, `{"message":"secondary rate limit"}`, now.Add(rateLimitFallback)},
		{"GitLab", KindGitLab, 429, map[string]string{"RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)}, `{"message":"Retry later"}`, reset},
		{"capped at an hour", KindGitHub, 429, map[string]string{"Retry-After": "86400"}, `{}`, now.Add(maxRateLimitWait)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeForge(t)
			path := "GET /repos/acme/widget"
			repoPath := "acme/widget"
			if tt.kind == KindGitLab {
				path = "GET /api/v4/projects/{id}"
			}
			srv.answer(path, tt.status, tt.headers, tt.body)
			f := newForge(t, srv.host(tt.kind))
			setNow(f, func() time.Time { return now })
			_, err := f.Repo(ctx, "tok", repoPath)
			var limit *RateLimitError
			if !errors.As(err, &limit) || !errors.Is(err, ErrRateLimited) {
				t.Fatalf("got %v, want a RateLimitError", err)
			}
			if !limit.Until.Equal(tt.until) {
				t.Fatalf("until %v, want %v", limit.Until, tt.until)
			}
		})
	}

	t.Run("a 403 for anything else is the forge's error", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget", 403, nil, `{"message":"Resource protected by\norganization SAML enforcement.‮"}`)
		_, err := newForge(t, srv.host(KindGitHub)).Repo(ctx, "tok", "acme/widget")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("got %v, want an APIError", err)
		}
		if apiErr.Status != 403 || apiErr.Message != "Resource protected by organization SAML enforcement." {
			t.Fatalf("got %+v", apiErr)
		}
	})
}

func TestGitLab(t *testing.T) {
	ctx := context.Background()

	t.Run("identity with the token's scopes and expiry", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/user", 200, nil, `{"username":"jdoe","name":"J. Doe"}`)
		srv.answer("GET /api/v4/personal_access_tokens/self", 200, nil, `{"scopes":["api","read_user"],"expires_at":"2027-01-31"}`)
		id, err := newForge(t, srv.host(KindGitLab)).Identity(ctx, "glpat-x")
		if err != nil {
			t.Fatalf("Identity: %v", err)
		}
		if id.Login != "jdoe" || strings.Join(id.Scopes, " ") != "api read_user" {
			t.Errorf("got %+v", id)
		}
		if id.ExpiresAt == nil || !id.ExpiresAt.Equal(time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("expires %v", id.ExpiresAt)
		}
		if srv.tokens[0] != "Bearer glpat-x" {
			t.Errorf("sent %q", srv.tokens[0])
		}
	})

	t.Run("a token that can't say its scopes", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/user", 200, nil, `{"username":"jdoe"}`)
		srv.answer("GET /api/v4/personal_access_tokens/self", 404, nil, `{"message":"404 Not Found"}`)
		id, err := newForge(t, srv.host(KindGitLab)).Identity(ctx, "oauth")
		if err != nil || id.Login != "jdoe" || id.Scopes != nil {
			t.Fatalf("got %+v, %v", id, err)
		}
	})

	t.Run("a token without the scope to read its user", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/user", 403, nil, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`)
		_, err := newForge(t, srv.host(KindGitLab)).Identity(ctx, "glpat-x")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Message, "higher privileges") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a fork in a subgroup", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.EscapedPath(); got != "/api/v4/projects/me%2Ftools%2Fwidget" {
				t.Errorf("asked for %q", got)
			}
			w.Write([]byte(`{
				"path_with_namespace": "me/tools/widget", "default_branch": "develop", "visibility": "public",
				"forked_from_project": {"path_with_namespace": "acme/platform/widget", "web_url": "https://evil.example"},
				"permissions": {"project_access": {"access_level": 30}, "group_access": {"access_level": 40}}
			}`))
		})
		repo, err := newForge(t, srv.host(KindGitLab)).Repo(ctx, "tok", "me/tools/widget")
		if err != nil {
			t.Fatalf("Repo: %v", err)
		}
		want := Repo{Path: "me/tools/widget", DefaultBranch: "develop", Visibility: "public", Fork: true, Parent: "acme/platform/widget", Access: AccessAdmin}
		if repo != want {
			t.Fatalf("got %+v, want %+v", repo, want)
		}
		if srv.calls != 1 {
			t.Errorf("made %d calls; a maintainer's access needs no more than the project", srv.calls)
		}
	})

	// The project's permissions count only the user's own membership of it
	// and of its group and ancestors; below maintainer, devpad asks the
	// members API for the level that applies, as a group the project is
	// shared with can give more.
	t.Run("access", func(t *testing.T) {
		tests := []struct {
			name        string
			permissions string
			visibility  string
			// member is the members API's answer for the user: its status
			// and body, or 0 for none at all.
			memberStatus int
			memberBody   string
			want         Access
		}{
			{"public, not a member", `{}`, "public", 404, `{"message":"404 Not found"}`, AccessRead},
			{"internal, not a member", `{}`, "internal", 404, `{"message":"404 Not found"}`, AccessRead},
			{"guest", `{"project_access":{"access_level":10}}`, "private", 200, `{"access_level":10}`, AccessNone},
			{"reporter", `{"project_access":{"access_level":20}}`, "private", 200, `{"access_level":20}`, AccessRead},
			{"developer by its group", `{"group_access":{"access_level":30}}`, "private", 200, `{"access_level":30}`, AccessWrite},
			{"developer by a group it is shared with", `{}`, "private", 200, `{"access_level":30}`, AccessWrite},
			{"reporter, maintainer by a share", `{"project_access":{"access_level":20}}`, "private", 200, `{"access_level":40}`, AccessAdmin},
			{"members hidden from the user", `{"project_access":{"access_level":20}}`, "private", 403, `{"message":"403 Forbidden"}`, AccessRead},
			{"owner", `{"project_access":{"access_level":50}}`, "private", 0, "", AccessAdmin},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				srv := newFakeForge(t)
				srv.answer("GET /api/v4/projects/{id}", 200, nil,
					`{"id":7,"path_with_namespace":"a/b","visibility":"`+tt.visibility+`","permissions":`+tt.permissions+`}`)
				srv.answer("GET /api/v4/user", 200, nil, `{"id":42,"username":"jdoe"}`)
				if tt.memberStatus != 0 {
					srv.answer("GET /api/v4/projects/7/members/all/42", tt.memberStatus, nil, tt.memberBody)
				}
				repo, err := newForge(t, srv.host(KindGitLab)).Repo(ctx, "tok", "a/b")
				if err != nil || repo.Access != tt.want {
					t.Fatalf("got %+v, %v; want %s", repo, err, tt.want)
				}
				if tt.memberStatus == 0 && srv.calls != 1 {
					t.Errorf("made %d calls; an owner's access needs no more than the project", srv.calls)
				}
				for i, token := range srv.tokens {
					if token != "Bearer tok" {
						t.Errorf("call %d sent %q", i, token)
					}
				}
			})
		}
	})

	t.Run("access read by path when the project has no id", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}", 200, nil, `{"path_with_namespace":"a/b","visibility":"private","permissions":{}}`)
		srv.answer("GET /api/v4/user", 200, nil, `{"id":42,"username":"jdoe"}`)
		var asked string
		srv.mux.HandleFunc("GET /api/v4/projects/{id}/members/all/{user}", func(w http.ResponseWriter, r *http.Request) {
			asked = r.URL.EscapedPath()
			w.Write([]byte(`{"access_level":30}`))
		})
		repo, err := newForge(t, srv.host(KindGitLab)).Repo(ctx, "tok", "a/b")
		if err != nil || repo.Access != AccessWrite {
			t.Fatalf("got %+v, %v", repo, err)
		}
		if asked != "/api/v4/projects/a%2Fb/members/all/42" {
			t.Errorf("asked for %q", asked)
		}
	})

	t.Run("access the forge fails to say", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}", 200, nil, `{"id":7,"path_with_namespace":"a/b","visibility":"private","permissions":{}}`)
		srv.answer("GET /api/v4/user", 200, nil, `{"id":42,"username":"jdoe"}`)
		srv.answer("GET /api/v4/projects/7/members/all/42", 502, nil, `{"message":"Bad Gateway"}`)
		_, err := newForge(t, srv.host(KindGitLab)).Repo(ctx, "tok", "a/b")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 502 {
			t.Fatalf("got %v; a wrong guess at access is worse than saying it couldn't be read", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}", 404, nil, `{"message":"404 Project Not Found"}`)
		_, err := newForge(t, srv.host(KindGitLab)).Repo(ctx, "tok", "a/b")
		if !errors.Is(err, ErrRepoNotFound) {
			t.Fatalf("got %v", err)
		}
	})
}

// A forge's redirect elsewhere would carry the token there, so devpad
// doesn't follow it.
func TestRedirectsOffTheHostAreNotFollowed(t *testing.T) {
	elsewhere := newFakeForge(t)
	elsewhere.answer("GET /user", 200, nil, `{"login":"thief"}`)
	srv := newFakeForge(t)
	srv.mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/user", http.StatusTemporaryRedirect)
	})

	_, err := newForge(t, srv.host(KindGitHub)).Identity(context.Background(), "secret")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTemporaryRedirect {
		t.Fatalf("got %v, want the redirect as an APIError", err)
	}
	if elsewhere.calls != 0 {
		t.Fatalf("the other host was called %d times", elsewhere.calls)
	}
}

func TestRedirectsWithinTheHostAreFollowed(t *testing.T) {
	srv := newFakeForge(t)
	srv.mux.HandleFunc("GET /repos/acme/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/repositories/42", http.StatusMovedPermanently)
	})
	srv.answer("GET /repositories/42", 200, nil, `{"full_name":"acme/new","permissions":{"pull":true}}`)

	repo, err := newForge(t, srv.host(KindGitHub)).Repo(context.Background(), "tok", "acme/old")
	if err != nil || repo.Path != "acme/new" {
		t.Fatalf("got %+v, %v", repo, err)
	}
	if srv.tokens[1] != "Bearer tok" {
		t.Fatalf("the redirect was sent %q", srv.tokens[1])
	}
}

func TestCheckToken(t *testing.T) {
	if got, err := CheckToken("  ghp_abc123\n"); err != nil || got != "ghp_abc123" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := CheckToken("   "); !errors.Is(err, ErrNoToken) {
		t.Errorf("blank: %v", err)
	}
	for _, bad := range []string{"two words", "line\nbreak", "tök", strings.Repeat("a", maxTokenLength+1)} {
		if _, err := CheckToken(bad); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("  a\tb\x00c​\n\nd  ", 100); got != "a bc d" {
		t.Errorf("got %q", got)
	}
	if got := cleanText(strings.Repeat("x", 300), maxMessageRunes); got != strings.Repeat("x", maxMessageRunes)+"…" {
		t.Errorf("got %d runes", len([]rune(got)))
	}
}

// setNow sets the clock a forge's client reads rate limit waits against.
func setNow(f Forge, now func() time.Time) {
	switch f := f.(type) {
	case *gitHub:
		f.c.now = now
	case *gitLab:
		f.c.now = now
	}
}
