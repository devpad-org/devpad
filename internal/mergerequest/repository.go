package mergerequest

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"
)

// Repository defines data access for merge requests, reviews and comments.
type Repository interface {
	Create(ctx context.Context, mr *MergeRequest) error
	GetByID(ctx context.Context, id int64) (*MergeRequest, error)
	GetOpenBySource(ctx context.Context, projectID int64, sourceBranch string) (*MergeRequest, error)
	ListByProjectID(ctx context.Context, projectID int64) ([]*MergeRequest, error)
	// ListOpenByTarget lists a project's open merge requests into a branch,
	// oldest first.
	ListOpenByTarget(ctx context.Context, projectID int64, target string) ([]*MergeRequest, error)
	// ListOpen lists every open merge request, oldest first.
	ListOpen(ctx context.Context) ([]*MergeRequest, error)
	// Update saves the merge request's fields but ReviewAwaitsPipeline.
	Update(ctx context.Context, mr *MergeRequest) error
	// SetReviewAwaitsPipeline records whether the merge request's automatic
	// review waits for its pipeline to pass.
	SetReviewAwaitsPipeline(ctx context.Context, id int64, awaits bool) error
	// SetLookClosely keeps the look-closely mark of the merge request's
	// change at head, unless the merge request has moved to another head.
	SetLookClosely(ctx context.Context, id int64, head string, mark LookCloselySummary) error
	// UpdateHead moves mr to head and records the push in the same
	// transaction. A task's push also moves the threads its agent started
	// on the old head, replies included, to the new one: the agent writes
	// them during its round, about the commits the push brings.
	UpdateHead(ctx context.Context, mr *MergeRequest, head string, source PushSource) error
	ListPushes(ctx context.Context, mergeRequestID int64) ([]*Push, error)

	CreateReview(ctx context.Context, r *Review) error
	GetReview(ctx context.Context, id int64) (*Review, error)
	GetReviewByRunID(ctx context.Context, runID int64) (*Review, error)
	GetPendingReviewByWorkspace(ctx context.Context, workspaceID int64) (*Review, error)
	ListReviews(ctx context.Context, mergeRequestID int64) ([]*Review, error)
	ListPendingReviews(ctx context.Context) ([]*Review, error)
	// UpdateReview saves the review's fields except CostUSD, which only
	// RecordReviewCost changes.
	UpdateReview(ctx context.Context, r *Review) error
	// RecordReviewCost saves the total a review's agent has spent. It never
	// lowers the stored total, so a total recorded late cannot undo a later
	// one.
	RecordReviewCost(ctx context.Context, id int64, spentUSD float64) error
	// ListUnsettledReviews lists the submitted agent reviews whose run's
	// end devpad has not settled.
	ListUnsettledReviews(ctx context.Context) ([]*Review, error)
	// SettleRun records that devpad has settled the end of a submitted
	// review's run, with why its approval did not merge the merge request
	// automatically, or "". UpdateReview never writes either.
	SettleRun(ctx context.Context, id int64, autoMergeError string) error
	// SettleRunsOf records settled the run of every submitted agent review
	// of a merge request not settled yet, saying nothing.
	SettleRunsOf(ctx context.Context, mergeRequestID int64) error

	CreateComment(ctx context.Context, c *Comment) error
	GetComment(ctx context.Context, id int64) (*Comment, error)
	ListComments(ctx context.Context, mergeRequestID int64) ([]*Comment, error)
	CountReviewComments(ctx context.Context, reviewID int64) (int, error)
	CountAuthorComments(ctx context.Context, mergeRequestID int64, author Author) (int, error)
	// SetResolved resolves the thread a comment starts, or opens it again
	// when by is empty. It does nothing to a reply.
	SetResolved(ctx context.Context, commentID int64, by Author) error

	// CreatePullRequest records the pull request a merge request became.
	CreatePullRequest(ctx context.Context, pr *PullRequest) error
	// GetPullRequest returns the pull request a merge request became, nil
	// when it became none.
	GetPullRequest(ctx context.Context, mergeRequestID int64) (*PullRequest, error)
	// ListPullRequests lists the pull requests a project's merge requests
	// became.
	ListPullRequests(ctx context.Context, projectID int64) ([]*PullRequest, error)
	// ListFollowedPullRequests lists the pull requests devpad follows: the
	// open ones, and the closed ones of open merge requests, which can open
	// again.
	ListFollowedPullRequests(ctx context.Context) ([]*FollowedPullRequest, error)
	// RecordPullRequestRead saves what devpad read of a pull request from
	// its forge: its state, draft, forge head, merge, review, checks,
	// unmerged commits and what needs the user, with when it read it and no
	// problem; and, where discussion isn't nil, its reviews and comments as
	// the forge has them, in the same transaction. Each comment is written
	// again as the forge has it, keeping when devpad first read it, when
	// the user sent it, and its author a maintainer once read as one; one
	// the forge no longer has goes once devpad has read all of the
	// discussion.
	RecordPullRequestRead(ctx context.Context, pr *PullRequest, discussion *PullRequestDiscussion) error
	// ListPullRequestComments lists the reviews and comments of a merge
	// request's pull request, oldest first, each with the review and
	// thread it belongs to by devpad's ids.
	ListPullRequestComments(ctx context.Context, mergeRequestID int64) ([]*PullRequestComment, error)
	// MarkPullRequestCommentsSent records that the user sent comments of
	// a merge request's pull request to its task's agent at a time.
	MarkPullRequestCommentsSent(ctx context.Context, mergeRequestID int64, ids []int64, at time.Time) error
	// SetPullRequestHead records that a merge request's pull request's
	// branch is at head on the forge, as devpad just pushed it or brought
	// it in.
	SetPullRequestHead(ctx context.Context, mergeRequestID int64, head string) error
	// SetPullRequestProblem records why devpad couldn't read a merge
	// request's pull request, keeping what it read before.
	SetPullRequestProblem(ctx context.Context, mergeRequestID int64, problem string) error
	// ClearPullRequestNeed records that the user has seen what happened to
	// a merge request's pull request.
	ClearPullRequestNeed(ctx context.Context, mergeRequestID int64) error
	// ListNeedingYou lists the user's open merge requests whose pull
	// request needs them, without the pull request. Only an open merge
	// request's pull request comes to need the user, and one that closed or
	// merged since needs them no more.
	ListNeedingYou(ctx context.Context, userID int64) ([]*MergeRequest, error)
}

