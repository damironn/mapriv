package web

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/server"
	"golang.org/x/crypto/bcrypt"

	"mapriv/internal/checkrun"
	"mapriv/internal/imapx"
	"mapriv/internal/store"
)

const (
	testEmail  = "username@test.local"
	testPass   = "password"
	testEmail2 = "user2@test.local"
	testPass2  = "password2"
	testEmail3 = "empty@test.local"
	testPass3  = "emptypass"
	adminUser  = "admin"
	adminPass  = "secret123"
)

// ── fake IMAP server ─────────────────────────────────────────────────────

// aliasBackend maps test email addresses onto the memory backend's single user.
type aliasBackend struct {
	be       *memory.Backend
	accounts map[string]string
	extra    map[string]*memory.Backend // email -> own backend
}

func (b *aliasBackend) Login(_ *imap.ConnInfo, username, password string) (backend.User, error) {
	if pw, ok := b.accounts[username]; ok && pw == password {
		if be, ok := b.extra[username]; ok {
			return be.Login(nil, "username", "password")
		}
		return b.be.Login(nil, "username", "password")
	}
	return b.be.Login(nil, username, password)
}

type litReader struct {
	r *bytes.Reader
	n int
}

func (l litReader) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l litReader) Len() int                   { return l.n }

func litBytes(b []byte) imap.Literal { return litReader{r: bytes.NewReader(b), n: len(b)} }

// appendFakeMail drops one message into the fake server's INBOX (used to test live push).
func appendFakeMail(t *testing.T, host string, port int, subject, body string) {
	t.Helper()
	cl, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second},
		fmt.Sprintf("%s:%d", host, port), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial fake imap: %v", err)
	}
	defer cl.Logout()
	if err := cl.Login(testEmail, testPass); err != nil {
		t.Fatalf("fake login: %v", err)
	}
	raw := "From: Verify <noreply@site.test>\r\n" +
		"To: " + testEmail + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: " + time.Now().Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" + body + "\r\n"
	if err := cl.Append("INBOX", nil, time.Now(), litBytes([]byte(raw))); err != nil {
		t.Fatalf("append fake mail: %v", err)
	}
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "mapriv-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("key der: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}
	return cert
}

const invoiceMsg = "From: Billing <billing@shop.test>\r\n" +
	"To: username@test.local\r\n" +
	"Subject: Invoice #42 ready\r\n" +
	"Date: Mon, 02 Jan 2026 10:00:00 +0000\r\n" +
	"Message-ID: <42@shop.test>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Your invoice #42 is ready. Total 120 USD.\r\n"

// startFakeIMAP boots an in-memory TLS IMAP server with 2 messages in INBOX
// and returns its 127.0.0.1 host and port.
func startFakeIMAP(t *testing.T) (string, int) {
	t.Helper()
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	be := memory.New()
	srv := server.New(&aliasBackend{
		be: be,
		accounts: map[string]string{
			testEmail: testPass, testEmail2: testPass2, testEmail3: testPass3,
		},
		extra: map[string]*memory.Backend{testEmail3: memory.New()},
	})
	srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})

	cl, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second}, ln.Addr().String(),
		&tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial fake imap: %v", err)
	}
	defer cl.Logout()
	if err := cl.Login("username", "password"); err != nil {
		t.Fatalf("fake login: %v", err)
	}
	if err := cl.Create("Trash"); err != nil {
		t.Fatalf("create Trash: %v", err)
	}
	if err := cl.Append("INBOX", nil, time.Now(), litBytes([]byte(invoiceMsg))); err != nil {
		t.Fatalf("append: %v", err)
	}
	// The empty@test.local backend starts with the memory backend's default
	// message; expunge it so the account really has inbox 0.
	ce, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second}, ln.Addr().String(),
		&tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial fake imap (empty): %v", err)
	}
	defer ce.Logout()
	if err := ce.Login(testEmail3, testPass3); err != nil {
		t.Fatalf("fake login (empty): %v", err)
	}
	if _, err := ce.Select("INBOX", false); err != nil {
		t.Fatalf("select empty inbox: %v", err)
	}
	all := new(imap.SeqSet)
	all.AddRange(1, 0) // 1:*
	if err := ce.UidStore(all, imap.AddFlags, []interface{}{imap.DeletedFlag}, nil); err != nil {
		t.Fatalf("mark empty inbox deleted: %v", err)
	}
	if err := ce.Expunge(nil); err != nil {
		t.Fatalf("expunge empty inbox: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

// ── app harness ──────────────────────────────────────────────────────────

type app struct {
	t      *testing.T
	srv    *httptest.Server
	store  *store.Store
	mgr    *checkrun.Manager
	client *http.Client
}

func newApp(t *testing.T) (*app, string, int) {
	t.Helper()
	return newAppEnv(t, Env{DefaultDailyQuota: 1000, DBPath: "test.db"})
}

func newAppEnv(t *testing.T, env Env) (*app, string, int) {
	t.Helper()
	// Keep request logs out of `go test` output.
	prevOut := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(prevOut) })
	oldTLS := imapx.TLSConfigFor
	imapx.TLSConfigFor = func(string) *tls.Config { return &tls.Config{InsecureSkipVerify: true} }
	t.Cleanup(func() { imapx.TLSConfigFor = oldTLS })

	host, port := startFakeIMAP(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.PutIMAPCache("test.local", host, port, "test"); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(adminPass), bcrypt.MinCost)
	if _, err := st.CreateUser(adminUser, string(hash), "Admin", "", "admin", 1000); err != nil {
		t.Fatalf("admin: %v", err)
	}
	mgr := checkrun.New(st)
	mgr.Pace = 0
	s := New(st, mgr, env)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	clientHTTP := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	return &app{t: t, srv: ts, store: st, mgr: mgr, client: clientHTTP}, host, port
}

func (a *app) do(method, path string, body any, bearer string) (int, map[string]any) {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.srv.URL+path, rd)
	if err != nil {
		a.t.Fatalf("request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (a *app) mustOK(method, path string, body any, bearer string) map[string]any {
	a.t.Helper()
	code, out := a.do(method, path, body, bearer)
	if code < 200 || code >= 300 {
		a.t.Fatalf("%s %s -> %d: %v", method, path, code, out)
	}
	return out
}

func (a *app) waitIdle(timeout time.Duration) map[string]any {
	a.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_, st := a.do("GET", "/get_status", nil, "")
		if running, _ := st["running"].(bool); !running {
			return st
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.t.Fatalf("checker did not finish in %s", timeout)
	return nil
}

// ── tests ────────────────────────────────────────────────────────────────

func TestFullFlow(t *testing.T) {
	a, _, _ := newApp(t)

	// Public list is empty before anything is published.
	pub := a.mustOK("GET", "/api/public/mailboxes", nil, "")
	if got := pub["total"].(float64); got != 0 {
		t.Fatalf("expected 0 public mailboxes, got %v", got)
	}

	// Auth guard + login.
	if code, _ := a.do("GET", "/auth/me", nil, ""); code != 401 {
		t.Fatalf("expected 401 for anonymous /auth/me, got %d", code)
	}
	login := a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	if u := login["user"].(map[string]any); u["username"] != adminUser || u["is_admin"] != true {
		t.Fatalf("unexpected login payload: %v", login)
	}

	// Checker: one valid combo, one invalid, no keywords.
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail + ":wrongpass",
	}, "")
	st := a.waitIdle(20 * time.Second)
	if st["valid_count"].(float64) != 1 || st["invalid_count"].(float64) != 1 {
		t.Fatalf("unexpected counters: %v", st)
	}
	rows, _ := st["valid_emails"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected 1 valid row, got %v", st["valid_emails"])
	}
	row := rows[0].(map[string]any)
	if row["email"] != testEmail {
		t.Fatalf("unexpected valid email: %v", row)
	}
	if int(row["message_count"].(float64)) != 2 {
		t.Fatalf("expected inbox count 2, got %v", row["message_count"])
	}
	accID := int(row["id"].(float64))
	if accID <= 0 {
		t.Fatalf("valid row has no persisted account id: %v", row)
	}

	// Wait for the job row to be finalized, then check history + stats.
	deadline := time.Now().Add(5 * time.Second)
	for {
		jobs := a.mustOK("GET", "/jobs", nil, "")
		list := jobs["jobs"].([]any)
		if len(list) > 0 && list[0].(map[string]any)["status"] == "completed" {
			if list[0].(map[string]any)["valid"].(float64) != 1 {
				t.Fatalf("job row valid count wrong: %v", list[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job never completed: %v", jobs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	stats := a.mustOK("GET", "/admin/stats", nil, "")
	checks := stats["stats"].(map[string]any)["checks"].(map[string]any)
	if checks["valid_total"].(float64) != 1 || checks["invalid_total"].(float64) != 1 {
		t.Fatalf("unexpected stats: %v", stats)
	}

	// Accounts list: valid results are auto-published to the free-mail pool.
	accs := a.mustOK("GET", "/admin/accounts?status=valid", nil, "")
	if accs["total"].(float64) != 1 {
		t.Fatalf("expected 1 account, got %v", accs)
	}
	acc := accs["accounts"].([]any)[0].(map[string]any)
	if acc["password"] != testPass {
		t.Fatalf("admin account payload should include password: %v", acc)
	}
	if acc["is_public"] != true {
		t.Fatalf("expected auto-publish for valid account: %v", acc)
	}
	slug, _ := acc["slug"].(string)
	if slug == "" {
		t.Fatalf("expected public slug")
	}

	// Public free-mail endpoints (anonymous, no cookies).
	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	pub = anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pub["total"].(float64) != 1 || pub["available"].(float64) != 1 {
		t.Fatalf("expected 1 public / 1 available, got %v", pub)
	}
	if _, leaked := pub["mailboxes"]; leaked {
		t.Fatalf("pool endpoint must not expose the address list: %v", pub)
	}
	// Legacy slug endpoints are gone; mailboxes are only readable via a session token.
	if code, _ := anon.do("GET", "/api/public/mailbox/"+slug+"/messages", nil, ""); code != 404 {
		t.Fatalf("expected legacy slug endpoint removed (404), got %d", code)
	}
	if code, _ := anon.do("GET", "/api/public/mailbox/"+slug+"/message/1", nil, ""); code != 404 {
		t.Fatalf("expected legacy slug message endpoint removed (404), got %d", code)
	}

	// Keyword search run.
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass, "keywords": "invoice",
	}, "")
	st = a.waitIdle(20 * time.Second)
	if st["valid_with_keyword"].(float64) != 1 || st["valid_no_keyword"].(float64) != 0 {
		t.Fatalf("expected keyword match, got %v", st)
	}
	kwRows := st["valid_emails"].([]any)
	if kwRows[0].(map[string]any)["keyword_found"] != true || kwRows[0].(map[string]any)["total_keyword"].(float64) != 1 {
		t.Fatalf("expected keyword count 1, got %v", kwRows[0])
	}

	// Valid text export.
	txt := a.mustOK("GET", "/get_valid_text", nil, "")
	if !strings.Contains(txt["text"].(string), testEmail+":"+testPass) {
		t.Fatalf("valid text missing combo: %v", txt)
	}

	// Mailbox session: login, overview, messages, delete to Trash.
	mbLogin := a.mustOK("POST", "/mailbox/login", map[string]string{"email": testEmail, "password": testPass}, "")
	token := mbLogin["token"].(string)
	overview := a.mustOK("GET", "/mailbox/overview", nil, token)
	folders := overview["folders"].([]any)
	if len(folders) == 0 {
		t.Fatalf("expected folders, got %v", overview)
	}
	initial := overview["initial"].(map[string]any)
	if initial["total"].(float64) != 2 {
		t.Fatalf("expected 2 inbox messages in overview, got %v", initial)
	}
	// Search inside mailbox (subject/from/body fallback chain).
	found := a.mustOK("GET", "/mailbox/messages?folder=INBOX&q=invoice", nil, token)
	if found["total"].(float64) != 1 {
		t.Fatalf("expected inbox search hit for invoice, got %v", found)
	}
	uid := int(found["messages"].([]any)[0].(map[string]any)["uid"].(float64))
	del := a.mustOK("POST", "/mailbox/delete", map[string]any{
		"folder": "INBOX", "uids": []any{uid}, "permanent": false,
	}, token)
	if del["moved"].(float64) != 1 || del["target"] != "Trash" {
		t.Fatalf("expected move to Trash, got %v", del)
	}
	after := a.mustOK("GET", "/mailbox/messages?folder=INBOX", nil, token)
	if after["total"].(float64) != 1 {
		t.Fatalf("expected 1 message left in INBOX, got %v", after)
	}
	trash := a.mustOK("GET", "/mailbox/messages?folder=Trash", nil, token)
	if trash["total"].(float64) != 1 {
		t.Fatalf("expected message in Trash, got %v", trash)
	}
	// Wrong credentials → 401.
	if code, _ := a.do("POST", "/mailbox/login", map[string]string{"email": testEmail, "password": "nope"}, ""); code != 401 {
		t.Fatalf("expected 401 for bad mailbox login, got %d", code)
	}

	// Settings round-trip.
	upd := a.mustOK("PATCH", "/admin/settings", map[string]any{"max_threads": 4, "allow_self_register": false}, "")
	if len(upd["updated"].([]any)) != 2 {
		t.Fatalf("unexpected settings update: %v", upd)
	}
	settings := a.mustOK("GET", "/admin/settings", nil, "")
	for _, raw := range settings["settings"].([]any) {
		item := raw.(map[string]any)
		switch item["key"] {
		case "max_threads":
			if item["value"].(float64) != 4 {
				t.Fatalf("max_threads not saved: %v", item)
			}
		case "allow_self_register":
			if item["value"] != false {
				t.Fatalf("allow_self_register not saved: %v", item)
			}
		}
	}
	// Register blocked now.
	if code, _ := a.do("POST", "/auth/register", map[string]string{"username": "newuser", "password": "secret1"}, ""); code != 403 {
		t.Fatalf("expected 403 register when disabled, got %d", code)
	}

	// Users CRUD.
	created := a.mustOK("POST", "/admin/users", map[string]any{
		"username": "budi", "password": "secret1", "name": "Budi", "role": "user",
	}, "")
	budi := created["user"].(map[string]any)
	budiID := int(budi["id"].(float64))
	if budi["daily_quota"].(float64) != 1000 {
		t.Fatalf("expected default quota 1000, got %v", budi)
	}
	patched := a.mustOK("PATCH", fmt.Sprintf("/admin/users/%d", budiID), map[string]any{
		"daily_quota": 5, "unlimited": true, "name": "Budi S",
	}, "")
	if patched["user"].(map[string]any)["unlimited"] != true {
		t.Fatalf("user patch failed: %v", patched)
	}
	listUsers := a.mustOK("GET", "/admin/users?q=budi", nil, "")
	if listUsers["total"].(float64) != 1 {
		t.Fatalf("expected user search hit, got %v", listUsers)
	}
	a.mustOK("DELETE", fmt.Sprintf("/admin/users/%d", budiID), nil, "")

	// Re-login as admin for the remaining assertions.
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")

	// Unknown slug → 404.
	code, _ := anon.do("GET", "/api/public/mailbox/deadbeef/messages", nil, "")
	if code != 404 {
		t.Fatalf("expected 404 for unknown slug, got %d", code)
	}
	// Admin can still withdraw a mailbox, and re-publish it.
	a.mustOK("PATCH", fmt.Sprintf("/admin/accounts/%d", accID), map[string]any{"is_public": false}, "")
	pub = anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pub["total"].(float64) != 0 {
		t.Fatalf("expected 0 public after unpublish, got %v", pub)
	}
	a.mustOK("PATCH", fmt.Sprintf("/admin/accounts/%d", accID), map[string]any{"is_public": true}, "")
	pub = anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pub["total"].(float64) != 1 {
		t.Fatalf("expected 1 public after re-publish, got %v", pub)
	}
}

func TestPermissions(t *testing.T) {
	a, _, _ := newApp(t)
	// Register a normal user (self-register is on by default).
	a.mustOK("POST", "/auth/register", map[string]string{"username": "worker", "password": "secret1"}, "")
	// Non-admin accounts cannot read credentials or drive the global checker.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/admin/users", nil},
		{"POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}},
		{"POST", "/stop_check", map[string]any{}},
		{"GET", "/get_status", nil},
		{"GET", "/get_valid_text", nil},
		{"GET", "/jobs", nil},
		{"GET", "/debug_log", nil},
		{"GET", "/debug_keyword", nil},
		{"GET", "/detected_subdomains", nil},
		{"GET", "/admin/accounts/export", nil},
		{"PATCH", "/admin/accounts", map[string]any{"is_public": true}},
		{"DELETE", "/admin/accounts", nil},
	} {
		code, out := a.do(tc.method, tc.path, tc.body, "")
		if code != 403 {
			t.Fatalf("%s %s: expected 403 for non-admin, got %d: %v", tc.method, tc.path, code, out)
		}
	}
	// Anonymous (no cookie jar) stays 401.
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Timeout: 10 * time.Second}}
	if code, _ := anon.do("GET", "/get_status", nil, ""); code != 401 {
		t.Fatalf("expected 401 for anonymous status, got %d", code)
	}
	// Admin can still manage the user and suspend it.
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	users := a.mustOK("GET", "/admin/users?q=worker", nil, "")
	uid := int(users["users"].([]any)[0].(map[string]any)["id"].(float64))
	a.mustOK("PATCH", fmt.Sprintf("/admin/users/%d", uid), map[string]any{"daily_quota": 5, "unlimited": false}, "")
	a.mustOK("PATCH", fmt.Sprintf("/admin/users/%d", uid), map[string]any{"is_active": false}, "")
	if code, _ := a.do("POST", "/auth/login", map[string]string{"username": "worker", "password": "secret1"}, ""); code != 401 {
		t.Fatalf("expected 401 for suspended user, got %d", code)
	}
}

func TestPublicApiHardening(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
	}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 2 {
		t.Fatalf("expected 2 valid, got %v", st)
	}

	// Pool endpoint exposes counts only — no addresses, no slugs.
	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	raw := anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if raw["total"].(float64) != 2 || raw["available"].(float64) != 2 {
		t.Fatalf("unexpected pool stats: %v", raw)
	}
	if strings.Contains(fmt.Sprint(raw), "test.local") {
		t.Fatalf("pool endpoint leaked an address: %v", raw)
	}
	// Security headers on pages and API.
	resp, err := anon.client.Get(a.srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	resp.Body.Close()
	for h, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Fatalf("header %s = %q, want %q", h, got, want)
		}
	}

	// Claim rate limit: 2 per minute → third claim is 429.
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_claim_per_minute": 2}, "")
	first := anon.mustOK("POST", "/api/public/session", nil, "")
	second := anon.mustOK("POST", "/api/public/session", nil, "")
	if first["email"] == second["email"] {
		t.Fatalf("duplicate mailbox handed out: %v", first["email"])
	}
	code, out := anon.do("POST", "/api/public/session", nil, "")
	if code != 429 {
		t.Fatalf("expected 429 on third claim, got %d: %v", code, out)
	}
	// Releases still work while rate limited.
	rel := anon.mustOK("POST", "/api/public/session/"+first["token"].(string)+"/release", map[string]any{"permanent": false}, "")
	if rel["released"] != true {
		t.Fatalf("release failed: %v", rel)
	}
	anon.mustOK("POST", "/api/public/session/"+second["token"].(string)+"/release", map[string]any{"permanent": false}, "")
}

