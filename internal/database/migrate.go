package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// foreignKeysOff is the first line of a migration that must run with
// foreign keys off: one that rebuilds a table other tables reference, as
// SQLite changes a column's CHECK or type only by making the table again
// (https://www.sqlite.org/lang_altertable.html#otheralter). With foreign
// keys on, dropping the old table would delete every row that references
// it, and renaming it would point those rows at the old copy. Such a
// migration runs on one connection with them off, fails if it leaves a row
// referencing one that isn't there, and turns them on again.
const foreignKeysOff = "-- migrate: foreign_keys=off"

// Migrate runs all pending SQL migrations in order.
func (db *DB) Migrate() error {
	if _, err := db.conn.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("creating migrations table: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("reading migrations dir: %w", err)
	}

	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		version := strings.TrimSuffix(name, filepath.Ext(name))

		var count int
		if err := db.conn.QueryRow("SELECT COUNT(*) FROM schema_migrations WHERE version = ?", version).Scan(&count); err != nil {
			return fmt.Errorf("checking migration %s: %w", version, err)
		}
		if count > 0 {
			continue
		}

		content, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("reading migration %s: %w", name, err)
		}
		if err := db.apply(version, string(content)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}

		log.Printf("applied migration: %s", name)
	}

	return nil
}

// apply runs one migration and records it, in one transaction.
func (db *DB) apply(version, content string) (err error) {
	ctx := context.Background()
	// One connection throughout, so that foreign keys are off on the very
	// connection the migration runs on, and on again before it goes back
	// to the pool.
	conn, err := db.conn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("getting a connection: %w", err)
	}
	defer conn.Close()

	keysOff := strings.HasPrefix(content, foreignKeysOff)
	if keysOff {
		if err := setForeignKeys(ctx, conn, false); err != nil {
			discard(conn)
			return err
		}
		defer func() {
			if onErr := setForeignKeys(ctx, conn, true); onErr != nil {
				// A connection left with foreign keys off must never be
				// used again.
				discard(conn)
				err = errors.Join(err, onErr)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	var before map[violation]bool
	if keysOff {
		if before, err = violations(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, content); err != nil {
		return fmt.Errorf("executing: %w", err)
	}
	if keysOff {
		after, err := violations(ctx, tx)
		if err != nil {
			return err
		}
		// A database can hold rows that broke a foreign key before; only
		// those the migration broke fail it.
		for v := range after {
			if !before[v] {
				return fmt.Errorf("row %d of %s references a row of %s that isn't there", v.rowid, v.table, v.parent)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version) VALUES (?)", version); err != nil {
		return fmt.Errorf("recording: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}
	return nil
}

// setForeignKeys turns foreign keys on or off on conn, and checks that they
// are, since SQLite ignores the pragma inside a transaction.
func setForeignKeys(ctx context.Context, conn *sql.Conn, on bool) error {
	want := 0
	if on {
		want = 1
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA foreign_keys = %d", want)); err != nil {
		return fmt.Errorf("setting foreign keys to %d: %w", want, err)
	}
	var got int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&got); err != nil {
		return fmt.Errorf("reading foreign keys: %w", err)
	}
	if got != want {
		return fmt.Errorf("foreign keys are %d, not %d", got, want)
	}
	return nil
}

// discard closes conn's connection to the database rather than return it
// to the pool.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// violation is a row whose foreign key names a row that isn't there.
type violation struct {
	table  string
	rowid  int64
	parent string
	fkid   int64
}

func violations(ctx context.Context, tx *sql.Tx) (map[violation]bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, fmt.Errorf("checking foreign keys: %w", err)
	}
	defer rows.Close()
	out := map[violation]bool{}
	for rows.Next() {
		var v violation
		var rowid sql.NullInt64
		if err := rows.Scan(&v.table, &rowid, &v.parent, &v.fkid); err != nil {
			return nil, fmt.Errorf("checking foreign keys: %w", err)
		}
		v.rowid = rowid.Int64
		out[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("checking foreign keys: %w", err)
	}
	return out, nil
}
