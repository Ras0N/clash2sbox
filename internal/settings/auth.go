package settings

import (
	"strconv"
	"strings"
)

const (
	KeyAuthEnabled       = "auth_enabled"
	KeyPasswordHash      = "password_hash"
	KeySessionTTLHours   = "session_ttl_hours"
	KeyGuestEnabled      = "guest_enabled"
	KeyProtectSubscribe  = "protect_subscribe"
	DefaultSessionTTLHrs = 168 // 7 days
)

// Auth holds security settings (password hash never returned to clients).
type Auth struct {
	Enabled           bool `json:"auth_enabled"`
	GuestEnabled      bool `json:"guest_enabled"`
	ProtectSubscribe  bool `json:"protect_subscribe"`
	SessionTTLHours   int  `json:"session_ttl_hours"`
	PasswordSet       bool `json:"password_set"`
	HasPasswordHash   bool `json:"-"`
	PasswordHash      string `json:"-"`
}

func DefaultAuth() Auth {
	return Auth{
		Enabled:          true, // secure default: auth on until explicitly disabled
		GuestEnabled:     true,
		ProtectSubscribe: false,
		SessionTTLHours:  DefaultSessionTTLHrs,
	}
}

func ParseAuth(m map[string]string) Auth {
	a := DefaultAuth()
	if m == nil {
		return a
	}
	a.Enabled = parseBool(m[KeyAuthEnabled], true)
	a.GuestEnabled = parseBool(m[KeyGuestEnabled], true)
	a.ProtectSubscribe = parseBool(m[KeyProtectSubscribe], false)
	a.SessionTTLHours = parseInt(m[KeySessionTTLHours], DefaultSessionTTLHrs)
	if a.SessionTTLHours < 1 {
		a.SessionTTLHours = DefaultSessionTTLHrs
	}
	if a.SessionTTLHours > 720 {
		a.SessionTTLHours = 720
	}
	a.PasswordHash = m[KeyPasswordHash]
	a.HasPasswordHash = strings.TrimSpace(a.PasswordHash) != ""
	a.PasswordSet = a.HasPasswordHash
	return a
}

func parseBool(v string, def bool) bool {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func parseInt(v string, def int) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func BoolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
