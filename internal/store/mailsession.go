package store

import (
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// Session kinds:
//   - SessionPublic: claimed from the free mail pool. Mailboxes are single-use:
//     when the lease ends (expiry, release or delete) the account row is
//     deleted from the database for good.
//   - SessionAdmin: access link generated in the admin panel with a custom TTL.
//     When it expires the link dies and the mailbox is unlocked, not deleted.
const (
	SessionPublic = "public"
	SessionAdmin  = "admin"
)

var (
	// ErrAccountInUse is returned when a link is requested for a leased mailbox.
	ErrAccountInUse = errors.New("account is currently in use")
	// ErrAccountNotValid is returned when a link is requested for a non-valid mailbox.
	ErrAccountNotValid = errors.New("only valid accounts can be shared")
)

// MailSession is a lease on one mailbox: claimed from the public pool or shared
// as an admin access link. The token is the capability used in access URLs.
type MailSession struct {
	Token      string
	AccountID  int64
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
	Client     string
	Kind       string
	OnlyMeta   bool
	Account    *Account
}

// expireLeases handles everything whose time ran out:
//   - public leases: the mailbox row is deleted (single-use pool)
//   - admin links: the session is dropped and the mailbox unlocked
//   - legacy leases without a session row: treated like public ones
func (s *Store) expireLeases(nowT time.Time) error {
	nowS := nowT.Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM accounts WHERE id IN (
		SELECT account_id FROM mail_sessions WHERE expires_at < ? AND kind <> ?)`, nowS, SessionAdmin); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM mail_sessions WHERE expires_at < ? AND kind <> ?`, nowS, SessionAdmin); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE accounts SET in_use=0, leased_at='', lease_expires_at=''
		WHERE id IN (SELECT account_id FROM mail_sessions WHERE expires_at < ? AND kind = ?)`, nowS, SessionAdmin); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM mail_sessions WHERE expires_at < ? AND kind = ?`, nowS, SessionAdmin); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM accounts WHERE in_use=1 AND lease_expires_at != '' AND lease_expires_at < ?
		AND id NOT IN (SELECT account_id FROM mail_sessions)`, nowS)
	return err
}

// CleanupMailSessions is the periodic hook called by the server ticker.
func (s *Store) CleanupMailSessions() error {
	if err := s.expireLeases(time.Now().UTC()); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM mail_sessions WHERE account_id NOT IN (SELECT id FROM accounts)`)
	return err
}

// claimCounterSQL bumps the lifetime public-claim counter kept in settings.
const claimCounterSQL = `INSERT INTO settings (key, value, updated_at) VALUES ('stat_claims_total','1',?)
	ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1, updated_at = excluded.updated_at`

// ClaimAccount hands out one never-used public mailbox and leases it.
// The pool is single-use: an account is handed out at most once and its row is
// deleted when the lease ends. Returns (nil, nil, nil) when the pool is empty.
func (s *Store) ClaimAccount(ttl time.Duration, client string) (*Account, *MailSession, error) {
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, nil, err
	}
	nowS := nowT.Format(time.RFC3339)
	// Read the global Meta-only mode before opening the transaction: the store
	// uses a single SQLite connection, so a nested query inside tx would block.
	onlyMeta := 0
	if s.GetSettingBool("public_only_meta", false) {
		onlyMeta = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var accID int64
	err = tx.QueryRow(`SELECT id FROM accounts
		WHERE is_public=1 AND status='valid' AND retired=0 AND use_count=0 AND in_use=0
		ORDER BY RANDOM() LIMIT 1`).Scan(&accID)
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
	if _, err := tx.Exec(`INSERT INTO mail_sessions (token, account_id, created_at, last_used_at, expires_at, client, kind, only_meta)
		VALUES (?,?,?,?,?,?,?,?)`, token, accID, nowS, nowS, expS, client, SessionPublic, onlyMeta); err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(claimCounterSQL, nowS); err != nil {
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
		ExpiresAt: expS, Client: client, Kind: SessionPublic, OnlyMeta: onlyMeta != 0, Account: acc}
	return acc, sess, nil
}

