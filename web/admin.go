package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mapriv/internal/store"
)

type settingMeta struct {
	Type string
	Min  int
	Max  int
}

var settingRegistry = map[string]settingMeta{
	"default_daily_quota":     {Type: "int", Min: 0, Max: 1000000},
	"max_threads":             {Type: "int", Min: 1, Max: 100},
	"mailbox_session_minutes": {Type: "int", Min: 5, Max: 1440},
	"allow_self_register":     {Type: "bool"},
	"auto_publish":            {Type: "bool"},
	"public_session_minutes":  {Type: "int", Min: 1, Max: 43200},
	"public_only_meta":        {Type: "bool"},
	"public_require_key":      {Type: "bool"},
	"public_claim_per_minute": {Type: "int", Min: 0, Max: 10000},
}

func (s *Server) handleAdminStats(w http.ResponseWriter, r *http.Request) {
	total, active, admins, unlimited, err := s.st.CountUsers()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	jobs24h, jobs7d, jobsTotal, validTotal, invalidTotal, err := s.st.JobStats()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"stats": map[string]any{
		"users": map[string]any{"total": total, "active": active, "admins": admins, "unlimited": unlimited},
		"jobs":  map[string]any{"last_24h": jobs24h, "last_7d": jobs7d, "total": jobsTotal},
		"checks": map[string]any{
			"valid_total": validTotal, "invalid_total": invalidTotal,
			"checked_total": validTotal + invalidTotal,
		},
		"env": map[string]any{"default_daily_quota_env": s.Env.DefaultDailyQuota},
	}})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	perPage := queryInt(r, "per_page", 25)
	if perPage < 1 {
		perPage = 25
	}
	if perPage > 100 {
		perPage = 100
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	users, total, err := s.st.ListUsers(q, role, page, perPage)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		u.RefreshQuota()
		out = append(out, u.JSON(true, true))
	}
	ok(w, map[string]any{"total": total, "page": page, "per_page": perPage, "users": out})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Role     string `json:"role"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	username, errMsg := validateUsername(req.Username)
	if errMsg != "" {
		fail(w, 400, errMsg)
		return
	}
	password, errMsg := validatePassword(req.Password)
	if errMsg != "" {
		fail(w, 400, errMsg)
		return
	}
	if existing, _ := s.st.GetUserByUsername(username); existing != nil {
		fail(w, 409, "Username already taken")
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = "user"
	}
	if role != "user" && role != "admin" {
		fail(w, 400, "Invalid role")
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		fail(w, 500, "Hash error")
		return
	}
	quota := s.st.GetSettingInt("default_daily_quota", s.Env.DefaultDailyQuota)
	u, err := s.st.CreateUser(username, hash, strings.TrimSpace(req.Name), strings.TrimSpace(req.Email), role, quota)
	if err != nil {
		fail(w, 500, "Could not create user: "+err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"success": true, "user": u.JSON(true, true)})
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid user id")
		return
	}
	u, err := s.st.GetUserByID(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if u == nil {
		fail(w, 404, "User not found")
		return
	}
	u.RefreshQuota()
	ok(w, map[string]any{"user": u.JSON(true, true)})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid user id")
		return
	}
	u, err := s.st.GetUserByID(id)
	if err != nil || u == nil {
		fail(w, 404, "User not found")
		return
	}
	me := currentUser(r)
	var data map[string]any
	if err := readJSON(r, &data); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	isSelf := me.ID == u.ID

	if v, has := data["role"]; has {
		newRole := strings.ToLower(strings.TrimSpace(toString(v)))
		if newRole != "user" && newRole != "admin" {
			fail(w, 400, "Invalid role")
			return
		}
		if isSelf && newRole != "admin" {
			fail(w, 400, "You cannot demote yourself")
			return
		}
		u.Role = newRole
	}
	if v, has := data["is_active"]; has {
		active := toBool(v)
		if isSelf && !active {
			fail(w, 400, "You cannot suspend yourself")
			return
		}
		u.IsActive = active
	}
	if v, has := data["unlimited"]; has {
		u.Unlimited = toBool(v)
	}
	if v, has := data["daily_quota"]; has {
		q, isInt := toInt(v)
		if !isInt {
			fail(w, 400, "daily_quota must be integer")
			return
		}
		if q < 0 {
			fail(w, 400, "daily_quota cannot be negative")
			return
		}
		u.DailyQuota = q
	}
	if v, has := data["reset_quota"]; has && toBool(v) {
		u.QuotaUsedToday = 0
	}
	if v, has := data["name"]; has {
		u.Name = strings.TrimSpace(toString(v))
	}
	if v, has := data["email"]; has {
		u.Email = strings.TrimSpace(toString(v))
	}
	if v, has := data["username"]; has {
		nu, errMsg := validateUsername(toString(v))
		if errMsg != "" {
			fail(w, 400, errMsg)
			return
		}
		if !strings.EqualFold(nu, u.Username) {
			if other, _ := s.st.GetUserByUsername(nu); other != nil && other.ID != u.ID {
				fail(w, 409, "Username already taken")
				return
			}
			u.Username = nu
		}
	}
	if v, has := data["password"]; has && toString(v) != "" {
		np, errMsg := validatePassword(toString(v))
		if errMsg != "" {
			fail(w, 400, errMsg)
			return
		}
		hash, err := hashPassword(np)
		if err != nil {
			fail(w, 500, "Hash error")
			return
		}
		u.PasswordHash = hash
	}
	if err := s.st.SaveUser(u); err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"user": u.JSON(true, true)})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid user id")
		return
	}
	u, err := s.st.GetUserByID(id)
	if err != nil || u == nil {
		fail(w, 404, "User not found")
		return
	}
	if u.ID == currentUser(r).ID {
		fail(w, 400, "You cannot delete yourself")
		return
	}
	if err := s.st.DeleteUser(id); err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, nil)
}

func (s *Server) settingItems() []map[string]any {
	order := []string{"default_daily_quota", "max_threads", "mailbox_session_minutes",
		"allow_self_register", "auto_publish", "public_session_minutes", "public_only_meta",
		"public_require_key", "public_claim_per_minute"}
	defaults := map[string]any{
		"default_daily_quota":     s.Env.DefaultDailyQuota,
		"max_threads":             10,
		"mailbox_session_minutes": 30,
		"allow_self_register":     true,
		"auto_publish":            true,
		"public_session_minutes":  10,
		"public_only_meta":        false,
		"public_require_key":      false,
		"public_claim_per_minute": 30,
	}
	items := make([]map[string]any, 0, len(order))
	for _, key := range order {
		meta := settingRegistry[key]
		item := map[string]any{"key": key, "type": meta.Type}
		raw, present, _ := s.st.GetSetting(key)
		if meta.Type == "int" {
			if meta.Min > 0 || key == "default_daily_quota" {
				item["min"] = meta.Min
				item["max"] = meta.Max
			}
			if present {
				if n, okN := toInt(raw); okN {
					item["value"] = n
				} else {
					item["value"] = nil
				}
			} else {
				item["value"] = defaults[key]
			}
		} else {
			if present {
				item["value"] = strings.ToLower(raw) == "true" || raw == "1" || strings.ToLower(raw) == "yes"
			} else {
				item["value"] = defaults[key]
			}
		}
		items = append(items, item)
	}
	return items
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	resp := s.publicAccessKeyStatus()
	resp["settings"] = s.settingItems()
	ok(w, resp)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var data map[string]any
	if err := readJSON(r, &data); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}

	// The access key is write-only: clients send a new key in public_access_key,
	// and only its SHA-256 hash is stored. An omitted/blank field keeps the
	// existing key; a non-empty field rotates it. public_access_key_ttl_minutes
	// sets the expiry (0 = never); rotating without a TTL clears the old expiry.
	newKey := ""
	if raw, exists := data["public_access_key"]; exists {
		str, isStr := raw.(string)
		if !isStr {
			fail(w, 400, "public_access_key must be string")
			return
		}
		newKey = strings.TrimSpace(str)
		if newKey != "" {
			if len(newKey) < publicAccessKeyMinLen {
				fail(w, 400, "public_access_key must be at least 8 characters")
				return
			}
			if len(newKey) > publicAccessKeyMaxLen {
				fail(w, 400, "public_access_key is too long")
				return
			}
		}
	}
	var ttlPtr *int
	if raw, exists := data["public_access_key_ttl_minutes"]; exists {
		n, isInt := toInt(raw)
		if !isInt {
			fail(w, 400, "public_access_key_ttl_minutes must be integer")
			return
		}
		if n < 0 || n > publicAccessKeyMaxTTLMinutes {
			fail(w, 400, "public_access_key_ttl_minutes is out of range")
			return
		}
		ttlPtr = &n
	}
	if ttlPtr != nil && newKey == "" && !s.publicAccessKeyConfigured() {
		fail(w, 400, "Set an access key before setting its expiry")
		return
	}
	nowT := time.Now().UTC()
	resultExpiry, hasResultExpiry := s.publicAccessKeyExpiry()
	if newKey != "" {
		// Rotation drops the previous key's expiry unless a TTL is provided.
		resultExpiry, hasResultExpiry = time.Time{}, false
		if ttlPtr != nil && *ttlPtr > 0 {
			resultExpiry = nowT.Add(time.Duration(*ttlPtr) * time.Minute)
			hasResultExpiry = true
		}
	} else if ttlPtr != nil {
		resultExpiry, hasResultExpiry = time.Time{}, false
		if *ttlPtr > 0 {
			resultExpiry = nowT.Add(time.Duration(*ttlPtr) * time.Minute)
			hasResultExpiry = true
		}
	}
	wasRequire := s.st.GetSettingBool("public_require_key", false)
	requireKey := wasRequire
	if raw, exists := data["public_require_key"]; exists {
		requireKey = toBool(raw)
	}
	if requireKey && newKey == "" && !s.publicAccessKeyConfigured() {
		fail(w, 400, "Set an access key before requiring it")
		return
	}
	if !wasRequire && requireKey && hasResultExpiry && !nowT.Before(resultExpiry) {
		fail(w, 400, "Access key is expired; generate a new key before requiring it")
		return
	}

	type settingUpdate struct{ key, value string }
	updates := make([]settingUpdate, 0, len(data)+1)
	updated := []string{}
	for key, raw := range data {
		if key == "public_access_key" || key == "public_access_key_ttl_minutes" {
			continue
		}
		meta, exists := settingRegistry[key]
		if !exists {
			continue
		}
		if meta.Type == "int" {
			n, isInt := toInt(raw)
			if !isInt {
				fail(w, 400, key+" must be integer")
				return
			}
			if n < meta.Min {
				fail(w, 400, key+" must be >= min")
				return
			}
			if n > meta.Max {
				fail(w, 400, key+" must be <= max")
				return
			}
			updates = append(updates, settingUpdate{key, strconv.Itoa(n)})
			updated = append(updated, key)
		} else {
			v := toBool(raw)
			val := "false"
			if v {
				val = "true"
			}
			updates = append(updates, settingUpdate{key, val})
			updated = append(updated, key)
		}
	}
	if newKey != "" {
		updates = append(updates, settingUpdate{publicAccessKeyHashSetting, hashPublicAccessKey(newKey)})
		updated = append(updated, "public_access_key")
	}
	if newKey != "" || ttlPtr != nil {
		expires := ""
		if hasResultExpiry {
			expires = resultExpiry.Format(time.RFC3339)
		}
		updates = append(updates, settingUpdate{publicAccessKeyExpiresSetting, expires})
		updated = append(updated, "public_access_key_expires_at")
	}
	for _, u := range updates {
		if err := s.st.SetSetting(u.key, u.value); err != nil {
			fail(w, 500, err.Error())
			return
		}
	}
	resp := s.publicAccessKeyStatus()
	resp["updated"] = updated
	ok(w, resp)
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	perPage := queryInt(r, "per_page", 50)
	if perPage < 1 {
		perPage = 50
	}
	if perPage > 200 {
		perPage = 200
	}
	status := r.URL.Query().Get("status")
	public := r.URL.Query().Get("public")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	accounts, total, err := s.st.ListAccounts(status, public, q, page, perPage)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, a.JSON(true))
	}
	ok(w, map[string]any{"total": total, "page": page, "per_page": perPage, "accounts": out})
}

// GET /admin/accounts/export — semua akun (mengikuti filter yang sama dengan list)
// dalam format teks "email|password|host:port" per baris untuk copy-paste.
func (s *Server) handleExportAccounts(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	public := r.URL.Query().Get("public")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	accounts, total, err := s.st.ListAccounts(status, public, q, 1, 100000)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	lines := make([]string, 0, len(accounts))
	for _, a := range accounts {
		server := a.Server
		if server == "" && a.Host != "" {
			server = fmt.Sprintf("%s:%d", a.Host, a.Port)
		}
		lines = append(lines, a.Email+"|"+a.Password+"|"+server)
	}
	ok(w, map[string]any{"text": strings.Join(lines, "\n"), "count": len(lines), "total": total})
}

// PATCH /admin/accounts?status=&public=&q=  body {"is_public": true} — publish/unpublish massal.
func (s *Server) handleBulkPatchAccounts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IsPublic *bool `json:"is_public"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	if req.IsPublic == nil {
		fail(w, 400, "is_public is required")
		return
	}
	status := r.URL.Query().Get("status")
	public := r.URL.Query().Get("public")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	// Publishing also cleans duplicates so the public pool never lists the same
	// address twice.
	var deduped int64
	if *req.IsPublic {
		deduped, _ = s.st.DedupeAccounts()
	}
	n, skipped, err := s.st.SetAccountsPublic(status, public, q, *req.IsPublic)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{
		"updated": n, "is_public": *req.IsPublic, "deduped": deduped, "skipped": skipped,
	})
}

