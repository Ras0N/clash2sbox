package clash

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ParseSubscription parses a decoded subscription body into nodes.
// Primary path: line-based share URI list. YAML proxies is a best-effort fallback.
func ParseSubscription(body string) ([]ProxyNode, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("empty subscription body")
	}
	if strings.Contains(strings.ToLower(body), "proxies:") {
		nodes, err := ParseClashYAML(body)
		if err == nil && len(nodes) > 0 {
			return nodes, nil
		}
	}
	return ParseURIList(body)
}

func ParseURIList(body string) ([]ProxyNode, error) {
	var nodes []ProxyNode
	var errs []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		node, err := ParseURI(line)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		nodes = append(nodes, *node)
	}
	if len(nodes) == 0 {
		if len(errs) > 0 {
			return nil, fmt.Errorf("no nodes parsed; last errors: %s", strings.Join(errs[:min(3, len(errs))], "; "))
		}
		return nil, fmt.Errorf("no nodes found")
	}
	return nodes, nil
}

func ParseURI(raw string) (*ProxyNode, error) {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "ss://"):
		return parseSS(raw)
	case strings.HasPrefix(lower, "vmess://"):
		return parseVMess(raw)
	case strings.HasPrefix(lower, "vless://"):
		return parseVLESS(raw)
	case strings.HasPrefix(lower, "trojan://"):
		return parseTrojan(raw)
	case strings.HasPrefix(lower, "hysteria2://"), strings.HasPrefix(lower, "hy2://"):
		return parseHysteria2(raw)
	case strings.HasPrefix(lower, "tuic://"):
		return parseTUIC(raw)
	case strings.HasPrefix(lower, "anytls://"):
		return parseAnyTLS(raw)
	default:
		return nil, fmt.Errorf("unsupported uri scheme: %s", truncate(raw, 32))
	}
}

func parseSS(raw string) (*ProxyNode, error) {
	node := &ProxyNode{Type: "ss", Network: "tcp"}
	rest := strings.TrimSpace(raw)
	rest = strings.TrimPrefix(rest, "ss://")
	rest = strings.TrimPrefix(rest, "SS://")

	name := ""
	if i := strings.Index(rest, "#"); i >= 0 {
		if n, err := url.QueryUnescape(rest[i+1:]); err == nil {
			name = n
		} else {
			name = rest[i+1:]
		}
		rest = rest[:i]
	}
	node.Name = name

	// Drop query for core userinfo/host parsing; plugins ignored in MVP.
	if i := strings.Index(rest, "?"); i >= 0 {
		rest = rest[:i]
	}

	// Legacy: ss://base64(method:password@host:port)
	if !strings.Contains(rest, "@") {
		decoded, err := decodeBase64Flexible(rest)
		if err != nil {
			return nil, fmt.Errorf("ss base64: %w", err)
		}
		at := strings.LastIndex(decoded, "@")
		if at < 0 {
			return nil, fmt.Errorf("ss legacy format missing @")
		}
		userinfo, hostport := decoded[:at], decoded[at+1:]
		method, password, ok := strings.Cut(userinfo, ":")
		if !ok {
			return nil, fmt.Errorf("ss legacy userinfo invalid")
		}
		host, port, err := splitHostPort(hostport)
		if err != nil {
			return nil, err
		}
		node.Method = method
		node.Password = password
		node.Server = host
		node.Port = port
		if node.Name == "" {
			node.Name = host
		}
		return node, nil
	}

	// SIP002: ss://[base64(method:password)]@host:port
	u, err := url.Parse("ss://" + rest)
	if err != nil {
		return nil, fmt.Errorf("ss parse: %w", err)
	}
	host := u.Hostname()
	portStr := u.Port()
	if portStr == "" {
		return nil, fmt.Errorf("ss missing port")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("ss port: %w", err)
	}
	node.Server = host
	node.Port = port

	userInfo := ""
	if u.User != nil {
		if pass, ok := u.User.Password(); ok {
			userInfo = u.User.Username() + ":" + pass
		} else {
			userInfo = u.User.Username()
		}
	}
	if strings.Contains(userInfo, ":") {
		method, password, _ := strings.Cut(userInfo, ":")
		node.Method = method
		node.Password = password
	} else {
		decoded, err := decodeBase64Flexible(userInfo)
		if err != nil {
			return nil, fmt.Errorf("ss userinfo: %w", err)
		}
		method, password, ok := strings.Cut(decoded, ":")
		if !ok {
			return nil, fmt.Errorf("ss method:password missing")
		}
		node.Method = method
		node.Password = password
	}
	if node.Name == "" {
		node.Name = host
	}
	return node, nil
}

