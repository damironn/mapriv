// Package web exposes the HTTP API and serves the embedded frontend.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mapriv/internal/checkrun"
	"mapriv/internal/store"
)

//go:embed static ui/dist
var assets embed.FS

type Server struct {
	st             *store.Store
	mgr            *checkrun.Manager
	mb             *mailboxSessions
	Env            Env
	mux            *http.ServeMux
	assetVer       string
	claimLimiter   *rateLimiter
	keyFailLimiter *rateLimiter
	loginGuard     *loginGuard
	adminPath      string
	startedAt      time.Time
}

type Env struct {
	DefaultDailyQuota int
	DBPath            string
	// AdminPath is the page path of the admin SPA (default "/admin").
	// API endpoints stay under /admin/*; only the page URL is configurable.
	AdminPath string
}

func New(st *store.Store, mgr *checkrun.Manager, env Env) *Server {
	s := &Server{st: st, mgr: mgr, mb: newMailboxSessions(st), Env: env,
		mux: http.NewServeMux(), assetVer: randToken(4), claimLimiter: newRateLimiter(),
		keyFailLimiter: newRateLimiter(),
		loginGuard:     newLoginGuard(5, 15*time.Minute), adminPath: normalizeAdminPath(env.AdminPath),
		startedAt: time.Now()}
	s.routes()
	log.Printf("admin panel page: %s", s.adminPath)
	return s
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Flush keeps SSE working through the logging wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer (SetWriteDeadline for SSE).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Baseline hardening headers (tokens travel in API paths → no referrer leaks).
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")

	sw := &statusWriter{ResponseWriter: w, status: 200}
	start := time.Now()
	s.mux.ServeHTTP(sw, r)
	// Skip static asset traffic; API/page hits are logged with tokens redacted.
	if !strings.HasPrefix(r.URL.Path, "/assets/") && r.URL.Path != "/healthz" && !strings.HasSuffix(r.URL.Path, "/events") {
		log.Printf("%s %s -> %d (%.1fms)", r.Method, redactPath(r.URL.Path), sw.status,
			float64(time.Since(start).Microseconds())/1000)
	}
}

