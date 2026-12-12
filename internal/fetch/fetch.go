package fetch

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

type Client struct {
	HTTP      *http.Client
	DefaultUA string
}

func New(defaultUA string, timeoutSec int) *Client {
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		// Ignore HTTP(S)_PROXY so DialContext always dials the URL host (SEC-04).
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			safe := filterPublicIPs(ips)
			if len(safe) == 0 {
				return nil, fmt.Errorf("ssrf blocked: no public IP for host %q", host)
			}
			var last error
			for _, ipa := range safe {
				var target string
				if ip4 := ipa.IP.To4(); ip4 != nil {
					target = net.JoinHostPort(ip4.String(), port)
				} else {
					target = net.JoinHostPort(ipa.IP.String(), port)
				}
				conn, err := dialer.DialContext(ctx, network, target)
				if err == nil {
					return conn, nil
				}
				last = err
			}
			if last == nil {
				last = fmt.Errorf("ssrf blocked: dial failed for %q", host)
			}
			return nil, last
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &Client{
		DefaultUA: defaultUA,
		HTTP: &http.Client{
			Timeout:   time.Duration(timeoutSec) * time.Second,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("too many redirects")
				}
				if err := validateParsedURL(req.URL); err != nil {
					return err
				}
				return nil
			},
		},
	}
}

func (c *Client) Fetch(ctx context.Context, rawURL, userAgent string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rawURL == "" {
		return nil, fmt.Errorf("empty url")
	}
	if err := ValidateFetchURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	ua := userAgent
	if ua == "" {
		ua = c.DefaultUA
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20)) // 16MB
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, fmt.Errorf("upstream status %d: %s", resp.StatusCode, snippet)
	}
	return body, nil
}
