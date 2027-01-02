package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mapriv/internal/extract"
	"mapriv/internal/imapx"
	"mapriv/internal/store"
)

// publicPageLimit is the number of newest messages returned to public callers.
// Older mail stays reachable with ?offset=5 (each page is capped at this size).
const publicPageLimit = 5

// metaSenderDomains is the sender-domain allowlist for access links created
// with only_meta=true. Matching is exact or on a subdomain boundary, never by
// display name.
var metaSenderDomains = []string{
	"meta.com",
	"facebook.com",
	"facebookmail.com",
	"fb.com",
	"instagram.com",
	"whatsapp.com",
}

func senderDomain(addr string) string {
	addr = strings.TrimSpace(addr)
	at := strings.LastIndex(addr, "@")
	if at < 0 || at == len(addr)-1 {
		return ""
	}
	domain := strings.ToLower(strings.Trim(addr[at+1:], "<> ."))
	if domain == "" || strings.ContainsAny(domain, " \t\r\n") {
		return ""
	}
	return domain
}

func isMetaSender(addr string) bool {
	domain := senderDomain(addr)
	if domain == "" {
		return false
	}
	for _, allowed := range metaSenderDomains {
		if domain == allowed || strings.HasSuffix(domain, "."+allowed) {
			return true
		}
	}
	return false
}

// listSessionMessages applies the access link's sender filter (when enabled)
// before paging, so total/offset/search only ever see allowed messages.
func (s *Server) listSessionMessages(sess *store.MailSession, limit, offset int, query string) (map[string]any, error) {
	creds := s.credsForAccount(sess.Account)
	if sess.OnlyMeta {
		return imapx.ListMessagesFromDomains(creds, "INBOX", limit, offset, query, metaSenderDomains, isMetaSender)
	}
	return imapx.ListMessages(creds, "INBOX", limit, offset, query)
}

const maxPublicTTLMinutes = 43200 // 30 days, same ceiling as admin access links

// Public free-mail gate: only a hash of the shared access key is stored in
// settings, and the key is required only when the admin enables
// public_require_key. An optional expiry timestamp invalidates the key without
// waiting for a rotation.
const (
	publicAccessKeyHashSetting    = "public_access_key_hash"
	publicAccessKeyExpiresSetting = "public_access_key_expires_at"
	publicAccessKeyMinLen         = 8
	publicAccessKeyMaxLen         = 256
	publicAccessKeyMaxTTLMinutes  = 525600 // 1 year
	publicAccessKeyFailPerMin     = 10
)

func hashPublicAccessKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *Server) publicAccessKeyConfigured() bool {
	v, present, err := s.st.GetSetting(publicAccessKeyHashSetting)
	return err == nil && present && strings.TrimSpace(v) != ""
}

