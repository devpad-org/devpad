package forge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

// readBody decodes a request's JSON body for a test to look at.
func readBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	if got := r.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatalf("decoding the request: %v", err)
	}
	return body
}

func TestGitHubCreateFork(t *testing.T) {
	ctx := context.Background()

	t.Run("into the token's account", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /repos/acme/widget/forks", func(w http.ResponseWriter, r *http.Request) {
			// No organization: the token's own account.
			if body := readBody(t, r); len(body) != 0 {
				t.Errorf("sent %v", body)
			}
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"full_name":"me/widget","fork":true,"parent":{"full_name":"acme/widget"},"default_branch":"main","visibility":"public"}`))
		})
		fork, err := newForge(t, srv.host(KindGitHub)).CreateFork(ctx, "ghp_x", "acme/widget")
		if err != nil {
			t.Fatalf("CreateFork: %v", err)
		}
		if fork.Path != "me/widget" || !fork.Fork || fork.Parent != "acme/widget" {
			t.Fatalf("got %+v", fork)
		}
	})

	t.Run("a repository the token can't see", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /repos/acme/secret/forks", 404, nil, `{"message":"Not Found"}`)
		if _, err := newForge(t, srv.host(KindGitHub)).CreateFork(ctx, "ghp_x", "acme/secret"); !errors.Is(err, ErrRepoNotFound) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("an answer naming no repository", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /repos/acme/widget/forks", 202, nil, `{"full_name":"../etc"}`)
		if _, err := newForge(t, srv.host(KindGitHub)).CreateFork(ctx, "ghp_x", "acme/widget"); err == nil {
			t.Fatal("took a fork it couldn't read")
		}
	})
}

func TestGitHubOpenPullRequest(t *testing.T) {
	ctx := context.Background()
	spec := PullRequestSpec{HeadRepo: "me/widget", Branch: "task/7-fix", Base: "main", Title: "Fix it", Body: "Fixes #7", Draft: true, MaintainerEdits: true}

	t.Run("from a fork", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			want := map[string]any{"title": "Fix it", "body": "Fixes #7", "head": "me:task/7-fix", "base": "main", "draft": true, "maintainer_can_modify": true}
			for k, v := range want {
				if body[k] != v {
					t.Errorf("%s = %v, want %v", k, body[k], v)
				}
			}
			if _, ok := body["head_repo"]; ok {
				t.Error("named the head repository of a fork another account owns")
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"number":12,"draft":true,"html_url":"https://evil.example/"}`))
		})
		pr, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", spec)
		if err != nil {
			t.Fatalf("OpenPullRequest: %v", err)
		}
		if pr.Number != 12 || !pr.Draft {
			t.Fatalf("got %+v", pr)
		}
	})

	t.Run("from a fork the repository's owner owns", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			if body["head"] != "acme:task/7-fix" || body["head_repo"] != "widget-fork" {
				t.Errorf("head %v from %v", body["head"], body["head_repo"])
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"number":13}`))
		})
		in := spec
		in.HeadRepo = "acme/widget-fork"
		if _, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", in); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("from the repository itself", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			if body["head"] != "task/7-fix" {
				t.Errorf("head %v", body["head"])
			}
			if _, ok := body["maintainer_can_modify"]; ok {
				t.Error("asked to let maintainers edit a branch of their own repository")
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"number":14}`))
		})
		in := spec
		in.HeadRepo = "acme/widget"
		if pr, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", in); err != nil || pr.Number != 14 {
			t.Fatalf("got %+v, %v", pr, err)
		}
	})

	t.Run("one is open from the branch already", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed","errors":[{"resource":"PullRequest","code":"custom","message":"A pull request already exists for me:task/7-fix."}]}`)
		srv.mux.HandleFunc("GET /repos/acme/widget/pulls", func(w http.ResponseWriter, r *http.Request) {
			if q := r.URL.Query(); q.Get("head") != "me:task/7-fix" || q.Get("base") != "main" || q.Get("state") != "open" {
				t.Errorf("asked for %v", q)
			}
			// The same branch of another fork the account has is another
			// pull request, as is one whose fork is gone.
			w.Write([]byte(`[
				{"number":7,"head":{"ref":"task/7-fix","repo":null},"base":{"ref":"main"}},
				{"number":8,"head":{"ref":"task/7-fix","repo":{"full_name":"me/widget-old"}},"base":{"ref":"main"}},
				{"number":9,"draft":true,"user":{"login":"Me"},"head":{"ref":"task/7-fix","repo":{"full_name":"Me/Widget"}},"base":{"ref":"main"}}
			]`))
		})
		_, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", spec)
		var exists *PullRequestExistsError
		if !errors.As(err, &exists) || exists.Number != 9 || exists.Author != "Me" || !exists.Draft || !errors.Is(err, ErrPullRequestExists) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a pull request that isn't from the branch into the base isn't the one", func(t *testing.T) {
		for _, listed := range []string{
			// GitHub ignores a head it can't read and lists them all.
			`[{"number":3,"head":{"ref":"other","repo":{"full_name":"me/widget"}},"base":{"ref":"main"}}]`,
			`[{"number":4,"head":{"ref":"task/7-fix","repo":{"full_name":"me/widget"}},"base":{"ref":"release"}}]`,
			`[{"number":5}]`,
		} {
			srv := newFakeForge(t)
			srv.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed"}`)
			srv.answer("GET /repos/acme/widget/pulls", 200, nil, listed)
			_, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", spec)
			var apiErr *APIError
			if errors.Is(err, ErrPullRequestExists) || !errors.As(err, &apiErr) || apiErr.Status != 422 {
				t.Errorf("%s: got %v", listed, err)
			}
		}
	})

	t.Run("refused for another reason", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /repos/acme/widget/pulls", 422, nil, `{"message":"Validation Failed","errors":[{"resource":"PullRequest","code":"custom","message":"No commits between main and me:task/7-fix"}]}`)
		srv.answer("GET /repos/acme/widget/pulls", 200, nil, `[]`)
		_, err := newForge(t, srv.host(KindGitHub)).OpenPullRequest(ctx, "ghp_x", "acme/widget", spec)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 422 || apiErr.Message != "Validation Failed: No commits between main and me:task/7-fix" {
			t.Fatalf("got %v", err)
		}
	})
}

