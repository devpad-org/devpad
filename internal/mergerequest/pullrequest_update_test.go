package mergerequest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// forkAt says where the pull request's branch is on the fork from now on.
func (e *env) forkAt(sha string) {
	e.projects.mu.Lock()
	defer e.projects.mu.Unlock()
	if e.projects.forkHeads == nil {
		e.projects.forkHeads = map[string]string{}
	}
	e.projects.forkHeads["task/1"] = sha
}

// compares says what comparing base with head finds: the commits head has
// that base lacks, and those base has that head lacks.
func (e *env) compares(base, head string, ahead, behind int) {
	e.projects.mu.Lock()
	defer e.projects.mu.Unlock()
	if e.projects.comparisons == nil {
		e.projects.comparisons = map[[2]string]agent.RepoComparison{}
	}
	e.projects.comparisons[[2]string{base, head}] = agent.RepoComparison{Base: base, Head: head, Ahead: ahead, Behind: behind}
}

// nextRound has the task's agent finish a round at head.
func (e *env) nextRound(t *testing.T, head string) {
	t.Helper()
	tk, _ := e.tasks.Get(context.Background(), e.owner, e.pid(), e.taskID)
	tk.HeadSHA = head
	e.svc.TaskReadyForReview(context.Background(), tk, "Handled an empty cart.")
}

func (e *env) update(mrID int64, in UpdatePullRequestInput) (*PullRequestUpdate, error) {
	return e.svc.UpdatePullRequest(context.Background(), e.owner, e.pid(), mrID, in)
}

func TestUpdatePullRequestPushesTheAgentsNextRound(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, _ := e.openPullRequest(t)
	e.nextRound(t, "head2")
	e.compares("head1", "head2", 1, 0)

	// The merge request says an update is waiting.
	d, err := e.svc.Get(ctx, e.owner, e.pid(), mr.ID)
	if err != nil || d.PullRequestBranch == nil || *d.PullRequestBranch != (PullRequestBranch{Ahead: 1}) {
		t.Fatalf("before: %+v, %v", d.PullRequestBranch, err)
	}

	e.forkAt("head1")
	got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head2"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.Pushed != 1 || got.BroughtIn != 0 || got.TextUpdated || got.PullRequest.HeadSHA != "head2" || got.PullRequest.ForgeHeadSHA != "head2" {
		t.Fatalf("got %+v, %+v", got, got.PullRequest)
	}
	// Devpad read the branch where it pushed it, then pushed the new head
	// there.
	e.projects.mu.Lock()
	fetches := append([]project.FetchBranchInput(nil), e.projects.branchFetches...)
	e.projects.mu.Unlock()
	if len(fetches) != 1 || fetches[0] != (project.FetchBranchInput{Branch: "task/1", Fork: "me/shop"}) {
		t.Fatalf("read %+v", fetches)
	}
	if pushes := e.branchPushes(); len(pushes) != 2 || pushes[1] != (project.PushBranchInput{Branch: "task/1", SHA: "head2", Fork: "me/shop"}) {
		t.Fatalf("pushed %+v", pushes)
	}
	if d, _ := e.svc.Get(ctx, e.owner, e.pid(), mr.ID); d.PullRequestBranch == nil || *d.PullRequestBranch != (PullRequestBranch{}) {
		t.Fatalf("after: %+v", d.PullRequestBranch)
	}

	// Again, nothing is waiting, so nothing goes.
	e.forkAt("head2")
	if got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head2"}); err != nil || got.Pushed != 0 || got.BroughtIn != 0 {
		t.Fatalf("again: %+v, %v", got, err)
	}
	if len(e.branchPushes()) != 2 {
		t.Fatal("pushed what the pull request had")
	}
}

