package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/auth"
)

// gitHubIssueJSON is an issue as GitHub's API gives it, with the fields
// devpad reads.
func gitHubIssueJSON(number int, title string, extra string) string {
	return `{"number":` + itoa(number) + `,"title":` + quote(title) + `,"state":"open",
		"user":{"login":"alice"},"labels":[{"name":"bug"}],"comments":3,
		"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-02T10:00:00Z",
		"repository_url":"https://api.github.com/repos/acme/widget"` + extra + `}`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestGitHubIssues(t *testing.T) {
	ctx := context.Background()

	t.Run("lists open issues and leaves out pull requests", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /repos/acme/widget/issues", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("state") != "open" || q.Get("per_page") != "30" || q.Get("page") != "2" || q.Get("labels") != "good first issue" {
				t.Errorf("query %q", r.URL.RawQuery)
			}
			w.Header().Set("Link", `<https://api.github.com/repositories/1/issues?page=1>; rel="prev", <https://api.github.com/repositories/1/issues?page=2>; rel="last"`)
			w.Write([]byte(`[` +
				gitHubIssueJSON(12, "Crash on\nstart\u202e", `,"body":"long text"`) + `,` +
				gitHubIssueJSON(11, "A pull request", `,"pull_request":{"url":"x"}`) + `,` +
				`{"number":10,"title":"By a bot","state":"open","user":{"login":"dependabot[bot]"},"labels":[{"name":"<b>x</b>"}],"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"},` +
				`{"number":9,"title":"Unreadable author","state":"open","user":{"login":"a b"},"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"}` +
				`]`))
		})
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Label: "good first issue", Page: 2})
		if err != nil {
			t.Fatalf("Issues: %v", err)
		}
		if page.Next != 0 || len(page.Issues) != 3 || srv.calls != 1 {
			t.Fatalf("got %+v after %d calls", page, srv.calls)
		}
		first := page.Issues[0]
		if first.Number != 12 || first.Title != "Crash on start" || first.Body != "" || first.Author != "alice" ||
			first.State != IssueOpen || first.Comments != 3 || strings.Join(first.Labels, ",") != "bug" ||
			!first.UpdatedAt.Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)) {
			t.Errorf("first: %+v", first)
		}
		if page.Issues[1].Number != 10 || page.Issues[1].Author != "dependabot[bot]" || page.Issues[1].Labels[0] != "<b>x</b>" {
			t.Errorf("bot's: %+v", page.Issues[1])
		}
		if page.Issues[2].Author != "" {
			t.Errorf("an author devpad can't read: %+v", page.Issues[2])
		}
	})

	t.Run("the last page", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/issues", 200, map[string]string{"Link": `<https://x/?page=1>; rel="first", <https://x/?page=1>; rel="prev"`}, `[]`)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Page: 2})
		if err != nil || page.Next != 0 || page.Issues == nil || len(page.Issues) != 0 {
			t.Fatalf("got %+v, %v", page, err)
		}
	})

	// listPages serves GitHub's issue list from pages, each a list of
	// issues and pull requests by number (a negative number is a pull
	// request), saying another follows while there is one.
	listPages := func(t *testing.T, srv *fakeForge, pages map[int][]int, last int) {
		srv.mux.HandleFunc("GET /repos/acme/widget/issues", func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if n < last {
				w.Header().Set("Link", `<https://api.github.com/repositories/1/issues?page=`+itoa(n+1)+`>; rel="next"`)
			}
			items := []string{}
			for _, number := range pages[n] {
				if number < 0 {
					items = append(items, gitHubIssueJSON(-number, "PR", `,"pull_request":{"url":"x"}`))
				} else {
					items = append(items, gitHubIssueJSON(number, "Issue", ""))
				}
			}
			w.Write([]byte("[" + strings.Join(items, ",") + "]"))
		})
	}
	numbers := func(page IssuePage) []int64 {
		out := []int64{}
		for _, i := range page.Issues {
			out = append(out, i.Number)
		}
		return out
	}

	t.Run("reads past pages of pull requests", func(t *testing.T) {
		srv := newFakeForge(t)
		prs := make([]int, issuePageSize)
		for i := range prs {
			prs[i] = -(100 + i)
		}
		// An issue opened between the reads of pages 2 and 3 moves #19
		// from the one to the other.
		listPages(t, srv, map[int][]int{1: prs, 2: {-60, 20, 19}, 3: {19, 18}}, 3)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Page: 1})
		if err != nil || fmt.Sprint(numbers(page)) != "[20 19 18]" || page.Next != 0 || srv.calls != 3 {
			t.Fatalf("got %v, next %d, %v after %d calls", numbers(page), page.Next, err, srv.calls)
		}
	})

	t.Run("stops with a page's worth of issues", func(t *testing.T) {
		srv := newFakeForge(t)
		full := make([]int, issuePageSize)
		for i := range full {
			full[i] = 200 - i
		}
		listPages(t, srv, map[int][]int{3: full}, 9)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Page: 3})
		if err != nil || len(page.Issues) != issuePageSize || page.Next != 4 || srv.calls != 1 {
			t.Fatalf("got %d issues, next %d, %v after %d calls", len(page.Issues), page.Next, err, srv.calls)
		}
	})

	t.Run("stops after reading its pages of GitHub's", func(t *testing.T) {
		srv := newFakeForge(t)
		listPages(t, srv, map[int][]int{4: {-1}, 5: {-2}, 6: {-3}, 7: {-4}, 8: {-5}, 9: {7}}, 20)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Page: 4})
		if err != nil || len(page.Issues) != 0 || page.Next != 4+gitHubListPages || srv.calls != gitHubListPages {
			t.Fatalf("got %v, next %d, %v after %d calls", numbers(page), page.Next, err, srv.calls)
		}
	})

	t.Run("asks for no page past the last devpad reads", func(t *testing.T) {
		srv := newFakeForge(t)
		listPages(t, srv, map[int][]int{maxIssuePage: {-1}}, maxIssuePage+5)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Page: maxIssuePage})
		if err != nil || page.Next != 0 || srv.calls != 1 {
			t.Fatalf("got next %d, %v after %d calls", page.Next, err, srv.calls)
		}
	})

	t.Run("a search goes to the search API, every word quoted", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /search/issues", func(w http.ResponseWriter, r *http.Request) {
			want := `repo:acme/widget is:issue is:open label:"needs triage" "crash" "repo:evil/x"`
			if got := r.URL.Query().Get("q"); got != want {
				t.Errorf("q = %q, want %q", got, want)
			}
			if r.URL.Query().Get("sort") != "" {
				t.Error("a text search is sorted by best match")
			}
			w.Write([]byte(`{"total_count":31,"items":[` +
				gitHubIssueJSON(12, "Crash", "") + `,` +
				`{"number":5,"title":"Elsewhere","state":"open","repository_url":"https://api.github.com/repos/evil/x","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"}` +
				`]}`))
		})
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Search: `crash "repo:evil/x"`, Label: "needs triage", Page: 1})
		if err != nil {
			t.Fatalf("Issues: %v", err)
		}
		if len(page.Issues) != 1 || page.Issues[0].Number != 12 || page.Next != 2 {
			t.Fatalf("got %+v", page)
		}
	})

	t.Run("a label with a comma goes to the search API", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /search/issues", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("q") != `repo:acme/widget is:issue is:open label:"a,b"` || q.Get("sort") != "created" || q.Get("order") != "desc" {
				t.Errorf("query %q", r.URL.RawQuery)
			}
			w.Write([]byte(`{"total_count":30,"items":[]}`))
		})
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Label: "a,b", Page: 1})
		if err != nil || page.Next != 0 {
			t.Fatalf("got %+v, %v", page, err)
		}
	})

	t.Run("search stops at what GitHub gives", func(t *testing.T) {
		srv := newFakeForge(t)
		page, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", IssueQuery{Search: "x", Page: 35})
		if err != nil || len(page.Issues) != 0 || page.Next != 0 || srv.calls != 0 {
			t.Fatalf("got %+v, %v after %d calls", page, err, srv.calls)
		}
	})

	for _, tt := range []struct {
		name    string
		pattern string
		status  int
		q       IssueQuery
		want    error
	}{
		{"no such repository", "GET /repos/acme/widget/issues", 404, IssueQuery{Page: 1}, ErrRepoNotFound},
		{"issues turned off", "GET /repos/acme/widget/issues", 410, IssueQuery{Page: 1}, ErrIssuesDisabled},
		{"search can't see the repository", "GET /search/issues", 422, IssueQuery{Search: "x", Page: 1}, ErrRepoNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeForge(t)
			srv.answer(tt.pattern, tt.status, nil, `{"message":"no"}`)
			if _, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "acme/widget", tt.q); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("a path GitHub can't have", func(t *testing.T) {
		srv := newFakeForge(t)
		if _, err := newForge(t, srv.host(KindGitHub)).Issues(ctx, "tok", "a/b/c", IssueQuery{Page: 1}); !errors.Is(err, ErrRepoNotFound) || srv.calls != 0 {
			t.Fatalf("got %v after %d calls", err, srv.calls)
		}
	})
}

