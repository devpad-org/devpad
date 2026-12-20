package mergerequest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// fakePullRequests is the upstream's forge, acme/shop on github.com, which
// takes pull requests from the user's fork me/shop.
type fakePullRequests struct {
	mu      sync.Mutex
	target  PullRequestTarget
	opened  []PullRequestSpec
	openErr error
	// onOpen, when set, runs as the forge opens one.
	onOpen func()
	// existing, when set, is the user's own pull request the forge has open
	// from the branch already, which it answers with in place of a new one.
	existing *OpenedPullRequest
	// openCtxErr is what the context of the last Open said once onOpen had
	// run.
	openCtxErr error
	// reading is what Status reads of a pull request, an open one when nil,
	// and statusErr what it fails with. reads counts its calls.
	reading   *PullRequestReading
	statusErr error
	reads     int
	// text is what Text reads; edits records each Edit's title and
	// description, and editErr is what Edit fails with.
	text    PullRequestText
	edits   [][2]string
	editErr error
}

func (f *fakePullRequests) Text(context.Context, int64, *PullRequest) (*PullRequestText, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.text
	return &t, nil
}

func (f *fakePullRequests) Edit(_ context.Context, _ int64, _ *PullRequest, title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.editErr != nil {
		return f.editErr
	}
	f.edits = append(f.edits, [2]string{title, body})
	return nil
}

func (f *fakePullRequests) Status(_ context.Context, _ int64, _ *PullRequest) (*PullRequestReading, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	if f.reading == nil {
		return &PullRequestReading{State: PullRequestOpen}, nil
	}
	read := *f.reading
	return &read, nil
}

// read sets what the forge says of the pull request from now on.
func (f *fakePullRequests) read(r PullRequestReading) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reading = &r
}

func (f *fakePullRequests) Target(context.Context, int64, int64) (*PullRequestTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.target
	return &t, nil
}

// Check refuses a title longer than the forge takes, as the forge service
// does.
func (f *fakePullRequests) Check(title, _ string) error {
	if len(title) > f.target.TitleMax {
		return invalid("the title is longer than %d characters", f.target.TitleMax)
	}
	return nil
}

func (f *fakePullRequests) Open(ctx context.Context, _, _ int64, spec PullRequestSpec) (*OpenedPullRequest, error) {
	if f.onOpen != nil {
		f.onOpen()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openCtxErr = ctx.Err()
	f.opened = append(f.opened, spec)
	if f.openErr != nil {
		return nil, f.openErr
	}
	if f.existing != nil {
		found := *f.existing
		return &found, nil
	}
	n := int64(40 + len(f.opened))
	return &OpenedPullRequest{Host: f.target.Host, Repo: f.target.Repo, Number: n, URL: fmt.Sprintf("https://github.com/acme/shop/pull/%d", n), Draft: spec.Draft}, nil
}

func (f *fakePullRequests) openCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opened)
}

// withForge gives the project an upstream on a forge, and the service the
// forge.
func (e *env) withForge() *fakePullRequests {
	e.projects.mu.Lock()
	e.projects.project.UpstreamURL = "git@github.com:acme/shop.git"
	e.projects.mu.Unlock()
	f := &fakePullRequests{target: PullRequestTarget{
		Ready: true, Host: "github.com", Label: "GitHub", Repo: "acme/shop", RepoURL: "https://github.com/acme/shop",
		HeadRepo: "me/shop", HeadRepoURL: "https://github.com/me/shop", ViaFork: true, Login: "me", TitleMax: 240, BodyMax: 60000,
	}}
	e.svc.pullRequests = f
	return f
}

func (e *env) branchPushes() []project.PushBranchInput {
	e.projects.mu.Lock()
	defer e.projects.mu.Unlock()
	return append([]project.PushBranchInput(nil), e.projects.branchPushes...)
}

