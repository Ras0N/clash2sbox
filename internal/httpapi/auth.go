package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"clash2sbox/internal/service"
)

const (
	sessionCookie     = "clash2sbox_session"
	sessionCookieHost = "__Host-clash2sbox_session"
)

// handleSetup is disabled: admin password must be set on the server via --set-password.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error": "web setup disabled; set password on the server with --set-password",
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Username) == "" {
		in.Username = "admin"
	}
	token, expires, err := s.Svc.Login(in.Username, in.Password)
	if err != nil {
		status := http.StatusUnauthorized
		if err != service.ErrInvalidCredentials {
			status = http.StatusBadRequest
		}
		writeErr(w, status, err)
		return
	}
	s.setSessionCookie(w, r, token, expires)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"role":       "admin",
		"expires_at": expires.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	token := extractToken(r)
	_ = s.Svc.Logout(token)
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cookieSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	trust := s.Svc != nil && s.Svc.Config != nil && s.Svc.Config.TrustProxy
	if trust && isTrustedProxyPeer(peerIP(r)) {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); strings.EqualFold(proto, "https") {
			return true
		}
	}
	return false
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	secure := s.cookieSecure(r)
	name := sessionCookie
	if secure {
		name = sessionCookieHost
		// Drop legacy non-__Host- cookie if present.
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookie,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   true,
			MaxAge:   -1,
		})
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   secure,
		Expires:  expires,
		MaxAge:   maxAge,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := s.cookieSecure(r)
	for _, name := range []string{sessionCookie, sessionCookieHost} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   secure || name == sessionCookieHost,
			MaxAge:   -1,
		})
	}
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	a := s.Svc.AuthSettings()
	token := extractToken(r)
	authenticated := false
	role := "guest"
	if !a.Enabled {
		authenticated = true
		role = "admin"
	} else if token != "" && s.Svc.ValidateSession(token) == nil {
		authenticated = true
		role = "admin"
	}
	// Do not advertise password_set to anonymous clients (SEC-01).
	passwordSet := false
	if authenticated || !a.Enabled {
		passwordSet = a.PasswordSet
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":     authenticated,
		"role":              role,
		"auth_enabled":      a.Enabled,
		"guest_enabled":     a.GuestEnabled,
		"protect_subscribe": a.ProtectSubscribe,
		"password_set":      passwordSet,
	})
}

func (s *Server) handleGetAuthSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Svc.AuthSettings())
}

func (s *Server) handlePutAuthSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in service.UpdateAuthInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.Svc.UpdateAuthSettings(in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// extractToken accepts Cookie or Authorization Bearer only (no ?token=).
func extractToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieHost); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		return c.Value
	}
	if h := r.Header.Get("Authorization"); h != "" {
		const prefix = "Bearer "
		if strings.HasPrefix(h, prefix) {
			return strings.TrimSpace(h[len(prefix):])
		}
	}
	return ""
}
