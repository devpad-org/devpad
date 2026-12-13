package mergerequest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// A merge request's open pull request is brought up to date only at the
// user's request. Devpad first reads where the pull request's branch is,
// on the fork or the upstream where it pushed it, with the user's SSH key,
// since the upstream's maintainers can push to it:
//
//   - Where only the merge request has commits the other lacks, as after
//     its task's agent answered a review, devpad pushes them, fast-forward
//     only, at the head the user saw.
//   - Where only the pull request's branch has commits the other lacks, as
//     after a maintainer pushed a fix to it, devpad brings them into the
//     merge request's branch, which only moves forward, and the merge
//     request follows. A task's branch moves only while its agent isn't
//     working, whose round would otherwise publish over them; the agent's
//     next round starts from them (task.FastForwardBranch).
//   - Where the merge request no longer has commits devpad pushed, as after
//     a rebase, and nobody has pushed to the pull request's branch since
//     devpad last pushed or read it there (PullRequest.HeadSHA), devpad
//     replaces the branch there with the merge request's, at the user's
//     word for that commit, with it as the lease (git push
//     --force-with-lease): never a protected branch, and never once someone
//     has pushed there since.
//   - Where each has commits the other lacks otherwise, devpad refuses: it
//     never pushes over anyone's commits.
//
// The same request can replace the pull request's title and description,
// which devpad otherwise leaves as whoever last edited them wrote them.

// pullRequestUpdateTimeout bounds what updating a pull request does once
// it has read the pull request's branch, which the request that asked
// ending doesn't stop: pushing the branch or bringing commits in, and
// replacing the pull request's text.
const pullRequestUpdateTimeout = 10 * time.Minute

// PullRequestText is a pull request's title and description as its forge
// has them now, for the user to edit before updating it.
type PullRequestText struct {
	// Problem says, as a sentence, why devpad couldn't read them; the rest
	// is empty then.
	Problem string
	Title   string
	Body    string
	// BodyCut says Body was cut to the most devpad sends, so that sending
	// it back would cut the description on the forge too.
	BodyCut bool
	Draft   bool
	// TitleMax and BodyMax are the most characters of a title and of a
	// description devpad sends the forge.
	TitleMax int
	BodyMax  int
	// MergeRequestTitle and MergeRequestBody are what opening the pull
	// request now would start from: the merge request's title and
	// description, which each round of its task rewrites, the description
	// saying it fixes the issue its task was made from.
	MergeRequestTitle string
	MergeRequestBody  string
}

// UpdatePullRequestInput brings a merge request's pull request up to date.
type UpdatePullRequestInput struct {
	// HeadSHA is the merge request's head as the user saw it, which must
	// still be its head.
	HeadSHA string
	// Title and Body replace the pull request's title and description,
	// both or neither; nil leaves them as they are.
	Title *string
	Body  *string
	// Replace is the commit of the pull request's branch the user agreed
	// to replace with the merge request's, as after a rebase: the one
	// devpad last pushed or read it at, as the form showed it. Empty
	// replaces nothing.
	Replace string
}

// PullRequestUpdate is what bringing a pull request up to date did.
type PullRequestUpdate struct {
	PullRequest *PullRequest
	// Pushed counts the merge request's commits devpad pushed to the pull
	// request's branch, and BroughtIn those of the pull request's branch it
	// brought into the merge request's. Replaced counts the commits of the
	// pull request's branch it replaced, as after a rebase.
	Pushed    int
	BroughtIn int
	Replaced  int
	// TextUpdated says the pull request's title and description were
	// replaced.
	TextUpdated bool
}

func (s *service) PullRequestText(ctx context.Context, userID, projectID, mrID int64) (*PullRequestText, error) {
	mr, err := s.getOpen(ctx, userID, projectID, mrID)
	if err != nil {
		return nil, err
	}
	pr, err := s.openPullRequestOf(ctx, mr)
	if err != nil {
		return nil, err
	}
	text := &PullRequestText{Problem: "Devpad can't reach forges."}
	if s.pullRequests != nil {
		if text, err = s.pullRequests.Text(ctx, userID, pr); err != nil {
			return nil, err
		}
	}
	if text.MergeRequestTitle, text.MergeRequestBody, _, err = s.draftText(ctx, mr, pr.Host, pr.Repo); err != nil {
		return nil, err
	}
	return text, nil
}