func TestGitHubIssue(t *testing.T) {
	ctx := context.Background()

	t.Run("reads one, its body cleaned", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/issues/12", 200, map[string]string{"ETag": `W/"abc"`},
			gitHubIssueJSON(12, "Crash", `,"body":"Steps:\r\n1. open\u0007 it\r\n\u202eevil"`))
		issue, etag, err := newForge(t, srv.host(KindGitHub)).Issue(ctx, "tok", "acme/widget", 12, "")
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if issue.Body != "Steps:\n1. open it\nevil" || issue.BodyCut || etag != `W/"abc"` {
			t.Fatalf("got %q, cut %v, etag %q", issue.Body, issue.BodyCut, etag)
		}
	})

	t.Run("asks whether it changed", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /repos/acme/widget/issues/12", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("If-None-Match") != `W/"abc"` {
				t.Errorf("If-None-Match %q", r.Header.Get("If-None-Match"))
			}
			w.WriteHeader(http.StatusNotModified)
		})
		_, etag, err := newForge(t, srv.host(KindGitHub)).Issue(ctx, "tok", "acme/widget", 12, `W/"abc"`)
		if !errors.Is(err, errNotModified) || etag != `W/"abc"` {
			t.Fatalf("got %v, %q", err, etag)
		}
	})

	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"no such issue", 404, `{"message":"Not Found"}`},
		{"deleted", 410, `{"message":"This issue was deleted"}`},
		{"a pull request", 200, gitHubIssueJSON(12, "PR", `,"pull_request":{"url":"x"}`)},
		{"transferred elsewhere", 200, gitHubIssueJSON(40, "Moved", "")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeForge(t)
			srv.answer("GET /repos/acme/widget/issues/12", tt.status, nil, tt.body)
			if _, _, err := newForge(t, srv.host(KindGitHub)).Issue(ctx, "tok", "acme/widget", 12, ""); !errors.Is(err, ErrIssueNotFound) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestGitLabIssues(t *testing.T) {
	ctx := context.Background()
	issueJSON := func(iid int, extra string) string {
		return `{"iid":` + itoa(iid) + `,"id":99` + itoa(iid) + `,"title":"Slow","state":"opened","author":{"username":"bob"},
			"labels":["perf"],"user_notes_count":2,"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"` + extra + `}`
	}

	t.Run("lists open issues", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.mux.HandleFunc("GET /api/v4/projects/{id}/issues", func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.EscapedPath(); got != "/api/v4/projects/group%2Fsub%2Fapp/issues" {
				t.Errorf("path %q", got)
			}
			q := r.URL.Query()
			if q.Get("state") != "opened" || q.Get("search") != "slow query" || q.Get("labels") != "perf" || q.Get("page") != "1" || q.Get("per_page") != "30" {
				t.Errorf("query %q", r.URL.RawQuery)
			}
			w.Header().Set("X-Next-Page", "2")
			w.Write([]byte(`[` + issueJSON(7, `,"description":"text","confidential":true`) + `]`))
		})
		page, err := newForge(t, srv.host(KindGitLab)).Issues(ctx, "tok", "group/sub/app", IssueQuery{Search: "slow query", Label: "perf", Page: 1})
		if err != nil {
			t.Fatalf("Issues: %v", err)
		}
		if page.Next != 2 || len(page.Issues) != 1 {
			t.Fatalf("got %+v", page)
		}
		got := page.Issues[0]
		if got.Number != 7 || got.Author != "bob" || got.Comments != 2 || !got.Confidential || got.Body != "" || got.State != IssueOpen {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("the last page", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}/issues", 200, map[string]string{"X-Next-Page": ""}, `[]`)
		page, err := newForge(t, srv.host(KindGitLab)).Issues(ctx, "tok", "group/app", IssueQuery{Page: 1})
		if err != nil || page.Next != 0 {
			t.Fatalf("got %+v, %v", page, err)
		}
	})

	t.Run("no such project", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}/issues", 404, nil, `{"message":"404 Project Not Found"}`)
		if _, err := newForge(t, srv.host(KindGitLab)).Issues(ctx, "tok", "group/app", IssueQuery{Page: 1}); !errors.Is(err, ErrRepoNotFound) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("reads one", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}/issues/{iid}", 200, map[string]string{"ETag": `W/"e1"`}, issueJSON(7, `,"state":"closed","description":"It's slow."`))
		issue, etag, err := newForge(t, srv.host(KindGitLab)).Issue(ctx, "tok", "group/app", 7, "")
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if issue.State != IssueClosed || issue.Body != "It's slow." || etag != `W/"e1"` {
			t.Fatalf("got %+v, %q", issue, etag)
		}
	})

	t.Run("an issue that isn't there", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /api/v4/projects/{id}/issues/{iid}", 404, nil, `{"message":"404 Not found"}`)
		if _, _, err := newForge(t, srv.host(KindGitLab)).Issue(ctx, "tok", "group/app", 7, ""); !errors.Is(err, ErrIssueNotFound) {
			t.Fatalf("got %v", err)
		}
		srv.mux = http.NewServeMux()
		srv.answer("GET /api/v4/projects/{id}/issues/{iid}", 200, nil, issueJSON(8, ""))
		if _, _, err := newForge(t, srv.host(KindGitLab)).Issue(ctx, "tok", "group/app", 7, ""); !errors.Is(err, ErrIssueNotFound) {
			t.Fatalf("another number: %v", err)
		}
	})
}

