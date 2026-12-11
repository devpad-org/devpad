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

// Projects reads projects for the forge service.
type Projects interface {
	// Upstream returns the upstream URL of a project the user owns, empty
	// when it has none. It fails with ErrProjectNotFound for a project that
	// doesn't exist or isn't the user's.
	Upstream(ctx context.Context, userID, projectID int64) (string, error)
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
)

// ProjectRepo is a project's upstream as its forge has it.
type ProjectRepo struct {
	Status ProjectRepoStatus `json:"status"`
	// Host is the upstream's host, set for every status but no_upstream
	// and unrecognized.
	Host string `json:"host,omitempty"`
	// Label names the forge, for a host devpad knows.
	Label string `json:"label,omitempty"`
	// Path is the repository's path on the host, as the upstream URL has it.
	Path string `json:"path,omitempty"`
	// Login is the account whose token devpad read the repository with.
	Login   string     `json:"login,omitempty"`
	Repo    *RepoInfo  `json:"repo,omitempty"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
	Message string     `json:"message,omitempty"`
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
	// user's token.
	ProjectRepo(ctx context.Context, userID, projectID int64) (ProjectRepo, error)
}

type limitKey struct {
	userID int64
	host   string
}

type service struct {
	repo     Repository
	cipher   Cipher
	projects Projects
	hosts    []Host
	forges   map[string]Forge
	now      func() time.Time

	mu sync.Mutex
	// limited is until when each user's calls to each host wait, after the
	// forge refused one for its rate limit.
	limited map[limitKey]time.Time
}

// NewService creates the forge service for the given hosts, normally
// KnownHosts().
func NewService(repo Repository, cipher Cipher, projects Projects, hosts []Host) (Service, error) {
	forges := make(map[string]Forge, len(hosts))
	for _, h := range hosts {
		f, err := New(h)
		if err != nil {
			return nil, err
		}
		forges[h.Name] = f
	}
	return newService(repo, cipher, projects, hosts, forges), nil
}

func newService(repo Repository, cipher Cipher, projects Projects, hosts []Host, forges map[string]Forge) *service {
	return &service{
		repo:     repo,
		cipher:   cipher,
		projects: projects,
		hosts:    hosts,
		forges:   forges,
		now:      time.Now,
		limited:  make(map[limitKey]time.Time),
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
	return s.repo.Delete(ctx, userID, host)
}

func (s *service) ProjectRepo(ctx context.Context, userID, projectID int64) (ProjectRepo, error) {
	upstream, err := s.projects.Upstream(ctx, userID, projectID)
	if err != nil {
		return ProjectRepo{}, err
	}
	if upstream == "" {
		return ProjectRepo{Status: RepoNoUpstream}, nil
	}
	remote, err := ParseRemote(upstream)
	if err != nil {
		return ProjectRepo{Status: RepoUnrecognized}, nil
	}
	out := ProjectRepo{Host: remote.Host, Path: remote.Path}
	f, ok := s.forges[remote.Host]
	if !ok {
		out.Status = RepoUnsupportedHost
		return out, nil
	}
	h := f.Host()
	out.Label = h.Label

	a, err := s.repo.Get(ctx, userID, h.Name)
	if err != nil {
		return ProjectRepo{}, err
	}
	if a == nil {
		out.Status = RepoNotConnected
		return out, nil
	}
	token, err := s.cipher.Decrypt(a.Token)
	if err != nil || token == "" {
		out.Status = RepoTokenUnreadable
		return out, nil
	}
	out.Login = a.Login

	repo, err := call(s, userID, h.Name, func() (Repo, error) { return f.Repo(ctx, token, remote.Path) })
	var limit *RateLimitError
	switch {
	case err == nil:
		out.Status = RepoOK
		out.Repo = &RepoInfo{
			Path:          repo.Path,
			URL:           webURL(h, repo.Path),
			DefaultBranch: repo.DefaultBranch,
			Visibility:    repo.Visibility,
			Fork:          repo.Fork,
			Parent:        repo.Parent,
			Access:        repo.Access,
		}
		if repo.Parent != "" {
			out.Repo.ParentURL = webURL(h, repo.Parent)
		}
	case errors.Is(err, ErrTokenRejected):
		out.Status = RepoTokenRejected
	case errors.Is(err, ErrRepoNotFound):
		out.Status = RepoNotFound
	case errors.As(err, &limit):
		out.Status = RepoRateLimited
		until := limit.Until.UTC()
		out.RetryAt = &until
	case errors.Is(err, ErrUnavailable):
		log.Printf("forge: reading %s/%s for project %d: %v", h.Name, remote.Path, projectID, err)
		out.Status = RepoUnavailable
		out.Message = err.Error()
	default:
		return ProjectRepo{}, err
	}
	return out, nil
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
	case errors.Is(err, ErrTokenRejected), errors.Is(err, ErrRepoNotFound):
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