func normalizeLinkMinutes(mins int) int {
	if mins <= 0 {
		return 10
	}
	if mins > 43200 {
		return 43200
	}
	return mins
}

func (s *Server) createAdminLink(accountID int64, mins int, onlyMeta bool) (*store.MailSession, int, string) {
	sess, err := s.st.CreateAdminLink(accountID, time.Duration(mins)*time.Minute, onlyMeta)
	switch {
	case errors.Is(err, store.ErrAccountInUse):
		return nil, 409, "Account is currently in use"
	case errors.Is(err, store.ErrAccountNotValid):
		return nil, 400, "Only valid accounts can be shared"
	case err != nil:
		return nil, 500, err.Error()
	case sess == nil:
		return nil, 404, "Account not found"
	}
	return sess, 200, ""
}

func linkResponse(sess *store.MailSession, mins int) map[string]any {
	expiresIn := 0
	if t, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil {
		if d := time.Until(t); d > 0 {
			expiresIn = int(d.Seconds())
		}
	}
	return map[string]any{
		"url": "/m/" + sess.Token, "token": sess.Token, "email": sess.Account.Email,
		"created_at": sess.CreatedAt, "expires_at": sess.ExpiresAt, "expires_in": expiresIn,
		"minutes": mins, "only_meta": sess.OnlyMeta,
	}
}

