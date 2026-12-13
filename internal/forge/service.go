package forge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Cipher seals tokens at rest.
type Cipher interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
}

// Projects reads projects for the forge service, and keeps their forks.
type Projects interface {
	// Remotes returns the upstream URL and the fork of a project the user
	// owns, each empty when it has none. It fails with ErrProjectNotFound
	// for a project that doesn't exist or isn't the user's.
	Remotes(ctx context.Context, userID, projectID int64) (Remotes, error)
	// SetFork records fork, a repository path on the upstream's host that
	// devpad has checked is a fork of upstream, as the project's fork, or
	// none when it's empty. It fails with ErrUpstreamChanged where the
	// project's upstream is no longer upstream.
	SetFork(ctx context.Context, userID, projectID int64, upstream, fork string) error
	// MoveUpstream points the project's upstream at upstreamURL, and makes
	// fork, a fork of it that devpad has checked, its fork, provided its
	// upstream is still from; then devpad syncs from the new upstream. It
	// fails with ErrUpstreamChanged where the upstream isn't from, and with
	// ErrProjectBusy while the project can't change its upstream.
	MoveUpstream(ctx context.Context, userID, projectID int64, from, upstreamURL, fork string) error
}

// Remotes are a project's upstream URL and the path of its fork, on the
// upstream's host.
type Remotes struct {
	Upstream string
	Fork     string
}

// ErrUnavailable is a forge that couldn't be reached or gave an answer
// devpad couldn't read.
var ErrUnavailable = errors.New("couldn't reach the forge")

