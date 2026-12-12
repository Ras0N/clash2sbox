package service

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"clash2sbox/internal/clash"
	"clash2sbox/internal/config"
	"clash2sbox/internal/convert"
	"clash2sbox/internal/decode"
	"clash2sbox/internal/fetch"
	"clash2sbox/internal/settings"
	"clash2sbox/internal/store"
)

// DefaultStaleAge is the fallback cache lifetime for subscriptions without an
// explicit refresh interval: stale data is refreshed on startup, on admin page
// loads and on /sub/{uuid} access.
const DefaultStaleAge = 24 * time.Hour

const (
	// staleCheckInterval throttles background freshness checks.
	staleCheckInterval = time.Minute
	// staleRetryCooldown avoids hammering an upstream whose last fetch failed.
	staleRetryCooldown = time.Hour
)

type Service struct {
	Store     *store.Store
	Fetch     *fetch.Client
	Config    *config.Config
	StartedAt time.Time

	mu       sync.RWMutex
	app      settings.App
	stopAuto chan struct{}
	autoOnce sync.Once

	refreshMu  sync.Mutex
	refreshing map[int64]*refreshCall

	staleMu        sync.Mutex
	staleRunning   bool
	staleCheckedAt time.Time
}

// refreshCall deduplicates concurrent refreshes of the same subscription.
type refreshCall struct {
	done chan struct{}
	res  *RefreshResult
	err  error
}

func New(st *store.Store, cfg *config.Config) *Service {
	s := &Service{
		Store:      st,
		Fetch:      fetch.New(cfg.DefaultUA, cfg.FetchTimeout),
		Config:     cfg,
		StartedAt:  time.Now(),
		stopAuto:   make(chan struct{}),
		refreshing: make(map[int64]*refreshCall),
	}
	app, err := s.loadAppSettings()
	if err != nil {
		log.Printf("load settings: %v (using defaults)", err)
		app = settings.Default(cfg)
	}
	s.app = app
	s.Fetch.DefaultUA = app.DefaultUA
	s.Config.DefaultUA = app.DefaultUA
	s.Config.MixedListen = app.MixedListen
	s.Config.MixedPort = app.MixedPort
	return s
}

func (s *Service) loadAppSettings() (settings.App, error) {
	raw, err := s.Store.GetSetting(settings.KeyApp)
	if err != nil {
		return settings.App{}, err
	}
	return settings.Decode(raw, s.Config)
}

func (s *Service) AppSettings() settings.App {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.app
}

func (s *Service) UpdateAppSettings(in settings.App) (settings.App, error) {
	in = in.Normalize(s.Config)
	raw, err := settings.Encode(in)
	if err != nil {
		return settings.App{}, err
	}
	if err := s.Store.SetSetting(settings.KeyApp, raw); err != nil {
		return settings.App{}, err
	}
	s.mu.Lock()
	s.app = in
	s.Fetch.DefaultUA = in.DefaultUA
	s.Config.DefaultUA = in.DefaultUA
	s.Config.MixedListen = in.MixedListen
	s.Config.MixedPort = in.MixedPort
	s.mu.Unlock()

	// Rebuild cached configs with new template options (no upstream fetch).
	_ = s.RebuildAllFromCache()
	return in, nil
}

func (s *Service) convertOpts() convert.Options {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.app.ConvertOptions()
}

