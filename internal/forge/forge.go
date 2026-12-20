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

// IssueState is whether an issue is open or closed.
type IssueState string

const (
	IssueOpen   IssueState = "open"
	IssueClosed IssueState = "closed"
)

// Issue is an issue on a forge. Everything in it but its number was written
// by someone on the forge, anyone at all on a public repository: devpad
// shows it as text, and it reaches an agent only quoted, naming its author,
// when the user puts it in a task.
type Issue struct {
	Number int64
	// Title is one line, cut short.
	Title string
	// Body is the issue's description in Markdown, with control characters
	// removed and cut to maxIssueBodyRunes; BodyCut says it was. Lists
	// leave it empty.
	Body    string
	BodyCut bool
	State   IssueState
	// Author is the login of who opened the issue; empty where the forge
	// gives none devpad can read.
	Author string
	Labels []string
	// Comments counts the comments on the issue.
	Comments int
	// Confidential is a GitLab issue only the project's members can see.
	Confidential bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// IssueQuery picks which of a repository's open issues to list.
type IssueQuery struct {
	// Search is words the issue's title or description has.
	Search string
	// Label is a label the issue has.
	Label string
	// Page is the page of the forge's list to start at, counting from 1:
	// 1, or the Next of the page before. It counts the forge's pages, not
	// devpad's, as one page of devpad's can read several of the forge's.
	Page int
}

// IssuePage is one page of a repository's open issues: newest first, or
// best match first for a search.
type IssuePage struct {
	Issues []Issue
	// Next is the Page to ask for the page after this one, 0 when none
	// follows. A page can be short, even empty, and still have a Next.
	Next int
}

// PullRequestSpec is a pull request (a merge request, on GitLab) to open on
// a repository.
type PullRequestSpec struct {
	// HeadRepo is the path of the repository its branch is on: a fork of
	// the repository, or the repository itself.
	HeadRepo string
	// Branch is the branch on HeadRepo it proposes.
	Branch string
	// Base is the repository's branch it goes into.
	Base  string
	Title string
	Body  string
	Draft bool
	// MaintainerEdits lets the repository's maintainers push to the branch
	// on the fork, as GitHub's "Allow edits by maintainers" and GitLab's
	// "Allow commits from members who can merge" do.
	MaintainerEdits bool
}

// PullRequest is a pull request a forge opened.
type PullRequest struct {
	Number int64
	Draft  bool
}

// PullRequestExistsError is the forge refusing a pull request because one is
// open from its branch into its base already. Number is that one's, 0 where
// devpad couldn't find it, Author the login of the account that opened it
// and Draft whether it is a draft, as the forge says. It matches
// ErrPullRequestExists.
type PullRequestExistsError struct {
	Number int64
	Author string
	Draft  bool
}

func (e *PullRequestExistsError) Error() string {
	if e.Number == 0 {
		return ErrPullRequestExists.Error()
	}
	return fmt.Sprintf("%s: #%d", ErrPullRequestExists, e.Number)
}

func (e *PullRequestExistsError) Is(target error) bool { return target == ErrPullRequestExists }

// Forge is one forge host's API, called with a user's token.
type Forge interface {
	Host() Host
	// Identity checks the token and says whose it is. It fails with
	// ErrTokenRejected when the forge refuses the token.
	Identity(ctx context.Context, token string) (Identity, error)
	// Repo reads a repository by path. It fails with ErrRepoNotFound when
	// there's no such repository or the token can't see it.
	Repo(ctx context.Context, token, path string) (Repo, error)
	// Issues lists a repository's open issues, never its pull requests or
	// merge requests, without their bodies. It fails with ErrRepoNotFound
	// as Repo does, and with ErrIssuesDisabled where the repository has
	// issues turned off.
	Issues(ctx context.Context, token, path string, q IssueQuery) (IssuePage, error)
	// Issue reads one issue of a repository by number, and the tag of the
	// answer for asking again. Given the tag of an answer the caller kept,
	// it fails with errNotModified when the forge says the issue hasn't
	// changed, which doesn't count against the forge's rate limit. It fails
	// with ErrIssueNotFound where the repository has no such issue that the
	// token can see, or the number is a pull request's.
	Issue(ctx context.Context, token, path string, number int64, etag string) (Issue, string, error)
	// CreateFork forks a repository into the token's own account and
	// returns the fork as the forge has it so far: the forge goes on making
	// it after it answers, so the fork may take a while to have the
	// repository's commits. Where the account has a fork of it already, it
	// returns that one. It fails with ErrRepoNotFound as Repo does.
	CreateFork(ctx context.Context, token, path string) (Repo, error)
	// OpenPullRequest opens a pull request on the repository at path. It
	// fails with a *PullRequestExistsError where one is open from the
	// branch into the base already, with ErrRepoNotFound as Repo does, and
	// with an *APIError where the forge refuses it, as for a base branch it
	// doesn't have or a branch with nothing the base lacks.
	OpenPullRequest(ctx context.Context, token, path string, spec PullRequestSpec) (PullRequest, error)
	// PullRequestStatus reads a pull request of the repository at path as
	// it is now: open, closed or merged, its maintainers' decision and its
	// checks. Given the answers a read kept in cond, it asks the forge only
	// whether they changed. It fails with ErrPullRequestNotFound where the
	// repository has no such pull request that the token can see.
	PullRequestStatus(ctx context.Context, token, path string, number int64, cond *Conditional) (PullRequestStatus, error)
	// PullRequestText reads a pull request's title and description. It
	// fails with ErrPullRequestNotFound as PullRequestStatus does.
	PullRequestText(ctx context.Context, token, path string, number int64) (PullRequestText, error)
	// EditPullRequest replaces a pull request's title and description. It
	// fails with ErrPullRequestNotFound as PullRequestStatus does, and with
	// an *APIError where the forge refuses it.
	EditPullRequest(ctx context.Context, token, path string, number int64, edit PullRequestEdit) error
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
	// ErrProjectBusy is a project that can't change as asked just now,
	// such as while it syncs from its upstream; its message says why.
	ErrProjectBusy = errors.New("the project is busy")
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
	// ErrTaskNotFound is a task that doesn't exist or isn't the user's.
	ErrTaskNotFound = errors.New("task not found")
	// ErrNoIssue is a task that wasn't made from an issue.
	ErrNoIssue = errors.New("the task wasn't made from an issue")
	// ErrIssueNotFound is an issue that doesn't exist, that the token can't
	// see, or whose number is a pull request's.
	ErrIssueNotFound = errors.New("no such issue, or the token can't see it")
	// ErrIssuesDisabled is a repository with issues turned off.
	ErrIssuesDisabled = errors.New("the repository has issues turned off")
	// ErrInvalidQuery is a search or label devpad won't send.
	ErrInvalidQuery = errors.New("invalid issue search")
	// ErrPullRequestExists is a pull request open from a branch already.
	ErrPullRequestExists = errors.New("a pull request is open from this branch already")
	// ErrInvalidFork is a repository that can't be the project's fork: no
	// fork of the upstream, one the user can't push to, or a path devpad
	// can't read.
	ErrInvalidFork = errors.New("invalid fork")
	// ErrUpstreamChanged is the project's upstream moving while devpad
	// checked its fork.
	ErrUpstreamChanged = errors.New("the project's upstream changed meanwhile; try again")
	// ErrForkChanged is the project's fork changing while devpad opened a
	// pull request from it.
	ErrForkChanged = errors.New("the project's fork changed meanwhile; try again")
	// ErrInvalidPullRequest is a pull request devpad won't send: no title,
	// or a title or description too long or with characters a forge
	// doesn't take.
	ErrInvalidPullRequest = errors.New("invalid pull request")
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