func TestCleanBody(t *testing.T) {
	if got, cut := cleanBody("a\r\nb\rc\x00\u200bd\te", 100); got != "a\nb\ncd\te" || cut {
		t.Errorf("got %q, %v", got, cut)
	}
	long := strings.Repeat("word ", 30)
	got, cut := cleanBody(long, 23)
	if got != "word word word word" || !cut {
		t.Errorf("cut: %q, %v", got, cut)
	}
	if got, cut := cleanBody("exactly", 7); got != "exactly" || cut {
		t.Errorf("at the limit: %q, %v", got, cut)
	}
}

func TestHasNextPage(t *testing.T) {
	for header, want := range map[string]bool{
		``:                                false,
		`<https://x/?page=2>; rel="next"`: true,
		`<https://x/?page=1>; rel="prev", <https://x/?page=3>; rel=next`: true,
		`<https://x/?page=1>; rel="prev"`:                                false,
	} {
		h := http.Header{}
		h.Set("Link", header)
		if got := hasNextPage(h); got != want {
			t.Errorf("%q: got %v", header, got)
		}
	}
}

// connectGitHub saves a token for user 1 on github.com.
func connectGitHub(t *testing.T, env *testEnv) {
	t.Helper()
	env.github.answer("GET /user", 200, nil, `{"login":"me"}`)
	if _, err := env.svc.Connect(context.Background(), 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}
}

