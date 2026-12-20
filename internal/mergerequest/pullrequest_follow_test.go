package mergerequest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/task"
)

// openPullRequest opens the task's merge request and its pull request, #41
// on acme/shop, from head1.
func (e *env) openPullRequest(t *testing.T) (*MergeRequest, *fakePullRequests) {
	t.Helper()
	forge := e.withForge()
	mr := e.openTaskMR(t)
	if _, err := e.svc.OpenPullRequest(context.Background(), e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Add a cart", HeadSHA: "head1"}); err != nil {
		t.Fatalf("opening the pull request: %v", err)
	}
	return mr, forge
}

func (e *env) pullRequest(t *testing.T, mrID int64) *PullRequest {
	t.Helper()
	pr, err := e.svc.repo.GetPullRequest(context.Background(), mrID)
	if err != nil || pr == nil {
		t.Fatalf("reading the pull request: %v", err)
	}
	return pr
}

func (e *env) mergeRequest(t *testing.T, mrID int64) *MergeRequest {
	t.Helper()
	mr, err := e.svc.repo.GetByID(context.Background(), mrID)
	if err != nil || mr == nil {
		t.Fatalf("reading the merge request: %v", err)
	}
	return mr
}

func TestPullRequestMergedUpstreamMergesItsMergeRequest(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)
	l := &recordingHeadListener{svc: e.svc}
	e.svc.AddListener(l)

	// Approved first, then merged.
	forge.read(PullRequestReading{State: PullRequestOpen, Review: PullRequestApproved, HeadSHA: "head1",
		Checks: PullRequestChecks{State: ChecksPassed, Total: 3, URL: "https://github.com/acme/shop/pull/41/checks"}})
	e.svc.readPullRequest(ctx, mr.ID)
	pr := e.pullRequest(t, mr.ID)
	if pr.State != PullRequestOpen || pr.Review != PullRequestApproved || pr.NeedsYou != NeedApproved || pr.CheckedAt == nil ||
		pr.Checks != (PullRequestChecks{State: ChecksPassed, Total: 3, URL: "https://github.com/acme/shop/pull/41/checks"}) {
		t.Fatalf("after the approval: %+v", pr)
	}
	if e.mergeRequest(t, mr.ID).Status != StatusOpen {
		t.Fatal("an approval merged the merge request")
	}

	mergedAt := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	forge.read(PullRequestReading{State: PullRequestMerged, Review: PullRequestApproved, HeadSHA: "maint1", MergeSHA: "upstream1", Merger: "maint", EndedAt: &mergedAt})
	e.svc.readPullRequest(ctx, mr.ID)

	got := e.mergeRequest(t, mr.ID)
	if got.Status != StatusMerged || got.MergedBy != MergedByUpstream || got.MergeSHA != "upstream1" || got.BaseSHA != "base1" ||
		got.MergedAt == nil || !got.MergedAt.Equal(mergedAt) {
		t.Fatalf("merge request %+v", got)
	}
	if !slices.Equal(e.tasks.merged, []int64{e.taskID}) {
		t.Fatalf("tasks merged: %v", e.tasks.merged)
	}
	pr = e.pullRequest(t, mr.ID)
	if pr.State != PullRequestMerged || pr.Merger != "maint" || pr.ForgeHeadSHA != "maint1" || pr.NeedsYou != NeedNone {
		t.Fatalf("pull request %+v", pr)
	}
	if !slices.Contains(l.moves, "!1 merged") || l.unlocked {
		t.Fatalf("listeners heard %v (unlocked %v)", l.moves, l.unlocked)
	}
	// Devpad merged nothing in the repo, and pushed nothing.
	if len(e.projects.merges) != 0 || len(e.projects.pushed) != 0 {
		t.Fatalf("merged %v, pushed %v", e.projects.merges, e.projects.pushed)
	}

	// A merged pull request isn't followed any more.
	followed, err := e.svc.repo.ListFollowedPullRequests(ctx)
	if err != nil || len(followed) != 0 {
		t.Fatalf("still following %+v (%v)", followed, err)
	}
}