func TestGitLabCreateFork(t *testing.T) {
	ctx := context.Background()

	t.Run("into the token's account", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /api/v4/projects/{id}/fork", func(w http.ResponseWriter, r *http.Request) {
			if got := r.PathValue("id"); got != "acme/platform/widget" {
				t.Errorf("forked %q", got)
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":7,"path_with_namespace":"me/widget","visibility":"public"}`))
		})
		fork, err := newForge(t, srv.host(KindGitLab)).CreateFork(ctx, "glpat-x", "acme/platform/widget")
		if err != nil {
			t.Fatalf("CreateFork: %v", err)
		}
		if fork.Path != "me/widget" || !fork.Fork || fork.Parent != "acme/platform/widget" {
			t.Fatalf("got %+v", fork)
		}
	})

	t.Run("the account has one already", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /api/v4/projects/{id}/fork", 409, nil, `{"message":{"name":["has already been taken"],"path":["has already been taken"]}}`)
		srv.mux.HandleFunc("GET /api/v4/projects/{id}/forks", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("owned") != "true" {
				t.Errorf("listed forks %v", r.URL.Query())
			}
			w.Write([]byte(`[{"id":7,"path_with_namespace":"me/widget"}]`))
		})
		fork, err := newForge(t, srv.host(KindGitLab)).CreateFork(ctx, "glpat-x", "acme/widget")
		if err != nil || fork.Path != "me/widget" || fork.Parent != "acme/widget" {
			t.Fatalf("got %+v, %v", fork, err)
		}
	})

	t.Run("a name taken by a project that isn't a fork", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("POST /api/v4/projects/{id}/fork", 409, nil, `{"message":{"name":["has already been taken"]}}`)
		srv.answer("GET /api/v4/projects/{id}/forks", 200, nil, `[]`)
		_, err := newForge(t, srv.host(KindGitLab)).CreateFork(ctx, "glpat-x", "acme/widget")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Message != "name has already been taken" {
			t.Fatalf("got %v", err)
		}
	})
}

