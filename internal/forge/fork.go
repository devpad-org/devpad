package forge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxPullRequestTitleRunes bounds a pull request's title; GitHub's are
	// 256 at most, GitLab's 255 with its "Draft: " prefix taken off.
	MaxPullRequestTitleRunes = 240
	// MaxPullRequestBodyRunes bounds a pull request's description, under
	// GitHub's limit of 65536.
	MaxPullRequestBodyRunes = 60000
)

// ForkError is a repository that can't be the project's fork, saying why as
// a sentence for the user. It matches ErrInvalidFork.
type ForkError struct {
	Message string
}

func (e *ForkError) Error() string { return e.Message }

func (e *ForkError) Is(target error) bool { return target == ErrInvalidFork }

func forkError(format string, args ...any) error {
	return &ForkError{Message: fmt.Sprintf(format, args...)}
}

// ForkInfo is the project's fork as the browser shows it.
type ForkInfo struct {
	Path string `json:"path"`
	URL  string `json:"url"`
	// Problem says why devpad can't push a pull request's branch there:
	// it's gone, isn't a fork of the upstream, or the user can't push to
	// it. Empty where it can.
	Problem string `json:"problem,omitempty"`
}

// readFork reads the project's fork for the Project page, saying in its
// Problem why it can't take a pull request's branch where it can't.
func (s *service) readFork(ctx context.Context, userID int64, t *target, upstream Repo, path string) (ForkInfo, error) {
	fork, problem, err := s.checkFork(ctx, userID, t, upstream, path)
	if err != nil {
		return ForkInfo{}, err
	}
	info := ForkInfo{Path: path, URL: webURL(t.host, path), Problem: problem}
	if problem == "" {
		info.Path, info.URL = fork.Path, webURL(t.host, fork.Path)
	}
	return info, nil
}

// checkFork reads the repository at path on the upstream's forge and says
// why it can't be the project's fork, as what follows its name, empty where
// it can: a fork of the upstream the user can push to. A forge that can't
// be asked is a problem too; only an error with no meaning to the user is
// returned.
func (s *service) checkFork(ctx context.Context, userID int64, t *target, upstream Repo, path string) (Repo, string, error) {
	fork, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, path) })
	if err != nil {
		reach := Reach{Host: t.host.Name, Label: t.host.Label, Path: path, Login: t.login}
		if err := s.failed(&reach, err, fmt.Sprintf("reading the fork %s/%s", t.host.Name, path)); err != nil {
			return Repo{}, "", err
		}
		return Repo{}, reach.Problem(), nil
	}
	return fork, forkProblem(t, upstream, fork), nil
}

// forkProblem says why fork can't be the project's fork, as what follows
// its name, empty where it can.
func forkProblem(t *target, upstream, fork Repo) string {
	switch {
	case strings.EqualFold(fork.Path, upstream.Path):
		return "it's the upstream itself; leave the fork empty to push to the upstream"
	case !fork.Fork || !strings.EqualFold(fork.Parent, upstream.Path):
		return fmt.Sprintf("it isn't a fork of %s", upstream.Path)
	case fork.Access != AccessWrite && fork.Access != AccessAdmin:
		return fmt.Sprintf("your %s account %s can't push to it", t.host.Label, t.login)
	}
	return ""
}

func (s *service) SetProjectFork(ctx context.Context, userID, projectID int64, input string) (ProjectRepo, error) {
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	if err != nil {
		return ProjectRepo{}, err
	}
	input = strings.TrimSpace(input)
	if input == "" {
		if err := s.projects.SetFork(ctx, userID, projectID, remotes.Upstream, ""); err != nil {
			return ProjectRepo{}, err
		}
		return s.ProjectRepo(ctx, userID, projectID)
	}
	if t == nil {
		return ProjectRepo{}, forkError("Devpad can't check the fork: %s.", reach.Problem())
	}
	path, err := forkPathFrom(input, t.host)
	if err != nil {
		return ProjectRepo{}, err
	}
	upstream, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, t.path) })
	if err != nil {
		return ProjectRepo{}, err
	}
	fork, problem, err := s.checkFork(ctx, userID, t, upstream, path)
	if err != nil {
		return ProjectRepo{}, err
	}
	if problem != "" {
		return ProjectRepo{}, forkError("Devpad can't use %s as the project's fork: %s.", path, problem)
	}
	return s.keepFork(ctx, userID, projectID, remotes, t, reach, upstream, fork)
}

