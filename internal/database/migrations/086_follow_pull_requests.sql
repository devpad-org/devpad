-- migrate: foreign_keys=off
-- Devpad follows the pull requests merge requests became, and a merge
-- request whose pull request merged on the upstream's forge is merged by
-- the upstream: merged_by 'upstream'.
--
-- merged_by's values were a CHECK on the column, which SQLite changes only
-- by making the table again, so merge_requests is rebuilt with its rows,
-- with foreign keys off for the rebuild (the first line above): with them
-- on, dropping the old table would delete every review, comment, push,
-- pipeline and pull request of every merge request. Its value lists
-- (status, opened_by, merged_by) become triggers, as those added since 074
-- are, so a new value needs no rebuild again. Triggers and indexes go with
-- their table, so every one of merge_requests' is made again below, the
-- pipeline override's from 076 included; a migration that rebuilds
-- merge_requests again must do the same.

CREATE TABLE merge_requests_new (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id             INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id                INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id                INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
    title                  TEXT    NOT NULL,
    description            TEXT    NOT NULL DEFAULT '',
    source_branch          TEXT    NOT NULL,
    target_branch          TEXT    NOT NULL,
    status                 TEXT    NOT NULL DEFAULT 'open',
    head_sha               TEXT    NOT NULL DEFAULT '',
    base_sha               TEXT    NOT NULL DEFAULT '',
    merge_sha              TEXT    NOT NULL DEFAULT '',
    merged_at              DATETIME,
    created_at             DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at             DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    opened_by              TEXT    NOT NULL DEFAULT 'user',
    merged_by              TEXT    NOT NULL DEFAULT '',
    pipeline_override      TEXT    NOT NULL DEFAULT ''
        CHECK (pipeline_override = '' OR (status = 'merged' AND merged_by = 'user')),
    pipeline_override_id   INTEGER REFERENCES pipelines(id) ON DELETE SET NULL
        CHECK (pipeline_override_id IS NULL OR pipeline_override != ''),
    review_awaits_pipeline INTEGER NOT NULL DEFAULT 0
        CHECK (review_awaits_pipeline IN (0, 1)),
    look_closely           TEXT    NOT NULL DEFAULT '',
    look_closely_head      TEXT    NOT NULL DEFAULT ''
);

INSERT INTO merge_requests_new (
    id, project_id, user_id, task_id, title, description, source_branch, target_branch, status,
    head_sha, base_sha, merge_sha, merged_at, created_at, updated_at, opened_by, merged_by,
    pipeline_override, pipeline_override_id, review_awaits_pipeline, look_closely, look_closely_head)
SELECT
    id, project_id, user_id, task_id, title, description, source_branch, target_branch, status,
    head_sha, base_sha, merge_sha, merged_at, created_at, updated_at, opened_by, merged_by,
    pipeline_override, pipeline_override_id, review_awaits_pipeline, look_closely, look_closely_head
FROM merge_requests;

-- AUTOINCREMENT never gives a deleted merge request's id again, which the
-- new table would otherwise forget, counting on from the last row left.
DELETE FROM sqlite_sequence WHERE name = 'merge_requests_new';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'merge_requests_new', seq FROM sqlite_sequence WHERE name = 'merge_requests';

DROP TABLE merge_requests;
ALTER TABLE merge_requests_new RENAME TO merge_requests;

CREATE INDEX idx_merge_requests_project_id ON merge_requests(project_id);
CREATE UNIQUE INDEX idx_merge_requests_open_source ON merge_requests(project_id, source_branch) WHERE status = 'open';
CREATE INDEX idx_merge_requests_pipeline_override ON merge_requests(pipeline_override_id) WHERE pipeline_override_id IS NOT NULL;

CREATE TRIGGER merge_requests_status_insert BEFORE INSERT ON merge_requests
WHEN NEW.status NOT IN ('open', 'merged', 'closed')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is open, merged or closed');
END;
CREATE TRIGGER merge_requests_status_update BEFORE UPDATE OF status ON merge_requests
WHEN NEW.status NOT IN ('open', 'merged', 'closed')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is open, merged or closed');
END;

-- Who opened a merge request: the user, a task's agent, or the assistant
-- in the project's workspace.
CREATE TRIGGER merge_requests_opened_by_insert BEFORE INSERT ON merge_requests
WHEN NEW.opened_by NOT IN ('user', 'task_agent', 'assistant')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is opened by the user, a task''s agent or the assistant');
END;
CREATE TRIGGER merge_requests_opened_by_update BEFORE UPDATE OF opened_by ON merge_requests
WHEN NEW.opened_by NOT IN ('user', 'task_agent', 'assistant')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is opened by the user, a task''s agent or the assistant');
END;

-- Who merged a merge request: the user, devpad after a review agent
-- approved it, or the upstream, where its pull request merged. Empty while
-- it is not merged.
CREATE TRIGGER merge_requests_merged_by_insert BEFORE INSERT ON merge_requests
WHEN NEW.merged_by NOT IN ('', 'user', 'auto', 'upstream')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is merged by the user, devpad or the upstream');
END;
CREATE TRIGGER merge_requests_merged_by_update BEFORE UPDATE OF merged_by ON merge_requests
WHEN NEW.merged_by NOT IN ('', 'user', 'auto', 'upstream')
BEGIN
    SELECT RAISE(ABORT, 'a merge request is merged by the user, devpad or the upstream');
END;