// openPullRequestOf is a merge request's pull request while it is open
// upstream, the only one devpad updates.
func (s *service) openPullRequestOf(ctx context.Context, mr *MergeRequest) (*PullRequest, error) {
	pr, err := s.repo.GetPullRequest(ctx, mr.ID)
	switch {
	case err != nil:
		return nil, err
	case pr == nil:
		return nil, fmt.Errorf("%w: the merge request has no pull request to update; open one first", ErrInvalidState)
	case pr.State == PullRequestMerged:
		return nil, fmt.Errorf("%w: pull request #%d merged upstream already", ErrInvalidState, pr.Number)
	case pr.State == PullRequestClosed:
		return nil, fmt.Errorf("%w: pull request #%d is closed upstream; open it again on the forge first", ErrInvalidState, pr.Number)
	}
	return pr, nil
}

func (s *service) UpdatePullRequest(ctx context.Context, userID, projectID, mrID int64, in UpdatePullRequestInput) (*PullRequestUpdate, error) {
	if (in.Title == nil) != (in.Body == nil) {
		return nil, invalid("send the pull request's title and description together")
	}
	var title, body string
	if in.Title != nil {
		title, body = strings.TrimSpace(*in.Title), *in.Body
		if title == "" {
			return nil, invalid("give the pull request a title")
		}
		if strings.ContainsAny(title, "\r\n") {
			return nil, invalid("the pull request's title must be one line")
		}
		if s.pullRequests != nil {
			if err := s.pullRequests.Check(title, body); err != nil {
				return nil, err
			}
		}
	}
	// One at a time for a merge request, as opening its pull request is.
	unlock := s.lock("pull", mrID)
	defer unlock()

	mr, err := s.getOpen(ctx, userID, projectID, mrID)
	if err != nil {
		return nil, err
	}
	pr, err := s.openPullRequestOf(ctx, mr)
	if err != nil {
		return nil, err
	}
	if in.HeadSHA != mr.HeadSHA {
		return nil, fmt.Errorf("%w: the merge request has moved to another commit since you looked at it; look again", ErrInvalidState)
	}
	target, err := s.pullRequestTarget(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !target.Ready {
		return nil, fmt.Errorf("%w: %s", ErrPullRequestRefused, target.Problem)
	}
	if !strings.EqualFold(pr.HeadRepo, target.HeadRepo) {
		return nil, fmt.Errorf("%w: pull request #%d's branch is on %s, and devpad pushes to %s now, so it can't update it", ErrPullRequestRefused, pr.Number, pr.HeadRepo, target.HeadRepo)
	}
	fork := ""
	if target.ViaFork {
		fork = target.HeadRepo
	}

	out := &PullRequestUpdate{}
	// Where the pull request's branch is now, which a maintainer may have
	// moved since devpad pushed it.
	theirs, err := s.projects.FetchBranch(ctx, userID, projectID, project.FetchBranchInput{Branch: pr.HeadBranch, Fork: fork})
	if err != nil {
		return nil, err
	}
	// From here on the request's end stops nothing: what devpad does to a
	// branch, or asks the forge, it records once done, as when its tab
	// reloads meanwhile.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pullRequestUpdateTimeout)
	defer cancel()
	switch {
	case theirs.SHA == "":
		return nil, fmt.Errorf("%w: %s is no longer on %s, so pull request #%d has no branch to update", ErrPullRequestRefused, pr.HeadBranch, pr.HeadRepo, pr.Number)
	case theirs.SHA == mr.HeadSHA:
		// It has the merge request's commits, and no others, already.
		if pr.HeadSHA != theirs.SHA {
			s.recordPullRequestHead(ctx, mr.ID, theirs.SHA)
		}
	default:
		cmp, err := s.projects.Compare(ctx, userID, projectID, theirs.SHA, mr.HeadSHA)
		if err != nil {
			return nil, err
		}
		switch {
		case cmp.Behind == 0:
			// Only the merge request has commits the other lacks.
			if _, err := s.projects.PushBranch(ctx, userID, projectID, project.PushBranchInput{Branch: mr.SourceBranch, SHA: mr.HeadSHA, Fork: fork}); err != nil {
				return nil, err
			}
			out.Pushed = cmp.Ahead
			s.recordPullRequestHead(ctx, mr.ID, mr.HeadSHA)
		case theirs.SHA == pr.HeadSHA:
			// Nobody has pushed there since devpad last pushed or read it,
			// and the merge request no longer has commits devpad pushed, as
			// after a rebase.
			if in.Replace != pr.HeadSHA {
				return nil, replaceRefused(mr, pr, in.Replace, cmp.Behind)
			}
			if _, err := s.projects.PushBranch(ctx, userID, projectID, project.PushBranchInput{Branch: mr.SourceBranch, SHA: mr.HeadSHA, Fork: fork, Lease: pr.HeadSHA}); err != nil {
				return nil, err
			}
			out.Pushed, out.Replaced = cmp.Ahead, cmp.Behind
			s.recordPullRequestHead(ctx, mr.ID, mr.HeadSHA)
			log.Printf("merge request %d: replaced pull request #%d's branch, at %s, with %s", mr.ID, pr.Number, short(pr.HeadSHA), short(mr.HeadSHA))
		case cmp.Ahead == 0:
			// Only the pull request's branch has commits the other lacks.
			if err := s.bringIn(ctx, mr, theirs.SHA); err != nil {
				return nil, err
			}
			out.BroughtIn = cmp.Behind
		default:
			return nil, s.divergedRefusal(ctx, mr, pr, theirs.SHA, cmp)
		}
	}
	if in.Title != nil {
		if err := s.pullRequests.Edit(ctx, userID, pr, title, body); err != nil {
			switch {
			case out.Replaced > 0:
				return nil, fmt.Errorf("the pull request's branch was replaced, but not its title and description: %w", err)
			case out.Pushed > 0 || out.BroughtIn > 0:
				return nil, fmt.Errorf("the commits went, but not the title and description: %w", err)
			}
			return nil, err
		}
		out.TextUpdated = true
	}
	if out.PullRequest, err = s.repo.GetPullRequest(ctx, mr.ID); err != nil {
		return nil, err
	}
	return out, nil
}

// replaceRefused says why devpad didn't replace a pull request's branch
// that the merge request no longer has commits of: the user hadn't agreed
// to, or had agreed for another commit than the one it is at.
func replaceRefused(mr *MergeRequest, pr *PullRequest, asked string, dropped int) error {
	if asked == "" {
		return fmt.Errorf("%w: %s no longer has %d %s of pull request #%d's branch, as after a rebase, so updating it replaces the pull request's branch; agree to that in the form",
			ErrInvalidState, mr.SourceBranch, dropped, plural(dropped, "commit", "commits"), pr.Number)
	}
	return fmt.Errorf("%w: pull request #%d's branch has moved since you looked at it; look again", ErrInvalidState, pr.Number)
}

// divergedRefusal says why devpad didn't update a pull request whose branch
// and the merge request's each have commits the other lacks, and someone
// has pushed to the pull request's since devpad last pushed or read it:
// devpad never pushes over anyone's commits, nor replaces them.
func (s *service) divergedRefusal(ctx context.Context, mr *MergeRequest, pr *PullRequest, theirs string, cmp *agent.RepoComparison) error {
	if rewritten, err := s.projects.Compare(ctx, mr.UserID, mr.ProjectID, pr.HeadSHA, mr.HeadSHA); err == nil && rewritten.Behind > 0 {
		// The merge request was rewritten, as by a rebase, while someone
		// pushed to the pull request's branch.
		pushed := "commits"
		if since, err := s.projects.Compare(ctx, mr.UserID, mr.ProjectID, pr.HeadSHA, theirs); err == nil && since.Behind == 0 && since.Ahead > 0 {
			pushed = fmt.Sprintf("%d %s", since.Ahead, plural(since.Ahead, "commit", "commits"))
		}
		return fmt.Errorf("%w: someone pushed %s to pull request #%d's branch on %s since devpad last pushed or read it there, and the rewritten %s lacks them. Devpad doesn't replace anyone's commits",
			ErrPullRequestRefused, pushed, pr.Number, pr.HeadRepo, mr.SourceBranch)
	}
	return fmt.Errorf("%w: %s and pull request #%d have diverged: the pull request has %d %s %s lacks, pushed on the forge, and %s has %d %s it lacks. Devpad doesn't push over anyone's commits",
		ErrPullRequestRefused, mr.SourceBranch, pr.Number, cmp.Behind, plural(cmp.Behind, "commit", "commits"), mr.SourceBranch, mr.SourceBranch, cmp.Ahead, plural(cmp.Ahead, "commit", "commits"))
}

// recordPullRequestHead records that a merge request's pull request's
// branch is at head on the forge, as devpad pushed it or found it, under
// the merge request's lock, which reading the pull request records under
// too. The forge has it there either way, so failing to record it is only
// logged: the merge request then shows an update waiting until the next.
func (s *service) recordPullRequestHead(ctx context.Context, mrID int64, head string) {
	s.follow.moved(mrID, time.Now())
	unlock := s.lock("mr", mrID)
	defer unlock()
	if err := s.repo.SetPullRequestHead(ctx, mrID, head); err != nil {
		log.Printf("merge request %d: recording its pull request's branch at %s: %v", mrID, short(head), err)
	}
}

// bringIn moves an open merge request's branch forward to commits pushed
// to its pull request's branch, which FetchBranch brought into the
// canonical repo, and the merge request with it, under the merge request's
// lock. A task's branch moves through the task, which refuses while its
// agent is working. The caller holds the merge request's pull lock.
func (s *service) bringIn(ctx context.Context, mr *MergeRequest, to string) error {
	moved, err := s.bringInLocked(ctx, mr, to)
	if moved != nil {
		s.headMoved(ctx, moved, false)
	}
	return err
}

func (s *service) bringInLocked(ctx context.Context, mr *MergeRequest, to string) (*MergeRequest, error) {
	unlock := s.lock("mr", mr.ID)
	defer unlock()
	cur, err := s.repo.GetByID(ctx, mr.ID)
	if err != nil {
		return nil, err
	}
	if cur == nil || cur.Status != StatusOpen || cur.HeadSHA != mr.HeadSHA {
		return nil, fmt.Errorf("%w: the merge request changed meanwhile; look again", ErrInvalidState)
	}
	if cur.TaskID != 0 {
		_, err = s.tasks.FastForwardBranch(ctx, cur.UserID, cur.ProjectID, cur.TaskID, cur.HeadSHA, to)
	}
	if cur.TaskID == 0 || errors.Is(err, task.ErrNotFound) {
		_, err = s.projects.FastForwardBranch(ctx, cur.UserID, cur.ProjectID, project.FastForwardInput{Branch: cur.SourceBranch, From: cur.HeadSHA, To: to})
	}
	if err != nil {
		return nil, err
	}
	s.follow.moved(cur.ID, time.Now())
	if err := s.repo.SetPullRequestHead(ctx, cur.ID, to); err != nil {
		log.Printf("merge request %d: recording its pull request's branch at %s: %v", cur.ID, short(to), err)
	}
	if err := s.repo.UpdateHead(ctx, cur, to, PushPullRequest); err != nil {
		// The branch moved all the same; the merge request follows it at
		// its next move.
		return nil, fmt.Errorf("moving the merge request to the commits brought in: %w", err)
	}
	log.Printf("merge request %d: brought in %s from pull request's branch", cur.ID, short(to))
	return cur, nil
}

// pullRequestBranch is how an open merge request's branch stands against
// its open pull request's.
func (s *service) pullRequestBranch(ctx context.Context, mr *MergeRequest) *PullRequestBranch {
	pr := mr.PullRequest
	b := &PullRequestBranch{ForgeMoved: pr.ForgeHeadSHA != "" && pr.ForgeHeadSHA != pr.HeadSHA}
	if mr.HeadSHA == pr.HeadSHA {
		return b
	}
	cmp, err := s.projects.Compare(ctx, mr.UserID, mr.ProjectID, pr.HeadSHA, mr.HeadSHA)
	if err != nil {
		b.Uncounted = true
		return b
	}
	b.Ahead, b.Behind = cmp.Ahead, cmp.Behind
	if b.Behind > 0 {
		// What replacing the pull request's branch would drop, whoever made
		// it, for the user to see before agreeing to it.
		if l, err := s.projects.Log(ctx, mr.UserID, mr.ProjectID, mr.HeadSHA, pr.HeadSHA); err == nil {
			if len(l.Commits) > maxDroppedListed {
				l = &agent.RepoLog{Commits: l.Commits[:maxDroppedListed], Truncated: true}
			}
			b.Dropped = l
		}
	}
	return b
}

// maxDroppedListed bounds the commits a merge request lists as those
// replacing its pull request's branch would drop.
const maxDroppedListed = 10