// redactPath hides session tokens before they reach the logs.
func redactPath(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) > 4 && parts[1] == "api" && parts[2] == "public" && parts[3] == "session" {
		parts[4] = ":token"
		return strings.Join(parts, "/")
	}
	return p
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	dbOK := s.st.Ping() == nil
	status := 200
	state := "ok"
	db := "ok"
	if !dbOK {
		status = 503
		state = "degraded"
		db = "error"
	}
	writeJSON(w, status, map[string]any{
		"ok":       dbOK,
		"status":   state,
		"db":       db,
		"uptime_s": int(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /{$}", s.pageDist("index.html"))
	m.HandleFunc("GET "+s.adminPath, s.pageDist("index.html"))
	m.HandleFunc("GET "+s.adminPath+"/", s.pageDist("index.html"))
	m.HandleFunc("GET /docs", s.pageDist("index.html"))
	m.HandleFunc("GET /m/", s.pageDist("index.html"))
	m.HandleFunc("GET /docs/", s.pageDist("index.html"))
	m.HandleFunc("GET /status", s.pageDist("index.html"))
	m.HandleFunc("GET /status/", s.pageDist("index.html"))
	m.HandleFunc("GET /healthz", s.handleHealthz)
	m.HandleFunc("GET /api/openapi.json", s.handleOpenAPI)
	m.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	m.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		// Always revalidate so a redeploy never serves stale JS/CSS.
		w.Header().Set("Cache-Control", "no-cache")
		http.FileServerFS(assets).ServeHTTP(w, r)
	})
	// Vite build output (web/ui/dist): hashed assets can be cached hard.
	distFS, err := fs.Sub(assets, "ui/dist")
	if err != nil {
		panic(err)
	}
	m.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.FileServerFS(distFS).ServeHTTP(w, r)
	})

	// Auth
	m.HandleFunc("GET /auth/config", s.handleAuthConfig)
	m.HandleFunc("POST /auth/login", s.handleLogin)
	m.HandleFunc("POST /auth/register", s.handleRegister)
	m.HandleFunc("POST /auth/logout", s.handleLogout)
	m.HandleFunc("GET /auth/me", s.handleMe)

	// Checker — admin only (the checker UI lives in the admin panel; results
	// contain credentials, so regular accounts must not read or drive it).
	m.HandleFunc("POST /start_check", s.adminOnly(s.handleStartCheck))
	m.HandleFunc("POST /stop_check", s.adminOnly(s.handleStopCheck))
	m.HandleFunc("GET /get_status", s.adminOnly(s.handleGetStatus))
	m.HandleFunc("GET /get_valid_text", s.adminOnly(s.handleGetValidText))
	m.HandleFunc("GET /jobs", s.adminOnly(s.handleJobs))
	m.HandleFunc("GET /debug_log", s.adminOnly(s.handleDebugLog))
	m.HandleFunc("GET /debug_keyword", s.adminOnly(s.handleDebugKeyword))
	m.HandleFunc("GET /detected_subdomains", s.adminOnly(s.handleDetectedSubdomains))
	m.HandleFunc("POST /clear_subdomain_cache", s.adminOnly(s.handleClearSubdomainCache))
	m.HandleFunc("POST /test_subdomain", s.adminOnly(s.handleTestSubdomain))
	m.HandleFunc("GET /imap_servers", s.adminOnly(s.handleIMAPServers))

	// Admin
	m.HandleFunc("GET /admin/stats", s.adminOnly(s.handleAdminStats))
	m.HandleFunc("GET /admin/users", s.adminOnly(s.handleListUsers))
	m.HandleFunc("POST /admin/users", s.adminOnly(s.handleCreateUser))
	m.HandleFunc("GET /admin/users/{id}", s.adminOnly(s.handleGetUser))
	m.HandleFunc("PATCH /admin/users/{id}", s.adminOnly(s.handleUpdateUser))
	m.HandleFunc("DELETE /admin/users/{id}", s.adminOnly(s.handleDeleteUser))
	m.HandleFunc("GET /admin/settings", s.adminOnly(s.handleGetSettings))
	m.HandleFunc("PATCH /admin/settings", s.adminOnly(s.handleUpdateSettings))
	m.HandleFunc("GET /admin/keys", s.adminOnly(s.handleListAccessKeys))
	m.HandleFunc("POST /admin/keys", s.adminOnly(s.handleCreateAccessKey))
	m.HandleFunc("DELETE /admin/keys/{id}", s.adminOnly(s.handleRevokeAccessKey))
	m.HandleFunc("GET /admin/accounts", s.adminOnly(s.handleListAccounts))
	m.HandleFunc("GET /admin/accounts/export", s.adminOnly(s.handleExportAccounts))
	m.HandleFunc("POST /admin/accounts/dedupe", s.adminOnly(s.handleDedupeAccounts))
	m.HandleFunc("POST /admin/accounts/{id}/link", s.adminOnly(s.handleCreateAccountLink))
	m.HandleFunc("GET /admin/links", s.adminOnly(s.handleListLinks))
	m.HandleFunc("POST /admin/links", s.adminOnly(s.handleCreateLink))
	m.HandleFunc("PATCH /admin/links/{token}", s.adminOnly(s.handleUpdateLink))
	m.HandleFunc("DELETE /admin/links/{token}", s.adminOnly(s.handleRevokeLink))
	m.HandleFunc("PATCH /admin/accounts", s.adminOnly(s.handleBulkPatchAccounts))
	m.HandleFunc("DELETE /admin/accounts", s.adminOnly(s.handleDeleteAllAccounts))
	m.HandleFunc("DELETE /admin/accounts/{id}", s.adminOnly(s.handleDeleteAccount))
	m.HandleFunc("PATCH /admin/accounts/{id}", s.adminOnly(s.handlePatchAccount))

	// Mailbox (logged-in webmail)
	m.HandleFunc("POST /mailbox/login", s.auth(s.handleMailboxLogin))
	m.HandleFunc("POST /mailbox/logout", s.handleMailboxLogout)
	m.HandleFunc("GET /mailbox/overview", s.handleMailboxOverview)
	m.HandleFunc("GET /mailbox/folders", s.handleMailboxFolders)
	m.HandleFunc("GET /mailbox/messages", s.handleMailboxMessages)
	m.HandleFunc("GET /mailbox/message/{uid}", s.handleMailboxMessage)
	m.HandleFunc("POST /mailbox/delete", s.handleMailboxDelete)

	// Public free-mail (no login): session API + read-only legacy slug endpoints
	m.HandleFunc("GET /api/public/mailboxes", s.handlePublicMailboxes)
	m.HandleFunc("GET /api/public/stats", s.handlePublicStats)
	m.HandleFunc("GET /api/public/events", s.handlePublicEvents)
	m.HandleFunc("POST /api/public/session", s.handlePublicSessionCreate)
	m.HandleFunc("GET /api/public/session/{token}", s.handlePublicSessionInfo)
	m.HandleFunc("POST /api/public/session/{token}/release", s.handlePublicSessionRelease)
	m.HandleFunc("GET /api/public/session/{token}/messages", s.handlePublicSessionMessages)
	m.HandleFunc("GET /api/public/session/{token}/message/{uid}", s.handlePublicSessionMessage)
	m.HandleFunc("GET /api/public/session/{token}/otp", s.handlePublicSessionOTP)
	m.HandleFunc("GET /api/public/session/{token}/wait", s.handlePublicSessionWait)
	m.HandleFunc("GET /api/public/session/{token}/events", s.handlePublicSessionEvents)
}

