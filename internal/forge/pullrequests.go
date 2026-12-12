package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The forge's writes devpad makes, each only as the user's own request:
// forking the upstream into their account, and opening a pull request on it.

func (g *gitHub) CreateFork(ctx context.Context, token, path string) (Repo, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok {
		return Repo{}, ErrRepoNotFound
	}
	// With no organization named, GitHub forks into the token's own
	// account, and answers with the fork the account has where it has one.
	var fork gitHubRepoAnswer
	_, err := g.c.post(ctx, token, gitHubRepoAPI(owner, name)+"/forks", struct{}{}, &fork)
	if errors.Is(err, errNotFound) {
		return Repo{}, ErrRepoNotFound
	}
	if err != nil {
		return Repo{}, err
	}
	if !validPath(fork.FullName) || strings.Count(fork.FullName, "/") != 1 {
		return Repo{}, fmt.Errorf("%s named the fork %q, which devpad can't read", g.c.host.Name, cleanText(fork.FullName, 80))
	}
	return fork.repo(fork.FullName), nil
}

func (g *gitHub) OpenPullRequest(ctx context.Context, token, path string, spec PullRequestSpec) (PullRequest, error) {
	owner, name, ok := gitHubRepo(path)
	headOwner, headName, headOK := gitHubRepo(spec.HeadRepo)
	if !ok || !headOK {
		return PullRequest{}, ErrRepoNotFound
	}
	body := map[string]any{
		"title": spec.Title,
		"body":  spec.Body,
		"head":  spec.Branch,
		"base":  spec.Base,
		"draft": spec.Draft,
	}
	if !strings.EqualFold(spec.HeadRepo, path) {
		// From a fork, the branch is named with the fork's owner, and with
		// the fork's name too where the repository's owner owns the fork.
		body["head"] = headOwner + ":" + spec.Branch
		if strings.EqualFold(headOwner, owner) {
			body["head_repo"] = headName
		}
		body["maintainer_can_modify"] = spec.MaintainerEdits
	}
	var answer struct {
		Number int64 `json:"number"`
		Draft  bool  `json:"draft"`
	}
	_, err := g.c.post(ctx, token, gitHubRepoAPI(owner, name)+"/pulls", body, &answer)
	var apiErr *APIError
	switch {
	case errors.Is(err, errNotFound):
		return PullRequest{}, ErrRepoNotFound
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity:
		// GitHub refuses a second pull request from a branch as it refuses
		// anything else wrong with one, so devpad asks whether one is open.
		if exists, findErr := g.openPullRequestFrom(ctx, token, owner, name, headOwner, spec); findErr == nil && exists != nil {
			return PullRequest{}, exists
		}
		return PullRequest{}, err
	case err != nil:
		return PullRequest{}, err
	}
	if answer.Number <= 0 {
		return PullRequest{}, fmt.Errorf("%s gave no number for the pull request", g.c.host.Name)
	}
	return PullRequest{Number: answer.Number, Draft: answer.Draft}, nil
}