func TestUpdatePullRequestBringsInMaintainersCommits(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)
	l := e.listenHeads()

	// A maintainer pushes to the pull request's branch, as devpad reads.
	forge.read(PullRequestReading{State: PullRequestOpen, HeadSHA: "theirs"})
	e.svc.readPullRequest(ctx, mr.ID)
	if d, _ := e.svc.Get(ctx, e.owner, e.pid(), mr.ID); d.PullRequestBranch == nil || !d.PullRequestBranch.ForgeMoved {
		t.Fatalf("before: %+v", d.PullRequestBranch)
	}

	e.forkAt("theirs")
	e.compares("theirs", "head1", 0, 2)
	// Not while the task's agent works.
	e.tasks.mu.Lock()
	e.tasks.fastForwardErr = fmt.Errorf("%w: its agent is working on task/1", task.ErrInvalidState)
	e.tasks.mu.Unlock()
	if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, task.ErrInvalidState) {
		t.Fatalf("while the agent works: %v", err)
	}
	if e.mergeRequest(t, mr.ID).HeadSHA != "head1" || l.told() != "" {
		t.Fatal("moved the merge request anyway")
	}

	e.tasks.mu.Lock()
	e.tasks.fastForwardErr = nil
	e.tasks.mu.Unlock()
	var got *PullRequestUpdate
	within(t, "bringing them in", func() {
		var err error
		if got, err = e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); err != nil {
			t.Errorf("update: %v", err)
		}
	})
	if t.Failed() {
		return
	}
	if got.BroughtIn != 2 || got.Pushed != 0 || got.PullRequest.HeadSHA != "theirs" || got.PullRequest.ForgeHeadSHA != "theirs" {
		t.Fatalf("got %+v, %+v", got, got.PullRequest)
	}
	// Through the task, which refuses while its agent works, from the head
	// the user saw.
	e.tasks.mu.Lock()
	moves := append([][2]string(nil), e.tasks.fastForwards...)
	e.tasks.mu.Unlock()
	if len(moves) != 1 || moves[0] != [2]string{"head1", "theirs"} {
		t.Fatalf("moved the task's branch %+v", moves)
	}
	d, err := e.svc.Get(ctx, e.owner, e.pid(), mr.ID)
	if err != nil || d.MergeRequest.HeadSHA != "theirs" {
		t.Fatalf("merge request: %+v, %v", d.MergeRequest, err)
	}
	if last := d.Pushes[len(d.Pushes)-1]; last.Source != PushPullRequest || last.BeforeSHA != "head1" || last.HeadSHA != "theirs" {
		t.Fatalf("push %+v", last)
	}
	if *d.PullRequestBranch != (PullRequestBranch{}) {
		t.Fatalf("after: %+v", d.PullRequestBranch)
	}
	if got := l.told(); got != fmt.Sprintf("!%d moved", mr.ID) {
		t.Fatalf("told %q", got)
	}
	if len(e.branchPushes()) != 1 {
		t.Fatal("pushed to the pull request's branch too")
	}
}

func TestUpdatePullRequestBringsCommitsIntoABranchWithoutATask(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.projects.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "task/1", SHA: "f1"}}
	e.withForge()
	mr, err := e.svc.Create(ctx, e.owner, e.pid(), CreateInput{Title: "Feature", SourceBranch: "task/1"})
	if err != nil {
		t.Fatal(err)
	}
	if mr.TaskID != 0 {
		t.Fatalf("made for task %d", mr.TaskID)
	}
	if _, err := e.svc.OpenPullRequest(ctx, e.owner, e.pid(), mr.ID, OpenPullRequestInput{Title: "Feature", HeadSHA: "f1"}); err != nil {
		t.Fatal(err)
	}
	e.forkAt("theirs")
	e.compares("theirs", "f1", 0, 1)
	got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "f1"})
	if err != nil || got.BroughtIn != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	e.projects.mu.Lock()
	moves := append([]project.FastForwardInput(nil), e.projects.fastForwards...)
	e.projects.mu.Unlock()
	if len(moves) != 1 || moves[0] != (project.FastForwardInput{Branch: "task/1", From: "f1", To: "theirs"}) {
		t.Fatalf("moved %+v", moves)
	}
	if e.mergeRequest(t, mr.ID).HeadSHA != "theirs" {
		t.Fatal("the merge request didn't follow")
	}
}