func TestServePages(t *testing.T) {
	a, _, _ := newApp(t)
	for _, path := range []string{"/", "/admin", "/docs", "/docs/", "/status", "/static/favicon.svg", "/api/openapi.json", "/healthz"} {
		resp, err := a.client.Get(a.srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		minLen := 50
		if path == "/healthz" {
			minLen = 20 // small JSON payload
		}
		if resp.StatusCode != 200 || len(body) < minLen {
			t.Fatalf("GET %s -> %d (%d bytes)", path, resp.StatusCode, len(body))
		}
		if path == "/" && !bytes.Contains(body, []byte(`<div id="root">`)) {
			t.Fatalf("index page is not the React bundle")
		}
	}
}

func TestOpenAPISpec(t *testing.T) {
	a, _, _ := newApp(t)
	resp, err := a.client.Get(a.srv.URL + "/api/openapi.json")
	if err != nil {
		t.Fatalf("GET openapi: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("unexpected response: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var spec struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
		Info    struct{ Title string }    `json:"info"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatalf("spec is not valid json: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.") || spec.Info.Title == "" {
		t.Fatalf("bad openapi header: %+v", spec)
	}
	for _, p := range []string{
		"/api/public/mailboxes", "/api/public/session",
		"/api/public/session/{token}", "/api/public/session/{token}/messages",
		"/api/public/session/{token}/message/{uid}", "/api/public/session/{token}/otp",
		"/api/public/session/{token}/wait", "/api/public/session/{token}/release",
		"/api/public/stats", "/api/public/events", "/api/public/session/{token}/events",
	} {
		if _, ok := spec.Paths[p]; !ok {
			t.Fatalf("openapi missing path %s", p)
		}
	}
	// /docs is now part of the React SPA.
	docsResp, err := a.client.Get(a.srv.URL + "/docs")
	if err != nil {
		t.Fatalf("GET /docs: %v", err)
	}
	docsBody, _ := io.ReadAll(docsResp.Body)
	docsResp.Body.Close()
	if docsResp.StatusCode != 200 || !bytes.Contains(docsBody, []byte(`<div id="root">`)) {
		t.Fatalf("docs page broken: %d", docsResp.StatusCode)
	}
	// Health endpoint reports db status.
	hz, err := a.client.Get(a.srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	var health struct {
		OK     bool   `json:"ok"`
		DB     string `json:"db"`
		Uptime int    `json:"uptime_s"`
	}
	_ = json.NewDecoder(hz.Body).Decode(&health)
	hz.Body.Close()
	if hz.StatusCode != 200 || !health.OK || health.DB != "ok" {
		t.Fatalf("unexpected health payload: %+v (%d)", health, hz.StatusCode)
	}
}

func TestDetectProviderMapAndTestSubdomain(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	res := a.mustOK("POST", "/test_subdomain", map[string]string{"domain": "gmail.com"}, "")
	srv := res["detected_server"].([]any)
	if srv[0] != "imap.gmail.com" || int(srv[1].(float64)) != 993 {
		t.Fatalf("unexpected gmail detection: %v", res)
	}
	servers := a.mustOK("GET", "/imap_servers", nil, "")
	if int(servers["total"].(float64)) < 300 {
		t.Fatalf("expected 300+ providers, got %v", servers["total"])
	}
	// Subdomain suffix match (e.g. student mail on a known domain).
	res = a.mustOK("POST", "/test_subdomain", map[string]string{"domain": "mail.campus.ui.ac.id"}, "")
	srv = res["detected_server"].([]any)
	if srv[0] == "" {
		t.Fatalf("expected suffix detection, got %v", res)
	}
	// Cached detection for the fake server domain.
	res = a.mustOK("POST", "/test_subdomain", map[string]string{"domain": "test.local"}, "")
	srv = res["detected_server"].([]any)
	if srv[0] != "127.0.0.1" {
		t.Fatalf("expected cached host, got %v", res)
	}
}

func TestBackToBackStarts(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	// Immediately start a second job while the first is still winding down.
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	st := a.waitIdle(20 * time.Second)
	if st["running"] == true {
		t.Fatalf("manager still running after wait")
	}
	if st["total"].(float64) != 1 || st["total_checked"].(float64) != 1 {
		t.Fatalf("expected counters for the new job, got %v", st)
	}
	jobs := a.mustOK("GET", "/jobs", nil, "")
	list := jobs["jobs"].([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 jobs, got %d", len(list))
	}
	for _, raw := range list {
		j := raw.(map[string]any)
		if j["status"] == "running" {
			t.Fatalf("job left running: %v", j)
		}
	}
}

func TestPublicSessionFlow(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
	}, "")
	st := a.waitIdle(20 * time.Second)
	if st["valid_count"].(float64) != 2 {
		t.Fatalf("expected 2 valid accounts, got %v", st)
	}

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}

	// Both valid accounts were auto-published to the pool.
	pool := anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pool["total"].(float64) != 2 || pool["available"].(float64) != 2 {
		t.Fatalf("expected 2 public / 2 available, got %v", pool)
	}

	// Claim #1 and #2 must be different mailboxes.
	s1 := anon.mustOK("POST", "/api/public/session", nil, "")
	email1 := s1["email"].(string)
	token1 := s1["token"].(string)
	if token1 == "" || email1 == "" {
		t.Fatalf("claim #1 missing token/email: %v", s1)
	}
	if int(s1["available"].(float64)) != 1 {
		t.Fatalf("expected 1 available after claim #1, got %v", s1["available"])
	}
	s2 := anon.mustOK("POST", "/api/public/session", nil, "")
	email2 := s2["email"].(string)
	token2 := s2["token"].(string)
	if email2 == email1 {
		t.Fatalf("duplicate mailbox handed out: %s == %s", email1, email2)
	}
	if int(s2["available"].(float64)) != 0 {
		t.Fatalf("expected 0 available after claim #2, got %v", s2["available"])
	}
	// Pool exhausted → 503.
	if code, out := anon.do("POST", "/api/public/session", nil, ""); code != 503 {
		t.Fatalf("expected 503 when pool empty, got %d: %v", code, out)
	}

	// Session info + messages + detail over the session token.
	info := anon.mustOK("GET", "/api/public/session/"+token1, nil, "")
	if info["email"] != email1 || info["token"] != token1 {
		t.Fatalf("unexpected session info: %v", info)
	}
	msgs := anon.mustOK("GET", "/api/public/session/"+token1+"/messages?limit=10", nil, "")
	if msgs["total"].(float64) != 2 {
		t.Fatalf("expected 2 messages in session inbox, got %v", msgs)
	}
	first := msgs["messages"].([]any)[0].(map[string]any)
	if first["subject"] != "Invoice #42 ready" {
		t.Fatalf("unexpected newest message in session inbox: %v", first)
	}
	uid := int(first["uid"].(float64))
	detail := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/message/%d", token1, uid), nil, "")
	if msg := detail["message"].(map[string]any); !strings.Contains(msg["body_text"].(string), "invoice #42") {
		t.Fatalf("unexpected session message body: %v", detail)
	}
	// Search within session.
	hit := anon.mustOK("GET", "/api/public/session/"+token1+"/messages?q=invoice", nil, "")
	if hit["total"].(float64) != 1 {
		t.Fatalf("expected 1 search hit in session inbox, got %v", hit)
	}

	// Releasing a public mailbox deletes it for good (single-use pool): its token
	// dies, the account row is removed and it is never handed out again.
	rel := anon.mustOK("POST", "/api/public/session/"+token1+"/release", map[string]any{"permanent": false}, "")
	if rel["deleted"] != true || int(rel["available"].(float64)) != 0 {
		t.Fatalf("expected deleted release with 0 available, got %v", rel)
	}
	if code, _ := anon.do("GET", "/api/public/session/"+token1+"/messages", nil, ""); code != 404 {
		t.Fatalf("expected 404 after release, got %d", code)
	}
	if gone, err := a.store.GetAccountByEmail(email1); err != nil || gone != nil {
		t.Fatalf("expected released mailbox %s deleted from the database, got %v (%v)", email1, gone, err)
	}
	if code, _ := anon.do("POST", "/api/public/session", nil, ""); code != 503 {
		t.Fatalf("expected 503 (only mailbox #2 is leased), got %d", code)
	}
	pool = anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pool["total"].(float64) != 1 || pool["available"].(float64) != 0 || pool["in_use"].(float64) != 1 {
		t.Fatalf("expected 1 pooled (leased) mailbox after release, got %v", pool)
	}

	// Releasing #2 deletes the last mailbox → empty pool.
	anon.mustOK("POST", "/api/public/session/"+token2+"/release", map[string]any{"permanent": true}, "")
	pool = anon.mustOK("GET", "/api/public/mailboxes", nil, "")
	if pool["total"].(float64) != 0 || pool["available"].(float64) != 0 || pool["in_use"].(float64) != 0 {
		t.Fatalf("expected empty pool after both releases, got %v", pool)
	}
	// Unknown token → 404.
	if code, _ := anon.do("GET", "/api/public/session/nope", nil, ""); code != 404 {
		t.Fatalf("expected 404 for unknown session token, got %d", code)
	}
}

func TestPublicStatsAndEvents(t *testing.T) {
	a, host, port := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	a.waitIdle(20 * time.Second)

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}

	// Aggregate stats before any claim.
	st := anon.mustOK("GET", "/api/public/stats", nil, "")
	pool := st["pool"].(map[string]any)
	if pool["total"].(float64) != 1 || pool["available"].(float64) != 1 || pool["in_use"].(float64) != 0 {
		t.Fatalf("unexpected stats pool: %v", st)
	}
	checks := st["checks"].(map[string]any)
	if st["claimed"].(float64) != 0 || checks["total"].(float64) != 1 {
		t.Fatalf("unexpected stats counters: %v", st)
	}

	s1 := anon.mustOK("POST", "/api/public/session", nil, "")
	token := s1["token"].(string)
	st = anon.mustOK("GET", "/api/public/stats", nil, "")
	if st["claimed"].(float64) != 1 {
		t.Fatalf("expected claimed=1 after one claim, got %v", st["claimed"])
	}

	// Unknown token must not open a stream.
	if code, _ := anon.do("GET", "/api/public/session/nope/events", nil, ""); code != 404 {
		t.Fatalf("expected 404 for unknown token on events, got %d", code)
	}

	// SSE: hello on connect, then expired once the session is released.
	sseClient := &http.Client{Timeout: 15 * time.Second}
	req, _ := http.NewRequest("GET", a.srv.URL+"/api/public/session/"+token+"/events", nil)
	resp, err := sseClient.Do(req)
	if err != nil {
		t.Fatalf("open events stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("bad events response: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	events := make(chan string, 32)
	go func() {
		defer close(events)
		buf := make([]byte, 2048)
		var acc string
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				acc += string(buf[:n])
				for {
					i := strings.Index(acc, "\n")
					if i < 0 {
						break
					}
					line := strings.TrimRight(acc[:i], "\r")
					acc = acc[i+1:]
					if strings.HasPrefix(line, "event: ") {
						events <- strings.TrimPrefix(line, "event: ")
					}
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	sawHello, sawMail, released := false, false, false
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("events stream closed early (hello=%v mail=%v released=%v)", sawHello, sawMail, released)
			}
			switch ev {
			case "hello":
				if sawHello {
					continue
				}
				sawHello = true
				// New mail arriving while the stream is open must push a "mail" event.
				appendFakeMail(t, host, port, "Verification code", "Your code is 778899")
			case "mail":
				if sawMail {
					continue
				}
				sawMail = true
				if code, out := anon.do("POST", "/api/public/session/"+token+"/release", map[string]any{"permanent": false}, ""); code != 200 {
					t.Fatalf("release during stream: %d %v", code, out)
				}
				released = true
			case "expired":
				if !sawHello || !sawMail {
					t.Fatalf("expired too early (hello=%v mail=%v)", sawHello, sawMail)
				}
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE events (hello=%v mail=%v released=%v)", sawHello, sawMail, released)
		}
	}
}

func TestPublicNewestFive(t *testing.T) {
	a, host, port := newApp(t)

	// Push 4 more messages into INBOX so the mailbox holds 6 in total.
	cl, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second},
		net.JoinHostPort(host, fmt.Sprintf("%d", port)), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := cl.Login("username", "password"); err != nil {
		t.Fatalf("login: %v", err)
	}
	for i := 1; i <= 4; i++ {
		msg := fmt.Sprintf("From: Bulk <bulk%d@shop.test>\r\nTo: username@test.local\r\n"+
			"Subject: Extra %d\r\nDate: Mon, 02 Jan 2026 1%d:00:00 +0000\r\n"+
			"Message-ID: <x%d@shop.test>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nbody %d\r\n", i, i, i, i, i)
		if err := cl.Append("INBOX", nil, time.Now(), litBytes([]byte(msg))); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	_ = cl.Logout()

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 1 {
		t.Fatalf("expected 1 valid, got %v", st)
	}
	if row := a.mustOK("GET", "/get_status", nil, "")["valid_emails"].([]any)[0].(map[string]any); int(row["message_count"].(float64)) != 6 {
		t.Fatalf("expected inbox count 6, got %v", row["message_count"])
	}

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	s := anon.mustOK("POST", "/api/public/session", nil, "")
	token := s["token"].(string)

	// Default page = 5 newest messages only; total still reports the whole inbox.
	page1 := anon.mustOK("GET", "/api/public/session/"+token+"/messages", nil, "")
	if page1["total"].(float64) != 6 {
		t.Fatalf("expected total 6, got %v", page1["total"])
	}
	msgs := page1["messages"].([]any)
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(msgs))
	}
	if got := msgs[0].(map[string]any)["subject"]; got != "Extra 4" {
		t.Fatalf("expected newest message first, got %v", got)
	}
	if got := msgs[4].(map[string]any)["subject"]; got != "Invoice #42 ready" {
		t.Fatalf("expected 5th newest to be the invoice, got %v", got)
	}
	// limit cannot exceed 5, but offset pages further back.
	capped := anon.mustOK("GET", "/api/public/session/"+token+"/messages?limit=50", nil, "")
	if len(capped["messages"].([]any)) != 5 {
		t.Fatalf("expected limit to be capped at 5, got %d", len(capped["messages"].([]any)))
	}
	page2 := anon.mustOK("GET", "/api/public/session/"+token+"/messages?offset=5", nil, "")
	older := page2["messages"].([]any)
	if len(older) != 1 {
		t.Fatalf("expected 1 message on second page, got %d", len(older))
	}
	if got := older[0].(map[string]any)["subject"]; got != "A little message, just for you" {
		t.Fatalf("expected oldest message on second page, got %v", got)
	}
	// Legacy slug endpoint is removed → 404.
	if code, _ := anon.do("GET", "/api/public/mailbox/deadbeef/messages", nil, ""); code != 404 {
		t.Fatalf("expected legacy endpoint 404, got %d", code)
	}
}

func appendInboxMsg(t *testing.T, host string, port int, subject, body string) {
	t.Helper()
	cl, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second},
		net.JoinHostPort(host, fmt.Sprintf("%d", port)), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cl.Logout()
	if err := cl.Login("username", "password"); err != nil {
		t.Fatalf("login: %v", err)
	}
	msg := fmt.Sprintf("From: Notice <no-reply@site.test>\r\nTo: username@test.local\r\n"+
		"Subject: %s\r\nDate: %s\r\nMessage-ID: <%d@site.test>\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		subject, time.Now().Format(time.RFC1123Z), time.Now().UnixNano(), body)
	if err := cl.Append("INBOX", nil, time.Now(), litBytes([]byte(msg))); err != nil {
		t.Fatalf("append: %v", err)
	}
}

func TestPublicOTPAndWait(t *testing.T) {
	a, host, port := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 1 {
		t.Fatalf("expected 1 valid, got %v", st)
	}
	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 60 * time.Second}}
	s := anon.mustOK("POST", "/api/public/session", nil, "")
	token := s["token"].(string)

	// Baseline: current newest uid (the inbox already holds 2 messages).
	base := anon.mustOK("GET", "/api/public/session/"+token+"/messages", nil, "")
	after := 0
	for _, raw := range base["messages"].([]any) {
		if u := int(raw.(map[string]any)["uid"].(float64)); u > after {
			after = u
		}
	}

	// Nothing new yet → found:false.
	empty := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/otp?after=%d&q=verification", token, after), nil, "")
	if empty["found"] != false {
		t.Fatalf("expected no hit before any new mail, got %v", empty)
	}

	// A site sends a verification mail with a code and a link.
	appendInboxMsg(t, host, port, "Verify your email",
		"Your verification code is 482913. Verify at https://site.test/verify?token=abc123")

	otp := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/otp?after=%d&q=verification", token, after), nil, "")
	if otp["found"] != true || otp["otp"] != "482913" {
		t.Fatalf("otp extraction failed: %v", otp)
	}
	links := otp["links"].([]any)
	if len(links) != 1 || links[0] != "https://site.test/verify?token=abc123" {
		t.Fatalf("link extraction failed: %v", otp["links"])
	}
	hitMsg := otp["message"].(map[string]any)
	if hitMsg["subject"] != "Verify your email" {
		t.Fatalf("unexpected hit message: %v", hitMsg)
	}
	newUID := int(hitMsg["uid"].(float64))

	// Keyword filter on the list endpoint sees the same mail.
	found := anon.mustOK("GET", "/api/public/session/"+token+"/messages?q=verification", nil, "")
	if found["total"].(float64) != 1 {
		t.Fatalf("expected 1 keyword hit, got %v", found)
	}
	// and detail carries otp/links too.
	detail := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/message/%d", token, newUID), nil, "")
	dmsg := detail["message"].(map[string]any)
	if dmsg["otp"] != "482913" || len(dmsg["links"].([]any)) != 1 {
		t.Fatalf("detail enrichment missing: %v", dmsg)
	}

	// wait: nothing new in 2s → timed_out:true.
	wait := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/wait?after=%d&timeout=2", token, newUID), nil, "")
	if wait["found"] != false || wait["timed_out"] != true {
		t.Fatalf("expected wait timeout, got %v", wait)
	}

	// wait: mail arrives 1.5s later → returns it with the fresh OTP.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		appendInboxMsg(t, host, port, "Login code", "554433 is your login code. Do not share it.")
	}()
	waited := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/wait?after=%d&q=code&timeout=12", token, newUID), nil, "")
	if waited["found"] != true || waited["otp"] != "554433" {
		t.Fatalf("wait did not return the new OTP: %v", waited)
	}

	// Unknown token → 404 on both new endpoints.
	if code, _ := anon.do("GET", "/api/public/session/nope/otp", nil, ""); code != 404 {
		t.Fatalf("expected 404 for unknown session otp, got %d", code)
	}
	if code, _ := anon.do("GET", "/api/public/session/nope/wait?timeout=1", nil, ""); code != 404 {
		t.Fatalf("expected 404 for unknown session wait, got %d", code)
	}
}

func TestAdminAccountsExport(t *testing.T) {
	a, _, port := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 1 {
		t.Fatalf("expected 1 valid, got %v", st)
	}
	exp := a.mustOK("GET", "/admin/accounts/export", nil, "")
	if exp["count"].(float64) != 1 {
		t.Fatalf("expected 1 exported account, got %v", exp)
	}
	want := "username@test.local|password|127.0.0.1:" + fmt.Sprintf("%d", port)
	if exp["text"].(string) != want {
		t.Fatalf("export text = %q, want %q", exp["text"], want)
	}
	// Filters apply: no invalid accounts stored, so status=invalid → 0 lines.
	exp = a.mustOK("GET", "/admin/accounts/export?status=invalid", nil, "")
	if exp["count"].(float64) != 0 || exp["text"].(string) != "" {
		t.Fatalf("expected empty export for status=invalid, got %v", exp)
	}
	// Search filter still returns the account.
	exp = a.mustOK("GET", "/admin/accounts/export?q=username", nil, "")
	if exp["count"].(float64) != 1 {
		t.Fatalf("expected search hit, got %v", exp)
	}
	// Anonymous access rejected.
	code, _ := (&app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Timeout: 10 * time.Second}}).do("GET", "/admin/accounts/export", nil, "")
	if code != 401 {
		t.Fatalf("expected 401 for anonymous export, got %d", code)
	}
}

func TestAdminDeleteAccounts(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
	}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 2 {
		t.Fatalf("expected 2 valid, got %v", st)
	}

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	sess := anon.mustOK("POST", "/api/public/session", nil, "")
	claimedEmail, claimedTok := sess["email"].(string), sess["token"].(string)

	accs := a.mustOK("GET", "/admin/accounts?per_page=50", nil, "")
	if accs["total"].(float64) != 2 {
		t.Fatalf("expected 2 accounts, got %v", accs["total"])
	}
	idByEmail := map[string]int{}
	for _, raw := range accs["accounts"].([]any) {
		m := raw.(map[string]any)
		idByEmail[m["email"].(string)] = int(m["id"].(float64))
	}

	// Delete one account → its public session dies with it.
	del := a.mustOK("DELETE", fmt.Sprintf("/admin/accounts/%d", idByEmail[claimedEmail]), nil, "")
	if del["deleted"].(float64) != 1 {
		t.Fatalf("expected 1 deleted, got %v", del)
	}
	if code, _ := anon.do("GET", "/api/public/session/"+claimedTok+"/messages", nil, ""); code != 404 {
		t.Fatalf("expected 404 for session of deleted account, got %d", code)
	}
	if got := a.mustOK("GET", "/admin/accounts", nil, ""); got["total"].(float64) != 1 {
		t.Fatalf("expected 1 account left, got %v", got["total"])
	}
	// Deleting an unknown id → 404.
	if code, _ := a.do("DELETE", "/admin/accounts/99999", nil, ""); code != 404 {
		t.Fatalf("expected 404 for unknown account, got %d", code)
	}

	// Filtered delete: q= matches the remaining account only.
	remaining := testEmail
	if claimedEmail == testEmail {
		remaining = testEmail2
	}
	if code, _ := a.do("DELETE", "/admin/accounts?q="+remaining, nil, ""); code != 400 {
		t.Fatalf("filtered bulk delete without confirm should be rejected, got %d", code)
	}
	filtered := a.mustOK("DELETE", "/admin/accounts?confirm=yes&q="+remaining, nil, "")
	if filtered["deleted"].(float64) != 1 {
		t.Fatalf("expected filtered delete of 1, got %v", filtered)
	}
	if got := a.mustOK("GET", "/admin/accounts/export", nil, ""); got["count"].(float64) != 0 {
		t.Fatalf("expected empty export after deletes, got %v", got)
	}

	// Re-check to repopulate, then delete all (no filter).
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
	}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 2 {
		t.Fatalf("expected 2 valid after re-check, got %v", st)
	}
	if code, _ := a.do("DELETE", "/admin/accounts", nil, ""); code != 400 {
		t.Fatalf("unfiltered bulk delete without confirm=DELETE should be rejected, got %d", code)
	}
	all := a.mustOK("DELETE", "/admin/accounts?confirm=DELETE", nil, "")
	if all["deleted"].(float64) != 2 {
		t.Fatalf("expected delete-all of 2, got %v", all)
	}
	if got := a.mustOK("GET", "/admin/accounts", nil, ""); got["total"].(float64) != 0 {
		t.Fatalf("expected 0 accounts after delete all, got %v", got["total"])
	}
	// Anonymous delete rejected.
	code, _ := anon.do("DELETE", "/admin/accounts", nil, "")
	if code != 401 {
		t.Fatalf("expected 401 for anonymous delete, got %d", code)
	}
}

func TestAutoPublishAndBulkPublish(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")

	// Auto-publish off → freshly checked valid accounts stay unpublished.
	a.mustOK("PATCH", "/admin/settings", map[string]any{"auto_publish": false}, "")
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
	}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 2 {
		t.Fatalf("expected 2 valid, got %v", st)
	}
	accs := a.mustOK("GET", "/admin/accounts", nil, "")
	for _, raw := range accs["accounts"].([]any) {
		if raw.(map[string]any)["is_public"] != false {
			t.Fatalf("expected unpublished account, got %v", raw)
		}
	}
	if pub := a.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["total"].(float64) != 0 {
		t.Fatalf("expected empty pool with auto_publish off, got %v", pub)
	}

	// Publish all (filtered: only unpublished ones).
	upd := a.mustOK("PATCH", "/admin/accounts?public=0", map[string]any{"is_public": true}, "")
	if upd["updated"].(float64) != 2 || upd["is_public"] != true {
		t.Fatalf("bulk publish failed: %v", upd)
	}
	if pub := a.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["total"].(float64) != 2 || pub["available"].(float64) != 2 {
		t.Fatalf("expected 2 public after bulk publish, got %v", pub)
	}
	// Unpublish all (no filter = every account).
	upd = a.mustOK("PATCH", "/admin/accounts", map[string]any{"is_public": false}, "")
	if upd["updated"].(float64) != 2 {
		t.Fatalf("bulk unpublish failed: %v", upd)
	}
	if pub := a.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["total"].(float64) != 0 {
		t.Fatalf("expected 0 public after bulk unpublish, got %v", pub)
	}
	// Missing is_public → 400.
	if code, _ := a.do("PATCH", "/admin/accounts", map[string]any{}, ""); code != 400 {
		t.Fatalf("expected 400 without is_public, got %d", code)
	}

	// Auto-publish back on → new valid results are public straight away.
	a.mustOK("PATCH", "/admin/settings", map[string]any{"auto_publish": true}, "")
	a.mustOK("DELETE", "/admin/accounts?confirm=DELETE", nil, "")
	a.mustOK("POST", "/start_check", map[string]string{"combo": testEmail + ":" + testPass}, "")
	if st := a.waitIdle(20 * time.Second); st["valid_count"].(float64) != 1 {
		t.Fatalf("expected 1 valid, got %v", st)
	}
	accs = a.mustOK("GET", "/admin/accounts", nil, "")
	if accs["total"].(float64) != 1 || accs["accounts"].([]any)[0].(map[string]any)["is_public"] != true {
		t.Fatalf("expected auto-published account after re-enable, got %v", accs)
	}

	// Anonymous cannot bulk publish.
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Timeout: 10 * time.Second}}
	if code, _ := anon.do("PATCH", "/admin/accounts", map[string]any{"is_public": true}, ""); code != 401 {
		t.Fatalf("expected 401 for anonymous bulk patch, got %d", code)
	}
}

func TestCheckerSaveOptions(t *testing.T) {
	a, _, _ := newApp(t)
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	run := func(keywords string, saveWithKeyword, saveNoKeyword bool) map[string]any {
		body := map[string]any{
			"combo":             testEmail + ":" + testPass + "\n" + testEmail2 + ":" + testPass2,
			"keywords":          keywords,
			"save_with_keyword": saveWithKeyword,
			"save_no_keyword":   saveNoKeyword,
		}
		a.mustOK("POST", "/start_check", body, "")
		return a.waitIdle(20 * time.Second)
	}
	rows := func(st map[string]any) []map[string]any {
		out := make([]map[string]any, 0)
		for _, raw := range st["valid_emails"].([]any) {
			out = append(out, raw.(map[string]any))
		}
		return out
	}

	// Keyword matches: save with keyword on, no-keyword off → stored.
	st := run("invoice", true, false)
	if st["valid_count"].(float64) != 2 || st["valid_with_keyword"].(float64) != 2 {
		t.Fatalf("expected 2 keyword matches, got %v", st)
	}
	for _, r := range rows(st) {
		if r["saved"] != true || r["id"].(float64) <= 0 {
			t.Fatalf("keyword result should be saved: %v", r)
		}
	}
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 2 {
		t.Fatalf("expected 2 stored keyword accounts, got %v", accs)
	}

	// No keyword matches + save no-keyword off → valid rows shown but not stored.
	a.mustOK("DELETE", "/admin/accounts?confirm=DELETE", nil, "")
	st = run("zzz-no-match", true, false)
	if st["valid_no_keyword"].(float64) != 2 {
		t.Fatalf("expected 2 valid no-keyword rows, got %v", st)
	}
	if got := rows(st); len(got) != 2 {
		t.Fatalf("expected 2 live valid rows, got %v", got)
	} else {
		for _, r := range got {
			if r["saved"] != false || r["id"].(float64) != 0 {
				t.Fatalf("no-keyword result must not be saved: %v", r)
			}
		}
	}
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 0 {
		t.Fatalf("expected 0 stored accounts, got %v", accs)
	}

	// No keyword matches + save no-keyword on → stored.
	st = run("zzz-no-match", false, true)
	if st["valid_no_keyword"].(float64) != 2 {
		t.Fatalf("expected 2 valid no-keyword rows, got %v", st)
	}
	for _, r := range rows(st) {
		if r["saved"] != true || r["id"].(float64) <= 0 {
			t.Fatalf("no-keyword result should be saved: %v", r)
		}
	}
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 2 {
		t.Fatalf("expected 2 stored no-keyword accounts, got %v", accs)
	}

	// Keyword matches + save with-keyword off → not stored even though matched.
	a.mustOK("DELETE", "/admin/accounts?confirm=DELETE", nil, "")
	st = run("invoice", false, true)
	if st["valid_with_keyword"].(float64) != 2 {
		t.Fatalf("expected 2 keyword matches, got %v", st)
	}
	for _, r := range rows(st) {
		if r["saved"] != false || r["id"].(float64) != 0 {
			t.Fatalf("keyword result should be skipped: %v", r)
		}
	}
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 0 {
		t.Fatalf("expected 0 stored accounts, got %v", accs)
	}

	// Omitted save flags keep the old behavior (save both kinds).
	a.mustOK("POST", "/start_check", map[string]string{
		"combo": testEmail + ":" + testPass, "keywords": "invoice",
	}, "")
	st = a.waitIdle(20 * time.Second)
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 1 {
		t.Fatalf("omitted save flags should still store valid accounts, got %v", accs)
	}
	_ = st

	// Empty inbox (0 messages) is never saved, even with every save option on.
	a.mustOK("DELETE", "/admin/accounts?confirm=DELETE", nil, "")
	a.mustOK("POST", "/start_check", map[string]any{
		"combo":             testEmail3 + ":" + testPass3,
		"save_with_keyword": true,
		"save_no_keyword":   true,
	}, "")
	st = a.waitIdle(20 * time.Second)
	if st["valid_count"].(float64) != 1 {
		t.Fatalf("expected 1 valid empty-inbox result, got %v", st)
	}
	for _, r := range rows(st) {
		if r["message_count"].(float64) != 0 {
			t.Fatalf("expected empty inbox, got %v", r)
		}
		if r["saved"] != false || r["id"].(float64) != 0 {
			t.Fatalf("empty-inbox result must not be saved: %v", r)
		}
	}
	if accs := a.mustOK("GET", "/admin/accounts", nil, ""); accs["total"].(float64) != 0 {
		t.Fatalf("expected 0 stored accounts for empty inbox, got %v", accs)
	}
}

func TestFreeMailAccessKeyGate(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email string, public bool) *store.Account {
		acc := &store.Account{
			Email: email, Password: testPass, Server: net.JoinHostPort(host, strconv.Itoa(port)),
			Host: host, Port: port, Status: "valid", IsPublic: public,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
		got, err := a.store.GetAccountByEmail(email)
		if err != nil || got == nil {
			t.Fatalf("load seeded %q: %v", email, err)
		}
		return got
	}
	for _, email := range []string{
		"key1@test.local", "key2@test.local", "key3@test.local", "key4@test.local", "key5@test.local",
		"key6@test.local", "key7@test.local", "key8@test.local", "key9@test.local", "key10@test.local",
	} {
		seed(email, true)
	}
	linkAcc := seed("admin-link@test.local", false)

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr,
		client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}

	// Gate is off by default: claim works without a key, and an active session
	// can be opened without one.
	if pub := anon.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["require_key"] != false {
		t.Fatalf("expected require_key=false by default, got %v", pub)
	}
	if st := anon.mustOK("GET", "/api/public/stats", nil, ""); st["require_key"] != false {
		t.Fatalf("expected stats require_key=false by default, got %v", st)
	}
	s := anon.mustOK("POST", "/api/public/session", nil, "")
	anon.mustOK("GET", "/api/public/session/"+s["token"].(string), nil, "")
	anon.mustOK("POST", "/api/public/session/"+s["token"].(string)+"/release", map[string]any{"permanent": false}, "")

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")

	// The legacy single-key settings fields are gone; the gate cannot be
	// enabled without at least one active key.
	if code, _ := a.do("PATCH", "/admin/settings", map[string]any{"public_require_key": true}, ""); code != 400 {
		t.Fatalf("expected 400 enabling gate without key, got %d", code)
	}
	if code, _ := a.do("PATCH", "/admin/settings", map[string]any{"public_access_key": "super-secret-key-123"}, ""); code != 400 {
		t.Fatalf("expected 400 for removed public_access_key settings field, got %d", code)
	}
	if code, _ := a.do("PATCH", "/admin/settings", map[string]any{"public_access_key_ttl_minutes": 60}, ""); code != 400 {
		t.Fatalf("expected 400 for removed public_access_key_ttl_minutes field, got %d", code)
	}
	for _, body := range []map[string]any{
		{"key": "short"},
		{"ttl_minutes": -1},
		{"ttl_minutes": publicAccessKeyMaxTTLMinutes + 1},
		{"name": strings.Repeat("n", publicAccessKeyMaxNameLen+1)},
	} {
		if code, _ := a.do("POST", "/admin/keys", body, ""); code != 400 {
			t.Fatalf("expected 400 for create body %v, got %d", body, code)
		}
	}

	// Server-generated key works, is returned once, and the list never exposes
	// the plaintext or its hash.
	created1 := a.mustOK("POST", "/admin/keys", map[string]any{"name": "bot-a", "ttl_minutes": 60}, "")
	key1, _ := created1["key"].(string)
	if len(key1) < publicAccessKeyMinLen {
		t.Fatalf("expected generated key of at least %d chars, got %q", publicAccessKeyMinLen, key1)
	}
	item1, _ := created1["item"].(map[string]any)
	if item1 == nil || item1["name"] != "bot-a" || item1["expires_at"] == nil || item1["expired"] != false {
		t.Fatalf("unexpected created key metadata: %v", created1)
	}
	list1 := a.mustOK("GET", "/admin/keys", nil, "")
	if list1["active"] != float64(1) || list1["total"] != float64(1) {
		t.Fatalf("expected one active key, got %v", list1)
	}
	dump := fmt.Sprint(list1)
	if strings.Contains(dump, key1) || strings.Contains(dump, hashPublicAccessKey(key1)) || strings.Contains(dump, "hash") {
		t.Fatalf("key list leaked plaintext/hash: %v", list1)
	}

	// Adding another key keeps the first one active.
	key2 := "second-secret-key-456"
	created2 := a.mustOK("POST", "/admin/keys", map[string]any{"name": "web", "key": key2}, "")
	if created2["key"] != key2 {
		t.Fatalf("expected custom key echoed once, got %v", created2)
	}
	if code, _ := a.do("POST", "/admin/keys", map[string]any{"key": key2}, ""); code != 400 {
		t.Fatalf("expected 400 for duplicate key, got %d", code)
	}
	list2 := a.mustOK("GET", "/admin/keys", nil, "")
	if list2["active"] != float64(2) || list2["total"] != float64(2) {
		t.Fatalf("expected two active keys after adding the second, got %v", list2)
	}
	var id1, id2 int64
	for _, raw := range list2["keys"].([]any) {
		k := raw.(map[string]any)
		switch k["name"] {
		case "bot-a":
			id1 = int64(k["id"].(float64))
		case "web":
			id2 = int64(k["id"].(float64))
		}
	}
	if id1 == 0 || id2 == 0 {
		t.Fatalf("missing key ids in list: %v", list2)
	}

	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_require_key": true}, "")
	if pub := anon.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["require_key"] != true {
		t.Fatalf("expected require_key=true, got %v", pub)
	}
	if st := anon.mustOK("GET", "/api/public/stats", nil, ""); st["require_key"] != true {
		t.Fatalf("expected stats require_key=true, got %v", st)
	}

	claimHeader := func(accessKey string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest("POST", anon.srv.URL+"/api/public/session", strings.NewReader("{}"))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Access-Key", accessKey)
		resp, err := anon.client.Do(req)
		if err != nil {
			t.Fatalf("claim with header: %v", err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// Missing, wrong header and wrong body keys are rejected with 401.
	if code, out := anon.do("POST", "/api/public/session", nil, ""); code != 401 || out["error"] != "Access key required" {
		t.Fatalf("expected 401 access key required, got %d %v", code, out)
	}
	if code, _ := claimHeader("wrong-key"); code != 401 {
		t.Fatalf("expected 401 for wrong header key, got %d", code)
	}
	if code, _ := anon.do("POST", "/api/public/session", map[string]string{"key": "wrong-key"}, ""); code != 401 {
		t.Fatalf("expected 401 for wrong body key, got %d", code)
	}

	// Both keys work simultaneously: key1 via header, key2 via JSON body.
	code, out := claimHeader(key1)
	if code != 200 || out["token"] == nil {
		t.Fatalf("expected claim with key1 header, got %d %v", code, out)
	}
	keepToken1 := out["token"].(string)
	s2 := anon.mustOK("POST", "/api/public/session", map[string]string{"key": key2}, "")
	keepToken2 := s2["token"].(string)

	// Active sessions keep working without the key.
	anon.mustOK("GET", "/api/public/session/"+keepToken1, nil, "")
	anon.mustOK("GET", "/api/public/session/"+keepToken2, nil, "")
	anon.mustOK("POST", "/api/public/session/"+keepToken1+"/release", map[string]any{"permanent": false}, "")

	// Admin access links are not blocked by the free-mail key gate.
	link, err := a.store.CreateAdminLink(linkAcc.ID, 30*time.Minute, false)
	if err != nil || link == nil {
		t.Fatalf("create admin link: %v", err)
	}
	anon.mustOK("GET", "/api/public/session/"+link.Token, nil, "")

	// Revoking key1 invalidates only key1; key2 and existing sessions survive.
	if rev := a.mustOK("DELETE", fmt.Sprintf("/admin/keys/%d", id1), nil, ""); rev["revoked"] != true {
		t.Fatalf("expected revoked=true, got %v", rev)
	}
	if code, _ := claimHeader(key1); code != 401 {
		t.Fatalf("expected revoked key1 to be rejected, got %d", code)
	}
	anon.mustOK("GET", "/api/public/session/"+keepToken2, nil, "")
	s3 := anon.mustOK("POST", "/api/public/session", map[string]string{"key": key2}, "")
	anon.mustOK("POST", "/api/public/session/"+s3["token"].(string)+"/release", map[string]any{"permanent": false}, "")

	// Expired keys are rejected as expired; listing purges the key row only.
	expKey := "expiring-secret-key-789"
	if _, err := a.store.CreateAccessKey("old", hashPublicAccessKey(expKey), time.Now().UTC().Add(-time.Minute), true); err != nil {
		t.Fatalf("seed expired key: %v", err)
	}
	if code, out := anon.do("POST", "/api/public/session", map[string]string{"key": expKey}, ""); code != 401 || out["error"] != "Access key expired" {
		t.Fatalf("expected 401 access key expired, got %d %v", code, out)
	}
	afterExp := a.mustOK("GET", "/admin/keys", nil, "")
	if afterExp["active"] != float64(1) || afterExp["total"] != float64(1) {
		t.Fatalf("expected expired key purged on list, got %v", afterExp)
	}
	// Purging erased the key row only: the existing session is still valid.
	anon.mustOK("GET", "/api/public/session/"+keepToken2, nil, "")

	// The last active key cannot be revoked while the gate requires a key.
	if code, _ := a.do("DELETE", fmt.Sprintf("/admin/keys/%d", id2), nil, ""); code != 400 {
		t.Fatalf("expected 400 revoking last active key while require-key is on, got %d", code)
	}
	if code, _ := a.do("DELETE", "/admin/keys/999999", nil, ""); code != 404 {
		t.Fatalf("expected 404 revoking unknown key, got %d", code)
	}
	// Turning the gate off allows revoking the last key and keyless claims.
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_require_key": false}, "")
	if rev := a.mustOK("DELETE", fmt.Sprintf("/admin/keys/%d", id2), nil, ""); rev["revoked"] != true {
		t.Fatalf("expected revoke last key with gate off, got %v", rev)
	}
	anon.mustOK("GET", "/api/public/session/"+keepToken2, nil, "")
	anon.mustOK("POST", "/api/public/session/"+keepToken2+"/release", map[string]any{"permanent": false}, "")
	if pub := anon.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["require_key"] != false {
		t.Fatalf("expected require_key=false after disabling, got %v", pub)
	}
	s4 := anon.mustOK("POST", "/api/public/session", nil, "")
	_ = s4
	// With no active key left, the gate cannot be re-enabled.
	if code, _ := a.do("PATCH", "/admin/settings", map[string]any{"public_require_key": true}, ""); code != 400 {
		t.Fatalf("expected 400 enabling gate with zero keys, got %d", code)
	}
	// A fresh key without TTL never expires and enables the gate again.
	fresh := a.mustOK("POST", "/admin/keys", map[string]any{"name": "fresh"}, "")
	freshKey, _ := fresh["key"].(string)
	if it, _ := fresh["item"].(map[string]any); it == nil || it["expires_at"] != nil {
		t.Fatalf("expected no expiry for fresh key, got %v", fresh)
	}
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_require_key": true}, "")
	sFresh := anon.mustOK("POST", "/api/public/session", map[string]string{"key": freshKey}, "")
	anon.mustOK("POST", "/api/public/session/"+sFresh["token"].(string)+"/release", map[string]any{"permanent": false}, "")
}

func TestLegacyAccessKeyMigration(t *testing.T) {
	legacyKey := "legacy-super-secret-key"
	legacyHash := hashPublicAccessKey(legacyKey)

	path := filepath.Join(t.TempDir(), "legacy.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	if err := st.SetSetting("public_access_key_hash", legacyHash); err != nil {
		t.Fatalf("set legacy hash: %v", err)
	}
	if err := st.SetSetting("public_access_key_expires_at", time.Now().UTC().Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("set legacy expiry: %v", err)
	}
	if err := st.SetSetting("public_require_key", "true"); err != nil {
		t.Fatalf("set require_key: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close legacy store: %v", err)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatalf("reopen legacy store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	keys, err := st.ListAccessKeys()
	if err != nil {
		t.Fatalf("list migrated keys: %v", err)
	}
	if len(keys) != 1 || keys[0].Hash != legacyHash || keys[0].Name != "migrated" || keys[0].ExpiresAt == "" {
		t.Fatalf("expected legacy key migrated with expiry, got %+v", keys)
	}
	for _, legacySetting := range []string{"public_access_key_hash", "public_access_key_expires_at"} {
		if _, present, err := st.GetSetting(legacySetting); err != nil || present {
			t.Fatalf("legacy setting %s must be removed after migration (present=%v err=%v)", legacySetting, present, err)
		}
	}

	// The migrated key is accepted by the live gate.
	if _, err := st.UpsertAccount(&store.Account{
		Email: "migrated@test.local", Password: "x", Server: "127.0.0.1:1",
		Host: "127.0.0.1", Port: 1, Status: "valid", IsPublic: true,
	}); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	mgr := checkrun.New(st)
	mgr.Pace = 0
	srv := New(st, mgr, Env{DefaultDailyQuota: 1000, DBPath: "test.db"})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	req, err := http.NewRequest("POST", ts.URL+"/api/public/session", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Access-Key", legacyKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("claim with migrated key: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || out["token"] == nil {
		t.Fatalf("expected migrated key claim to succeed, got %d %v", resp.StatusCode, out)
	}

	// An expired legacy key is migrated and purged immediately.
	path2 := filepath.Join(t.TempDir(), "legacy-expired.db")
	st2, err := store.Open(path2)
	if err != nil {
		t.Fatalf("open legacy-expired store: %v", err)
	}
	if err := st2.SetSetting("public_access_key_hash", legacyHash); err != nil {
		t.Fatalf("set legacy hash: %v", err)
	}
	if err := st2.SetSetting("public_access_key_expires_at", time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatalf("set past legacy expiry: %v", err)
	}
	st2.Close()
	st2, err = store.Open(path2)
	if err != nil {
		t.Fatalf("reopen legacy-expired store: %v", err)
	}
	t.Cleanup(func() { st2.Close() })
	if expiredKeys, err := st2.ListAccessKeys(); err != nil || len(expiredKeys) != 0 {
		t.Fatalf("expected expired legacy key purged at startup, got %+v err=%v", expiredKeys, err)
	}
}

func TestFreeMailAccessKeyRateLimit(t *testing.T) {
	a, host, port := newApp(t)
	if _, err := a.store.UpsertAccount(&store.Account{
		Email: "rate-limit@test.local", Password: testPass,
		Server: net.JoinHostPort(host, strconv.Itoa(port)),
		Host:   host, Port: port, Status: "valid", IsPublic: true,
	}); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	key := "rate-limit-secret-key"
	a.mustOK("POST", "/admin/keys", map[string]any{"key": key}, "")
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_require_key": true}, "")

	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr,
		client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	for i := range publicAccessKeyFailPerMin {
		if code, _ := anon.do("POST", "/api/public/session", map[string]string{"key": "wrong-key"}, ""); code != 401 {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, code)
		}
	}
	if code, _ := anon.do("POST", "/api/public/session", map[string]string{"key": "wrong-key"}, ""); code != 429 {
		t.Fatalf("expected 429 after invalid key attempts, got %d", code)
	}
	// A valid key is still accepted after failed attempts.
	s := anon.mustOK("POST", "/api/public/session", map[string]string{"key": key}, "")
	if s["token"] == nil {
		t.Fatalf("expected valid key claim, got %v", s)
	}
}

func TestBulkPublishSkipsUsedAndInUseAccounts(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email, status string) *store.Account {
		acc := &store.Account{
			Email: email, Password: testPass, Server: net.JoinHostPort(host, strconv.Itoa(port)),
			Host: host, Port: port, Status: status,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
		got, err := a.store.GetAccountByEmail(email)
		if err != nil || got == nil {
			t.Fatalf("load seeded %q: %v", email, err)
		}
		return got
	}
	seed("unused@test.local", "valid")
	used := seed("used@test.local", "valid")
	inUse := seed("inuse@test.local", "valid")
	seed("invalid@test.local", "invalid")

	// Admin access links mark the mailbox as used. Releasing one unlocks the
	// account but keeps it used; leaving one active keeps it in use.
	l1, err := a.store.CreateAdminLink(used.ID, 30*time.Minute, false)
	if err != nil {
		t.Fatalf("create released admin link: %v", err)
	}
	if _, err := a.store.ReleaseMailSession(l1.Token, false); err != nil {
		t.Fatalf("release admin link: %v", err)
	}
	if _, err := a.store.CreateAdminLink(inUse.ID, 30*time.Minute, false); err != nil {
		t.Fatalf("create active admin link: %v", err)
	}
	for _, id := range []int64{used.ID, inUse.ID} {
		got, err := a.store.GetAccountByID(id)
		if err != nil || got == nil || got.UseCount == 0 {
			t.Fatalf("admin-linked account %d should be marked used, got %+v (%v)", id, got, err)
		}
	}

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	res := a.mustOK("PATCH", "/admin/accounts", map[string]any{"is_public": true}, "")
	if res["updated"].(float64) != 1 || res["skipped"].(float64) != 3 {
		t.Fatalf("expected 1 published and 3 skipped, got %v", res)
	}
	accs := a.mustOK("GET", "/admin/accounts?per_page=50", nil, "")
	pubByEmail := map[string]bool{}
	for _, raw := range accs["accounts"].([]any) {
		m := raw.(map[string]any)
		pubByEmail[m["email"].(string)] = m["is_public"].(bool)
	}
	if !pubByEmail["unused@test.local"] || pubByEmail["used@test.local"] || pubByEmail["inuse@test.local"] || pubByEmail["invalid@test.local"] {
		t.Fatalf("unexpected publish flags: %v", pubByEmail)
	}
	if pub := a.mustOK("GET", "/api/public/mailboxes", nil, ""); pub["total"].(float64) != 1 || pub["available"].(float64) != 1 {
		t.Fatalf("pool should only contain the unused account, got %v", pub)
	}

	// Even after an admin link ends, Publish all must not pick that mailbox up.
	expiring := seed("expiring@test.local", "valid")
	if _, err := a.store.CreateAdminLink(expiring.ID, time.Millisecond, false); err != nil {
		t.Fatalf("create short admin link: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if err := a.store.CleanupMailSessions(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	expiringNow, err := a.store.GetAccountByID(expiring.ID)
	if err != nil || expiringNow == nil || expiringNow.InUse || expiringNow.UseCount == 0 {
		t.Fatalf("expired admin-linked account should stay used + unlocked: %+v (%v)", expiringNow, err)
	}
	res = a.mustOK("PATCH", "/admin/accounts?public=0", map[string]any{"is_public": true}, "")
	if res["updated"].(float64) != 0 || res["skipped"].(float64) != 4 {
		t.Fatalf("used/in-use/invalid rows must stay skipped, got %v", res)
	}
	if got, err := a.store.GetAccountByID(expiring.ID); err != nil || got == nil || got.IsPublic {
		t.Fatalf("expired admin-linked account must remain unpublished: %+v (%v)", got, err)
	}
}

func TestAdminPathCustom(t *testing.T) {
	a, _, _ := newAppEnv(t, Env{DefaultDailyQuota: 1000, DBPath: "test.db", AdminPath: "/panel-secret"})

	// The default path must be gone when ADMIN_PATH is custom.
	if code, _ := a.do("GET", "/admin", nil, ""); code != 404 {
		t.Fatalf("expected 404 for /admin with custom ADMIN_PATH, got %d", code)
	}
	// Custom path serves the SPA and injects the admin route for the client router.
	resp, err := a.client.Get(a.srv.URL + "/panel-secret")
	if err != nil {
		t.Fatalf("GET custom admin page: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Contains(body, []byte(`window.__ADMIN_PATH__="/panel-secret"`)) {
		t.Fatalf("custom admin page missing injected path (status %d)", resp.StatusCode)
	}

	// API endpoints keep living under /admin/*.
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("GET", "/admin/stats", nil, "")

	// Unsafe or conflicting ADMIN_PATH values fall back to /admin.
	for _, in := range []string{"", "/api", "/api/x", "/docs", "/static/x", "/healthz", "/a b", "/x//y", "//"} {
		if got := normalizeAdminPath(in); got != "/admin" {
			t.Fatalf("normalizeAdminPath(%q) = %q, want /admin", in, got)
		}
	}
	if got := normalizeAdminPath("panel-9x/"); got != "/panel-9x" {
		t.Fatalf("normalizeAdminPath(%q) = %q, want /panel-9x", "panel-9x/", got)
	}
}

func TestLoginRateLimit(t *testing.T) {
	a, _, _ := newApp(t)
	for i := 0; i < 5; i++ {
		if code, out := a.do("POST", "/auth/login", map[string]string{"username": adminUser, "password": "wrong-pass"}, ""); code != 401 {
			t.Fatalf("attempt %d: expected 401, got %d: %v", i+1, code, out)
		}
	}
	// Even the right password is refused until the window clears.
	if code, out := a.do("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, ""); code != 429 {
		t.Fatalf("expected 429 after 5 failed attempts, got %d: %v", code, out)
	}
}

func TestLoginCookieSecure(t *testing.T) {
	a, _, _ := newApp(t)
	body := `{"username":"` + adminUser + `","password":"` + adminPass + `"}`

	// Over HTTPS (tunnel sets X-Forwarded-Proto) the cookie must carry Secure.
	req, _ := http.NewRequest("POST", a.srv.URL+"/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("https login: %v", err)
	}
	resp.Body.Close()
	var got *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			got = c
		}
	}
	if got == nil || !got.Secure || !got.HttpOnly || got.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected Secure+HttpOnly+Lax cookie over https, got %+v", got)
	}

	// Plain HTTP (local dev) must not set Secure, otherwise the cookie never sticks.
	req2, _ := http.NewRequest("POST", a.srv.URL+"/auth/login", strings.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := (&http.Client{Timeout: 10 * time.Second}).Do(req2)
	if err != nil {
		t.Fatalf("http login: %v", err)
	}
	resp2.Body.Close()
	for _, c := range resp2.Cookies() {
		if c.Name == sessionCookie && c.Secure {
			t.Fatalf("plain http login must not set Secure cookie")
		}
	}
}

func TestConcurrentClaimsAreExclusive(t *testing.T) {
	a, host, port := newApp(t)

	// Seed 8 public valid mailboxes directly (checker not needed for claim logic).
	const poolSize = 8
	for i := 0; i < poolSize; i++ {
		acc := &store.Account{
			Email: fmt.Sprintf("seed%d@test.local", i), Password: testPass,
			Server: fmt.Sprintf("%s:%d", host, port), Host: host, Port: port,
			Status: "valid", IsPublic: true,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed account %d: %v", i, err)
		}
	}

	// 20 callers race for 8 mailboxes: every mailbox must go to exactly one caller.
	const callers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	emails := map[string]int{}
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			jar, _ := cookiejar.New(nil)
			cl := &http.Client{Jar: jar, Timeout: 30 * time.Second}
			req, _ := http.NewRequest("POST", a.srv.URL+"/api/public/session", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			resp, err := cl.Do(req)
			if err != nil {
				mu.Lock()
				codes[-1]++
				mu.Unlock()
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			var out struct {
				Email string `json:"email"`
				Error string `json:"error"`
			}
			_ = json.Unmarshal(raw, &out)
			mu.Lock()
			codes[resp.StatusCode]++
			if resp.StatusCode == 200 && out.Email != "" {
				emails[out.Email]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	if codes[-1] != 0 {
		t.Fatalf("transport errors during concurrent claims: %v", codes)
	}
	if codes[200] != poolSize || codes[503] != callers-poolSize {
		t.Fatalf("expected %d claims and %d pool-empty, got %v", poolSize, callers-poolSize, codes)
	}
	if len(emails) != poolSize {
		t.Fatalf("expected %d distinct emails, got %d: %v", poolSize, len(emails), emails)
	}
	for e, n := range emails {
		if n != 1 {
			t.Fatalf("mailbox %s handed out %d times", e, n)
		}
	}

	// Pool stats must show every mailbox leased.
	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	st := anon.mustOK("GET", "/api/public/stats", nil, "")
	pool := st["pool"].(map[string]any)
	if pool["total"].(float64) != poolSize || pool["available"].(float64) != 0 || pool["in_use"].(float64) != poolSize {
		t.Fatalf("expected %d total / 0 available / %d in use, got %v", poolSize, poolSize, pool)
	}
}

func TestPublicEventsStream(t *testing.T) {
	a, host, port := newApp(t)
	acc := &store.Account{Email: "evt@test.local", Password: testPass,
		Server: fmt.Sprintf("%s:%d", host, port), Host: host, Port: port, Status: "valid", IsPublic: true}
	if _, err := a.store.UpsertAccount(acc); err != nil {
		t.Fatalf("seed public account: %v", err)
	}

	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(a.srv.URL + "/api/public/events")
	if err != nil {
		t.Fatalf("open public events: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("bad events response: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	frames := make(chan map[string]any, 16)
	go func() {
		defer close(frames)
		buf := make([]byte, 2048)
		var acc string
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				acc += string(buf[:n])
				for {
					i := strings.Index(acc, "\n")
					if i < 0 {
						break
					}
					line := strings.TrimRight(acc[:i], "\r")
					acc = acc[i+1:]
					if strings.HasPrefix(line, "data: ") {
						var d map[string]any
						if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d) == nil {
							frames <- d
						}
					}
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	// First frame: the freshly seeded mailbox is available.
	select {
	case d, ok := <-frames:
		if !ok {
			t.Fatalf("stats stream closed before first frame")
		}
		pool := d["pool"].(map[string]any)
		if pool["available"].(float64) != 1 {
			t.Fatalf("expected available=1 in first frame, got %v", pool)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("no stats frame on connect")
	}

	// Another caller claims the mailbox: a stats frame must arrive with available=0.
	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	anon.mustOK("POST", "/api/public/session", nil, "")

	deadline := time.After(8 * time.Second)
	for {
		select {
		case d, ok := <-frames:
			if !ok {
				t.Fatalf("stats stream closed before claim update")
			}
			pool := d["pool"].(map[string]any)
			if pool["available"].(float64) == 0 && pool["in_use"].(float64) == 1 {
				return
			}
		case <-deadline:
			t.Fatalf("no stats frame after claim")
		}
	}
}

func TestDedupeAndTenMinuteTTL(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email string, public bool, msgs int) {
		acc := &store.Account{
			Email: email, Password: testPass, Server: fmt.Sprintf("%s:%d", host, port),
			Host: host, Port: port, Status: "valid", IsPublic: public, MessageCount: msgs,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
	}
	// Same address with different case/whitespace must update the existing row,
	// never insert a duplicate.
	seed("dup@test.local", true, 3)
	seed("DUP@test.local", true, 1)
	seed(" dup@test.local", true, 2)
	got, err := a.store.GetAccountByEmail("DUP@test.local")
	if err != nil || got == nil {
		t.Fatalf("load normalized account: %v (%v)", got, err)
	}
	if got.Email != "dup@test.local" || got.MessageCount != 2 || !got.IsPublic {
		t.Fatalf("expected one canonical account row, got %+v", got)
	}

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	list := a.mustOK("GET", "/admin/accounts?q=dup&per_page=10", nil, "")
	if list["total"].(float64) != 1 {
		t.Fatalf("expected 1 account after case/space variants, got %v", list)
	}
	res := a.mustOK("POST", "/admin/accounts/dedupe", map[string]any{}, "")
	if res["deleted"].(float64) != 0 {
		t.Fatalf("expected no duplicates to remove, got %v", res)
	}

	// Bulk publish on already-unique data updates the single row and reports 0 removed.
	seed("dup2@test.local", false, 1)
	seed("DUP2@test.local", false, 2)
	pub := a.mustOK("PATCH", "/admin/accounts?q=dup2", map[string]any{"is_public": true}, "")
	if pub["updated"].(float64) != 1 || pub["deduped"].(float64) != 0 {
		t.Fatalf("expected 1 updated with 0 duplicates, got %v", pub)
	}

	// Fresh installs default to a 10 minute public lease.
	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	s1 := anon.mustOK("POST", "/api/public/session", nil, "")
	exp := s1["expires_in"].(float64)
	if exp < 550 || exp > 600 {
		t.Fatalf("expected a 10 minute lease (<=600s left), got %v", exp)
	}
}

func TestPublicSessionTTLSetting(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email string) {
		acc := &store.Account{
			Email: email, Password: testPass, Server: net.JoinHostPort(host, strconv.Itoa(port)),
			Host: host, Port: port, Status: "valid", IsPublic: true,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
	}
	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}

	seed("ttl-default@test.local")
	s := anon.mustOK("POST", "/api/public/session", nil, "")
	if exp := s["expires_in"].(float64); exp < 550 || exp > 600 {
		t.Fatalf("expected default 10 minute lease, got %v", exp)
	}
	anon.mustOK("POST", "/api/public/session/"+s["token"].(string)+"/release", map[string]any{}, "")

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_session_minutes": 4320}, "")
	seed("ttl-3d@test.local")
	s3 := anon.mustOK("POST", "/api/public/session", nil, "")
	want3 := float64(3 * 24 * 3600)
	if exp := s3["expires_in"].(float64); exp < want3-10 || exp > want3 {
		t.Fatalf("expected 3 day lease, got %v", exp)
	}
	anon.mustOK("POST", "/api/public/session/"+s3["token"].(string)+"/release", map[string]any{}, "")

	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_session_minutes": 10080}, "")
	seed("ttl-7d@test.local")
	s7 := anon.mustOK("POST", "/api/public/session", nil, "")
	want7 := float64(7 * 24 * 3600)
	if exp := s7["expires_in"].(float64); exp < want7-10 || exp > want7 {
		t.Fatalf("expected 7 day lease, got %v", exp)
	}

	if code, _ := a.do("PATCH", "/admin/settings", map[string]any{"public_session_minutes": 43201}, ""); code != 400 {
		t.Fatalf("expected 400 above 30 day ceiling, got %d", code)
	}
}

func TestFreeMailMetaOnlySetting(t *testing.T) {
	a, host, port := newApp(t)
	appendRawInbox(t, host, port,
		"From: Meta <security@account.meta.com>\r\nTo: "+testEmail+"\r\n"+
			"Subject: Meta security code\r\nDate: Tue, 03 Jan 2026 10:00:00 +0000\r\n"+
			"Message-ID: <meta-free-1@account.meta.com>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
			"Your confirmation code is 112233.\r\n")
	acc := &store.Account{
		Email: testEmail, Password: testPass, Server: net.JoinHostPort(host, strconv.Itoa(port)),
		Host: host, Port: port, Status: "valid", IsPublic: true,
	}
	if _, err := a.store.UpsertAccount(acc); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_only_meta": true}, "")

	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	sess := anon.mustOK("POST", "/api/public/session", nil, "")
	if sess["only_meta"] != true {
		t.Fatalf("free-mail claim should follow public_only_meta: %v", sess)
	}
	tok := sess["token"].(string)
	info := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	if info["only_meta"] != true {
		t.Fatalf("public session info should expose only_meta=true: %v", info)
	}
	list := anon.mustOK("GET", "/api/public/session/"+tok+"/messages", nil, "")
	if total := list["total"].(float64); total != 1 {
		t.Fatalf("expected only the Meta message, got total=%v list=%v", total, list)
	}
	msgs := list["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["from_addr"] != "security@account.meta.com" {
		t.Fatalf("unexpected filtered messages: %v", msgs)
	}

	// Turning the global setting off applies immediately to the active public session.
	a.mustOK("PATCH", "/admin/settings", map[string]any{"public_only_meta": false}, "")
	info2 := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	if info2["only_meta"] != false {
		t.Fatalf("active public session should follow the toggled setting: %v", info2)
	}
	all := anon.mustOK("GET", "/api/public/session/"+tok+"/messages", nil, "")
	if total := all["total"].(float64); total < 2 {
		t.Fatalf("expected non-Meta messages after disabling filter, got %v", all)
	}
	foundNonMeta := false
	for _, raw := range all["messages"].([]any) {
		if raw.(map[string]any)["from_addr"] == "billing@shop.test" {
			foundNonMeta = true
		}
	}
	if !foundNonMeta {
		t.Fatalf("expected billing@shop.test to be visible after disabling filter, got %v", all)
	}
}

func TestAdminAccessLinkAndSingleUsePool(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email string) *store.Account {
		acc := &store.Account{
			Email: email, Password: testPass, Server: fmt.Sprintf("%s:%d", host, port),
			Host: host, Port: port, Status: "valid", IsPublic: true,
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
		got, err := a.store.GetAccountByEmail(email)
		if err != nil || got == nil {
			t.Fatalf("load seeded %q: %v", email, err)
		}
		return got
	}
	linkAcc := seed("link@test.local")
	seed("once@test.local")

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")

	// Admin generates an access link with a custom expiry (30 minutes).
	link := a.mustOK("POST", fmt.Sprintf("/admin/accounts/%d/link", linkAcc.ID), map[string]any{"minutes": 30}, "")
	tok, _ := link["token"].(string)
	if tok == "" || link["url"] != "/m/"+tok {
		t.Fatalf("unexpected link payload: %v", link)
	}
	if exp := link["expires_in"].(float64); exp < 30*60-10 || exp > 30*60 {
		t.Fatalf("expected ~1800s link expiry, got %v", exp)
	}

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}

	// The link token reads that mailbox through the public API.
	info := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	if info["email"] != "link@test.local" {
		t.Fatalf("link token opened wrong mailbox: %v", info)
	}

	// While linked, the public claim must not hand that mailbox out.
	s1 := anon.mustOK("POST", "/api/public/session", nil, "")
	if s1["email"] != "once@test.local" {
		t.Fatalf("expected the non-linked mailbox, got %v", s1["email"])
	}
	if code, _ := anon.do("POST", "/api/public/session", nil, ""); code != 503 {
		t.Fatalf("expected 503 with the other mailbox locked by the admin link, got %d", code)
	}

	// Ending an admin link unlocks the mailbox instead of deleting it.
	rel := anon.mustOK("POST", "/api/public/session/"+tok+"/release", map[string]any{"permanent": false}, "")
	if rel["deleted"] != false {
		t.Fatalf("admin link release must not delete the account: %v", rel)
	}
	if still, err := a.store.GetAccountByEmail("link@test.local"); err != nil || still == nil || still.InUse {
		t.Fatalf("expected link mailbox kept and unlocked, got %v (%v)", still, err)
	}

	// Public release deletes the mailbox for good (single-use pool).
	pubRel := anon.mustOK("POST", "/api/public/session/"+s1["token"].(string)+"/release", map[string]any{"permanent": false}, "")
	if pubRel["deleted"] != true {
		t.Fatalf("public release must delete the mailbox: %v", pubRel)
	}
	if gone, _ := a.store.GetAccountByEmail("once@test.local"); gone != nil {
		t.Fatalf("released public mailbox still in database: %v", gone)
	}

	// An expired public lease deletes its mailbox; an expired admin link keeps it.
	// Unpublish the link mailbox so the short claim below is deterministic.
	if err := a.store.SetAccountPublic(linkAcc.ID, false); err != nil {
		t.Fatalf("unpublish link mailbox: %v", err)
	}
	seed("expire-public@test.local")
	if _, _, err := a.store.ClaimAccount(1200*time.Millisecond, "test"); err != nil {
		t.Fatalf("short claim: %v", err)
	}
	linkAcc2 := seed("expire-admin@test.local")
	if _, err := a.store.CreateAdminLink(linkAcc2.ID, 1200*time.Millisecond, false); err != nil {
		t.Fatalf("short admin link: %v", err)
	}
	time.Sleep(2500 * time.Millisecond)
	if err := a.store.CleanupMailSessions(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if gone, _ := a.store.GetAccountByEmail("expire-public@test.local"); gone != nil {
		t.Fatalf("expired public lease must delete the mailbox, got %v", gone)
	}
	if kept, err := a.store.GetAccountByEmail("expire-admin@test.local"); err != nil || kept == nil || kept.InUse {
		t.Fatalf("expired admin link must keep + unlock the mailbox, got %v (%v)", kept, err)
	}
}

func TestAdminAccessLinksListAndRevoke(t *testing.T) {
	a, host, port := newApp(t)
	seed := func(email string) *store.Account {
		acc := &store.Account{
			Email: email, Password: testPass, Server: net.JoinHostPort(host, strconv.Itoa(port)),
			Host: host, Port: port, Status: "valid",
		}
		if _, err := a.store.UpsertAccount(acc); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
		got, err := a.store.GetAccountByEmail(email)
		if err != nil || got == nil {
			t.Fatalf("load seeded %q: %v", email, err)
		}
		return got
	}
	first := seed("links-one@test.local")
	second := seed("links-two@test.local")

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}
	if code, _ := anon.do("GET", "/admin/links", nil, ""); code != 401 {
		t.Fatalf("expected 401 for anonymous /admin/links, got %d", code)
	}

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")

	// Links created through the account row endpoint are listed in the admin dashboard.
	legacy := a.mustOK("POST", fmt.Sprintf("/admin/accounts/%d/link", first.ID), map[string]any{
		"minutes": 30, "only_meta": true,
	}, "")
	tok1, _ := legacy["token"].(string)
	list := a.mustOK("GET", "/admin/links", nil, "")
	if list["total"].(float64) != 1 {
		t.Fatalf("expected 1 active link, got %v", list)
	}
	only := list["links"].([]any)[0].(map[string]any)
	if only["token"] != tok1 || only["url"] != "/m/"+tok1 || only["email"] != "links-one@test.local" || only["only_meta"] != true {
		t.Fatalf("unexpected listed link: %v", only)
	}
	if exp := only["expires_in"].(float64); exp <= 0 {
		t.Fatalf("expected positive expires_in, got %v", only)
	}

	// The Links tab generates a new link from an account id.
	if code, _ := a.do("POST", "/admin/links", map[string]any{}, ""); code != 400 {
		t.Fatalf("expected 400 without account_id, got %d", code)
	}
	created := a.mustOK("POST", "/admin/links", map[string]any{"account_id": second.ID, "minutes": 60}, "")
	tok2, _ := created["token"].(string)
	if tok2 == "" || created["url"] != "/m/"+tok2 || created["email"] != "links-two@test.local" || created["only_meta"] != false {
		t.Fatalf("unexpected created link: %v", created)
	}
	if list = a.mustOK("GET", "/admin/links", nil, ""); list["total"].(float64) != 2 {
		t.Fatalf("expected 2 active links, got %v", list)
	}
	if code, _ := a.do("POST", "/admin/links", map[string]any{"account_id": first.ID}, ""); code != 409 {
		t.Fatalf("expected 409 for linked in-use account, got %d", code)
	}

	// Updating keeps the token and URL, changes expiry and Only Meta.
	updated := a.mustOK("PATCH", "/admin/links/"+tok2, map[string]any{
		"minutes": 120, "only_meta": true,
	}, "")
	if updated["token"] != tok2 || updated["url"] != "/m/"+tok2 || updated["email"] != "links-two@test.local" || updated["only_meta"] != true {
		t.Fatalf("unexpected updated link: %v", updated)
	}
	if exp := updated["expires_in"].(float64); exp < 120*60-10 || exp > 120*60 {
		t.Fatalf("expected ~7200s expiry after update, got %v", exp)
	}
	updatedAcc, err := a.store.GetAccountByEmail("links-two@test.local")
	if err != nil || updatedAcc == nil || !updatedAcc.InUse || updatedAcc.LeaseExpiresAt != updated["expires_at"] {
		t.Fatalf("updated link must keep mailbox leased with synced expiry, got %v (%v)", updatedAcc, err)
	}
	if info := anon.mustOK("GET", "/api/public/session/"+tok2, nil, ""); info["only_meta"] != true {
		t.Fatalf("updated link should expose only_meta=true, got %v", info)
	}
	// Partial update: only_meta alone must not move the expiry.
	partial := a.mustOK("PATCH", "/admin/links/"+tok2, map[string]any{"only_meta": false}, "")
	if partial["expires_at"] != updated["expires_at"] || partial["only_meta"] != false {
		t.Fatalf("partial update changed expiry or ignored only_meta: before=%v after=%v", updated, partial)
	}
	if list = a.mustOK("GET", "/admin/links", nil, ""); len(list["links"].([]any)) != 2 {
		t.Fatalf("expected 2 active links after update, got %v", list)
	}
	found := false
	for _, raw := range list["links"].([]any) {
		l := raw.(map[string]any)
		if l["token"] == tok2 {
			found = true
			if l["only_meta"] != false || l["expires_at"] != updated["expires_at"] {
				t.Fatalf("list not refreshed after update: %v", l)
			}
		}
	}
	if !found {
		t.Fatalf("updated link missing from /admin/links")
	}
	// Unknown tokens and empty updates fail without touching anything.
	if code, _ := a.do("PATCH", "/admin/links/does-not-exist", map[string]any{"minutes": 30}, ""); code != 404 {
		t.Fatalf("expected 404 updating unknown link, got %d", code)
	}
	if code, _ := a.do("PATCH", "/admin/links/"+tok2, map[string]any{}, ""); code != 400 {
		t.Fatalf("expected 400 updating without fields, got %d", code)
	}

	// Revoking kills the URL and unlocks the mailbox without deleting it.
	revoked := a.mustOK("DELETE", "/admin/links/"+tok1, nil, "")
	if revoked["revoked"] != true {
		t.Fatalf("unexpected revoke payload: %v", revoked)
	}
	if code, _ := anon.do("GET", "/api/public/session/"+tok1, nil, ""); code != 404 {
		t.Fatalf("revoked link must not resolve, got %d", code)
	}
	unlocked, err := a.store.GetAccountByEmail("links-one@test.local")
	if err != nil || unlocked == nil || unlocked.InUse {
		t.Fatalf("revoked link must keep and unlock its mailbox, got %v (%v)", unlocked, err)
	}
	if list = a.mustOK("GET", "/admin/links", nil, ""); list["total"].(float64) != 1 {
		t.Fatalf("expected 1 active link after revoke, got %v", list)
	}
	if code, _ := a.do("DELETE", "/admin/links/"+tok1, nil, ""); code != 404 {
		t.Fatalf("expected 404 revoking an already revoked link, got %d", code)
	}
}

func appendRawInbox(t *testing.T, host string, port int, raw string) {
	t.Helper()
	cl, err := client.DialWithDialerTLS(&net.Dialer{Timeout: 5 * time.Second},
		net.JoinHostPort(host, fmt.Sprintf("%d", port)), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial fake imap: %v", err)
	}
	defer cl.Logout()
	if err := cl.Login(testEmail, testPass); err != nil {
		t.Fatalf("fake login: %v", err)
	}
	if err := cl.Append("INBOX", nil, time.Now(), litBytes([]byte(raw))); err != nil {
		t.Fatalf("append fake mail: %v", err)
	}
}

func TestAdminAccessLinkOnlyMeta(t *testing.T) {
	a, host, port := newApp(t)

	// One real Meta sender (subdomain), then a newer message whose display name
	// says Meta but whose domain is not Meta. The fake server also starts with
	// non-Meta shop.test messages.
	appendRawInbox(t, host, port,
		"From: Meta <security@account.meta.com>\r\nTo: "+testEmail+"\r\n"+
			"Subject: Meta security code\r\nDate: Tue, 03 Jan 2026 10:00:00 +0000\r\n"+
			"Message-ID: <meta-1@account.meta.com>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
			"Your confirmation code is 654321.\r\n")
	appendRawInbox(t, host, port,
		"From: Meta <fake@notmeta.com>\r\nTo: "+testEmail+"\r\n"+
			"Subject: Fake Meta invoice\r\nDate: Tue, 03 Jan 2026 11:00:00 +0000\r\n"+
			"Message-ID: <fake-1@notmeta.com>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
			"Fake Meta invoice 999.\r\n")

	acc := &store.Account{
		Email: testEmail, Password: testPass, Server: net.JoinHostPort(host, fmt.Sprintf("%d", port)),
		Host: host, Port: port, Status: "valid", IsPublic: true,
	}
	if _, err := a.store.UpsertAccount(acc); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	seeded, err := a.store.GetAccountByEmail(testEmail)
	if err != nil || seeded == nil {
		t.Fatalf("load seeded account: %v", err)
	}

	a.mustOK("POST", "/auth/login", map[string]string{"username": adminUser, "password": adminPass}, "")
	link := a.mustOK("POST", fmt.Sprintf("/admin/accounts/%d/link", seeded.ID), map[string]any{
		"minutes": 30, "only_meta": true,
	}, "")
	tok, _ := link["token"].(string)
	if tok == "" || link["only_meta"] != true {
		t.Fatalf("unexpected Meta-only link payload: %v", link)
	}

	anonJar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: anonJar, Timeout: 30 * time.Second}}

	info := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	if info["only_meta"] != true {
		t.Fatalf("session info should expose only_meta=true: %v", info)
	}

	list := anon.mustOK("GET", "/api/public/session/"+tok+"/messages", nil, "")
	if total := list["total"].(float64); total != 1 {
		t.Fatalf("expected only 1 Meta message, got total=%v payload=%v", total, list)
	}
	msgs := list["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 Meta envelope, got %v", msgs)
	}
	metaEnvelope := msgs[0].(map[string]any)
	if metaEnvelope["from_addr"] != "security@account.meta.com" {
		t.Fatalf("wrong Meta envelope: %v", metaEnvelope)
	}
	metaUID := uint32(metaEnvelope["uid"].(float64))

	// Searching for the hidden message returns nothing.
	search := anon.mustOK("GET", "/api/public/session/"+tok+"/messages?q=Fake+Meta+invoice", nil, "")
	if search["total"].(float64) != 0 || len(search["messages"].([]any)) != 0 {
		t.Fatalf("non-Meta search results must be hidden: %v", search)
	}

	// Find the hidden non-Meta UID through the unfiltered IMAP listing.
	creds := imapx.Creds{Email: testEmail, Password: testPass, Host: host, Port: port}
	all, err := imapx.ListMessages(creds, "INBOX", 5, 0, "")
	if err != nil {
		t.Fatalf("unfiltered list: %v", err)
	}
	var nonMetaUID uint32
	for _, raw := range all["messages"].([]map[string]any) {
		if raw["from_addr"] == "fake@notmeta.com" {
			nonMetaUID = raw["uid"].(uint32)
			break
		}
	}
	if nonMetaUID == 0 {
		t.Fatalf("non-Meta fixture not found in inbox: %v", all)
	}
	if code, _ := anon.do("GET", fmt.Sprintf("/api/public/session/%s/message/%d", tok, nonMetaUID), nil, ""); code != 404 {
		t.Fatalf("expected hidden non-Meta message detail to 404, got %d", code)
	}
	if code, _ := anon.do("GET", fmt.Sprintf("/api/public/session/%s/message/%d", tok, metaUID), nil, ""); code != 200 {
		t.Fatalf("expected Meta message detail to be readable, got %d", code)
	}

	// OTP skips the newer non-Meta message and returns the Meta code.
	otp := anon.mustOK("GET", "/api/public/session/"+tok+"/otp", nil, "")
	if otp["found"] != true || otp["otp"] != "654321" {
		t.Fatalf("expected Meta OTP 654321, got %v", otp)
	}
	// A newer non-Meta message must not trigger wait().
	wait := anon.mustOK("GET", fmt.Sprintf("/api/public/session/%s/wait?timeout=1&after=%d", tok, metaUID), nil, "")
	if wait["found"] != false {
		t.Fatalf("non-Meta message must not satisfy wait: %v", wait)
	}

	// Without only_meta the same mailbox exposes everything as before.
	anon.mustOK("POST", "/api/public/session/"+tok+"/release", map[string]any{}, "")
	link2 := a.mustOK("POST", fmt.Sprintf("/admin/accounts/%d/link", seeded.ID), map[string]any{"minutes": 30}, "")
	if link2["only_meta"] != false {
		t.Fatalf("default link must not enable only_meta: %v", link2)
	}
	tok2, _ := link2["token"].(string)
	info2 := anon.mustOK("GET", "/api/public/session/"+tok2, nil, "")
	if info2["only_meta"] != false {
		t.Fatalf("default session must expose only_meta=false: %v", info2)
	}
	allList := anon.mustOK("GET", "/api/public/session/"+tok2+"/messages", nil, "")
	foundFake := false
	for _, raw := range allList["messages"].([]any) {
		if raw.(map[string]any)["from_addr"] == "fake@notmeta.com" {
			foundFake = true
		}
	}
	if !foundFake {
		t.Fatalf("default link should include non-Meta messages: %v", allList)
	}
}

func TestSessionExpiryIsFixed(t *testing.T) {
	a, host, port := newApp(t)
	acc := &store.Account{
		Email: testEmail, Password: testPass, Server: fmt.Sprintf("%s:%d", host, port),
		Host: host, Port: port, Status: "valid", IsPublic: true,
	}
	if _, err := a.store.UpsertAccount(acc); err != nil {
		t.Fatalf("seed: %v", err)
	}
	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	s1 := anon.mustOK("POST", "/api/public/session", nil, "")
	tok, _ := s1["token"].(string)
	e1 := s1["expires_in"].(float64)
	if e1 > 600 || e1 < 590 {
		t.Fatalf("expected ~600s lease, got %v", e1)
	}
	time.Sleep(1200 * time.Millisecond)
	info := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	e2 := info["expires_in"].(float64)
	if e2 >= e1 {
		t.Fatalf("session info must not extend the lease: first %v, after 1.2s %v", e1, e2)
	}
	anon.mustOK("GET", "/api/public/session/"+tok+"/messages", nil, "")
	info2 := anon.mustOK("GET", "/api/public/session/"+tok, nil, "")
	if e3 := info2["expires_in"].(float64); e3 > e2 {
		t.Fatalf("inbox read must not extend the lease: %v -> %v", e2, e3)
	}
}

// Upstream IMAP failures must come back as 503 JSON and a missing message as
// 404; origin 502 responses are replaced by Cloudflare's branded error page, so
// clients would never see the real error.
func TestMailboxErrorsAvoidOrigin502(t *testing.T) {
	a, host, port := newApp(t)

	// Reserve a free TCP port, then close it so connections are refused fast.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	broken := &store.Account{
		Email: "broken@test.local", Password: "x",
		Server: net.JoinHostPort("127.0.0.1", strconv.Itoa(deadPort)),
		Host:   "127.0.0.1", Port: deadPort, Status: "valid", IsPublic: true,
	}
	if _, err := a.store.UpsertAccount(broken); err != nil {
		t.Fatalf("seed broken account: %v", err)
	}
	healthy := &store.Account{
		Email: testEmail, Password: testPass,
		Server: net.JoinHostPort(host, strconv.Itoa(port)),
		Host:   host, Port: port, Status: "valid", IsPublic: true,
	}
	if _, err := a.store.UpsertAccount(healthy); err != nil {
		t.Fatalf("seed healthy account: %v", err)
	}

	jar, _ := cookiejar.New(nil)
	anon := &app{t: t, srv: a.srv, store: a.store, mgr: a.mgr, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}

	// Claim whichever account comes first; both must be covered below.
	first := anon.mustOK("POST", "/api/public/session", nil, "")
	second := anon.mustOK("POST", "/api/public/session", nil, "")
	for _, s := range []map[string]any{first, second} {
		tok := s["token"].(string)
		email := s["email"].(string)
		if email == "broken@test.local" {
			code, out := anon.do("GET", "/api/public/session/"+tok+"/messages", nil, "")
			if code != 503 {
				t.Fatalf("unreachable IMAP must map to 503 (not 502), got %d: %v", code, out)
			}
			if msg, _ := out["error"].(string); msg == "" || out["success"] != false {
				t.Fatalf("503 body must stay JSON with an error message, got %v", out)
			}
			continue
		}
		code, out := anon.do("GET", fmt.Sprintf("/api/public/session/%s/message/%d", tok, 999999), nil, "")
		if code != 404 {
			t.Fatalf("missing message must map to 404 (not 502), got %d: %v", code, out)
		}
		if msg, _ := out["error"].(string); msg == "" || out["success"] != false {
			t.Fatalf("404 body must stay JSON with an error message, got %v", out)
		}
	}
}