func TestOpenPullRequest(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	mr := e.openTaskMR(t)
	ctx := context.Background()

	pr, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: " Add a cart ", Body: "Adds a cart.", Draft: true, HeadSHA: "head1"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// The branch went to the fork at the head the user saw, then the
	// pull request opened from it into the target's name.
	if got := e.branchPushes(); len(got) != 1 || got[0] != (project.PushBranchInput{Branch: "task/1", SHA: "head1", Fork: "me/shop"}) {
		t.Fatalf("pushed %+v", got)
	}
	want := PullRequestSpec{Fork: "me/shop", Branch: "task/1", Base: "main", Title: "Add a cart", Body: "Adds a cart.", Draft: true}
	if len(forge.opened) != 1 || forge.opened[0] != want {
		t.Fatalf("opened %+v", forge.opened)
	}
	if pr.Number != 41 || pr.URL != "https://github.com/acme/shop/pull/41" || pr.HeadRepo != "me/shop" || pr.HeadSHA != "head1" || pr.BaseBranch != "main" || !pr.Draft || pr.OpenedAt.IsZero() {
		t.Fatalf("got %+v", pr)
	}

	// The merge request keeps it, in its detail and in the list.
	d, err := e.svc.Get(ctx, e.owner, e.pid(), mr.ID)
	if err != nil || d.MergeRequest.PullRequest == nil || d.MergeRequest.PullRequest.Number != 41 || d.MergeRequest.PullRequest.Repo != "acme/shop" {
		t.Fatalf("detail: %+v, %v", d.MergeRequest.PullRequest, err)
	}
	list, err := e.svc.List(ctx, e.owner, e.pid())
	if err != nil || len(list) != 1 || list[0].PullRequest == nil || list[0].PullRequest.Number != 41 {
		t.Fatalf("list: %v", err)
	}

	// One pull request to a merge request.
	if _, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Again", HeadSHA: "head1"}); !errors.Is(err, ErrInvalidState) || !strings.Contains(err.Error(), "#41") {
		t.Fatalf("again: %v", err)
	}
	if len(e.branchPushes()) != 1 || forge.openCount() != 1 {
		t.Fatal("a second open pushed or asked the forge")
	}
}

func TestOpenPullRequestRefusals(t *testing.T) {
	ctx := context.Background()
	open := func(e *env, mr *MergeRequest, in OpenPullRequestInput) error {
		if in.Title == "" {
			in.Title = "Add a cart"
		}
		if in.HeadSHA == "" {
			in.HeadSHA = "head1"
		}
		_, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, in)
		return err
	}
	untouched := func(t *testing.T, e *env, forge *fakePullRequests) {
		t.Helper()
		if len(e.branchPushes()) != 0 || forge.openCount() != 0 {
			t.Fatalf("pushed %+v and opened %d", e.branchPushes(), forge.openCount())
		}
		if pr, _ := e.svc.repo.GetPullRequest(ctx, 1); pr != nil {
			t.Fatalf("recorded %+v", pr)
		}
	}

	t.Run("a head that moved since the user looked", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		mr := e.openTaskMR(t)
		if err := open(e, mr, OpenPullRequestInput{HeadSHA: "head0"}); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("got %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("no title", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		mr := e.openTaskMR(t)
		if err := open(e, mr, OpenPullRequestInput{Title: "  "}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("got %v", err)
		}
		if err := open(e, mr, OpenPullRequestInput{Title: "two\nlines"}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("got %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("a title the forge wouldn't be sent, before anything is pushed", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		mr := e.openTaskMR(t)
		err := open(e, mr, OpenPullRequestInput{Title: strings.Repeat("x", 241)})
		if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "longer than 240") {
			t.Fatalf("got %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("nowhere to push the branch", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		forge.target.Ready, forge.target.Problem = false, "Your GitHub account me can't push to acme/shop, so a pull request needs a fork."
		mr := e.openTaskMR(t)
		err := open(e, mr, OpenPullRequestInput{})
		if !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "needs a fork") {
			t.Fatalf("got %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("a protected source", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		mr := e.openTaskMR(t)
		e.projects.mu.Lock()
		e.projects.project.ProtectedBranches = []string{"task/1"}
		e.projects.mu.Unlock()
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("got %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("no upstream, or no forge", func(t *testing.T) {
		e := setup(t)
		mr := e.openTaskMR(t)
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "no upstream") {
			t.Fatalf("no upstream: %v", err)
		}
		e.projects.project.UpstreamURL = "git@github.com:acme/shop.git"
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, ErrPullRequestRefused) {
			t.Fatalf("no forge: %v", err)
		}
		if len(e.branchPushes()) != 0 {
			t.Fatal("pushed")
		}
	})

	t.Run("a closed merge request, or another user's", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		mr := e.openTaskMR(t)
		if _, err := e.svc.OpenPullRequest(ctx, e.stranger, e.pid(), mr.ID, OpenPullRequestInput{Title: "x", HeadSHA: "head1"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("stranger: %v", err)
		}
		if _, err := e.svc.Close(ctx, e.owner, e.pid(), mr.ID); err != nil {
			t.Fatal(err)
		}
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("closed: %v", err)
		}
		untouched(t, e, forge)
	})

	t.Run("a push the repo refuses asks nothing of the forge", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		e.projects.branchPushErr = fmt.Errorf("%w: task/1 on the fork has commits devpad's task/1 lacks", project.ErrInvalidInput)
		mr := e.openTaskMR(t)
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, project.ErrInvalidInput) {
			t.Fatalf("got %v", err)
		}
		if forge.openCount() != 0 {
			t.Fatal("asked the forge after the push failed")
		}
	})

	t.Run("a pull request the forge refuses is not recorded", func(t *testing.T) {
		e := setup(t)
		forge := e.withForge()
		forge.openErr = fmt.Errorf("%w: pull request #9 is open from task/1 on me/shop already", ErrPullRequestRefused)
		mr := e.openTaskMR(t)
		if err := open(e, mr, OpenPullRequestInput{}); !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "#9") {
			t.Fatalf("got %v", err)
		}
		if pr, _ := e.svc.repo.GetPullRequest(ctx, mr.ID); pr != nil {
			t.Fatalf("recorded %+v", pr)
		}
		// Once the user has dealt with it, it opens.
		forge.openErr = nil
		if err := open(e, mr, OpenPullRequestInput{}); err != nil {
			t.Fatal(err)
		}
	})
}

