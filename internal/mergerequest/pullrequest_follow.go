package mergerequest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/devpad-org/devpad/internal/task"
)

// Devpad follows each pull request a merge request became while it is
// open: in the background, with the token of the user who opened it, it
// reads from the forge whether the pull request is open, closed or merged,
// what the upstream's maintainers decided of it, and what its checks came
// to. It reads every few minutes, and more often while the merge request is
// on screen. A read only ever reads: devpad writes to a forge only at the
// user's request.
//
// A pull request the upstream merged merges its merge request, merged by
// the upstream, and closes its task, as a merge in devpad does, unless the
// merge request moved on after devpad pushed it: it then stays open,
// saying how many of its commits the pull request merged without. Devpad
// merges nothing itself and syncs nothing: that needs the user's SSH key,
// which devpad never uses unasked, so the merged merge request offers the
// sync instead. A closed pull request leaves its merge request open, for
// the user to decide.
//
// A pull request that a maintainer approved or asked changes of, that the
// upstream's own people left new comments on, that closed, or that merged
// without commits of its merge request needs the user until they next open
// the merge request.
//
// Each read also reads the pull request's reviews and comments, which the
// merge request keeps as the forge's (see pullrequest_comments.go).

// PullRequestState is whether a pull request is open, closed or merged.
type PullRequestState string

const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestClosed PullRequestState = "closed"
	PullRequestMerged PullRequestState = "merged"
)

// PullRequestReview is what the upstream's maintainers decided of a pull
// request.
type PullRequestReview string

const (
	PullRequestReviewNone      PullRequestReview = ""
	PullRequestApproved        PullRequestReview = "approved"
	PullRequestChangesRequired PullRequestReview = "changes_requested"
)

// ChecksState is what a pull request's checks came to.
type ChecksState string

const (
	ChecksNone    ChecksState = ""
	ChecksPending ChecksState = "pending"
	// ChecksWaiting is checks waiting for a maintainer to let them run.
	ChecksWaiting ChecksState = "waiting"
	ChecksPassed  ChecksState = "passed"
	ChecksFailed  ChecksState = "failed"
)

// PullRequestChecks sums up a pull request's checks, never their output.
type PullRequestChecks struct {
	State ChecksState
	// Total counts its checks, Failed those that failed and Pending those
	// still to finish.
	Total   int
	Failed  int
	Pending int
	// URL is the forge's page of them.
	URL string
}

// PullRequestNeed is what happened to a pull request that needs the user.
type PullRequestNeed string

const (
	NeedNone             PullRequestNeed = ""
	NeedApproved         PullRequestNeed = "approved"
	NeedChangesRequested PullRequestNeed = "changes_requested"
	// NeedCommented is a pull request the upstream's own people left
	// comments on that devpad hadn't read before.
	NeedCommented PullRequestNeed = "commented"
	NeedClosed    PullRequestNeed = "closed"
	// NeedMerged is a pull request that merged without commits its merge
	// request has, which stayed open.
	NeedMerged PullRequestNeed = "merged"
)

// PullRequestReading is a pull request as its forge has it now.
type PullRequestReading struct {
	// Problem says, as a sentence, why devpad couldn't read it; the rest
	// is empty then.
	Problem string
	State   PullRequestState
	Draft   bool
	// HeadSHA is the commit its branch is at on the forge.
	HeadSHA string
	// MergeSHA is the commit the forge merged it as, and Merger the login
	// of who merged it.
	MergeSHA string
	Merger   string
	EndedAt  *time.Time
	Review   PullRequestReview
	Checks   PullRequestChecks
	// Discussion is its reviews and comments, nil where devpad couldn't
	// read them, which leaves those it read before.
	Discussion *PullRequestDiscussion
}

// FollowedPullRequest is a pull request devpad follows, and its merge
// request.
type FollowedPullRequest struct {
	MergeRequestID int64
	UserID         int64
	ProjectID      int64
	// MergeRequestOpen says its merge request is open.
	MergeRequestOpen bool
	State            PullRequestState
	CheckedAt        *time.Time
}

var (
	// followEvery is how often devpad reads an open pull request while
	// nobody has its merge request on screen.
	followEvery = 5 * time.Minute
	// followWatchedEvery is how often it reads one whose merge request is
	// on screen, a closed one included, which can open again.
	followWatchedEvery = 30 * time.Second
	// followWatchFor is how long a look at a merge request keeps it on
	// screen: the page asks for it every few seconds while it shows.
	followWatchFor = 30 * time.Second
	// followTick is how often devpad looks for pull requests due a read.
	followTick = 10 * time.Second
	// followReadTimeout bounds one read of a pull request, its reviews and
	// checks included.
	followReadTimeout = 2 * time.Minute
)