func TestUpdatePullRequestRefusesDivergedBranches(t *testing.T) {
	e := setup(t)
	mr, _ := e.openPullRequest(t)
	e.nextRound(t, "head2")
	e.compares("head1", "head2", 1, 0)
	e.forkAt("theirs")
	e.compares("theirs", "head2", 1, 2)

	_, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head2"})
	if !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "the pull request has 2 commits task/1 lacks") || !strings.Contains(err.Error(), "task/1 has 1 commit it lacks") {
		t.Fatalf("got %v", err)
	}
	e.tasks.mu.Lock()
	moved := len(e.tasks.fastForwards)
	e.tasks.mu.Unlock()
	if len(e.branchPushes()) != 1 || moved != 0 || e.mergeRequest(t, mr.ID).HeadSHA != "head2" {
		t.Fatal("pushed or moved a branch")
	}
}

func TestUpdatePullRequestReplacesARebasedBranch(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, _ := e.openPullRequest(t)
	// The task's agent rebased the branch: it no longer has the commit
	// devpad pushed.
	e.nextRound(t, "rebased")
	e.compares("head1", "rebased", 2, 1)
	d, _ := e.svc.Get(ctx, e.owner, e.pid(), mr.ID)
	if b := d.PullRequestBranch; b == nil || b.Ahead != 2 || b.Behind != 1 || b.Uncounted || b.ForgeMoved {
		t.Fatalf("before: %+v", d.PullRequestBranch)
	}
	// It lists what replacing the pull request's branch drops: the commits
	// it has that the merge request lacks.
	if l := d.PullRequestBranch.Dropped; l == nil || len(l.Commits) != 1 || l.Commits[0].SHA != "head1" {
		t.Fatalf("dropped %+v", d.PullRequestBranch.Dropped)
	}
	e.forkAt("head1")

	// Not without the user's word for the commit it replaces.
	if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "rebased"}); !errors.Is(err, ErrInvalidState) || !strings.Contains(err.Error(), "no longer has 1 commit of pull request #") {
		t.Fatalf("without agreeing: %v", err)
	}
	if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "rebased", Replace: "head0"}); !errors.Is(err, ErrInvalidState) || !strings.Contains(err.Error(), "has moved since you looked") {
		t.Fatalf("agreeing for another commit: %v", err)
	}
	if len(e.branchPushes()) != 1 {
		t.Fatal("pushed without the user's word")
	}

	got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "rebased", Replace: "head1"})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got.Replaced != 1 || got.Pushed != 2 || got.BroughtIn != 0 || got.PullRequest.HeadSHA != "rebased" {
		t.Fatalf("got %+v, %+v", got, got.PullRequest)
	}
	// Over the commit devpad pushed, as the lease.
	if pushes := e.branchPushes(); len(pushes) != 2 || pushes[1] != (project.PushBranchInput{Branch: "task/1", SHA: "rebased", Fork: "me/shop", Lease: "head1"}) {
		t.Fatalf("pushed %+v", pushes)
	}
	if d, _ := e.svc.Get(ctx, e.owner, e.pid(), mr.ID); *d.PullRequestBranch != (PullRequestBranch{}) {
		t.Fatalf("after: %+v", d.PullRequestBranch)
	}
}

