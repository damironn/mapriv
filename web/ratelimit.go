package web

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// rateLimiter is a tiny in-memory sliding-window counter (per client IP).
type rateLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
	last time.Time
}

func newRateLimiter() *rateLimiter { return &rateLimiter{hits: map[string][]time.Time{}} }

// allow reports whether key still has room in the last-60s window and records the hit.
func (r *rateLimiter) allow(key string, perMinute int) bool {
	if perMinute <= 0 || key == "" {
		return true
	}
	now := time.Now()
	cut := now.Add(-time.Minute)
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.last) > 5*time.Minute { // prune idle keys so memory stays bounded
		for k, ts := range r.hits {
			kept := ts[:0]
			for _, t := range ts {
				if t.After(cut) {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(r.hits, k)
			} else {
				r.hits[k] = kept
			}
		}
		r.last = now
	}
	ts := r.hits[key]
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= perMinute {
		r.hits[key] = kept
		return false
	}
	r.hits[key] = append(kept, now)
	return true
}

// clientIP resolves the caller address. Cloudflare headers are only trusted when
// the request comes through the local tunnel (loopback peer), so direct clients
// cannot spoof them to dodge rate limits.
func clientIP(r *http.Request) string {
	peerHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peerHost = r.RemoteAddr
	}
	if ip := net.ParseIP(peerHost); ip != nil && ip.IsLoopback() {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			return cf
		}
	}
	return peerHost
}

func (s *Server) claimLimitPerMinute() int {
	return s.st.GetSettingInt("public_claim_per_minute", 30)
}

// loginGuard throttles password guessing: max failed sign-ins per IP inside window.
type loginGuard struct {
	mu     sync.Mutex
	fails  map[string][]time.Time
	max    int
	window time.Duration
}

func newLoginGuard(max int, window time.Duration) *loginGuard {
	return &loginGuard{fails: map[string][]time.Time{}, max: max, window: window}
}

func (g *loginGuard) pruneLocked(now time.Time) {
	cut := now.Add(-g.window)
	for k, ts := range g.fails {
		kept := ts[:0]
		for _, t := range ts {
			if t.After(cut) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(g.fails, k)
		} else {
			g.fails[k] = kept
		}
	}
}

func (g *loginGuard) blocked(key string) bool {
	if key == "" || g.max <= 0 {
		return false
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked(now)
	return len(g.fails[key]) >= g.max
}

func (g *loginGuard) fail(key string) {
	if key == "" || g.max <= 0 {
		return
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneLocked(now)
	g.fails[key] = append(g.fails[key], now)
}

func (g *loginGuard) reset(key string) {
	if key == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.fails, key)
}
