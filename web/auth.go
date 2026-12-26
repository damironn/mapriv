package web

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mapriv/internal/store"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func validateUsername(v string) (string, string) {
	v = strings.TrimSpace(v)
	if len(v) < 3 {
		return "", "Username must be at least 3 characters"
	}
	if len(v) > 32 {
		return "", "Username must be at most 32 characters"
	}
	if !usernameRe.MatchString(v) {
		return "", "Username may only contain letters, numbers, dot, dash, underscore"
	}
	return v, ""
}

func validatePassword(v string) (string, string) {
	if len(v) < 6 {
		return "", "Password must be at least 6 characters"
	}
	if len(v) > 128 {
		return "", "Password must be at most 128 characters"
	}
	return v, ""
}

func hashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

func checkPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// isHTTPS reports whether the visitor reached us over TLS (directly or via the tunnel).
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u *store.User) {
	token := randToken(32)
	expires := time.Now().Add(30 * 24 * time.Hour)
	_ = s.st.CreateSession(token, u.ID, expires)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: 30 * 24 * 3600,
	})
	u.LastLoginAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.st.SaveUser(u)
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"provider":      "password",
		"configured":    true,
		"self_register": s.st.GetSettingBool("allow_self_register", true),
		"login_path":    "/auth/login",
		"register_path": "/auth/register",
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if s.loginGuard.blocked(ip) {
		fail(w, 429, "Too many failed sign-in attempts. Try again later.")
		return
	}
	var req struct{ Username, Password string }
	if err := readJSON(r, &req); err != nil {
		fail(w, 400, "Invalid request body")
		return
	}
	u, err := s.st.GetUserByUsername(req.Username)
	if err != nil {
		fail(w, 500, "Database error")
		return
	}
	if u == nil || !checkPassword(u.PasswordHash, req.Password) {
		s.loginGuard.fail(ip)
		fail(w, 401, "Invalid username or password")
		return
	}
	if !u.IsActive {
		fail(w, 401, "Account suspended")
		return
	}
	s.loginGuard.reset(ip)
	s.signIn(w, r, u)
	ok(w, map[string]any{"user": u.JSON(true, false)})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.st.GetSettingBool("allow_self_register", true) {
		fail(w, 403, "Registration is disabled. Ask an admin to create an account.")
		return
	}
	var req struct{ Username, Password string }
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
	hash, err := hashPassword(password)
	if err != nil {
		fail(w, 500, "Hash error")
		return
	}
	quota := s.st.GetSettingInt("default_daily_quota", s.Env.DefaultDailyQuota)
	u, err := s.st.CreateUser(username, hash, "", "", "user", quota)
	if err != nil {
		fail(w, 500, "Could not create user: "+err.Error())
		return
	}
	s.signIn(w, r, u)
	ok(w, map[string]any{"user": u.JSON(true, false)})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := s.userFromRequest(r)
	if u == nil {
		fail(w, 401, "Not authenticated")
		return
	}
	ok(w, map[string]any{"user": u.JSON(true, false)})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.st.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	ok(w, nil)
}
