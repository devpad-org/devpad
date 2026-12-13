package forge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/database"
	"github.com/devpad-org/devpad/internal/encrypt"
)

// fakeProjects has each project's upstream, all of them user 1's.
type fakeProjects map[int64]string

// testProjects are the projects of fakeProjects, with the forks set on
// them.
type testProjects struct {
	upstreams fakeProjects
	forks     map[int64]string
}

func (p *testProjects) Remotes(_ context.Context, userID, projectID int64) (Remotes, error) {
	upstream, ok := p.upstreams[projectID]
	if !ok || userID != 1 {
		return Remotes{}, ErrProjectNotFound
	}
	return Remotes{Upstream: upstream, Fork: p.forks[projectID]}, nil
}

func (p *testProjects) SetFork(_ context.Context, userID, projectID int64, upstream, fork string) error {
	current, ok := p.upstreams[projectID]
	if !ok || userID != 1 {
		return ErrProjectNotFound
	}
	if current != upstream {
		return ErrUpstreamChanged
	}
	p.forks[projectID] = fork
	return nil
}

func (p *testProjects) MoveUpstream(_ context.Context, userID, projectID int64, from, upstreamURL, fork string) error {
	current, ok := p.upstreams[projectID]
	if !ok || userID != 1 {
		return ErrProjectNotFound
	}
	if current != from {
		return ErrUpstreamChanged
	}
	p.upstreams[projectID], p.forks[projectID] = upstreamURL, fork
	return nil
}

// fakeTasks has the issue each task was made from, all of them user 1's
// tasks in project 1; a nil issue is a task made from none.
type fakeTasks map[int64]*IssueRef

func (f fakeTasks) IssueOf(_ context.Context, userID, projectID, taskID int64) (*IssueRef, error) {
	ref, ok := f[taskID]
	if !ok || userID != 1 || projectID != 1 {
		return nil, ErrTaskNotFound
	}
	return ref, nil
}

type testEnv struct {
	svc      *service
	projects *testProjects
	db       *database.DB
	github   *fakeForge
	gitlab   *fakeForge
	tasks    fakeTasks
	now      time.Time
}

func newTestEnv(t *testing.T, projects fakeProjects) *testEnv {
	t.Helper()
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.Conn().Exec(`INSERT INTO users (id, username, email, password) VALUES (1, 'a', 'a@example.com', 'x'), (2, 'b', 'b@example.com', 'x')`); err != nil {
		t.Fatalf("users: %v", err)
	}
	key, err := encrypt.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := encrypt.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}

	env := &testEnv{
		db:       db,
		projects: &testProjects{upstreams: projects, forks: map[int64]string{}},
		github:   newFakeForge(t),
		gitlab:   newFakeForge(t),
		tasks:    fakeTasks{},
		now:      time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
	}
	hosts := []Host{env.github.host(KindGitHub), env.gitlab.host(KindGitLab)}
	forges := map[string]Forge{}
	for _, h := range hosts {
		forges[h.Name] = newForge(t, h)
	}
	env.svc = newService(NewRepository(db.Conn()), cipher, env.projects, env.tasks, hosts, forges)
	env.svc.now = func() time.Time { return env.now }
	return env
}

