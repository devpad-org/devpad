package forge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// commentsByID indexes a discussion's comments by kind and id.
func commentsByID(t *testing.T, d *Discussion) map[string]PullRequestComment {
	t.Helper()
	if d == nil {
		t.Fatal("no discussion")
	}
	out := map[string]PullRequestComment{}
	for _, c := range d.Comments {
		key := string(c.Kind) + " " + c.ID
		if _, ok := out[key]; ok {
			t.Fatalf("%s twice", key)
		}
		out[key] = c
	}
	return out
}

func TestGitHubPullRequestDiscussion(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	var unchanged int
	conditional(srv, "GET /repos/acme/widget/pulls/12", `"p1"`,
		`{"number":12,"state":"open","user":{"login":"me"},"head":{"sha":"`+headSHA+`"}}`, &unchanged)
	conditional(srv, "GET /repos/acme/widget/pulls/12/reviews", `"r1"`, `[
		{"id":101,"user":{"login":"maint","type":"User"},"body":"Please rename the helper.","state":"CHANGES_REQUESTED",
			"author_association":"MEMBER","commit_id":"`+headSHA+`","submitted_at":"2026-12-12T10:00:00Z"},
		{"id":102,"user":{"login":"maint","type":"User"},"body":"","state":"COMMENTED","author_association":"MEMBER","submitted_at":"2026-12-12T10:05:00Z"},
		{"id":103,"user":{"login":"me","type":"User"},"body":"my draft","state":"PENDING","author_association":"CONTRIBUTOR"},
		{"id":104,"user":{"login":"passerby","type":"User"},"body":"LGTM","state":"APPROVED","author_association":"NONE","submitted_at":"2026-12-12T10:10:00Z"},
		{"id":105,"user":{"login":"maint","type":"User"},"body":"","state":"FROBNICATED","author_association":"MEMBER","submitted_at":"2026-12-12T10:11:00Z"}
	]`, &unchanged)
	conditional(srv, "GET /repos/acme/widget/pulls/12/comments", `"l1"`, `[
		{"id":201,"pull_request_review_id":101,"user":{"login":"maint","type":"User"},"body":"Rename this.\r\nIt clashes.",
			"author_association":"MEMBER","path":"src/cart.go","line":12,"original_line":12,"side":"RIGHT","subject_type":"line",
			"commit_id":"`+headSHA+`","original_commit_id":"`+headSHA+`","created_at":"2026-12-12T10:00:00Z","updated_at":"2026-12-12T10:01:00Z"},
		{"id":202,"pull_request_review_id":102,"in_reply_to_id":201,"user":{"login":"Me","type":"User"},"body":"Done.",
			"author_association":"CONTRIBUTOR","path":"src/cart.go","line":12,"original_line":12,"side":"RIGHT","subject_type":"line",
			"created_at":"2026-12-12T10:05:00Z","updated_at":"2026-12-12T10:05:00Z"},
		{"id":203,"pull_request_review_id":101,"user":{"login":"maint","type":"User"},"body":"Why remove this?",
			"author_association":"MEMBER","path":"src/old.go","line":null,"original_line":4,"side":"LEFT","subject_type":"line",
			"created_at":"2026-12-12T10:00:01Z","updated_at":"2026-12-12T10:00:01Z"},
		{"id":204,"pull_request_review_id":101,"user":{"login":"maint","type":"User"},"body":"Whole file.",
			"author_association":"MEMBER","path":"README.md","line":null,"original_line":null,"subject_type":"file",
			"created_at":"2026-12-12T10:00:02Z","updated_at":"2026-12-12T10:00:02Z"},
		{"id":205,"user":{"login":"maint","type":"User"},"body":"On a path no screen shows.",
			"author_association":"MEMBER","path":"a\u0000b","line":3,"subject_type":"line",
			"created_at":"2026-12-12T10:00:03Z","updated_at":"2026-12-12T10:00:03Z"}
	]`, &unchanged)
	conditional(srv, "GET /repos/acme/widget/issues/12/comments", `"i1"`, `[
		{"id":301,"user":{"login":"codecov[bot]","type":"Bot"},"body":"Coverage went up.","author_association":"NONE",
			"created_at":"2026-12-12T09:00:00Z","updated_at":"2026-12-12T09:00:00Z"},
		{"id":302,"user":{"login":"Owner","type":"User"},"body":"Thanks!\u202e","author_association":"OWNER",
			"created_at":"2026-12-12T11:00:00Z","updated_at":"2026-12-12T11:30:00Z"},
		{"id":303,"user":null,"body":"From a deleted account.","author_association":"NONE",
			"created_at":"2026-12-12T11:01:00Z","updated_at":"2026-12-12T11:01:00Z"}
	]`, &unchanged)
	srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-runs", 200, nil, `{"check_runs":[]}`)
	srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/status", 200, nil, `{"statuses":[]}`)
	srv.answer("GET /repos/acme/widget/commits/"+headSHA+"/check-suites", 200, nil, `{"check_suites":[]}`)

	f := newForge(t, srv.host(KindGitHub))
	cond := NewConditional()
	st, err := f.PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, cond)
	if err != nil {
		t.Fatal(err)
	}
	if st.Review != ReviewChangesRequested || !st.Discussion.Complete {
		t.Fatalf("got %+v, discussion complete %v", st, st.Discussion.Complete)
	}
	got := commentsByID(t, st.Discussion)
	if len(got) != 10 {
		t.Fatalf("%d comments: %+v", len(got), st.Discussion.Comments)
	}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	base := "https://github.com/acme/widget/pull/12"
	want := map[string]PullRequestComment{
		"review 101": {ID: "101", Kind: CommentReview, ReviewState: ReviewStateChangesRequested, Author: "maint", Maintainer: true,
			Body: "Please rename the helper.", CommitSHA: headSHA, URL: base + "#pullrequestreview-101",
			CreatedAt: at("2026-12-12T10:00:00Z"), UpdatedAt: at("2026-12-12T10:00:00Z")},
		// Neither a pending draft, nor a review that only comments and
		// says nothing itself, nor a state devpad doesn't know, is kept.
		"review 104": {ID: "104", Kind: CommentReview, ReviewState: ReviewStateApproved, Author: "passerby",
			Body: "LGTM", URL: base + "#pullrequestreview-104", CreatedAt: at("2026-12-12T10:10:00Z"), UpdatedAt: at("2026-12-12T10:10:00Z")},
		"line 201": {ID: "201", Kind: CommentLine, ReviewID: "101", Author: "maint", Maintainer: true, Body: "Rename this.\nIt clashes.",
			Path: "src/cart.go", Line: 12, CommitSHA: headSHA, URL: base + "#discussion_r201",
			CreatedAt: at("2026-12-12T10:00:00Z"), UpdatedAt: at("2026-12-12T10:01:00Z")},
		// A reply left in a review devpad doesn't keep belongs to none, and
		// the pull request's author is the user's own account.
		"line 202": {ID: "202", Kind: CommentLine, ReplyTo: "201", Author: "Me", Own: true, Body: "Done.",
			Path: "src/cart.go", Line: 12, URL: base + "#discussion_r202",
			CreatedAt: at("2026-12-12T10:05:00Z"), UpdatedAt: at("2026-12-12T10:05:00Z")},
		"line 203": {ID: "203", Kind: CommentLine, ReviewID: "101", Author: "maint", Maintainer: true, Body: "Why remove this?",
			Path: "src/old.go", Line: 4, OldSide: true, Outdated: true, URL: base + "#discussion_r203",
			CreatedAt: at("2026-12-12T10:00:01Z"), UpdatedAt: at("2026-12-12T10:00:01Z")},
		"line 204": {ID: "204", Kind: CommentLine, ReviewID: "101", Author: "maint", Maintainer: true, Body: "Whole file.",
			Path: "README.md", URL: base + "#discussion_r204", CreatedAt: at("2026-12-12T10:00:02Z"), UpdatedAt: at("2026-12-12T10:00:02Z")},
		// A path devpad can't show is left out, and the comment kept.
		"line 205": {ID: "205", Kind: CommentLine, Author: "maint", Maintainer: true, Body: "On a path no screen shows.",
			URL: base + "#discussion_r205", CreatedAt: at("2026-12-12T10:00:03Z"), UpdatedAt: at("2026-12-12T10:00:03Z")},
		"conversation 301": {ID: "301", Kind: CommentConversation, Author: "codecov[bot]", Bot: true, Body: "Coverage went up.",
			URL: base + "#issuecomment-301", CreatedAt: at("2026-12-12T09:00:00Z"), UpdatedAt: at("2026-12-12T09:00:00Z")},
		// A character that reorders what's shown is dropped.
		"conversation 302": {ID: "302", Kind: CommentConversation, Author: "Owner", Maintainer: true, Body: "Thanks!",
			URL: base + "#issuecomment-302", CreatedAt: at("2026-12-12T11:00:00Z"), UpdatedAt: at("2026-12-12T11:30:00Z")},
		"conversation 303": {ID: "303", Kind: CommentConversation, Body: "From a deleted account.",
			URL: base + "#issuecomment-303", CreatedAt: at("2026-12-12T11:01:00Z"), UpdatedAt: at("2026-12-12T11:01:00Z")},
	}
	for key, w := range want {
		if g, ok := got[key]; !ok || g != w {
			t.Errorf("%s:\n got %+v\nwant %+v", key, g, w)
		}
	}
	// Oldest first.
	for i := 1; i < len(st.Discussion.Comments); i++ {
		if st.Discussion.Comments[i].CreatedAt.Before(st.Discussion.Comments[i-1].CreatedAt) {
			t.Fatalf("comment %d is older than the one before", i)
		}
	}
	// The comments of a review that only replied are kept on their own.
	if _, ok := got["review 102"]; ok {
		t.Fatal("kept a review that says nothing")
	}

	// Read again, the discussion is what was kept, at no cost.
	before, kept := srv.calls, unchanged
	again, err := f.PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, cond)
	if err != nil || again.Discussion == nil || len(again.Discussion.Comments) != len(st.Discussion.Comments) {
		t.Fatalf("again: %+v, %v", again.Discussion, err)
	}
	if unchanged-kept != 4 || srv.calls-before != 7 {
		t.Fatalf("%d of %d requests asked whether the answer changed", unchanged-kept, srv.calls-before)
	}
}