func TestGitLabOpenPullRequest(t *testing.T) {
	ctx := context.Background()
	spec := PullRequestSpec{HeadRepo: "me/widget", Branch: "task/7-fix", Base: "main", Title: "Fix it", Body: "Closes #7", Draft: true, MaintainerEdits: true}
	projects := func(srv *fakeForge) {
		srv.mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
			switch r.PathValue("id") {
			case "acme/widget":
				w.Write([]byte(`{"id":42,"path_with_namespace":"acme/widget"}`))
			case "me/widget":
				w.Write([]byte(`{"id":7,"path_with_namespace":"me/widget"}`))
			default:
				http.NotFound(w, r)
			}
		})
	}

	t.Run("from a fork", func(t *testing.T) {
		srv := newFakeForge(t)
		projects(srv)
		srv.mux.HandleFunc("POST /api/v4/projects/{id}/merge_requests", func(w http.ResponseWriter, r *http.Request) {
			if got := r.PathValue("id"); got != "me/widget" {
				t.Errorf("opened on %q, want the fork", got)
			}
			body := readBody(t, r)
			want := map[string]any{
				"source_branch": "task/7-fix", "target_branch": "main", "title": "Draft: Fix it", "description": "Closes #7",
				"target_project_id": float64(42), "allow_collaboration": true, "remove_source_branch": false,
			}
			for k, v := range want {
				if body[k] != v {
					t.Errorf("%s = %v, want %v", k, body[k], v)
				}
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"iid":3,"draft":true,"web_url":"https://evil.example/"}`))
		})
		pr, err := newForge(t, srv.host(KindGitLab)).OpenPullRequest(ctx, "glpat-x", "acme/widget", spec)
		if err != nil || pr.Number != 3 || !pr.Draft {
			t.Fatalf("got %+v, %v", pr, err)
		}
	})

	t.Run("from the project itself", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("POST /api/v4/projects/{id}/merge_requests", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			if _, ok := body["target_project_id"]; ok {
				t.Error("named a target project for a merge request within one")
			}
			if body["title"] != "Fix it" {
				t.Errorf("title %v", body["title"])
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"iid":4}`))
		})
		in := spec
		in.HeadRepo, in.Draft = "acme/widget", false
		if pr, err := newForge(t, srv.host(KindGitLab)).OpenPullRequest(ctx, "glpat-x", "acme/widget", in); err != nil || pr.Number != 4 {
			t.Fatalf("got %+v, %v", pr, err)
		}
	})

	t.Run("one is open from the branch already", func(t *testing.T) {
		srv := newFakeForge(t)
		projects(srv)
		srv.answer("POST /api/v4/projects/{id}/merge_requests", 409, nil, `{"message":["Another open merge request already exists for this source branch: !2"]}`)
		srv.mux.HandleFunc("GET /api/v4/projects/{id}/merge_requests", func(w http.ResponseWriter, r *http.Request) {
			if q := r.URL.Query(); r.PathValue("id") != "acme/widget" || q.Get("source_branch") != "task/7-fix" || q.Get("target_branch") != "main" || q.Get("state") != "opened" {
				t.Errorf("listed %s %v", r.PathValue("id"), r.URL.Query())
			}
			// The same branch name, from another fork, is someone else's.
			w.Write([]byte(`[
				{"iid":1,"source_project_id":99,"source_branch":"task/7-fix","target_branch":"main","author":{"username":"them"}},
				{"iid":2,"source_project_id":7,"source_branch":"task/7-fix","target_branch":"main","work_in_progress":true,"author":{"username":"me"}}
			]`))
		})
		_, err := newForge(t, srv.host(KindGitLab)).OpenPullRequest(ctx, "glpat-x", "acme/widget", spec)
		var exists *PullRequestExistsError
		if !errors.As(err, &exists) || exists.Number != 2 || exists.Author != "me" || !exists.Draft {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a merge request into another branch isn't the one", func(t *testing.T) {
		srv := newFakeForge(t)
		projects(srv)
		srv.answer("POST /api/v4/projects/{id}/merge_requests", 409, nil, `{"message":["Another open merge request already exists for this source branch: !2"]}`)
		srv.answer("GET /api/v4/projects/{id}/merge_requests", 200, nil, `[{"iid":2,"source_project_id":7,"source_branch":"task/7-fix","target_branch":"release"}]`)
		_, err := newForge(t, srv.host(KindGitLab)).OpenPullRequest(ctx, "glpat-x", "acme/widget", spec)
		var apiErr *APIError
		if errors.Is(err, ErrPullRequestExists) || !errors.As(err, &apiErr) || apiErr.Status != 409 {
			t.Fatalf("got %v", err)
		}
	})
}

