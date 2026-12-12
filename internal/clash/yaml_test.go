package clash

import "testing"

func TestParseClashYAMLAnyTLSTrojan(t *testing.T) {
	body := `
proxies:
  - name: t1
    type: trojan
    server: a.example.com
    port: 443
    password: pass
    alpn:
      - h2
      - http/1.1
    udp: true
  - name: a1
    type: anytls
    server: b.example.com
    port: 3343
    password: pass2
    client-fingerprint: random
    udp: true
  - name: h1
    type: hysteria2
    server: c.example.com
    port: 3443
    password: pass3
    sni: c.example.com
`
	nodes, err := ParseClashYAML(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 3 {
		t.Fatalf("want 3 nodes, got %d", len(nodes))
	}
	if nodes[0].Type != "trojan" || len(nodes[0].ALPN) != 2 {
		t.Fatalf("trojan alpn: %+v", nodes[0])
	}
	if nodes[1].Type != "anytls" || nodes[1].Fingerprint != "random" {
		t.Fatalf("anytls: %+v", nodes[1])
	}
	if nodes[2].Type != "hysteria2" || nodes[2].SNI != "c.example.com" {
		t.Fatalf("hysteria2: %+v", nodes[2])
	}
}