func TestGitHubPullRequestDiscussionPages(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"closed","user":{"login":"me"},"head":{"sha":"x"}}`)
	srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
	page := `[`
	for i := range 100 {
		if i > 0 {
			page += ","
		}
		page += `{"id":` + strconv.Itoa(1000+i) + `,"user":{"login":"maint"},"body":"x","author_association":"MEMBER","created_at":"2026-12-12T10:00:00Z","updated_at":"2026-12-12T10:00:00Z"}`
	}
	page += `]`
	pages := 0
	srv.mux.HandleFunc("GET /repos/acme/widget/issues/12/comments", func(w http.ResponseWriter, r *http.Request) {
		pages++
		w.Write([]byte(page))
	})
	// The line comments' list says how many pages it has: devpad reads
	// the first and the newest, leaving out those between.
	var linePages []string
	srv.mux.HandleFunc("GET /repos/acme/widget/pulls/12/comments", func(w http.ResponseWriter, r *http.Request) {
		n := r.URL.Query().Get("page")
		linePages = append(linePages, n)
		w.Header().Set("Link", `<https://api.github.com/repositories/1/pulls/12/comments?per_page=100&page=2>; rel="next", `+
			`<https://api.github.com/repositories/1/pulls/12/comments?per_page=100&page=8>; rel="last"`)
		if n == "8" {
			w.Write([]byte(`[{"id":9001,"user":{"login":"maint"},"body":"The newest","path":"a.go","line":1,"author_association":"MEMBER",
				"created_at":"2026-12-13T10:00:00Z","updated_at":"2026-12-13T10:00:00Z"}]`))
			return
		}
		// Every page before the last is full.
		var items []string
		for i := range 100 {
			items = append(items, `{"id":`+n+strconv.Itoa(100+i)+`,"user":{"login":"maint"},"body":"x","path":"a.go","line":1,"created_at":"2026-12-12T10:00:00Z","updated_at":"2026-12-12T10:00:00Z"}`)
		}
		w.Write([]byte(`[` + strings.Join(items, ",") + `]`))
	})
	st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(linePages, ",") != "1,5,6,7,8" {
		t.Fatalf("read the line comments' pages %v", linePages)
	}
	// With no Link header, it reads pages in turn up to the most it reads,
	// and past them doesn't know it read all of it.
	if pages != maxDiscussionPages || st.Discussion == nil || st.Discussion.Complete {
		t.Fatalf("read %d pages, discussion complete %v", pages, st.Discussion != nil && st.Discussion.Complete)
	}
	newest := false
	for _, c := range st.Discussion.Comments {
		newest = newest || c.ID == "9001"
	}
	if !newest {
		t.Fatal("left out the newest comment")
	}
}

