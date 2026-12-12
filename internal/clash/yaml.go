package clash

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ParseClashYAML is used for full Clash / Clash Meta configs.
func ParseClashYAML(body string) ([]ProxyNode, error) {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		return nil, fmt.Errorf("clash yaml: %w", err)
	}
	if len(doc.Proxies) == 0 {
		return nil, fmt.Errorf("clash yaml: no proxies")
	}
	var nodes []ProxyNode
	var skipped int
	for _, p := range doc.Proxies {
		n, err := mapProxy(p)
		if err != nil {
			skipped++
			continue
		}
		nodes = append(nodes, *n)
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("clash yaml: no supported proxies (skipped %d)", skipped)
	}
	return nodes, nil
}

func mapProxy(p map[string]any) (*ProxyNode, error) {
	typ := strings.ToLower(strAny(p["type"]))
	node := &ProxyNode{
		Name:              strAny(p["name"]),
		Type:              typ,
		Server:            strAny(p["server"]),
		Port:              intAny(p["port"]),
		UUID:              firstNonEmpty(strAny(p["uuid"]), strAny(p["id"])),
		Password:          strAny(p["password"]),
		Method:            firstNonEmpty(strAny(p["cipher"]), strAny(p["method"])),
		Network:           firstNonEmpty(strings.ToLower(strAny(p["network"])), "tcp"),
		SNI:               firstNonEmpty(strAny(p["sni"]), strAny(p["servername"])),
		Flow:              strAny(p["flow"]),
		SkipVerify:        boolAny(p["skip-cert-verify"]),
		Fingerprint:       firstNonEmpty(strAny(p["client-fingerprint"]), strAny(p["fingerprint"])),
		CongestionControl: firstNonEmpty(strAny(p["congestion-controller"]), strAny(p["congestion_control"])),
		UDPRelayMode:      firstNonEmpty(strAny(p["udp-relay-mode"]), strAny(p["udp_relay_mode"])),
		Obfs:              strAny(p["obfs"]),
		ObfsPassword:      strAny(p["obfs-password"]),
	}
	if alpn := p["alpn"]; alpn != nil {
		node.ALPN = anyStringSlice(alpn)
	}

	switch typ {
	case "ss", "shadowsocks":
		node.Type = "ss"
	case "vmess":
		node.Type = "vmess"
		node.AlterID = intAny(p["alterId"])
		if node.AlterID == 0 {
			node.AlterID = intAny(p["alter-id"])
		}
		node.Security = firstNonEmpty(strAny(p["cipher"]), "auto")
		node.TLS = boolAny(p["tls"])
	case "vless":
		node.Type = "vless"
		node.TLS = boolAny(p["tls"])
		if rs := asMap(p["reality-opts"]); rs != nil {
			node.TLS = true
			node.Security = "reality"
			node.Reality = &RealityOpts{
				PublicKey: strAny(rs["public-key"]),
				ShortID:   strAny(rs["short-id"]),
			}
		} else if node.TLS {
			node.Security = "tls"
		}
	case "trojan":
		node.Type = "trojan"
		node.TLS = true
	case "hysteria2", "hy2":
		node.Type = "hysteria2"
		node.TLS = true
		node.UpMbps = intAny(p["up"])
		node.DownMbps = intAny(p["down"])
	case "tuic":
		node.Type = "tuic"
		node.TLS = true
	case "anytls":
		node.Type = "anytls"
		node.TLS = true
		if node.SNI == "" {
			node.SNI = node.Server
		}
	default:
		return nil, fmt.Errorf("unsupported type %s", typ)
	}

	if opts := asMap(p["ws-opts"]); opts != nil {
		node.Network = "ws"
		node.WSPath = strAny(opts["path"])
		if h := asMap(opts["headers"]); h != nil {
			node.WSHost = firstNonEmpty(strAny(h["Host"]), strAny(h["host"]))
		}
	}
	if opts := asMap(p["grpc-opts"]); opts != nil {
		node.Network = "grpc"
		node.GRPCService = strAny(opts["grpc-service-name"])
	}
	if opts := asMap(p["h2-opts"]); opts != nil {
		node.Network = "http"
		node.HTTPPath = strAny(opts["path"])
		if host := opts["host"]; host != nil {
			hs := anyStringSlice(host)
			if len(hs) > 0 {
				node.HTTPHost = hs[0]
			}
		}
	}
	if node.Name == "" {
		node.Name = node.Server
	}
	if node.Server == "" || node.Port == 0 {
		return nil, fmt.Errorf("missing server/port")
	}
	return node, nil
}

func asMap(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[fmt.Sprint(k)] = val
		}
		return out
	default:
		return nil
	}
}

func anyStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(strAny(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		return splitComma(t)
	default:
		return nil
	}
}

func boolAny(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(t, "true") || t == "1"
	default:
		return false
	}
}
