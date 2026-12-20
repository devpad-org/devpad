package mergerequest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// A merge request can become a pull request on the project's upstream: the
// user's own request, never an agent's or devpad's by itself. Devpad pushes
// the merge request's branch, at the head the user saw, to the project's
// fork, or to the upstream where it has none, and asks the upstream's forge
// to open a pull request from it into the branch of its target's name. The
// merge request keeps the pull request, one at most, and can still merge
// locally.
//
// The forge can open the pull request without devpad hearing of it: the
// answer is lost, devpad stops, or the record fails. Asking again then finds
// the user's own pull request open from the branch into the base already,
// and the merge request keeps that one. One another account opened is still
// refused.

var (
	// ErrPullRequestRefused is a pull request that couldn't open: the forge
	// can't be reached with the user's token, has nowhere to push the
	// branch, or refused it. Its message says why.
	ErrPullRequestRefused = errors.New("couldn't open the pull request")
	// ErrPullRequestUnrecorded is a pull request the forge opened that
	// devpad couldn't record. Its message names the pull request and says
	// what to do.
	ErrPullRequestUnrecorded = errors.New("devpad couldn't record the pull request")
)

// pullRequestOpenTimeout bounds asking the forge for a pull request and
// recording it, which the request that asked ending doesn't stop.
const pullRequestOpenTimeout = time.Minute

// PullRequest is the pull request a merge request became on the project's
// upstream.
type PullRequest struct {
	MergeRequestID int64
	// Host is the upstream's forge host, and Repo its path there, as the
	// upstream's URL had it.
	Host string
	Repo string
	// Number is the pull request's number on the forge, and URL the link
	// to it devpad built from the host's own address.
	Number int64
	URL    string
	// HeadRepo is where devpad pushed its branch: the project's fork, or
	// the upstream itself. HeadBranch is that branch, and HeadSHA the
	// commit devpad pushed.
	HeadRepo   string
	HeadBranch string
	HeadSHA    string
	// BaseBranch is the upstream's branch it goes into.
	BaseBranch string
	Draft      bool
	OpenedAt   time.Time
	// Existing says the forge had it open already when the user asked for
	// it, so it has the title and description it had, not those asked for.
	// Only OpenPullRequest sets it.
	Existing bool

	// What follows is the pull request as devpad last read it from its
	// forge, which it does in the background while it is open.

	// State is open, closed or merged.
	State PullRequestState
	// ForgeHeadSHA is the commit its branch is at on the forge, which a
	// maintainer's push can move past HeadSHA.
	ForgeHeadSHA string
	// MergeSHA is the commit the forge merged it as, Merger the login of
	// who merged it, and EndedAt when it merged or closed.
	MergeSHA string
	Merger   string
	EndedAt  *time.Time
	// Review is what the upstream's maintainers decided of it.
	Review PullRequestReview
	Checks PullRequestChecks
	// CheckedAt is when devpad last read it, nil before it has.
	CheckedAt *time.Time
	// FollowProblem says, as a sentence, why devpad couldn't read it last
	// time it tried, empty where it could.
	FollowProblem string
	// UnmergedCommits counts the commits of the merge request it merged
	// without, which moved on after devpad pushed it, and so stayed open.
	UnmergedCommits int
	// NeedsYou is what happened to it that the user hasn't seen since,
	// until they next open the merge request.
	NeedsYou PullRequestNeed
	// DiscussionReadAt is when devpad last read its reviews and comments,
	// nil before it first has.
	DiscussionReadAt *time.Time
}

// PullRequestTarget is where a pull request from a project's merge requests
// goes, as the forge service says.
type PullRequestTarget struct {
	// Ready says a pull request can open; Problem says why not otherwise,
	// as a sentence.
	Ready   bool
	Problem string
	// Host is the upstream's forge host, and Label the forge's name.
	Host  string
	Label string
	// Repo is the upstream's path as its URL has it, and RepoURL its page.
	Repo    string
	RepoURL string
	// HeadRepo is where the branch is pushed: the project's fork, or the
	// upstream itself. HeadRepoURL is its page.
	HeadRepo    string
	HeadRepoURL string
	ViaFork     bool
	// Login is the account whose token devpad uses on the forge.
	Login string
	// TitleMax and BodyMax are the most characters of a title and of a
	// description devpad sends the forge; 0 where it reaches none.
	TitleMax int
	BodyMax  int
}

