package store

import (
	"database/sql"
	"errors"
	"time"
)

// MailSession is a public lease on one mailbox: used for temp-mail web visitors
// and for API clients (bulk register flows) so no two callers get the same inbox.
type MailSession struct {
	Token      string
	AccountID  int64
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
	Client     string
	Account    *Account
}

// expireLeases frees mailboxes whose lease ran out and drops expired sessions.
func (s *Store) expireLeases(nowT time.Time) error {
	nowS := nowT.Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM mail_sessions WHERE expires_at < ?`, nowS); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE accounts SET in_use=0, leased_at='', lease_expires_at=''
		WHERE in_use=1 AND lease_expires_at < ?`, nowS)
	return err
}

// CleanupMailSessions is the periodic hook called by the server ticker: it
// releases expired leases, deletes expired session rows and drops sessions whose
// account no longer exists.
func (s *Store) CleanupMailSessions() error {
	if err := s.expireLeases(time.Now().UTC()); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM mail_sessions WHERE account_id NOT IN (SELECT id FROM accounts)`)
	return err
}

// ClaimAccount leases one random public mailbox that is not currently in use.
// Returns (nil, nil, nil) when the pool is empty.
func (s *Store) ClaimAccount(ttl time.Duration, client string) (*Account, *MailSession, error) {
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, nil, err
	}
	nowS := nowT.Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var accID int64
	err = tx.QueryRow(`SELECT id FROM accounts
		WHERE is_public=1 AND status='valid' AND retired=0 AND (in_use=0 OR lease_expires_at < ?)
		ORDER BY in_use ASC, use_count ASC, RANDOM() LIMIT 1`, nowS).Scan(&accID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	expires := nowT.Add(ttl)
	expS := expires.Format(time.RFC3339)
	if _, err := tx.Exec(`UPDATE accounts SET in_use=1, leased_at=?, lease_expires_at=?,
		use_count=use_count+1 WHERE id=?`, nowS, expS, accID); err != nil {
		return nil, nil, err
	}
	token := randomSlug() + randomSlug()
	if _, err := tx.Exec(`INSERT INTO mail_sessions (token, account_id, created_at, last_used_at, expires_at, client)
		VALUES (?,?,?,?,?,?)`, token, accID, nowS, nowS, expS, client); err != nil {
		return nil, nil, err
	}
	acc, err := scanAccount(tx.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE id=?`, accID))
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	acc.InUse = true
	acc.LeaseExpiresAt = expS
	acc.LeasedAt = nowS
	sess := &MailSession{Token: token, AccountID: accID, CreatedAt: nowS, LastUsedAt: nowS,
		ExpiresAt: expS, Client: client, Account: acc}
	return acc, sess, nil
}

// GetMailSession loads a session and its account. With renew=true the lease
// slides forward by ttl (used on every read so active clients keep the mailbox).
func (s *Store) GetMailSession(token string, ttl time.Duration, renew bool) (*MailSession, error) {
	if token == "" {
		return nil, nil
	}
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, err
	}
	sess := &MailSession{}
	var expires string
	err := s.db.QueryRow(`SELECT token, account_id, created_at, last_used_at, expires_at, client
		FROM mail_sessions WHERE token=?`, token).
		Scan(&sess.Token, &sess.AccountID, &sess.CreatedAt, &sess.LastUsedAt, &expires, &sess.Client)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse(time.RFC3339, expires); perr == nil && nowT.After(t) {
		return nil, nil
	}
	acc, err := s.GetAccountByID(sess.AccountID)
	if err != nil || acc == nil {
		return nil, err
	}
	// Mailbox unpublished, re-checked invalid, or retired → session is dead.
	if !acc.IsPublic || acc.Status != "valid" || acc.Retired {
		return nil, nil
	}
	if renew {
		newExp := nowT.Add(ttl).Format(time.RFC3339)
		if _, err := s.db.Exec(`UPDATE mail_sessions SET last_used_at=?, expires_at=? WHERE token=?`,
			nowT.Format(time.RFC3339), newExp, token); err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(`UPDATE accounts SET lease_expires_at=? WHERE id=?`, newExp, sess.AccountID); err != nil {
			return nil, err
		}
		sess.LastUsedAt = nowT.Format(time.RFC3339)
		sess.ExpiresAt = newExp
		acc.LeaseExpiresAt = newExp
	} else {
		sess.ExpiresAt = expires
	}
	sess.Account = acc
	return sess, nil
}

// ReleaseMailSession ends a lease immediately. permanent=true also retires the
// mailbox so it never returns to the pool.
func (s *Store) ReleaseMailSession(token string, permanent bool) error {
	if token == "" {
		return nil
	}
	var accountID int64
	err := s.db.QueryRow(`SELECT account_id FROM mail_sessions WHERE token=?`, token).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM mail_sessions WHERE token=?`, token); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE accounts SET in_use=0, leased_at='', lease_expires_at='' WHERE id=?`, accountID); err != nil {
		return err
	}
	if permanent {
		_, err = s.db.Exec(`UPDATE accounts SET retired=1 WHERE id=?`, accountID)
		return err
	}
	return nil
}

// PublicPoolStats returns aggregate pool numbers without exposing addresses.
func (s *Store) PublicPoolStats() (total, available, inUse int, err error) {
	nowS := time.Now().UTC().Format(time.RFC3339)
	err = s.db.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN in_use=0 OR lease_expires_at < ? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN in_use=1 AND lease_expires_at >= ? THEN 1 ELSE 0 END),0)
		FROM accounts WHERE is_public=1 AND status='valid' AND retired=0`, nowS, nowS).
		Scan(&total, &available, &inUse)
	return
}

// CountAvailableAccounts returns how many public mailboxes are free to claim now.
func (s *Store) CountAvailableAccounts() (int, error) {
	nowS := time.Now().UTC().Format(time.RFC3339)
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE is_public=1 AND status='valid' AND retired=0
		AND (in_use=0 OR lease_expires_at < ?)`, nowS).Scan(&n)
	return n, err
}

// PublicClaimCount is the lifetime number of claims served from the public pool
// (sum of use_count over currently public mailboxes).
func (s *Store) PublicClaimCount() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(use_count),0) FROM accounts
		WHERE is_public=1 AND status='valid' AND retired=0`).Scan(&n)
	return n, err
}
