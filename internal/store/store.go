// Package store wraps SQLite persistence for Mapriv.
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'user',
  is_active INTEGER NOT NULL DEFAULT 1,
  unlimited INTEGER NOT NULL DEFAULT 0,
  daily_quota INTEGER NOT NULL DEFAULT 1000,
  quota_used_today INTEGER NOT NULL DEFAULT 0,
  quota_reset_date TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_login_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS public_access_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL DEFAULT '',
  hash TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL DEFAULT '',
  last_used_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS check_jobs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'running',
  total INTEGER NOT NULL DEFAULT 0,
  valid INTEGER NOT NULL DEFAULT 0,
  invalid INTEGER NOT NULL DEFAULT 0,
  valid_with_keyword INTEGER NOT NULL DEFAULT 0,
  valid_no_keyword INTEGER NOT NULL DEFAULT 0,
  keywords TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS accounts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  email TEXT NOT NULL UNIQUE,
  password TEXT NOT NULL,
  server TEXT NOT NULL DEFAULT '',
  host TEXT NOT NULL DEFAULT '',
  port INTEGER NOT NULL DEFAULT 993,
  status TEXT NOT NULL DEFAULT 'invalid',
  message_count INTEGER NOT NULL DEFAULT 0,
  keyword_found INTEGER NOT NULL DEFAULT 0,
  total_keyword INTEGER NOT NULL DEFAULT 0,
  match TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  job_id INTEGER NOT NULL DEFAULT 0,
  user_id INTEGER NOT NULL DEFAULT 0,
  is_public INTEGER NOT NULL DEFAULT 0,
  public_slug TEXT NOT NULL DEFAULT '',
  in_use INTEGER NOT NULL DEFAULT 0,
  retired INTEGER NOT NULL DEFAULT 0,
  use_count INTEGER NOT NULL DEFAULT 0,
  leased_at TEXT NOT NULL DEFAULT '',
  lease_expires_at TEXT NOT NULL DEFAULT '',
  first_checked_at TEXT NOT NULL,
  last_checked_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS mail_sessions (
  token TEXT PRIMARY KEY,
  account_id INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  last_used_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  client TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'public',
  only_meta INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_mail_sessions_account ON mail_sessions(account_id);
CREATE TABLE IF NOT EXISTS imap_cache (
  domain TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  port INTEGER NOT NULL,
  method TEXT NOT NULL DEFAULT '',
  detected_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_accounts_public ON accounts(is_public, status);
CREATE INDEX IF NOT EXISTS idx_jobs_user ON check_jobs(user_id);
`

// indexes are created after schema so they also apply to databases created by older builds.
const indexes = `
CREATE INDEX IF NOT EXISTS idx_accounts_status ON accounts(is_public, status, retired);
CREATE INDEX IF NOT EXISTS idx_accounts_checked ON accounts(last_checked_at);
CREATE INDEX IF NOT EXISTS idx_jobs_started ON check_jobs(started_at);
CREATE INDEX IF NOT EXISTS idx_mail_sessions_expires ON mail_sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_public_access_keys_expires ON public_access_keys(expires_at);
`

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// normalizeEmail is the canonical form used for account identity. Duplicate
// rows that differ only by case or surrounding whitespace are the same mailbox.
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(indexes); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	st := &Store{db: db}
	if err := st.ensureEmailUniqueness(); err != nil {
		db.Close()
		return nil, err
	}
	if err := st.ensureClaimCounter(); err != nil {
		db.Close()
		return nil, err
	}
	if err := st.ensureUsageMarkers(); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

// migrate adds columns introduced after the first release (SQLite has no IF NOT EXISTS for columns).
func migrate(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(accounts)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	want := []struct{ name, ddl string }{
		{"in_use", "INTEGER NOT NULL DEFAULT 0"},
		{"retired", "INTEGER NOT NULL DEFAULT 0"},
		{"use_count", "INTEGER NOT NULL DEFAULT 0"},
		{"leased_at", "TEXT NOT NULL DEFAULT ''"},
		{"lease_expires_at", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range want {
		if !have[col.name] {
			if _, err := db.Exec(`ALTER TABLE accounts ADD COLUMN ` + col.name + ` ` + col.ddl); err != nil {
				return err
			}
		}
	}
	// mail_sessions.kind separates single-use public leases from admin access links.
	rows2, err := db.Query(`PRAGMA table_info(mail_sessions)`)
	if err != nil {
		return err
	}
	haveMS := map[string]bool{}
	for rows2.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows2.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows2.Close()
			return err
		}
		haveMS[name] = true
	}
	rows2.Close()
	if !haveMS["kind"] {
		if _, err := db.Exec(`ALTER TABLE mail_sessions ADD COLUMN kind TEXT NOT NULL DEFAULT 'public'`); err != nil {
			return err
		}
	}
	if !haveMS["only_meta"] {
		if _, err := db.Exec(`ALTER TABLE mail_sessions ADD COLUMN only_meta INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	// The pre-key-management single access key lived in settings; move it into
	// public_access_keys so it shows up (and expires) like any other key.
	return migrateLegacyAccessKey(db)
}

func (s *Store) Close() error { return s.db.Close() }

// Ping verifies the database connection (used by /healthz).
func (s *Store) Ping() error { return s.db.Ping() }

// ── Users ───────────────────────────────────────────────────────────────

type User struct {
	ID             int64
	Username       string
	PasswordHash   string
	Name           string
	Email          string
	Role           string
	IsActive       bool
	Unlimited      bool
	DailyQuota     int
	QuotaUsedToday int
	QuotaResetDate string
	CreatedAt      string
	LastLoginAt    string
}

func (u *User) HasUnlimited() bool { return u.Role == "admin" || u.Unlimited }

// RefreshQuota resets the daily counter when the UTC date rolled over.
// Returns true when the struct was modified.
func (u *User) RefreshQuota() bool {
	today := time.Now().UTC().Format("2006-01-02")
	if u.QuotaResetDate != today {
		u.QuotaUsedToday = 0
		u.QuotaResetDate = today
		return true
	}
	return false
}

func (u *User) JSON(includeQuota, full bool) map[string]any {
	m := map[string]any{
		"id":        u.ID,
		"username":  u.Username,
		"name":      u.Name,
		"email":     u.Email,
		"role":      u.Role,
		"is_admin":  u.Role == "admin",
		"is_active": u.IsActive,
		"unlimited": u.HasUnlimited(),
	}
	if includeQuota {
		remaining := any(nil)
		if !u.HasUnlimited() {
			r := u.DailyQuota - u.QuotaUsedToday
			if r < 0 {
				r = 0
			}
			remaining = r
		}
		m["daily_quota"] = u.DailyQuota
		m["quota_used_today"] = u.QuotaUsedToday
		m["quota_remaining"] = remaining
	}
	if full {
		m["created_at"] = u.CreatedAt
		m["last_login_at"] = u.LastLoginAt
		m["quota_reset_date"] = u.QuotaResetDate
	}
	return m
}

func (s *Store) scanUser(row *sql.Row) (*User, error) {
	u := &User{}
	var active, unl int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Name, &u.Email, &u.Role,
		&active, &unl, &u.DailyQuota, &u.QuotaUsedToday, &u.QuotaResetDate, &u.CreatedAt, &u.LastLoginAt)
	if err != nil {
		return nil, err
	}
	u.IsActive = active != 0
	u.Unlimited = unl != 0
	return u, nil
}