func TestConnectSavesTheTokenSealed(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, nil)
	env.github.answer("GET /user", 200, map[string]string{"X-OAuth-Scopes": "public_repo"}, `{"login":"octocat"}`)

	info, err := env.svc.Connect(ctx, 1, "github.com", " ghp_secret ")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !info.Connected || info.Login != "octocat" || info.ProfileURL != "https://github.com/octocat" {
		t.Fatalf("got %+v", info)
	}
	if env.github.tokens[0] != "Bearer ghp_secret" {
		t.Fatalf("checked with %q", env.github.tokens[0])
	}

	var stored string
	if err := env.db.Conn().QueryRow(`SELECT token FROM user_forge_accounts WHERE user_id = 1 AND host = 'github.com'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "ghp_secret") {
		t.Fatal("the token is stored in the clear")
	}

	accounts, err := env.svc.Accounts(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 || accounts[0].Host != "github.com" || !accounts[0].Connected || accounts[1].Connected {
		t.Fatalf("got %+v", accounts)
	}
	if strings.Join(accounts[0].Scopes, ",") != "public_repo" || accounts[0].CheckedAt == nil || !accounts[0].CheckedAt.Equal(env.now) {
		t.Fatalf("got %+v", accounts[0])
	}
	if raw, _ := json.Marshal(accounts); strings.Contains(string(raw), "ghp_secret") || strings.Contains(string(raw), stored) {
		t.Fatal("the token is in what the browser is sent")
	}

	// Another user's accounts are their own.
	if others, _ := env.svc.Accounts(ctx, 2); others[0].Connected {
		t.Fatal("user 2 sees user 1's account")
	}
}

func TestConnectRefusals(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, nil)
	env.github.answer("GET /user", 401, nil, `{"message":"Bad credentials"}`)

	if _, err := env.svc.Connect(ctx, 1, "github.com", "revoked"); !errors.Is(err, ErrTokenRejected) {
		t.Errorf("rejected: %v", err)
	}
	if _, err := env.svc.Connect(ctx, 1, "git.example.com", "tok"); !errors.Is(err, ErrUnknownHost) {
		t.Errorf("unknown host: %v", err)
	}
	if _, err := env.svc.Connect(ctx, 1, "github.com", ""); !errors.Is(err, ErrNoToken) {
		t.Errorf("empty: %v", err)
	}
	if _, err := env.svc.Connect(ctx, 1, "github.com", "two words"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("invalid: %v", err)
	}
	if env.github.calls != 1 {
		t.Errorf("the forge was called %d times; only the well-formed token for a known host should be", env.github.calls)
	}
	if accounts, _ := env.svc.Accounts(ctx, 1); accounts[0].Connected {
		t.Error("a refused token was saved")
	}
}

func TestCheckAndDisconnect(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, nil)
	env.gitlab.answer("GET /api/v4/user", 200, nil, `{"username":"jdoe"}`)

	if _, err := env.svc.Check(ctx, 1, "gitlab.com"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("check without a token: %v", err)
	}
	if _, err := env.svc.Connect(ctx, 1, "gitlab.com", "glpat-x"); err != nil {
		t.Fatal(err)
	}

	env.now = env.now.Add(time.Hour)
	info, err := env.svc.Check(ctx, 1, "gitlab.com")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Login != "jdoe" || !info.CheckedAt.Equal(env.now) {
		t.Fatalf("got %+v", info)
	}
	accounts, _ := env.svc.Accounts(ctx, 1)
	if !accounts[1].CheckedAt.Equal(env.now) {
		t.Fatalf("the check wasn't recorded: %+v", accounts[1])
	}

	if err := env.svc.Disconnect(ctx, 1, "gitlab.com"); err != nil {
		t.Fatal(err)
	}
	if accounts, _ := env.svc.Accounts(ctx, 1); accounts[1].Connected {
		t.Fatal("still connected")
	}
}

// A token replaced or removed while devpad checks the old one is what the
// user has once the check ends, not what the forge said of the old one.
func TestCheckWhileTheTokenChanges(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, nil)
	env.gitlab.answer("GET /api/v4/user", 200, nil, `{"username":"first"}`)
	if _, err := env.svc.Connect(ctx, 1, "gitlab.com", "glpat-old"); err != nil {
		t.Fatal(err)
	}

	// The forge answers the check after the account changed under it.
	answerAfter := func(change func()) {
		env.gitlab.mux = http.NewServeMux()
		env.gitlab.mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
			change()
			w.Write([]byte(`{"username":"first"}`))
		})
	}

	replacedAt := env.now.Add(30 * time.Minute)
	answerAfter(func() {
		sealed, err := env.svc.cipher.Encrypt("glpat-new")
		if err != nil {
			t.Error(err)
		}
		if err := env.svc.repo.Save(ctx, Account{UserID: 1, Host: "gitlab.com", Token: sealed, Login: "second", CheckedAt: replacedAt, UpdatedAt: replacedAt}); err != nil {
			t.Error(err)
		}
	})
	env.now = env.now.Add(time.Hour)
	info, err := env.svc.Check(ctx, 1, "gitlab.com")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Login != "second" || !info.CheckedAt.Equal(replacedAt) {
		t.Fatalf("got %+v; want the replacement as its own save recorded it", info)
	}
	if accounts, _ := env.svc.Accounts(ctx, 1); accounts[1].Login != "second" {
		t.Fatalf("the check overwrote the replacement: %+v", accounts[1])
	}

	answerAfter(func() {
		if err := env.svc.repo.Delete(ctx, 1, "gitlab.com"); err != nil {
			t.Error(err)
		}
	})
	if _, err := env.svc.Check(ctx, 1, "gitlab.com"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Check after the token was removed: %v", err)
	}
}

func TestUnreadableToken(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	// As after the server's encryption key changed.
	if _, err := env.db.Conn().Exec(`INSERT INTO user_forge_accounts (user_id, host, token, login) VALUES (1, 'github.com', 'sealed-with-another-key', 'octocat')`); err != nil {
		t.Fatal(err)
	}

	accounts, err := env.svc.Accounts(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if accounts[0].Connected || !accounts[0].TokenUnreadable || accounts[0].Login != "" {
		t.Fatalf("got %+v", accounts[0])
	}
	if _, err := env.svc.Check(ctx, 1, "github.com"); !errors.Is(err, ErrTokenUnreadable) {
		t.Fatalf("Check: %v", err)
	}
	repo, err := env.svc.ProjectRepo(ctx, 1, 1)
	if err != nil || repo.Status != RepoTokenUnreadable {
		t.Fatalf("got %+v, %v", repo, err)
	}
	if env.github.calls != 0 {
		t.Fatal("the forge was called without a token")
	}
}

func TestProjectRepo(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{
		1: "",
		2: "/srv/git/local.git",
		3: "git@git.example.com:team/app.git",
		4: "git@gitlab.com:group/sub/app.git",
		5: "git@github.com:me/widget.git",
		6: "https://github.com/acme/gone.git",
	})

	if _, err := env.svc.ProjectRepo(ctx, 1, 99); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("missing project: %v", err)
	}
	if _, err := env.svc.ProjectRepo(ctx, 2, 5); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("another user's project: %v", err)
	}

	for id, want := range map[int64]Reach{
		1: {Status: RepoNoUpstream},
		2: {Status: RepoUnrecognized},
		3: {Status: RepoUnsupportedHost, Host: "git.example.com", Path: "team/app"},
		4: {Status: RepoNotConnected, Host: "gitlab.com", Label: "GitLab", Path: "group/sub/app"},
	} {
		got, err := env.svc.ProjectRepo(ctx, 1, id)
		if err != nil || got.Status != want.Status || got.Host != want.Host || got.Label != want.Label || got.Path != want.Path || got.Repo != nil {
			t.Errorf("project %d: got %+v, %v; want %+v", id, got, err, want)
		}
	}

	env.github.answer("GET /user", 200, nil, `{"login":"me"}`)
	env.github.answer("GET /repos/me/widget", 200, nil, `{
		"full_name": "me/widget", "default_branch": "main", "visibility": "public", "fork": true,
		"parent": {"full_name": "acme/widget"}, "html_url": "https://evil.example/",
		"permissions": {"admin": true, "push": true, "pull": true}
	}`)
	env.github.answer("GET /repos/acme/gone", 404, nil, `{"message":"Not Found"}`)
	if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}

	got, err := env.svc.ProjectRepo(ctx, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := RepoInfo{
		Path: "me/widget", URL: "https://github.com/me/widget", DefaultBranch: "main", Visibility: "public",
		Fork: true, Parent: "acme/widget", ParentURL: "https://github.com/acme/widget", Access: AccessAdmin,
	}
	if got.Status != RepoOK || got.Login != "me" || got.Repo == nil || *got.Repo != want {
		t.Fatalf("got %+v (%+v)", got, got.Repo)
	}

	if got, err := env.svc.ProjectRepo(ctx, 1, 6); err != nil || got.Status != RepoNotFound {
		t.Fatalf("gone: %+v, %v", got, err)
	}
}

func TestProjectRepoForgeFailures(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	env.github.answer("GET /user", 200, nil, `{"login":"me"}`)
	if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}

	answer := func(status int, headers map[string]string, body string) {
		env.github.mux = http.NewServeMux()
		env.github.answer("GET /repos/acme/widget", status, headers, body)
	}

	answer(401, nil, `{"message":"Bad credentials"}`)
	if got, _ := env.svc.ProjectRepo(ctx, 1, 1); got.Status != RepoTokenRejected {
		t.Errorf("rejected: %+v", got)
	}

	answer(502, nil, `{"message":"Server Error"}`)
	if got, _ := env.svc.ProjectRepo(ctx, 1, 1); got.Status != RepoUnavailable || !strings.Contains(got.Message, "Server Error") {
		t.Errorf("unavailable: %+v", got)
	}
}

// Once the forge refuses a user's call for its rate limit, devpad doesn't
// call it for them again until the time it gave.
func TestRateLimitedCallsWait(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	env.github.answer("GET /user", 200, nil, `{"login":"me"}`)
	if _, err := env.svc.Connect(ctx, 1, "github.com", "ghp_x"); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	env.now = time.Now()
	env.github.answer("GET /repos/acme/widget", 403, map[string]string{
		"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(until.Unix(), 10),
	}, `{"message":"API rate limit exceeded"}`)

	calls := env.github.calls
	got, err := env.svc.ProjectRepo(ctx, 1, 1)
	if err != nil || got.Status != RepoRateLimited || got.RetryAt == nil || !got.RetryAt.Equal(until) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := env.svc.ProjectRepo(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Check(ctx, 1, "github.com"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("Check while waiting: %v", err)
	}
	if env.github.calls != calls+1 {
		t.Fatalf("the forge was called %d times while devpad should wait", env.github.calls-calls)
	}

	// Another user isn't held back by it.
	if _, err := env.svc.Accounts(ctx, 2); err != nil {
		t.Fatal(err)
	}
	env.now = until
	if _, err := env.svc.ProjectRepo(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if env.github.calls != calls+2 {
		t.Fatal("devpad didn't call the forge again once the wait was over")
	}
}

func TestHandler(t *testing.T) {
	env := newTestEnv(t, fakeProjects{1: "git@github.com:acme/widget.git"})
	env.github.answer("GET /user", 200, nil, `{"login":"octocat"}`)
	h := NewHandler(env.svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/settings/forges", h.HandleListAccounts)
	mux.HandleFunc("PUT /api/settings/forges/{host}", h.HandleConnect)
	mux.HandleFunc("POST /api/settings/forges/{host}/check", h.HandleCheck)
	mux.HandleFunc("DELETE /api/settings/forges/{host}", h.HandleDisconnect)
	mux.HandleFunc("GET /api/projects/{id}/forge", h.HandleProjectRepo)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: 1}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("PUT", "/api/settings/forges/github.com", `{"token":"ghp_secret"}`); rec.Code != 200 || strings.Contains(rec.Body.String(), "ghp_secret") {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	rec := do("GET", "/api/settings/forges", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "ghp_secret") || strings.Contains(rec.Body.String(), `"token"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var list struct {
		Accounts []AccountInfo `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Accounts) != 2 || list.Accounts[0].Login != "octocat" {
		t.Fatalf("list: %s", rec.Body)
	}

	for _, tt := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", "/api/settings/forges/git.example.com", `{"token":"x"}`, 404},
		{"PUT", "/api/settings/forges/github.com", `{"token":""}`, 400},
		{"PUT", "/api/settings/forges/github.com", `not json`, 400},
		{"POST", "/api/settings/forges/gitlab.com/check", "", 404},
		{"GET", "/api/projects/2/forge", "", 404},
		{"GET", "/api/projects/x/forge", "", 400},
		{"POST", "/api/settings/forges/github.com/check", "", 200},
		{"DELETE", "/api/settings/forges/github.com", "", 200},
	} {
		if rec := do(tt.method, tt.path, tt.body); rec.Code != tt.status {
			t.Errorf("%s %s: %d %s, want %d", tt.method, tt.path, rec.Code, rec.Body, tt.status)
		}
	}

	env.github.mux = http.NewServeMux()
	env.github.answer("GET /user", 401, nil, `{"message":"Bad credentials"}`)
	if rec := do("PUT", "/api/settings/forges/github.com", `{"token":"revoked"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("rejected: %d %s", rec.Code, rec.Body)
	}

	rec = do("GET", "/api/projects/1/forge", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"not_connected"`) {
		t.Errorf("project forge: %d %s", rec.Code, rec.Body)
	}
}
