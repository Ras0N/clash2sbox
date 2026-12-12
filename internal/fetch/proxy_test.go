package fetch

import (
	"context"
	"net/http"
	"testing"
)

func TestTransportProxyNil(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("http_proxy", "http://127.0.0.1:9")
	t.Setenv("https_proxy", "http://127.0.0.1:9")

	c := New("test-ua", 5)
	tr, ok := c.HTTP.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected *http.Transport")
	}
	if tr.Proxy != nil {
		t.Fatal("Proxy must be nil so HTTP(S)_PROXY cannot bypass SSRF")
	}
}

func TestFetchBlocksMetadataEvenWithProxyEnv(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	c := New("test-ua", 5)
	_, err := c.Fetch(context.Background(), "http://169.254.169.254/latest/meta-data", "")
	if err == nil {
		t.Fatal("expected metadata URL blocked")
	}
}