const userCols = `id, username, password_hash, name, email, role, is_active, unlimited,
	daily_quota, quota_used_today, quota_reset_date, created_at, last_login_at`

func (s *Store) GetUserByID(id int64) (*User, error) {
	u, err := s.scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	u, err := s.scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE lower(username)=lower(?)`, strings.TrimSpace(username)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Store) CreateUser(username, hash, name, email, role string, quota int) (*User, error) {
	nowS := now()
	res, err := s.db.Exec(`INSERT INTO users (username, password_hash, name, email, role, daily_quota, quota_reset_date, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, username, hash, name, email, role, quota, time.Now().UTC().Format("2006-01-02"), nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetUserByID(id)
}

func (s *Store) SaveUser(u *User) error {
	active, unl := 0, 0
	if u.IsActive {
		active = 1
	}
	if u.Unlimited {
		unl = 1
	}
	_, err := s.db.Exec(`UPDATE users SET username=?, password_hash=?, name=?, email=?, role=?,
		is_active=?, unlimited=?, daily_quota=?, quota_used_today=?, quota_reset_date=?, last_login_at=? WHERE id=?`,
		u.Username, u.PasswordHash, u.Name, u.Email, u.Role, active, unl, u.DailyQuota,
		u.QuotaUsedToday, u.QuotaResetDate, u.LastLoginAt, u.ID)
	return err
}

func (s *Store) DeleteUser(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM users WHERE id=?`, id)
	return err
}

func (s *Store) ListUsers(q, role string, page, perPage int) ([]*User, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if q != "" {
		where = append(where, "(username LIKE ? OR name LIKE ? OR email LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	if role == "user" || role == "admin" {
		where = append(where, "role=?")
		args = append(args, role)
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+userCols+` FROM users WHERE `+cond+` ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u := &User{}
		var active, unl int
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Name, &u.Email, &u.Role,
			&active, &unl, &u.DailyQuota, &u.QuotaUsedToday, &u.QuotaResetDate, &u.CreatedAt, &u.LastLoginAt); err != nil {
			return nil, 0, err
		}
		u.IsActive = active != 0
		u.Unlimited = unl != 0
		out = append(out, u)
	}
	return out, total, rows.Err()
}

