package service

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"clash2sbox/internal/auth"
	"clash2sbox/internal/settings"
)

var (
	ErrAuthDisabled       = errors.New("authentication is disabled")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrPasswordRequired   = errors.New("password must be set before enabling auth")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrSessionExpired     = errors.New("session expired")
)

const (
	sessionIdleTTL     = 12 * time.Hour
	minSessionTTLHours = 1
	maxSessionTTLHours = 720 // 30 days
)

func (s *Service) AuthSettings() settings.Auth {
	m, err := s.Store.ListSettings()
	if err != nil {
		return settings.DefaultAuth()
	}
	return settings.ParseAuth(m)
}

type UpdateAuthInput struct {
	Enabled          *bool  `json:"auth_enabled"`
	GuestEnabled     *bool  `json:"guest_enabled"`
	ProtectSubscribe *bool  `json:"protect_subscribe"`
	SessionTTLHours  *int   `json:"session_ttl_hours"`
	NewPassword      string `json:"new_password"`
	CurrentPassword  string `json:"current_password"`
}

func clampSessionTTLHours(ttl int) int {
	if ttl < minSessionTTLHours {
		return settings.DefaultSessionTTLHrs
	}
	if ttl > maxSessionTTLHours {
		return maxSessionTTLHours
	}
	return ttl
}

func (s *Service) UpdateAuthSettings(in UpdateAuthInput) (settings.Auth, error) {
	cur := s.AuthSettings()

	if in.NewPassword != "" {
		if cur.HasPasswordHash {
			if in.CurrentPassword == "" {
				return cur, fmt.Errorf("current_password required to change password")
			}
			if err := auth.VerifyPassword(cur.PasswordHash, in.CurrentPassword); err != nil {
				return cur, fmt.Errorf("current password incorrect")
			}
		}
		hash, err := auth.HashPassword(in.NewPassword)
		if err != nil {
			return cur, err
		}
		if err := s.Store.SetSetting(settings.KeyPasswordHash, hash); err != nil {
			return cur, err
		}
		_ = s.Store.DeleteAllSessions()
		cur.PasswordHash = hash
		cur.HasPasswordHash = true
		cur.PasswordSet = true
	}

	if in.SessionTTLHours != nil {
		ttl := clampSessionTTLHours(*in.SessionTTLHours)
		if err := s.Store.SetSetting(settings.KeySessionTTLHours, fmt.Sprintf("%d", ttl)); err != nil {
			return cur, err
		}
		cur.SessionTTLHours = ttl
	}
	if in.GuestEnabled != nil {
		if err := s.Store.SetSetting(settings.KeyGuestEnabled, settings.BoolString(*in.GuestEnabled)); err != nil {
			return cur, err
		}
		cur.GuestEnabled = *in.GuestEnabled
	}
	if in.ProtectSubscribe != nil {
		if err := s.Store.SetSetting(settings.KeyProtectSubscribe, settings.BoolString(*in.ProtectSubscribe)); err != nil {
			return cur, err
		}
		cur.ProtectSubscribe = *in.ProtectSubscribe
	}
	if in.Enabled != nil {
		if *in.Enabled && !cur.HasPasswordHash {
			return cur, ErrPasswordRequired
		}
		if err := s.Store.SetSetting(settings.KeyAuthEnabled, settings.BoolString(*in.Enabled)); err != nil {
			return cur, err
		}
		cur.Enabled = *in.Enabled
		if !*in.Enabled {
			_ = s.Store.DeleteAllSessions()
		}
	}
	return s.AuthSettings(), nil
}

func (s *Service) SetInitialPassword(password string, enable bool) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.Store.SetSetting(settings.KeyPasswordHash, hash); err != nil {
		return err
	}
	if enable {
		if err := s.Store.SetSetting(settings.KeyAuthEnabled, "true"); err != nil {
			return err
		}
	}
	_ = s.Store.DeleteAllSessions()
	return nil
}

// EnableAuth turns auth_enabled on. Requires password_hash already set.
func (s *Service) EnableAuth() error {
	a := s.AuthSettings()
	if !a.HasPasswordHash {
		return ErrPasswordRequired
	}
	if a.Enabled {
		return nil
	}
	return s.Store.SetSetting(settings.KeyAuthEnabled, "true")
}

func (s *Service) ResetAuth() error {
	if err := s.Store.DeleteSettings(
		settings.KeyPasswordHash,
		settings.KeySessionTTLHours,
		settings.KeyGuestEnabled,
		settings.KeyProtectSubscribe,
	); err != nil {
		return err
	}
	// Keep auth enabled (secure default); admin must set a new password via CLI.
	if err := s.Store.SetSetting(settings.KeyAuthEnabled, "true"); err != nil {
		return err
	}
	return s.Store.DeleteAllSessions()
}

// EnsureAuthDefaults persists auth_enabled=true when the key was never set.
func (s *Service) EnsureAuthDefaults() error {
	raw, err := s.Store.GetSetting(settings.KeyAuthEnabled)
	if err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		return s.Store.SetSetting(settings.KeyAuthEnabled, "true")
	}
	return nil
}

func (s *Service) Login(username, password string) (token string, expiresAt time.Time, err error) {
	_ = username // fixed admin; ignore other names for UX but still require admin
	if username != "" && username != "admin" {
		return "", time.Time{}, ErrInvalidCredentials
	}
	a := s.AuthSettings()
	if !a.HasPasswordHash {
		return "", time.Time{}, fmt.Errorf("password not configured; use --set-password on the server")
	}
	if err := auth.VerifyPassword(a.PasswordHash, password); err != nil {
		return "", time.Time{}, ErrInvalidCredentials
	}
	// Migrate legacy Argon2 params (e.g. 64 MiB) down to current cost on success.
	if auth.NeedsRehash(a.PasswordHash) {
		if newHash, err := auth.HashPassword(password); err == nil {
			_ = s.Store.SetSetting(settings.KeyPasswordHash, newHash)
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	ttl := time.Duration(clampSessionTTLHours(a.SessionTTLHours)) * time.Hour
	idle := sessionIdleTTL
	if idle > ttl {
		idle = ttl
	}
	sess, err := s.Store.CreateSession(token, idle)
	if err != nil {
		return "", time.Time{}, err
	}
	_ = s.Store.DeleteExpiredSessions(time.Now())
	return token, sess.ExpiresAt, nil
}

func (s *Service) Logout(token string) error {
	if token == "" {
		return nil
	}
	return s.Store.DeleteSession(token)
}

// ValidateSession returns nil if token is a valid admin session.
// When auth is disabled, any call is considered authorized (no token needed).
func (s *Service) ValidateSession(token string) error {
	a := s.AuthSettings()
	if !a.Enabled {
		return nil
	}
	if token == "" {
		return ErrUnauthorized
	}
	sess, err := s.Store.GetSession(token)
	if err != nil {
		return err
	}
	if sess == nil {
		return ErrUnauthorized
	}
	now := time.Now().UTC()
	absolute := time.Duration(clampSessionTTLHours(a.SessionTTLHours)) * time.Hour
	if now.After(sess.CreatedAt.Add(absolute)) || now.After(sess.ExpiresAt) {
		_ = s.Store.DeleteSession(token)
		return ErrSessionExpired
	}
	idle := sessionIdleTTL
	if idle > absolute {
		idle = absolute
	}
	_ = s.Store.TouchSession(token, idle, absolute)
	return nil
}

func (s *Service) IsAuthenticated(token string) bool {
	return s.ValidateSession(token) == nil && (token != "" || !s.AuthSettings().Enabled)
}
