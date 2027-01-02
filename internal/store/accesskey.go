package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AccessKey is one free-mail access key. Only the SHA-256 hash is persisted;
// the plaintext value exists solely in the create response.
type AccessKey struct {
	ID         int64
	Name       string
	Hash       string
	CreatedAt  string
	ExpiresAt  string // RFC3339, or "" when the key never expires
	LastUsedAt string // RFC3339, or "" when never used
}

// Expired reports whether the key has an expiry at or before nowT.
func (k AccessKey) Expired(nowT time.Time) bool {
	if k.ExpiresAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, k.ExpiresAt)
	if err != nil {
		return false
	}
	return !nowT.Before(t)
}

// CreateAccessKey inserts a key row. expiresAt is ignored when !hasExpiry.
func (s *Store) CreateAccessKey(name, hash string, expiresAt time.Time, hasExpiry bool) (*AccessKey, error) {
	created := now()
	exp := ""
	if hasExpiry {
		exp = expiresAt.UTC().Format(time.RFC3339)
	}
	res, err := s.db.Exec(
		`INSERT INTO public_access_keys (name, hash, created_at, expires_at, last_used_at) VALUES (?,?,?,?,'')`,
		name, hash, created, exp,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &AccessKey{ID: id, Name: name, Hash: hash, CreatedAt: created, ExpiresAt: exp}, nil
}

// ListAccessKeys returns every key, newest first.
func (s *Store) ListAccessKeys() ([]AccessKey, error) {
	rows, err := s.db.Query(
		`SELECT id, name, hash, created_at, expires_at, last_used_at FROM public_access_keys ORDER BY id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccessKey{}
	for rows.Next() {
		var k AccessKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Hash, &k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// DeleteAccessKey removes one key row. Existing mailbox sessions, accounts and
// other keys are untouched.
func (s *Store) DeleteAccessKey(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM public_access_keys WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// PurgeExpiredAccessKeys deletes only key rows whose expiry has passed.
// Sessions, accounts and settings are never touched.
func (s *Store) PurgeExpiredAccessKeys(nowT time.Time) (int64, error) {
	res, err := s.db.Exec(
		`DELETE FROM public_access_keys WHERE expires_at != '' AND expires_at <= ?`,
		nowT.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// TouchAccessKey records last use, throttled to one write per key per minute.
func (s *Store) TouchAccessKey(id int64, nowT time.Time) {
	ts := nowT.UTC().Format(time.RFC3339)
	cutoff := nowT.UTC().Add(-time.Minute).Format(time.RFC3339)
	_, _ = s.db.Exec(
		`UPDATE public_access_keys SET last_used_at=? WHERE id=? AND (last_used_at='' OR last_used_at <= ?)`,
		ts, id, cutoff,
	)
}

// migrateLegacyAccessKey moves the old single key stored in settings into
// public_access_keys, removes the legacy settings rows, and drops migrated keys
// that are already expired. Safe to call on every startup.
func migrateLegacyAccessKey(db *sql.DB) error {
	var hash string
	err := db.QueryRow(`SELECT value FROM settings WHERE key='public_access_key_hash'`).Scan(&hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	hash = strings.TrimSpace(hash)
	if hash != "" {
		expires := ""
		var exp string
		switch scanErr := db.QueryRow(`SELECT value FROM settings WHERE key='public_access_key_expires_at'`).Scan(&exp); {
		case scanErr == nil:
			if t, perr := time.Parse(time.RFC3339, strings.TrimSpace(exp)); perr == nil {
				expires = t.UTC().Format(time.RFC3339)
			}
		case !errors.Is(scanErr, sql.ErrNoRows):
			return scanErr
		}
		if _, err := db.Exec(
			`INSERT OR IGNORE INTO public_access_keys (name, hash, created_at, expires_at, last_used_at) VALUES ('migrated',?,?,?,'')`,
			hash, now(), expires,
		); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`DELETE FROM settings WHERE key IN ('public_access_key_hash','public_access_key_expires_at')`); err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM public_access_keys WHERE expires_at != '' AND expires_at <= ?`, now())
	return err
}