type RefreshResult struct {
	NodeCount   int    `json:"node_count"`
	SingboxJSON string `json:"-"`
	FromCache   bool   `json:"from_cache,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (s *Service) fetchTimeout() time.Duration {
	sec := 30
	if s.Config != nil && s.Config.FetchTimeout > 0 {
		sec = s.Config.FetchTimeout
	}
	return time.Duration(sec) * time.Second
}

// Refresh fetches the upstream subscription, converts it and stores the cache.
// Concurrent calls for the same subscription share a single upstream fetch.
func (s *Service) Refresh(ctx context.Context, id int64) (*RefreshResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.refreshMu.Lock()
	if call, ok := s.refreshing[id]; ok {
		s.refreshMu.Unlock()
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &refreshCall{done: make(chan struct{})}
	s.refreshing[id] = call
	s.refreshMu.Unlock()

	defer func() {
		close(call.done)
		s.refreshMu.Lock()
		delete(s.refreshing, id)
		s.refreshMu.Unlock()
	}()
	call.res, call.err = s.refreshSubscription(ctx, id)
	return call.res, call.err
}

func (s *Service) refreshSubscription(ctx context.Context, id int64) (*RefreshResult, error) {
	sub, err := s.Store.GetSubscription(id)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return nil, fmt.Errorf("subscription not found")
	}

	if err := fetch.ValidateFetchURL(sub.URL); err != nil {
		_ = s.Store.MarkFetch(id, err)
		return nil, err
	}
	raw, err := s.Fetch.Fetch(ctx, sub.URL, firstNonEmpty(sub.UserAgent, s.AppSettings().DefaultUA))
	if err != nil {
		_ = s.Store.MarkFetch(id, err)
		return nil, err
	}

	decoded, err := decode.Normalize(raw)
	if err != nil {
		_ = s.Store.MarkFetch(id, err)
		return nil, err
	}

	nodes, err := clash.ParseSubscription(decoded)
	if err != nil {
		_ = s.Store.MarkFetch(id, err)
		return nil, err
	}

	jsonBytes, err := convert.Build(nodes, s.convertOpts())
	if err != nil {
		_ = s.Store.MarkFetch(id, err)
		return nil, err
	}

	cache := store.Cache{
		SubscriptionID: id,
		RawBody:        raw,
		DecodedBody:    decoded,
		SingboxJSON:    string(jsonBytes),
		NodeCount:      len(nodes),
		FetchedAt:      time.Now().UTC(),
	}
	if err := s.Store.SaveCache(cache); err != nil {
		return nil, err
	}
	if err := s.Store.MarkFetch(id, nil); err != nil {
		return nil, err
	}

	return &RefreshResult{
		NodeCount:   len(nodes),
		SingboxJSON: string(jsonBytes),
	}, nil
}

// RebuildFromCache re-converts using cached decoded body without fetching upstream.
func (s *Service) RebuildFromCache(id int64) error {
	cache, err := s.Store.GetCache(id)
	if err != nil {
		return err
	}
	if cache == nil || cache.DecodedBody == "" {
		return fmt.Errorf("no cache for subscription %d", id)
	}
	nodes, err := clash.ParseSubscription(cache.DecodedBody)
	if err != nil {
		return err
	}
	jsonBytes, err := convert.Build(nodes, s.convertOpts())
	if err != nil {
		return err
	}
	cache.SingboxJSON = string(jsonBytes)
	cache.NodeCount = len(nodes)
	return s.Store.SaveCache(*cache)
}

func (s *Service) RebuildAllFromCache() error {
	subs, err := s.Store.ListSubscriptions()
	if err != nil {
		return err
	}
	var first error
	for _, sub := range subs {
		if err := s.RebuildFromCache(sub.ID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// GetSingboxConfig returns converted JSON, refreshing if needed.
// On upstream failure, returns cached config when available.
func (s *Service) GetSingboxConfig(ctx context.Context, id int64, forceRefresh bool) (jsonBody string, fromCache bool, err error) {
	sub, err := s.Store.GetSubscription(id)
	if err != nil {
		return "", false, err
	}
	if sub == nil {
		return "", false, fmt.Errorf("subscription not found")
	}
	return s.getSingboxConfigFor(ctx, sub, forceRefresh)
}

func (s *Service) GetSingboxConfigByUUID(ctx context.Context, u string, forceRefresh bool) (jsonBody string, fromCache bool, err error) {
	sub, err := s.Store.GetSubscriptionByUUID(u)
	if err != nil {
		return "", false, err
	}
	if sub == nil {
		return "", false, fmt.Errorf("subscription not found")
	}
	return s.getSingboxConfigFor(ctx, sub, forceRefresh)
}

func (s *Service) getSingboxConfigFor(ctx context.Context, sub *store.Subscription, forceRefresh bool) (jsonBody string, fromCache bool, err error) {
	if !sub.Enabled {
		return "", false, fmt.Errorf("subscription disabled")
	}

	needRefresh := forceRefresh
	cache, _ := s.Store.GetCache(sub.ID)
	if cache == nil {
		needRefresh = true
	} else if time.Since(cache.FetchedAt) > cacheMaxAge(*sub, DefaultStaleAge) {
		needRefresh = true
	}

	if needRefresh {
		res, rerr := s.Refresh(ctx, sub.ID)
		if rerr == nil {
			return res.SingboxJSON, false, nil
		}
		if cache != nil && cache.SingboxJSON != "" {
			return cache.SingboxJSON, true, nil
		}
		return "", false, rerr
	}
	return cache.SingboxJSON, true, nil
}

type BackupSubscription struct {
	UUID               string `json:"uuid"`
	Name               string `json:"name"`
	URL                string `json:"url"`
	UserAgent          string `json:"user_agent"`
	Enabled            bool   `json:"enabled"`
	RefreshIntervalSec int    `json:"refresh_interval_sec"`
}

type Backup struct {
	Version       int                  `json:"version"`
	ExportedAt    time.Time            `json:"exported_at"`
	Settings      settings.App         `json:"settings"`
	Subscriptions []BackupSubscription `json:"subscriptions"`
}

func (s *Service) ExportBackup() (*Backup, error) {
	subs, err := s.Store.ListSubscriptions()
	if err != nil {
		return nil, err
	}
	out := &Backup{
		Version:       1,
		ExportedAt:    time.Now().UTC(),
		Settings:      s.AppSettings(),
		Subscriptions: make([]BackupSubscription, 0, len(subs)),
	}
	for _, sub := range subs {
		out.Subscriptions = append(out.Subscriptions, BackupSubscription{
			UUID:               sub.UUID,
			Name:               sub.Name,
			URL:                sub.URL,
			UserAgent:          sub.UserAgent,
			Enabled:            sub.Enabled,
			RefreshIntervalSec: sub.RefreshIntervalSec,
		})
	}
	return out, nil
}

type ImportOptions struct {
	Replace bool `json:"replace"` // clear existing subscriptions first
}

func (s *Service) ImportBackup(ctx context.Context, b Backup, opt ImportOptions) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if b.Version == 0 {
		b.Version = 1
	}
	if _, err := s.UpdateAppSettings(b.Settings); err != nil {
		return 0, err
	}
	if opt.Replace {
		if err := s.Store.ClearSubscriptions(); err != nil {
			return 0, err
		}
	}
	n := 0
	for _, item := range b.Subscriptions {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if item.URL == "" {
			continue
		}
		if err := fetch.ValidateFetchURL(item.URL); err != nil {
			return n, fmt.Errorf("subscription %q: %w", item.Name, err)
		}
		enabled := item.Enabled
		in := store.CreateSubscriptionInput{
			UUID:               item.UUID,
			Name:               item.Name,
			URL:                item.URL,
			UserAgent:          item.UserAgent,
			Enabled:            &enabled,
			RefreshIntervalSec: item.RefreshIntervalSec,
		}
		if in.Name == "" {
			in.Name = "subscription"
		}
		// If UUID already exists and not replacing, skip create of duplicate UUID.
		if item.UUID != "" {
			if existing, _ := s.Store.GetSubscriptionByUUID(item.UUID); existing != nil && !opt.Replace {
				continue
			}
		}
		sub, err := s.Store.CreateSubscription(in)
		if err != nil {
			return n, err
		}
		fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout())
		_, _ = s.Refresh(fetchCtx, sub.ID)
		cancel()
		n++
	}
	return n, nil
}

type NodeInfo struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Server string `json:"server"`
	Port   int    `json:"port"`
}

func (s *Service) ListNodes(id int64) ([]NodeInfo, error) {
	cache, err := s.Store.GetCache(id)
	if err != nil {
		return nil, err
	}
	if cache == nil || cache.DecodedBody == "" {
		return nil, fmt.Errorf("no cache; refresh first")
	}
	nodes, err := clash.ParseSubscription(cache.DecodedBody)
	if err != nil {
		return nil, err
	}
	out := make([]NodeInfo, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, NodeInfo{
			Name:   n.Name,
			Type:   n.Type,
			Server: n.Server,
			Port:   n.Port,
		})
	}
	return out, nil
}

// StartAutoRefresh periodically refreshes due subscriptions.
func (s *Service) StartAutoRefresh(interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	s.autoOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-s.stopAuto:
					return
				case <-ticker.C:
					s.refreshDue()
				}
			}
		}()
	})
}

func (s *Service) StopAutoRefresh() {
	select {
	case <-s.stopAuto:
	default:
		close(s.stopAuto)
	}
}

func (s *Service) refreshDue() {
	due, err := s.Store.ListDueSubscriptions(time.Now())
	if err != nil || len(due) == 0 {
		return
	}
	for _, sub := range due {
		ctx, cancel := context.WithTimeout(context.Background(), s.fetchTimeout())
		_, err := s.Refresh(ctx, sub.ID)
		cancel()
		if err != nil {
			log.Printf("auto-refresh #%d failed: %v", sub.ID, err)
		} else {
			log.Printf("auto-refresh #%d ok", sub.ID)
		}
	}
}

// RefreshStaleAsync checks all enabled subscriptions in the background and
// refreshes any whose data is older than its refresh interval, or than the
// daily default when no interval is configured. It returns immediately;
// checks never run concurrently and are throttled.
func (s *Service) RefreshStaleAsync() {
	now := time.Now()
	s.staleMu.Lock()
	if s.staleRunning || now.Sub(s.staleCheckedAt) < staleCheckInterval {
		s.staleMu.Unlock()
		return
	}
	s.staleRunning = true
	s.staleCheckedAt = now
	s.staleMu.Unlock()

	go func() {
		defer func() {
			s.staleMu.Lock()
			s.staleRunning = false
			s.staleMu.Unlock()
		}()
		n, err := s.RefreshStale(context.Background(), DefaultStaleAge)
		if err != nil {
			log.Printf("stale refresh: %v", err)
			return
		}
		if n > 0 {
			log.Printf("stale refresh: %d subscription(s) updated", n)
		}
	}()
}

// RefreshStale refreshes every enabled subscription whose data is older than
// its refresh interval, falling back to maxAge (0 means DefaultStaleAge) when
// no interval is configured. Failures are recorded on the subscription and do
// not abort the sweep.
func (s *Service) RefreshStale(ctx context.Context, maxAge time.Duration) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxAge <= 0 {
		maxAge = DefaultStaleAge
	}
	subs, err := s.Store.ListSubscriptions()
	if err != nil {
		return 0, err
	}
	refreshed := 0
	for _, sub := range subs {
		if err := ctx.Err(); err != nil {
			return refreshed, err
		}
		if !sub.Enabled {
			continue
		}
		cache, err := s.Store.GetCache(sub.ID)
		if err != nil || !staleAfter(sub, cache, time.Now(), cacheMaxAge(sub, maxAge)) {
			continue
		}
		fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout())
		_, rerr := s.Refresh(fetchCtx, sub.ID)
		cancel()
		if rerr != nil {
			log.Printf("stale refresh #%d (%s) failed: %v", sub.ID, sub.Name, rerr)
			continue
		}
		refreshed++
	}
	return refreshed, nil
}

// staleAfter reports whether the subscription's last good data is older than
// maxAge, while backing off from upstreams whose last fetch attempt failed.
func staleAfter(sub store.Subscription, cache *store.Cache, now time.Time, maxAge time.Duration) bool {
	lastData := time.Time{}
	if cache != nil {
		lastData = cache.FetchedAt
	}
	if sub.LastSuccessAt != nil && sub.LastSuccessAt.After(lastData) {
		lastData = *sub.LastSuccessAt
	}
	if lastData.IsZero() {
		lastData = sub.CreatedAt
	}
	if now.Sub(lastData) < maxAge {
		return false
	}
	if sub.LastFetchAt != nil && now.Sub(*sub.LastFetchAt) < staleRetryCooldown {
		return false
	}
	return true
}

// cacheMaxAge returns the explicit refresh interval when configured; otherwise
// the fallback maxAge applies.
func cacheMaxAge(sub store.Subscription, maxAge time.Duration) time.Duration {
	if sub.RefreshIntervalSec <= 0 {
		return maxAge
	}
	return time.Duration(sub.RefreshIntervalSec) * time.Second
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
