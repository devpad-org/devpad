package forge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/auth"
)

// forkEnv is project 1 on GitHub, acme/widget, which user 1's account me
// can read but not push to, and me's fork of it.
func forkEnv(t *testing.T) *testEnv {
	t.Helper()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	env.github.answer("GET /user", 200, map[string]string{"X-OAuth-Scopes": "public_repo"}, `{"login":"me"}`)
	env.github.answer("GET /repos/acme/widget", 200, nil, `{"full_name":"acme/widget","default_branch":"main","fork":false,"permissions":{"pull":true}}`)
	env.github.answer("GET /repos/me/widget", 200, nil, `{"full_name":"me/widget","fork":true,"parent":{"full_name":"acme/widget"},"permissions":{"admin":true,"push":true}}`)
	env.github.answer("GET /repos/me/other", 200, nil, `{"full_name":"me/other","fork":false,"permissions":{"admin":true}}`)
	env.github.answer("GET /repos/them/widget", 200, nil, `{"full_name":"them/widget","fork":true,"parent":{"full_name":"acme/widget"},"permissions":{"pull":true}}`)
	env.github.answer("GET /repos/me/gone", 404, nil, `{"message":"Not Found"}`)
	if _, err := env.svc.Connect(context.Background(), 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestSetProjectFork(t *testing.T) {
	ctx := context.Background()
	env := forkEnv(t)

	for _, input := range []string{"me/widget", " https://github.com/me/widget.git ", "git@github.com:me/widget"} {
		env.projects.forks[1] = ""
		got, err := env.svc.SetProjectFork(ctx, 1, 1, input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if env.projects.forks[1] != "me/widget" {
			t.Fatalf("%q: kept %q", input, env.projects.forks[1])
		}
		if got.Status != RepoOK || got.Fork == nil || got.Fork.Path != "me/widget" || got.Fork.URL != "https://github.com/me/widget" || got.Fork.Problem != "" {
			t.Fatalf("%q: got %+v (%+v)", input, got, got.Fork)
		}
	}

	for input, want := range map[string]string{
		"me/other":                       "Devpad can't use me/other as the project's fork: it isn't a fork of acme/widget.",
		"them/widget":                    "Devpad can't use them/widget as the project's fork: your GitHub account me can't push to it.",
		"acme/widget":                    "Devpad can't use acme/widget as the project's fork: it's the upstream itself; leave the fork empty to push to the upstream.",
		"me/gone":                        "Devpad can't use me/gone as the project's fork: GitHub has no repository me/gone that your account can see.",
		"https://gitlab.com/me/widget":   "The fork must be on github.com, as the upstream is, not on gitlab.com.",
		"me/tools/widget":                "Enter the fork as owner/name, the way GitHub names it.",
		"widget":                         "Enter the fork as owner/name, the way GitHub names it.",
		"git@github.com:me/widget/extra": "Enter the fork as owner/name, the way GitHub names it.",
	} {
		_, err := env.svc.SetProjectFork(ctx, 1, 1, input)
		if !errors.Is(err, ErrInvalidFork) || err.Error() != want {
			t.Errorf("%q: got %v, want %q", input, err, want)
		}
	}
	if env.projects.forks[1] != "me/widget" {
		t.Fatalf("a refused fork replaced the one kept: %q", env.projects.forks[1])
	}

	// An empty one leaves the project with none.
	got, err := env.svc.SetProjectFork(ctx, 1, 1, "  ")
	if err != nil || env.projects.forks[1] != "" || got.Fork != nil {
		t.Fatalf("clearing: %+v, %v, kept %q", got, err, env.projects.forks[1])
	}

	if _, err := env.svc.SetProjectFork(ctx, 2, 1, "me/widget"); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("another user's project: %v", err)
	}
}

func TestProjectRepoReadsTheFork(t *testing.T) {
	ctx := context.Background()
	env := forkEnv(t)

	env.projects.forks[1] = "me/widget"
	got, err := env.svc.ProjectRepo(ctx, 1, 1)
	if err != nil || got.Fork == nil || got.Fork.Problem != "" || got.Fork.Path != "me/widget" {
		t.Fatalf("got %+v, %v", got.Fork, err)
	}

	// A fork deleted on the forge since shows, saying so.
	env.projects.forks[1] = "me/gone"
	got, err = env.svc.ProjectRepo(ctx, 1, 1)
	if err != nil || got.Status != RepoOK || got.Fork == nil || got.Fork.Path != "me/gone" || !strings.Contains(got.Fork.Problem, "no repository me/gone") {
		t.Fatalf("got %+v, %v", got.Fork, err)
	}
}

func TestCreateProjectFork(t *testing.T) {
	ctx := context.Background()

	t.Run("forks into the account and keeps it", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("POST /repos/acme/widget/forks", 202, nil, `{"full_name":"me/widget","fork":true,"parent":{"full_name":"acme/widget"}}`)
		got, err := env.svc.CreateProjectFork(ctx, 1, 1)
		if err != nil || got.Fork == nil || got.Fork.Path != "me/widget" || env.projects.forks[1] != "me/widget" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("an answer that isn't a fork of the upstream", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("POST /repos/acme/widget/forks", 202, nil, `{"full_name":"me/other","fork":false}`)
		if _, err := env.svc.CreateProjectFork(ctx, 1, 1); !errors.Is(err, ErrInvalidFork) || env.projects.forks[1] != "" {
			t.Fatalf("got %v, kept %q", err, env.projects.forks[1])
		}
	})

	t.Run("a fine-grained token is told why GitHub refuses", func(t *testing.T) {
		env := forkEnv(t)
		env.github.mux = http.NewServeMux()
		env.github.answer("GET /user", 200, nil, `{"login":"me"}`)
		env.github.answer("GET /repos/acme/widget", 200, nil, `{"full_name":"acme/widget","permissions":{"pull":true}}`)
		env.github.answer("POST /repos/acme/widget/forks", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
		if _, err := env.svc.Connect(ctx, 1, "github.com", "github_pat_x"); err != nil {
			t.Fatal(err)
		}
		_, err := env.svc.CreateProjectFork(ctx, 1, 1)
		if !errors.Is(err, ErrInvalidFork) || !strings.Contains(err.Error(), "Resource not accessible") || !strings.Contains(err.Error(), "classic token") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("no account for the forge", func(t *testing.T) {
		env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
		_, err := env.svc.CreateProjectFork(ctx, 1, 1)
		if !errors.Is(err, ErrInvalidFork) || !strings.Contains(err.Error(), "connect your GitHub account") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestPullRequestTarget(t *testing.T) {
	ctx := context.Background()
	env := forkEnv(t)

	// Read access and no fork: nowhere to push.
	got, err := env.svc.PullRequestTarget(ctx, 1, 1)
	if err != nil || got.Status != RepoNoPushAccess || !strings.Contains(got.Problem(), "set it, or create one") {
		t.Fatalf("no fork: %+v, %v", got, err)
	}

	env.projects.forks[1] = "me/widget"
	got, err = env.svc.PullRequestTarget(ctx, 1, 1)
	want := PullRequestTarget{
		Repo: "acme/widget", RepoURL: "https://github.com/acme/widget",
		HeadRepo: "me/widget", HeadRepoURL: "https://github.com/me/widget", ViaFork: true,
	}
	if err != nil || got.Status != RepoOK || got.Repo != want.Repo || got.RepoURL != want.RepoURL || got.HeadRepo != want.HeadRepo || got.HeadRepoURL != want.HeadRepoURL || !got.ViaFork {
		t.Fatalf("fork: %+v, %v", got, err)
	}

	env.projects.forks[1] = "them/widget"
	if got, err := env.svc.PullRequestTarget(ctx, 1, 1); err != nil || got.Status != RepoForkInvalid ||
		got.Problem() != "devpad can't push to the project's fork them/widget: your GitHub account me can't push to it; change it on the project's Project page" {
		t.Fatalf("someone else's fork: %+v, %v", got, err)
	}

	// Push access and no fork: the upstream itself.
	env.projects.forks[1] = ""
	env.github.mux = http.NewServeMux()
	env.github.answer("GET /repos/acme/widget", 200, nil, `{"full_name":"acme/widget","permissions":{"push":true}}`)
	if got, err := env.svc.PullRequestTarget(ctx, 1, 1); err != nil || got.Status != RepoOK || got.ViaFork || got.HeadRepo != "acme/widget" {
		t.Fatalf("direct: %+v, %v", got, err)
	}
}

func TestOpenPullRequest(t *testing.T) {
	ctx := context.Background()
	in := PullRequestInput{Fork: "me/widget", Branch: "task/7-fix", Base: "main", Title: " Fix it ", Body: "Fixes #7‮"}

	t.Run("opens it from the fork", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "me/widget"
		env.github.mux.HandleFunc("POST /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			// Trimmed, with the character that would reorder the text gone,
			// and maintainers let push to the user's own fork.
			if body["title"] != "Fix it" || body["body"] != "Fixes #7" || body["head"] != "me:task/7-fix" || body["maintainer_can_modify"] != true {
				t.Errorf("sent %v", body)
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"number":12}`))
		})
		got, err := env.svc.OpenPullRequest(ctx, 1, 1, in)
		if err != nil || got.Status != RepoOK || got.Number != 12 || got.URL != "https://github.com/acme/widget/pull/12" || got.HeadRepo != "me/widget" || got.Path != "acme/widget" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("an organization's fork doesn't ask to let maintainers push", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "team/widget"
		env.github.mux.HandleFunc("POST /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			if body := readBody(t, r); body["maintainer_can_modify"] != false {
				t.Errorf("sent %v", body)
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"number":13}`))
		})
		org := in
		org.Fork = "team/widget"
		if got, err := env.svc.OpenPullRequest(ctx, 1, 1, org); err != nil || got.Number != 13 {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("says which one is open already", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "me/widget"
		env.github.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed"}`)
		env.github.answer("GET /repos/acme/widget/pulls", 200, nil, `[{"number":9,"draft":true,"user":{"login":"Me"},"head":{"ref":"task/7-fix","repo":{"full_name":"me/widget"}},"base":{"ref":"main"}}]`)
		got, err := env.svc.OpenPullRequest(ctx, 1, 1, in)
		if err != nil || got.Status != RepoPullRequestExists || got.Existing == nil || got.Existing.URL != "https://github.com/acme/widget/pull/9" ||
			!strings.Contains(got.Problem(), "pull request #9 is open from task/7-fix") {
			t.Fatalf("got %+v, %v", got, err)
		}
		// It is the account's own, a draft, which the forge's answer says.
		if got.Path != "acme/widget" || got.Host != "github.com" || !got.Existing.Own || !got.Existing.Draft {
			t.Fatalf("got %+v of %+v", got.Existing, got)
		}
	})

	t.Run("one another account opened isn't the user's own", func(t *testing.T) {
		for _, author := range []string{`{"login":"them"}`, `{}`} {
			env := forkEnv(t)
			env.projects.forks[1] = "me/widget"
			env.github.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed"}`)
			env.github.answer("GET /repos/acme/widget/pulls", 200, nil, `[{"number":9,"user":`+author+`,"head":{"ref":"task/7-fix","repo":{"full_name":"me/widget"}},"base":{"ref":"main"}}]`)
			got, err := env.svc.OpenPullRequest(ctx, 1, 1, in)
			if err != nil || got.Status != RepoPullRequestExists || got.Existing == nil || got.Existing.Number != 9 || got.Existing.Own {
				t.Fatalf("%s: got %+v, %v", author, got, err)
			}
		}
	})

	t.Run("says why the forge refused", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "me/widget"
		env.github.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed","errors":[{"message":"No commits between main and me:task/7-fix"}]}`)
		env.github.answer("GET /repos/acme/widget/pulls", 200, nil, `[]`)
		got, err := env.svc.OpenPullRequest(ctx, 1, 1, in)
		if err != nil || got.Status != RepoRefused || got.Problem() != "GitHub refused: Validation Failed: No commits between main and me:task/7-fix" {
			t.Fatalf("got %+v (%s), %v", got, got.Problem(), err)
		}
	})

	t.Run("refuses what it won't send", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "me/widget"
		for _, bad := range []PullRequestInput{
			{Fork: "me/widget", Branch: "b", Base: "main", Title: "  "},
			{Fork: "me/widget", Branch: "b", Base: "main", Title: "two\nlines"},
			{Fork: "me/widget", Branch: "b", Base: "main", Title: strings.Repeat("x", MaxPullRequestTitleRunes+1)},
			{Fork: "me/widget", Branch: "b", Base: "main", Title: "t", Body: strings.Repeat("x", MaxPullRequestBodyRunes+1)},
			{Fork: "me/widget", Branch: "a b", Base: "main", Title: "t"},
		} {
			if _, err := env.svc.OpenPullRequest(ctx, 1, 1, bad); !errors.Is(err, ErrInvalidPullRequest) {
				t.Errorf("%+v: got %v", bad, err)
			}
		}
		if env.github.calls != 1 {
			t.Fatalf("called the forge %d times besides connecting", env.github.calls-1)
		}
	})

	t.Run("refuses a fork that changed meanwhile", func(t *testing.T) {
		env := forkEnv(t)
		env.projects.forks[1] = "me/other-fork"
		if _, err := env.svc.OpenPullRequest(ctx, 1, 1, in); !errors.Is(err, ErrForkChanged) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestForkHandlers(t *testing.T) {
	env := forkEnv(t)
	h := NewHandler(env.svc)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/projects/{id}/forge/fork", h.HandleSetProjectFork)
	mux.HandleFunc("POST /api/projects/{id}/forge/fork", h.HandleCreateProjectFork)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: 1}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("PUT", "/api/projects/1/forge/fork", `{"fork":"me/widget"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"fork":{"path":"me/widget"`) {
		t.Fatalf("set: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PUT", "/api/projects/1/forge/fork", `{"fork":"me/other"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "isn't a fork of acme/widget") {
		t.Fatalf("not a fork: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PUT", "/api/projects/2/forge/fork", `{"fork":"me/widget"}`); rec.Code != 404 {
		t.Fatalf("another's project: %d %s", rec.Code, rec.Body)
	}
	env.github.answer("POST /repos/acme/widget/forks", 202, nil, `{"full_name":"me/widget","fork":true,"parent":{"full_name":"acme/widget"}}`)
	if rec := do("POST", "/api/projects/1/forge/fork", `{}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"path":"me/widget"`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
}

// A project whose upstream is the user's fork moves to the fork's parent,
// written as the old upstream was, and keeps the old upstream as its fork;
// devpad refuses where the old upstream couldn't be the project's fork.
func TestUseParentAsUpstream(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{
		1: "git@github.com:me/widget.git",
		2: "https://github.com/me/widget",
		3: "git@github.com:acme/widget.git",
		4: "git@github.com:them/widget.git",
		5: "git@github.com:me/secret.git",
	})
	env.github.answer("GET /user", 200, map[string]string{"X-OAuth-Scopes": "public_repo"}, `{"login":"me"}`)
	env.github.answer("GET /repos/acme/widget", 200, nil, `{"full_name":"acme/widget","default_branch":"main","fork":false,"permissions":{"pull":true}}`)
	env.github.answer("GET /repos/me/widget", 200, nil, `{"full_name":"me/widget","fork":true,"parent":{"full_name":"acme/widget"},"permissions":{"admin":true,"push":true}}`)
	env.github.answer("GET /repos/them/widget", 200, nil, `{"full_name":"them/widget","fork":true,"parent":{"full_name":"acme/widget"},"permissions":{"pull":true}}`)
	env.github.answer("GET /repos/me/secret", 200, nil, `{"full_name":"me/secret","fork":true,"parent":{"full_name":"acme/secret"},"permissions":{"admin":true,"push":true}}`)
	env.github.answer("GET /repos/acme/secret", 404, nil, `{"message":"Not Found"}`)
	if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]string{1: "git@github.com:acme/widget.git", 2: "https://github.com/acme/widget"} {
		got, err := env.svc.UseParentAsUpstream(ctx, 1, id)
		if err != nil {
			t.Fatalf("project %d: %v", id, err)
		}
		if env.projects.upstreams[id] != want || env.projects.forks[id] != "me/widget" {
			t.Fatalf("project %d: upstream %q, fork %q", id, env.projects.upstreams[id], env.projects.forks[id])
		}
		if got.Status != RepoOK || got.Repo == nil || got.Repo.Path != "acme/widget" || got.Fork == nil || got.Fork.Path != "me/widget" || got.Fork.Problem != "" {
			t.Fatalf("project %d: got %+v", id, got)
		}
	}

	for id, want := range map[int64]string{
		3: "acme/widget isn't a fork of a repository your GitHub account can see, so there's nothing for it to contribute to.",
		4: "Devpad can't make them/widget the project's fork: your GitHub account me can't push to it.",
		5: "Your GitHub account can't see acme/secret, the repository me/secret is a fork of.",
	} {
		before := env.projects.upstreams[id]
		_, err := env.svc.UseParentAsUpstream(ctx, 1, id)
		if !errors.Is(err, ErrInvalidFork) || err.Error() != want {
			t.Errorf("project %d: got %v, want %q", id, err, want)
		}
		if env.projects.upstreams[id] != before || env.projects.forks[id] != "" {
			t.Errorf("project %d: a refused move changed it to %q, fork %q", id, env.projects.upstreams[id], env.projects.forks[id])
		}
	}

	if _, err := env.svc.UseParentAsUpstream(ctx, 2, 1); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("another user's project: %v", err)
	}
}