func (s *service) CreateProjectFork(ctx context.Context, userID, projectID int64) (ProjectRepo, error) {
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	if err != nil {
		return ProjectRepo{}, err
	}
	if t == nil {
		return ProjectRepo{}, forkError("Devpad can't fork the upstream: %s.", reach.Problem())
	}
	upstream, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, t.path) })
	if err != nil {
		return ProjectRepo{}, err
	}
	fork, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.CreateFork(ctx, t.token, upstream.Path) })
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 {
		log.Printf("forge: forking %s/%s for project %d: %v", t.host.Name, upstream.Path, projectID, err)
		return ProjectRepo{}, forkError("%s refused to fork %s: %s", t.host.Label, upstream.Path, refusal(t, apiErr))
	}
	if err != nil {
		return ProjectRepo{}, err
	}
	// The forge's answer names the fork. A fork it is still making may not
	// be readable yet, so devpad takes the answer's word for what it is,
	// and a fork in the user's own account for one they can push to.
	if !fork.Fork || !strings.EqualFold(fork.Parent, upstream.Path) {
		return ProjectRepo{}, forkError("%s answered with %s, which isn't a fork of %s.", t.host.Label, fork.Path, upstream.Path)
	}
	return s.keepFork(ctx, userID, projectID, remotes, t, reach, upstream, fork)
}

func (s *service) UseParentAsUpstream(ctx context.Context, userID, projectID int64) (ProjectRepo, error) {
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	if err != nil {
		return ProjectRepo{}, err
	}
	if t == nil {
		return ProjectRepo{}, forkError("Devpad can't read the upstream: %s.", reach.Problem())
	}
	fork, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, t.path) })
	if err != nil {
		return ProjectRepo{}, err
	}
	if !fork.Fork || fork.Parent == "" {
		return ProjectRepo{}, forkError("%s isn't a fork of a repository your %s account can see, so there's nothing for it to contribute to.", fork.Path, t.host.Label)
	}
	parent, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, fork.Parent) })
	if errors.Is(err, ErrRepoNotFound) {
		return ProjectRepo{}, forkError("Your %s account can't see %s, the repository %s is a fork of.", t.host.Label, fork.Parent, fork.Path)
	}
	if err != nil {
		return ProjectRepo{}, err
	}
	// The old upstream is to be the project's fork, so it must be one the
	// project could have chosen: a fork of the parent the user can push to.
	if problem := forkProblem(t, parent, fork); problem != "" {
		return ProjectRepo{}, forkError("Devpad can't make %s the project's fork: %s.", fork.Path, problem)
	}
	upstreamURL, err := WithPath(remotes.Upstream, parent.Path)
	if err != nil {
		return ProjectRepo{}, forkError("Devpad can't write a URL for %s the way the upstream's is written.", parent.Path)
	}
	if err := s.projects.MoveUpstream(ctx, userID, projectID, remotes.Upstream, upstreamURL, fork.Path); err != nil {
		return ProjectRepo{}, err
	}
	return s.ProjectRepo(ctx, userID, projectID)
}

// keepFork makes fork, which devpad has checked, the project's fork, and
// says how the project's forge repository then stands.
func (s *service) keepFork(ctx context.Context, userID, projectID int64, remotes Remotes, t *target, reach Reach, upstream, fork Repo) (ProjectRepo, error) {
	if err := s.projects.SetFork(ctx, userID, projectID, remotes.Upstream, fork.Path); err != nil {
		return ProjectRepo{}, err
	}
	out := ProjectRepo{Reach: reach, Repo: repoInfo(t.host, upstream), Fork: &ForkInfo{Path: fork.Path, URL: webURL(t.host, fork.Path)}}
	out.Status = RepoOK
	return out, nil
}

// forkPathFrom reads a fork's path on h from what the user entered: its
// path, such as me/widget, or its URL, which must be on h.
func forkPathFrom(input string, h Host) (string, error) {
	if strings.Contains(input, ":") {
		remote, err := ParseRemote(input)
		if err != nil {
			return "", forkError("%q doesn't name a repository; enter the fork as owner/name.", cleanText(input, 80))
		}
		if remote.Host != h.Name {
			return "", forkError("The fork must be on %s, as the upstream is, not on %s.", h.Name, remote.Host)
		}
		input = remote.Path
	}
	path := strings.TrimSuffix(strings.Trim(input, "/"), ".git")
	if !validPath(path) || (h.Kind == KindGitHub && strings.Count(path, "/") != 1) {
		return "", forkError("Enter the fork as owner/name, the way %s names it.", h.Label)
	}
	return path, nil
}

