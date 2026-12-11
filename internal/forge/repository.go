package forge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Account is a user's saved token for one forge host, with what the forge
// said of it when it was saved or last checked.
type Account struct {
	UserID int64
	Host   string
	// Token is sealed with the server's cipher.
	Token     string
	Login     string
	Scopes    []string
	ExpiresAt *time.Time
	CheckedAt time.Time
	UpdatedAt time.Time
}

// Repository stores users' forge accounts. It only ever sees tokens sealed.
type Repository interface {
	List(ctx context.Context, userID int64) ([]Account, error)
	// Get returns nil when the user has no token for the host.
	Get(ctx context.Context, userID int64, host string) (*Account, error)
	// Save adds or replaces the user's token for a.Host.
	Save(ctx context.Context, a Account) error
	// UpdateIdentity records what the forge said of a token on a check, if
	// the account still has that sealed token; it reports whether it did.
	UpdateIdentity(ctx context.Context, userID int64, host, sealed string, id Identity, checkedAt time.Time) (bool, error)
	Delete(ctx context.Context, userID int64, host string) error
}

type repository struct {
	db *sql.DB
}

// NewRepository creates a SQLite-backed forge account repository.
func NewRepository(db *sql.DB) Repository {
	return &repository{db: db}
}

const accountColumns = `user_id, host, token, login, scopes, expires_at, checked_at, updated_at`

func (r *repository) List(ctx context.Context, userID int64) ([]Account, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+accountColumns+` FROM user_forge_accounts WHERE user_id = ? ORDER BY host`, userID)
	if err != nil {
		return nil, fmt.Errorf("querying forge accounts: %w", err)
	}
	defer rows.Close()
	var accounts []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating forge accounts: %w", err)
	}
	return accounts, nil
}

func (r *repository) Get(ctx context.Context, userID int64, host string) (*Account, error) {
	a, err := scanAccount(r.db.QueryRowContext(ctx,
		`SELECT `+accountColumns+` FROM user_forge_accounts WHERE user_id = ? AND host = ?`, userID, host))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (r *repository) Save(ctx context.Context, a Account) error {
	scopes, err := scopesColumn(a.Scopes)
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO user_forge_accounts (user_id, host, token, login, scopes, expires_at, checked_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(user_id, host) DO UPDATE SET
		     token = excluded.token, login = excluded.login, scopes = excluded.scopes,
		     expires_at = excluded.expires_at, checked_at = excluded.checked_at, updated_at = excluded.updated_at`,
		a.UserID, a.Host, a.Token, a.Login, scopes, a.ExpiresAt, a.CheckedAt.UTC(), a.UpdatedAt.UTC(),
	); err != nil {
		return fmt.Errorf("saving forge account: %w", err)
	}
	return nil
}

func (r *repository) UpdateIdentity(ctx context.Context, userID int64, host, sealed string, id Identity, checkedAt time.Time) (bool, error) {
	scopes, err := scopesColumn(id.Scopes)
	if err != nil {
		return false, err
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE user_forge_accounts SET login = ?, scopes = ?, expires_at = ?, checked_at = ?
		 WHERE user_id = ? AND host = ? AND token = ?`,
		id.Login, scopes, id.ExpiresAt, checkedAt.UTC(), userID, host, sealed,
	)
	if err != nil {
		return false, fmt.Errorf("updating forge account: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("updating forge account: %w", err)
	}
	return n > 0, nil
}

func (r *repository) Delete(ctx context.Context, userID int64, host string) error {
	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM user_forge_accounts WHERE user_id = ? AND host = ?`, userID, host,
	); err != nil {
		return fmt.Errorf("deleting forge account: %w", err)
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAccount(row scanner) (*Account, error) {
	var (
		a       Account
		scopes  sql.NullString
		expires sql.NullTime
	)
	if err := row.Scan(&a.UserID, &a.Host, &a.Token, &a.Login, &scopes, &expires, &a.CheckedAt, &a.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("scanning forge account: %w", err)
	}
	if scopes.Valid {
		if err := json.Unmarshal([]byte(scopes.String), &a.Scopes); err != nil {
			return nil, fmt.Errorf("reading forge account scopes: %w", err)
		}
		if a.Scopes == nil {
			a.Scopes = []string{}
		}
	}
	if expires.Valid {
		t := expires.Time.UTC()
		a.ExpiresAt = &t
	}
	return &a, nil
}

// scopesColumn stores scopes as a JSON array, or NULL when unknown.
func scopesColumn(scopes []string) (any, error) {
	if scopes == nil {
		return nil, nil
	}
	b, err := json.Marshal(scopes)
	if err != nil {
		return nil, fmt.Errorf("encoding forge account scopes: %w", err)
	}
	return string(b), nil
}
