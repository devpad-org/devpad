package database

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMigration086RebuildsMergeRequestsKeepingWhatReferencesThem(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "devpad.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	migrateBefore(t, db, "086")

	for _, stmt := range []string{
		`INSERT INTO users (id, username, email, password) VALUES (1, 'owner', 'owner@example.com', 'x')`,
		`INSERT INTO projects (id, user_id, name, status) VALUES (1, 1, 'shop', 'ready')`,
		`INSERT INTO tasks (id, project_id, user_id, title, status, model) VALUES (1, 1, 1, 'fix', 'in_review', 'm')`,
		`INSERT INTO merge_requests (id, project_id, user_id, task_id, title, source_branch, target_branch, status, head_sha, opened_by)
		 VALUES (1, 1, 1, 1, 'Fix it', 'task/1-fix', 'main', 'open', 'aaa', 'task_agent')`,
		`INSERT INTO merge_requests (id, project_id, user_id, title, source_branch, target_branch, status, head_sha, merge_sha, merged_at, merged_by, pipeline_override)
		 VALUES (2, 1, 1, 'Release', 'develop', 'main', 'merged', 'bbb', 'ccc', CURRENT_TIMESTAMP, 'user', 'failed')`,
		// A merge request deleted since: its id is never given again.
		`INSERT INTO merge_requests (id, project_id, user_id, title, source_branch, target_branch) VALUES (3, 1, 1, 'Gone', 'gone', 'main')`,
		`DELETE FROM merge_requests WHERE id = 3`,
		`INSERT INTO merge_request_reviews (id, merge_request_id, author, status, verdict) VALUES (1, 1, 'agent', 'submitted', 'approve')`,
		`INSERT INTO merge_request_comments (id, merge_request_id, review_id, author, body) VALUES (1, 1, 1, 'agent', 'Looks right')`,
		`INSERT INTO merge_request_pushes (id, merge_request_id, source, head_sha) VALUES (1, 1, 'task', 'aaa')`,
		`INSERT INTO pipelines (id, project_id, user_id, uid, kind, merge_request_id, source_branch, target_branch, head_sha, target_sha, config_source, status, trigger, created_at)
		 VALUES (1, 1, 1, 'p1', 'merge_request', 1, 'task/1-fix', 'main', 'aaa', 'ddd', 'file', 'passed', 'push', CURRENT_TIMESTAMP)`,
		`UPDATE merge_requests SET pipeline_override_id = 1 WHERE id = 2`,
		`INSERT INTO merge_request_pull_requests (merge_request_id, host, repo, number, url, head_repo, head_branch, head_sha, base_branch)
		 VALUES (1, 'github.com', 'acme/widget', 12, 'https://github.com/acme/widget/pull/12', 'me/widget', 'task/1-fix', 'aaa', 'main')`,
	} {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var foreignKeys int
	if err := db.conn.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Fatalf("foreign keys = %d (%v) after migrating, want them on", foreignKeys, err)
	}
	rows, err := db.conn.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("checking foreign keys: %v", err)
	}
	if rows.Next() {
		var table, parent string
		var rowid, fkid any
		rows.Scan(&table, &rowid, &parent, &fkid)
		t.Fatalf("row %v of %s references a missing %s", rowid, table, parent)
	}
	rows.Close()

	for table, want := range map[string]int{
		"merge_requests": 2, "merge_request_reviews": 1, "merge_request_comments": 1,
		"merge_request_pushes": 1, "pipelines": 1, "merge_request_pull_requests": 1,
	} {
		var n int
		if err := db.conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("counting %s: %v", table, err)
		}
		if n != want {
			t.Errorf("%s has %d rows, want %d", table, n, want)
		}
	}

	var openedBy, mergedBy, override string
	var overrideID int64
	if err := db.conn.QueryRow(`SELECT opened_by FROM merge_requests WHERE id = 1`).Scan(&openedBy); err != nil || openedBy != "task_agent" {
		t.Fatalf("opened_by = %q (%v)", openedBy, err)
	}
	if err := db.conn.QueryRow(`SELECT merged_by, pipeline_override, pipeline_override_id FROM merge_requests WHERE id = 2`).Scan(&mergedBy, &override, &overrideID); err != nil {
		t.Fatalf("reading the merged merge request: %v", err)
	}
	if mergedBy != "user" || override != "failed" || overrideID != 1 {
		t.Fatalf("merged by %q over %q (%d)", mergedBy, override, overrideID)
	}

	// Still one open merge request from a branch at a time.
	if _, err := db.conn.Exec(`INSERT INTO merge_requests (project_id, user_id, title, source_branch, target_branch) VALUES (1, 1, 'x', 'task/1-fix', 'main')`); err == nil {
		t.Fatal("a second open merge request from task/1-fix was taken")
	}

	// The new value, and none other.
	if _, err := db.conn.Exec(`UPDATE merge_requests SET status = 'merged', merged_by = 'upstream' WHERE id = 1`); err != nil {
		t.Fatalf("merging upstream: %v", err)
	}
	for _, refused := range []string{
		`UPDATE merge_requests SET merged_by = 'someone' WHERE id = 1`,
		`UPDATE merge_requests SET status = 'lost' WHERE id = 1`,
		`UPDATE merge_requests SET opened_by = 'someone' WHERE id = 1`,
		`UPDATE merge_requests SET pipeline_override = 'passed' WHERE id = 2`,
		`UPDATE merge_requests SET pipeline_override = 'failed' WHERE id = 1`,
		`INSERT INTO merge_requests (project_id, user_id, title, source_branch, target_branch, merged_by) VALUES (1, 1, 'x', 'x', 'main', 'someone')`,
		`INSERT INTO merge_requests (project_id, user_id, title, source_branch, target_branch, status) VALUES (1, 1, 'x', 'x', 'main', 'lost')`,
		`INSERT INTO merge_requests (project_id, user_id, title, source_branch, target_branch, opened_by) VALUES (1, 1, 'x', 'x', 'main', 'someone')`,
		`UPDATE merge_request_pull_requests SET state = 'lost'`,
		`UPDATE merge_request_pull_requests SET review = 'lgtm'`,
		`UPDATE merge_request_pull_requests SET checks = 'green'`,
		`UPDATE merge_request_pull_requests SET needs_you = 'everything'`,
		`INSERT INTO merge_request_pull_requests (merge_request_id, host, repo, number, url, head_repo, head_branch, head_sha, base_branch, needs_you)
		 VALUES (2, 'github.com', 'acme/widget', 13, 'https://github.com/acme/widget/pull/13', 'me/widget', 'develop', 'bbb', 'main', 'everything')`,
	} {
		if _, err := db.conn.Exec(refused); err == nil {
			t.Errorf("%s was taken", strings.Join(strings.Fields(refused), " "))
		}
	}

	var id int64
	if err := db.conn.QueryRow(`INSERT INTO merge_requests (project_id, user_id, title, source_branch, target_branch) VALUES (1, 1, 'New', 'new', 'main') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("opening a merge request: %v", err)
	}
	if id != 4 {
		t.Fatalf("the new merge request is %d, want 4: the deleted one's id came back", id)
	}

	var state, needsYou string
	if err := db.conn.QueryRow(`SELECT state, needs_you FROM merge_request_pull_requests WHERE merge_request_id = 1`).Scan(&state, &needsYou); err != nil || state != "open" || needsYou != "" {
		t.Fatalf("pull request %q needing %q (%v)", state, needsYou, err)
	}
	// The pull request's value lists take each of their values.
	if _, err := db.conn.Exec(`UPDATE merge_request_pull_requests
		SET state = 'merged', review = 'changes_requested', checks = 'waiting', needs_you = 'merged' WHERE merge_request_id = 1`); err != nil {
		t.Fatalf("recording a read: %v", err)
	}

	// What references a merge request references the new table: deleting
	// one deletes what is its.
	if _, err := db.conn.Exec(`DELETE FROM merge_requests WHERE id = 1`); err != nil {
		t.Fatalf("deleting a merge request: %v", err)
	}
	for _, table := range []string{"merge_request_reviews", "merge_request_comments", "merge_request_pushes", "pipelines", "merge_request_pull_requests"} {
		var n int
		if err := db.conn.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE merge_request_id = 1`).Scan(&n); err != nil {
			t.Fatalf("counting %s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("%s kept %d rows of a deleted merge request", table, n)
		}
	}
}

