package task

import (
	"errors"
	"fmt"
	"time"
)

// Status is where a task is in its implement → review → merge lifecycle.
type Status string

const (
	StatusTodo             Status = "todo"
	StatusQueued           Status = "queued"
	StatusInProgress       Status = "in_progress"
	StatusInReview         Status = "in_review"
	StatusChangesRequested Status = "changes_requested"
	StatusMerged           Status = "merged"
	StatusCancelled        Status = "cancelled"
	StatusFailed           Status = "failed"
)

// Startable reports whether an agent can be (re)started on a task in status s.
// A task in review can be sent back with feedback.
func (s Status) Startable() bool {
	switch s {
	case StatusTodo, StatusFailed, StatusChangesRequested, StatusInReview:
		return true
	}
	return false
}

// Closed reports whether the task is finished for good.
func (s Status) Closed() bool {
	return s == StatusMerged || s == StatusCancelled
}

var (
	ErrNotFound     = errors.New("task not found")
	ErrInvalidInput = errors.New("invalid input")
	ErrInvalidState = errors.New("task cannot do that in its current status")
	// ErrAlreadyLinked refuses a second link between two tasks.
	ErrAlreadyLinked = errors.New("the tasks are already linked")
	// ErrCommentNotFound is a comment that is not on the task.
	ErrCommentNotFound = errors.New("comment not found")
	// ErrNotCommentAuthor refuses editing a comment someone else wrote.
	ErrNotCommentAuthor = errors.New("only a comment's author can edit it")
	// ErrCommentLimit refuses a comment or edit past what an author may
	// leave on a task or a comment.
	ErrCommentLimit = errors.New("comment limit reached")
	// ErrIssueUnreadable refuses making a task from an issue devpad can't
	// read; the error says why.
	ErrIssueUnreadable = errors.New("couldn't read the issue")
)