type repository struct {
	db *sql.DB
}

// NewRepository creates a new merge request Repository backed by SQLite.
func NewRepository(db *sql.DB) Repository {
	return &repository{db: db}
}

const mrColumns = `id, project_id, user_id, task_id, opened_by, title, description, source_branch, target_branch, status, head_sha, base_sha, merge_sha, merged_at, merged_by, pipeline_override, pipeline_override_id, review_awaits_pipeline, look_closely, look_closely_head, created_at, updated_at`

func (r *repository) Create(ctx context.Context, mr *MergeRequest) error {
	now := time.Now()
	if mr.OpenedBy == "" {
		mr.OpenedBy = AuthorUser
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO merge_requests (project_id, user_id, task_id, opened_by, title, description, source_branch, target_branch, status, head_sha, base_sha, merge_sha, merged_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		mr.ProjectID, mr.UserID, nullableID(mr.TaskID), mr.OpenedBy, mr.Title, mr.Description, mr.SourceBranch, mr.TargetBranch, mr.Status, mr.HeadSHA, mr.BaseSHA, mr.MergeSHA, mr.MergedAt, now, now,
	)
	if err != nil {
		return fmt.Errorf("inserting merge request: %w", err)
	}
	if mr.ID, err = result.LastInsertId(); err != nil {
		return fmt.Errorf("getting inserted id: %w", err)
	}
	mr.CreatedAt, mr.UpdatedAt = now, now
	return nil
}

func (r *repository) GetByID(ctx context.Context, id int64) (*MergeRequest, error) {
	return oneOrNil(scanMergeRequest(r.db.QueryRowContext(ctx, `SELECT `+mrColumns+` FROM merge_requests WHERE id = ?`, id)))
}

func (r *repository) GetOpenBySource(ctx context.Context, projectID int64, sourceBranch string) (*MergeRequest, error) {
	return oneOrNil(scanMergeRequest(r.db.QueryRowContext(ctx,
		`SELECT `+mrColumns+` FROM merge_requests WHERE project_id = ? AND source_branch = ? AND status = 'open'`, projectID, sourceBranch)))
}

func (r *repository) ListByProjectID(ctx context.Context, projectID int64) ([]*MergeRequest, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+mrColumns+`, EXISTS (SELECT 1 FROM merge_request_reviews rv WHERE rv.merge_request_id = merge_requests.id AND rv.author = 'agent' AND rv.status = 'pending')
		 FROM merge_requests WHERE project_id = ? ORDER BY id DESC`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing merge requests: %w", err)
	}
	return collect(rows, func(row rowScanner) (*MergeRequest, error) {
		var reviewing bool
		mr, err := scanMergeRequest(row, &reviewing)
		if err != nil {
			return nil, err
		}
		mr.AgentReviewing = reviewing
		return mr, nil
	})
}

func (r *repository) ListOpenByTarget(ctx context.Context, projectID int64, target string) ([]*MergeRequest, error) {
	// The partial index of open merge requests by source holds every open
	// one of the project.
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+mrColumns+` FROM merge_requests WHERE project_id = ? AND status = 'open' AND target_branch = ? ORDER BY id`, projectID, target)
	if err != nil {
		return nil, fmt.Errorf("listing open merge requests into %s: %w", target, err)
	}
	return collect(rows, func(row rowScanner) (*MergeRequest, error) { return scanMergeRequest(row) })
}

