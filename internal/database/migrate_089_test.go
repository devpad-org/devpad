package database

import (
	"path/filepath"
	"testing"
)

func TestMigration089KeepsPullRequestCommentsAndNeedsForThem(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "devpad.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	migrateBefore(t, db, "089")

	for _, stmt := range []string{
		`INSERT INTO users (id, username, email, password) VALUES (1, 'owner', 'owner@example.com', 'x')`,
		`INSERT INTO projects (id, user_id, name, status) VALUES (1, 1, 'shop', 'ready')`,
		`INSERT INTO merge_requests (id, project_id, user_id, title, source_branch, target_branch, head_sha) VALUES (1, 1, 1, 'Fix it', 'fix', 'main', 'aaa')`,
		`INSERT INTO merge_request_pull_requests (merge_request_id, host, repo, number, url, head_repo, head_branch, head_sha, base_branch, needs_you)
		 VALUES (1, 'github.com', 'acme/widget', 12, 'https://github.com/acme/widget/pull/12', 'me/widget', 'fix', 'aaa', 'main', 'approved')`,
	} {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// A pull request devpad followed before keeps what needs the user, and
	// hasn't read its discussion yet.
	var need string
	var readAt any
	if err := db.conn.QueryRow(`SELECT needs_you, discussion_read_at FROM merge_request_pull_requests WHERE merge_request_id = 1`).Scan(&need, &readAt); err != nil {
		t.Fatal(err)
	}
	if need != "approved" || readAt != nil {
		t.Fatalf("needs_you %q, discussion read at %v", need, readAt)
	}

	for _, stmt := range []string{
		`UPDATE merge_request_pull_requests SET needs_you = 'commented' WHERE merge_request_id = 1`,
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, review_state, author, maintainer, body, url, created_at, updated_at)
		 VALUES (1, '101', 'review', 'changes_requested', 'maint', 1, 'Rename it.', 'https://github.com/acme/widget/pull/12#pullrequestreview-101', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		// GitHub numbers each kind of comment apart.
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, review_forge_id, author, body, path, line, url, created_at, updated_at)
		 VALUES (1, '101', 'line', '101', 'maint', 'Here.', 'cart.go', 4, 'https://github.com/acme/widget/pull/12#discussion_r101', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, refused := range []string{
		`UPDATE merge_request_pull_requests SET needs_you = 'bored' WHERE merge_request_id = 1`,
		// The same comment twice.
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, url, created_at, updated_at) VALUES (1, '101', 'line', 'u', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, url, created_at, updated_at) VALUES (1, '9', 'suggestion', 'u', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, review_state, url, created_at, updated_at) VALUES (1, '9', 'review', 'maybe', 'u', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`UPDATE merge_request_pull_request_comments SET kind = 'suggestion' WHERE forge_id = '101'`,
		`UPDATE merge_request_pull_request_comments SET review_state = 'maybe' WHERE kind = 'review'`,
		// Only a merge request with a pull request has its comments.
		`INSERT INTO merge_request_pull_request_comments (merge_request_id, forge_id, kind, url, created_at, updated_at) VALUES (2, '9', 'line', 'u', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.conn.Exec(refused); err == nil {
			t.Errorf("%s was taken", refused)
		}
	}

	// Deleting the merge request deletes its pull request's comments.
	if _, err := db.conn.Exec(`DELETE FROM merge_requests WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.conn.QueryRow(`SELECT COUNT(*) FROM merge_request_pull_request_comments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d comments left (%v)", n, err)
	}
}