// publicAccessKeyExpiry returns the parsed expiry timestamp and whether one is
// configured. An empty or malformed value means the key never expires.
func (s *Server) publicAccessKeyExpiry() (time.Time, bool) {
	v, present, err := s.st.GetSetting(publicAccessKeyExpiresSetting)
	if err != nil || !present || strings.TrimSpace(v) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func (s *Server) publicAccessKeyExpired() bool {
	exp, has := s.publicAccessKeyExpiry()
	return has && !time.Now().UTC().Before(exp)
}

// publicAccessKeyStatus is the non-secret key metadata returned by the admin
// settings endpoints.
func (s *Server) publicAccessKeyStatus() map[string]any {
	exp, has := s.publicAccessKeyExpiry()
	var expiresAt any
	expired := false
	if has {
		expiresAt = exp.Format(time.RFC3339)
		expired = !time.Now().UTC().Before(exp)
	}
	return map[string]any{
		"public_access_key_set":        s.publicAccessKeyConfigured(),
		"public_access_key_expires_at": expiresAt,
		"public_access_key_expired":    expired,
	}
}

func (s *Server) publicRequireKey() bool {
	return s.st.GetSettingBool("public_require_key", false)
}

// validatePublicAccessKey returns (ok, errorMessage). When the gate is on, the
// key is accepted through the X-Access-Key header or JSON body field "key".
func (s *Server) validatePublicAccessKey(r *http.Request, bodyKey string) (bool, string) {
	if !s.publicRequireKey() {
		return true, ""
	}
	key := strings.TrimSpace(r.Header.Get("X-Access-Key"))
	if key == "" {
		key = strings.TrimSpace(bodyKey)
	}
	if key == "" {
		return false, "Access key required"
	}
	if len(key) > 256 {
		return false, "Invalid access key"
	}
	stored, present, err := s.st.GetSetting(publicAccessKeyHashSetting)
	if err != nil || !present || strings.TrimSpace(stored) == "" {
		return false, "Access key is not configured"
	}
	got := hashPublicAccessKey(key)
	if subtle.ConstantTimeCompare([]byte(got), []byte(strings.TrimSpace(stored))) != 1 {
		return false, "Invalid access key"
	}
	if s.publicAccessKeyExpired() {
		return false, "Access key expired"
	}
	return true, ""
}

func (s *Server) publicTTL() time.Duration {
	mins := s.st.GetSettingInt("public_session_minutes", 10)
	if mins < 1 {
		mins = 10
	}
	if mins > maxPublicTTLMinutes {
		mins = maxPublicTTLMinutes
	}
	return time.Duration(mins) * time.Minute
}

func (s *Server) credsForAccount(a *store.Account) imapx.Creds {
	deadline := time.Now().Add(imapx.RequestBudget)
	if a.Host != "" && a.Port > 0 {
		return imapx.Creds{Email: a.Email, Password: a.Password, Host: a.Host, Port: a.Port, Deadline: deadline}
	}
	c, err := imapx.CredsFor(s.st, a.Email, a.Password)
	if err != nil {
		return imapx.Creds{Email: a.Email, Password: a.Password, Deadline: deadline}
	}
	c.Deadline = deadline
	return c
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func publicAccountJSON(a store.Account) map[string]any {
	return map[string]any{
		"email": a.Email, "slug": a.PublicSlug, "message_count": a.MessageCount,
		"in_use": a.InUse, "lease_expires_at": a.LeaseExpiresAt,
		"last_checked_at": a.LastCheckedAt,
	}
}

// sessionPayload is what API clients (and the web page) get after claiming a mailbox.
func (s *Server) sessionPayload(sess *store.MailSession, available int) map[string]any {
	expiresIn := 0
	if t, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil {
		if d := time.Until(t); d > 0 {
			expiresIn = int(d.Seconds())
		}
	}
	base := "/api/public/session/" + sess.Token
	return map[string]any{
		"token":      sess.Token,
		"email":      sess.Account.Email,
		"expires_at": sess.ExpiresAt,
		"expires_in": expiresIn,
		"available":  available,
		"only_meta":  sess.OnlyMeta,
		"endpoints": map[string]any{
			"info":     base,
			"messages": base + "/messages",
			"message":  base + "/message/{uid}",
			"release":  base + "/release",
		},
	}
}

// enrichMessage adds otp/codes/links so callers don't have to parse bodies.
func enrichMessage(msg map[string]any) map[string]any {
	htmlBody, _ := msg["body_html"].(string)
	textBody, _ := msg["body_text"].(string)
	ex := extract.Analyze(htmlBody, textBody)
	if ex.Codes == nil {
		ex.Codes = []string{}
	}
	if ex.Links == nil {
		ex.Links = []string{}
	}
	msg["otp"] = ex.OTP
	msg["codes"] = ex.Codes
	msg["links"] = ex.Links
	return msg
}

// latestSessionHit returns the newest inbox message matching q with uid > after
// (nil when nothing matches). after=0 accepts any message.
func (s *Server) latestSessionHit(sess *store.MailSession, q string, after uint32) (map[string]any, error) {
	creds := s.credsForAccount(sess.Account)
	res, err := s.listSessionMessages(sess, publicPageLimit, 0, q)
	if err != nil {
		return nil, err
	}
	msgs, _ := res["messages"].([]map[string]any)
	for _, m := range msgs {
		uid, _ := m["uid"].(uint32)
		if after > 0 && uid <= after {
			continue
		}
		msg, err := imapx.FetchMessage(creds, "INBOX", uid, false)
		if err != nil {
			return nil, err
		}
		if sess.OnlyMeta {
			from, _ := msg["from_addr"].(string)
			if !isMetaSender(from) {
				continue
			}
		}
		msg["uid"] = uid
		return enrichMessage(msg), nil
	}
	return nil, nil
}

// GET /api/public/mailboxes — aggregate pool stats only (never the address list).
func (s *Server) handlePublicMailboxes(w http.ResponseWriter, r *http.Request) {
	total, avail, inUse, err := s.st.PublicPoolStats()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, map[string]any{
		"total": total, "available": avail, "in_use": inUse,
		"require_key": s.publicRequireKey(),
	})
}

// POST /api/public/session — claim a free mailbox (exclusive lease, no duplicates).
func (s *Server) handlePublicSessionCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	if !s.claimLimiter.allow(clientIP(r), s.claimLimitPerMinute()) {
		fail(w, 429, "Too many mailbox claims from this IP. Try again shortly.")
		return
	}
	if allowed, msg := s.validatePublicAccessKey(r, req.Key); !allowed {
		if !s.keyFailLimiter.allow(clientIP(r), publicAccessKeyFailPerMin) {
			fail(w, 429, "Too many invalid access key attempts. Try again shortly.")
			return
		}
		fail(w, 401, msg)
		return
	}
	ttl := s.publicTTL()
	acc, sess, err := s.st.ClaimAccount(ttl, truncate(r.UserAgent(), 160))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if acc == nil {
		writeJSON(w, 503, map[string]any{
			"success": false,
			"error":   "Mailbox pool is empty. Try again later or add valid accounts in the checker.",
		})
		return
	}
	avail, _ := s.st.CountAvailableAccounts()
	ok(w, s.sessionPayload(sess, avail))
}