func TestMigrationWithForeignKeysOffFailsWhatItBreaks(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "devpad.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range []string{
		`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE parents (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parents(id) ON DELETE CASCADE)`,
		`INSERT INTO parents (id) VALUES (1), (2)`,
		`INSERT INTO children (id, parent_id) VALUES (1, 1), (2, 2)`,
	} {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	// Rebuilding the parent table keeps its children, as foreign keys on
	// would not.
	rebuild := foreignKeysOff + `
CREATE TABLE parents_new (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '');
INSERT INTO parents_new (id) SELECT id FROM parents;
DROP TABLE parents;
ALTER TABLE parents_new RENAME TO parents;`
	if err := db.apply("900_rebuild", rebuild); err != nil {
		t.Fatalf("rebuilding: %v", err)
	}
	var children int
	if err := db.conn.QueryRow(`SELECT COUNT(*) FROM children`).Scan(&children); err != nil || children != 2 {
		t.Fatalf("%d children (%v) after rebuilding their parents' table", children, err)
	}

	// One that leaves a child without its parent is rolled back.
	broken := foreignKeysOff + `
DELETE FROM parents WHERE id = 2;`
	if err := db.apply("901_broken", broken); err == nil {
		t.Fatal("a migration that orphaned a row was applied")
	}
	var parents, applied int
	db.conn.QueryRow(`SELECT COUNT(*) FROM parents`).Scan(&parents)
	db.conn.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = '901_broken'`).Scan(&applied)
	if parents != 2 || applied != 0 {
		t.Fatalf("%d parents and %d records after a refused migration", parents, applied)
	}

	var on int
	if err := db.conn.QueryRow(`PRAGMA foreign_keys`).Scan(&on); err != nil || on != 1 {
		t.Fatalf("foreign keys = %d (%v) after the migrations", on, err)
	}
	if _, err := db.conn.Exec(`INSERT INTO children (id, parent_id) VALUES (3, 99)`); err == nil {
		t.Fatal("foreign keys are no longer checked")
	}
}