func TestUpdatePullRequestReplacesABranchThatDroppedCommits(t *testing.T) {
	e := setup(t)
	mr, _ := e.openPullRequest(t)
	// The branch went back to an older commit: nobody pushed the commit it
	// dropped on the forge, so devpad replaces rather than bring it back.
	e.nextRound(t, "head0")
	e.compares("head1", "head0", 0, 1)
	e.forkAt("head1")
	got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head0", Replace: "head1"})
	if err != nil || got.Replaced != 1 || got.BroughtIn != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	e.tasks.mu.Lock()
	moved := len(e.tasks.fastForwards)
	e.tasks.mu.Unlock()
	if moved != 0 || e.mergeRequest(t, mr.ID).HeadSHA != "head0" {
		t.Fatal("brought the dropped commit back")
	}
	if pushes := e.branchPushes(); len(pushes) != 2 || pushes[1].Lease != "head1" {
		t.Fatalf("pushed %+v", pushes)
	}
}

func TestUpdatePullRequestSaysTheBranchWasReplacedWhereTheTextWasRefused(t *testing.T) {
	e := setup(t)
	mr, forge := e.openPullRequest(t)
	// Going back to an older commit pushes no commit, but replaces the
	// branch all the same.
	e.nextRound(t, "head0")
	e.compares("head1", "head0", 0, 1)
	e.forkAt("head1")
	forge.mu.Lock()
	forge.editErr = fmt.Errorf("%w: GitHub refused: Validation Failed", ErrPullRequestRefused)
	forge.mu.Unlock()
	title, body := "Add a cart", "Handles carts."
	_, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head0", Replace: "head1", Title: &title, Body: &body})
	if !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "the pull request's branch was replaced, but not its title and description") {
		t.Fatalf("got %v", err)
	}
	if got := e.pullRequest(t, mr.ID).HeadSHA; got != "head0" {
		t.Fatalf("recorded the pull request's branch at %s", got)
	}
}

func TestUpdatePullRequestNeverReplacesCommitsPushedSince(t *testing.T) {
	e := setup(t)
	mr, _ := e.openPullRequest(t)
	e.nextRound(t, "rebased")
	e.compares("head1", "rebased", 2, 1)
	// A maintainer pushed a commit since devpad pushed head1.
	e.forkAt("theirs")
	e.compares("theirs", "rebased", 2, 2)
	e.compares("head1", "theirs", 1, 0)

	_, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "rebased", Replace: "head1"})
	want := fmt.Sprintf("someone pushed 1 commit to pull request #%d's branch on me/shop", e.pullRequest(t, mr.ID).Number)
	if !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v", err)
	}
	if len(e.branchPushes()) != 1 || e.pullRequest(t, mr.ID).HeadSHA != "head1" {
		t.Fatal("replaced their commit")
	}
}