// GET /api/public/session/{token} — session info (fixed expiry).
func (s *Server) handlePublicSessionInfo(w http.ResponseWriter, r *http.Request) {
	sess, err := s.st.GetMailSession(r.PathValue("token"))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if sess == nil {
		fail(w, 404, "Session not found or already expired")
		return
	}
	avail, _ := s.st.CountAvailableAccounts()
	ok(w, s.sessionPayload(sess, avail))
}

// GET /api/public/session/{token}/messages — inbox envelopes for this session.
func (s *Server) handlePublicSessionMessages(w http.ResponseWriter, r *http.Request) {
	sess, err := s.st.GetMailSession(r.PathValue("token"))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if sess == nil {
		fail(w, 404, "Session not found or already expired")
		return
	}
	limit := queryInt(r, "limit", publicPageLimit)
	if limit < 1 {
		limit = publicPageLimit
	}
	if limit > publicPageLimit {
		limit = publicPageLimit
	}
	offset := queryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := s.listSessionMessages(sess, limit, offset, query)
	if err != nil {
		mailboxError(w, err)
		return
	}
	ok(w, map[string]any{
		"token": sess.Token, "email": sess.Account.Email, "expires_at": sess.ExpiresAt,
		"total": res["total"], "messages": res["messages"], "folder": "INBOX",
		"limit": limit, "offset": offset,
	})
}