func TestProjectIssues(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git", 2: "", 3: "git@gitlab.com:group/app.git"})

	if got, err := env.svc.ProjectIssues(ctx, 1, 2, IssueQuery{}); err != nil || got.Status != RepoNoUpstream || got.Issues == nil {
		t.Fatalf("no upstream: %+v, %v", got, err)
	}
	if got, err := env.svc.ProjectIssues(ctx, 1, 1, IssueQuery{}); err != nil || got.Status != RepoNotConnected || got.Problem() == "" {
		t.Fatalf("not connected: %+v, %v", got, err)
	}
	if _, err := env.svc.ProjectIssues(ctx, 1, 9, IssueQuery{}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("missing project: %v", err)
	}

	connectGitHub(t, env)
	env.github.answer("GET /repos/acme/widget/issues", 200, map[string]string{"Link": `<x>; rel="next"`},
		`[`+gitHubIssueJSON(12, "Crash", `,"body":"text"`)+`]`)
	got, err := env.svc.ProjectIssues(ctx, 1, 1, IssueQuery{})
	if err != nil || got.Status != RepoOK || got.Next != 1+gitHubListPages || len(got.Issues) != 1 || got.Login != "me" {
		t.Fatalf("got %+v, %v", got, err)
	}
	issue := got.Issues[0]
	if issue.URL != "https://github.com/acme/widget/issues/12" || issue.AuthorURL != "https://github.com/alice" || issue.Draft != "" {
		t.Fatalf("issue %+v", issue)
	}

	for _, q := range []IssueQuery{
		{Search: "a\x00b"},
		{Search: strings.Repeat("x", maxSearchRunes+1)},
		{Label: "bug\u202e"},
		{Page: -1},
		{Page: maxIssuePage + 1},
	} {
		if _, err := env.svc.ProjectIssues(ctx, 1, 1, q); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("%+v: %v", q, err)
		}
	}

	env.github.mux = http.NewServeMux()
	env.github.answer("GET /repos/acme/widget/issues", 410, nil, `{"message":"Issues are disabled for this repo"}`)
	if got, err := env.svc.ProjectIssues(ctx, 1, 1, IssueQuery{}); err != nil || got.Status != RepoIssuesDisabled {
		t.Fatalf("disabled: %+v, %v", got, err)
	}
}