// refusal says why a forge refused a write, adding what to do where devpad
// knows: GitHub refuses a fine-grained token, which devpad knows by its
// unknown scopes, a fork of or pull request on a repository the account
// isn't a member of.
func refusal(t *target, apiErr *APIError) string {
	msg := apiErr.Message
	if msg == "" {
		msg = fmt.Sprintf("it answered %d", apiErr.Status)
	}
	if t.host.Kind == KindGitHub && t.scopes == nil && apiErr.Status == 403 {
		msg += ". GitHub doesn't let a fine-grained token write to a repository your account isn't a member of: connect a classic token under Settings > Forges"
	}
	return msg
}

// PullRequestTarget is where a project's pull requests go.
type PullRequestTarget struct {
	// Reach is the upstream: its Path as the upstream URL has it, and a
	// status of ok only where a pull request can open.
	Reach
	// Repo is the upstream as its forge names it, and RepoURL its page.
	Repo    string `json:"repo,omitempty"`
	RepoURL string `json:"repoUrl,omitempty"`
	// HeadRepo is where devpad pushes a pull request's branch: the
	// project's fork, or the upstream itself. HeadRepoURL is its page.
	HeadRepo    string `json:"headRepo,omitempty"`
	HeadRepoURL string `json:"headRepoUrl,omitempty"`
	// ViaFork says HeadRepo is the project's fork.
	ViaFork bool `json:"viaFork"`
}

func (s *service) PullRequestTarget(ctx context.Context, userID, projectID int64) (PullRequestTarget, error) {
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	out := PullRequestTarget{Reach: reach}
	if err != nil || t == nil {
		return out, err
	}
	upstream, err := call(s, userID, t.host.Name, func() (Repo, error) { return t.forge.Repo(ctx, t.token, t.path) })
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading %s/%s for project %d", t.host.Name, t.path, projectID))
	}
	out.Repo, out.RepoURL = upstream.Path, webURL(t.host, upstream.Path)
	if remotes.Fork != "" {
		// The fork as the project keeps it, which devpad pushes to and
		// opens the pull request from.
		_, problem, err := s.checkFork(ctx, userID, t, upstream, remotes.Fork)
		if err != nil {
			return out, err
		}
		out.HeadRepo, out.HeadRepoURL, out.ViaFork = remotes.Fork, webURL(t.host, remotes.Fork), true
		if problem != "" {
			out.Status = RepoForkInvalid
			out.Message = fmt.Sprintf("devpad can't push to the project's fork %s: %s", remotes.Fork, problem)
			return out, nil
		}
		out.Status = RepoOK
		return out, nil
	}
	out.HeadRepo, out.HeadRepoURL = upstream.Path, out.RepoURL
	if upstream.Access != AccessWrite && upstream.Access != AccessAdmin {
		out.Status = RepoNoPushAccess
		return out, nil
	}
	out.Status = RepoOK
	return out, nil
}

// PullRequestInput is a pull request to open on a project's upstream from a
// branch devpad has pushed.
type PullRequestInput struct {
	// Fork is the project's fork the branch was pushed to, as
	// PullRequestTarget named it; empty where it went to the upstream.
	Fork string
	// Branch is the branch pushed, and Base the upstream's branch the pull
	// request goes into.
	Branch string
	Base   string
	Title  string
	Body   string
	Draft  bool
}

// OpenedPullRequest is a pull request the forge opened, or why it didn't.
type OpenedPullRequest struct {
	// Reach is the upstream, with its Path as the upstream URL has it,
	// which the pull request is on.
	Reach
	Number int64
	URL    string
	Draft  bool
	// HeadRepo is the repository its branch is on.
	HeadRepo string
	// Existing is the pull request open from the branch into the base
	// already, where the forge refused another for it and devpad found it.
	Existing *PullRequestRef
}

// PullRequestRef names a pull request on a forge.
type PullRequestRef struct {
	Number int64
	URL    string
	// Own says the forge names the user's own account as the one that
	// opened it, and Draft that it is a draft.
	Own   bool
	Draft bool
}

