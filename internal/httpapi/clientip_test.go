package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIPDirect(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.9:54321"
	r.Header.Set("X-Real-IP", "198.51.100.1")
	if got := clientIP(r, false); got != "203.0.113.9" {
		t.Fatalf("trust off: got %s", got)
	}
}

func TestClientIPTrustedProxyXRealIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("X-Real-IP", "198.51.100.7")
	if got := clientIP(r, true); got != "198.51.100.7" {
		t.Fatalf("got %s", got)
	}
}

func TestClientIPTrustedProxyXFFRightmost(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.2:80"
	// Spoofed leftmost + real client appended by proxy as rightmost.
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.50")
	if got := clientIP(r, true); got != "203.0.113.50" {
		t.Fatalf("got %s", got)
	}
}

func TestClientIPIgnoresSpoofFromUntrustedPeer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.9:9999"
	r.Header.Set("X-Real-IP", "1.2.3.4")
	if got := clientIP(r, true); got != "203.0.113.9" {
		t.Fatalf("must ignore spoofed header from public peer, got %s", got)
	}
}

func TestClientIPRejectsLoopbackForwarded(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.2:80"
	r.Header.Set("X-Real-IP", "127.0.0.1")
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	if got := clientIP(r, true); got != "10.0.0.2" {
		t.Fatalf("must ignore loopback forwarded IP, got %s", got)
	}
}

func TestIsLocalRequestPeerOnly(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.9:9999"
	r.Header.Set("X-Real-IP", "127.0.0.1")
	if isLocalRequest(r) {
		t.Fatal("forwarded loopback must not make request local")
	}
	r.RemoteAddr = "127.0.0.1:12345"
	if !isLocalRequest(r) {
		t.Fatal("direct loopback peer must be local")
	}
}