// AccountInfo is one known forge host and the user's account on it, never
// with the token.
type AccountInfo struct {
	Host  string `json:"host"`
	Label string `json:"label"`
	Kind  Kind   `json:"kind"`
	// Connected is whether the user has a token for the host that devpad
	// can read.
	Connected bool `json:"connected"`
	// TokenUnreadable is a saved token that can no longer be decrypted.
	TokenUnreadable bool   `json:"tokenUnreadable,omitempty"`
	Login           string `json:"login,omitempty"`
	ProfileURL      string `json:"profileUrl,omitempty"`
	// Scopes is null where the forge doesn't say a token's scopes.
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// ProjectRepoStatus is how far devpad got reading a project's upstream on
// its forge.
type ProjectRepoStatus string

const (
	RepoOK ProjectRepoStatus = "ok"
	// RepoNoUpstream is a project without an upstream.
	RepoNoUpstream ProjectRepoStatus = "no_upstream"
	// RepoUnrecognized is an upstream URL that names no repository on a
	// host, such as a local path.
	RepoUnrecognized ProjectRepoStatus = "unrecognized"
	// RepoUnsupportedHost is an upstream on a host devpad doesn't call.
	RepoUnsupportedHost ProjectRepoStatus = "unsupported_host"
	// RepoNotConnected is a known host the user has no token for.
	RepoNotConnected ProjectRepoStatus = "not_connected"
	// RepoTokenUnreadable is a token that can no longer be decrypted.
	RepoTokenUnreadable ProjectRepoStatus = "token_unreadable"
	// RepoTokenRejected is a token the forge refused.
	RepoTokenRejected ProjectRepoStatus = "token_rejected"
	// RepoNotFound is a repository the forge has no record of, or that the
	// token can't see.
	RepoNotFound ProjectRepoStatus = "not_found"
	// RepoRateLimited is a forge refusing calls until RetryAt.
	RepoRateLimited ProjectRepoStatus = "rate_limited"
	// RepoUnavailable is a forge that couldn't be reached or answered with
	// an error, which Message says.
	RepoUnavailable ProjectRepoStatus = "unavailable"
	// RepoIssuesDisabled is a repository with issues turned off.
	RepoIssuesDisabled ProjectRepoStatus = "issues_disabled"
	// RepoIssueNotFound is an issue the repository doesn't have, or that
	// the token can't see.
	RepoIssueNotFound ProjectRepoStatus = "issue_not_found"
	// RepoNoPushAccess is a project with no fork whose upstream the user
	// can't push to, so a pull request has nowhere to push its branch.
	RepoNoPushAccess ProjectRepoStatus = "no_push_access"
	// RepoForkInvalid is a project whose fork devpad can't push a pull
	// request's branch to, which Message says why.
	RepoForkInvalid ProjectRepoStatus = "fork_invalid"
	// RepoPullRequestExists is a pull request open from the branch
	// already.
	RepoPullRequestExists ProjectRepoStatus = "pull_request_exists"
	// RepoRefused is the forge refusing a write, which Message says why.
	RepoRefused ProjectRepoStatus = "refused"
)

// Reach is how far devpad got reading a repository on its forge, for the
// project's upstream or the repository a task's issue is in.
type Reach struct {
	Status ProjectRepoStatus `json:"status"`
	// Host is the repository's host, set for every status but no_upstream
	// and unrecognized.
	Host string `json:"host,omitempty"`
	// Label names the forge, for a host devpad knows.
	Label string `json:"label,omitempty"`
	// Path is the repository's path on the host, as the upstream URL has it.
	Path string `json:"path,omitempty"`
	// Login is the account whose token devpad read the repository with.
	Login   string     `json:"login,omitempty"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
	Message string     `json:"message,omitempty"`
}

// ProjectRepo is a project's upstream as its forge has it, and its fork.
type ProjectRepo struct {
	Reach
	Repo *RepoInfo `json:"repo,omitempty"`
	// Fork is the project's fork, given once devpad has read the upstream,
	// where the project has one.
	Fork *ForkInfo `json:"fork,omitempty"`
}

// RepoInfo is a repository as the browser shows it.
type RepoInfo struct {
	Path          string `json:"path"`
	URL           string `json:"url"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Visibility    string `json:"visibility"`
	Fork          bool   `json:"fork"`
	Parent        string `json:"parent,omitempty"`
	ParentURL     string `json:"parentUrl,omitempty"`
	Access        Access `json:"access"`
}

// Service keeps users' forge accounts and reads from forges with them.
type Service interface {
	// Accounts lists every known forge host with the user's account on it.
	Accounts(ctx context.Context, userID int64) ([]AccountInfo, error)
	// Connect checks a token against the forge and saves it, replacing any
	// the user had for the host.
	Connect(ctx context.Context, userID int64, host, token string) (AccountInfo, error)
	// Check asks the forge again about the user's saved token.
	Check(ctx context.Context, userID int64, host string) (AccountInfo, error)
	// Disconnect deletes the user's token for the host.
	Disconnect(ctx context.Context, userID int64, host string) error
	// ProjectRepo reads the project's upstream from its forge with the
	// user's token, and its fork where it has one.
	ProjectRepo(ctx context.Context, userID, projectID int64) (ProjectRepo, error)
	// SetProjectFork makes a repository the project's fork, given as its
	// path or URL, once the forge says it is a fork of the upstream the
	// user can push to; an empty one leaves the project with none. It
	// fails with ErrInvalidFork, saying why, for one that can't be.
	SetProjectFork(ctx context.Context, userID, projectID int64, fork string) (ProjectRepo, error)
	// CreateProjectFork asks the forge to fork the project's upstream into
	// the user's own account, or finds the fork the account has, and makes
	// it the project's fork.
	CreateProjectFork(ctx context.Context, userID, projectID int64) (ProjectRepo, error)
	// UseParentAsUpstream turns a project whose upstream is a fork the
	// user can push to into one that contributes to the fork's parent: the
	// parent becomes the upstream, its URL written as the old upstream's
	// is, and the old upstream the project's fork. It fails with
	// ErrInvalidFork, saying why, where the upstream can't be moved so.
	UseParentAsUpstream(ctx context.Context, userID, projectID int64) (ProjectRepo, error)
	// PullRequestTarget says where a pull request from the project goes:
	// the upstream, and the repository its branch is pushed to, the
	// project's fork or the upstream itself. Its status is ok only where
	// one can open, and says why not otherwise.
	PullRequestTarget(ctx context.Context, userID, projectID int64) (PullRequestTarget, error)
	// OpenPullRequest opens a pull request on the project's upstream from a
	// branch devpad has pushed where PullRequestTarget said. Its status is
	// ok where the forge opened it, and says why not otherwise. It fails
	// with ErrInvalidPullRequest for a title or description devpad won't
	// send, and with ErrForkChanged where the project's fork is no longer
	// the one named.
	OpenPullRequest(ctx context.Context, userID, projectID int64, in PullRequestInput) (OpenedPullRequest, error)
	// ProjectIssues lists the open issues of the project's upstream with
	// the user's token. It fails with ErrInvalidQuery for a search or label
	// devpad won't send.
	ProjectIssues(ctx context.Context, userID, projectID int64, q IssueQuery) (ProjectIssues, error)
	// ProjectIssue reads one issue of the project's upstream with the
	// user's token, with a new task's description quoting it.
	ProjectIssue(ctx context.Context, userID, projectID, number int64) (ProjectIssue, error)
	// TaskIssue reads the issue a task was made from as it is now, from the
	// repository the task was made in. It fails with ErrNoIssue for a task
	// made from none.
	TaskIssue(ctx context.Context, userID, projectID, taskID int64) (ProjectIssue, error)
	// PullRequestStatus reads a pull request devpad opened on the
	// repository at path on host as it is now, with the user's token, as
	// devpad follows it in the background. Its status says why devpad
	// couldn't read it, as for a token the forge rejected, which devpad
	// doesn't send again until the user saves another.
	PullRequestStatus(ctx context.Context, userID int64, host, path string, number int64) (FollowedPullRequest, error)
	// PullRequestText reads the title and description of a pull request
	// devpad opened on the repository at path on host, with the user's
	// token, for the user to edit. Its status says why devpad couldn't.
	PullRequestText(ctx context.Context, userID int64, host, path string, number int64) (ReadPullRequestText, error)
	// EditPullRequest replaces the title and description of a pull request
	// devpad opened on the repository at path on host, with the user's
	// token, at their own request. Its status is ok where the forge took
	// them, and says why not otherwise. It fails with ErrInvalidPullRequest
	// for a title or description devpad won't send.
	EditPullRequest(ctx context.Context, userID int64, host, path string, number int64, edit PullRequestEdit) (Reach, error)
}

type limitKey struct {
	userID int64
	host   string
}

type service struct {
	repo     Repository
	cipher   Cipher
	projects Projects
	tasks    Tasks
	hosts    []Host
	forges   map[string]Forge
	now      func() time.Time

	mu sync.Mutex
	// limited is until when each user's calls to each host wait, after the
	// forge refused one for its rate limit.
	limited map[limitKey]time.Time
	// issues are the issues each user read lately, to answer again for a
	// while without asking, then to ask whether they changed.
	issues map[issueKey]cachedIssue
	// pulls are the answers devpad kept of each pull request it follows,
	// to ask the forge next time only whether they changed.
	pulls map[pullKey]*Conditional
	// rejected is each user's token, sealed as saved, that a forge
	// rejected while devpad followed their pull requests.
	rejected map[limitKey]string
}

// NewService creates the forge service for the given hosts, normally
// KnownHosts().
func NewService(repo Repository, cipher Cipher, projects Projects, tasks Tasks, hosts []Host) (Service, error) {
	forges := make(map[string]Forge, len(hosts))
	for _, h := range hosts {
		f, err := New(h)
		if err != nil {
			return nil, err
		}
		forges[h.Name] = f
	}
	return newService(repo, cipher, projects, tasks, hosts, forges), nil
}

func newService(repo Repository, cipher Cipher, projects Projects, tasks Tasks, hosts []Host, forges map[string]Forge) *service {
	return &service{
		repo:     repo,
		cipher:   cipher,
		projects: projects,
		tasks:    tasks,
		hosts:    hosts,
		forges:   forges,
		now:      time.Now,
		limited:  make(map[limitKey]time.Time),
		issues:   make(map[issueKey]cachedIssue),
		pulls:    make(map[pullKey]*Conditional),
		rejected: make(map[limitKey]string),
	}
}

func (s *service) Accounts(ctx context.Context, userID int64) ([]AccountInfo, error) {
	accounts, err := s.repo.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	byHost := make(map[string]Account, len(accounts))
	for _, a := range accounts {
		byHost[a.Host] = a
	}
	infos := make([]AccountInfo, 0, len(s.hosts))
	for _, h := range s.hosts {
		info := AccountInfo{Host: h.Name, Label: h.Label, Kind: h.Kind}
		if a, ok := byHost[h.Name]; ok {
			s.describe(&info, h, &a)
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// describe fills info from the user's saved account on h.
func (s *service) describe(info *AccountInfo, h Host, a *Account) {
	if token, err := s.cipher.Decrypt(a.Token); err != nil || token == "" {
		info.TokenUnreadable = true
		return
	}
	checked := a.CheckedAt.UTC()
	info.Connected = true
	info.Login = a.Login
	info.ProfileURL = webURL(h, a.Login)
	info.Scopes = a.Scopes
	info.ExpiresAt = a.ExpiresAt
	info.CheckedAt = &checked
}

func (s *service) Connect(ctx context.Context, userID int64, host, token string) (AccountInfo, error) {
	f, ok := s.forges[host]
	if !ok {
		return AccountInfo{}, ErrUnknownHost
	}
	token, err := CheckToken(token)
	if err != nil {
		return AccountInfo{}, err
	}
	// Saving is the user's own request, and a new token may be another
	// account's, so a wait from an earlier answer doesn't hold it back.
	id, err := record(s, userID, host, func() (Identity, error) { return f.Identity(ctx, token) })
	if err != nil {
		return AccountInfo{}, err
	}
	sealed, err := s.cipher.Encrypt(token)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("encrypting forge token: %w", err)
	}
	now := s.now().UTC()
	a := Account{
		UserID:    userID,
		Host:      host,
		Token:     sealed,
		Login:     id.Login,
		Scopes:    id.Scopes,
		ExpiresAt: id.ExpiresAt,
		CheckedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.Save(ctx, a); err != nil {
		return AccountInfo{}, err
	}
	// The new token may be another account's, which sees other issues and
	// pull requests.
	s.forgetIssues(userID, host)
	s.forgetPulls(userID, host)
	info := AccountInfo{Host: host, Label: f.Host().Label, Kind: f.Host().Kind}
	s.describe(&info, f.Host(), &a)
	return info, nil
}

func (s *service) Check(ctx context.Context, userID int64, host string) (AccountInfo, error) {
	f, ok := s.forges[host]
	if !ok {
		return AccountInfo{}, ErrUnknownHost
	}
	a, err := s.repo.Get(ctx, userID, host)
	if err != nil {
		return AccountInfo{}, err
	}
	if a == nil {
		return AccountInfo{}, ErrNotConnected
	}
	token, err := s.cipher.Decrypt(a.Token)
	if err != nil || token == "" {
		return AccountInfo{}, ErrTokenUnreadable
	}
	id, err := call(s, userID, host, func() (Identity, error) { return f.Identity(ctx, token) })
	if err != nil {
		return AccountInfo{}, err
	}
	now := s.now().UTC()
	updated, err := s.repo.UpdateIdentity(ctx, userID, host, a.Token, id, now)
	if err != nil {
		return AccountInfo{}, err
	}
	if updated {
		a.Login, a.Scopes, a.ExpiresAt, a.CheckedAt = id.Login, id.Scopes, id.ExpiresAt, now
	} else {
		// The token was replaced or removed meanwhile. A replacement keeps
		// what its own save recorded, which is what the user has now.
		if a, err = s.repo.Get(ctx, userID, host); err != nil {
			return AccountInfo{}, err
		}
		if a == nil {
			return AccountInfo{}, ErrNotConnected
		}
	}
	info := AccountInfo{Host: host, Label: f.Host().Label, Kind: f.Host().Kind}
	s.describe(&info, f.Host(), a)
	return info, nil
}

func (s *service) Disconnect(ctx context.Context, userID int64, host string) error {
	if _, ok := s.forges[host]; !ok {
		return ErrUnknownHost
	}
	if err := s.repo.Delete(ctx, userID, host); err != nil {
		return err
	}
	s.forgetIssues(userID, host)
	s.forgetPulls(userID, host)
	return nil
}

func (s *service) ProjectRepo(ctx context.Context, userID, projectID int64) (ProjectRepo, error) {
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	if err != nil || t == nil {
		return ProjectRepo{Reach: reach}, err
	}
	out := ProjectRepo{Reach: reach}
	repo, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, t.path) })
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading %s/%s for project %d", t.host.Name, t.path, projectID))
	}
	out.Status = RepoOK
	out.Repo = repoInfo(t.host, repo)
	if remotes.Fork != "" {
		fork, err := s.readFork(ctx, userID, t, repo, remotes.Fork)
		if err != nil {
			return ProjectRepo{}, err
		}
		out.Fork = &fork
	}
	return out, nil
}