// The forge opens a pull request whether or not the request that asked is
// still there, so once the branch is pushed the request ending stops neither
// asking the forge nor recording its answer.
func TestOpenPullRequestOutlivesItsRequest(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	mr := e.openTaskMR(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The tab reloads as devpad asks the forge.
	forge.onOpen = cancel

	pr, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"})
	if err != nil || pr.Number != 41 {
		t.Fatalf("got %+v, %v", pr, err)
	}
	if ctx.Err() == nil || forge.openCtxErr != nil {
		t.Fatalf("the request's context said %v, the forge call's %v", ctx.Err(), forge.openCtxErr)
	}
	if kept, err := e.svc.repo.GetPullRequest(context.Background(), mr.ID); err != nil || kept == nil || kept.Number != 41 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
}

// The user's own pull request, open from the branch into the base already,
// is the one the merge request keeps: the forge opens no second one.
func TestOpenPullRequestKeepsTheUsersOwn(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	forge.existing = &OpenedPullRequest{Host: "github.com", Repo: "acme/shop", Number: 12, URL: "https://github.com/acme/shop/pull/12", Draft: true, Existing: true}
	mr := e.openTaskMR(t)
	ctx := context.Background()

	pr, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"})
	if err != nil {
		t.Fatal(err)
	}
	// It is as the forge has it, a draft though none was asked for, at the
	// commit devpad pushed to its branch.
	if !pr.Existing || pr.Number != 12 || pr.URL != "https://github.com/acme/shop/pull/12" || !pr.Draft || pr.HeadSHA != "head1" || pr.HeadRepo != "me/shop" {
		t.Fatalf("got %+v", pr)
	}
	if len(e.branchPushes()) != 1 || forge.openCount() != 1 {
		t.Fatalf("pushed %d times and asked the forge %d times", len(e.branchPushes()), forge.openCount())
	}
	d, err := e.svc.Get(ctx, e.owner, e.pid(), mr.ID)
	if err != nil || d.MergeRequest.PullRequest == nil || d.MergeRequest.PullRequest.Number != 12 {
		t.Fatalf("detail: %+v, %v", d.MergeRequest.PullRequest, err)
	}
}

// The browser hears that the pull request was there already: 200, not 201,
// with existing set.
func TestOpenPullRequestHandlerSaysItExisted(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	forge.existing = &OpenedPullRequest{Host: "github.com", Repo: "acme/shop", Number: 12, URL: "https://github.com/acme/shop/pull/12", Existing: true}
	mr := e.openTaskMR(t)
	rec := e.postPullRequest(mr, `{"title":"Add a cart","headSha":"head1"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"number":12`) || !strings.Contains(rec.Body.String(), `"existing":true`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

// postPullRequest asks the handler to open a merge request's pull request
// as the project's owner.
func (e *env) postPullRequest(mr *MergeRequest, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.SetPathValue("id", itoa(e.pid()))
	req.SetPathValue("mrId", itoa(mr.ID))
	req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.owner}))
	rec := httptest.NewRecorder()
	NewHandler(e.svc).HandleOpenPullRequest(rec, req)
	return rec
}

