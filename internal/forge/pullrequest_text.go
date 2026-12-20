package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// A pull request's title and description, as its forge has them, which
// devpad reads when the user opens the form that updates the pull request,
// and writes only as the user's own request from that form, never by
// itself: a maintainer may have edited them since devpad opened it.

// PullRequestText is a pull request's title and description as its forge
// has them now. Whoever last edited them wrote them, a maintainer as well
// as the user, so they are shown as text.
type PullRequestText struct {
	// Title is one line, without the "Draft:" GitLab reads a draft by.
	Title string
	// Body is its description in Markdown, with control characters removed
	// and cut to MaxPullRequestBodyRunes; BodyCut says it was.
	Body    string
	BodyCut bool
	Draft   bool
}

// PullRequestEdit is a pull request's new title and description. Editing
// them leaves a draft a draft, and one ready for review ready.
type PullRequestEdit struct {
	Title string
	Body  string
}

// put calls PUT path on the API with body as JSON, and decodes the answer
// as post does.
func (c *apiClient) put(ctx context.Context, token, path string, body, out any) (http.Header, error) {
	return c.write(ctx, http.MethodPut, token, path, body, out)
}

// patch calls PATCH path on the API with body as JSON, and decodes the
// answer as post does.
func (c *apiClient) patch(ctx context.Context, token, path string, body, out any) (http.Header, error) {
	return c.write(ctx, http.MethodPatch, token, path, body, out)
}

func (c *apiClient) write(ctx context.Context, method, token, path string, body, out any) (http.Header, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encoding request to %s: %w", c.host.Name, err)
	}
	return c.do(ctx, method, token, path, "", payload, out)
}

// pullText is a forge's title and description made safe to show and send
// back.
func pullText(title, body string, draft bool) PullRequestText {
	// One short of the most a title takes, for the mark cleanText ends a
	// title it cut with.
	text := PullRequestText{Title: cleanText(title, MaxPullRequestTitleRunes-1), Draft: draft}
	text.Body, text.BodyCut = cleanBody(strings.TrimSpace(body), MaxPullRequestBodyRunes)
	return text
}

func (g *gitHub) PullRequestText(ctx context.Context, token, path string, number int64) (PullRequestText, error) {
	owner, name, ok := gitHubRepo(path)
	if !ok || number <= 0 {
		return PullRequestText{}, ErrPullRequestNotFound
	}
	var pull struct {
		Number int64   `json:"number"`
		Title  string  `json:"title"`
		Body   *string `json:"body"`
		Draft  bool    `json:"draft"`
	}
	_, err := g.c.get(ctx, token, gitHubRepoAPI(owner, name)+"/pulls/"+strconv.FormatInt(number, 10), &pull)
	if errors.Is(err, errNotFound) {
		return PullRequestText{}, ErrPullRequestNotFound
	}
	if err != nil {
		return PullRequestText{}, err
	}
	if pull.Number != number {
		return PullRequestText{}, ErrPullRequestNotFound
	}
	body := ""
	if pull.Body != nil {
		body = *pull.Body
	}
	return pullText(pull.Title, body, pull.Draft), nil
}

func (g *gitHub) EditPullRequest(ctx context.Context, token, path string, number int64, edit PullRequestEdit) error {
	owner, name, ok := gitHubRepo(path)
	if !ok || number <= 0 {
		return ErrPullRequestNotFound
	}
	var answer struct {
		Number int64 `json:"number"`
	}
	_, err := g.c.patch(ctx, token, gitHubRepoAPI(owner, name)+"/pulls/"+strconv.FormatInt(number, 10),
		map[string]any{"title": edit.Title, "body": edit.Body}, &answer)
	if errors.Is(err, errNotFound) {
		return ErrPullRequestNotFound
	}
	return err
}

