package database

import (
	"path/filepath"
	"strings"
	"testing"
)

// before091 is a database as the version before migration 091 left it, with
// a user, a ready project and that project's workspace.
func before091(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "devpad.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	migrateBefore(t, db, "091")
	exec(t, db,
		`INSERT INTO users (id, username, email, password) VALUES (1, 'owner', 'owner@example.com', 'x')`,
		`INSERT INTO projects (id, user_id, name, status) VALUES (1, 1, 'shop', 'ready')`,
		`INSERT INTO workspaces (id, user_id, name, project_id, kind) VALUES (1, 1, 'shop', 1, 'interactive')`,
		`INSERT INTO workspaces (id, user_id, name, project_id, kind, branch) VALUES (2, 1, 'task', 1, 'task', 'fix')`,
	)
	return db
}

func exec(t *testing.T, db *DB, stmts ...string) {
	t.Helper()
	for _, stmt := range stmts {
		if _, err := db.conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func applied(t *testing.T, db *DB, version string) bool {
	t.Helper()
	var n int
	if err := db.conn.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestMigration091TakesADatabaseOfProjectWorkspacesOnly(t *testing.T) {
	db := before091(t)
	// A conversion that finished is only a record now.
	exec(t, db, `INSERT INTO project_conversions (project_id, user_id, workspace_id, in_place, state) VALUES (1, 1, 1, 1, 'done')`)

	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !applied(t, db, "091_no_standalone_workspaces") {
		t.Fatal("migration 091 was not recorded")
	}
	// What the check was made with is gone, and the rows are as they were.
	var left int
	if err := db.conn.QueryRow(`SELECT COUNT(*) FROM sqlite_temp_master WHERE name LIKE 'devpad_091%'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("temporary objects left: %d %v", left, err)
	}
	var workspaces, conversions int
	if err := db.conn.QueryRow(`SELECT (SELECT COUNT(*) FROM workspaces), (SELECT COUNT(*) FROM project_conversions)`).Scan(&workspaces, &conversions); err != nil || workspaces != 2 || conversions != 1 {
		t.Fatalf("workspaces %d, conversions %d: %v", workspaces, conversions, err)
	}
}

func TestMigration091RefusesWhatItCannotCarry(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  string
		says []string
	}{
		{
			name: "a workspace without a project",
			row:  `INSERT INTO workspaces (id, user_id, name, kind) VALUES (3, 1, 'old', 'interactive')`,
			says: []string{"workspaces without a project", "project_id IS NULL", "Workspaces to convert"},
		},
		{
			name: "a conversion that stopped before its workspace was attached",
			row:  `INSERT INTO project_conversions (project_id, user_id, workspace_id, in_place, state) VALUES (1, 1, 1, 1, 'importing')`,
			says: []string{"conversions that never finished", "state != 'done'"},
		},
		{
			name: "a conversion with steps still to run",
			row:  `INSERT INTO project_conversions (project_id, user_id, workspace_id, in_place, state, rotation_pending) VALUES (1, 1, 1, 1, 'attached', 1)`,
			says: []string{"conversions that never finished"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := before091(t)
			exec(t, db, tc.row)

			err := db.Migrate()
			if err == nil {
				t.Fatal("the migration ran")
			}
			if !strings.Contains(err.Error(), "091_no_standalone_workspaces") {
				t.Errorf("the error does not name the migration: %v", err)
			}
			for _, want := range tc.says {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error does not say %q: %v", want, err)
				}
			}
			// Nothing of it stays, so the version before still runs on this
			// database, and this one refuses it again.
			if applied(t, db, "091_no_standalone_workspaces") {
				t.Fatal("a refused migration was recorded")
			}
			var left int
			if err := db.conn.QueryRow(`SELECT COUNT(*) FROM sqlite_temp_master WHERE name LIKE 'devpad_091%'`).Scan(&left); err != nil || left != 0 {
				t.Fatalf("temporary objects left: %d %v", left, err)
			}
			if err := db.Migrate(); err == nil {
				t.Fatal("the migration ran the second time")
			}

			// Once the row is dealt with, it runs.
			exec(t, db,
				`DELETE FROM workspaces WHERE project_id IS NULL`,
				`UPDATE project_conversions SET state = 'done'`,
			)
			if err := db.Migrate(); err != nil {
				t.Fatalf("migrate once cleared: %v", err)
			}
		})
	}
}