func TestReadPagesReadsAllOfAShortList(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	var read []string
	full := `[` + strings.TrimSuffix(strings.Repeat(`{"id":1},`, 100), ",") + `]`
	srv.mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		read = append(read, r.URL.Query().Get("page"))
		w.Header().Set("Link", `<`+srv.URL+`/list?per_page=100&page=3>; rel="last"`)
		w.Write([]byte(full))
	})
	f := newForge(t, srv.host(KindGitHub)).(*gitHub)
	items, complete, err := readPages[struct{ ID int64 }](ctx, f.c, "ghp_x", "/list", nil)
	// Its last page is full, and still the last.
	if err != nil || !complete || len(items) != 300 || strings.Join(read, ",") != "1,2,3" {
		t.Fatalf("read pages %v: %d items, complete %v, %v", read, len(items), complete, err)
	}
}

// TestReadPagesFollowsTheListAsItChanges reads a list again and again as
// it grows and shrinks, as a forge serves one: each page tagged by its
// body, so a first page that hasn't changed comes back unchanged however
// many pages follow it, and a Link header naming the last page on every
// page but the last, as GitHub does, or on every page, as GitLab does.
func TestReadPagesFollowsTheListAsItChanges(t *testing.T) {
	for _, style := range []string{"github", "gitlab"} {
		t.Run(style, func(t *testing.T) {
			ctx := context.Background()
			srv := newFakeForge(t)
			total := 0
			// The pages asked for, each with "=" where it was unchanged.
			var asked []string
			srv.mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
				n, _ := strconv.Atoi(r.URL.Query().Get("page"))
				var items []string
				for i := (n - 1) * 100; i < n*100 && i < total; i++ {
					items = append(items, fmt.Sprintf(`{"id":%d}`, i+1))
				}
				body := "[" + strings.Join(items, ",") + "]"
				sum := sha256.Sum256([]byte(body))
				etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
				if r.Header.Get("If-None-Match") == etag {
					asked = append(asked, strconv.Itoa(n)+"=")
					w.WriteHeader(http.StatusNotModified)
					return
				}
				asked = append(asked, strconv.Itoa(n))
				if last := (total + 99) / 100; last > 1 && (style == "gitlab" || n < last) {
					w.Header().Set("Link", fmt.Sprintf(`<%s/list?per_page=100&page=%d>; rel="last"`, srv.URL, last))
				}
				w.Header().Set("ETag", etag)
				w.Write([]byte(body))
			})
			f := newForge(t, srv.host(KindGitHub)).(*gitHub)
			cond := NewConditional()

			for _, step := range []struct {
				what     string
				total    int
				items    int
				complete bool
				// asked is the pages asked for, where it says; gitLabAsked
				// where GitLab's way differs.
				asked, gitLabAsked string
			}{
				{what: "two pages", total: 150, items: 150, complete: true, asked: "1,2"},
				// The first page is unchanged and names the second as the
				// last: devpad reads on to the third.
				{what: "grown to three", total: 250, items: 250, complete: true, asked: "1=,2,3"},
				{what: "as it was", total: 250, items: 250, complete: true, asked: "1=,3=,2="},
				// Past five pages, the first and the newest four.
				{what: "grown to eight", total: 750, items: 450, asked: "1=,3,5,6,7,8"},
				{what: "as it was", total: 750, items: 450, asked: "1=,8=,5=,6=,7="},
				// Shrunk before the last page it knew: it asks the first
				// page again plainly for the last page as it is now.
				{what: "shrunk to two", total: 150, items: 150, complete: true, asked: "1=,8,1,2"},
				// Two full pages: GitHub names no last page on the last.
				{what: "two full pages", total: 200, items: 200, complete: true, asked: "1=,2,3", gitLabAsked: "1=,2"},
				{what: "as it was", total: 200, items: 200, complete: true},
				{what: "one full page", total: 100, items: 100, complete: true},
				{what: "one page", total: 40, items: 40, complete: true, asked: "1"},
			} {
				total, asked = step.total, nil
				items, complete, err := readPages[struct{ ID int64 }](ctx, f.c, "ghp_x", "/list", cond)
				if err != nil {
					t.Fatalf("%s: %v", step.what, err)
				}
				newest := int64(0)
				for _, it := range items {
					newest = max(newest, it.ID)
				}
				if len(items) != step.items || newest != int64(total) || complete != step.complete {
					t.Fatalf("%s: read %d items, the newest %d, complete %v", step.what, len(items), newest, complete)
				}
				want := step.asked
				if style == "gitlab" && step.gitLabAsked != "" {
					want = step.gitLabAsked
				}
				if got := strings.Join(asked, ","); want != "" && got != want {
					t.Fatalf("%s: asked for pages %s, want %s", step.what, got, want)
				}
			}
		})
	}
}

