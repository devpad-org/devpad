package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/mergerequest"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// forgeProjects lets the forge service read a project's upstream and keep
// its fork without importing the project package, which calls forges.
type forgeProjects struct {
	projects project.Service
}

func (p forgeProjects) Remotes(ctx context.Context, userID, projectID int64) (forge.Remotes, error) {
	proj, err := p.projects.Get(ctx, userID, projectID)
	if errors.Is(err, project.ErrNotFound) || errors.Is(err, project.ErrForbidden) {
		return forge.Remotes{}, forge.ErrProjectNotFound
	}
	if err != nil {
		return forge.Remotes{}, err
	}
	return forge.Remotes{Upstream: proj.UpstreamURL, Fork: proj.ForkPath}, nil
}

func (p forgeProjects) SetFork(ctx context.Context, userID, projectID int64, upstream, fork string) error {
	_, err := p.projects.SetFork(ctx, userID, projectID, upstream, fork)
	switch {
	case errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrForbidden):
		return forge.ErrProjectNotFound
	case errors.Is(err, project.ErrUpstreamChanged), errors.Is(err, project.ErrNoUpstream):
		return forge.ErrUpstreamChanged
	}
	return err
}

func (p forgeProjects) MoveUpstream(ctx context.Context, userID, projectID int64, from, upstreamURL, fork string) error {
	_, err := p.projects.MoveUpstream(ctx, userID, projectID, from, upstreamURL, fork)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrForbidden):
		return forge.ErrProjectNotFound
	case errors.Is(err, project.ErrUpstreamChanged):
		return forge.ErrUpstreamChanged
	case errors.Is(err, project.ErrBusy):
		return fmt.Errorf("%w: %s", forge.ErrProjectBusy, strings.TrimPrefix(err.Error(), project.ErrBusy.Error()+": "))
	case errors.Is(err, project.ErrNotReady):
		return fmt.Errorf("%w: %v", forge.ErrProjectBusy, err)
	case errors.Is(err, project.ErrInvalidInput):
		return &forge.ForkError{Message: strings.TrimPrefix(err.Error(), project.ErrInvalidInput.Error()+": ")}
	}
	return err
}

// forgeTasks lets the forge service read the issue a task was made from.
// The task service is made after the forge service, which it uses, so it
// is set once it exists.
type forgeTasks struct {
	tasks task.Service
}

