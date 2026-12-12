package httpapi

import (
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"clash2sbox/internal/auth"
)

const (
	authRateLimitWindow = 30 * time.Second
	authRateLimitMax    = 5
)

// ipLimiter limits auth attempts per remote IP (loopback excluded).
type ipLimiter struct {
	mu   sync.Mutex
	hits map[string]*ipHit
}

type ipHit struct {
	times        []time.Time
	blockedUntil time.Time
}

func newIPLimiter() *ipLimiter {
	return &ipLimiter{hits: map[string]*ipHit{}}
}

// Allow reports whether an auth attempt may proceed.
// On deny, retryAfter is how long the client should wait.
func (l *ipLimiter) Allow(ip string) (ok bool, retryAfter time.Duration) {
	if ip == "" || isLoopbackIP(ip) {
		return true, 0
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	h := l.hits[ip]
	if h == nil {
		h = &ipHit{}
		l.hits[ip] = h
	}
	if now.Before(h.blockedUntil) {
		return false, h.blockedUntil.Sub(now)
	}
	// Drop timestamps outside the window.
	cut := now.Add(-authRateLimitWindow)
	kept := h.times[:0]
	for _, t := range h.times {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	h.times = kept
	if len(h.times) >= authRateLimitMax {
		h.blockedUntil = now.Add(authRateLimitWindow)
		h.times = nil
		return false, authRateLimitWindow
	}
	h.times = append(h.times, now)
	return true, 0
}

type concurrencyGate struct {
	max int64
	cur atomic.Int64
}

func newConcurrencyGate(max int) *concurrencyGate {
	if max < 1 {
		max = 1
	}
	return &concurrencyGate{max: int64(max)}
}

func (g *concurrencyGate) TryAcquire() bool {
	for {
		cur := g.cur.Load()
		if cur >= g.max {
			return false
		}
		if g.cur.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (g *concurrencyGate) Release() {
	g.cur.Add(-1)
}

func (g *concurrencyGate) Max() int64     { return g.max }
func (g *concurrencyGate) Current() int64 { return g.cur.Load() }

func (s *Server) limitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		trust := s.Svc != nil && s.Svc.Config != nil && s.Svc.Config.TrustProxy
		// local is peer-only so spoofed X-Real-IP: 127.0.0.1 cannot bypass limits.
		local := isLocalRequest(r)
		ip := clientIP(r, trust)

		// Global concurrency cap for non-loopback traffic (Argon2 / request budget).
		if !local {
			if !s.gate.TryAcquire() {
				w.Header().Set("Retry-After", "5")
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"error":              "server busy: concurrent limit reached",
					"retry_after_sec":    5,
					"max_concurrent":     s.gate.Max(),
					"argon2_memory_mib":  auth.MemoryMiB(),
					"memory_budget_mib":  auth.MemoryBudgetMiB,
				})
				return
			}
			defer s.gate.Release()
		}

		// Auth endpoints: 5 attempts / 30s per IP (loopback peer excluded).
		path := r.URL.Path
		if !local && path == "/api/login" {
			ok, retry := s.authLimit.Allow(ip)
			if !ok {
				sec := int(retry.Round(time.Second) / time.Second)
				if sec < 1 {
					sec = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(sec))
				writeJSON(w, http.StatusTooManyRequests, map[string]any{
					"error":           "too many login attempts, try again in 30s",
					"retry_after_sec": sec,
				})
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