func TestUpdatePullRequestText(t *testing.T) {
	e := setup(t)
	mr, forge := e.openPullRequest(t)
	e.forkAt("head1")
	title, body := " Add a cart, and empty ones ", "Handles empty carts too."

	got, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1", Title: &title, Body: &body})
	if err != nil || !got.TextUpdated || got.Pushed != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(forge.edits) != 1 || forge.edits[0] != [2]string{"Add a cart, and empty ones", body} {
		t.Fatalf("edited %+v", forge.edits)
	}

	empty, line := " ", "two\nlines"
	for name, in := range map[string]UpdatePullRequestInput{
		"a title without a description": {HeadSHA: "head1", Title: &title},
		"a description without a title": {HeadSHA: "head1", Body: &body},
		"no title":                      {HeadSHA: "head1", Title: &empty, Body: &body},
		"a title of two lines":          {HeadSHA: "head1", Title: &line, Body: &body},
	} {
		if _, err := e.update(mr.ID, in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The forge refusing the text after the commits went says both.
	e.nextRound(t, "head2")
	e.compares("head1", "head2", 1, 0)
	forge.mu.Lock()
	forge.editErr = fmt.Errorf("%w: GitHub refused: Validation Failed", ErrPullRequestRefused)
	forge.mu.Unlock()
	_, err = e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head2", Title: &title, Body: &body})
	if !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "the commits went") {
		t.Fatalf("got %v", err)
	}
	if e.pullRequest(t, mr.ID).HeadSHA != "head2" {
		t.Fatal("didn't record the push that went")
	}
}

func TestUpdatePullRequestRefusals(t *testing.T) {
	ctx := context.Background()

	t.Run("no pull request", func(t *testing.T) {
		e := setup(t)
		e.withForge()
		mr := e.openTaskMR(t)
		if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a head that moved since the user looked", func(t *testing.T) {
		e := setup(t)
		mr, _ := e.openPullRequest(t)
		e.nextRound(t, "head2")
		e.forkAt("head1")
		if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("got %v", err)
		}
		if len(e.branchPushes()) != 1 {
			t.Fatal("pushed")
		}
	})

	t.Run("a pull request closed upstream", func(t *testing.T) {
		e := setup(t)
		mr, forge := e.openPullRequest(t)
		forge.read(PullRequestReading{State: PullRequestClosed, HeadSHA: "head1"})
		e.svc.readPullRequest(ctx, mr.ID)
		if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, ErrInvalidState) || !strings.Contains(err.Error(), "closed upstream") {
			t.Fatalf("got %v", err)
		}
		if _, err := e.svc.PullRequestText(ctx, e.owner, e.pid(), mr.ID); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("text: %v", err)
		}
	})

	t.Run("a fork that changed since it opened", func(t *testing.T) {
		e := setup(t)
		mr, forge := e.openPullRequest(t)
		forge.mu.Lock()
		forge.target.HeadRepo = "me/shop-2"
		forge.mu.Unlock()
		e.forkAt("head1")
		if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "me/shop-2") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a branch gone from the fork", func(t *testing.T) {
		e := setup(t)
		mr, _ := e.openPullRequest(t)
		if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head1"}); !errors.Is(err, ErrPullRequestRefused) || !strings.Contains(err.Error(), "no longer on me/shop") {
			t.Fatalf("got %v", err)
		}
	})
}

// A read of the pull request begun before devpad pushed to its branch
// doesn't record the branch where it was.
func TestAReadFromBeforeAnUpdateKeepsWhereItPushed(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, _ := e.openPullRequest(t)
	e.nextRound(t, "head2")
	e.compares("head1", "head2", 1, 0)
	e.forkAt("head1")

	started := time.Now()
	time.Sleep(time.Millisecond)
	if _, err := e.update(mr.ID, UpdatePullRequestInput{HeadSHA: "head2"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.recordPullRequest(ctx, mr.ID, &PullRequestReading{State: PullRequestOpen, HeadSHA: "head1"}, started); err != nil {
		t.Fatal(err)
	}
	if pr := e.pullRequest(t, mr.ID); pr.ForgeHeadSHA != "head2" {
		t.Fatalf("forge head %q", pr.ForgeHeadSHA)
	}
	// One begun after records what it read.
	if err := e.svc.recordPullRequest(ctx, mr.ID, &PullRequestReading{State: PullRequestOpen, HeadSHA: "theirs"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if pr := e.pullRequest(t, mr.ID); pr.ForgeHeadSHA != "theirs" {
		t.Fatalf("forge head %q", pr.ForgeHeadSHA)
	}
}

func TestPullRequestTextOffersTheMergeRequestsToo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr, forge := e.openPullRequest(t)
	forge.mu.Lock()
	forge.text = PullRequestText{Title: "Add a cart (edited upstream)", Body: "Edited.", TitleMax: 240, BodyMax: 60000}
	forge.mu.Unlock()
	e.tasks.mu.Lock()
	e.tasks.tasks[e.taskID].Issue = &task.IssueLink{Host: "github.com", Repo: "acme/shop", Number: 7}
	e.tasks.mu.Unlock()

	got, err := e.svc.PullRequestText(ctx, e.owner, e.pid(), mr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Add a cart (edited upstream)" || got.Body != "Edited." || got.MergeRequestTitle != mr.Title || got.MergeRequestBody != "Added a cart.\n\nFixes #7" {
		t.Fatalf("got %+v", got)
	}
}