// PullRequestSpec is a pull request to open on the project's upstream, from
// a branch devpad has pushed where the target said.
type PullRequestSpec struct {
	// Fork is the project's fork the branch went to; empty where it went to
	// the upstream itself.
	Fork   string
	Branch string
	Base   string
	Title  string
	Body   string
	Draft  bool
}

// OpenedPullRequest is the pull request the forge opened.
type OpenedPullRequest struct {
	Host   string
	Repo   string
	Number int64
	URL    string
	Draft  bool
	// Existing says the forge opened nothing new: the user's own pull
	// request was open from the branch into the base already.
	Existing bool
}

// PullRequests reaches the forge of a project's upstream, with the user's
// token, for its merge requests' pull requests.
type PullRequests interface {
	// Target says where a pull request from the project goes, and whether
	// one can open.
	Target(ctx context.Context, userID, projectID int64) (*PullRequestTarget, error)
	// Check says why Open wouldn't send a pull request's title or
	// description, with ErrInvalidInput, before its branch is pushed.
	Check(title, body string) error
	// Open opens a pull request, or finds the user's own that is open from
	// the branch into the base already. It fails with
	// ErrPullRequestRefused, saying why, where the forge didn't open it.
	Open(ctx context.Context, userID, projectID int64, spec PullRequestSpec) (*OpenedPullRequest, error)
	// Status reads a pull request a merge request became as its forge has
	// it now, with the token of the user whose it is, in the background:
	// Problem says why it couldn't, as for a token the forge rejected.
	Status(ctx context.Context, userID int64, pr *PullRequest) (*PullRequestReading, error)
	// Text reads a pull request's title and description as its forge has
	// them, with the user's token: Problem says why it couldn't.
	Text(ctx context.Context, userID int64, pr *PullRequest) (*PullRequestText, error)
	// Edit replaces a pull request's title and description, at the user's
	// request. It fails with ErrPullRequestRefused, saying why, where the
	// forge didn't take them, and with ErrInvalidInput for text devpad
	// won't send.
	Edit(ctx context.Context, userID int64, pr *PullRequest, title, body string) error
}

// PullRequestDraft is what opening a pull request from a merge request
// starts from: where it goes, and a title and description the user edits.
type PullRequestDraft struct {
	Target *PullRequestTarget
	Title  string
	Body   string
	// Issue is the number of the upstream's issue the merge request's task
	// was made from, which the description says the pull request fixes; 0
	// for none.
	Issue int64
}

// OpenPullRequestInput opens a pull request from a merge request.
type OpenPullRequestInput struct {
	Title string
	Body  string
	Draft bool
	// HeadSHA is the merge request's head as the user saw it, which must
	// still be its head: it is the commit devpad pushes.
	HeadSHA string
}