// follower keeps what devpad knows of the pull requests it follows that
// isn't in the database: which are on screen, and when each was last read.
type follower struct {
	mu sync.Mutex
	// watched is until when each merge request is on screen.
	watched map[int64]time.Time
	// tried is when devpad last tried to read each merge request's pull
	// request, whether or not it could.
	tried map[int64]time.Time
	// pushed is when devpad last moved each merge request's pull request's
	// branch, so that a read begun before then doesn't record the branch
	// where it was.
	pushed map[int64]time.Time
	// wake asks the follower to look for pull requests due a read now.
	wake chan struct{}
}

func newFollower() *follower {
	return &follower{watched: map[int64]time.Time{}, tried: map[int64]time.Time{}, pushed: map[int64]time.Time{}, wake: make(chan struct{}, 1)}
}

// moved records that devpad moved a merge request's pull request's branch
// at, and has its pull request read again soon, as its checks start over.
func (f *follower) moved(mrID int64, at time.Time) {
	f.mu.Lock()
	f.pushed[mrID] = at
	f.tried[mrID] = time.Time{}
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// movedSince reports whether devpad moved a merge request's pull request's
// branch after since.
func (f *follower) movedSince(mrID int64, since time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	at, ok := f.pushed[mrID]
	return ok && at.After(since)
}

// watch marks a merge request on screen until followWatchFor from now, and
// wakes the follower when it wasn't, so its pull request is read soon.
func (f *follower) watch(mrID int64, now time.Time) {
	f.mu.Lock()
	until, was := f.watched[mrID]
	f.watched[mrID] = now.Add(followWatchFor)
	f.mu.Unlock()
	if !was || now.After(until) {
		select {
		case f.wake <- struct{}{}:
		default:
		}
	}
}

// due reports whether a pull request is due a read: an open one every
// followEvery, and while its merge request is on screen every
// followWatchedEvery, a closed one too while its merge request is open.
func (f *follower) due(p *FollowedPullRequest, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	until, ok := f.watched[p.MergeRequestID]
	watched := ok && now.Before(until)
	if ok && !watched {
		delete(f.watched, p.MergeRequestID)
	}
	last, tried := f.tried[p.MergeRequestID]
	if !tried && p.CheckedAt != nil {
		// Since devpad started, it hasn't tried: its last read, if any,
		// is in the database.
		last = *p.CheckedAt
	}
	switch {
	case watched && (p.State == PullRequestOpen || (p.State == PullRequestClosed && p.MergeRequestOpen)):
		return now.Sub(last) >= followWatchedEvery
	case p.State == PullRequestOpen:
		return now.Sub(last) >= followEvery
	}
	return false
}

func (f *follower) triedAt(mrID int64, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pushed, ok := f.pushed[mrID]; ok && pushed.After(at) {
		// Devpad moved the branch since this read began, and asked for
		// another read soon (moved).
		return
	}
	f.tried[mrID] = at
}

// forget drops what the follower knows of merge requests it no longer
// follows, and of those no longer on screen.
func (f *follower) forget(following map[int64]bool, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.tried {
		if !following[id] {
			delete(f.tried, id)
		}
	}
	for id, at := range f.pushed {
		if !following[id] || now.Sub(at) > followReadTimeout {
			delete(f.pushed, id)
		}
	}
	for id, until := range f.watched {
		if !now.Before(until) {
			delete(f.watched, id)
		}
	}
}

// followPullRequests reads the pull requests devpad follows as each falls
// due, until devpad stops. Reconcile starts it.
func (s *service) followPullRequests(ctx context.Context) {
	if s.pullRequests == nil {
		return
	}
	ticker := time.NewTicker(followTick)
	defer ticker.Stop()
	for {
		s.followDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.follow.wake:
		}
	}
}

// followDue reads each pull request due a read, one at a time.
func (s *service) followDue(ctx context.Context) {
	followed, err := s.repo.ListFollowedPullRequests(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("listing the pull requests devpad follows: %v", err)
		}
		return
	}
	following := make(map[int64]bool, len(followed))
	for _, p := range followed {
		following[p.MergeRequestID] = true
		if ctx.Err() != nil {
			return
		}
		if s.follow.due(p, time.Now()) {
			s.readPullRequest(ctx, p.MergeRequestID)
		}
	}
	s.follow.forget(following, time.Now())
}