// openPullRequestFrom finds the open pull request on owner/name from
// spec's branch of its head repository into its base, nil when there's
// none. GitHub lists them by the head's owner and branch, which another of
// that owner's forks can have too, so devpad reads what each one says of
// itself rather than take the first.
func (g *gitHub) openPullRequestFrom(ctx context.Context, token, owner, name, headOwner string, spec PullRequestSpec) (*PullRequestExistsError, error) {
	v := url.Values{}
	v.Set("state", "open")
	v.Set("head", headOwner+":"+spec.Branch)
	v.Set("base", spec.Base)
	v.Set("per_page", "20")
	var items []struct {
		Number int64 `json:"number"`
		Draft  bool  `json:"draft"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			Ref  string `json:"ref"`
			Repo *struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if _, err := g.c.get(ctx, token, gitHubRepoAPI(owner, name)+"/pulls?"+v.Encode(), &items); err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Number > 0 && it.Head.Ref == spec.Branch && it.Base.Ref == spec.Base &&
			it.Head.Repo != nil && strings.EqualFold(it.Head.Repo.FullName, spec.HeadRepo) {
			return &PullRequestExistsError{Number: it.Number, Author: it.User.Login, Draft: it.Draft}, nil
		}
	}
	return nil, nil
}

func (g *gitLab) CreateFork(ctx context.Context, token, path string) (Repo, error) {
	if !validPath(path) {
		return Repo{}, ErrRepoNotFound
	}
	// With no namespace named, GitLab forks into the token's own account.
	var fork gitLabProject
	_, err := g.c.post(ctx, token, "/projects/"+url.PathEscape(path)+"/fork", struct{}{}, &fork)
	var apiErr *APIError
	switch {
	case errors.Is(err, errNotFound):
		return Repo{}, ErrRepoNotFound
	case errors.As(err, &apiErr) && (apiErr.Status == http.StatusConflict || apiErr.Status == http.StatusBadRequest):
		// The account has a project of that name already. GitLab says so
		// rather than answer with the fork the account has, so devpad looks
		// for one among the forks of the repository the account owns.
		if owned, ok, findErr := g.ownedFork(ctx, token, path); findErr == nil && ok {
			return owned, nil
		}
		return Repo{}, err
	case err != nil:
		return Repo{}, err
	}
	if !validPath(fork.PathWithNamespace) {
		return Repo{}, fmt.Errorf("%s named the fork %q, which devpad can't read", g.c.host.Name, cleanText(fork.PathWithNamespace, 80))
	}
	repo := fork.repo(fork.PathWithNamespace)
	// GitLab's answer names what the project was forked from, which is the
	// repository asked for whether it says so or not.
	repo.Fork, repo.Parent = true, path
	return repo, nil
}

// ownedFork finds a fork of the project at path that the token's account
// owns.
func (g *gitLab) ownedFork(ctx context.Context, token, path string) (Repo, bool, error) {
	var forks []gitLabProject
	if _, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path)+"/forks?owned=true&per_page=20", &forks); err != nil {
		return Repo{}, false, err
	}
	for i := range forks {
		if validPath(forks[i].PathWithNamespace) {
			repo := forks[i].repo(forks[i].PathWithNamespace)
			repo.Fork, repo.Parent = true, path
			return repo, true, nil
		}
	}
	return Repo{}, false, nil
}

func (g *gitLab) OpenPullRequest(ctx context.Context, token, path string, spec PullRequestSpec) (PullRequest, error) {
	if !validPath(path) || !validPath(spec.HeadRepo) {
		return PullRequest{}, ErrRepoNotFound
	}
	title := spec.Title
	if spec.Draft {
		// GitLab reads a merge request as a draft by its title.
		title = "Draft: " + title
	}
	body := map[string]any{
		"source_branch":        spec.Branch,
		"target_branch":        spec.Base,
		"title":                title,
		"description":          spec.Body,
		"remove_source_branch": false,
	}
	if !strings.EqualFold(spec.HeadRepo, path) {
		// A merge request from a fork is made on the fork, naming the
		// project it goes into by its id.
		target, err := g.projectID(ctx, token, path)
		if err != nil {
			return PullRequest{}, err
		}
		body["target_project_id"] = target
		body["allow_collaboration"] = spec.MaintainerEdits
	}
	var answer struct {
		IID            int64 `json:"iid"`
		Draft          bool  `json:"draft"`
		WorkInProgress bool  `json:"work_in_progress"`
	}
	_, err := g.c.post(ctx, token, "/projects/"+url.PathEscape(spec.HeadRepo)+"/merge_requests", body, &answer)
	var apiErr *APIError
	switch {
	case errors.Is(err, errNotFound):
		return PullRequest{}, ErrRepoNotFound
	case errors.As(err, &apiErr) && (apiErr.Status == http.StatusConflict || apiErr.Status == http.StatusUnprocessableEntity):
		if exists, findErr := g.openMergeRequestFrom(ctx, token, path, spec); findErr == nil && exists != nil {
			return PullRequest{}, exists
		}
		return PullRequest{}, err
	case err != nil:
		return PullRequest{}, err
	}
	if answer.IID <= 0 {
		return PullRequest{}, fmt.Errorf("%s gave no number for the merge request", g.c.host.Name)
	}
	return PullRequest{Number: answer.IID, Draft: answer.Draft || answer.WorkInProgress}, nil
}

// projectID reads a project's id, which some of GitLab's calls name a
// project by.
func (g *gitLab) projectID(ctx context.Context, token, path string) (int64, error) {
	var p gitLabProject
	_, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path), &p)
	if errors.Is(err, errNotFound) {
		return 0, ErrRepoNotFound
	}
	if err != nil {
		return 0, err
	}
	if p.ID <= 0 {
		return 0, fmt.Errorf("%s gave no id for %s", g.c.host.Name, path)
	}
	return p.ID, nil
}

// openMergeRequestFrom finds the open merge request on the project at path
// from spec's branch of its head project into its base, nil when there's
// none. The same branches of another fork are someone else's.
func (g *gitLab) openMergeRequestFrom(ctx context.Context, token, path string, spec PullRequestSpec) (*PullRequestExistsError, error) {
	headID, err := g.projectID(ctx, token, spec.HeadRepo)
	if err != nil {
		return nil, err
	}
	v := url.Values{}
	v.Set("state", "opened")
	v.Set("source_branch", spec.Branch)
	v.Set("target_branch", spec.Base)
	v.Set("per_page", "100")
	var items []struct {
		IID             int64  `json:"iid"`
		SourceProjectID int64  `json:"source_project_id"`
		SourceBranch    string `json:"source_branch"`
		TargetBranch    string `json:"target_branch"`
		Draft           bool   `json:"draft"`
		WorkInProgress  bool   `json:"work_in_progress"`
		Author          struct {
			Username string `json:"username"`
		} `json:"author"`
	}
	if _, err := g.c.get(ctx, token, "/projects/"+url.PathEscape(path)+"/merge_requests?"+v.Encode(), &items); err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.IID > 0 && it.SourceProjectID == headID && it.SourceBranch == spec.Branch && it.TargetBranch == spec.Base {
			return &PullRequestExistsError{Number: it.IID, Author: it.Author.Username, Draft: it.Draft || it.WorkInProgress}, nil
		}
	}
	return nil, nil
}

// pullRequestURL is the forge's web page for pull request number of the
// repository at path, built from the host's own address.
func pullRequestURL(h Host, path string, number int64) string {
	n := strconv.FormatInt(number, 10)
	if h.Kind == KindGitLab {
		return webURL(h, path) + "/-/merge_requests/" + n
	}
	return webURL(h, path) + "/pull/" + n
}