func TestProjectIssueDraft(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@gitlab.com:group/app.git"})
	env.gitlab.answer("GET /api/v4/user", 200, nil, `{"id":42,"username":"me"}`)
	env.gitlab.answer("GET /api/v4/personal_access_tokens/self", 200, nil, `{"scopes":["api"]}`)
	if _, err := env.svc.Connect(ctx, 1, "gitlab.com", "glpat_x"); err != nil {
		t.Fatal(err)
	}
	env.gitlab.answer("GET /api/v4/projects/{id}/issues/{iid}", 200, nil, `{"iid":7,"title":"Slow","state":"opened",
		"author":{"username":"bob"},"description":"It's slow.\n\n<img src=x onerror=alert(1)>\n> quoted  ",
		"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"}`)

	got, err := env.svc.ProjectIssue(ctx, 1, 1, 7)
	if err != nil || got.Status != RepoOK || got.Issue == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	want := "[Issue #7](https://gitlab.com/group/app/-/issues/7) by @bob:\n\n> It's slow.\n>\n> <img src=x onerror=alert(1)>\n> > quoted"
	if got.Issue.Draft != want {
		t.Fatalf("draft:\n%s\nwant:\n%s", got.Issue.Draft, want)
	}

	host := env.gitlab.host(KindGitLab)
	if d := issueDraft(host, Issue{Number: 3, Author: ""}, "u"); d != "[Issue #3](u) has no description." {
		t.Errorf("no description: %q", d)
	}
	body, cut := cleanBody(strings.Repeat("word ", maxIssueBodyRunes), maxIssueBodyRunes)
	d := issueDraft(host, Issue{Number: 3, Author: "bob", Body: body, BodyCut: cut}, "u")
	if !strings.HasSuffix(d, "\n\n_The issue goes on past what devpad quotes; the rest is on GitLab._") {
		t.Errorf("cut: %q", d[len(d)-120:])
	}

	env.gitlab.mux = http.NewServeMux()
	env.gitlab.answer("GET /api/v4/projects/{id}/issues/{iid}", 404, nil, `{"message":"404 Not found"}`)
	if got, err := env.svc.ProjectIssue(ctx, 1, 1, 8); err != nil || got.Status != RepoIssueNotFound || got.Number != 8 {
		t.Fatalf("missing: %+v, %v", got, err)
	}
}

// An issue read lately is answered again without asking the forge, then
// asked about with its tag, which a forge answers without counting it.
func TestIssuesAreCachedThenAskedAboutConditionally(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	connectGitHub(t, env)
	reads := 0
	changed := false
	env.github.mux.HandleFunc("GET /repos/acme/widget/issues/12", func(w http.ResponseWriter, r *http.Request) {
		reads++
		if r.Header.Get("If-None-Match") == `"v1"` && !changed {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		state := "open"
		if changed {
			state = "closed"
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(`{"number":12,"title":"Crash","state":"` + state + `","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"}`))
	})
	read := func() *IssueInfo {
		t.Helper()
		got, err := env.svc.ProjectIssue(ctx, 1, 1, 12)
		if err != nil || got.Issue == nil {
			t.Fatalf("got %+v, %v", got, err)
		}
		return got.Issue
	}

	read()
	read()
	if reads != 1 {
		t.Fatalf("read %d times within a minute", reads)
	}
	env.now = env.now.Add(issueFresh)
	if got := read(); got.State != IssueOpen || reads != 2 {
		t.Fatalf("not modified: %+v after %d reads", got, reads)
	}
	read()
	if reads != 2 {
		t.Fatal("a 304 didn't keep the issue fresh")
	}
	env.now = env.now.Add(issueFresh)
	changed = true
	if got := read(); got.State != IssueClosed || reads != 3 {
		t.Fatalf("changed: %+v after %d reads", got, reads)
	}

	// Another user's view is their own, and a new token forgets the old.
	if got, err := env.svc.ProjectIssue(ctx, 2, 1, 12); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("another user: %+v, %v", got, err)
	}
	if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_y"); err != nil {
		t.Fatal(err)
	}
	read()
	if reads != 4 {
		t.Fatal("a new token read the old token's issue")
	}
}