func parseVMess(raw string) (*ProxyNode, error) {
	payload := strings.TrimPrefix(raw, "vmess://")
	payload = strings.TrimPrefix(payload, "VMESS://")
	if i := strings.Index(payload, "#"); i >= 0 {
		payload = payload[:i]
	}
	decoded, err := decodeBase64Flexible(payload)
	if err != nil {
		return nil, fmt.Errorf("vmess base64: %w", err)
	}

	var m map[string]any
	if err := json.Unmarshal([]byte(decoded), &m); err != nil {
		return nil, fmt.Errorf("vmess json: %w", err)
	}

	node := &ProxyNode{
		Type:     "vmess",
		Name:     strAny(m["ps"]),
		Server:   strAny(m["add"]),
		UUID:     strAny(m["id"]),
		Security: strAny(m["scy"]),
		Network:  strings.ToLower(strAny(m["net"])),
		TLS:      strings.EqualFold(strAny(m["tls"]), "tls"),
		SNI:      firstNonEmpty(strAny(m["sni"]), strAny(m["host"])),
		WSHost:   strAny(m["host"]),
		WSPath:   strAny(m["path"]),
		HTTPHost: strAny(m["host"]),
		HTTPPath: strAny(m["path"]),
	}
	node.Port = intAny(m["port"])
	node.AlterID = intAny(m["aid"])
	if node.Security == "" {
		node.Security = "auto"
	}
	if node.Network == "" {
		node.Network = "tcp"
	}
	if node.Network == "ws" || node.Network == "http" {
		// already mapped
	}
	if node.Network == "grpc" {
		node.GRPCService = strAny(m["path"])
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	if node.Server == "" || node.Port == 0 || node.UUID == "" {
		return nil, fmt.Errorf("vmess missing required fields")
	}
	return node, nil
}

func parseVLESS(raw string) (*ProxyNode, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("vless parse: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("vless port: %w", err)
	}
	uuid := ""
	if u.User != nil {
		uuid = u.User.Username()
	}
	q := u.Query()
	node := &ProxyNode{
		Type:     "vless",
		Name:     fragmentName(u),
		Server:   u.Hostname(),
		Port:     port,
		UUID:     uuid,
		Flow:     q.Get("flow"),
		Network:  firstNonEmpty(strings.ToLower(q.Get("type")), "tcp"),
		Security: strings.ToLower(q.Get("security")),
		SNI:      firstNonEmpty(q.Get("sni"), q.Get("host")),
		WSPath:   q.Get("path"),
		WSHost:   firstNonEmpty(q.Get("host"), q.Get("sni")),
		HTTPPath: q.Get("path"),
		HTTPHost: q.Get("host"),
		PacketEncoding: q.Get("packetEncoding"),
	}
	if node.Security == "tls" || node.Security == "reality" {
		node.TLS = true
	}
	if node.Security == "reality" {
		node.Reality = &RealityOpts{
			PublicKey: q.Get("pbk"),
			ShortID:   q.Get("sid"),
		}
	}
	if fp := q.Get("fp"); fp != "" {
		// fingerprint stored via ALPN/SNI path; convert layer handles fp later if needed
		_ = fp
	}
	if alpn := q.Get("alpn"); alpn != "" {
		node.ALPN = splitComma(alpn)
	}
	if node.Network == "grpc" {
		node.GRPCService = firstNonEmpty(q.Get("serviceName"), q.Get("path"))
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	return node, nil
}

func parseTrojan(raw string) (*ProxyNode, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("trojan parse: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("trojan port: %w", err)
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, ok := u.User.Password(); ok && p != "" {
			password = password + ":" + p
		}
	}
	q := u.Query()
	node := &ProxyNode{
		Type:       "trojan",
		Name:       fragmentName(u),
		Server:     u.Hostname(),
		Port:       port,
		Password:   password,
		TLS:        true,
		SNI:        firstNonEmpty(q.Get("sni"), q.Get("peer"), u.Hostname()),
		Network:    firstNonEmpty(strings.ToLower(q.Get("type")), "tcp"),
		WSPath:     q.Get("path"),
		WSHost:     q.Get("host"),
		SkipVerify: q.Get("allowInsecure") == "1" || strings.EqualFold(q.Get("allowInsecure"), "true"),
	}
	if alpn := q.Get("alpn"); alpn != "" {
		node.ALPN = splitComma(alpn)
	}
	if node.Network == "grpc" {
		node.GRPCService = firstNonEmpty(q.Get("serviceName"), q.Get("path"))
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	return node, nil
}

func parseHysteria2(raw string) (*ProxyNode, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("hysteria2 parse: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("hysteria2 port: %w", err)
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, ok := u.User.Password(); ok && p != "" {
			password = password + ":" + p
		}
	}
	q := u.Query()
	node := &ProxyNode{
		Type:         "hysteria2",
		Name:         fragmentName(u),
		Server:       u.Hostname(),
		Port:         port,
		Password:     password,
		TLS:          true,
		SNI:          firstNonEmpty(q.Get("sni"), u.Hostname()),
		Obfs:         q.Get("obfs"),
		ObfsPassword: q.Get("obfs-password"),
		SkipVerify:   q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true"),
	}
	if alpn := q.Get("alpn"); alpn != "" {
		node.ALPN = splitComma(alpn)
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	return node, nil
}

func parseTUIC(raw string) (*ProxyNode, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("tuic parse: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("tuic port: %w", err)
	}
	uuid := ""
	password := ""
	if u.User != nil {
		uuid = u.User.Username()
		password, _ = u.User.Password()
	}
	q := u.Query()
	node := &ProxyNode{
		Type:              "tuic",
		Name:              fragmentName(u),
		Server:            u.Hostname(),
		Port:              port,
		UUID:              uuid,
		Password:          firstNonEmpty(password, q.Get("password")),
		TLS:               true,
		SNI:               firstNonEmpty(q.Get("sni"), u.Hostname()),
		CongestionControl: firstNonEmpty(q.Get("congestion_control"), q.Get("congestion-controller"), "bbr"),
		UDPRelayMode:      q.Get("udp_relay_mode"),
		SkipVerify:        q.Get("allow_insecure") == "1" || q.Get("insecure") == "1",
		ALPN:              splitComma(q.Get("alpn")),
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	return node, nil
}

func parseAnyTLS(raw string) (*ProxyNode, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("anytls parse: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, fmt.Errorf("anytls port: %w", err)
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
		if p, ok := u.User.Password(); ok && p != "" {
			password = password + ":" + p
		}
	}
	q := u.Query()
	node := &ProxyNode{
		Type:        "anytls",
		Name:        fragmentName(u),
		Server:      u.Hostname(),
		Port:        port,
		Password:    password,
		TLS:         true,
		SNI:         firstNonEmpty(q.Get("sni"), u.Hostname()),
		Fingerprint: q.Get("fp"),
		SkipVerify:  q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true"),
		ALPN:        splitComma(q.Get("alpn")),
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	return node, nil
}

func fragmentName(u *url.URL) string {
	if u.Fragment == "" {
		return ""
	}
	name, err := url.QueryUnescape(u.Fragment)
	if err != nil {
		return u.Fragment
	}
	return name
}

func decodeBase64Flexible(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	encodings := []struct {
		name string
		enc  *base64.Encoding
	}{
		{"std", base64.StdEncoding},
		{"url", base64.URLEncoding},
		{"rawstd", base64.RawStdEncoding},
		{"rawurl", base64.RawURLEncoding},
	}
	padded := s
	if m := len(padded) % 4; m != 0 {
		padded += strings.Repeat("=", 4-m)
	}
	for _, cand := range []string{s, padded} {
		for _, e := range encodings {
			b, err := e.enc.DecodeString(cand)
			if err == nil {
				return string(b), nil
			}
		}
	}
	return "", fmt.Errorf("invalid base64")
}

func splitHostPort(hostport string) (string, int, error) {
	hostport = strings.TrimSpace(hostport)
	// IPv6 in brackets
	if strings.HasPrefix(hostport, "[") {
		u, err := url.Parse("ss://" + hostport)
		if err != nil {
			return "", 0, err
		}
		p, err := strconv.Atoi(u.Port())
		return u.Hostname(), p, err
	}
	host, portStr, ok := strings.Cut(hostport, ":")
	if !ok {
		return "", 0, fmt.Errorf("missing port in %q", hostport)
	}
	port, err := strconv.Atoi(portStr)
	return host, port, err
}

func strAny(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}
}

func intAny(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, _ := strconv.Atoi(t)
		return n
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	default:
		return 0
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func splitComma(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