// failingRecord is a repository that can't record a pull request.
type failingRecord struct {
	Repository
}

func (failingRecord) CreatePullRequest(context.Context, *PullRequest) error {
	return errors.New("recording pull request: database is locked")
}

// A pull request the forge opened but devpad couldn't record is named to
// the user, and asking again finds it on the forge and records it.
func TestOpenPullRequestUnrecorded(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	mr := e.openTaskMR(t)
	ctx := context.Background()
	repo := e.svc.repo
	e.svc.repo = failingRecord{repo}

	rec := e.postPullRequest(mr, `{"title":"Add a cart","headSha":"head1"}`)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "pull request #41 is open at https://github.com/acme/shop/pull/41") ||
		strings.Contains(rec.Body.String(), "database is locked") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if _, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"}); !errors.Is(err, ErrPullRequestUnrecorded) {
		t.Fatalf("got %v", err)
	}

	// The record works again, and the forge says #41 is open already.
	e.svc.repo = repo
	forge.existing = &OpenedPullRequest{Host: "github.com", Repo: "acme/shop", Number: 41, URL: "https://github.com/acme/shop/pull/41", Existing: true}
	pr, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"})
	if err != nil || pr.Number != 41 || !pr.Existing {
		t.Fatalf("again: %+v, %v", pr, err)
	}
	if kept, err := repo.GetPullRequest(ctx, mr.ID); err != nil || kept == nil || kept.Number != 41 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
}

// Two requests at once open one pull request.
func TestOpenPullRequestOnce(t *testing.T) {
	e := setup(t)
	forge := e.withForge()
	mr := e.openTaskMR(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 2)
	forge.onOpen = func() {
		entered <- struct{}{}
		<-release
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.svc.OpenPullRequest(context.Background(), e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"})
			errs <- err
		}()
	}
	<-entered
	close(release)
	var opened, refused int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			opened++
		case errors.Is(err, ErrInvalidState):
			refused++
		default:
			t.Fatalf("got %v", err)
		}
	}
	if opened != 1 || refused != 1 || forge.openCount() != 1 {
		t.Fatalf("opened %d, refused %d, asked the forge %d times", opened, refused, forge.openCount())
	}
}