func (r *repository) ListOpen(ctx context.Context) ([]*MergeRequest, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+mrColumns+` FROM merge_requests WHERE status = 'open' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing open merge requests: %w", err)
	}
	return collect(rows, func(row rowScanner) (*MergeRequest, error) { return scanMergeRequest(row) })
}

func (r *repository) SetReviewAwaitsPipeline(ctx context.Context, id int64, awaits bool) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_requests SET review_awaits_pipeline = ? WHERE id = ?`, awaits, id); err != nil {
		return fmt.Errorf("recording whether the review waits for the pipeline: %w", err)
	}
	return nil
}

func (r *repository) SetLookClosely(ctx context.Context, id int64, head string, mark LookCloselySummary) error {
	data, err := encodeLookClosely(mark)
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_requests SET look_closely = ?, look_closely_head = ? WHERE id = ? AND head_sha = ?`, data, head, id, head); err != nil {
		return fmt.Errorf("keeping the look-closely mark: %w", err)
	}
	return nil
}

func (r *repository) Update(ctx context.Context, mr *MergeRequest) error {
	now := time.Now()
	var override string
	var overridePipeline any
	if o := mr.PipelineOverride; o != nil {
		override, overridePipeline = string(o.State), nullableID(o.PipelineID)
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE merge_requests SET title = ?, description = ?, status = ?, head_sha = ?, base_sha = ?, merge_sha = ?, merged_at = ?, merged_by = ?, pipeline_override = ?, pipeline_override_id = ?, updated_at = ? WHERE id = ?`,
		mr.Title, mr.Description, mr.Status, mr.HeadSHA, mr.BaseSHA, mr.MergeSHA, mr.MergedAt, mr.MergedBy, override, overridePipeline, now, mr.ID,
	); err != nil {
		return fmt.Errorf("updating merge request: %w", err)
	}
	mr.UpdatedAt = now
	return nil
}

func (r *repository) UpdateHead(ctx context.Context, mr *MergeRequest, head string, source PushSource) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	now := time.Now()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO merge_request_pushes (merge_request_id, source, before_sha, head_sha, created_at) VALUES (?, ?, ?, ?, ?)`,
		mr.ID, source, mr.HeadSHA, head, now,
	); err != nil {
		return fmt.Errorf("inserting push: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE merge_requests SET title = ?, description = ?, head_sha = ?, updated_at = ? WHERE id = ?`,
		mr.Title, mr.Description, head, now, mr.ID,
	); err != nil {
		return fmt.Errorf("updating merge request: %w", err)
	}
	if source == PushTask {
		if _, err := tx.ExecContext(ctx,
			`UPDATE merge_request_comments SET head_sha = ? WHERE merge_request_id = ? AND COALESCE(reply_to, id) IN (
				SELECT id FROM merge_request_comments WHERE merge_request_id = ? AND author = ? AND head_sha = ? AND reply_to IS NULL)`,
			head, mr.ID, mr.ID, AuthorTaskAgent, mr.HeadSHA,
		); err != nil {
			return fmt.Errorf("moving the task agent's comments: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing push: %w", err)
	}
	mr.HeadSHA, mr.UpdatedAt = head, now
	return nil
}

