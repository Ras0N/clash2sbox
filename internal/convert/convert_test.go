package convert

import (
	"encoding/json"
	"testing"

	"clash2sbox/internal/clash"
)

func TestBuildSnapshotShape(t *testing.T) {
	nodes := []clash.ProxyNode{
		{Name: "ss1", Type: "ss", Server: "1.1.1.1", Port: 8388, Method: "aes-256-gcm", Password: "p"},
		{Name: "tj1", Type: "trojan", Server: "2.2.2.2", Port: 443, Password: "p", TLS: true, SNI: "2.2.2.2", ALPN: []string{"h2"}},
		{Name: "at1", Type: "anytls", Server: "3.3.3.3", Port: 3343, Password: "p", TLS: true, Fingerprint: "chrome"},
	}
	raw, err := Build(nodes, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	inbounds, _ := cfg["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("want 2 inbounds, got %d", len(inbounds))
	}
	types := map[string]bool{}
	for _, ib := range inbounds {
		types[ib.(map[string]any)["type"].(string)] = true
	}
	if !types["mixed"] || !types["tun"] {
		t.Fatalf("missing mixed/tun: %v", types)
	}
	outbounds, _ := cfg["outbounds"].([]any)
	got := map[string]int{}
	for _, ob := range outbounds {
		m := ob.(map[string]any)
		got[m["type"].(string)]++
		if m["tag"] == nil || m["tag"] == "" {
			t.Fatalf("empty tag: %#v", m)
		}
	}
	if got["shadowsocks"] != 1 || got["trojan"] != 1 || got["anytls"] != 1 {
		t.Fatalf("unexpected outbound types: %v", got)
	}
	if got["selector"] != 1 || got["urltest"] != 1 || got["direct"] != 1 {
		t.Fatalf("missing groups: %v", got)
	}
	// selector must reference non-empty tags
	for _, ob := range outbounds {
		m := ob.(map[string]any)
		if m["type"] == "selector" || m["type"] == "urltest" {
			arr, _ := m["outbounds"].([]any)
			if len(arr) == 0 {
				t.Fatalf("%s missing tags", m["type"])
			}
		}
	}
}

func TestBuildTunOff(t *testing.T) {
	opt := DefaultOptions()
	opt.TunEnabled = false
	raw, err := Build([]clash.ProxyNode{
		{Name: "ss1", Type: "ss", Server: "1.1.1.1", Port: 8388, Method: "aes-256-gcm", Password: "p"},
	}, opt)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	_ = json.Unmarshal(raw, &cfg)
	inbounds := cfg["inbounds"].([]any)
	if len(inbounds) != 1 || inbounds[0].(map[string]any)["type"] != "mixed" {
		t.Fatalf("want only mixed, got %#v", inbounds)
	}
}
