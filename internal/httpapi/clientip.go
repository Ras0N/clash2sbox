package httpapi

import (
	"net"
	"net/http"
	"strings"
)

// peerIP is the direct TCP peer (nginx or browser), ignoring forwarded headers.
func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// isLocalRequest reports whether the direct peer is loopback.
// Never use forwarded headers for this — spoofed X-Real-IP must not bypass limits.
func isLocalRequest(r *http.Request) bool {
	return isLoopbackIP(peerIP(r))
}

// clientIP returns the client address used for rate limits / concurrency.
// When trustProxy is set and the peer is a trusted reverse proxy, prefer X-Real-IP,
// then the right-most X-Forwarded-For hop. Forwarded values that are loopback/private
// are ignored so attackers cannot claim 127.0.0.1 and skip limits.
func clientIP(r *http.Request, trustProxy bool) string {
	peer := peerIP(r)
	if trustProxy && isTrustedProxyPeer(peer) {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if ip := normalizePublicClientIP(xri); ip != "" {
				return ip
			}
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// Right-most hop is the one appended by the immediate trusted proxy
			// when nginx sets X-Forwarded-For to $remote_addr (single value) or appends.
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				if ip := normalizePublicClientIP(parts[i]); ip != "" {
					return ip
				}
			}
		}
	}
	return peer
}

func normalizeIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// Some proxies send host:port in X-Forwarded-For.
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	// Strip brackets from IPv6 literals like [::1]
	raw = strings.Trim(raw, "[]")
	if net.ParseIP(raw) == nil {
		return ""
	}
	return raw
}

// normalizePublicClientIP parses an IP and rejects loopback/private/link-local
// values from forwarded headers (SEC-03).
func normalizePublicClientIP(raw string) string {
	ip := normalizeIP(raw)
	if ip == "" {
		return ""
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ""
	}
	if parsed.IsLoopback() || parsed.IsPrivate() || parsed.IsLinkLocalUnicast() || parsed.IsUnspecified() {
		return ""
	}
	return ip
}

func isLoopbackIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ip == "localhost" || ip == "::1" || strings.HasPrefix(ip, "127.")
	}
	return parsed.IsLoopback()
}

// isTrustedProxyPeer: only honor forwarded headers from local/private reverse proxies.
func isTrustedProxyPeer(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return isLoopbackIP(ip)
	}
	if parsed.IsLoopback() {
		return true
	}
	if parsed.IsPrivate() || parsed.IsLinkLocalUnicast() {
		return true
	}
	return false
}