// repoInfo is a repository on h as the browser shows it.
func repoInfo(h Host, repo Repo) *RepoInfo {
	info := &RepoInfo{
		Path:          repo.Path,
		URL:           webURL(h, repo.Path),
		DefaultBranch: repo.DefaultBranch,
		Visibility:    repo.Visibility,
		Fork:          repo.Fork,
		Parent:        repo.Parent,
		Access:        repo.Access,
	}
	if repo.Parent != "" {
		info.ParentURL = webURL(h, repo.Parent)
	}
	return info
}

// target is a repository on a forge devpad calls, with the user's token
// for that forge.
type target struct {
	forge Forge
	host  Host
	path  string
	token string
	// login is the token's account, and scopes its scopes, nil where the
	// forge doesn't say, as for a fine-grained GitHub token.
	login  string
	scopes []string
	// sealed is the token as it is saved, which tells one token of the
	// user's from the next.
	sealed string
}

// projectTarget finds the forge of the project's upstream and the user's
// token for it, with the project's remotes. Where it can't, it returns no
// target and says why in reach.
func (s *service) projectTarget(ctx context.Context, userID, projectID int64) (Remotes, *target, Reach, error) {
	remotes, err := s.projects.Remotes(ctx, userID, projectID)
	if err != nil {
		return Remotes{}, nil, Reach{}, err
	}
	if remotes.Upstream == "" {
		return remotes, nil, Reach{Status: RepoNoUpstream}, nil
	}
	remote, err := ParseRemote(remotes.Upstream)
	if err != nil {
		return remotes, nil, Reach{Status: RepoUnrecognized}, nil
	}
	t, reach, err := s.target(ctx, userID, remote.Host, remote.Path)
	return remotes, t, reach, err
}