func (r *repository) ListPushes(ctx context.Context, mergeRequestID int64) ([]*Push, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, merge_request_id, source, before_sha, head_sha, created_at FROM merge_request_pushes WHERE merge_request_id = ? ORDER BY id`, mergeRequestID)
	if err != nil {
		return nil, fmt.Errorf("listing pushes: %w", err)
	}
	return collect(rows, func(row rowScanner) (*Push, error) {
		var p Push
		err := row.Scan(&p.ID, &p.MergeRequestID, &p.Source, &p.BeforeSHA, &p.HeadSHA, &p.CreatedAt)
		return &p, err
	})
}

const pullRequestColumns = `merge_request_id, host, repo, number, url, head_repo, head_branch, head_sha, base_branch, draft, opened_at,
	state, forge_head_sha, merge_sha, merger, ended_at, review, checks, checks_total, checks_failed, checks_pending, checks_url,
	checked_at, follow_problem, unmerged_commits, needs_you, discussion_read_at`

func scanPullRequest(row rowScanner) (*PullRequest, error) {
	var pr PullRequest
	var endedAt, checkedAt, discussionReadAt sql.NullTime
	err := row.Scan(&pr.MergeRequestID, &pr.Host, &pr.Repo, &pr.Number, &pr.URL, &pr.HeadRepo, &pr.HeadBranch, &pr.HeadSHA, &pr.BaseBranch, &pr.Draft, &pr.OpenedAt,
		&pr.State, &pr.ForgeHeadSHA, &pr.MergeSHA, &pr.Merger, &endedAt, &pr.Review, &pr.Checks.State, &pr.Checks.Total, &pr.Checks.Failed, &pr.Checks.Pending, &pr.Checks.URL,
		&checkedAt, &pr.FollowProblem, &pr.UnmergedCommits, &pr.NeedsYou, &discussionReadAt)
	if endedAt.Valid {
		pr.EndedAt = &endedAt.Time
	}
	if checkedAt.Valid {
		pr.CheckedAt = &checkedAt.Time
	}
	if discussionReadAt.Valid {
		pr.DiscussionReadAt = &discussionReadAt.Time
	}
	return &pr, err
}

func (r *repository) CreatePullRequest(ctx context.Context, pr *PullRequest) error {
	now := time.Now()
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO merge_request_pull_requests (merge_request_id, host, repo, number, url, head_repo, head_branch, head_sha, base_branch, draft, opened_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		pr.MergeRequestID, pr.Host, pr.Repo, pr.Number, pr.URL, pr.HeadRepo, pr.HeadBranch, pr.HeadSHA, pr.BaseBranch, pr.Draft, now,
	); err != nil {
		return fmt.Errorf("recording pull request: %w", err)
	}
	pr.OpenedAt = now
	if pr.State == "" {
		pr.State = PullRequestOpen
	}
	return nil
}

func (r *repository) ListFollowedPullRequests(ctx context.Context) ([]*FollowedPullRequest, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT p.merge_request_id, m.user_id, m.project_id, m.status = 'open', p.state, p.checked_at
		 FROM merge_request_pull_requests p JOIN merge_requests m ON m.id = p.merge_request_id
		 WHERE p.state = 'open' OR (p.state = 'closed' AND m.status = 'open')
		 ORDER BY p.merge_request_id`)
	if err != nil {
		return nil, fmt.Errorf("listing followed pull requests: %w", err)
	}
	return collect(rows, func(row rowScanner) (*FollowedPullRequest, error) {
		var p FollowedPullRequest
		var checkedAt sql.NullTime
		if err := row.Scan(&p.MergeRequestID, &p.UserID, &p.ProjectID, &p.MergeRequestOpen, &p.State, &checkedAt); err != nil {
			return nil, err
		}
		if checkedAt.Valid {
			p.CheckedAt = &checkedAt.Time
		}
		return &p, nil
	})
}