func (t *forgeTasks) IssueOf(ctx context.Context, userID, projectID, taskID int64) (*forge.IssueRef, error) {
	tk, err := t.tasks.Get(ctx, userID, projectID, taskID)
	if errors.Is(err, task.ErrNotFound) || errors.Is(err, project.ErrNotFound) || errors.Is(err, project.ErrForbidden) {
		return nil, forge.ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	if tk.Issue == nil {
		return nil, nil
	}
	return &forge.IssueRef{Host: tk.Issue.Host, Repo: tk.Issue.Repo, Number: tk.Issue.Number}, nil
}

// taskIssues lets the task service link a new task to an issue of its
// project's upstream without importing the forge package.
type taskIssues struct {
	forges forge.Service
}

func (t taskIssues) Issue(ctx context.Context, userID, projectID, number int64) (*task.IssueLink, error) {
	read, err := t.forges.ProjectIssue(ctx, userID, projectID, number)
	switch {
	case errors.Is(err, forge.ErrProjectNotFound):
		return nil, project.ErrNotFound
	case errors.Is(err, forge.ErrIssueNotFound):
		return nil, fmt.Errorf("%w: there's no issue #%d", task.ErrIssueUnreadable, number)
	case err != nil:
		return nil, err
	}
	if read.Status != forge.RepoOK || read.Issue == nil {
		return nil, fmt.Errorf("%w #%d: %s", task.ErrIssueUnreadable, number, read.Problem())
	}
	return &task.IssueLink{
		Host:   read.Host,
		Repo:   read.Path,
		Number: read.Issue.Number,
		URL:    read.Issue.URL,
		Title:  read.Issue.Title,
	}, nil
}

// mergeRequestForges lets the merge request service open pull requests on a
// project's upstream without importing the forge package.
type mergeRequestForges struct {
	forges forge.Service
}

func (f mergeRequestForges) Target(ctx context.Context, userID, projectID int64) (*mergerequest.PullRequestTarget, error) {
	t, err := f.forges.PullRequestTarget(ctx, userID, projectID)
	if errors.Is(err, forge.ErrProjectNotFound) {
		return nil, project.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := &mergerequest.PullRequestTarget{
		Ready:       t.Status == forge.RepoOK,
		Host:        t.Host,
		Label:       t.Label,
		Repo:        t.Path,
		RepoURL:     t.RepoURL,
		HeadRepo:    t.HeadRepo,
		HeadRepoURL: t.HeadRepoURL,
		ViaFork:     t.ViaFork,
		Login:       t.Login,
		TitleMax:    forge.MaxPullRequestTitleRunes,
		BodyMax:     forge.MaxPullRequestBodyRunes,
	}
	if !out.Ready {
		out.Problem = sentence(t.Problem())
	}
	return out, nil
}

func (f mergeRequestForges) Check(title, body string) error {
	err := forge.CheckPullRequest(title, body)
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %s", mergerequest.ErrInvalidInput, strings.TrimPrefix(err.Error(), forge.ErrInvalidPullRequest.Error()+": "))
}

func (f mergeRequestForges) Open(ctx context.Context, userID, projectID int64, spec mergerequest.PullRequestSpec) (*mergerequest.OpenedPullRequest, error) {
	o, err := f.forges.OpenPullRequest(ctx, userID, projectID, forge.PullRequestInput{
		Fork:   spec.Fork,
		Branch: spec.Branch,
		Base:   spec.Base,
		Title:  spec.Title,
		Body:   spec.Body,
		Draft:  spec.Draft,
	})
	switch {
	case errors.Is(err, forge.ErrProjectNotFound):
		return nil, project.ErrNotFound
	case errors.Is(err, forge.ErrInvalidPullRequest), errors.Is(err, forge.ErrForkChanged):
		return nil, fmt.Errorf("%w: %s", mergerequest.ErrPullRequestRefused, err.Error())
	case err != nil:
		return nil, err
	}
	if e := o.Existing; o.Status == forge.RepoPullRequestExists && e != nil && e.Own {
		// The user's own pull request from this branch into this base is
		// the one asked for, as one an earlier request opened without
		// devpad hearing of it. Another account's is refused below.
		return &mergerequest.OpenedPullRequest{Host: o.Host, Repo: o.Path, Number: e.Number, URL: e.URL, Draft: e.Draft, Existing: true}, nil
	}
	if o.Status != forge.RepoOK {
		return nil, fmt.Errorf("%w: %s", mergerequest.ErrPullRequestRefused, o.Problem())
	}
	return &mergerequest.OpenedPullRequest{Host: o.Host, Repo: o.Path, Number: o.Number, URL: o.URL, Draft: o.Draft}, nil
}

func (f mergeRequestForges) Status(ctx context.Context, userID int64, pr *mergerequest.PullRequest) (*mergerequest.PullRequestReading, error) {
	read, err := f.forges.PullRequestStatus(ctx, userID, pr.Host, pr.Repo, pr.Number)
	if err != nil {
		return nil, err
	}
	if read.Status != forge.RepoOK || read.PullRequest == nil {
		return &mergerequest.PullRequestReading{Problem: sentence(read.Problem())}, nil
	}
	return pullRequestReading(read.PullRequest, read.ChecksURL)
}

func (f mergeRequestForges) Text(ctx context.Context, userID int64, pr *mergerequest.PullRequest) (*mergerequest.PullRequestText, error) {
	read, err := f.forges.PullRequestText(ctx, userID, pr.Host, pr.Repo, pr.Number)
	if err != nil {
		return nil, err
	}
	if read.Status != forge.RepoOK || read.Text == nil {
		return &mergerequest.PullRequestText{Problem: sentence(read.Problem())}, nil
	}
	return &mergerequest.PullRequestText{
		Title:    read.Text.Title,
		Body:     read.Text.Body,
		BodyCut:  read.Text.BodyCut,
		Draft:    read.Text.Draft,
		TitleMax: forge.MaxPullRequestTitleRunes,
		BodyMax:  forge.MaxPullRequestBodyRunes,
	}, nil
}

func (f mergeRequestForges) Edit(ctx context.Context, userID int64, pr *mergerequest.PullRequest, title, body string) error {
	reach, err := f.forges.EditPullRequest(ctx, userID, pr.Host, pr.Repo, pr.Number, forge.PullRequestEdit{Title: title, Body: body})
	switch {
	case errors.Is(err, forge.ErrInvalidPullRequest):
		return fmt.Errorf("%w: %s", mergerequest.ErrInvalidInput, strings.TrimPrefix(err.Error(), forge.ErrInvalidPullRequest.Error()+": "))
	case err != nil:
		return err
	case reach.Status != forge.RepoOK:
		return fmt.Errorf("%w: %s", mergerequest.ErrPullRequestRefused, reach.Problem())
	}
	return nil
}

// pullRequestReading maps a pull request as the forge read it to the merge
// request service's terms, value by value: one devpad doesn't know is an
// error, never a guess.
func pullRequestReading(st *forge.PullRequestStatus, checksURL string) (*mergerequest.PullRequestReading, error) {
	out := &mergerequest.PullRequestReading{
		Draft:    st.Draft,
		HeadSHA:  st.HeadSHA,
		MergeSHA: st.MergeSHA,
		Merger:   st.Merger,
		EndedAt:  st.EndedAt,
		Checks: mergerequest.PullRequestChecks{
			Total:   st.Checks.Total,
			Failed:  st.Checks.Failed,
			Pending: st.Checks.Pending,
			URL:     checksURL,
		},
	}
	switch st.State {
	case forge.PullRequestOpen:
		out.State = mergerequest.PullRequestOpen
	case forge.PullRequestClosed:
		out.State = mergerequest.PullRequestClosed
	case forge.PullRequestMerged:
		out.State = mergerequest.PullRequestMerged
	default:
		return nil, fmt.Errorf("unknown pull request state %q", st.State)
	}
	switch st.Review {
	case forge.ReviewNone:
		out.Review = mergerequest.PullRequestReviewNone
	case forge.ReviewApproved:
		out.Review = mergerequest.PullRequestApproved
	case forge.ReviewChangesRequested:
		out.Review = mergerequest.PullRequestChangesRequired
	default:
		return nil, fmt.Errorf("unknown review decision %q", st.Review)
	}
	switch st.Checks.State {
	case forge.ChecksNone:
		out.Checks.State = mergerequest.ChecksNone
	case forge.ChecksPending:
		out.Checks.State = mergerequest.ChecksPending
	case forge.ChecksWaiting:
		out.Checks.State = mergerequest.ChecksWaiting
	case forge.ChecksPassed:
		out.Checks.State = mergerequest.ChecksPassed
	case forge.ChecksFailed:
		out.Checks.State = mergerequest.ChecksFailed
	default:
		return nil, fmt.Errorf("unknown checks state %q", st.Checks.State)
	}
	if st.Discussion != nil {
		d, err := pullRequestDiscussion(st.Discussion)
		if err != nil {
			return nil, err
		}
		out.Discussion = d
	}
	return out, nil
}

// pullRequestDiscussion maps a pull request's reviews and comments as the
// forge read them to the merge request service's terms, kind by kind and
// verdict by verdict: one devpad doesn't know is an error, never a guess.
func pullRequestDiscussion(d *forge.Discussion) (*mergerequest.PullRequestDiscussion, error) {
	out := &mergerequest.PullRequestDiscussion{Complete: d.Complete, Comments: make([]mergerequest.PullRequestComment, 0, len(d.Comments))}
	for _, c := range d.Comments {
		mc := mergerequest.PullRequestComment{
			ForgeID:        c.ID,
			ReviewForgeID:  c.ReviewID,
			ReplyToForgeID: c.ReplyTo,
			Author:         c.Author,
			Maintainer:     c.Maintainer,
			Own:            c.Own,
			Bot:            c.Bot,
			Body:           c.Body,
			BodyCut:        c.BodyCut,
			Path:           c.Path,
			Line:           c.Line,
			OldSide:        c.OldSide,
			Outdated:       c.Outdated,
			Resolved:       c.Resolved,
			CommitSHA:      c.CommitSHA,
			URL:            c.URL,
			CreatedAt:      c.CreatedAt,
			UpdatedAt:      c.UpdatedAt,
		}
		switch c.Kind {
		case forge.CommentReview:
			mc.Kind = mergerequest.PullRequestCommentReview
		case forge.CommentLine:
			mc.Kind = mergerequest.PullRequestCommentLine
		case forge.CommentConversation:
			mc.Kind = mergerequest.PullRequestCommentConversation
		default:
			return nil, fmt.Errorf("unknown comment kind %q", c.Kind)
		}
		switch c.ReviewState {
		case forge.ReviewStateNone:
			mc.ReviewState = mergerequest.ReviewStateNone
		case forge.ReviewStateApproved:
			mc.ReviewState = mergerequest.ReviewStateApproved
		case forge.ReviewStateChangesRequested:
			mc.ReviewState = mergerequest.ReviewStateChangesRequested
		case forge.ReviewStateCommented:
			mc.ReviewState = mergerequest.ReviewStateCommented
		case forge.ReviewStateDismissed:
			mc.ReviewState = mergerequest.ReviewStateDismissed
		default:
			return nil, fmt.Errorf("unknown review state %q", c.ReviewState)
		}
		out.Comments = append(out.Comments, mc)
	}
	return out, nil
}

// sentence makes a problem, which reads as part of a sentence, one.
func sentence(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}
