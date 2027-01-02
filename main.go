// Mapriv: temp-mail page, IMAP checker, admin panel and public API.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mapriv/internal/checkrun"
	"mapriv/internal/imapx"
	"mapriv/internal/store"
	"mapriv/web"
)

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// loadEnv reads a simple KEY=VALUE .env file without overriding real env vars.
func loadEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func bootstrapAdmin(st *store.Store, defaultQuota int) {
	username := envOr("ADMIN_USERNAME", "admin")
	password := envOr("ADMIN_PASSWORD", "changeme")
	u, err := st.GetUserByUsername(username)
	if err != nil {
		log.Fatalf("admin lookup: %v", err)
	}
	if u == nil {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			log.Fatalf("admin hash: %v", err)
		}
		if _, err := st.CreateUser(username, string(hash), "Admin", "", "admin", defaultQuota); err != nil {
			log.Fatalf("admin create: %v", err)
		}
		log.Printf("created initial admin %q", username)
	} else if u.Role != "admin" {
		u.Role = "admin"
		if err := st.SaveUser(u); err != nil {
			log.Fatalf("admin promote: %v", err)
		}
	}
}

func main() {
	loadEnv(".env")

	dbPath := envOr("DB_PATH", "data/mapriv.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatalf("db dir: %v", err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	defaultQuota := envInt("DEFAULT_DAILY_QUOTA", 1000)
	bootstrapAdmin(st, defaultQuota)

	if os.Getenv("IMAP_INSECURE_TLS") == "1" {
		imapx.TLSConfigFor = func(host string) *tls.Config {
			return &tls.Config{ServerName: host, InsecureSkipVerify: true}
		}
	}
	mgr := checkrun.New(st)
	mgr.Pace = time.Duration(envInt("CHECK_PACE_MS", 500)) * time.Millisecond

	srv := web.New(st, mgr, web.Env{DefaultDailyQuota: defaultQuota, DBPath: dbPath, AdminPath: envOr("ADMIN_PATH", "/admin")})
	addr := envOr("ADDR", ":8080")
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// Long-poll /wait can hold a response up to 30s; leave headroom.
		WriteTimeout: 90 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		backupDB(st, dbPath) // snapshot on startup
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		tick := 0
		for range t.C {
			_ = st.CleanupMailSessions()
			// Expired access keys are deleted as key rows only; sessions survive.
			_, _ = st.PurgeExpiredAccessKeys(time.Now().UTC())
			tick++
			if tick%5 == 0 {
				_, _ = st.DedupeAccounts()
			}
			if tick%30 == 0 {
				_ = st.CleanupSessions()
			}
			if tick%60 == 0 {
				_, _ = st.PruneOldJobs(200)
			}
			if tick%360 == 0 {
				backupDB(st, dbPath)
			}
		}
	}()

	go func() {
		log.Printf("mapriv listening on %s (free mail: /, admin: /admin)", addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	mgr.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

// backupDB snapshots the database into <db dir>/backups on startup and every
// 6 hours, keeping the newest 12 snapshots.
func backupDB(st *store.Store, dbPath string) {
	dir := filepath.Join(filepath.Dir(dbPath), "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("backup: mkdir: %v", err)
		return
	}
	name := "mapriv-" + time.Now().UTC().Format("20060102-150405") + ".db"
	if err := st.BackupTo(filepath.Join(dir, name)); err != nil {
		log.Printf("backup failed: %v", err)
		return
	}
	entries, err := os.ReadDir(dir) // sorted by filename
	if err != nil {
		return
	}
	var snaps []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "mapriv-2") && strings.HasSuffix(n, ".db") {
			snaps = append(snaps, n)
		}
	}
	for len(snaps) > 12 {
		_ = os.Remove(filepath.Join(dir, snaps[0]))
		snaps = snaps[1:]
	}
}