func (r *repository) RecordPullRequestRead(ctx context.Context, pr *PullRequest, discussion *PullRequestDiscussion) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	discussionReadAt := pr.DiscussionReadAt
	if discussion != nil {
		discussionReadAt = pr.CheckedAt
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE merge_request_pull_requests SET state = ?, draft = ?, forge_head_sha = ?, merge_sha = ?, merger = ?, ended_at = ?,
		 review = ?, checks = ?, checks_total = ?, checks_failed = ?, checks_pending = ?, checks_url = ?,
		 checked_at = ?, follow_problem = '', unmerged_commits = ?, needs_you = ?, discussion_read_at = ?
		 WHERE merge_request_id = ?`,
		pr.State, pr.Draft, pr.ForgeHeadSHA, pr.MergeSHA, pr.Merger, pr.EndedAt,
		pr.Review, pr.Checks.State, pr.Checks.Total, pr.Checks.Failed, pr.Checks.Pending, pr.Checks.URL,
		pr.CheckedAt, pr.UnmergedCommits, pr.NeedsYou, discussionReadAt, pr.MergeRequestID,
	); err != nil {
		return fmt.Errorf("recording what devpad read of the pull request: %w", err)
	}
	if discussion != nil {
		if err := writeDiscussion(ctx, tx, pr.MergeRequestID, discussion); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing what devpad read of the pull request: %w", err)
	}
	pr.FollowProblem, pr.DiscussionReadAt = "", discussionReadAt
	return nil
}

// writeDiscussion writes a pull request's reviews and comments as the forge
// has them, only those that changed since devpad kept them, and drops those
// it no longer has where devpad read all of it.
func writeDiscussion(ctx context.Context, tx *sql.Tx, mrID int64, d *PullRequestDiscussion) error {
	read := make(map[string]bool, len(d.Comments))
	for i := range d.Comments {
		c := &d.Comments[i]
		read[c.key()] = true
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, review_state, review_forge_id, reply_to_forge_id,
			 author, maintainer, own, bot, body, body_cut, path, line, old_side, outdated, resolved, commit_sha, url, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (merge_request_id, kind, forge_id) DO UPDATE SET review_state = excluded.review_state,
			 review_forge_id = excluded.review_forge_id, reply_to_forge_id = excluded.reply_to_forge_id, author = excluded.author,
			 maintainer = MAX(maintainer, excluded.maintainer), own = excluded.own, bot = excluded.bot, body = excluded.body, body_cut = excluded.body_cut,
			 path = excluded.path, line = excluded.line, old_side = excluded.old_side, outdated = excluded.outdated,
			 resolved = excluded.resolved, commit_sha = excluded.commit_sha, url = excluded.url,
			 created_at = excluded.created_at, updated_at = excluded.updated_at
			 WHERE review_state IS NOT excluded.review_state OR review_forge_id IS NOT excluded.review_forge_id
			 OR reply_to_forge_id IS NOT excluded.reply_to_forge_id OR author IS NOT excluded.author
			 OR excluded.maintainer > maintainer OR own IS NOT excluded.own OR bot IS NOT excluded.bot
			 OR body IS NOT excluded.body OR body_cut IS NOT excluded.body_cut OR path IS NOT excluded.path
			 OR line IS NOT excluded.line OR old_side IS NOT excluded.old_side OR outdated IS NOT excluded.outdated
			 OR resolved IS NOT excluded.resolved OR commit_sha IS NOT excluded.commit_sha OR url IS NOT excluded.url
			 OR created_at IS NOT excluded.created_at OR updated_at IS NOT excluded.updated_at`,
			mrID, c.ForgeID, c.Kind, c.ReviewState, c.ReviewForgeID, c.ReplyToForgeID,
			c.Author, c.Maintainer, c.Own, c.Bot, c.Body, c.BodyCut, c.Path, c.Line, c.OldSide, c.Outdated, c.Resolved, c.CommitSHA, c.URL,
			c.CreatedAt, c.UpdatedAt,
		); err != nil {
			return fmt.Errorf("recording the pull request's comment %s: %w", c.key(), err)
		}
	}
	if !d.Complete {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, kind, forge_id FROM merge_request_pull_request_comments WHERE merge_request_id = ?`, mrID)
	if err != nil {
		return fmt.Errorf("listing the pull request's comments: %w", err)
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var kind, forgeID string
		if err := rows.Scan(&id, &kind, &forgeID); err != nil {
			rows.Close()
			return fmt.Errorf("scanning the pull request's comments: %w", err)
		}
		if !read[kind+" "+forgeID] {
			gone = append(gone, id)
		}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("listing the pull request's comments: %w", err)
	}
	for _, id := range gone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM merge_request_pull_request_comments WHERE id = ?`, id); err != nil {
			return fmt.Errorf("dropping a comment the forge no longer has: %w", err)
		}
	}
	return nil
}

const pullRequestCommentColumns = `id, merge_request_id, forge_id, kind, review_state, review_forge_id, reply_to_forge_id, author, maintainer, own, bot,
	body, body_cut, path, line, old_side, outdated, resolved, commit_sha, url, created_at, updated_at, read_at, sent_at`

func (r *repository) ListPullRequestComments(ctx context.Context, mergeRequestID int64) ([]*PullRequestComment, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+pullRequestCommentColumns+` FROM merge_request_pull_request_comments WHERE merge_request_id = ? ORDER BY created_at, id`, mergeRequestID)
	if err != nil {
		return nil, fmt.Errorf("listing the pull request's comments: %w", err)
	}
	comments, err := collect(rows, func(row rowScanner) (*PullRequestComment, error) {
		var c PullRequestComment
		var sentAt sql.NullTime
		err := row.Scan(&c.ID, &c.MergeRequestID, &c.ForgeID, &c.Kind, &c.ReviewState, &c.ReviewForgeID, &c.ReplyToForgeID,
			&c.Author, &c.Maintainer, &c.Own, &c.Bot, &c.Body, &c.BodyCut, &c.Path, &c.Line, &c.OldSide, &c.Outdated, &c.Resolved,
			&c.CommitSHA, &c.URL, &c.CreatedAt, &c.UpdatedAt, &c.ReadAt, &sentAt)
		if sentAt.Valid {
			c.SentAt = &sentAt.Time
		}
		return &c, err
	})
	if err != nil {
		return nil, err
	}
	// A line comment's review, and a reply's thread, by devpad's ids: a
	// reply is of its thread's kind.
	byKey := make(map[string]int64, len(comments))
	for _, c := range comments {
		byKey[c.key()] = c.ID
	}
	for _, c := range comments {
		if c.ReviewForgeID != "" {
			c.ReviewID = byKey[string(PullRequestCommentReview)+" "+c.ReviewForgeID]
		}
		if c.ReplyToForgeID != "" {
			c.ReplyTo = byKey[string(c.Kind)+" "+c.ReplyToForgeID]
		}
	}
	return comments, nil
}

