-- A pull request's discussion, as devpad last read it from its forge while
-- following the pull request: its reviews (GitHub's verdicts and their
-- summaries), the comments on lines of its change, and those on the pull
-- request as a whole. Each is the forge's, never edited in devpad: a read
-- writes it again as the forge has it, and drops one the forge no longer
-- has once devpad has read all of the discussion.
--
-- forge_id is the forge's id of the comment, unique among comments of its
-- kind, as GitHub numbers each kind apart. review_forge_id is the review a
-- line comment was left in, reply_to_forge_id the first comment of the
-- thread it answers, both empty for none. author is who wrote it, as a
-- login; maintainer says they are one of the repository's own people, as
-- devpad read them once (a read that can't tell, as when GitLab won't say,
-- doesn't take it back); own
-- that they are the user's own account, which opened the pull request, and
-- bot an app's account. body is its Markdown, cleaned and cut (body_cut).
-- path and line are where a line comment is, line counting in the old
-- version of the file where old_side says so, and 0 for a whole file;
-- outdated says it was left on an earlier version of the change, and
-- resolved that its thread is resolved, where the forge says. url is its
-- place on the forge, which devpad built from the host's own address.
-- created_at and updated_at are the forge's, read_at when devpad first read
-- it, and sent_at when the user last sent it to the task's agent.
CREATE TABLE merge_request_pull_request_comments (
    id                INTEGER  PRIMARY KEY AUTOINCREMENT,
    merge_request_id  INTEGER  NOT NULL REFERENCES merge_request_pull_requests(merge_request_id) ON DELETE CASCADE,
    forge_id          TEXT     NOT NULL,
    kind              TEXT     NOT NULL,
    review_state      TEXT     NOT NULL DEFAULT '',
    review_forge_id   TEXT     NOT NULL DEFAULT '',
    reply_to_forge_id TEXT     NOT NULL DEFAULT '',
    author            TEXT     NOT NULL DEFAULT '',
    maintainer        INTEGER  NOT NULL DEFAULT 0 CHECK (maintainer IN (0, 1)),
    own               INTEGER  NOT NULL DEFAULT 0 CHECK (own IN (0, 1)),
    bot               INTEGER  NOT NULL DEFAULT 0 CHECK (bot IN (0, 1)),
    body              TEXT     NOT NULL DEFAULT '',
    body_cut          INTEGER  NOT NULL DEFAULT 0 CHECK (body_cut IN (0, 1)),
    path              TEXT     NOT NULL DEFAULT '',
    line              INTEGER  NOT NULL DEFAULT 0 CHECK (line >= 0),
    old_side          INTEGER  NOT NULL DEFAULT 0 CHECK (old_side IN (0, 1)),
    outdated          INTEGER  NOT NULL DEFAULT 0 CHECK (outdated IN (0, 1)),
    resolved          INTEGER  NOT NULL DEFAULT 0 CHECK (resolved IN (0, 1)),
    commit_sha        TEXT     NOT NULL DEFAULT '',
    url               TEXT     NOT NULL,
    created_at        DATETIME NOT NULL,
    updated_at        DATETIME NOT NULL,
    read_at           DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    sent_at           DATETIME,
    UNIQUE (merge_request_id, kind, forge_id)
);

-- Its value lists are triggers, not CHECKs, as merge_request_pull_requests'
-- are, so a new value needs no rebuild of the table.
CREATE TRIGGER merge_request_pull_request_comments_kind_insert BEFORE INSERT ON merge_request_pull_request_comments
WHEN NEW.kind NOT IN ('review', 'line', 'conversation')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s comment is a review, on a line, or on the whole pull request');
END;
CREATE TRIGGER merge_request_pull_request_comments_kind_update BEFORE UPDATE OF kind ON merge_request_pull_request_comments
WHEN NEW.kind NOT IN ('review', 'line', 'conversation')
BEGIN
    SELECT RAISE(ABORT, 'a pull request''s comment is a review, on a line, or on the whole pull request');
END;
CREATE TRIGGER merge_request_pull_request_comments_review_state_insert BEFORE INSERT ON merge_request_pull_request_comments
WHEN NEW.review_state NOT IN ('', 'approved', 'changes_requested', 'commented', 'dismissed')
BEGIN
    SELECT RAISE(ABORT, 'a review approved, requested changes, commented or was dismissed');
END;
CREATE TRIGGER merge_request_pull_request_comments_review_state_update BEFORE UPDATE OF review_state ON merge_request_pull_request_comments
WHEN NEW.review_state NOT IN ('', 'approved', 'changes_requested', 'commented', 'dismissed')
BEGIN
    SELECT RAISE(ABORT, 'a review approved, requested changes, commented or was dismissed');
END;

-- discussion_read_at is when devpad last read the pull request's
-- discussion, NULL before it first has: what that first read finds was
-- there already, so it isn't news to the user.
ALTER TABLE merge_request_pull_requests ADD COLUMN discussion_read_at DATETIME;

-- A pull request also needs the user when the upstream's maintainers left
-- comments on it that devpad hadn't read before: needs_you is 'commented'.
DROP TRIGGER merge_request_pull_requests_needs_you_insert;
DROP TRIGGER merge_request_pull_requests_needs_you_update;
CREATE TRIGGER merge_request_pull_requests_needs_you_insert BEFORE INSERT ON merge_request_pull_requests
WHEN NEW.needs_you NOT IN ('', 'approved', 'changes_requested', 'commented', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request needs you for an approval, a request for changes, comments, closing or merging, or not at all');
END;
CREATE TRIGGER merge_request_pull_requests_needs_you_update BEFORE UPDATE OF needs_you ON merge_request_pull_requests
WHEN NEW.needs_you NOT IN ('', 'approved', 'changes_requested', 'commented', 'closed', 'merged')
BEGIN
    SELECT RAISE(ABORT, 'a pull request needs you for an approval, a request for changes, comments, closing or merging, or not at all');
END;