// readPullRequest reads the pull request a merge request became from its
// forge, outside any lock, then records what it found under the merge
// request's.
func (s *service) readPullRequest(ctx context.Context, mrID int64) {
	started := time.Now()
	defer s.follow.triedAt(mrID, started)
	mr, err := s.repo.GetByID(ctx, mrID)
	if err != nil || mr == nil {
		return
	}
	pr, err := s.repo.GetPullRequest(ctx, mrID)
	if err != nil || pr == nil {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, followReadTimeout)
	defer cancel()
	read, err := s.pullRequests.Status(readCtx, mr.UserID, pr)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("merge request %d: reading pull request #%d of %s/%s: %v", mrID, pr.Number, pr.Host, pr.Repo, err)
		}
		return
	}
	if err := s.recordPullRequest(ctx, mrID, read, started); err != nil && ctx.Err() == nil {
		log.Printf("merge request %d: recording pull request #%d: %v", mrID, pr.Number, err)
	}
}

// recordPullRequest records what devpad read of a merge request's pull
// request, from a read begun at started, and merges the merge request where
// the upstream merged it, under the merge request's lock.
func (s *service) recordPullRequest(ctx context.Context, mrID int64, read *PullRequestReading, started time.Time) error {
	unlock := s.lock("mr", mrID)
	defer unlock()
	mr, err := s.repo.GetByID(ctx, mrID)
	if err != nil || mr == nil {
		return err
	}
	pr, err := s.repo.GetPullRequest(ctx, mrID)
	if err != nil || pr == nil {
		return err
	}
	if read.Problem != "" {
		return s.repo.SetPullRequestProblem(ctx, mrID, read.Problem)
	}

	before := *pr
	now := time.Now()
	// The comments of the upstream's own people devpad hadn't read before,
	// which need the user. What the first read of the discussion finds was
	// there already, so it isn't news.
	added := 0
	if read.Discussion != nil && pr.DiscussionReadAt != nil {
		known, err := s.repo.ListPullRequestComments(ctx, mrID)
		if err != nil {
			return err
		}
		have := make(map[string]*PullRequestComment, len(known))
		for _, c := range known {
			have[c.key()] = c
		}
		for i := range read.Discussion.Comments {
			c := &read.Discussion.Comments[i]
			if !c.counts() {
				continue
			}
			switch k, ok := have[c.key()]; {
			case !ok:
				added++
			case !k.Maintainer && now.Sub(k.ReadAt) < maintainerNewsFor:
				// Devpad read it lately without knowing its author for a
				// maintainer, as where GitLab wouldn't say: it is news now.
				added++
			}
		}
	}
	pr.State, pr.Draft = read.State, read.Draft
	if !s.follow.movedSince(mrID, started) {
		// A read begun before devpad moved the branch knows it only where
		// it was.
		pr.ForgeHeadSHA = read.HeadSHA
	}
	pr.MergeSHA, pr.Merger, pr.EndedAt = read.MergeSHA, read.Merger, read.EndedAt
	pr.Review, pr.Checks = read.Review, read.Checks
	pr.CheckedAt, pr.FollowProblem = &now, ""

	open := mr.Status == StatusOpen
	mergesUpstream := false
	if open && pr.State == PullRequestMerged && before.State != PullRequestMerged {
		// The pull request has the commits devpad pushed, and a
		// maintainer's beside them maybe, but not any the merge request
		// got since.
		if mr.HeadSHA == pr.HeadSHA {
			mergesUpstream = true
		} else {
			pr.UnmergedCommits = s.commitsSince(ctx, mr, pr.HeadSHA)
		}
	}
	switch need := pullRequestNeed(&before, pr, open); {
	case mergesUpstream || !open:
		// Nothing about it is the user's to decide any more.
		pr.NeedsYou = NeedNone
	case need != NeedNone:
		pr.NeedsYou = need
	case pr.NeedsYou == NeedClosed && pr.State == PullRequestOpen:
		// It opened again, so its closing is no longer news.
		pr.NeedsYou = NeedNone
	}
	if added > 0 && open && !mergesUpstream && pr.NeedsYou == NeedNone {
		// Anything else that happened says more, and stays until seen.
		pr.NeedsYou = NeedCommented
	}
	if mergesUpstream {
		// The merge request merges before the read is recorded: devpad
		// merges it only as the pull request becomes merged, so where
		// merging fails, as when devpad stops meanwhile, the next read
		// must still find the pull request open to try again. Where
		// recording fails after, the next read finds the merge request no
		// longer open.
		if err := s.mergedUpstream(ctx, mr, pr); err != nil {
			return err
		}
	}
	return s.repo.RecordPullRequestRead(ctx, pr, read.Discussion)
}