func (s *service) OpenPullRequest(ctx context.Context, userID, projectID int64, in PullRequestInput) (OpenedPullRequest, error) {
	title, body, err := cleanPullRequest(in.Title, in.Body)
	if err != nil {
		return OpenedPullRequest{}, err
	}
	if !validBranch(in.Branch) || !validBranch(in.Base) {
		return OpenedPullRequest{}, fmt.Errorf("%w: branch names must be one line", ErrInvalidPullRequest)
	}
	remotes, t, reach, err := s.projectTarget(ctx, userID, projectID)
	out := OpenedPullRequest{Reach: reach}
	if err != nil || t == nil {
		return out, err
	}
	if !strings.EqualFold(in.Fork, remotes.Fork) {
		return out, ErrForkChanged
	}
	head := t.path
	if in.Fork != "" {
		head = in.Fork
	}
	out.HeadRepo = head
	spec := PullRequestSpec{
		HeadRepo: head,
		Branch:   in.Branch,
		Base:     in.Base,
		Title:    title,
		Body:     body,
		Draft:    in.Draft,
		// A fork in an organization can't let the upstream's maintainers
		// push to it on GitHub, which refuses the pull request that asks.
		MaintainerEdits: in.Fork != "" && ownedBy(in.Fork, t.login),
	}
	pr, err := call(s, userID, t.host.Name, func() (PullRequest, error) { return t.forge.OpenPullRequest(ctx, t.token, t.path, spec) })
	var (
		exists *PullRequestExistsError
		apiErr *APIError
	)
	switch {
	case errors.As(err, &exists):
		out.Status = RepoPullRequestExists
		out.Message = fmt.Sprintf("a pull request is open from %s on %s already", in.Branch, head)
		if exists.Number > 0 {
			out.Existing = &PullRequestRef{
				Number: exists.Number,
				URL:    pullRequestURL(t.host, t.path, exists.Number),
				Own:    t.login != "" && strings.EqualFold(exists.Author, t.login),
				Draft:  exists.Draft,
			}
			out.Message = fmt.Sprintf("pull request #%d is open from %s on %s already: %s", exists.Number, in.Branch, head, out.Existing.URL)
		}
		return out, nil
	case errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500:
		log.Printf("forge: opening a pull request on %s/%s for project %d: %v", t.host.Name, t.path, projectID, err)
		out.Status, out.Message = RepoRefused, refusal(t, apiErr)
		return out, nil
	case err != nil:
		return out, s.failed(&out.Reach, err, fmt.Sprintf("opening a pull request on %s/%s for project %d", t.host.Name, t.path, projectID))
	}
	out.Status = RepoOK
	out.Number, out.Draft = pr.Number, pr.Draft
	out.URL = pullRequestURL(t.host, t.path, pr.Number)
	return out, nil
}

// ownedBy reports whether the repository at path is in login's own
// account.
func ownedBy(path, login string) bool {
	owner, _, _ := strings.Cut(path, "/")
	return login != "" && strings.EqualFold(owner, login)
}

// validBranch reports whether a branch can be named to a forge: one line,
// as git's own names are.
func validBranch(name string) bool {
	return name != "" && len(name) <= 255 && !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

// CheckPullRequest says why devpad won't send a pull request's title or
// description, with ErrInvalidPullRequest, and nil where it will. It is
// what OpenPullRequest checks, for a caller to ask before it pushes the
// branch of a pull request that couldn't open.
func CheckPullRequest(title, body string) error {
	_, _, err := cleanPullRequest(title, body)
	return err
}

// cleanPullRequest checks a pull request's title and description: a title
// of one line, and a description cleaned as an issue's is, of characters
// that can hide text or reorder what's shown, each no longer than a forge
// takes.
func cleanPullRequest(title, body string) (string, string, error) {
	title = strings.TrimSpace(title)
	switch {
	case title == "":
		return "", "", fmt.Errorf("%w: give it a title", ErrInvalidPullRequest)
	case utf8.RuneCountInString(title) > MaxPullRequestTitleRunes:
		return "", "", fmt.Errorf("%w: the title is longer than %d characters", ErrInvalidPullRequest, MaxPullRequestTitleRunes)
	case strings.ContainsFunc(title, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}):
		return "", "", fmt.Errorf("%w: the title must be one line of text", ErrInvalidPullRequest)
	}
	if utf8.RuneCountInString(body) > MaxPullRequestBodyRunes {
		return "", "", fmt.Errorf("%w: the description is longer than %d characters", ErrInvalidPullRequest, MaxPullRequestBodyRunes)
	}
	body, _ = cleanBody(strings.TrimSpace(body), MaxPullRequestBodyRunes)
	return title, body, nil
}
