package httpapi

import (
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		a := s.Svc.AuthSettings()
		path := r.URL.Path

		// Admin HTML (/) is always served; gate is in app.js via Cookie.
		if !a.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		if isPublicPath(path, a.ProtectSubscribe) {
			next.ServeHTTP(w, r)
			return
		}
		token := extractToken(r)
		if err := s.Svc.ValidateSession(token); err != nil {
			writeErr(w, http.StatusUnauthorized, errString("unauthorized"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isPublicPath(path string, protectSubscribe bool) bool {
	switch path {
	case "/api/login", "/api/logout", "/api/health", "/api/status", "/api/me", "/api/setup":
		// /api/setup remains public only so the disabled handler can return 403.
		return true
	case "/login.html", "/setup.html", "/forgot.html", "/status.html", "/style.css", "/app.js", "/auth.js",
		"/favicon.ico":
		return true
	}
	if path == "/" || path == "/index.html" {
		return true
	}
	if strings.HasPrefix(path, "/sub/") {
		return !protectSubscribe
	}
	return false
}

func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		level := strings.ToLower(s.Svc.AppSettings().LogLevel)
		if level == "" {
			level = "info"
		}
		path := r.URL.Path
		if level != "debug" && (path == "/" || path == "/index.html" || path == "/app.js" || path == "/style.css" ||
			path == "/login.html" || path == "/setup.html" || path == "/forgot.html" || path == "/status.html" ||
			path == "/auth.js" || path == "/favicon.ico") {
			return
		}
		if level == "error" && rec.status < 500 {
			return
		}
		if level == "warn" && rec.status < 400 {
			return
		}
		log.Printf("%s %s -> %d (%s)", r.Method, path, rec.status, time.Since(start).Truncate(time.Millisecond))
	})
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Same-origin only. Reflecting arbitrary Origin + Allow-Credentials:true
		// would let evil sites read credentialed API responses (CORS misconfig).
		// The embedded admin UI is same-origin and does not need cross-origin CORS.
		origin := r.Header.Get("Origin")
		if origin != "" && s.originAllowed(origin, r) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		}
		if r.Method == http.MethodOptions {
			if origin != "" && !s.originAllowed(origin, r) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// originAllowed permits only the same host the client is talking to (incl. nginx Host).
func (s *Server) originAllowed(origin string, r *http.Request) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	reqHost := r.Host
	if xfHost := r.Header.Get("X-Forwarded-Host"); xfHost != "" {
		trust := s.Svc != nil && s.Svc.Config != nil && s.Svc.Config.TrustProxy
		if trust && isTrustedProxyPeer(peerIP(r)) {
			reqHost = strings.TrimSpace(strings.Split(xfHost, ",")[0])
		}
	}
	return strings.EqualFold(u.Host, reqHost)
}
