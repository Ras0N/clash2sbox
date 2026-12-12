package clash

import (
	"encoding/base64"
	"testing"
)

func TestParseSSAndVMess(t *testing.T) {
	ss := "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:password@example.com:8388")) + "#node-ss"
	vmPayload := `{"v":"2","ps":"vm-node","add":"1.2.3.4","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","net":"ws","type":"none","host":"example.com","path":"/ws","tls":"tls"}`
	vm := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmPayload))

	body := ss + "\n" + vm
	nodes, err := ParseURIList(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 {
		t.Fatalf("want 2 nodes, got %d", len(nodes))
	}
	if nodes[0].Type != "ss" || nodes[0].Server != "example.com" || nodes[0].Port != 8388 {
		t.Fatalf("unexpected ss node: %+v", nodes[0])
	}
	if nodes[1].Type != "vmess" || nodes[1].Server != "1.2.3.4" || !nodes[1].TLS {
		t.Fatalf("unexpected vmess node: %+v", nodes[1])
	}
}
