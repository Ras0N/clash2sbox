package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"clash2sbox/internal/config"
	"clash2sbox/internal/service"
)

func TestOriginAllowedSameHost(t *testing.T) {
	s := &Server{Svc: &service.Service{Config: &config.Config{TrustProxy: true}}}
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1089/api/me", nil)
	r.Host = "127.0.0.1:1089"
	r.RemoteAddr = "127.0.0.1:1"
	if !s.originAllowed("http://127.0.0.1:1089", r) {
		t.Fatal("same host should allow")
	}
	if s.originAllowed("https://evil.example", r) {
		t.Fatal("foreign origin must deny")
	}
}

func TestOriginAllowedForwardedHost(t *testing.T) {
	s := &Server{Svc: &service.Service{Config: &config.Config{TrustProxy: true}}}
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1089/api/me", nil)
	r.Host = "127.0.0.1:1089"
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-Host", "clash.example.com")
	if !s.originAllowed("https://clash.example.com", r) {
		t.Fatal("trusted forwarded host should allow")
	}
}
