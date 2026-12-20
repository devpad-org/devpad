-- Devpad no longer has workspaces that belong to no project, left from
-- before projects, nor the conversion that made a project from one: every
-- workspace is a project's own or one of its sandboxes. A database that
-- still holds one, or a conversion that never finished, is refused here
-- rather than left with a workspace nothing can open, convert or delete, or
-- a key that was never replaced: the version before this one still converts
-- or deletes them. SQLite raises only from a trigger, so each check inserts
-- into a temporary table whose trigger refuses it.
CREATE TEMP TABLE devpad_091_found (what TEXT NOT NULL);

CREATE TEMP TRIGGER devpad_091_workspace BEFORE INSERT ON devpad_091_found
WHEN NEW.what = 'workspace'
BEGIN
    SELECT RAISE(ABORT, 'this version of devpad has no workspaces without a project, and this database still holds some (SELECT id, user_id, name FROM workspaces WHERE project_id IS NULL). Start the version of devpad before this one, have each owner convert theirs into a project or delete it (Home, under "Workspaces to convert"), then upgrade again.');
END;

CREATE TEMP TRIGGER devpad_091_conversion BEFORE INSERT ON devpad_091_found
WHEN NEW.what = 'conversion'
BEGIN
    SELECT RAISE(ABORT, 'this version of devpad no longer converts workspaces into projects, and this database holds conversions that never finished (SELECT project_id, workspace_id, state FROM project_conversions WHERE state != ''done''). Start the version of devpad before this one, which finishes them as it starts, or delete their projects there, then upgrade again.');
END;

INSERT INTO devpad_091_found (what)
SELECT 'workspace' WHERE EXISTS (SELECT 1 FROM workspaces WHERE project_id IS NULL);

INSERT INTO devpad_091_found (what)
SELECT 'conversion' WHERE EXISTS (SELECT 1 FROM project_conversions WHERE state != 'done');

DROP TRIGGER devpad_091_workspace;
DROP TRIGGER devpad_091_conversion;
DROP TABLE devpad_091_found;
