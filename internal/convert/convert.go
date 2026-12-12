package convert

import (
	"encoding/json"
	"fmt"
	"strings"

	"clash2sbox/internal/clash"
)

type Options struct {
	MixedEnabled     bool
	MixedListen      string
	MixedPort        int
	TunEnabled       bool
	TunInterface     string
	TunStack         string
	TunAutoRoute     bool
	TunStrictRoute   bool
	LogLevel         string
	RemoteDNS        string
	LocalDNS         string
	IncludeCNDirect  bool
}

func DefaultOptions() Options {
	return Options{
		MixedEnabled:   true,
		MixedListen:    "127.0.0.1",
		MixedPort:      2080,
		TunEnabled:     true,
		TunInterface:   "sb-tun",
		TunStack:       "mixed",
		TunAutoRoute:   true,
		TunStrictRoute: true,
		LogLevel:       "info",
		RemoteDNS:      "8.8.8.8",
		LocalDNS:       "223.5.5.5",
		IncludeCNDirect: true,
	}
}

// Build generates a full sing-box 1.14+ config JSON.
func Build(nodes []clash.ProxyNode, opt Options) ([]byte, error) {
	def := DefaultOptions()
	if opt.MixedListen == "" {
		opt.MixedListen = def.MixedListen
	}
	if opt.MixedPort == 0 {
		opt.MixedPort = def.MixedPort
	}
	if opt.TunInterface == "" {
		opt.TunInterface = def.TunInterface
	}
	if opt.TunStack == "" {
		opt.TunStack = def.TunStack
	}
	if opt.LogLevel == "" {
		opt.LogLevel = def.LogLevel
	}
	if opt.RemoteDNS == "" {
		opt.RemoteDNS = def.RemoteDNS
	}
	if opt.LocalDNS == "" {
		opt.LocalDNS = def.LocalDNS
	}
	if !opt.MixedEnabled && !opt.TunEnabled {
		// Keep at least mixed so config remains usable.
		opt.MixedEnabled = true
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("no nodes to convert")
	}

	outbounds := make([]map[string]any, 0, len(nodes)+4)
	tags := make([]string, 0, len(nodes))
	used := map[string]int{}
	skipped := 0

	for _, n := range nodes {
		ob, err := outboundFromNode(n, used)
		if err != nil {
			skipped++
			continue
		}
		tag, _ := ob["tag"].(string)
		outbounds = append(outbounds, ob)
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return nil, fmt.Errorf("no convertible nodes (skipped %d)", skipped)
	}

	outbounds = append(outbounds,
		map[string]any{
			"type":                        "urltest",
			"tag":                         "auto",
			"outbounds":                   tags,
			"url":                         "https://www.gstatic.com/generate_204",
			"interval":                    "3m",
			"tolerance":                   50,
			"interrupt_exist_connections": true,
		},
		map[string]any{
			"type":                        "selector",
			"tag":                         "proxy",
			"outbounds":                   append([]string{"auto"}, tags...),
			"default":                     "auto",
			"interrupt_exist_connections": true,
		},
		map[string]any{"type": "direct", "tag": "direct"},
	)

	inbounds := make([]any, 0, 2)
	if opt.MixedEnabled {
		inbounds = append(inbounds, map[string]any{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      opt.MixedListen,
			"listen_port": opt.MixedPort,
		})
	}
	if opt.TunEnabled {
		inbounds = append(inbounds, map[string]any{
			"type":           "tun",
			"tag":            "tun-in",
			"interface_name": opt.TunInterface,
			"address":        []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"mtu":            1500,
			"auto_route":     opt.TunAutoRoute,
			"strict_route":   opt.TunStrictRoute,
			"stack":          opt.TunStack,
		})
	}

	dnsRules := []any{}
	routeRules := []any{
		map[string]any{"action": "sniff"},
		map[string]any{"protocol": "dns", "action": "hijack-dns"},
		map[string]any{"ip_is_private": true, "outbound": "direct"},
	}
	if opt.IncludeCNDirect {
		dnsRules = append(dnsRules, map[string]any{
			"domain_suffix": []string{".cn", ".中国"},
			"server":        "local",
		})
	}

	cfg := map[string]any{
		"log": map[string]any{
			"level":     opt.LogLevel,
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers": []any{
				map[string]any{
					"tag":    "remote",
					"type":   "https",
					"server": opt.RemoteDNS,
					"detour": "proxy",
				},
				// local DNS dials directly by default in sing-box 1.12+/1.14;
				// do not set detour:"direct" or official clients reject startup.
				map[string]any{
					"tag":    "local",
					"type":   "https",
					"server": opt.LocalDNS,
				},
			},
			"rules":    dnsRules,
			"final":    "remote",
			"strategy": "prefer_ipv4",
			// independent_cache removed: deprecated in 1.14, removed in 1.16;
			// cache is always keyed by transport now.
		},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route": map[string]any{
			"rules":                   routeRules,
			"final":                   "proxy",
			"auto_detect_interface":   true,
			"default_domain_resolver": "local",
		},
		"experimental": map[string]any{
			"cache_file": map[string]any{
				"enabled": true,
				"path":    "cache.db",
			},
		},
	}

	return json.MarshalIndent(cfg, "", "  ")
}

