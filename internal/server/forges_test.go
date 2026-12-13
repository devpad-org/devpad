package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/mergerequest"
	"github.com/devpad-org/devpad/internal/project"
)

// stubForges answers where pull requests go and how opening one went.
type stubForges struct {
	forge.Service
	target   forge.PullRequestTarget
	opened   forge.OpenedPullRequest
	openErr  error
	followed forge.FollowedPullRequest
}

func (s stubForges) PullRequestTarget(context.Context, int64, int64) (forge.PullRequestTarget, error) {
	return s.target, nil
}

func (s stubForges) OpenPullRequest(context.Context, int64, int64, forge.PullRequestInput) (forge.OpenedPullRequest, error) {
	return s.opened, s.openErr
}

func TestMergeRequestForges(t *testing.T) {
	ctx := context.Background()
	reach := forge.Reach{Status: forge.RepoOK, Host: "github.com", Label: "GitHub", Path: "acme/widget", Login: "me"}

	ok := stubForges{target: forge.PullRequestTarget{Reach: reach, Repo: "acme/widget", HeadRepo: "me/widget", ViaFork: true}}
	got, err := mergeRequestForges{forges: ok}.Target(ctx, 1, 1)
	if err != nil || !got.Ready || got.Problem != "" || got.Repo != "acme/widget" || got.HeadRepo != "me/widget" || !got.ViaFork || got.Login != "me" {
		t.Fatalf("ready: %+v, %v", got, err)
	}
	if got.TitleMax != forge.MaxPullRequestTitleRunes || got.BodyMax != forge.MaxPullRequestBodyRunes {
		t.Fatalf("limits: %+v", got)
	}

	noPush := ok
	noPush.target.Status = forge.RepoNoPushAccess
	got, err = mergeRequestForges{forges: noPush}.Target(ctx, 1, 1)
	if err != nil || got.Ready || got.Problem != "Your GitHub account me can't push to acme/widget, so a pull request needs a fork: set it, or create one, on the project's Project page." {
		t.Fatalf("no push access: %+v, %v", got, err)
	}

	opened := stubForges{opened: forge.OpenedPullRequest{Reach: reach, Number: 12, URL: "https://github.com/acme/widget/pull/12", Draft: true}}
	pr, err := mergeRequestForges{forges: opened}.Open(ctx, 1, 1, mergerequest.PullRequestSpec{})
	if err != nil || pr.Number != 12 || pr.Repo != "acme/widget" || pr.Host != "github.com" || !pr.Draft {
		t.Fatalf("opened: %+v, %v", pr, err)
	}

	// The user's own pull request, open from the branch already, is the one
	// asked for; another account's, or one devpad couldn't find, is refused.
	exists := forge.Reach{Status: forge.RepoPullRequestExists, Host: "github.com", Path: "acme/widget", Message: "pull request #9 is open from b on me/widget already"}
	own := stubForges{opened: forge.OpenedPullRequest{Reach: exists, Existing: &forge.PullRequestRef{Number: 9, URL: "https://github.com/acme/widget/pull/9", Own: true, Draft: true}}}
	pr, err = mergeRequestForges{forges: own}.Open(ctx, 1, 1, mergerequest.PullRequestSpec{})
	if err != nil || !pr.Existing || pr.Number != 9 || pr.URL != "https://github.com/acme/widget/pull/9" || pr.Repo != "acme/widget" || pr.Host != "github.com" || !pr.Draft {
		t.Fatalf("the user's own: %+v, %v", pr, err)
	}

	for name, s := range map[string]stubForges{
		"one open already":      {opened: forge.OpenedPullRequest{Reach: exists}},
		"another account's":     {opened: forge.OpenedPullRequest{Reach: exists, Existing: &forge.PullRequestRef{Number: 9, URL: "https://github.com/acme/widget/pull/9"}}},
		"refused":               {opened: forge.OpenedPullRequest{Reach: forge.Reach{Status: forge.RepoRefused, Label: "GitHub", Message: "Validation Failed"}}},
		"a fork that moved":     {openErr: forge.ErrForkChanged},
		"a title it won't send": {openErr: forge.ErrInvalidPullRequest},
	} {
		if _, err := (mergeRequestForges{forges: s}).Open(ctx, 1, 1, mergerequest.PullRequestSpec{}); !errors.Is(err, mergerequest.ErrPullRequestRefused) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := (mergeRequestForges{forges: stubForges{openErr: forge.ErrProjectNotFound}}).Open(ctx, 1, 1, mergerequest.PullRequestSpec{}); !errors.Is(err, project.ErrNotFound) {
		t.Errorf("missing project: %v", err)
	}

	// What the forge service wouldn't send is the user's input to fix,
	// said before anything is pushed.
	if err := (mergeRequestForges{}).Check("Fix it", "Fixes #7"); err != nil {
		t.Errorf("a title and description it sends: %v", err)
	}
	long := strings.Repeat("x", forge.MaxPullRequestTitleRunes+1)
	if err := (mergeRequestForges{}).Check(long, ""); !errors.Is(err, mergerequest.ErrInvalidInput) || err.Error() != "invalid input: the title is longer than 240 characters" {
		t.Errorf("a long title: %v", err)
	}
	if err := (mergeRequestForges{}).Check("Fix it", strings.Repeat("x", forge.MaxPullRequestBodyRunes+1)); !errors.Is(err, mergerequest.ErrInvalidInput) {
		t.Errorf("a long description: %v", err)
	}
}

func (s stubForges) PullRequestStatus(context.Context, int64, string, string, int64) (forge.FollowedPullRequest, error) {
	return s.followed, nil
}

func TestMergeRequestForgesStatus(t *testing.T) {
	ctx := context.Background()
	pr := &mergerequest.PullRequest{Host: "github.com", Repo: "acme/widget", Number: 12}

	t.Run("each of the forge's values has its own", func(t *testing.T) {
		states := map[forge.PullRequestState]mergerequest.PullRequestState{
			forge.PullRequestOpen:   mergerequest.PullRequestOpen,
			forge.PullRequestClosed: mergerequest.PullRequestClosed,
			forge.PullRequestMerged: mergerequest.PullRequestMerged,
		}
		reviews := map[forge.ReviewDecision]mergerequest.PullRequestReview{
			forge.ReviewNone:             mergerequest.PullRequestReviewNone,
			forge.ReviewApproved:         mergerequest.PullRequestApproved,
			forge.ReviewChangesRequested: mergerequest.PullRequestChangesRequired,
		}
		checks := map[forge.ChecksState]mergerequest.ChecksState{
			forge.ChecksNone:    mergerequest.ChecksNone,
			forge.ChecksPending: mergerequest.ChecksPending,
			forge.ChecksWaiting: mergerequest.ChecksWaiting,
			forge.ChecksPassed:  mergerequest.ChecksPassed,
			forge.ChecksFailed:  mergerequest.ChecksFailed,
		}
		for state, wantState := range states {
			for review, wantReview := range reviews {
				for check, wantCheck := range checks {
					s := stubForges{followed: forge.FollowedPullRequest{
						Reach:       forge.Reach{Status: forge.RepoOK},
						PullRequest: &forge.PullRequestStatus{State: state, Review: review, Checks: forge.Checks{State: check, Total: 3, Failed: 1}, Merger: "maint"},
						ChecksURL:   "https://github.com/acme/widget/pull/12/checks",
					}}
					got, err := mergeRequestForges{forges: s}.Status(ctx, 1, pr)
					if err != nil {
						t.Fatalf("%s/%s/%s: %v", state, review, check, err)
					}
					want := mergerequest.PullRequestReading{State: wantState, Review: wantReview, Merger: "maint",
						Checks: mergerequest.PullRequestChecks{State: wantCheck, Total: 3, Failed: 1, URL: "https://github.com/acme/widget/pull/12/checks"}}
					if *got != want {
						t.Fatalf("got %+v, want %+v", got, want)
					}
				}
			}
		}
	})

	t.Run("a value devpad doesn't know is an error", func(t *testing.T) {
		for _, st := range []forge.PullRequestStatus{
			{State: "reopened"},
			{State: forge.PullRequestOpen, Review: "maybe"},
			{State: forge.PullRequestOpen, Checks: forge.Checks{State: "flaky"}},
		} {
			s := stubForges{followed: forge.FollowedPullRequest{Reach: forge.Reach{Status: forge.RepoOK}, PullRequest: &st}}
			if got, err := (mergeRequestForges{forges: s}).Status(ctx, 1, pr); err == nil {
				t.Fatalf("%+v read as %+v", st, got)
			}
		}
	})

	t.Run("each comment's kind and verdict has its own", func(t *testing.T) {
		kinds := map[forge.CommentKind]mergerequest.PullRequestCommentKind{
			forge.CommentReview:       mergerequest.PullRequestCommentReview,
			forge.CommentLine:         mergerequest.PullRequestCommentLine,
			forge.CommentConversation: mergerequest.PullRequestCommentConversation,
		}
		states := map[forge.CommentReviewState]mergerequest.PullRequestReviewState{
			forge.ReviewStateNone:             mergerequest.ReviewStateNone,
			forge.ReviewStateApproved:         mergerequest.ReviewStateApproved,
			forge.ReviewStateChangesRequested: mergerequest.ReviewStateChangesRequested,
			forge.ReviewStateCommented:        mergerequest.ReviewStateCommented,
			forge.ReviewStateDismissed:        mergerequest.ReviewStateDismissed,
		}
		at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
		var comments []forge.PullRequestComment
		var want []mergerequest.PullRequestComment
		n := 0
		for kind, wantKind := range kinds {
			for state, wantState := range states {
				n++
				id := strconv.Itoa(n)
				comments = append(comments, forge.PullRequestComment{ID: id, Kind: kind, ReviewState: state, ReviewID: "7", ReplyTo: "8",
					Author: "maint", Maintainer: true, Own: true, Bot: true, Body: "Rename it", BodyCut: true, Path: "a.go", Line: 3,
					OldSide: true, Outdated: true, Resolved: true, CommitSHA: "abc", URL: "https://github.com/x", CreatedAt: at, UpdatedAt: at.Add(time.Minute)})
				want = append(want, mergerequest.PullRequestComment{ForgeID: id, Kind: wantKind, ReviewState: wantState, ReviewForgeID: "7", ReplyToForgeID: "8",
					Author: "maint", Maintainer: true, Own: true, Bot: true, Body: "Rename it", BodyCut: true, Path: "a.go", Line: 3,
					OldSide: true, Outdated: true, Resolved: true, CommitSHA: "abc", URL: "https://github.com/x", CreatedAt: at, UpdatedAt: at.Add(time.Minute)})
			}
		}
		s := stubForges{followed: forge.FollowedPullRequest{Reach: forge.Reach{Status: forge.RepoOK},
			PullRequest: &forge.PullRequestStatus{State: forge.PullRequestOpen, Discussion: &forge.Discussion{Comments: comments, Complete: true}}}}
		got, err := mergeRequestForges{forges: s}.Status(ctx, 1, pr)
		if err != nil {
			t.Fatal(err)
		}
		if got.Discussion == nil || !got.Discussion.Complete || !slices.Equal(got.Discussion.Comments, want) {
			t.Fatalf("got %+v", got.Discussion)
		}

		// Without a discussion, the reading has none, so what devpad read
		// before stays.
		s.followed.PullRequest.Discussion = nil
		if got, err = (mergeRequestForges{forges: s}).Status(ctx, 1, pr); err != nil || got.Discussion != nil {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("a comment's kind or verdict devpad doesn't know is an error", func(t *testing.T) {
		for _, c := range []forge.PullRequestComment{
			{ID: "1", Kind: "suggestion"},
			{ID: "1", Kind: forge.CommentReview, ReviewState: "frobnicated"},
		} {
			s := stubForges{followed: forge.FollowedPullRequest{Reach: forge.Reach{Status: forge.RepoOK},
				PullRequest: &forge.PullRequestStatus{State: forge.PullRequestOpen, Discussion: &forge.Discussion{Comments: []forge.PullRequestComment{c}}}}}
			if got, err := (mergeRequestForges{forges: s}).Status(ctx, 1, pr); err == nil {
				t.Fatalf("%+v read as %+v", c, got)
			}
		}
	})

	t.Run("why devpad couldn't read it", func(t *testing.T) {
		s := stubForges{followed: forge.FollowedPullRequest{Reach: forge.Reach{Status: forge.RepoTokenRejected, Host: "github.com", Label: "GitHub"}}}
		got, err := mergeRequestForges{forges: s}.Status(ctx, 1, pr)
		if err != nil || !strings.HasPrefix(got.Problem, "GitHub rejected your token") || !strings.HasSuffix(got.Problem, ".") || got.State != "" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}

// moveProjects fails every move of a project's upstream with err.
type moveProjects struct {
	project.Service
	err error
}

func (m moveProjects) MoveUpstream(context.Context, int64, int64, string, string, string) (*project.Project, error) {
	return nil, m.err
}

// The forge service hears why a project's upstream didn't move in its own
// terms, which its handler answers as each deserves.
func TestForgeProjectsMoveUpstream(t *testing.T) {
	for _, c := range []struct {
		err  error
		want error
		text string
	}{
		{nil, nil, ""},
		{project.ErrForbidden, forge.ErrProjectNotFound, ""},
		{project.ErrUpstreamChanged, forge.ErrUpstreamChanged, ""},
		{fmt.Errorf("%w: wait for the sync from the upstream to finish", project.ErrBusy), forge.ErrProjectBusy, "the project is busy: wait for the sync from the upstream to finish"},
		{fmt.Errorf("%w: changes land through pull requests in this project", project.ErrInvalidInput), forge.ErrInvalidFork, "changes land through pull requests in this project"},
	} {
		err := forgeProjects{moveProjects{err: c.err}}.MoveUpstream(context.Background(), 1, 1, "a", "b", "me/widget")
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) || (c.text != "" && err.Error() != c.text) {
			t.Errorf("%v: got %v", c.err, err)
		}
	}
}
