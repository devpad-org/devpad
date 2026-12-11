// Package forge connects devpad to the forges projects are hosted on, such
// as GitHub and GitLab, through their APIs.
//
// A user connects a forge by saving an API token for its host under
// Settings > Forges. The token is sealed with the server's encryption
// cipher, never sent back to the browser, and never put in a container,
// workspace or agent: only devpad's host calls a forge's API, and only with
// the token of the user whose project or request it is.
//
// Devpad calls only the hosts it knows (KnownHosts). It never takes a host
// from a project's upstream URL alone, which would let anyone with a
// project aim devpad's server at its own network: an upstream on another
// host is simply not supported.
//
// Everything a forge answers is untrusted. Logins and repository paths are
// shown as text, links to them are built from the host's own web address
// rather than taken from the answer, and the forge's error messages are
// cut short and stripped of control characters before anyone sees them.
package forge

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Kind is the API a forge host speaks.
type Kind string

const (
	KindGitHub Kind = "github"
	KindGitLab Kind = "gitlab"
)

// Host is a forge host devpad may call.
type Host struct {
	// Name is the host as it appears in remote URLs, such as github.com.
	Name string
	// Label names the forge to the user, such as GitHub.
	Label string
	Kind  Kind
	// APIBase is the API's base URL, without a trailing slash.
	APIBase string
	// WebBase is the forge's web address, without a trailing slash, which
	// links to accounts and repositories are built from.
	WebBase string
}

// KnownHosts are the forge hosts devpad calls. An admin will be able to add
// self-hosted ones; until then these are all.
func KnownHosts() []Host {
	return []Host{
		{Name: "github.com", Label: "GitHub", Kind: KindGitHub, APIBase: "https://api.github.com", WebBase: "https://github.com"},
		{Name: "gitlab.com", Label: "GitLab", Kind: KindGitLab, APIBase: "https://gitlab.com/api/v4", WebBase: "https://gitlab.com"},
	}
}

// Identity is who a token belongs to, as the forge says.
type Identity struct {
	Login string
	// Scopes are the token's scopes; nil where the forge doesn't say, as
	// for a fine-grained GitHub token.
	Scopes []string
	// ExpiresAt is when the token stops working; nil where it doesn't
	// expire or the forge doesn't say.
	ExpiresAt *time.Time
}

// Access is what the token's account may do in a repository.
type Access string

const (
	AccessNone  Access = "none"
	AccessRead  Access = "read"
	AccessWrite Access = "write"
	// AccessAdmin is GitHub's maintain or admin role, or GitLab's
	// maintainer or owner.
	AccessAdmin Access = "admin"
)

// Repo is a forge repository as the token's account sees it. Path is the
// full path on the host, such as org/repo or group/subgroup/project.
type Repo struct {
	Path          string
	DefaultBranch string
	// Visibility is public, private or internal (visible to everyone
	// signed in to the forge).
	Visibility string
	Fork       bool
	// Parent is the path of the repository this one is a fork of; empty
	// when it isn't a fork or the token can't see the parent.
	Parent string
	Access Access
}

// Forge is one forge host's API, called with a user's token.
type Forge interface {
	Host() Host
	// Identity checks the token and says whose it is. It fails with
	// ErrTokenRejected when the forge refuses the token.
	Identity(ctx context.Context, token string) (Identity, error)
	// Repo reads a repository by path. It fails with ErrRepoNotFound when
	// there's no such repository or the token can't see it.
	Repo(ctx context.Context, token, path string) (Repo, error)
}

// New returns the API client for a host.
func New(h Host) (Forge, error) {
	switch h.Kind {
	case KindGitHub:
		return newGitHub(h), nil
	case KindGitLab:
		return newGitLab(h), nil
	default:
		return nil, fmt.Errorf("forge host %s: unknown kind %q", h.Name, h.Kind)
	}
}

var (
	// ErrUnknownHost is a host devpad doesn't call.
	ErrUnknownHost = errors.New("devpad doesn't work with this forge host")
	// ErrNoToken is an empty token.
	ErrNoToken = errors.New("no token")
	// ErrNotConnected is a host the user has saved no token for.
	ErrNotConnected = errors.New("no token is saved for this forge")
	// ErrInvalidToken is a token that can't be one: too long, or with
	// characters no forge token has.
	ErrInvalidToken = errors.New("that doesn't look like an API token: paste the token itself, with no spaces")
	// ErrTokenUnreadable is a saved token that can no longer be decrypted,
	// as after the server's encryption key changed.
	ErrTokenUnreadable = errors.New("the saved token can no longer be read; enter it again")
	// ErrTokenRejected is a token the forge refused: wrong, expired or
	// revoked.
	ErrTokenRejected = errors.New("the forge rejected the token; it may be wrong, expired or revoked")
	// ErrRepoNotFound is a repository that doesn't exist or that the token
	// can't see.
	ErrRepoNotFound = errors.New("no such repository, or the token can't see it")
	// ErrRateLimited is the forge refusing calls for now; see RateLimitError.
	ErrRateLimited = errors.New("rate limited")
	// ErrProjectNotFound is a project that doesn't exist or isn't the user's.
	ErrProjectNotFound = errors.New("project not found")
)

// RateLimitError is the forge refusing calls until Until. It matches
// ErrRateLimited.
type RateLimitError struct {
	Host  string
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%s's API rate limit is reached until %s", e.Host, e.Until.UTC().Format(time.RFC3339))
}

func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// APIError is an answer from the forge that devpad has no meaning for. Its
// message is the forge's, cut short and with control characters removed.
type APIError struct {
	Host    string
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s answered %d", e.Host, e.Status)
	}
	return fmt.Sprintf("%s answered %d: %s", e.Host, e.Status, e.Message)
}