-- The gate states the user can merge over (pipeline.Gate.Overridable), as
-- 076 made them.
CREATE TRIGGER merge_requests_pipeline_override_insert BEFORE INSERT ON merge_requests
WHEN NEW.pipeline_override NOT IN ('', 'queued', 'running', 'not_run', 'out_of_date', 'failed', 'invalid', 'error', 'cancelled')
BEGIN
    SELECT RAISE(ABORT, 'a pipeline override names a gate state the user can merge over');
END;
CREATE TRIGGER merge_requests_pipeline_override_update BEFORE UPDATE OF pipeline_override ON merge_requests
WHEN NEW.pipeline_override NOT IN ('', 'queued', 'running', 'not_run', 'out_of_date', 'failed', 'invalid', 'error', 'cancelled')
BEGIN
    SELECT RAISE(ABORT, 'a pipeline override names a gate state the user can merge over');
END;

-- A pull request as devpad last read it from its forge, which it does in
-- the background with its owner's token while it is open.
--
-- state is open, closed or merged, as the forge says; forge_head_sha the
-- commit its branch is at there, which a maintainer's push can move past
-- head_sha, what devpad pushed. Once it merged, merge_sha is the commit the
-- forge merged it as, merger the login of who merged it, and ended_at when
-- it merged or closed. review is what the upstream's maintainers decided of
-- it ('' for neither), and checks what its checks came to ('' where it has
-- none, 'waiting' where they wait for a maintainer to let them run), with
-- how many there are, failed and still running, and checks_url the forge's
-- page of them, built from the host's own address. checked_at is when
-- devpad last read it, and follow_problem why devpad can't follow it now, as a
-- sentence, empty while it can. unmerged_commits counts the commits of its
-- merge request it merged without, where the merge request moved on after
-- devpad pushed it, and so stayed open.
--
-- needs_you is what happened to it that the user hasn't seen: a
-- maintainer approved it or asked for changes, or it closed, or merged
-- without commits of its merge request. Opening the merge request clears it.
--
-- Their value lists (state, review, checks, needs_you) are triggers, below,
-- not CHECKs, so a new value needs no rebuild of the table.
ALTER TABLE merge_request_pull_requests ADD COLUMN state TEXT NOT NULL DEFAULT 'open';
ALTER TABLE merge_request_pull_requests ADD COLUMN forge_head_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN merge_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN merger TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN ended_at DATETIME;
ALTER TABLE merge_request_pull_requests ADD COLUMN review TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN checks TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN checks_total INTEGER NOT NULL DEFAULT 0 CHECK (checks_total >= 0);
ALTER TABLE merge_request_pull_requests ADD COLUMN checks_failed INTEGER NOT NULL DEFAULT 0 CHECK (checks_failed >= 0);
ALTER TABLE merge_request_pull_requests ADD COLUMN checks_pending INTEGER NOT NULL DEFAULT 0 CHECK (checks_pending >= 0);
ALTER TABLE merge_request_pull_requests ADD COLUMN checks_url TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN checked_at DATETIME;
ALTER TABLE merge_request_pull_requests ADD COLUMN follow_problem TEXT NOT NULL DEFAULT '';
ALTER TABLE merge_request_pull_requests ADD COLUMN unmerged_commits INTEGER NOT NULL DEFAULT 0 CHECK (unmerged_commits >= 0);
ALTER TABLE merge_request_pull_requests ADD COLUMN needs_you TEXT NOT NULL DEFAULT '';

CREATE TRIGGER merge_request_pull_requests_state_insert BEFORE INSERT ON merge_request_pull_requests
WHEN NEW.state NOT IN ('open', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request is open, closed or merged');
END;
CREATE TRIGGER merge_request_pull_requests_state_update BEFORE UPDATE OF state ON merge_request_pull_requests
WHEN NEW.state NOT IN ('open', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request is open, closed or merged');
END;
CREATE TRIGGER merge_request_pull_requests_review_insert BEFORE INSERT ON merge_request_pull_requests
WHEN NEW.review NOT IN ('', 'approved', 'changes_requested')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s review is approved, changes_requested or neither');
END;
CREATE TRIGGER merge_request_pull_requests_review_update BEFORE UPDATE OF review ON merge_request_pull_requests
WHEN NEW.review NOT IN ('', 'approved', 'changes_requested')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s review is approved, changes_requested or neither');
END;
CREATE TRIGGER merge_request_pull_requests_checks_insert BEFORE INSERT ON merge_request_pull_requests
WHEN NEW.checks NOT IN ('', 'pending', 'waiting', 'passed', 'failed')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s checks are pending, waiting, passed, failed or none');
END;
CREATE TRIGGER merge_request_pull_requests_checks_update BEFORE UPDATE OF checks ON merge_request_pull_requests
WHEN NEW.checks NOT IN ('', 'pending', 'waiting', 'passed', 'failed')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s checks are pending, waiting, passed, failed or none');
END;
CREATE TRIGGER merge_request_pull_requests_needs_you_insert BEFORE INSERT ON merge_request_pull_requests
WHEN NEW.needs_you NOT IN ('', 'approved', 'changes_requested', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request needs you for an approval, a request for changes, closing or merging, or not at all');
END;
CREATE TRIGGER merge_request_pull_requests_needs_you_update BEFORE UPDATE OF needs_you ON merge_request_pull_requests
WHEN NEW.needs_you NOT IN ('', 'approved', 'changes_requested', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request needs you for an approval, a request for changes, closing or merging, or not at all');
END;