// POST /admin/accounts/{id}/link — create a shareable access link (custom TTL).
func (s *Server) handleCreateAccountLink(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid account id")
		return
	}
	var req struct {
		Minutes  int  `json:"minutes"`
		OnlyMeta bool `json:"only_meta"`
	}
	_ = readJSON(r, &req)
	mins := normalizeLinkMinutes(req.Minutes)
	sess, status, msg := s.createAdminLink(int64(id), mins, req.OnlyMeta)
	if sess == nil {
		fail(w, status, msg)
		return
	}
	ok(w, linkResponse(sess, mins))
}

// GET /admin/links — active admin access links (URL, email, expiry, last use).
func (s *Server) handleListLinks(w http.ResponseWriter, r *http.Request) {
	links, err := s.st.ListAdminLinks()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	nowT := time.Now()
	out := make([]map[string]any, 0, len(links))
	for _, l := range links {
		expiresIn := 0
		if t, perr := time.Parse(time.RFC3339, l.ExpiresAt); perr == nil {
			if d := t.Sub(nowT); d > 0 {
				expiresIn = int(d.Seconds())
			}
		}
		out = append(out, map[string]any{
			"url": "/m/" + l.Token, "token": l.Token, "account_id": l.AccountID, "email": l.Email,
			"created_at": l.CreatedAt, "last_used_at": l.LastUsedAt, "expires_at": l.ExpiresAt,
			"expires_in": expiresIn, "only_meta": l.OnlyMeta,
		})
	}
	ok(w, map[string]any{"links": out, "total": len(out)})
}