func TestPullRequestMergedUpstreamIsMergedAgainWhereMergingFailed(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	// Recording the merge fails, as when devpad stops meanwhile.
	if _, err := e.db.Exec(`CREATE TRIGGER refuse_upstream BEFORE UPDATE OF merged_by ON merge_requests
		WHEN NEW.merged_by = 'upstream' BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	forge.read(PullRequestReading{State: PullRequestMerged, HeadSHA: "head1", MergeSHA: "upstream1"})
	e.svc.readPullRequest(ctx, mr.ID)
	if got := e.mergeRequest(t, mr.ID); got.Status != StatusOpen {
		t.Fatalf("merge request %+v", got)
	}
	// The pull request isn't recorded merged, so it is still followed.
	if pr := e.pullRequest(t, mr.ID); pr.State != PullRequestOpen || pr.CheckedAt != nil {
		t.Fatalf("pull request %+v", pr)
	}
	followed, err := e.svc.repo.ListFollowedPullRequests(ctx)
	if err != nil || len(followed) != 1 {
		t.Fatalf("following %+v (%v)", followed, err)
	}

	if _, err := e.db.Exec(`DROP TRIGGER refuse_upstream`); err != nil {
		t.Fatal(err)
	}
	e.svc.readPullRequest(ctx, mr.ID)
	if got := e.mergeRequest(t, mr.ID); got.Status != StatusMerged || got.MergedBy != MergedByUpstream {
		t.Fatalf("merge request %+v", got)
	}
	if pr := e.pullRequest(t, mr.ID); pr.State != PullRequestMerged || pr.NeedsYou != NeedNone {
		t.Fatalf("pull request %+v", pr)
	}
	if !slices.Equal(e.tasks.merged, []int64{e.taskID}) {
		t.Fatalf("tasks merged: %v", e.tasks.merged)
	}
}

func TestPullRequestMergedWithoutLaterCommitsLeavesItsMergeRequestOpen(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	// The task's agent answered a review since devpad pushed.
	if err := e.svc.repo.UpdateHead(ctx, mr, "head2", PushTask); err != nil {
		t.Fatal(err)
	}
	forge.read(PullRequestReading{State: PullRequestMerged, HeadSHA: "head1", MergeSHA: "upstream1"})
	e.svc.readPullRequest(ctx, mr.ID)

	if got := e.mergeRequest(t, mr.ID); got.Status != StatusOpen {
		t.Fatalf("merged a merge request the pull request lacks commits of: %+v", got)
	}
	if len(e.tasks.merged) != 0 {
		t.Fatal("closed its task")
	}
	pr := e.pullRequest(t, mr.ID)
	// fakeProjects compares two commits ahead.
	if pr.State != PullRequestMerged || pr.UnmergedCommits != 2 || pr.NeedsYou != NeedMerged {
		t.Fatalf("pull request %+v", pr)
	}

	needing, err := e.svc.PullRequestsNeedingYou(ctx, e.owner)
	if err != nil || len(needing) != 1 || needing[0].ID != mr.ID || needing[0].PullRequest.NeedsYou != NeedMerged {
		t.Fatalf("needing you: %+v, %v", needing, err)
	}
	if other, _ := e.svc.PullRequestsNeedingYou(ctx, e.stranger); len(other) != 0 {
		t.Fatal("another user's merge request needs the stranger")
	}
	if err := e.svc.PullRequestSeen(ctx, e.stranger, e.pid(), mr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stranger saw it: %v", err)
	}
	if err := e.svc.PullRequestSeen(ctx, e.owner, e.pid(), mr.ID); err != nil {
		t.Fatal(err)
	}
	if needing, _ := e.svc.PullRequestsNeedingYou(ctx, e.owner); len(needing) != 0 {
		t.Fatal("still needs you once seen")
	}
}

func TestPullRequestClosedUpstreamNeedsYou(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	forge.read(PullRequestReading{State: PullRequestClosed})
	e.svc.readPullRequest(ctx, mr.ID)
	if got := e.mergeRequest(t, mr.ID); got.Status != StatusOpen {
		t.Fatal("closing the pull request closed the merge request")
	}
	if pr := e.pullRequest(t, mr.ID); pr.State != PullRequestClosed || pr.NeedsYou != NeedClosed {
		t.Fatalf("pull request %+v", pr)
	}

	// Seen, then read the same: nothing new needs the user.
	if err := e.svc.PullRequestSeen(ctx, e.owner, e.pid(), mr.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.NeedsYou != NeedNone {
		t.Fatalf("the same news came back: %+v", pr)
	}

	// Closed, not seen, then opened again: no longer news.
	forge.read(PullRequestReading{State: PullRequestOpen})
	e.svc.readPullRequest(ctx, mr.ID)
	forge.read(PullRequestReading{State: PullRequestClosed})
	e.svc.readPullRequest(ctx, mr.ID)
	forge.read(PullRequestReading{State: PullRequestOpen})
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.State != PullRequestOpen || pr.NeedsYou != NeedNone {
		t.Fatalf("reopened: %+v", pr)
	}
}

func TestPullRequestOfAClosedMergeRequestNeedsYouNoMore(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	forge.read(PullRequestReading{State: PullRequestClosed})
	e.svc.readPullRequest(ctx, mr.ID)
	if needing, err := e.svc.PullRequestsNeedingYou(ctx, e.owner); err != nil || len(needing) != 1 {
		t.Fatalf("needing you: %+v, %v", needing, err)
	}
	// Closed without the user opening it, as when its task is cancelled:
	// neither is followed now, so no read clears what needed them.
	if _, err := e.svc.Close(ctx, e.owner, e.pid(), mr.ID); err != nil {
		t.Fatal(err)
	}
	if needing, err := e.svc.PullRequestsNeedingYou(ctx, e.owner); err != nil || len(needing) != 0 {
		t.Fatalf("a closed merge request still needs you: %+v, %v", needing, err)
	}
}

func TestPullRequestReviewsNeedYouWhenTheyChange(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	forge.read(PullRequestReading{State: PullRequestOpen, Review: PullRequestChangesRequired})
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.NeedsYou != NeedChangesRequested {
		t.Fatalf("pull request %+v", pr)
	}
	// A later approval is the news now.
	forge.read(PullRequestReading{State: PullRequestOpen, Review: PullRequestApproved})
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.NeedsYou != NeedApproved {
		t.Fatalf("pull request %+v", pr)
	}
	// Taken back, it stays news until seen.
	forge.read(PullRequestReading{State: PullRequestOpen})
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.Review != PullRequestReviewNone || pr.NeedsYou != NeedApproved {
		t.Fatalf("pull request %+v", pr)
	}
}

func TestPullRequestThatCantBeReadSaysWhy(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)

	forge.read(PullRequestReading{State: PullRequestOpen, Review: PullRequestApproved})
	e.svc.readPullRequest(ctx, mr.ID)
	forge.read(PullRequestReading{Problem: "GitHub rejected your token; replace it under Settings > Forges."})
	e.svc.readPullRequest(ctx, mr.ID)
	pr := e.pullRequest(t, mr.ID)
	if pr.FollowProblem == "" || pr.Review != PullRequestApproved || pr.State != PullRequestOpen {
		t.Fatalf("pull request %+v", pr)
	}

	// A read that fails outright records nothing.
	forge.statusErr = errors.New("connection reset")
	e.svc.readPullRequest(ctx, mr.ID)
	if again := e.pullRequest(t, mr.ID); again.FollowProblem != pr.FollowProblem {
		t.Fatalf("pull request %+v", again)
	}
	forge.statusErr = nil

	forge.read(PullRequestReading{State: PullRequestOpen, Review: PullRequestApproved})
	e.svc.readPullRequest(ctx, mr.ID)
	if pr := e.pullRequest(t, mr.ID); pr.FollowProblem != "" {
		t.Fatalf("the problem stayed: %+v", pr)
	}
}

func TestPullRequestOfAMergeRequestNoLongerOpen(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)
	if _, err := e.svc.Close(ctx, e.owner, e.pid(), mr.ID); err != nil {
		t.Fatal(err)
	}
	// Still followed while it is open upstream.
	followed, err := e.svc.repo.ListFollowedPullRequests(ctx)
	if err != nil || len(followed) != 1 || followed[0].MergeRequestOpen {
		t.Fatalf("followed %+v (%v)", followed, err)
	}

	forge.read(PullRequestReading{State: PullRequestMerged, HeadSHA: "head1", MergeSHA: "upstream1"})
	e.svc.readPullRequest(ctx, mr.ID)
	if got := e.mergeRequest(t, mr.ID); got.Status != StatusClosed {
		t.Fatalf("a closed merge request became %s", got.Status)
	}
	if pr := e.pullRequest(t, mr.ID); pr.State != PullRequestMerged || pr.NeedsYou != NeedNone {
		t.Fatalf("pull request %+v", pr)
	}
	if e.tasks.tasks[e.taskID].Status == task.StatusMerged {
		t.Fatal("merged the task of a closed merge request")
	}
}

func TestFollowerReadsWhatIsDue(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	f := newFollower()

	cases := []struct {
		name string
		p    FollowedPullRequest
		due  bool
	}{
		{"never read", FollowedPullRequest{MergeRequestID: 1, State: PullRequestOpen, MergeRequestOpen: true}, true},
		{"read lately", FollowedPullRequest{MergeRequestID: 2, State: PullRequestOpen, MergeRequestOpen: true, CheckedAt: ago(time.Minute)}, false},
		{"read long ago", FollowedPullRequest{MergeRequestID: 3, State: PullRequestOpen, MergeRequestOpen: true, CheckedAt: ago(6 * time.Minute)}, true},
		{"closed", FollowedPullRequest{MergeRequestID: 4, State: PullRequestClosed, MergeRequestOpen: true}, false},
		{"merged", FollowedPullRequest{MergeRequestID: 5, State: PullRequestMerged, MergeRequestOpen: true}, false},
	}
	for _, c := range cases {
		if got := f.due(&c.p, now); got != c.due {
			t.Errorf("%s: due %v", c.name, got)
		}
	}

	// On screen, a closed one is read too, and a recent read is soon due.
	f.watch(2, now)
	f.watch(4, now)
	if !f.due(&cases[1].p, now) || !f.due(&cases[3].p, now) {
		t.Fatal("pull requests on screen weren't due")
	}
	f.triedAt(2, now)
	if f.due(&cases[1].p, now.Add(10*time.Second)) {
		t.Fatal("read again straight away")
	}
	// The page asks for the merge request every few seconds while it shows.
	f.watch(2, now.Add(followWatchedEvery-time.Second))
	if !f.due(&cases[1].p, now.Add(followWatchedEvery)) {
		t.Fatal("not read again while on screen")
	}
	// Off screen again, it waits its turn.
	if f.due(&cases[1].p, now.Add(followWatchFor+followWatchedEvery+time.Second)) {
		t.Fatal("read as if on screen after the page went")
	}
	select {
	case <-f.wake:
	default:
		t.Fatal("going on screen didn't wake the follower")
	}

	// What it no longer follows, and what is off screen, it forgets.
	f.forget(map[int64]bool{1: true}, now.Add(time.Hour))
	if len(f.tried) != 0 || len(f.watched) != 0 {
		t.Fatalf("kept %v tried and %v watched", f.tried, f.watched)
	}
}

func TestFollowPullRequestsReadsThemInTheBackground(t *testing.T) {
	e := setup(t)
	mr, forge := e.openPullRequest(t)
	defer func(tick time.Duration) { followTick = tick }(followTick)
	followTick = 20 * time.Millisecond

	forge.read(PullRequestReading{State: PullRequestMerged, HeadSHA: "head1", MergeSHA: "upstream1"})
	if err := e.svc.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pull request merged upstream", func() bool {
		got, err := e.svc.repo.GetByID(context.Background(), mr.ID)
		return err == nil && got.Status == StatusMerged && got.MergedBy == MergedByUpstream
	})
}