func outboundFromNode(n clash.ProxyNode, used map[string]int) (map[string]any, error) {
	tag := uniqueTag(n.Name, used)
	switch n.Type {
	case "ss":
		ob := map[string]any{
			"type":        "shadowsocks",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"method":      n.Method,
			"password":    n.Password,
		}
		return ob, nil
	case "vmess":
		ob := map[string]any{
			"type":        "vmess",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"uuid":        n.UUID,
			"security":    first(n.Security, "auto"),
			"alter_id":    n.AlterID,
		}
		applyTransport(ob, n)
		applyTLS(ob, n)
		return ob, nil
	case "vless":
		ob := map[string]any{
			"type":        "vless",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"uuid":        n.UUID,
		}
		if n.Flow != "" {
			ob["flow"] = n.Flow
		}
		if n.PacketEncoding != "" {
			ob["packet_encoding"] = n.PacketEncoding
		}
		applyTransport(ob, n)
		applyTLS(ob, n)
		return ob, nil
	case "trojan":
		ob := map[string]any{
			"type":        "trojan",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"password":    n.Password,
		}
		applyTransport(ob, n)
		applyTLS(ob, n)
		return ob, nil
	case "hysteria2":
		ob := map[string]any{
			"type":        "hysteria2",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"password":    n.Password,
		}
		if n.Obfs != "" {
			ob["obfs"] = map[string]any{
				"type":     n.Obfs,
				"password": n.ObfsPassword,
			}
		}
		applyTLS(ob, n)
		return ob, nil
	case "tuic":
		ob := map[string]any{
			"type":        "tuic",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"uuid":        n.UUID,
			"password":    n.Password,
		}
		if n.CongestionControl != "" {
			ob["congestion_control"] = n.CongestionControl
		}
		if n.UDPRelayMode != "" {
			ob["udp_relay_mode"] = n.UDPRelayMode
		}
		applyTLS(ob, n)
		return ob, nil
	case "anytls":
		ob := map[string]any{
			"type":        "anytls",
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
			"password":    n.Password,
		}
		applyTLS(ob, n)
		return ob, nil
	default:
		return nil, fmt.Errorf("unsupported type %s", n.Type)
	}
}

func applyTransport(ob map[string]any, n clash.ProxyNode) {
	switch strings.ToLower(n.Network) {
	case "ws", "websocket":
		transport := map[string]any{
			"type": "ws",
			"path": first(n.WSPath, "/"),
		}
		if n.WSHost != "" {
			transport["headers"] = map[string]any{"Host": n.WSHost}
		}
		ob["transport"] = transport
	case "grpc":
		ob["transport"] = map[string]any{
			"type":         "grpc",
			"service_name": n.GRPCService,
		}
	case "http", "h2":
		transport := map[string]any{
			"type": "http",
			"path": first(n.HTTPPath, "/"),
		}
		if n.HTTPHost != "" {
			transport["host"] = []string{n.HTTPHost}
		}
		ob["transport"] = transport
	}
}

func applyTLS(ob map[string]any, n clash.ProxyNode) {
	needTLS := n.TLS || n.Security == "tls" || n.Security == "reality" ||
		n.Type == "trojan" || n.Type == "hysteria2" || n.Type == "tuic" || n.Type == "anytls"
	if !needTLS {
		return
	}
	tls := map[string]any{
		"enabled":     true,
		"server_name": first(n.SNI, n.Server),
		"insecure":    n.SkipVerify,
	}
	if len(n.ALPN) > 0 {
		tls["alpn"] = n.ALPN
	}
	if n.Fingerprint != "" {
		tls["utls"] = map[string]any{
			"enabled":     true,
			"fingerprint": n.Fingerprint,
		}
	}
	if n.Security == "reality" && n.Reality != nil {
		tls["reality"] = map[string]any{
			"enabled":    true,
			"public_key": n.Reality.PublicKey,
			"short_id":   n.Reality.ShortID,
		}
		if _, ok := tls["utls"]; !ok {
			tls["utls"] = map[string]any{
				"enabled":     true,
				"fingerprint": first(n.Fingerprint, "chrome"),
			}
		}
	}
	ob["tls"] = tls
}

func uniqueTag(name string, used map[string]int) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "node"
	}
	base := name
	if c, ok := used[base]; ok {
		used[base] = c + 1
		return fmt.Sprintf("%s-%d", base, c+1)
	}
	used[base] = 1
	return base
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
