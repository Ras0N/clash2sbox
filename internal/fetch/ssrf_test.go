package fetch

import (
	"net"
	"testing"
)

func TestValidateFetchURL(t *testing.T) {
	cases := []struct {
		url string
		ok  bool
	}{
		{"https://example.com/sub", true},
		{"http://cdn.example.org/a", true},
		{"ftp://example.com/x", false},
		{"file:///etc/passwd", false},
		{"http://localhost/x", false},
		{"http://127.0.0.1/x", false},
		{"http://[::1]/x", false},
		{"http://192.168.1.1/x", false},
		{"http://10.0.0.1/x", false},
		{"http://169.254.169.254/latest/meta-data", false},
		{"http://0.0.0.0/", false},
	}
	for _, c := range cases {
		err := ValidateFetchURL(c.url)
		if c.ok && err != nil {
			t.Fatalf("%s: want ok, got %v", c.url, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%s: want blocked", c.url)
		}
	}
}

func TestIsPublicIP(t *testing.T) {
	if isPublicIP(net.ParseIP("8.8.8.8")) != true {
		t.Fatal("8.8.8.8 should be public")
	}
	if isPublicIP(net.ParseIP("127.0.0.1")) {
		t.Fatal("loopback")
	}
	if isPublicIP(net.ParseIP("10.1.2.3")) {
		t.Fatal("private")
	}
	if isPublicIP(net.ParseIP("169.254.169.254")) {
		t.Fatal("metadata")
	}
}
