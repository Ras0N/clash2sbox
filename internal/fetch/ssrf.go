package fetch

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ValidateFetchURL rejects schemes/hosts that are unsafe for server-side fetch (SSRF).
func ValidateFetchURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	return validateParsedURL(u)
}

func validateParsedURL(u *url.URL) error {
	if u == nil || u.Host == "" {
		return fmt.Errorf("invalid url: empty host")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("ssrf blocked: scheme %q not allowed (http/https only)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("invalid url: empty hostname")
	}
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") {
		return fmt.Errorf("ssrf blocked: hostname %q not allowed", host)
	}
	// Literal IP in URL — check immediately.
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return fmt.Errorf("ssrf blocked: address %s not allowed", ip.String())
		}
		return nil
	}
	return nil
}

// isPublicIP reports whether ip is safe to dial for outbound subscription fetch.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	// Cloud metadata / common special-use ranges.
	if ip4 := ip.To4(); ip4 != nil {
		// 169.254.0.0/16 link-local (already covered) + AWS metadata
		if ip4[0] == 169 && ip4[1] == 254 {
			return false
		}
		// 0.0.0.0/8
		if ip4[0] == 0 {
			return false
		}
		// CGNAT 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return false
		}
		// Benchmark 198.18.0.0/15
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
			return false
		}
	}
	return true
}

func filterPublicIPs(addrs []net.IPAddr) []net.IPAddr {
	out := make([]net.IPAddr, 0, len(addrs))
	for _, a := range addrs {
		if isPublicIP(a.IP) {
			out = append(out, a)
		}
	}
	return out
}
