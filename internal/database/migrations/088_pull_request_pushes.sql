-- A merge request's source branch can also move when devpad brings in
-- commits pushed to its pull request's branch on the forge, as by the
-- upstream's maintainers, at the user's request: source is 'pull_request'
-- then.
--
-- source's values were a CHECK on the column, which SQLite changes only by
-- making the table again, so merge_request_pushes is rebuilt with its rows,
-- and its value list becomes triggers, as merge_requests' did in 086, so a
-- new value needs no rebuild again. No table references this one, so the
-- rebuild runs with foreign keys on, and its own reference to
-- merge_requests is checked as rows are copied.

CREATE TABLE merge_request_pushes_new (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    merge_request_id INTEGER NOT NULL REFERENCES merge_requests(id) ON DELETE CASCADE,
    source           TEXT    NOT NULL,
    before_sha       TEXT    NOT NULL DEFAULT '',
    head_sha         TEXT    NOT NULL,
    created_at       DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO merge_request_pushes_new (id, merge_request_id, source, before_sha, head_sha, created_at)
SELECT id, merge_request_id, source, before_sha, head_sha, created_at FROM merge_request_pushes;

-- AUTOINCREMENT never gives a deleted push's id again, which the new table
-- would otherwise forget, counting on from the last row left.
DELETE FROM sqlite_sequence WHERE name = 'merge_request_pushes_new';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'merge_request_pushes_new', seq FROM sqlite_sequence WHERE name = 'merge_request_pushes';

DROP TABLE merge_request_pushes;
ALTER TABLE merge_request_pushes_new RENAME TO merge_request_pushes;

CREATE INDEX idx_merge_request_pushes_mr ON merge_request_pushes(merge_request_id);

-- What moved the source branch: a task's agent finishing a round, a
-- publish from the project workspace, another merge request merged into
-- it, a sync from the upstream, or commits brought in from its pull
-- request's branch.
CREATE TRIGGER merge_request_pushes_source_insert BEFORE INSERT ON merge_request_pushes
WHEN NEW.source NOT IN ('task', 'workspace', 'merge', 'upstream', 'pull_request')
BEGIN
    SELECT RAISE(ABORT, 'a push comes from a task, the workspace, a merge, the upstream or a pull request');
END;
CREATE TRIGGER merge_request_pushes_source_update BEFORE UPDATE OF source ON merge_request_pushes
WHEN NEW.source NOT IN ('task', 'workspace', 'merge', 'upstream', 'pull_request')
BEGIN
    SELECT RAISE(ABORT, 'a push comes from a task, the workspace, a merge, the upstream or a pull request');
END;