func (s *Store) CountUsers() (total, active, admins, unlimited int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(is_active),0),
		COALESCE(SUM(CASE WHEN role='admin' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN role='admin' OR unlimited=1 THEN 1 ELSE 0 END),0) FROM users`).
		Scan(&total, &active, &admins, &unlimited)
	return
}

// ── Settings ────────────────────────────────────────────────────────────

func (s *Store) GetSetting(key string) (string, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, now())
	return err
}

func (s *Store) GetSettingInt(key string, def int) int {
	v, ok, err := s.GetSetting(key)
	if err != nil || !ok {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
		return def
	}
	return n
}

func (s *Store) GetSettingBool(key string, def bool) bool {
	v, ok, err := s.GetSetting(key)
	if err != nil || !ok {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	return def
}

// ── Sessions ────────────────────────────────────────────────────────────

func (s *Store) CreateSession(token string, userID int64, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token, user_id, expires_at, created_at) VALUES (?,?,?,?)`,
		token, userID, expires.UTC().Format(time.RFC3339), now())
	return err
}

func (s *Store) UserBySession(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	var uid int64
	var exp string
	err := s.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token=?`, token).Scan(&uid, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse(time.RFC3339, exp); perr == nil && time.Now().After(t) {
		_ = s.DeleteSession(token)
		return nil, nil
	}
	u, err := s.GetUserByID(uid)
	if err != nil || u == nil || !u.IsActive {
		return nil, err
	}
	return u, nil
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=?`, token)
	return err
}

func (s *Store) CleanupSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now())
	return err
}

// ── Check jobs ──────────────────────────────────────────────────────────

type Job struct {
	ID               int64
	UserID           int64
	Status           string
	Total            int
	Valid            int
	Invalid          int
	ValidWithKeyword int
	ValidNoKeyword   int
	Keywords         string
	StartedAt        string
	FinishedAt       string
}

func (j Job) JSON() map[string]any {
	m := map[string]any{
		"id": j.ID, "status": j.Status, "total": j.Total, "valid": j.Valid,
		"invalid": j.Invalid, "valid_with_keyword": j.ValidWithKeyword,
		"valid_no_keyword": j.ValidNoKeyword, "keywords": j.Keywords,
		"started_at": j.StartedAt,
	}
	if j.FinishedAt != "" {
		m["finished_at"] = j.FinishedAt
	} else {
		m["finished_at"] = nil
	}
	return m
}