func TestErrorMessage(t *testing.T) {
	for body, want := range map[string]string{
		`{"message":"Bad credentials"}`: "Bad credentials",
		`{"message":["Another open merge request already exists for this source branch: !2"]}`:                         "Another open merge request already exists for this source branch: !2",
		`{"message":{"path":["has already been taken"],"name":["has already been taken","is too short"]}}`:             "name has already been taken: name is too short: path has already been taken",
		`{"message":"Validation Failed","errors":[{"message":"No commits between main and me:x"},{"code":"missing"}]}`: "Validation Failed: No commits between main and me:x",
		`{"message":"Validation Failed","errors":[{"resource":"PullRequest","field":"base","code":"invalid"}]}`:        "Validation Failed: base invalid",
		`{"error":"insufficient_scope","error_description":"Needs more"}`:                                              "Needs more",
		`not json`: "",
	} {
		if got := errorMessage([]byte(body)); got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}

func TestPushURLAndSameRepository(t *testing.T) {
	for _, tt := range []struct {
		upstream, fork, want string
		err                  bool
	}{
		{"https://github.com/acme/widget.git", "me/widget", "git@github.com:me/widget.git", false},
		{"git@gitlab.com:acme/platform/widget.git", "me/tools/widget", "git@gitlab.com:me/tools/widget.git", false},
		{"ssh://git@ssh.github.com:443/acme/widget.git", "me/widget", "git@github.com:me/widget.git", false},
		{"git@git.example.com:acme/widget.git", "me/widget", "", true},
		{"https://github.com/acme/widget.git", "../widget", "", true},
		{"https://github.com/acme/widget.git", "-oProxyCommand=x/y", "", true},
	} {
		got, err := PushURL(tt.upstream, tt.fork)
		if got != tt.want || (err != nil) != tt.err {
			t.Errorf("PushURL(%q, %q) = %q, %v", tt.upstream, tt.fork, got, err)
		}
	}

	same := [][2]string{
		{"git@github.com:acme/widget.git", "https://github.com/Acme/Widget"},
		{"/srv/git/x.git", "/srv/git/x.git"},
	}
	for _, p := range same {
		if !SameRepository(p[0], p[1]) {
			t.Errorf("%q and %q should be the same repository", p[0], p[1])
		}
	}
	differ := [][2]string{
		{"git@github.com:acme/widget.git", "git@github.com:acme/gadget.git"},
		{"git@github.com:acme/widget.git", "git@gitlab.com:acme/widget.git"},
		{"git@github.com:acme/widget.git", ""},
		{"/srv/git/x.git", "/srv/git/y.git"},
	}
	for _, p := range differ {
		if SameRepository(p[0], p[1]) {
			t.Errorf("%q and %q should differ", p[0], p[1])
		}
	}
}