// pullRequestNeed is what happened to a pull request between two reads that
// needs the user, NeedNone where nothing did. Only an open merge request's
// pull request needs them.
func pullRequestNeed(before, after *PullRequest, open bool) PullRequestNeed {
	switch {
	case !open:
		return NeedNone
	case after.State == PullRequestClosed && before.State != PullRequestClosed:
		return NeedClosed
	case after.State == PullRequestMerged && before.State != PullRequestMerged:
		return NeedMerged
	case after.Review != before.Review && after.Review == PullRequestChangesRequired:
		return NeedChangesRequested
	case after.Review != before.Review && after.Review == PullRequestApproved:
		return NeedApproved
	}
	return NeedNone
}

// commitsSince counts the merge request's commits since one, at least one
// where devpad can't count them.
func (s *service) commitsSince(ctx context.Context, mr *MergeRequest, since string) int {
	cmp, err := s.projects.Compare(ctx, mr.UserID, mr.ProjectID, since, mr.HeadSHA)
	if err != nil || cmp.Ahead < 1 {
		if err != nil {
			log.Printf("merge request %d: counting its commits since %s: %v", mr.ID, short(since), err)
		}
		return 1
	}
	return cmp.Ahead
}

// mergedUpstream records an open merge request merged by the upstream,
// whose pull request merged there with the head devpad pushed, and closes
// its task as a merge does. Devpad merged nothing: the merge commit is the
// forge's, which the project's branches get when it syncs. The caller holds
// the merge request's lock.
func (s *service) mergedUpstream(ctx context.Context, mr *MergeRequest, pr *PullRequest) error {
	// What it merged from, so its diff can still be shown: the merge base
	// with its target as devpad has it, which hasn't moved yet.
	base := ""
	if cmp, err := s.projects.Compare(ctx, mr.UserID, mr.ProjectID, mr.TargetBranch, mr.HeadSHA); err == nil {
		base = cmp.MergeBase
	} else {
		log.Printf("merge request %d: finding where it merged from: %v", mr.ID, err)
	}
	mergedAt := time.Now()
	if pr.EndedAt != nil {
		mergedAt = *pr.EndedAt
	}
	mr.Status, mr.MergeSHA, mr.BaseSHA, mr.MergedAt, mr.MergedBy = StatusMerged, pr.MergeSHA, base, &mergedAt, MergedByUpstream
	mr.PipelineOverride = nil
	if err := s.repo.Update(ctx, mr); err != nil {
		return err
	}
	log.Printf("merge request %d: pull request #%d merged on %s/%s", mr.ID, pr.Number, pr.Host, pr.Repo)
	s.closeMerged(ctx, mr, "the merge request's pull request was merged upstream")
	return nil
}

// closeMerged does what follows a merge request merging, once it is
// recorded: listeners are told, review sandboxes go, its task is closed,
// and no approval of it is left to decide. The caller holds the merge
// request's lock.
func (s *service) closeMerged(ctx context.Context, mr *MergeRequest, reason string) {
	s.ended(ctx, mr)
	s.removeReviewSandboxes(ctx, mr, reason)
	if mr.TaskID != 0 {
		if _, err := s.tasks.Merged(ctx, mr.UserID, mr.ProjectID, mr.TaskID); err != nil && !errors.Is(err, task.ErrNotFound) {
			log.Printf("merge request %d: closing task %d: %v", mr.ID, mr.TaskID, err)
		}
	}
	// Once the merge is done, task closed included, no approval of it is
	// left to decide.
	s.settleApprovalsOf(ctx, mr)
}

func (s *service) WatchPullRequest(ctx context.Context, userID, projectID, mrID int64) {
	s.follow.watch(mrID, time.Now())
}

func (s *service) PullRequestSeen(ctx context.Context, userID, projectID, mrID int64) error {
	if _, err := s.get(ctx, userID, projectID, mrID); err != nil {
		return err
	}
	return s.repo.ClearPullRequestNeed(ctx, mrID)
}

func (s *service) PullRequestsNeedingYou(ctx context.Context, userID int64) ([]*MergeRequest, error) {
	mrs, err := s.repo.ListNeedingYou(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := mrs[:0]
	for _, mr := range mrs {
		if mr.PullRequest, err = s.repo.GetPullRequest(ctx, mr.ID); err != nil {
			return nil, fmt.Errorf("reading merge request %d's pull request: %w", mr.ID, err)
		}
		if mr.PullRequest != nil && mr.PullRequest.NeedsYou != NeedNone {
			out = append(out, mr)
		}
	}
	return out, nil
}