func (r *repository) MarkPullRequestCommentsSent(ctx context.Context, mergeRequestID int64, ids []int64, at time.Time) error {
	for _, id := range ids {
		if _, err := r.db.ExecContext(ctx,
			`UPDATE merge_request_pull_request_comments SET sent_at = ? WHERE id = ? AND merge_request_id = ?`, at, id, mergeRequestID); err != nil {
			return fmt.Errorf("recording the pull request's comments sent: %w", err)
		}
	}
	return nil
}

func (r *repository) SetPullRequestHead(ctx context.Context, mergeRequestID int64, head string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_request_pull_requests SET head_sha = ?, forge_head_sha = ? WHERE merge_request_id = ?`, head, head, mergeRequestID); err != nil {
		return fmt.Errorf("recording the pull request's branch: %w", err)
	}
	return nil
}

func (r *repository) SetPullRequestProblem(ctx context.Context, mergeRequestID int64, problem string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_request_pull_requests SET follow_problem = ? WHERE merge_request_id = ?`, problem, mergeRequestID); err != nil {
		return fmt.Errorf("recording why devpad couldn't read the pull request: %w", err)
	}
	return nil
}

func (r *repository) ClearPullRequestNeed(ctx context.Context, mergeRequestID int64) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_request_pull_requests SET needs_you = '' WHERE merge_request_id = ? AND needs_you != ''`, mergeRequestID); err != nil {
		return fmt.Errorf("recording the pull request seen: %w", err)
	}
	return nil
}

func (r *repository) ListNeedingYou(ctx context.Context, userID int64) ([]*MergeRequest, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+mrColumns+` FROM merge_requests
		 WHERE user_id = ? AND status = 'open' AND id IN (SELECT merge_request_id FROM merge_request_pull_requests WHERE needs_you != '')
		 ORDER BY id`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing merge requests needing you: %w", err)
	}
	return collect(rows, func(row rowScanner) (*MergeRequest, error) { return scanMergeRequest(row) })
}

func (r *repository) GetPullRequest(ctx context.Context, mergeRequestID int64) (*PullRequest, error) {
	return oneOrNil(scanPullRequest(r.db.QueryRowContext(ctx,
		`SELECT `+pullRequestColumns+` FROM merge_request_pull_requests WHERE merge_request_id = ?`, mergeRequestID)))
}

func (r *repository) ListPullRequests(ctx context.Context, projectID int64) ([]*PullRequest, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+pullRequestColumns+` FROM merge_request_pull_requests WHERE merge_request_id IN (SELECT id FROM merge_requests WHERE project_id = ?)`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing pull requests: %w", err)
	}
	return collect(rows, scanPullRequest)
}

const reviewColumns = `id, merge_request_id, author, status, verdict, body, head_sha, target_sha, workspace_id, conversation_id, run_id, agent_id, model, effort, auto_fix, round, budget_usd, cost_usd, error, auto_merge_error, run_settled, created_at, updated_at`

func (r *repository) CreateReview(ctx context.Context, rv *Review) error {
	now := time.Now()
	// Every review is of some round, the first unless it follows another.
	rv.Round = max(rv.Round, 1)
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO merge_request_reviews (merge_request_id, author, status, verdict, body, head_sha, target_sha, workspace_id, conversation_id, run_id, agent_id, model, effort, auto_fix, round, budget_usd, error, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rv.MergeRequestID, rv.Author, rv.Status, rv.Verdict, rv.Body, rv.HeadSHA, rv.TargetSHA, nullableID(rv.WorkspaceID), nullableID(rv.ConversationID), nullableID(rv.RunID), rv.AgentID, rv.Model, rv.Effort, rv.AutoFix, rv.Round, rv.BudgetUSD, rv.Error, now, now,
	)
	if err != nil {
		return fmt.Errorf("inserting review: %w", err)
	}
	if rv.ID, err = result.LastInsertId(); err != nil {
		return fmt.Errorf("getting inserted id: %w", err)
	}
	rv.CreatedAt, rv.UpdatedAt = now, now
	return nil
}

func (r *repository) GetReview(ctx context.Context, id int64) (*Review, error) {
	return oneOrNil(scanReview(r.db.QueryRowContext(ctx, `SELECT `+reviewColumns+` FROM merge_request_reviews WHERE id = ?`, id)))
}

func (r *repository) GetReviewByRunID(ctx context.Context, runID int64) (*Review, error) {
	return oneOrNil(scanReview(r.db.QueryRowContext(ctx, `SELECT `+reviewColumns+` FROM merge_request_reviews WHERE run_id = ?`, runID)))
}

func (r *repository) GetPendingReviewByWorkspace(ctx context.Context, workspaceID int64) (*Review, error) {
	return oneOrNil(scanReview(r.db.QueryRowContext(ctx,
		`SELECT `+reviewColumns+` FROM merge_request_reviews WHERE workspace_id = ? AND status = 'pending' ORDER BY id DESC LIMIT 1`, workspaceID)))
}

func (r *repository) ListReviews(ctx context.Context, mergeRequestID int64) ([]*Review, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+reviewColumns+` FROM merge_request_reviews WHERE merge_request_id = ? ORDER BY id`, mergeRequestID)
	if err != nil {
		return nil, fmt.Errorf("listing reviews: %w", err)
	}
	return collect(rows, scanReview)
}

func (r *repository) ListPendingReviews(ctx context.Context) ([]*Review, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+reviewColumns+` FROM merge_request_reviews WHERE status = 'pending' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing pending reviews: %w", err)
	}
	return collect(rows, scanReview)
}