func (s *service) PullRequestDraft(ctx context.Context, userID, projectID, mrID int64) (*PullRequestDraft, error) {
	mr, err := s.get(ctx, userID, projectID, mrID)
	if err != nil {
		return nil, err
	}
	target, err := s.pullRequestTarget(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	draft := &PullRequestDraft{Target: target}
	if draft.Title, draft.Body, draft.Issue, err = s.draftText(ctx, mr, target.Host, target.Repo); err != nil {
		return nil, err
	}
	return draft, nil
}

// draftText is a pull request's title and description as the merge request
// has them, the description saying it fixes the issue its task was made
// from where that is an issue of repo on host, with that issue's number.
func (s *service) draftText(ctx context.Context, mr *MergeRequest, host, repo string) (title, body string, issue int64, err error) {
	title, body = mr.Title, strings.TrimSpace(mr.Description)
	if mr.TaskID != 0 {
		t, err := s.tasks.Get(ctx, mr.UserID, mr.ProjectID, mr.TaskID)
		switch {
		case err == nil:
			issue = fixedIssue(t, host, repo)
		case !errors.Is(err, task.ErrNotFound):
			return "", "", 0, err
		}
	}
	if issue != 0 && !mentionsFix(body, issue) {
		if body != "" {
			body += "\n\n"
		}
		body += fmt.Sprintf("Fixes #%d", issue)
	}
	return title, body, issue, nil
}

// pullRequestTarget asks the forge service where the project's pull
// requests go.
func (s *service) pullRequestTarget(ctx context.Context, userID, projectID int64) (*PullRequestTarget, error) {
	p, err := s.projects.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if p.UpstreamURL == "" {
		return &PullRequestTarget{Problem: "The project has no upstream to open a pull request on."}, nil
	}
	if s.pullRequests == nil {
		return &PullRequestTarget{Problem: "Devpad can't reach forges."}, nil
	}
	return s.pullRequests.Target(ctx, userID, projectID)
}

// fixedIssue is the number of the issue a task was made from where it is
// the upstream's, so that a pull request there says it fixes it; 0 where
// the task was made from none, or from an issue of another repository, as
// one made before the project's upstream moved.
func fixedIssue(t *task.Task, host, repo string) int64 {
	if t.Issue == nil || host == "" || t.Issue.Host != host || !strings.EqualFold(t.Issue.Repo, repo) {
		return 0
	}
	return t.Issue.Number
}

// mentionsFix reports whether a description already says it fixes issue
// number, in any of the words GitHub and GitLab both read so.
func mentionsFix(body string, number int64) bool {
	lower := strings.ToLower(body)
	ref := fmt.Sprintf("#%d", number)
	for _, word := range []string{"fixes", "fixed", "fix", "closes", "closed", "close", "resolves", "resolved", "resolve"} {
		for rest := lower; ; {
			i := strings.Index(rest, word+" "+ref)
			if i < 0 {
				break
			}
			end := i + len(word) + 1 + len(ref)
			if end == len(rest) || !unicode.IsDigit(rune(rest[end])) {
				return true
			}
			rest = rest[end:]
		}
	}
	return false
}

func (s *service) OpenPullRequest(ctx context.Context, userID, projectID, mrID int64, in OpenPullRequestInput) (*PullRequest, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, invalid("give the pull request a title")
	}
	if strings.ContainsAny(title, "\r\n") {
		return nil, invalid("the pull request's title must be one line")
	}
	// Whatever else the forge wouldn't be sent is refused here too, before
	// the branch is pushed for a pull request that couldn't open.
	if s.pullRequests != nil {
		if err := s.pullRequests.Check(title, in.Body); err != nil {
			return nil, err
		}
	}
	// One at a time for a merge request, so a second click can't open a
	// second pull request. The lock is a leaf: nothing under it takes
	// another of this service's locks.
	unlock := s.lock("pull", mrID)
	defer unlock()

	mr, err := s.getOpen(ctx, userID, projectID, mrID)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.GetPullRequest(ctx, mr.ID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("%w: it became pull request #%d already", ErrInvalidState, existing.Number)
	}
	if in.HeadSHA != mr.HeadSHA {
		return nil, fmt.Errorf("%w: the merge request has moved to another commit since you looked at it; look again", ErrInvalidState)
	}
	p, err := s.projects.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if p.IsProtected(mr.SourceBranch) {
		return nil, invalid("%s is a protected branch, which no pull request pushes", mr.SourceBranch)
	}
	target, err := s.pullRequestTarget(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !target.Ready {
		return nil, fmt.Errorf("%w: %s", ErrPullRequestRefused, target.Problem)
	}
	fork := ""
	if target.ViaFork {
		fork = target.HeadRepo
	}
	if _, err := s.projects.PushBranch(ctx, userID, projectID, project.PushBranchInput{Branch: mr.SourceBranch, SHA: mr.HeadSHA, Fork: fork}); err != nil {
		return nil, err
	}
	// The forge opens the pull request whether or not the request that
	// asked is still there to hear of it, as when its tab reloads, so from
	// here on the request's end stops nothing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pullRequestOpenTimeout)
	defer cancel()
	opened, err := s.pullRequests.Open(ctx, userID, projectID, PullRequestSpec{
		Fork:   fork,
		Branch: mr.SourceBranch,
		Base:   mr.TargetBranch,
		Title:  title,
		Body:   in.Body,
		Draft:  in.Draft,
	})
	if err != nil {
		return nil, err
	}
	pr := &PullRequest{
		MergeRequestID: mr.ID,
		Host:           opened.Host,
		Repo:           opened.Repo,
		Number:         opened.Number,
		URL:            opened.URL,
		HeadRepo:       target.HeadRepo,
		HeadBranch:     mr.SourceBranch,
		HeadSHA:        mr.HeadSHA,
		BaseBranch:     mr.TargetBranch,
		Draft:          opened.Draft,
		Existing:       opened.Existing,
	}
	if err := s.repo.CreatePullRequest(ctx, pr); err != nil {
		// It is open on the forge all the same. Asking again finds it
		// there and records it then.
		log.Printf("merge request %d: recording pull request #%d (%s): %v", mr.ID, pr.Number, pr.URL, err)
		return nil, fmt.Errorf("%w: pull request #%d is open at %s; press Open pull request again to link it here", ErrPullRequestUnrecorded, pr.Number, pr.URL)
	}
	return pr, nil
}
