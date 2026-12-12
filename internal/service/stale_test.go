package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clash2sbox/internal/config"
	"clash2sbox/internal/store"
)

func TestStaleAfter(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	old := now.Add(-25 * time.Hour)
	fresh := now.Add(-2 * time.Hour)
	created := now.Add(-72 * time.Hour)
	recentAttempt := now.Add(-5 * time.Minute)
	oldAttempt := now.Add(-2 * time.Hour)

	tests := []struct {
		name  string
		sub   store.Subscription
		cache *store.Cache
		want  bool
	}{
		{
			name:  "fresh cache is kept",
			sub:   store.Subscription{CreatedAt: created},
			cache: &store.Cache{FetchedAt: fresh},
			want:  false,
		},
		{
			name:  "day-old cache is stale",
			sub:   store.Subscription{CreatedAt: created},
			cache: &store.Cache{FetchedAt: old},
			want:  true,
		},
		{
			name:  "recent failed attempt backs off",
			sub:   store.Subscription{CreatedAt: created, LastFetchAt: &recentAttempt},
			cache: &store.Cache{FetchedAt: old},
			want:  false,
		},
		{
			name:  "old failed attempt retries",
			sub:   store.Subscription{CreatedAt: created, LastFetchAt: &oldAttempt},
			cache: &store.Cache{FetchedAt: old},
			want:  true,
		},
		{
			name:  "new subscription without cache is not stale",
			sub:   store.Subscription{CreatedAt: fresh},
			cache: nil,
			want:  false,
		},
		{
			name:  "old subscription without cache is stale",
			sub:   store.Subscription{CreatedAt: created},
			cache: nil,
			want:  true,
		},
		{
			name:  "newer success keeps it fresh",
			sub:   store.Subscription{CreatedAt: created, LastSuccessAt: &fresh},
			cache: &store.Cache{FetchedAt: old},
			want:  false,
		},
	}
	for _, tc := range tests {
		if got := staleAfter(tc.sub, tc.cache, now, DefaultStaleAge); got != tc.want {
			t.Errorf("%s: staleAfter = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCacheMaxAge(t *testing.T) {
	short := store.Subscription{RefreshIntervalSec: 600}
	if got := cacheMaxAge(short, DefaultStaleAge); got != 10*time.Minute {
		t.Fatalf("short interval: got %v, want 10m", got)
	}
	long := store.Subscription{RefreshIntervalSec: int((48 * time.Hour).Seconds())}
	if got := cacheMaxAge(long, DefaultStaleAge); got != 48*time.Hour {
		t.Fatalf("long interval: got %v, want 48h", got)
	}
	if got := cacheMaxAge(store.Subscription{}, DefaultStaleAge); got != DefaultStaleAge {
		t.Fatalf("zero interval: got %v, want %v", got, DefaultStaleAge)
	}
}

func TestRefreshStaleOnlyTouchesStale(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(st, &config.Config{DefaultUA: "test", FetchTimeout: 5})

	// Loopback URLs are rejected by the SSRF guard: refreshes fail fast without
	// touching the network while still recording last_fetch_at / last_error.
	const badURL = "http://127.0.0.1:1/sub"
	mk := func(name string, enabled bool) *store.Subscription {
		t.Helper()
		sub, err := st.CreateSubscription(store.CreateSubscriptionInput{
			Name: name, URL: badURL, Enabled: &enabled,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return sub
	}
	oldSub := mk("old", true)
	freshSub := mk("fresh", true)
	offSub := mk("off", false)

	caches := []struct {
		sub *store.Subscription
		age time.Duration
	}{
		{oldSub, 30 * time.Hour},
		{freshSub, 2 * time.Hour},
		{offSub, 30 * time.Hour},
	}
	for _, c := range caches {
		cache := store.Cache{
			SubscriptionID: c.sub.ID,
			DecodedBody:    "ss://foo@example.com:443#node",
			SingboxJSON:    "{}",
			NodeCount:      1,
			FetchedAt:      time.Now().UTC().Add(-c.age),
		}
		if err := st.SaveCache(cache); err != nil {
			t.Fatalf("save cache %s: %v", c.sub.Name, err)
		}
	}

	refreshed, err := svc.RefreshStale(context.Background(), 0)
	if err != nil {
		t.Fatalf("RefreshStale: %v", err)
	}
	if refreshed != 0 {
		t.Fatalf("refreshed = %d, want 0 (upstream blocked)", refreshed)
	}

	oldSub, _ = st.GetSubscription(oldSub.ID)
	if oldSub.LastFetchAt == nil {
		t.Fatal("stale subscription was not attempted")
	}
	if !strings.Contains(oldSub.LastError, "ssrf blocked") {
		t.Fatalf("stale subscription last_error = %q, want ssrf blocked", oldSub.LastError)
	}
	freshSub, _ = st.GetSubscription(freshSub.ID)
	if freshSub.LastFetchAt != nil {
		t.Fatal("fresh subscription must not be refreshed")
	}
	offSub, _ = st.GetSubscription(offSub.ID)
	if offSub.LastFetchAt != nil {
		t.Fatal("disabled subscription must not be refreshed")
	}
}