func (r *repository) UpdateReview(ctx context.Context, rv *Review) error {
	now := time.Now()
	if _, err := r.db.ExecContext(ctx,
		`UPDATE merge_request_reviews SET status = ?, verdict = ?, body = ?, target_sha = ?, workspace_id = ?, conversation_id = ?, run_id = ?, model = ?, effort = ?, budget_usd = ?, error = ?, updated_at = ? WHERE id = ?`,
		rv.Status, rv.Verdict, rv.Body, rv.TargetSHA, nullableID(rv.WorkspaceID), nullableID(rv.ConversationID), nullableID(rv.RunID), rv.Model, rv.Effort, rv.BudgetUSD, rv.Error, now, rv.ID,
	); err != nil {
		return fmt.Errorf("updating review: %w", err)
	}
	rv.UpdatedAt = now
	return nil
}

func (r *repository) RecordReviewCost(ctx context.Context, id int64, spentUSD float64) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_request_reviews SET cost_usd = MAX(cost_usd, ?) WHERE id = ?`, spentUSD, id); err != nil {
		return fmt.Errorf("recording review cost: %w", err)
	}
	return nil
}

func (r *repository) ListUnsettledReviews(ctx context.Context) ([]*Review, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+reviewColumns+` FROM merge_request_reviews WHERE author = 'agent' AND status = 'submitted' AND run_settled = 0 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing unsettled reviews: %w", err)
	}
	return collect(rows, scanReview)
}

func (r *repository) SettleRun(ctx context.Context, id int64, autoMergeError string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE merge_request_reviews SET run_settled = 1, auto_merge_error = ?, updated_at = ? WHERE id = ?`, autoMergeError, time.Now(), id); err != nil {
		return fmt.Errorf("settling the review's run: %w", err)
	}
	return nil
}

func (r *repository) SettleRunsOf(ctx context.Context, mergeRequestID int64) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE merge_request_reviews SET run_settled = 1, updated_at = ? WHERE merge_request_id = ? AND author = 'agent' AND status = 'submitted' AND run_settled = 0`,
		time.Now(), mergeRequestID,
	); err != nil {
		return fmt.Errorf("settling the merge request's reviews: %w", err)
	}
	return nil
}

func (r *repository) CreateComment(ctx context.Context, c *Comment) error {
	now := time.Now()
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO merge_request_comments (merge_request_id, review_id, reply_to, author, path, line, body, head_sha, blocking, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.MergeRequestID, nullableID(c.ReviewID), nullableID(c.ReplyTo), c.Author, c.Path, c.Line, c.Body, c.HeadSHA, c.Blocking, now,
	)
	if err != nil {
		return fmt.Errorf("inserting comment: %w", err)
	}
	if c.ID, err = result.LastInsertId(); err != nil {
		return fmt.Errorf("getting inserted id: %w", err)
	}
	c.CreatedAt = now
	return nil
}

const commentColumns = `id, merge_request_id, review_id, reply_to, author, path, line, body, head_sha, blocking, created_at, resolved_by, resolved_at`

func (r *repository) GetComment(ctx context.Context, id int64) (*Comment, error) {
	return oneOrNil(scanComment(r.db.QueryRowContext(ctx, `SELECT `+commentColumns+` FROM merge_request_comments WHERE id = ?`, id)))
}

func (r *repository) ListComments(ctx context.Context, mergeRequestID int64) ([]*Comment, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+commentColumns+` FROM merge_request_comments WHERE merge_request_id = ? ORDER BY id`, mergeRequestID)
	if err != nil {
		return nil, fmt.Errorf("listing comments: %w", err)
	}
	return collect(rows, scanComment)
}

func (r *repository) CountReviewComments(ctx context.Context, reviewID int64) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM merge_request_comments WHERE review_id = ?`, reviewID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting comments: %w", err)
	}
	return n, nil
}

func (r *repository) CountAuthorComments(ctx context.Context, mergeRequestID int64, author Author) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM merge_request_comments WHERE merge_request_id = ? AND author = ?`, mergeRequestID, author).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting comments: %w", err)
	}
	return n, nil
}