// gitLabMergeRequestText is what GitLab answers of a merge request that
// devpad reads for its text.
type gitLabMergeRequestText struct {
	IID            int64  `json:"iid"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
}

// mergeRequestText reads a merge request for its text.
func (g *gitLab) mergeRequestText(ctx context.Context, token, path string, number int64) (gitLabMergeRequestText, error) {
	var mr gitLabMergeRequestText
	if !validPath(path) || number <= 0 {
		return mr, ErrPullRequestNotFound
	}
	_, err := g.c.get(ctx, token, gitLabMergeRequestPath(path, number), &mr)
	if errors.Is(err, errNotFound) {
		return mr, ErrPullRequestNotFound
	}
	if err != nil {
		return mr, err
	}
	if mr.IID != number {
		return mr, ErrPullRequestNotFound
	}
	return mr, nil
}

func gitLabMergeRequestPath(path string, number int64) string {
	return "/projects/" + url.PathEscape(path) + "/merge_requests/" + strconv.FormatInt(number, 10)
}

func (g *gitLab) PullRequestText(ctx context.Context, token, path string, number int64) (PullRequestText, error) {
	mr, err := g.mergeRequestText(ctx, token, path, number)
	if err != nil {
		return PullRequestText{}, err
	}
	draft := mr.Draft || mr.WorkInProgress
	title := mr.Title
	if draft {
		title = undraftTitle(title)
	}
	return pullText(title, mr.Description, draft), nil
}

func (g *gitLab) EditPullRequest(ctx context.Context, token, path string, number int64, edit PullRequestEdit) error {
	// GitLab reads a merge request as a draft by its title, so a new title
	// keeps the mark where the merge request is a draft now, and has none
	// where it isn't: editing the text never moves it into or out of draft.
	mr, err := g.mergeRequestText(ctx, token, path, number)
	if err != nil {
		return err
	}
	title := undraftTitle(edit.Title)
	if mr.Draft || mr.WorkInProgress {
		title = "Draft: " + title
	}
	var answer struct {
		IID int64 `json:"iid"`
	}
	_, err = g.c.put(ctx, token, gitLabMergeRequestPath(path, number), map[string]any{"title": title, "description": edit.Body}, &answer)
	if errors.Is(err, errNotFound) {
		return ErrPullRequestNotFound
	}
	return err
}

// undraftTitle is a GitLab merge request's title without the mark at its
// start that makes it a draft: "Draft:", "[Draft]" or "(Draft)", in any
// case.
func undraftTitle(title string) string {
	trimmed := strings.TrimLeft(title, " ")
	lower := strings.ToLower(trimmed)
	for _, mark := range []string{"draft:", "[draft]", "(draft)"} {
		if strings.HasPrefix(lower, mark) {
			return strings.TrimLeft(trimmed[len(mark):], " ")
		}
	}
	return title
}

// ReadPullRequestText is a pull request's title and description, or why
// devpad couldn't read them.
type ReadPullRequestText struct {
	// Reach is the repository the pull request is on, and how far devpad
	// got reading it.
	Reach
	// Text is set where Reach's status is ok.
	Text *PullRequestText
}

// PullRequestText reads the title and description of a pull request devpad
// opened on the repository at path on host, with the user's token, for the
// user to edit.
func (s *service) PullRequestText(ctx context.Context, userID int64, host, path string, number int64) (ReadPullRequestText, error) {
	t, reach, err := s.target(ctx, userID, host, path)
	out := ReadPullRequestText{Reach: reach}
	if err != nil || t == nil {
		return out, err
	}
	text, err := call(s, userID, t.host.Name, func() (PullRequestText, error) {
		return t.forge.PullRequestText(ctx, t.token, t.path, number)
	})
	if err != nil {
		return out, s.failed(&out.Reach, err, fmt.Sprintf("reading pull request %d of %s/%s", number, t.host.Name, t.path))
	}
	out.Status, out.Text = RepoOK, &text
	return out, nil
}

// EditPullRequest replaces the title and description of a pull request
// devpad opened on the repository at path on host, with the user's token,
// at the user's own request. Its status is ok where the forge took them,
// and says why not otherwise. It fails with ErrInvalidPullRequest for a
// title or description devpad won't send.
func (s *service) EditPullRequest(ctx context.Context, userID int64, host, path string, number int64, edit PullRequestEdit) (Reach, error) {
	title, body, err := cleanPullRequest(edit.Title, edit.Body)
	if err != nil {
		return Reach{}, err
	}
	t, reach, err := s.target(ctx, userID, host, path)
	if err != nil || t == nil {
		return reach, err
	}
	_, err = call(s, userID, t.host.Name, func() (struct{}, error) {
		return struct{}{}, t.forge.EditPullRequest(ctx, t.token, t.path, number, PullRequestEdit{Title: title, Body: body})
	})
	var apiErr *APIError
	switch {
	case errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500:
		log.Printf("forge: editing pull request %d of %s/%s: %v", number, t.host.Name, t.path, err)
		reach.Status, reach.Message = RepoRefused, refusal(t, apiErr)
		return reach, nil
	case err != nil:
		return reach, s.failed(&reach, err, fmt.Sprintf("editing pull request %d of %s/%s", number, t.host.Name, t.path))
	}
	reach.Status = RepoOK
	return reach, nil
}