// handleOpenAPI serves the embedded OpenAPI 3 spec for /docs and Postman import.
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(assets, "static/openapi.json")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// pageDist serves a file from the Vite bundle (ui/dist) with no-store.
// The admin SPA path is injected so the router does not need a rebuild per deploy.
func (s *Server) pageDist(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(assets, "ui/dist/"+name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		body := b
		if name == "index.html" {
			inj := []byte(`<script>window.__ADMIN_PATH__=` + strconv.Quote(s.adminPath) + `;</script></head>`)
			body = bytes.Replace(b, []byte("</head>"), inj, 1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}

var adminPathRe = regexp.MustCompile(`^/[A-Za-z0-9_\-/]{1,64}$`)

// normalizeAdminPath keeps ADMIN_PATH to a safe page path and never lets it
// shadow API routes. Anything suspicious falls back to /admin.
func normalizeAdminPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/admin"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" || strings.Contains(p, "//") || !adminPathRe.MatchString(p) {
		log.Printf("ADMIN_PATH %q is not a valid path; using /admin", p)
		return "/admin"
	}
	low := strings.ToLower(p)
	for _, bad := range []string{"/api", "/auth", "/mailbox", "/docs", "/status", "/static", "/assets", "/healthz", "/openapi.json"} {
		if low == bad || strings.HasPrefix(low, bad+"/") {
			log.Printf("ADMIN_PATH %q collides with %s; using /admin", p, bad)
			return "/admin"
		}
	}
	return p
}

// ── JSON / request helpers ───────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["success"] = true
	writeJSON(w, 200, payload)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"success": false, "error": msg})
}

func readJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil && err.Error() != "EOF" {
		return err
	}
	return nil
}

func pathInt(r *http.Request, name string) (int64, bool) {
	v, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return v, err == nil
}

func queryInt(r *http.Request, name string, def int) int {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func randToken(nbytes int) string {
	b := make([]byte, nbytes)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

const sessionCookie = "axy_session"

// ── Auth middleware ──────────────────────────────────────────────────────

type ctxKey string

const userKey ctxKey = "user"

func (s *Server) userFromRequest(r *http.Request) *store.User {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	u, err := s.st.UserBySession(c.Value)
	if err != nil || u == nil {
		return nil
	}
	if u.RefreshQuota() {
		_ = s.st.SaveUser(u)
	}
	return u
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.userFromRequest(r)
		if u == nil {
			fail(w, 401, "Authentication required")
			return
		}
		next(w, r.WithContext(withUser(r.Context(), u)))
	}
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != "admin" {
			fail(w, 403, "Admin access required")
			return
		}
		next(w, r)
	})
}

func bearer(r *http.Request) string {
	a := r.Header.Get("Authorization")
	if strings.HasPrefix(a, "Bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-Mailbox-Token"))
}

// ── mailbox sessions (in-memory) ─────────────────────────────────────────

type mbSession struct {
	Email    string
	Password string
	Host     string
	Port     int
	Server   string
	LastUsed time.Time
}

type mailboxSessions struct {
	st *store.Store
	mu sync.Mutex
	m  map[string]*mbSession
}

func newMailboxSessions(st *store.Store) *mailboxSessions {
	return &mailboxSessions{st: st, m: map[string]*mbSession{}}
}

func (m *mailboxSessions) ttl() time.Duration {
	min := m.st.GetSettingInt("mailbox_session_minutes", 30)
	if min < 5 {
		min = 30
	}
	return time.Duration(min) * time.Minute
}

func (m *mailboxSessions) create(email, password, host string, port int) string {
	tok := randToken(24)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m[tok] = &mbSession{Email: email, Password: password, Host: host, Port: port,
		Server: host + ":" + strconv.Itoa(port), LastUsed: time.Now()}
	return tok
}

func (m *mailboxSessions) get(token string) *mbSession {
	if token == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.m[token]
	if !ok {
		return nil
	}
	if time.Since(s.LastUsed) > m.ttl() {
		delete(m.m, token)
		return nil
	}
	s.LastUsed = time.Now()
	cp := *s
	return &cp
}

func (m *mailboxSessions) destroy(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, token)
}

func withUser(ctx context.Context, u *store.User) context.Context {
	return context.WithValue(ctx, userKey, u)
}

func currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}