// POST /admin/links — generate an access link by account id.
func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID int64 `json:"account_id"`
		Minutes   int   `json:"minutes"`
		OnlyMeta  bool  `json:"only_meta"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	if req.AccountID <= 0 {
		fail(w, 400, "account_id is required")
		return
	}
	mins := normalizeLinkMinutes(req.Minutes)
	sess, status, msg := s.createAdminLink(req.AccountID, mins, req.OnlyMeta)
	if sess == nil {
		fail(w, status, msg)
		return
	}
	ok(w, linkResponse(sess, mins))
}

// PATCH /admin/links/{token} — update an active admin link's expiry and/or
// Only Meta flag; the token and URL stay the same.
func (s *Server) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		fail(w, 400, "Invalid link token")
		return
	}
	var req struct {
		Minutes  *int  `json:"minutes"`
		OnlyMeta *bool `json:"only_meta"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	if req.Minutes == nil && req.OnlyMeta == nil {
		fail(w, 400, "minutes or only_meta is required")
		return
	}
	mins := 0
	var ttl time.Duration
	if req.Minutes != nil {
		mins = normalizeLinkMinutes(*req.Minutes)
		ttl = time.Duration(mins) * time.Minute
	}
	sess, err := s.st.UpdateAdminLink(token, ttl, req.OnlyMeta)
	switch {
	case errors.Is(err, store.ErrAccountNotValid):
		fail(w, 400, "Only valid accounts can be shared")
		return
	case err != nil:
		fail(w, 500, err.Error())
		return
	case sess == nil:
		fail(w, 404, "Access link not found or already expired")
		return
	}
	if mins == 0 {
		if t, perr := time.Parse(time.RFC3339, sess.ExpiresAt); perr == nil {
			mins = int(time.Until(t).Minutes())
			if mins < 0 {
				mins = 0
			}
		}
	}
	ok(w, linkResponse(sess, mins))
}