func TestPullRequestDraft(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.withForge()
	mr := e.openTaskMR(t)
	setIssue := func(link *task.IssueLink) {
		e.tasks.mu.Lock()
		e.tasks.tasks[e.taskID].Issue = link
		e.tasks.mu.Unlock()
	}
	draft := func() *PullRequestDraft {
		t.Helper()
		d, err := e.svc.PullRequestDraft(ctx, e.owner, e.pid(), mr.ID)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	d := draft()
	if d.Title != mr.Title || d.Body != strings.TrimSpace(mr.Description) || d.Issue != 0 || !d.Target.Ready || d.Target.HeadRepo != "me/shop" {
		t.Fatalf("got %+v", d)
	}

	// A task made from one of the upstream's issues fixes it.
	setIssue(&task.IssueLink{Host: "github.com", Repo: "Acme/Shop", Number: 7})
	if d := draft(); d.Issue != 7 || !strings.HasSuffix(d.Body, "\n\nFixes #7") {
		t.Fatalf("got %+v", d)
	}
	// Not one of another repository's, as one made before the upstream moved.
	setIssue(&task.IssueLink{Host: "github.com", Repo: "acme/old-shop", Number: 7})
	if d := draft(); d.Issue != 0 || strings.Contains(d.Body, "#7") {
		t.Fatalf("got %+v", d)
	}

	// A description that says so already isn't told again.
	setIssue(&task.IssueLink{Host: "github.com", Repo: "acme/shop", Number: 7})
	mr.Description = "Closes #7 by adding a cart."
	if err := e.svc.repo.Update(ctx, mr); err != nil {
		t.Fatal(err)
	}
	if d := draft(); d.Issue != 7 || strings.Count(d.Body, "#7") != 1 {
		t.Fatalf("got %+v", d)
	}

	if _, err := e.svc.PullRequestDraft(ctx, e.stranger, e.pid(), mr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
}

func TestMentionsFix(t *testing.T) {
	for body, want := range map[string]bool{
		"Fixes #7":                true,
		"This closes #7.":         true,
		"Resolves #7 and #8":      true,
		"Fixes #70":               false,
		"Fixes #70, and fixes #7": true,
		"See #7":                  false,
		"":                        false,
	} {
		if got := mentionsFix(body, 7); got != want {
			t.Errorf("%q: got %v", body, got)
		}
	}
}

func TestPullRequestHandlers(t *testing.T) {
	e := setup(t)
	e.withForge()
	mr := e.openTaskMR(t)
	h := NewHandler(e.svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects/{id}/merge-requests/{mrId}", h.HandleGet)
	mux.HandleFunc("GET /api/projects/{id}/merge-requests/{mrId}/pull-request", h.HandlePullRequestDraft)
	mux.HandleFunc("POST /api/projects/{id}/merge-requests/{mrId}/pull-request", h.HandleOpenPullRequest)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.owner}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	one := "/api/projects/" + itoa(e.pid()) + "/merge-requests/" + itoa(mr.ID)

	rec := do(http.MethodGet, one+"/pull-request", "")
	var draft struct {
		Draft struct {
			Title  string `json:"title"`
			Issue  *int64 `json:"issue"`
			Target struct {
				Ready    bool   `json:"ready"`
				HeadRepo string `json:"headRepo"`
				ViaFork  bool   `json:"viaFork"`
				TitleMax int    `json:"titleMax"`
				BodyMax  int    `json:"bodyMax"`
			} `json:"target"`
		} `json:"draft"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &draft) != nil || draft.Draft.Title != mr.Title || draft.Draft.Issue != nil ||
		!draft.Draft.Target.Ready || draft.Draft.Target.HeadRepo != "me/shop" || !draft.Draft.Target.ViaFork ||
		draft.Draft.Target.TitleMax != 240 || draft.Draft.Target.BodyMax != 60000 {
		t.Fatalf("draft: %d %s", rec.Code, rec.Body)
	}

	forge := e.svc.pullRequests.(*fakePullRequests)
	forge.target.Ready, forge.target.Problem = false, "Connect your GitHub account under Settings > Forges first."
	if rec := do(http.MethodPost, one+"/pull-request", `{"title":"Add a cart","body":"b","headSha":"head1"}`); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "couldn't open the pull request: Connect your GitHub account") {
		t.Fatalf("refused: %d %s", rec.Code, rec.Body)
	}
	forge.target.Ready, forge.target.Problem = true, ""
	if rec := do(http.MethodPost, one+"/pull-request", `{"title":"Add a cart","body":"b","headSha":"head0"}`); rec.Code != http.StatusConflict {
		t.Fatalf("moved head: %d %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPost, one+"/pull-request", `{"title":"`+strings.Repeat("x", 241)+`","headSha":"head1"}`); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "longer than 240") {
		t.Fatalf("long title: %d %s", rec.Code, rec.Body)
	}
	rec = do(http.MethodPost, one+"/pull-request", `{"title":"Add a cart","body":"b","draft":true,"headSha":"head1"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"number":41`) || !strings.Contains(rec.Body.String(), `"draft":true`) ||
		!strings.Contains(rec.Body.String(), `"existing":false`) {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	rec = do(http.MethodGet, one, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"pullRequest":{`) || !strings.Contains(rec.Body.String(), `"url":"https://github.com/acme/shop/pull/41"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
}