func TestTaskIssue(t *testing.T) {
	ctx := context.Background()
	// The task was made when the upstream was acme/widget; it's since
	// moved to GitLab.
	env := newTestEnv(t, fakeProjects{1: "git@gitlab.com:group/app.git"})
	env.tasks[1] = &IssueRef{Host: "github.com", Repo: "acme/widget", Number: 12}
	env.tasks[2] = nil
	env.tasks[3] = &IssueRef{Host: "git.example.com", Repo: "a/b", Number: 1}

	if _, err := env.svc.TaskIssue(ctx, 1, 1, 9); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("missing task: %v", err)
	}
	if _, err := env.svc.TaskIssue(ctx, 1, 1, 2); !errors.Is(err, ErrNoIssue) {
		t.Fatalf("no issue: %v", err)
	}
	if got, err := env.svc.TaskIssue(ctx, 1, 1, 3); err != nil || got.Status != RepoUnsupportedHost {
		t.Fatalf("unsupported: %+v, %v", got, err)
	}

	connectGitHub(t, env)
	env.github.answer("GET /repos/acme/widget/issues/12", 200, nil, gitHubIssueJSON(12, "Crash", `,"state":"closed","body":"b"`))
	got, err := env.svc.TaskIssue(ctx, 1, 1, 1)
	if err != nil || got.Status != RepoOK || got.Issue == nil || got.Issue.State != IssueClosed || got.Issue.Draft != "" || got.Path != "acme/widget" {
		t.Fatalf("got %+v (%+v), %v", got, got.Issue, err)
	}
}

func TestIssueHandlers(t *testing.T) {
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	env.tasks[1] = &IssueRef{Host: "github.com", Repo: "acme/widget", Number: 12}
	env.tasks[2] = nil
	connectGitHub(t, env)
	env.github.answer("GET /repos/acme/widget/issues", 200, nil, `[`+gitHubIssueJSON(12, "Crash", "")+`]`)
	env.github.answer("GET /repos/acme/widget/issues/12", 200, nil, gitHubIssueJSON(12, "Crash", `,"body":"text"`))
	env.github.answer("GET /search/issues", 200, nil, `{"total_count":0,"items":[]}`)
	h := NewHandler(env.svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects/{id}/forge/issues", h.HandleProjectIssues)
	mux.HandleFunc("GET /api/projects/{id}/forge/issues/{number}", h.HandleProjectIssue)
	mux.HandleFunc("GET /api/projects/{id}/tasks/{taskId}/issue", h.HandleTaskIssue)

	for _, tt := range []struct {
		path   string
		status int
		has    string
	}{
		{"/api/projects/1/forge/issues", 200, `"issues":[{"number":12,`},
		{"/api/projects/1/forge/issues?search=crash&label=bug&page=2", 200, `"status":"ok"`},
		{"/api/projects/1/forge/issues?page=0", 400, ""},
		{"/api/projects/1/forge/issues?search=%00", 400, ""},
		{"/api/projects/2/forge/issues", 404, ""},
		{"/api/projects/1/forge/issues/12", 200, `"draft":"[Issue #12](https://github.com/acme/widget/issues/12) by @alice:\n\n\u003e text"`},
		{"/api/projects/1/forge/issues/0", 400, ""},
		{"/api/projects/1/tasks/1/issue", 200, `"url":"https://github.com/acme/widget/issues/12"`},
		{"/api/projects/1/tasks/2/issue", 404, "made from an issue"},
		{"/api/projects/1/tasks/9/issue", 404, ""},
	} {
		req := httptest.NewRequest("GET", tt.path, nil)
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: 1}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.has) {
			t.Errorf("%s: %d %s", tt.path, rec.Code, rec.Body)
		}
	}
}