// GET /api/public/session/{token}/message/{uid} — full message body.
func (s *Server) handlePublicSessionMessage(w http.ResponseWriter, r *http.Request) {
	sess, err := s.st.GetMailSession(r.PathValue("token"))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if sess == nil {
		fail(w, 404, "Session not found or already expired")
		return
	}
	uid, okUID := pathInt(r, "uid")
	if !okUID {
		fail(w, 400, "Invalid UID")
		return
	}
	msg, err := imapx.FetchMessage(s.credsForAccount(sess.Account), "INBOX", uint32(uid), false)
	if err != nil {
		mailboxError(w, err)
		return
	}
	if sess.OnlyMeta {
		from, _ := msg["from_addr"].(string)
		if !isMetaSender(from) {
			fail(w, 404, "Message not found")
			return
		}
	}
	msg["uid"] = uint32(uid)
	ok(w, map[string]any{"message": enrichMessage(msg)})
}

// GET /api/public/session/{token}/otp?q=&after= — newest message + extracted OTP/links.
func (s *Server) handlePublicSessionOTP(w http.ResponseWriter, r *http.Request) {
	sess, err := s.st.GetMailSession(r.PathValue("token"))
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if sess == nil {
		fail(w, 404, "Session not found or already expired")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	after := uint32(queryInt(r, "after", 0))
	hit, err := s.latestSessionHit(sess, q, after)
	if err != nil {
		mailboxError(w, err)
		return
	}
	if hit == nil {
		ok(w, map[string]any{"found": false, "email": sess.Account.Email, "otp": "", "codes": []string{}, "links": []string{}})
		return
	}
	ok(w, map[string]any{
		"found": true, "email": sess.Account.Email,
		"otp": hit["otp"], "codes": hit["codes"], "links": hit["links"], "message": hit,
	})
}

// GET /api/public/session/{token}/wait?timeout=20&q=&after= — long-poll for the next
// matching message (polls the mailbox every 2s, max 30s per call).
func (s *Server) handlePublicSessionWait(w http.ResponseWriter, r *http.Request) {
	timeout := queryInt(r, "timeout", 20)
	if timeout < 1 {
		timeout = 1
	}
	if timeout > 30 {
		timeout = 30
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	after := uint32(queryInt(r, "after", 0))
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)

	for {
		sess, err := s.st.GetMailSession(r.PathValue("token"))
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		if sess == nil {
			fail(w, 404, "Session not found or already expired")
			return
		}
		hit, err := s.latestSessionHit(sess, q, after)
		if err != nil {
			mailboxError(w, err)
			return
		}
		if hit != nil {
			ok(w, map[string]any{
				"found": true, "email": sess.Account.Email,
				"otp": hit["otp"], "codes": hit["codes"], "links": hit["links"], "message": hit,
			})
			return
		}
		if !time.Now().Before(deadline) {
			ok(w, map[string]any{"found": false, "email": sess.Account.Email, "otp": "", "codes": []string{}, "links": []string{}, "timed_out": true})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// POST /api/public/session/{token}/release — end the lease now.
// Body {"permanent": true} also retires the address so it never returns to the pool.
func (s *Server) handlePublicSessionRelease(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	var req struct {
		Permanent bool `json:"permanent"`
	}
	_ = readJSON(r, &req)
	deleted, err := s.st.ReleaseMailSession(token, req.Permanent)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	avail, _ := s.st.CountAvailableAccounts()
	ok(w, map[string]any{"released": true, "deleted": deleted, "permanent": req.Permanent, "available": avail})
}

// publicStatsData collects the aggregate numbers used by /api/public/stats,
// /api/public/events and the /status page.
func (s *Server) publicStatsData() (map[string]any, error) {
	total, avail, inUse, err := s.st.PublicPoolStats()
	if err != nil {
		return nil, err
	}
	claimed, _ := s.st.PublicClaimCount()
	_, _, jobsTotal, validTotal, invalidTotal, _ := s.st.JobStats()
	return map[string]any{
		"pool":        map[string]any{"total": total, "available": avail, "in_use": inUse},
		"claimed":     claimed,
		"jobs":        jobsTotal,
		"checks":      map[string]any{"valid": validTotal, "invalid": invalidTotal, "total": validTotal + invalidTotal},
		"uptime_s":    int(time.Since(s.startedAt).Seconds()),
		"require_key": s.publicRequireKey(),
	}, nil
}

// GET /api/public/stats — aggregate numbers for the landing page and /status.
func (s *Server) handlePublicStats(w http.ResponseWriter, r *http.Request) {
	d, err := s.publicStatsData()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, d)
}

// GET /api/public/events — public Server-Sent Events stream. Pushes "stats"
// whenever the pool changes (claim, release, expiry, new valid accounts), so
// counters like "Available now" update without polling.
func (s *Server) handlePublicEvents(w http.ResponseWriter, r *http.Request) {
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		fail(w, 500, "Streaming unsupported")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	lastKey := ""
	push := func() bool {
		d, err := s.publicStatsData()
		if err != nil {
			return true // keep the stream alive on a transient db hiccup
		}
		pool, _ := d["pool"].(map[string]any)
		checks, _ := d["checks"].(map[string]any)
		key := fmt.Sprintf("%v|%v|%v|%v|%v|%v",
			pool["total"], pool["available"], pool["in_use"], d["claimed"], d["jobs"], checks["total"])
		if key == lastKey {
			return true
		}
		lastKey = key
		b, err := json.Marshal(d)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: stats\ndata: %s\n\n", b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !push() {
		return
	}

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-tick.C:
			if !push() {
				return
			}
		}
	}
}

// inboxFingerprint is a cheap "has anything changed" probe: total + newest UID.
func (s *Server) inboxFingerprint(sess *store.MailSession) (int, uint32, error) {
	res, err := s.listSessionMessages(sess, 1, 0, "")
	if err != nil {
		return 0, 0, err
	}
	total, _ := res["total"].(int)
	var newest uint32
	if msgs, okm := res["messages"].([]map[string]any); okm && len(msgs) > 0 {
		newest, _ = msgs[0]["uid"].(uint32)
	}
	return total, newest, nil
}

// GET /api/public/session/{token}/events — Server-Sent Events stream so the web
// page (and API clients) get new mail without polling. Events:
//
//	hello   {email, expires_at, total, newest_uid}
//	mail    {email, total, newest_uid, expires_at}
//	expired {error}
func (s *Server) handlePublicSessionEvents(w http.ResponseWriter, r *http.Request) {
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		fail(w, 500, "Streaming unsupported")
		return
	}
	token := r.PathValue("token")
	sess, err := s.st.GetMailSession(token)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if sess == nil {
		fail(w, 404, "Session not found or already expired")
		return
	}
	// SSE outlives the server WriteTimeout: drop the deadline for this response.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(event string, payload any) bool {
		b, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	lastTotal, lastUID, fpErr := s.inboxFingerprint(sess)
	if !send("hello", map[string]any{
		"email": sess.Account.Email, "expires_at": sess.ExpiresAt,
		"total": lastTotal, "newest_uid": lastUID,
	}) {
		return
	}

	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-poll.C:
			sess, err := s.st.GetMailSession(token)
			if err != nil {
				return
			}
			if sess == nil {
				send("expired", map[string]any{"error": "Session not found or already expired"})
				return
			}
			total, uid, err := s.inboxFingerprint(sess)
			if err != nil {
				continue // transient IMAP hiccup: keep the stream, try next tick
			}
			if fpErr != nil {
				// First successful probe after a failed hello probe: adopt the real
				// baseline silently so a slow IMAP dial doesn't look like new mail.
				fpErr = nil
				lastTotal, lastUID = total, uid
				continue
			}
			if total != lastTotal || uid != lastUID {
				lastTotal, lastUID = total, uid
				if !send("mail", map[string]any{
					"email": sess.Account.Email, "total": total,
					"newest_uid": uid, "expires_at": sess.ExpiresAt,
				}) {
					return
				}
			}
		}
	}
}