// A pull request with more reviews than fit on a few pages is decided, and
// its discussion read, by its newest reviews too: each reply on a line of
// the change is a review on GitHub, so a busy one has many.
func TestGitHubPullRequestNewestReviews(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"open","user":{"login":"me"},"head":{"sha":"x"}}`)
	srv.answer("GET /repos/acme/widget/pulls/12/comments", 200, nil, `[]`)
	srv.answer("GET /repos/acme/widget/issues/12/comments", 200, nil, `[]`)
	var reviewPages []string
	srv.mux.HandleFunc("GET /repos/acme/widget/pulls/12/reviews", func(w http.ResponseWriter, r *http.Request) {
		n := r.URL.Query().Get("page")
		reviewPages = append(reviewPages, n)
		if n == "7" {
			w.Write([]byte(`[{"id":7001,"user":{"login":"maint"},"body":"Ship it.","state":"APPROVED","author_association":"MEMBER",
				"submitted_at":"2026-12-13T10:00:00Z"}]`))
			return
		}
		w.Header().Set("Link", `<https://api.github.com/repositories/1/pulls/12/reviews?per_page=100&page=7>; rel="last"`)
		var items []string
		for i := range 100 {
			items = append(items, `{"id":`+n+strconv.Itoa(100+i)+`,"user":{"login":"me"},"body":"","state":"COMMENTED","author_association":"CONTRIBUTOR",
				"submitted_at":"2026-12-12T10:00:00Z"}`)
		}
		w.Write([]byte(`[` + strings.Join(items, ",") + `]`))
	})
	st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(reviewPages, ",") != "1,4,5,6,7" {
		t.Fatalf("read the reviews' pages %v", reviewPages)
	}
	got := commentsByID(t, st.Discussion)
	if st.Review != ReviewApproved || got["review 7001"].ReviewState != ReviewStateApproved || st.Discussion.Complete {
		t.Fatalf("review %q, comments %+v, complete %v", st.Review, got, st.Discussion.Complete)
	}
}

