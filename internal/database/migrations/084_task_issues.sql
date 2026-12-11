-- The forge issue a task was made from, set only when the task is created
-- and never changed: its forge host, the repository's path there (the
-- project's upstream then), its number, the link to it devpad built from
-- the host's own address, and its title as the forge had it then. A task
-- made from no issue has a NULL issue_number and empty text. Whether the
-- issue is open is read from the forge when it's shown, never kept.
ALTER TABLE tasks ADD COLUMN issue_host TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN issue_repo TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN issue_number INTEGER CHECK (issue_number IS NULL OR issue_number > 0);
ALTER TABLE tasks ADD COLUMN issue_url TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN issue_title TEXT NOT NULL DEFAULT '';