// target finds the forge of a repository on host and the user's token for
// it. Where it can't, it returns no target and says why in reach.
func (s *service) target(ctx context.Context, userID int64, host, path string) (*target, Reach, error) {
	reach := Reach{Host: host, Path: path}
	f, ok := s.forges[host]
	if !ok {
		reach.Status = RepoUnsupportedHost
		return nil, reach, nil
	}
	h := f.Host()
	reach.Label = h.Label
	a, err := s.repo.Get(ctx, userID, h.Name)
	if err != nil {
		return nil, Reach{}, err
	}
	if a == nil {
		reach.Status = RepoNotConnected
		return nil, reach, nil
	}
	token, err := s.cipher.Decrypt(a.Token)
	if err != nil || token == "" {
		reach.Status = RepoTokenUnreadable
		return nil, reach, nil
	}
	reach.Login = a.Login
	return &target{forge: f, host: h, path: path, token: token, login: a.Login, scopes: a.Scopes, sealed: a.Token}, reach, nil
}

// failed says in reach why a call to the forge failed. An error that means
// nothing to the user, it returns instead.
func (s *service) failed(reach *Reach, err error, doing string) error {
	var limit *RateLimitError
	switch {
	case errors.Is(err, ErrTokenRejected):
		reach.Status = RepoTokenRejected
	case errors.Is(err, ErrRepoNotFound):
		reach.Status = RepoNotFound
	case errors.Is(err, ErrIssueNotFound):
		reach.Status = RepoIssueNotFound
	case errors.Is(err, ErrIssuesDisabled):
		reach.Status = RepoIssuesDisabled
	case errors.Is(err, ErrPullRequestNotFound):
		reach.Status = RepoPullRequestNotFound
	case errors.As(err, &limit):
		reach.Status = RepoRateLimited
		until := limit.Until.UTC()
		reach.RetryAt = &until
	case errors.Is(err, ErrUnavailable):
		log.Printf("forge: %s: %v", doing, err)
		reach.Status = RepoUnavailable
		reach.Message = err.Error()
	default:
		return err
	}
	return nil
}

