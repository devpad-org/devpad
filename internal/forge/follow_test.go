package forge

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const (
	headSHA  = "1111111111111111111111111111111111111111"
	mergeSHA = "2222222222222222222222222222222222222222"
)

// conditionalAnswer serves body with etag, and a 304 to a request that
// names etag, counting those.
func conditional(f *fakeForge, pattern, etag, body string, notModified *int) {
	f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == etag {
			*notModified++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	})
}

func TestGitHubPullRequestStatus(t *testing.T) {
	ctx := context.Background()

	t.Run("open, with its maintainers' reviews and its checks", func(t *testing.T) {
		srv := newFakeForge(t)
		var unchanged int
		conditional(srv, "GET /repos/acme/widget/pulls/12", `"p1"`,
			`{"number":12,"state":"open","merged":false,"draft":true,"user":{"login":"me"},"head":{"sha":"`+headSHA+`"}}`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/pulls/12/reviews", `"r1"`, `[
			{"user":{"login":"maint"},"state":"CHANGES_REQUESTED","author_association":"MEMBER"},
			{"user":{"login":"passerby"},"state":"CHANGES_REQUESTED","author_association":"CONTRIBUTOR"},
			{"user":{"login":"me"},"state":"APPROVED","author_association":"COLLABORATOR"},
			{"user":{"login":"maint"},"state":"COMMENTED","author_association":"MEMBER"},
			{"user":{"login":"Maint"},"state":"APPROVED","author_association":"MEMBER"},
			{"user":{"login":"owner"},"state":"APPROVED","author_association":"OWNER"},
			{"user":{"login":"owner"},"state":"DISMISSED","author_association":"OWNER"}
		]`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/pulls/12/comments", `"l1"`, `[]`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/issues/12/comments", `"i1"`, `[]`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/commits/"+headSHA+"/check-runs", `"c1"`, `{"total_count":3,"check_runs":[
			{"status":"completed","conclusion":"success","app":{"slug":"github-actions"}},
			{"status":"in_progress","conclusion":null,"app":{"slug":"github-actions"}},
			{"status":"completed","conclusion":"skipped","app":{"slug":"github-actions"}}
		]}`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/commits/"+headSHA+"/status", `"s1"`,
			`{"state":"failure","total_count":1,"statuses":[{"state":"failure","context":"ci/other"}]}`, &unchanged)
		conditional(srv, "GET /repos/acme/widget/commits/"+headSHA+"/check-suites", `"q1"`,
			`{"check_suites":[{"status":"queued","conclusion":null,"app":{"slug":"some-app"}}]}`, &unchanged)

		f := newForge(t, srv.host(KindGitHub))
		cond := NewConditional()
		st, err := f.PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, cond)
		if err != nil {
			t.Fatalf("PullRequestStatus: %v", err)
		}
		// Only the maintainer's request for changes says anything, and
		// only "passerby" wrote one besides.
		if st.Discussion == nil || !st.Discussion.Complete || len(st.Discussion.Comments) != 0 {
			t.Fatalf("discussion %+v", st.Discussion)
		}
		st.Discussion = nil
		want := PullRequestStatus{
			State: PullRequestOpen, Draft: true, HeadSHA: headSHA,
			// maint approved last; a contributor's request and the
			// author's own word don't count; owner's was dismissed.
			Review: ReviewApproved,
			Checks: Checks{State: ChecksFailed, Total: 4, Failed: 1, Pending: 1},
		}
		if st != want {
			t.Fatalf("got %+v, want %+v", st, want)
		}

		// Asked again, each answer is the one kept.
		calls := srv.calls
		again, err := f.PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, cond)
		if err != nil || again.Discussion == nil {
			t.Fatalf("asked again: %+v, %v", again, err)
		}
		if again.Discussion = nil; again != want {
			t.Fatalf("asked again: %+v", again)
		}
		if unchanged != srv.calls-calls || unchanged != 7 {
			t.Fatalf("%d of %d requests asked whether the answer changed", unchanged, srv.calls-calls)
		}
	})

	t.Run("merged", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"closed","merged":true,
			"merged_at":"2026-12-12T10:00:00Z","closed_at":"2026-12-12T10:00:00Z","merge_commit_sha":"`+mergeSHA+`",
			"merged_by":{"login":"maint"},"user":{"login":"me"},"head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[{"user":{"login":"maint"},"state":"CHANGES_REQUESTED","author_association":"OWNER"}]`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 200, nil, `{"state":"pending","total_count":0,"statuses":[]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-suites", 200, nil, `{"check_suites":[]}`)
		st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, NewConditional())
		if err != nil {
			t.Fatal(err)
		}
		if st.State != PullRequestMerged || st.MergeSHA != mergeSHA || st.Merger != "maint" || st.EndedAt == nil ||
			st.Review != ReviewChangesRequested || st.Checks != (Checks{}) {
			t.Fatalf("got %+v", st)
		}
	})

	t.Run("closed", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"closed","merged":false,"closed_at":"2026-12-12T10:00:00Z","head":{"sha":"not a sha"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/pulls/12/comments", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/issues/12/comments", 200, nil, `[]`)
		st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A head that isn't a commit's hash is put in no path.
		if st.State != PullRequestClosed || st.EndedAt == nil || st.HeadSHA != "" || srv.calls != 4 {
			t.Fatalf("got %+v after %d calls", st, srv.calls)
		}
	})

	t.Run("workflows waiting for a maintainer's approval", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 200, nil, `{"state":"pending","total_count":0,"statuses":[]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-suites", 200, nil,
			`{"check_suites":[{"status":"completed","conclusion":"action_required","app":{"slug":"github-actions"}}]}`)
		st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if err != nil {
			t.Fatal(err)
		}
		if st.Checks.State != ChecksWaiting {
			t.Fatalf("checks %+v", st.Checks)
		}
	})

	t.Run("checks the token may not read", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
		st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if err != nil {
			t.Fatalf("a refused read of its checks failed reading the pull request: %v", err)
		}
		if st.State != PullRequestOpen || st.Checks != (Checks{}) {
			t.Fatalf("got %+v", st)
		}
	})

	t.Run("checks the token may read some of", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[
			{"status":"completed","conclusion":"success","app":{"slug":"github-actions"}},
			{"status":"completed","conclusion":"failure","app":{"slug":"github-actions"}}
		]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-suites", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
		st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The check runs it read stand without the statuses it couldn't.
		if st.Checks != (Checks{State: ChecksFailed, Total: 2, Failed: 1}) {
			t.Fatalf("checks %+v", st.Checks)
		}
	})

	t.Run("a rate limit on a later read of the checks fails the read", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[]}`)
		srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 429, map[string]string{"Retry-After": "60"}, `{"message":"slow down"}`)
		_, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a rate limit fails the read", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		srv.answer("GET /repos/acme/widget/pulls/12/reviews", 429, map[string]string{"Retry-After": "60"}, `{"message":"slow down"}`)
		_, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("no such pull request", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer("GET /repos/acme/widget/pulls/12", 404, nil, `{"message":"Not Found"}`)
		// GitHub answers an issue's number with the issue's own number.
		srv.answer("GET /repos/acme/widget/pulls/13", 200, nil, `{"number":7,"state":"open"}`)
		f := newForge(t, srv.host(KindGitHub))
		for _, n := range []int64{12, 13, 0} {
			if _, err := f.PullRequestStatus(ctx, "ghp_x", "acme/widget", n, nil); !errors.Is(err, ErrPullRequestNotFound) {
				t.Fatalf("#%d: got %v", n, err)
			}
		}
	})
}

func TestGitLabPullRequestStatus(t *testing.T) {
	ctx := context.Background()
	const mrPath = "GET /api/v4/projects/group%2Fsub%2Fwidget/merge_requests/5"

	t.Run("merged by squashing, by its merge user", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer(mrPath, 200, nil, `{"iid":5,"state":"merged","draft":false,"sha":"`+headSHA+`",
			"merge_commit_sha":null,"squash_commit_sha":"`+mergeSHA+`","merged_at":"2026-12-12T10:00:00Z",
			"merge_user":{"username":"maint"},"merged_by":{"username":"other"},"head_pipeline":{"status":"success"},
			"detailed_merge_status":"not_open"}`)
		srv.answer(mrPath+"/reviewers", 200, nil, `[{"user":{"username":"maint"},"state":"reviewed"}]`)
		srv.answer(mrPath+"/approvals", 200, nil, `{"approved":true,"approved_by":[{"user":{"username":"maint"}}]}`)
		st, err := newForge(t, srv.host(KindGitLab)).PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, NewConditional())
		if err != nil {
			t.Fatal(err)
		}
		want := PullRequestStatus{State: PullRequestMerged, HeadSHA: headSHA, MergeSHA: mergeSHA, Merger: "maint",
			EndedAt: st.EndedAt, Review: ReviewApproved, Checks: Checks{State: ChecksPassed, Total: 1}}
		if st.EndedAt == nil || st != want {
			t.Fatalf("got %+v", st)
		}
	})

	t.Run("open, a reviewer asking for changes, a manual job waiting", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer(mrPath, 200, nil, `{"iid":5,"state":"opened","draft":true,"sha":"`+headSHA+`","head_pipeline":{"status":"manual"},"detailed_merge_status":"draft_status"}`)
		srv.answer(mrPath+"/reviewers", 200, nil, `[{"state":"approved"},{"state":"requested_changes"}]`)
		srv.mux.HandleFunc(mrPath+"/approvals", func(w http.ResponseWriter, r *http.Request) {
			t.Error("read the approvals of a merge request a reviewer asked changes of")
		})
		st, err := newForge(t, srv.host(KindGitLab)).PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		if st.State != PullRequestOpen || !st.Draft || st.Review != ReviewChangesRequested || st.Checks.State != ChecksWaiting {
			t.Fatalf("got %+v", st)
		}
	})

	t.Run("being merged is still open", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer(mrPath, 200, nil, `{"iid":5,"state":"locked","sha":"`+headSHA+`","head_pipeline":{"status":"running"},"detailed_merge_status":"requested_changes"}`)
		st, err := newForge(t, srv.host(KindGitLab)).PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		if st.State != PullRequestOpen || st.Review != ReviewChangesRequested || st.Checks != (Checks{State: ChecksPending, Total: 1, Pending: 1}) {
			t.Fatalf("got %+v", st)
		}
	})

	t.Run("no such merge request", func(t *testing.T) {
		srv := newFakeForge(t)
		srv.answer(mrPath, 404, nil, `{"message":"404 Not found"}`)
		if _, err := newForge(t, srv.host(KindGitLab)).PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, nil); !errors.Is(err, ErrPullRequestNotFound) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestConditionalSweepsWhatNoReadAskedFor(t *testing.T) {
	c := NewConditional()
	c.keep("/a", `"1"`, 1)
	c.keep("/b", `"2"`, 2)
	c.Sweep()
	c.lookup("/a")
	c.Sweep()
	if _, ok := c.answers["/a"]; !ok {
		t.Fatal("dropped an answer a read asked for")
	}
	if _, ok := c.answers["/b"]; ok {
		t.Fatal("kept an answer no read asked for")
	}
	c.keep("/a", "", nil)
	if len(c.answers) != 0 {
		t.Fatal("kept an answer with no tag to ask with")
	}
}

func TestServicePullRequestStatus(t *testing.T) {
	ctx := context.Background()

	t.Run("read with the user's token, and its checks' page", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","head":{"sha":"`+headSHA+`"}}`)
		env.github.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
		env.github.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[{"status":"completed","conclusion":"success"}]}`)
		env.github.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 200, nil, `{"statuses":[]}`)
		env.github.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-suites", 200, nil, `{"check_suites":[]}`)
		got, err := env.svc.PullRequestStatus(ctx, 1, "github.com", "acme/widget", 12)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != RepoOK || got.PullRequest == nil || got.PullRequest.Checks.State != ChecksPassed ||
			got.ChecksURL != "https://github.com/acme/widget/pull/12/checks" || got.Login != "me" {
			t.Fatalf("got %+v", got)
		}
		if last := env.github.tokens[len(env.github.tokens)-1]; last != "Bearer ghp_x" {
			t.Fatalf("read with %q", last)
		}
	})

	t.Run("a rejected token isn't sent again until the user saves another", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("GET /repos/acme/widget/pulls/12", 401, nil, `{"message":"Bad credentials"}`)
		for range 2 {
			got, err := env.svc.PullRequestStatus(ctx, 1, "github.com", "acme/widget", 12)
			if err != nil || got.Status != RepoTokenRejected {
				t.Fatalf("got %+v, %v", got, err)
			}
		}
		if n := strings.Count(strings.Join(env.github.tokens, "\n"), "ghp_x"); n != 2 {
			// The Connect, then one read.
			t.Fatalf("the token was sent %d times", n)
		}
		if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_y"); err != nil {
			t.Fatal(err)
		}
		before := env.github.calls
		if _, err := env.svc.PullRequestStatus(ctx, 1, "github.com", "acme/widget", 12); err != nil {
			t.Fatal(err)
		}
		if env.github.calls == before {
			t.Fatal("a new token wasn't tried")
		}
	})

	t.Run("why devpad can't read it", func(t *testing.T) {
		env := forkEnv(t)
		env.github.answer("GET /repos/acme/widget/pulls/12", 404, nil, `{"message":"Not Found"}`)
		got, err := env.svc.PullRequestStatus(ctx, 1, "github.com", "acme/widget", 12)
		if err != nil || got.Status != RepoPullRequestNotFound || got.Problem() == "" {
			t.Fatalf("got %+v (%q), %v", got, got.Problem(), err)
		}
		got, err = env.svc.PullRequestStatus(ctx, 2, "github.com", "acme/widget", 12)
		if err != nil || got.Status != RepoNotConnected {
			t.Fatalf("another user: %+v, %v", got, err)
		}
		got, err = env.svc.PullRequestStatus(ctx, 1, "example.com", "acme/widget", 12)
		if err != nil || got.Status != RepoUnsupportedHost {
			t.Fatalf("another host: %+v, %v", got, err)
		}
	})
}
