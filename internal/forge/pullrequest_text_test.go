package forge

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestGitHubPullRequestText(t *testing.T) {
	ctx := context.Background()

	t.Run("reads the title and description", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"title":"Fix  it\u0007","body":"Fixes #7\r\n‮More","draft":true}`)
		got, err := newForge(t, srv.host(KindGitHub)).PullRequestText(ctx, "ghp_x", "acme/widget", 12)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "Fix it" || got.Body != "Fixes #7\nMore" || !got.Draft || got.BodyCut {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("no description", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"title":"Fix it","body":null}`)
		if got, err := newForge(t, srv.host(KindGitHub)).PullRequestText(ctx, "ghp_x", "acme/widget", 12); err != nil || got.Body != "" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("another pull request's answer", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":13,"title":"Other"}`)
		if _, err := newForge(t, srv.host(KindGitHub)).PullRequestText(ctx, "ghp_x", "acme/widget", 12); !errors.Is(err, ErrPullRequestNotFound) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("one the token can't see", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 404, nil, `{"message":"Not Found"}`)
		if _, err := newForge(t, srv.host(KindGitHub)).PullRequestText(ctx, "ghp_x", "acme/widget", 12); !errors.Is(err, ErrPullRequestNotFound) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestGitHubEditPullRequest(t *testing.T) {
	ctx := context.Background()

	t.Run("sends the title and description", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("PATCH /repos/acme/widget/pulls/12", func(w http.ResponseWriter, r *http.Request) {
			body := readBody(t, r)
			if len(body) != 2 || body["title"] != "Fix it" || body["body"] != "Fixes #7" {
				t.Errorf("sent %v", body)
			}
			w.Write([]byte(`{"number":12}`))
		})
		// GitHub keeps a draft by its own flag, which an edit of the text
		// leaves alone, so devpad sends nothing else.
		if err := newForge(t, srv.host(KindGitHub)).EditPullRequest(ctx, "ghp_x", "acme/widget", 12, PullRequestEdit{Title: "Fix it", Body: "Fixes #7"}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("refused", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("PATCH /repos/acme/widget/pulls/12", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
		var apiErr *APIError
		if err := newForge(t, srv.host(KindGitHub)).EditPullRequest(ctx, "ghp_x", "acme/widget", 12, PullRequestEdit{Title: "Fix it"}); !errors.As(err, &apiErr) || apiErr.Status != 403 {
			t.Fatalf("got %v", err)
		}
	})
}

func TestGitLabPullRequestText(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	srv.answer("GET /api/v4/projects/acme%2Ftools%2Fwidget/merge_requests/4", 200, nil, `{"iid":4,"title":"[Draft] Fix it","description":"Fixes #7","draft":true}`)
	srv.answer("GET /api/v4/projects/acme%2Ftools%2Fwidget/merge_requests/5", 200, nil, `{"iid":5,"title":"Draft: not a mark here","description":""}`)
	f := newForge(t, srv.host(KindGitLab))

	got, err := f.PullRequestText(ctx, "glpat", "acme/tools/widget", 4)
	if err != nil || got.Title != "Fix it" || got.Body != "Fixes #7" || !got.Draft {
		t.Fatalf("a draft: %+v, %v", got, err)
	}
	// A title that only starts like a draft's is kept whole where the merge
	// request isn't one.
	if got, err := f.PullRequestText(ctx, "glpat", "acme/tools/widget", 5); err != nil || got.Title != "Draft: not a mark here" || got.Draft {
		t.Fatalf("not a draft: %+v, %v", got, err)
	}
}

func TestGitLabEditPullRequest(t *testing.T) {
	ctx := context.Background()
	const mrPath = "/api/v4/projects/acme%2Fwidget/merge_requests/4"
	for name, tt := range map[string]struct {
		now   string
		edit  PullRequestEdit
		title string
	}{
		"a draft keeps its mark":          {`{"iid":4,"title":"Draft: Old","draft":true}`, PullRequestEdit{Title: "Fix it", Body: "Fixes #7"}, "Draft: Fix it"},
		"one mark, not two":               {`{"iid":4,"title":"Draft: Old","draft":true}`, PullRequestEdit{Title: "draft: Fix it", Body: "Fixes #7"}, "Draft: Fix it"},
		"one ready for review stays so":   {`{"iid":4,"title":"Old"}`, PullRequestEdit{Title: "Fix it", Body: "Fixes #7"}, "Fix it"},
		"a mark typed doesn't make draft": {`{"iid":4,"title":"Old"}`, PullRequestEdit{Title: "[Draft] Fix it", Body: "Fixes #7"}, "Fix it"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newFakeForge(t)
			srv.answer("GET "+mrPath, 200, nil, tt.now)
			srv.mux.HandleFunc("PUT "+mrPath, func(w http.ResponseWriter, r *http.Request) {
				body := readBody(t, r)
				if body["title"] != tt.title || body["description"] != "Fixes #7" {
					t.Errorf("sent %v", body)
				}
				w.Write([]byte(`{"iid":4}`))
			})
			if err := newForge(t, srv.host(KindGitLab)).EditPullRequest(ctx, "glpat", "acme/widget", 4, tt.edit); err != nil {
				t.Fatal(err)
			}
		})
	}

	t.Run("one gone", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET "+mrPath, 404, nil, `{"message":"404 Not found"}`)
		if err := newForge(t, srv.host(KindGitLab)).EditPullRequest(ctx, "glpat", "acme/widget", 4, PullRequestEdit{Title: "Fix it"}); !errors.Is(err, ErrPullRequestNotFound) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestPullRequestTextAndEdit(t *testing.T) {
	ctx := context.Background()

	t.Run("reads with the user's token", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"title":"Fix it","body":"Fixes #7"}`)
		got, err := env.svc.PullRequestText(ctx, 1, "github.com", "acme/widget", 12)
		if err != nil || got.Status != RepoOK || got.Text == nil || got.Text.Title != "Fix it" {
			t.Fatalf("got %+v, %v", got, err)
		}
		// Without a token, it says so.
		if got, err := env.svc.PullRequestText(ctx, 2, "github.com", "acme/widget", 12); err != nil || got.Status != RepoNotConnected || got.Text != nil {
			t.Fatalf("another user: %+v, %v", got, err)
		}
	})

	t.Run("edits it, sending clean text", func(t *testing.T) {
		env := forkEnv(t)
		env.github.mux.HandleFunc("PATCH /repos/acme/widget/pulls/12", func(w http.ResponseWriter, r *http.Request) {
			if body := readBody(t, r); body["title"] != "Fix it" || body["body"] != "Fixes #7" {
				t.Errorf("sent %v", body)
			}
			w.Write([]byte(`{"number":12}`))
		})
		got, err := env.svc.EditPullRequest(ctx, 1, "github.com", "acme/widget", 12, PullRequestEdit{Title: " Fix it ", Body: "Fixes #7‮"})
		if err != nil || got.Status != RepoOK {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("text devpad won't send", func(t *testing.T) {
		env := forkEnv(t)
		for _, edit := range []PullRequestEdit{{Title: " "}, {Title: strings.Repeat("x", MaxPullRequestTitleRunes+1)}, {Title: "a\nb"}} {
			if _, err := env.svc.EditPullRequest(ctx, 1, "github.com", "acme/widget", 12, edit); !errors.Is(err, ErrInvalidPullRequest) {
				t.Errorf("%q: got %v", edit.Title, err)
			}
		}
	})

	t.Run("the forge refusing says why", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("PATCH /repos/acme/widget/pulls/12", 422, nil, `{"message":"Validation Failed","errors":[{"message":"title is too long"}]}`)
		got, err := env.svc.EditPullRequest(ctx, 1, "github.com", "acme/widget", 12, PullRequestEdit{Title: "Fix it"})
		if err != nil || got.Status != RepoRefused || !strings.Contains(got.Problem(), "title is too long") {
			t.Fatalf("got %+v (%s), %v", got, got.Problem(), err)
		}
	})

	t.Run("a pull request gone", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("PATCH /repos/acme/widget/pulls/12", 404, nil, `{"message":"Not Found"}`)
		got, err := env.svc.EditPullRequest(ctx, 1, "github.com", "acme/widget", 12, PullRequestEdit{Title: "Fix it"})
		if err != nil || got.Status != RepoPullRequestNotFound {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}