// Task is a unit of work in a project. An AI agent implements it in a
// sandbox that owns the task's branch.
type Task struct {
	ID             int64
	ProjectID      int64
	UserID         int64
	Title          string
	Body           string
	Status         Status
	Branch         string
	WorkspaceID    int64
	ConversationID int64
	RunID          int64
	AgentID        string
	Model          string
	Effort         string
	// PendingMessage is sent to the agent when the queued task launches.
	PendingMessage string
	// PendingPipeline is devpad's own summary of the pipeline failure
	// PendingMessage quotes, when it quotes one: the pipeline and its failed
	// jobs' names and how they ended, never their output, which the code
	// under test wrote. Anything but the task's own agent and its user is
	// shown this rather than the message.
	PendingPipeline string
	// HeadSHA is the commit the agent's last round left the branch at,
	// where devpad published it.
	HeadSHA string
	// CaughtUpSHA is the commit of the branch, in the canonical repo, that
	// the sandbox's checkout had every commit of as the agent's current
	// round started, where commits had come to the branch since HeadSHA:
	// the round may rewrite the branch over it, as a rebase does. Empty
	// where none came, or the checkout couldn't catch up with them, whose
	// round only moves the branch forward (collect). The sandbox says
	// whether its checkout caught up, which its agent could steer anyway.
	CaughtUpSHA string
	Error       string
	// BaseBranch is the canonical branch the task's branch starts from when
	// it is not the project's default branch.
	BaseBranch string
	// BaseSHA is the commit the task's branch was first made from, read
	// from the canonical repo when its first sandbox is seeded. Empty for
	// tasks from before it was recorded.
	BaseSHA string
	// Handoff is the conversation the task was handed off from, given to its
	// agent as context when a conversation starts.
	Handoff string
	// BudgetUSD is what every round of the task's agent, and every review
	// of its merge request, with the sub-agents they start, may spend in
	// all; zero means no limit. CostUSD is what they have spent on requests
	// to models with known prices.
	BudgetUSD float64
	CostUSD   float64
	// StartWhenUnblocked marks a task to do that the user asked to start
	// while tasks it is blocked by were not merged: its agent is queued once
	// the last of them is.
	StartWhenUnblocked bool
	// PipelineRounds is how the task's automatic pipeline rounds stand: how
	// many times in a row devpad sent it back because its merge request's
	// pipeline failed, and whether the latest failure waits for the user.
	PipelineRounds PipelineRounds
	// Issue is the forge issue the task was made from, nil for none. It is
	// set when the task is created and never changes.
	Issue     *IssueLink
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IssueLink is the forge issue a task was made from, as devpad read it from
// the project's upstream when the task was created.
type IssueLink struct {
	// Host is the forge host, such as github.com, and Repo the repository's
	// path there.
	Host   string
	Repo   string
	Number int64
	// URL is the issue's page, which devpad built from the host's address.
	URL string
	// Title is the issue's title then, which its author wrote.
	Title string
}

// BranchName is the branch a task's sandbox works on.
func BranchName(taskID int64) string {
	return fmt.Sprintf("task/%d", taskID)
}

// OverBudget reports whether the task's agents and reviews have spent its
// budget.
func (t *Task) OverBudget() bool {
	return t.BudgetUSD > 0 && t.CostUSD >= t.BudgetUSD
}

// budgetError refuses to start the agent of a task that is over budget.
func (t *Task) budgetError() error {
	return fmt.Errorf("%w: %s", ErrInvalidState, t.budgetMessage())
}

// budgetMessage says that the task is over budget and what to do about it.
func (t *Task) budgetMessage() string {
	return fmt.Sprintf("the task has spent $%.2f of its $%.2f budget; raise its budget to continue", t.CostUSD, t.BudgetUSD)
}

// AgentSettings selects the agent, model and thinking effort for a run.
// Empty fields keep the task's previous choice.
type AgentSettings struct {
	AgentID string
	Model   string
	Effort  string
}

// CreateInput holds the fields for a new task.
type CreateInput struct {
	Title string
	Body  string
	AgentSettings
	// Start launches an agent on the task right away.
	Start bool
	// BaseBranch is an existing canonical branch to start from instead of
	// the default branch.
	BaseBranch string
	// BudgetUSD is what the task's agents may spend in all; nil takes the
	// user's default and zero means no limit.
	BudgetUSD *float64
	// Handoff is conversation context for the task's agent.
	Handoff string
	// BlockedBy are tasks of the project the new task waits for: its agent
	// starts only once all of them are merged. With Start set and any of
	// them not merged yet, the task is left to start when they are.
	BlockedBy []int64
	// Related are tasks of the project the new task is related to.
	Related []int64
	// IssueNumber is an issue of the project's upstream the task is made
	// from, which devpad reads from the forge to link the task to it; zero
	// for none.
	IssueNumber int64
	// WithoutSync starts the task, when Start is set, without syncing from
	// the upstream first, as StartInput.WithoutSync does.
	WithoutSync bool
}

// HandoffInput hands a conversation from the project workspace off to a new
// task, which starts at once.
type HandoffInput struct {
	ConversationID int64
	Title          string
	// Instructions tell the agent what to do with the conversation.
	Instructions string
	BaseBranch   string
	AgentSettings
	// WithoutSync starts the task without syncing from the upstream first,
	// as StartInput.WithoutSync does.
	WithoutSync bool
}

// UpdateInput holds the editable task fields.
type UpdateInput struct {
	Title string
	Body  string
	// BudgetUSD, when set, replaces the task's budget. Zero means no limit.
	BudgetUSD *float64
}

// StartInput starts or continues an agent on a task. Message is sent to the
// agent as extra instructions, such as review feedback.
type StartInput struct {
	AgentSettings
	Message string
	// WithoutSync starts the task from its base as last synced, without
	// syncing from the upstream first, as the user may choose when that
	// sync fails (project.UpstreamSyncError).
	WithoutSync bool
	// PipelineSummary is devpad's summary of the pipeline failure Message
	// quotes, when it quotes one (Task.PendingPipeline). Only devpad sets
	// it, never a request.
	PipelineSummary string
}

// LinkKind is how one task is linked to another, from the first task's side.
type LinkKind string

const (
	// LinkBlockedBy: the task waits for the other to be merged.
	LinkBlockedBy LinkKind = "blocked_by"
	// LinkBlocks: the other task waits for this one to be merged.
	LinkBlocks LinkKind = "blocks"
	// LinkRelated: the tasks are related, which holds neither back.
	LinkRelated LinkKind = "related"
)

// Link is a stored link between two tasks of a project. Blocks is false for
// a related link, which is stored with the lower id as From.
type Link struct {
	From, To int64
	Blocks   bool
	// FromStatus is the status of the From task, which says whether a
	// blocking link still holds To back.
	FromStatus Status
}

// Links are one task's links to the project's other tasks.
type Links struct {
	BlockedBy []int64
	Blocks    []int64
	Related   []int64
	// Blocked reports whether a task this one is blocked by is not merged.
	Blocked bool
}

// linksOf gathers task id's side of the links.
func linksOf(id int64, links []Link) Links {
	var l Links
	for _, link := range links {
		switch {
		case link.Blocks && link.To == id:
			l.BlockedBy = append(l.BlockedBy, link.From)
			if link.FromStatus != StatusMerged {
				l.Blocked = true
			}
		case link.Blocks && link.From == id:
			l.Blocks = append(l.Blocks, link.To)
		case link.From == id:
			l.Related = append(l.Related, link.To)
		case link.To == id:
			l.Related = append(l.Related, link.From)
		}
	}
	return l
}

// Author is who wrote a task comment.
type Author string

const (
	AuthorUser Author = "user"
	// AuthorTaskAgent is the agent working on the task, in its sandbox.
	AuthorTaskAgent Author = "task_agent"
	// AuthorAssistant is the assistant in the project's own workspace.
	AuthorAssistant Author = "assistant"
)

// Comment is a remark on a task. Its author can edit it, and every version
// is kept: Body is the latest, and Revisions counts them, the first
// included.
type Comment struct {
	ID        int64
	TaskID    int64
	Author    Author
	Body      string
	Revisions int
	CreatedAt time.Time
	// UpdatedAt is when the latest version was written.
	UpdatedAt time.Time
}

// Edited reports whether the comment has more than its first version.
func (c *Comment) Edited() bool {
	return c.Revisions > 1
}

// CommentRevision is one version of a comment.
type CommentRevision struct {
	ID        int64
	CommentID int64
	Body      string
	CreatedAt time.Time
}

const (
	// maxCommentBytes bounds one version of a comment.
	maxCommentBytes = 10_000
	// maxAgentComments bounds the comments each agent author can leave on
	// one task.
	maxAgentComments = 200
	// maxCommentRevisions bounds the versions of one comment, the first
	// included, so edits cannot grow its history without end.
	maxCommentRevisions = 50
)