func (r *repository) SetResolved(ctx context.Context, commentID int64, by Author) error {
	var at any
	if by != "" {
		at = time.Now()
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE merge_request_comments SET resolved_by = ?, resolved_at = ? WHERE id = ? AND reply_to IS NULL`, by, at, commentID,
	); err != nil {
		return fmt.Errorf("resolving comment: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

// scanMergeRequest scans mrColumns, then any extra columns into extra.
// unreadableMarks are the kept marks that didn't decode, so each is logged
// once rather than on every read of its merge request, such as each poll
// of the list.
var unreadableMarks markSet

type markSet struct {
	mu   sync.Mutex
	seen map[markKey]bool
}

type markKey struct {
	mrID       int64
	head, mark string
}

// maxUnreadableMarks bounds the set; past it, it starts again empty.
const maxUnreadableMarks = 1024

// first reports whether a mark of the merge request's head is met for the
// first time.
func (m *markSet) first(mrID int64, head, mark string) bool {
	key := markKey{mrID: mrID, head: head, mark: mark}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen[key] {
		return false
	}
	if m.seen == nil || len(m.seen) >= maxUnreadableMarks {
		m.seen = make(map[markKey]bool)
	}
	m.seen[key] = true
	return true
}

func scanMergeRequest(row rowScanner, extra ...any) (*MergeRequest, error) {
	var mr MergeRequest
	var taskID sql.NullInt64
	var mergedAt sql.NullTime
	var override string
	var overridePipeline sql.NullInt64
	var mark, markHead string
	dest := append([]any{&mr.ID, &mr.ProjectID, &mr.UserID, &taskID, &mr.OpenedBy, &mr.Title, &mr.Description, &mr.SourceBranch, &mr.TargetBranch, &mr.Status, &mr.HeadSHA, &mr.BaseSHA, &mr.MergeSHA, &mergedAt, &mr.MergedBy, &override, &overridePipeline, &mr.ReviewAwaitsPipeline, &mark, &markHead, &mr.CreatedAt, &mr.UpdatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	// A mark of another head is out of date, so it isn't the merge
	// request's.
	// One that doesn't read is no reason to fail reading the merge
	// request: it has none, and devpad works it out again.
	if markHead != "" && markHead == mr.HeadSHA {
		lc, err := decodeLookClosely(mark)
		if err != nil && unreadableMarks.first(mr.ID, markHead, mark) {
			log.Printf("merge request %d: %v; it has no look-closely mark until devpad works it out again", mr.ID, err)
		}
		mr.LookClosely = lc
	}
	mr.TaskID = taskID.Int64
	if mergedAt.Valid {
		mr.MergedAt = &mergedAt.Time
	}
	if override != "" {
		mr.PipelineOverride = &PipelineOverride{State: GateState(override), PipelineID: overridePipeline.Int64}
	}
	return &mr, nil
}

func scanReview(row rowScanner) (*Review, error) {
	var rv Review
	var workspaceID, conversationID, runID sql.NullInt64
	if err := row.Scan(&rv.ID, &rv.MergeRequestID, &rv.Author, &rv.Status, &rv.Verdict, &rv.Body, &rv.HeadSHA, &rv.TargetSHA, &workspaceID, &conversationID, &runID, &rv.AgentID, &rv.Model, &rv.Effort, &rv.AutoFix, &rv.Round, &rv.BudgetUSD, &rv.CostUSD, &rv.Error, &rv.AutoMergeError, &rv.RunSettled, &rv.CreatedAt, &rv.UpdatedAt); err != nil {
		return nil, err
	}
	rv.WorkspaceID, rv.ConversationID, rv.RunID = workspaceID.Int64, conversationID.Int64, runID.Int64
	return &rv, nil
}

func scanComment(row rowScanner) (*Comment, error) {
	var c Comment
	var reviewID, replyTo sql.NullInt64
	var resolvedAt sql.NullTime
	if err := row.Scan(&c.ID, &c.MergeRequestID, &reviewID, &replyTo, &c.Author, &c.Path, &c.Line, &c.Body, &c.HeadSHA, &c.Blocking, &c.CreatedAt, &c.ResolvedBy, &resolvedAt); err != nil {
		return nil, err
	}
	c.ReviewID, c.ReplyTo = reviewID.Int64, replyTo.Int64
	if resolvedAt.Valid {
		c.ResolvedAt = &resolvedAt.Time
	}
	return &c, nil
}

func oneOrNil[T any](v *T, err error) (*T, error) {
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("querying: %w", err)
	}
	return v, nil
}

func collect[T any](rows *sql.Rows, scan func(rowScanner) (*T, error)) ([]*T, error) {
	defer rows.Close()
	var out []*T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning row: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rows: %w", err)
	}
	return out, nil
}

func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