// CreateAdminLink creates an access link for an account with a custom TTL.
// When onlyMeta is true the public API only exposes messages whose sender
// domain belongs to Meta.
// Returns (nil, nil) when the account does not exist.
func (s *Store) CreateAdminLink(accountID int64, ttl time.Duration, onlyMeta bool) (*MailSession, error) {
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, err
	}
	nowS := nowT.Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	acc, err := scanAccount(tx.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE id=?`, accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if acc.Status != "valid" {
		return nil, ErrAccountNotValid
	}
	if acc.InUse {
		return nil, ErrAccountInUse
	}
	expS := nowT.Add(ttl).Format(time.RFC3339)
	if _, err := tx.Exec(`UPDATE accounts SET in_use=1, leased_at=?, lease_expires_at=?,
		use_count=use_count+1 WHERE id=?`, nowS, expS, accountID); err != nil {
		return nil, err
	}
	token := randomSlug() + randomSlug()
	om := 0
	if onlyMeta {
		om = 1
	}
	if _, err := tx.Exec(`INSERT INTO mail_sessions (token, account_id, created_at, last_used_at, expires_at, client, kind, only_meta)
		VALUES (?,?,?,?,?,?,?,?)`, token, accountID, nowS, nowS, expS, "admin", SessionAdmin, om); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	acc.InUse = true
	acc.LeasedAt = nowS
	acc.LeaseExpiresAt = expS
	return &MailSession{Token: token, AccountID: accountID, CreatedAt: nowS, LastUsedAt: nowS,
		ExpiresAt: expS, Client: "admin", Kind: SessionAdmin, OnlyMeta: onlyMeta, Account: acc}, nil
}

// UpdateAdminLink changes the expiry and/or Only Meta flag of an active admin
// access link while keeping its token (and URL) unchanged. A non-positive ttl
// leaves the current expiry untouched; a nil onlyMeta leaves the current flag
// untouched. Returns (nil, nil) when the token is unknown, expired or not an
// admin link.
func (s *Store) UpdateAdminLink(token string, ttl time.Duration, onlyMeta *bool) (*MailSession, error) {
	if token == "" {
		return nil, nil
	}
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var accountID int64
	var kind, createdAt, lastUsedAt, expS string
	var om int
	err = tx.QueryRow(`SELECT account_id, kind, created_at, last_used_at, expires_at, only_meta
		FROM mail_sessions WHERE token=?`, token).
		Scan(&accountID, &kind, &createdAt, &lastUsedAt, &expS, &om)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind != SessionAdmin {
		return nil, nil
	}
	acc, err := scanAccount(tx.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE id=?`, accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if acc.Status != "valid" {
		return nil, ErrAccountNotValid
	}
	if ttl > 0 {
		expS = nowT.Add(ttl).Format(time.RFC3339)
		if _, err := tx.Exec(`UPDATE mail_sessions SET expires_at=? WHERE token=?`, expS, token); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE accounts SET lease_expires_at=? WHERE id=?`, expS, accountID); err != nil {
			return nil, err
		}
	}
	if onlyMeta != nil {
		om = 0
		if *onlyMeta {
			om = 1
		}
		if _, err := tx.Exec(`UPDATE mail_sessions SET only_meta=? WHERE token=?`, om, token); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	acc.InUse = true
	acc.LeaseExpiresAt = expS
	return &MailSession{Token: token, AccountID: accountID, CreatedAt: createdAt, LastUsedAt: lastUsedAt,
		ExpiresAt: expS, Client: "admin", Kind: SessionAdmin, OnlyMeta: om != 0, Account: acc}, nil
}

// AdminLink is one active access link created from the admin panel. Its token
// is the capability in the /m/<token> URL.
type AdminLink struct {
	Token      string
	AccountID  int64
	Email      string
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
	OnlyMeta   bool
}

// ListAdminLinks returns active admin access links, newest first. Expired
// links are cleaned up first so they never show up in the admin list.
func (s *Store) ListAdminLinks() ([]AdminLink, error) {
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT ms.token, ms.account_id, a.email, ms.created_at, ms.last_used_at, ms.expires_at, ms.only_meta
		FROM mail_sessions ms JOIN accounts a ON a.id = ms.account_id
		WHERE ms.kind=? AND ms.expires_at >= ? AND a.status='valid' AND a.retired=0
		ORDER BY ms.created_at DESC`, SessionAdmin, nowT.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminLink{}
	for rows.Next() {
		var l AdminLink
		var onlyMeta int
		if err := rows.Scan(&l.Token, &l.AccountID, &l.Email, &l.CreatedAt, &l.LastUsedAt, &l.ExpiresAt, &onlyMeta); err != nil {
			return nil, err
		}
		l.OnlyMeta = onlyMeta != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

// RevokeAdminLink deletes an active admin access link and unlocks its mailbox.
// Returns false when the token is unknown, expired or belongs to a public session.
func (s *Store) RevokeAdminLink(token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	if err := s.expireLeases(time.Now().UTC()); err != nil {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var accountID int64
	var kind string
	err = tx.QueryRow(`SELECT account_id, kind FROM mail_sessions WHERE token=?`, token).Scan(&accountID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind != SessionAdmin {
		return false, nil
	}
	if _, err := tx.Exec(`DELETE FROM mail_sessions WHERE token=?`, token); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE accounts SET in_use=0, leased_at='', lease_expires_at='' WHERE id=?`, accountID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// GetMailSession loads a session and its account. The expiry is fixed when the
// session is created: reads, refreshes or inbox polling never extend it.
func (s *Store) GetMailSession(token string) (*MailSession, error) {
	if token == "" {
		return nil, nil
	}
	nowT := time.Now().UTC()
	if err := s.expireLeases(nowT); err != nil {
		return nil, err
	}
	sess := &MailSession{}
	var onlyMeta int
	err := s.db.QueryRow(`SELECT token, account_id, created_at, last_used_at, expires_at, client, kind, only_meta
		FROM mail_sessions WHERE token=?`, token).
		Scan(&sess.Token, &sess.AccountID, &sess.CreatedAt, &sess.LastUsedAt, &sess.ExpiresAt, &sess.Client, &sess.Kind, &onlyMeta)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse(time.RFC3339, sess.ExpiresAt); perr == nil && nowT.After(t) {
		return nil, nil
	}
	sess.OnlyMeta = onlyMeta != 0
	// The free-mail Meta-only mode is a global admin setting: it applies to
	// public sessions immediately, while admin links keep their own per-link flag.
	if sess.Kind != SessionAdmin {
		sess.OnlyMeta = s.GetSettingBool("public_only_meta", false)
	}
	acc, err := s.GetAccountByID(sess.AccountID)
	if err != nil || acc == nil {
		return nil, err
	}
	// Re-checked invalid or retired → session is dead. Public sessions also
	// require the mailbox to still be published.
	if acc.Status != "valid" || acc.Retired || (sess.Kind != SessionAdmin && !acc.IsPublic) {
		return nil, nil
	}
	// last_used_at is bookkeeping only; it never moves expires_at.
	_, _ = s.db.Exec(`UPDATE mail_sessions SET last_used_at=? WHERE token=?`, nowT.Format(time.RFC3339), token)
	sess.Account = acc
	return sess, nil
}

// ReleaseMailSession ends a session now. Public sessions delete the mailbox row
// (single-use pool) and report deleted=true. Admin links just drop the link and
// unlock the mailbox. The permanent flag is kept for API compatibility.
func (s *Store) ReleaseMailSession(token string, permanent bool) (bool, error) {
	if token == "" {
		return false, nil
	}
	var accountID int64
	var kind string
	err := s.db.QueryRow(`SELECT account_id, kind FROM mail_sessions WHERE token=?`, token).Scan(&accountID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := s.db.Exec(`DELETE FROM mail_sessions WHERE token=?`, token); err != nil {
		return false, err
	}
	if kind == SessionAdmin {
		_, err = s.db.Exec(`UPDATE accounts SET in_use=0, leased_at='', lease_expires_at='' WHERE id=?`, accountID)
		return false, err
	}
	if _, err = s.db.Exec(`DELETE FROM accounts WHERE id=?`, accountID); err != nil {
		return false, err
	}
	return true, nil
}

// PublicPoolStats returns aggregate pool numbers. The pool contains mailboxes
// that have never been handed out plus the ones currently leased (a mailbox
// leaves the pool when its lease ends).
func (s *Store) PublicPoolStats() (total, available, inUse int, err error) {
	nowS := time.Now().UTC().Format(time.RFC3339)
	err = s.db.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN in_use=0 OR lease_expires_at < ? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN in_use=1 AND lease_expires_at >= ? THEN 1 ELSE 0 END),0)
		FROM accounts WHERE is_public=1 AND status='valid' AND retired=0 AND (use_count=0 OR in_use=1)`, nowS, nowS).
		Scan(&total, &available, &inUse)
	return
}

// CountAvailableAccounts returns how many public mailboxes are free to claim now.
func (s *Store) CountAvailableAccounts() (int, error) {
	nowS := time.Now().UTC().Format(time.RFC3339)
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE is_public=1 AND status='valid' AND retired=0
		AND use_count=0 AND (in_use=0 OR lease_expires_at < ?)`, nowS).Scan(&n)
	return n, err
}

// PublicClaimCount is the lifetime number of public claims (kept as a counter in
// settings because claimed mailboxes are deleted when their lease ends).
func (s *Store) PublicClaimCount() (int64, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='stat_claims_total'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n, nil
}

// ensureClaimCounter seeds the lifetime claim counter from use_count the first
// time this version runs, so claims from older databases stay counted.
func (s *Store) ensureClaimCounter() error {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='stat_claims_total'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		var sum int64
		if e := s.db.QueryRow(`SELECT COALESCE(SUM(use_count),0) FROM accounts`).Scan(&sum); e != nil {
			return e
		}
		_, e := s.db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('stat_claims_total',?,?)`,
			strconv.FormatInt(sum, 10), now())
		return e
	}
	return err
}