func (s *Store) CreateJob(userID int64, total int, keywords string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO check_jobs (user_id, status, total, keywords, started_at) VALUES (?,?,?,?,?)`,
		userID, "running", total, keywords, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) FinishJob(id int64, status string, valid, invalid, vkw, vnkw int) error {
	_, err := s.db.Exec(`UPDATE check_jobs SET status=?, valid=?, invalid=?, valid_with_keyword=?,
		valid_no_keyword=?, finished_at=? WHERE id=? AND status='running'`,
		status, valid, invalid, vkw, vnkw, now(), id)
	return err
}

func (s *Store) ListJobs(userID int64, limit int) ([]Job, error) {
	rows, err := s.db.Query(`SELECT id, user_id, status, total, valid, invalid, valid_with_keyword,
		valid_no_keyword, keywords, started_at, finished_at FROM check_jobs
		WHERE user_id=? ORDER BY started_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.UserID, &j.Status, &j.Total, &j.Valid, &j.Invalid,
			&j.ValidWithKeyword, &j.ValidNoKeyword, &j.Keywords, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// MarkInterruptedJobs closes jobs left in 'running' state by a previous process.
func (s *Store) MarkInterruptedJobs() error {
	_, err := s.db.Exec(`UPDATE check_jobs SET status='interrupted', finished_at=? WHERE status='running'`, now())
	return err
}

// LastJob returns the most recent check job (nil when there is none).
func (s *Store) LastJob() (*Job, error) {
	j := &Job{}
	err := s.db.QueryRow(`SELECT id, user_id, status, total, valid, invalid, valid_with_keyword,
		valid_no_keyword, keywords, started_at, finished_at FROM check_jobs ORDER BY id DESC LIMIT 1`).
		Scan(&j.ID, &j.UserID, &j.Status, &j.Total, &j.Valid, &j.Invalid, &j.ValidWithKeyword,
			&j.ValidNoKeyword, &j.Keywords, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return j, nil
}

// AccountsByJob lists the valid accounts produced by one job (newest check first).
func (s *Store) AccountsByJob(jobID int64) ([]Account, error) {
	rows, err := s.db.Query(`SELECT `+accountCols+` FROM accounts
		WHERE job_id=? AND status='valid' ORDER BY id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) JobStats() (jobs24h, jobs7d, jobsTotal, validTotal, invalidTotal int64, err error) {
	// started_at is RFC3339 UTC so lexical comparison works with RFC3339 cutoffs.
	t24 := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	t7 := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN started_at>=? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN started_at>=? THEN 1 ELSE 0 END),0),
		COUNT(*), COALESCE(SUM(valid),0), COALESCE(SUM(invalid),0) FROM check_jobs`, t24, t7).
		Scan(&jobs24h, &jobs7d, &jobsTotal, &validTotal, &invalidTotal)
	return
}

// ── Accounts (checker results) ──────────────────────────────────────────

type Account struct {
	ID             int64
	Email          string
	Password       string
	Server         string
	Host           string
	Port           int
	Status         string
	MessageCount   int
	KeywordFound   bool
	TotalKeyword   int
	Match          string
	Error          string
	JobID          int64
	UserID         int64
	IsPublic       bool
	PublicSlug     string
	InUse          bool
	Retired        bool
	UseCount       int
	LeasedAt       string
	LeaseExpiresAt string
	FirstCheckedAt string
	LastCheckedAt  string
}

func (a Account) JSON(includeSecret bool) map[string]any {
	m := map[string]any{
		"id": a.ID, "email": a.Email, "server": a.Server, "host": a.Host, "port": a.Port,
		"status": a.Status, "message_count": a.MessageCount, "keyword_found": a.KeywordFound,
		"total_keyword": a.TotalKeyword, "match": a.Match, "error": a.Error,
		"is_public": a.IsPublic, "slug": a.PublicSlug, "job_id": a.JobID,
		"in_use": a.InUse, "retired": a.Retired, "use_count": a.UseCount,
		"leased_at": a.LeasedAt, "lease_expires_at": a.LeaseExpiresAt,
		"first_checked_at": a.FirstCheckedAt, "last_checked_at": a.LastCheckedAt,
	}
	if includeSecret {
		m["password"] = a.Password
	} else {
		m["email"] = a.Email
	}
	return m
}

const accountCols = `id, email, password, server, host, port, status, message_count, keyword_found,
	total_keyword, match, error, job_id, user_id, is_public, public_slug, in_use, retired, use_count,
	leased_at, lease_expires_at, first_checked_at, last_checked_at`

func scanAccount(sc interface{ Scan(...any) error }) (*Account, error) {
	a := &Account{}
	var pub, kw, inUse, retired int
	if err := sc.Scan(&a.ID, &a.Email, &a.Password, &a.Server, &a.Host, &a.Port, &a.Status,
		&a.MessageCount, &kw, &a.TotalKeyword, &a.Match, &a.Error, &a.JobID, &a.UserID,
		&pub, &a.PublicSlug, &inUse, &retired, &a.UseCount,
		&a.LeasedAt, &a.LeaseExpiresAt, &a.FirstCheckedAt, &a.LastCheckedAt); err != nil {
		return nil, err
	}
	a.KeywordFound = kw != 0
	a.IsPublic = pub != 0
	a.InUse = inUse != 0
	a.Retired = retired != 0
	return a, nil
}

func randomSlug() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// UpsertAccount records a checker result. Publication state is preserved across re-checks.
// The email is normalized first, so the same mailbox can never be stored twice.
func (s *Store) UpsertAccount(a *Account) (int64, error) {
	a.Email = normalizeEmail(a.Email)
	if a.Email == "" {
		return 0, errors.New("email is required")
	}
	ts := now()
	kw := 0
	if a.KeywordFound {
		kw = 1
	}
	if a.Port == 0 {
		a.Port = 993
	}
	pub := 0
	if a.IsPublic {
		pub = 1
	}
	_, err := s.db.Exec(`INSERT INTO accounts (email, password, server, host, port, status, message_count,
		keyword_found, total_keyword, match, error, job_id, user_id, is_public, public_slug, first_checked_at, last_checked_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(email) DO UPDATE SET
			password=excluded.password, server=excluded.server, host=excluded.host, port=excluded.port,
			status=excluded.status, message_count=excluded.message_count, keyword_found=excluded.keyword_found,
			total_keyword=excluded.total_keyword, match=excluded.match, error=excluded.error,
			job_id=excluded.job_id, user_id=excluded.user_id, last_checked_at=excluded.last_checked_at,
			in_use=CASE WHEN excluded.status='valid' THEN in_use ELSE 0 END,
			leased_at=CASE WHEN excluded.status='valid' THEN leased_at ELSE '' END,
			lease_expires_at=CASE WHEN excluded.status='valid' THEN lease_expires_at ELSE '' END,
			use_count=CASE WHEN excluded.status='valid' THEN use_count ELSE 0 END,
			retired=CASE WHEN excluded.status='valid' THEN retired ELSE 0 END`,
		a.Email, a.Password, a.Server, a.Host, a.Port, a.Status, a.MessageCount, kw, a.TotalKeyword,
		a.Match, a.Error, a.JobID, a.UserID, pub, randomSlug(), ts, ts)
	if err != nil {
		return 0, err
	}
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM accounts WHERE email=?`, a.Email).Scan(&id); err != nil {
		return 0, err
	}
	// Refresh fields from the stored row (is_public/slug/first_checked are server-owned).
	if stored, err := s.GetAccountByID(id); err == nil && stored != nil {
		a.ID, a.IsPublic, a.PublicSlug = stored.ID, stored.IsPublic, stored.PublicSlug
		a.InUse, a.Retired, a.UseCount = stored.InUse, stored.Retired, stored.UseCount
		a.LeasedAt, a.LeaseExpiresAt = stored.LeasedAt, stored.LeaseExpiresAt
		a.FirstCheckedAt, a.LastCheckedAt = stored.FirstCheckedAt, stored.LastCheckedAt
	}
	return id, nil
}

func (s *Store) GetAccountByID(id int64) (*Account, error) {
	a, err := scanAccount(s.db.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) GetAccountByEmail(email string) (*Account, error) {
	a, err := scanAccount(s.db.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE lower(trim(email))=?`, normalizeEmail(email)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) SetAccountPublic(id int64, public bool) error {
	p := 0
	if public {
		p = 1
	}
	_, err := s.db.Exec(`UPDATE accounts SET is_public=? WHERE id=?`, p, id)
	return err
}

func (s *Store) GetPublicBySlug(slug string) (*Account, error) {
	if slug == "" {
		return nil, nil
	}
	a, err := scanAccount(s.db.QueryRow(`SELECT `+accountCols+` FROM accounts
		WHERE public_slug=? AND is_public=1 AND status='valid' AND retired=0`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) ListPublicAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT ` + accountCols + ` FROM accounts
		WHERE is_public=1 AND status='valid' AND retired=0 ORDER BY last_checked_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// accountFilter builds the shared WHERE clause for account list/export/delete.
func accountFilter(status, public, q string) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	switch status {
	case "valid", "invalid", "error":
		where = append(where, "status=?")
		args = append(args, status)
	}
	if public == "1" {
		where = append(where, "is_public=1")
	} else if public == "0" {
		where = append(where, "is_public=0")
	}
	if q != "" {
		where = append(where, "(email LIKE ? OR server LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	return strings.Join(where, " AND "), args
}

// DeleteAccount removes one stored account and any session pointing at it.
func (s *Store) DeleteAccount(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM mail_sessions WHERE account_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM accounts WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteAccounts removes every account matching the list filters (empty = all)
// together with their sessions; returns the number of accounts deleted.
func (s *Store) DeleteAccounts(status, public, q string) (int64, error) {
	cond, args := accountFilter(status, public, q)
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM mail_sessions WHERE account_id IN
		(SELECT id FROM accounts WHERE `+cond+`)`, args...); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM accounts WHERE `+cond, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// SetAccountsPublic updates is_public on accounts matching the list filters.
// Publishing (value=true) only touches valid, never-used, idle accounts:
// accounts already used (use_count>0), currently leased/in use, retired or
// non-valid are skipped so used mailboxes can never leak into the free pool.
// Unpublishing (value=false) applies to every matching row. skipped is the
// number of matching unpublished rows left untouched because they are not
// eligible to publish.
func (s *Store) SetAccountsPublic(status, public, q string, value bool) (updated, skipped int64, err error) {
	cond, args := accountFilter(status, public, q)
	if !value {
		res, err := s.db.Exec(`UPDATE accounts SET is_public=0 WHERE `+cond, args...)
		if err != nil {
			return 0, 0, err
		}
		n, _ := res.RowsAffected()
		return n, 0, nil
	}
	const eligible = `status='valid' AND retired=0 AND use_count=0 AND in_use=0`
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT COUNT(*) FROM accounts WHERE `+cond+` AND is_public=0 AND NOT (`+eligible+`)`,
		args...).Scan(&skipped); err != nil {
		return 0, 0, err
	}
	res, err := tx.Exec(`UPDATE accounts SET is_public=1 WHERE `+cond+` AND `+eligible, args...)
	if err != nil {
		return 0, 0, err
	}
	updated, _ = res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return updated, skipped, nil
}

func (s *Store) ListAccounts(status, public, q string, page, perPage int) ([]Account, int, error) {
	cond, args := accountFilter(status, public, q)
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+accountCols+` FROM accounts WHERE `+cond+`
		ORDER BY last_checked_at DESC LIMIT ? OFFSET ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *a)
	}
	return out, total, rows.Err()
}

// ── IMAP detection cache ────────────────────────────────────────────────

func (s *Store) GetIMAPCache(domain string) (host string, port int, method string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT host, port, method FROM imap_cache WHERE domain=?`, domain).Scan(&host, &port, &method)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, "", false, nil
	}
	if err != nil {
		return "", 0, "", false, err
	}
	return host, port, method, true, nil
}

func (s *Store) PutIMAPCache(domain, host string, port int, method string) error {
	_, err := s.db.Exec(`INSERT INTO imap_cache (domain, host, port, method, detected_at) VALUES (?,?,?,?,?)
		ON CONFLICT(domain) DO UPDATE SET host=excluded.host, port=excluded.port,
		method=excluded.method, detected_at=excluded.detected_at`, domain, host, port, method, now())
	return err
}

func (s *Store) ListIMAPCache() (map[string]map[string]any, error) {
	rows, err := s.db.Query(`SELECT domain, host, port, method, detected_at FROM imap_cache ORDER BY detected_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var d, h, m, t string
		var p int
		if err := rows.Scan(&d, &h, &p, &m, &t); err != nil {
			return nil, err
		}
		out[d] = map[string]any{"detected_server": h, "port": p, "detection_method": m, "detection_time": t}
	}
	return out, rows.Err()
}

func (s *Store) ClearIMAPCache() error {
	_, err := s.db.Exec(`DELETE FROM imap_cache`)
	return err
}

// DedupeAccounts removes duplicate account rows that only differ by email case
// or surrounding whitespace. For each normalized email the best row is kept
// (valid first, then published, then most messages, then newest) and any lease
// pointing at a removed duplicate is dropped.
func (s *Store) DedupeAccounts() (int64, error) {
	res, err := s.db.Exec(`
		DELETE FROM accounts WHERE id NOT IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (
					PARTITION BY lower(trim(email))
					ORDER BY (status='valid') DESC, is_public DESC, message_count DESC, id DESC
				) AS rn
				FROM accounts
			) WHERE rn = 1
		)`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		_, _ = s.db.Exec(`DELETE FROM mail_sessions WHERE account_id NOT IN (SELECT id FROM accounts)`)
	}
	return n, nil
}

// ensureEmailUniqueness upgrades an existing database in place: duplicate rows
// (case/whitespace variants) are collapsed, stored emails are canonicalized to
// lowercase/trimmed, and a unique expression index blocks new duplicates even
// if a caller bypasses UpsertAccount.
func (s *Store) ensureEmailUniqueness() error {
	if _, err := s.DedupeAccounts(); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE accounts SET email = lower(trim(email)) WHERE email <> lower(trim(email))`); err != nil {
		return err
	}
	_, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_email_norm ON accounts(lower(trim(email)))`)
	return err
}

// ensureUsageMarkers marks existing leased/session-bound accounts (including
// admin-linked mailboxes from older builds) as used. Once marked, they cannot
// be bulk-published or claimed by the public single-use pool even after their
// lease ends.
func (s *Store) ensureUsageMarkers() error {
	_, err := s.db.Exec(`UPDATE accounts SET use_count = 1
		WHERE use_count = 0 AND (in_use = 1 OR id IN (SELECT account_id FROM mail_sessions))`)
	return err
}

// PruneOldJobs keeps only the newest `keep` check jobs (0 = 200) so the job
// history does not grow without bound.
func (s *Store) PruneOldJobs(keep int) (int64, error) {
	if keep <= 0 {
		keep = 200
	}
	res, err := s.db.Exec(`DELETE FROM check_jobs WHERE id NOT IN (
		SELECT id FROM check_jobs ORDER BY id DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// BackupTo writes a consistent snapshot of the whole database to path using
// VACUUM INTO. Existing files are left alone.
func (s *Store) BackupTo(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	_, err := s.db.Exec(`VACUUM INTO ?`, path)
	return err
}