// DELETE /admin/links/{token} — revoke an access link and unlock its mailbox.
func (s *Server) handleRevokeLink(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		fail(w, 400, "Invalid link token")
		return
	}
	revoked, err := s.st.RevokeAdminLink(token)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if !revoked {
		fail(w, 404, "Access link not found or already expired")
		return
	}
	ok(w, map[string]any{"revoked": true, "token": token})
}

// POST /admin/accounts/dedupe — remove duplicate account rows (same email
// ignoring case/whitespace), keeping the best row per email.
func (s *Server) handleDedupeAccounts(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.DedupeAccounts()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"deleted": n})
}

// DELETE /admin/accounts/{id} — hapus satu akun (dan sesi publiknya).
func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid account id")
		return
	}
	acc, err := s.st.GetAccountByID(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if acc == nil {
		fail(w, 404, "Account not found")
		return
	}
	if err := s.st.DeleteAccount(id); err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"deleted": 1, "email": acc.Email})
}

// DELETE /admin/accounts?status=&public=&q= — hapus semua akun yang cocok filter
// (tanpa filter = semua akun).
func (s *Server) handleDeleteAllAccounts(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	public := r.URL.Query().Get("public")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	confirm := r.URL.Query().Get("confirm")
	unfiltered := status == "" && public == "" && q == ""
	if unfiltered && confirm != "DELETE" {
		fail(w, 400, "Deleting every account requires confirm=DELETE")
		return
	}
	if !unfiltered && confirm == "" {
		fail(w, 400, "Pass confirm=yes to delete accounts matching the filter")
		return
	}
	n, err := s.st.DeleteAccounts(status, public, q)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{"deleted": n})
}

func (s *Server) handlePatchAccount(w http.ResponseWriter, r *http.Request) {
	id, okID := pathInt(r, "id")
	if !okID {
		fail(w, 400, "Invalid account id")
		return
	}
	acc, err := s.st.GetAccountByID(id)
	if err != nil || acc == nil {
		fail(w, 404, "Account not found")
		return
	}
	var req struct {
		IsPublic *bool `json:"is_public"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	if req.IsPublic != nil {
		if err := s.st.SetAccountPublic(id, *req.IsPublic); err != nil {
			fail(w, 500, err.Error())
			return
		}
		acc.IsPublic = *req.IsPublic
	}
	ok(w, map[string]any{"account": acc.JSON(true)})
}

// ── loose JSON coercion helpers ─────────────────────────────────────────

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

func toBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes"
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return false
}

func toInt(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		n, err := t.Int64()
		return int(n), err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		return n, err == nil
	}
	return 0, false
}