// call runs a call to the forge for the user, unless the forge refused
// their last one for its rate limit until later, and records it if it
// refuses this one.
func call[T any](s *service, userID int64, host string, fn func() (T, error)) (T, error) {
	s.mu.Lock()
	until, waiting := s.limited[limitKey{userID, host}]
	if waiting && !s.now().Before(until) {
		delete(s.limited, limitKey{userID, host})
		waiting = false
	}
	s.mu.Unlock()
	if waiting {
		var zero T
		return zero, &RateLimitError{Host: host, Until: until}
	}
	return record(s, userID, host, fn)
}

// record runs a call to the forge for the user, recording until when their
// next calls wait if the forge refuses it for its rate limit. Errors with
// no meaning to devpad come back as ErrUnavailable.
func record[T any](s *service, userID int64, host string, fn func() (T, error)) (T, error) {
	v, err := fn()
	var limit *RateLimitError
	switch {
	case err == nil:
		return v, nil
	case errors.As(err, &limit):
		s.mu.Lock()
		s.limited[limitKey{userID, host}] = limit.Until
		s.mu.Unlock()
		return v, err
	case errors.Is(err, ErrTokenRejected), errors.Is(err, ErrRepoNotFound), errors.Is(err, ErrIssueNotFound),
		errors.Is(err, ErrIssuesDisabled), errors.Is(err, ErrPullRequestNotFound), errors.Is(err, errNotModified):
		return v, err
	default:
		return v, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
}

// webURL is the forge's web page for an account or repository path, built
// from the host's own address rather than taken from an answer.
func webURL(h Host, path string) string {
	if path == "" {
		return ""
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return h.WebBase + "/" + strings.Join(segments, "/")
}
