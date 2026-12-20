package database

import (
	"path/filepath"
	"testing"
)

func TestMigration088KeepsPushesAndTakesPullRequestOnes(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "devpad.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	migrateBefore(t, db, "088")

	for _, stmt := range []string{
		`INSERT INTO users (id, username, email, password) VALUES (1, 'owner', 'owner@example.com', 'x')`,
		`INSERT INTO projects (id, user_id, name, status) VALUES (1, 1, 'shop', 'ready')`,
		`INSERT INTO merge_requests (id, project_id, user_id, title, source_branch, target_branch, head_sha) VALUES (1, 1, 1, 'Fix it', 'fix', 'main', 'bbb')`,
		`INSERT INTO merge_request_pushes (id, merge_request_id, source, before_sha, head_sha) VALUES (1, 1, 'task', '', 'aaa')`,
		`INSERT INTO merge_request_pushes (id, merge_request_id, source, before_sha, head_sha) VALUES (2, 1, 'upstream', 'aaa', 'bbb')`,
		// A push deleted since: its id is never given again.
		`INSERT INTO merge_request_pushes (id, merge_request_id, source, head_sha) VALUES (3, 1, 'workspace', 'ccc')`,
		`DELETE FROM merge_request_pushes WHERE id = 3`,
	} {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var sources string
	if err := db.conn.QueryRow(`SELECT group_concat(source || ':' || before_sha || '>' || head_sha, ' ') FROM (SELECT * FROM merge_request_pushes ORDER BY id)`).Scan(&sources); err != nil {
		t.Fatalf("reading pushes: %v", err)
	}
	if sources != "task:>aaa upstream:aaa>bbb" {
		t.Fatalf("pushes = %q", sources)
	}

	var id int64
	if err := db.conn.QueryRow(`INSERT INTO merge_request_pushes (merge_request_id, source, before_sha, head_sha) VALUES (1, 'pull_request', 'bbb', 'ddd') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("a push from the pull request: %v", err)
	}
	if id != 4 {
		t.Fatalf("new push has id %d, want 4", id)
	}
	for _, refused := range []string{
		`INSERT INTO merge_request_pushes (merge_request_id, source, head_sha) VALUES (1, 'someone', 'eee')`,
		`UPDATE merge_request_pushes SET source = 'someone' WHERE id = 1`,
		`INSERT INTO merge_request_pushes (merge_request_id, source, head_sha) VALUES (9, 'task', 'eee')`,
	} {
		if _, err := db.conn.Exec(refused); err == nil {
			t.Errorf("%s was taken", refused)
		}
	}
	// Deleting the merge request deletes its pushes.
	if _, err := db.conn.Exec(`DELETE FROM merge_requests WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.conn.QueryRow(`SELECT COUNT(*) FROM merge_request_pushes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d pushes left (%v)", n, err)
	}
}
