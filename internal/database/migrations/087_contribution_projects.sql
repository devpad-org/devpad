-- A contribution project: one whose changes land on its upstream through
-- pull requests, which the user turns on as "Changes land through pull
-- requests". Nothing merges into its protected branches in devpad, devpad
-- never pushes them upstream, and they move only by syncing from the
-- upstream. Off for every project until the user turns it on.
ALTER TABLE projects ADD COLUMN lands_through_pull_requests INTEGER NOT NULL DEFAULT 0;