func TestGitHubPullRequestDiscussionTheTokenMayNotRead(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	srv.answer("GET /repos/acme/widget/pulls/12", 200, nil, `{"number":12,"state":"closed","user":{"login":"me"},"head":{"sha":"x"}}`)
	srv.answer("GET /repos/acme/widget/pulls/12/reviews", 200, nil, `[]`)
	srv.answer("GET /repos/acme/widget/pulls/12/comments", 403, nil, `{"message":"Resource not accessible by personal access token"}`)
	st, err := newForge(t, srv.host(KindGitHub)).PullRequestStatus(ctx, "ghp_x", "acme/widget", 12, nil)
	if err != nil {
		t.Fatalf("a refused read of its comments failed reading the pull request: %v", err)
	}
	if st.State != PullRequestClosed || st.Discussion != nil {
		t.Fatalf("got %+v", st)
	}
}

func TestGitLabPullRequestDiscussion(t *testing.T) {
	ctx := context.Background()
	const mrPath = "GET /api/v4/projects/group%2Fsub%2Fwidget/merge_requests/5"
	const otherSHA = "3333333333333333333333333333333333333333"
	srv := newFakeForge(t)
	srv.answer(mrPath, 200, nil, `{"iid":5,"state":"opened","author":{"username":"me"},"sha":"`+headSHA+`","detailed_merge_status":"mergeable"}`)
	srv.answer(mrPath+"/reviewers", 200, nil, `[]`)
	srv.answer(mrPath+"/approvals", 200, nil, `{"approved_by":[]}`)
	srv.answer(mrPath+"/discussions", 200, nil, `[
		{"id":"d1","individual_note":false,"notes":[
			{"id":501,"type":"DiffNote","body":"Rename this","author":{"id":7,"username":"maint"},"system":false,"resolvable":true,"resolved":true,
				"created_at":"2026-12-12T10:00:00Z","updated_at":"2026-12-12T10:00:00Z",
				"position":{"head_sha":"`+headSHA+`","new_path":"src/cart.go","old_path":"src/cart.go","new_line":12,"old_line":null}},
			{"id":502,"type":"DiffNote","body":"Done","author":{"id":9,"username":"me"},"system":false,"resolvable":true,"resolved":true,
				"created_at":"2026-12-12T10:05:00Z","updated_at":"2026-12-12T10:05:00Z",
				"position":{"head_sha":"`+headSHA+`","new_path":"src/cart.go","old_path":"src/cart.go","new_line":12,"old_line":null}}
		]},
		{"id":"d2","individual_note":true,"notes":[
			{"id":503,"type":null,"body":"approved this merge request","author":{"id":7,"username":"maint"},"system":true,
				"created_at":"2026-12-12T10:06:00Z","updated_at":"2026-12-12T10:06:00Z"}
		]},
		{"id":"d3","individual_note":true,"notes":[
			{"id":504,"type":null,"body":"Could you add a test?","author":{"id":8,"username":"drive-by"},"system":false,
				"created_at":"2026-12-12T10:07:00Z","updated_at":"2026-12-12T10:07:00Z"}
		]},
		{"id":"d4","individual_note":false,"notes":[
			{"id":505,"type":"DiffNote","body":"Why remove this?","author":{"id":7,"username":"maint"},"system":false,
				"created_at":"2026-12-12T09:00:00Z","updated_at":"2026-12-12T09:00:00Z",
				"position":{"head_sha":"`+otherSHA+`","new_path":"a.go","old_path":"a.go","new_line":null,"old_line":3}},
			{"id":507,"type":"DiscussionNote","body":"Fair.","author":{"id":8,"username":"drive-by"},"system":false,
				"created_at":"2026-12-12T09:30:00Z","updated_at":"2026-12-12T09:30:00Z"}
		]},
		{"id":"d5","individual_note":true,"notes":[
			{"id":506,"type":null,"body":"Pipeline report","author":{"id":11,"username":"project_42_bot_abc123"},"system":false,
				"created_at":"2026-12-12T10:08:00Z","updated_at":"2026-12-12T10:08:00Z"}
		]}
	]`)
	asked := map[string]int{}
	srv.mux.HandleFunc("GET /api/v4/projects/group%2Fsub%2Fwidget/members/all/{user}", func(w http.ResponseWriter, r *http.Request) {
		user := r.PathValue("user")
		asked[user]++
		switch user {
		case "7":
			w.Write([]byte(`{"id":7,"username":"maint","access_level":40}`))
		case "8":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"404 Not found"}`))
		default:
			t.Errorf("asked about account %s", user)
		}
	})

	f := newForge(t, srv.host(KindGitLab))
	cond := NewConditional()
	st, err := f.PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, cond)
	if err != nil {
		t.Fatal(err)
	}
	if st.Discussion == nil || !st.Discussion.Complete {
		t.Fatalf("discussion %+v", st.Discussion)
	}
	got := commentsByID(t, st.Discussion)
	base := "https://gitlab.com/group/sub/widget/-/merge_requests/5"
	at := func(s string) time.Time {
		v, _ := time.Parse(time.RFC3339, s)
		return v
	}
	want := map[string]PullRequestComment{
		"line 501": {ID: "501", Kind: CommentLine, Author: "maint", Maintainer: true, Body: "Rename this", Path: "src/cart.go", Line: 12,
			Resolved: true, CommitSHA: headSHA, URL: base + "#note_501", CreatedAt: at("2026-12-12T10:00:00Z"), UpdatedAt: at("2026-12-12T10:00:00Z")},
		"line 502": {ID: "502", Kind: CommentLine, ReplyTo: "501", Author: "me", Own: true, Body: "Done", Path: "src/cart.go", Line: 12,
			Resolved: true, CommitSHA: headSHA, URL: base + "#note_502", CreatedAt: at("2026-12-12T10:05:00Z"), UpdatedAt: at("2026-12-12T10:05:00Z")},
		"conversation 504": {ID: "504", Kind: CommentConversation, Author: "drive-by", Body: "Could you add a test?",
			URL: base + "#note_504", CreatedAt: at("2026-12-12T10:07:00Z"), UpdatedAt: at("2026-12-12T10:07:00Z")},
		"line 505": {ID: "505", Kind: CommentLine, Author: "maint", Maintainer: true, Body: "Why remove this?", Path: "a.go", Line: 3,
			OldSide: true, Outdated: true, CommitSHA: otherSHA, URL: base + "#note_505", CreatedAt: at("2026-12-12T09:00:00Z"), UpdatedAt: at("2026-12-12T09:00:00Z")},
		// A reply is of its thread's kind, on no line of its own.
		"line 507": {ID: "507", Kind: CommentLine, ReplyTo: "505", Author: "drive-by", Body: "Fair.",
			URL: base + "#note_507", CreatedAt: at("2026-12-12T09:30:00Z"), UpdatedAt: at("2026-12-12T09:30:00Z")},
		"conversation 506": {ID: "506", Kind: CommentConversation, Author: "project_42_bot_abc123", Bot: true, Body: "Pipeline report",
			URL: base + "#note_506", CreatedAt: at("2026-12-12T10:08:00Z"), UpdatedAt: at("2026-12-12T10:08:00Z")},
	}
	if len(got) != len(want) {
		t.Fatalf("%d comments: %+v", len(got), st.Discussion.Comments)
	}
	for key, w := range want {
		if g, ok := got[key]; !ok || g != w {
			t.Errorf("%s:\n got %+v\nwant %+v", key, g, w)
		}
	}
	// Neither the user's own account nor a bot is asked about, and each
	// other author once.
	if len(asked) != 2 || asked["7"] != 1 || asked["8"] != 1 {
		t.Fatalf("asked about %v", asked)
	}

	// Read again, whether they are members is kept.
	if _, err := f.PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, cond); err != nil {
		t.Fatal(err)
	}
	if asked["7"] != 1 || asked["8"] != 1 {
		t.Fatalf("asked again: %v", asked)
	}
	// An hour on, it is asked again.
	gl := f.(*gitLab)
	gl.c.now = func() time.Time { return time.Now().Add(memberFresh + time.Minute) }
	if _, err := f.PullRequestStatus(ctx, "glpat", "group/sub/widget", 5, cond); err != nil {
		t.Fatal(err)
	}
	if asked["7"] != 2 || asked["8"] != 2 {
		t.Fatalf("after an hour: %v", asked)
	}
}

func TestGitLabMemberGitLabWouldntSayOfIsAskedAgainSoon(t *testing.T) {
	ctx := context.Background()
	srv := newFakeForge(t)
	refuse := true
	asked := 0
	srv.mux.HandleFunc("GET /api/v4/projects/group%2Fwidget/members/all/7", func(w http.ResponseWriter, r *http.Request) {
		asked++
		if refuse {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"message":"403 Forbidden"}`))
			return
		}
		w.Write([]byte(`{"id":7,"access_level":30}`))
	})
	f := newForge(t, srv.host(KindGitLab)).(*gitLab)
	cond := NewConditional()
	start := time.Now()
	f.c.now = func() time.Time { return start }
	if member, err := f.member(ctx, "glpat", "group/widget", 7, cond); err != nil || member {
		t.Fatalf("refused: %v, %v", member, err)
	}
	if member, _ := f.member(ctx, "glpat", "group/widget", 7, cond); member || asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
	refuse = false
	f.c.now = func() time.Time { return start.Add(memberRetry + time.Second) }
	if member, err := f.member(ctx, "glpat", "group/widget", 7, cond); err != nil || !member || asked != 2 {
		t.Fatalf("after a while: %v, %v, asked %d times", member, err, asked)
	}
}
