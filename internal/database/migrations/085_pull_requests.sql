-- A project's fork: the path of the user's fork of its upstream, on the
-- upstream's forge host, such as me/widget. Devpad pushes the branches of
-- pull requests there, with the user's SSH key; empty means the project has
-- none, and pull requests push to the upstream itself. Devpad checks with
-- the forge that it is a fork of the upstream the user can push to before
-- saving it, and forgets it when the upstream moves to another repository.
ALTER TABLE projects ADD COLUMN fork_path TEXT NOT NULL DEFAULT '';

-- The pull request a merge request became on the project's upstream, which
-- the user opened from it. host and repo are the upstream's forge host and
-- path then, number its number there and url the link devpad built from
-- the host's own address. head_repo is where devpad pushed its branch (the
-- fork, or the upstream itself), head_branch that branch, head_sha the
-- commit it pushed, and base_branch the upstream's branch it goes into.
-- A merge request has one at most, and keeps it once it closes or merges.
CREATE TABLE merge_request_pull_requests (
    merge_request_id INTEGER  PRIMARY KEY REFERENCES merge_requests(id) ON DELETE CASCADE,
    host             TEXT     NOT NULL,
    repo             TEXT     NOT NULL,
    number           INTEGER  NOT NULL CHECK (number > 0),
    url              TEXT     NOT NULL,
    head_repo        TEXT     NOT NULL,
    head_branch      TEXT     NOT NULL,
    head_sha         TEXT     NOT NULL,
    base_branch      TEXT     NOT NULL,
    draft            INTEGER  NOT NULL DEFAULT 0 CHECK (draft IN (0, 1)),
    opened_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
