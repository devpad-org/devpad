package server

import (
	"context"
	"errors"
	"testing"

	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/mergerequest"
	"github.com/devpad-org/devpad/internal/project"
)

// stubForges answers where pull requests go and how opening one went.
type stubForges struct {
	forge.Service
	target  forge.PullRequestTarget
	opened  forge.OpenedPullRequest
	openErr error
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

	for name, s := range map[string]stubForges{
		"one open already":      {opened: forge.OpenedPullRequest{Reach: forge.Reach{Status: forge.RepoPullRequestExists, Message: "pull request #9 is open from b on me/widget already"}}},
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
}
