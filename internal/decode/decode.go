package decode

import (
	"encoding/base64"
	"strings"
	"unicode"
)

// Normalize turns raw subscription bytes into a plaintext node list (or YAML).
func Normalize(raw []byte) (string, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "", nil
	}

	// Already looks like a URI list or Clash YAML.
	if looksLikePlainSubscription(text) {
		return text, nil
	}

	decoded, ok := tryBase64(text)
	if !ok {
		return text, nil
	}
	decoded = strings.TrimSpace(decoded)

	// One more pass for double-encoded payloads.
	if !looksLikePlainSubscription(decoded) {
		if again, ok2 := tryBase64(decoded); ok2 {
			decoded = strings.TrimSpace(again)
		}
	}
	return decoded, nil
}

func looksLikePlainSubscription(s string) bool {
	lower := strings.ToLower(s)
	if strings.Contains(lower, "proxies:") || strings.HasPrefix(lower, "mixed-port:") || strings.HasPrefix(lower, "port:") {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		ll := strings.ToLower(line)
		if strings.HasPrefix(ll, "ss://") ||
			strings.HasPrefix(ll, "ssr://") ||
			strings.HasPrefix(ll, "vmess://") ||
			strings.HasPrefix(ll, "vless://") ||
			strings.HasPrefix(ll, "trojan://") ||
			strings.HasPrefix(ll, "hysteria2://") ||
			strings.HasPrefix(ll, "hy2://") ||
			strings.HasPrefix(ll, "tuic://") ||
			strings.HasPrefix(ll, "anytls://") {
			return true
		}
	}
	return false
}

func tryBase64(s string) (string, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	if cleaned == "" {
		return "", false
	}

	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.RawURLEncoding,
	}
	// Also try with padding restored.
	padded := cleaned
	if m := len(padded) % 4; m != 0 {
		padded += strings.Repeat("=", 4-m)
	}
	candidates := []string{cleaned, padded}

	for _, cand := range candidates {
		for _, enc := range encodings {
			out, err := enc.DecodeString(cand)
			if err != nil {
				continue
			}
			if !isMostlyPrintable(out) {
				continue
			}
			return string(out), true
		}
	}
	return "", false
}

func isMostlyPrintable(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	printable := 0
	for _, c := range b {
		if c == '\n' || c == '\r' || c == '\t' || (c >= 32 && c < 127) {
			printable++
		}
	}
	return float64(printable)/float64(len(b)) > 0.85
}
