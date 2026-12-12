package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Subscription struct {
	ID                 int64      `json:"id"`
	UUID               string     `json:"uuid"`
	Name               string     `json:"name"`
	URL                string     `json:"url"`
	UserAgent          string     `json:"user_agent"`
	Enabled            bool       `json:"enabled"`
	RefreshIntervalSec int        `json:"refresh_interval_sec"`
	LastFetchAt        *time.Time `json:"last_fetch_at,omitempty"`
	LastSuccessAt      *time.Time `json:"last_success_at,omitempty"`
	LastError          string     `json:"last_error,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	NodeCount          int        `json:"node_count,omitempty"`
	HasCache           bool       `json:"has_cache,omitempty"`
}

type Cache struct {
	SubscriptionID int64
	RawBody        []byte
	DecodedBody    string
	SingboxJSON    string
	NodeCount      int
	FetchedAt      time.Time
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir data: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping() error {
	return s.db.Ping()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS subscriptions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  uuid TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  refresh_interval_sec INTEGER NOT NULL DEFAULT 0,
  last_fetch_at TEXT,
  last_success_at TEXT,
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscription_cache (
  subscription_id INTEGER PRIMARY KEY,
  raw_body BLOB,
  decoded_body TEXT NOT NULL DEFAULT '',
  singbox_json TEXT NOT NULL DEFAULT '',
  node_count INTEGER NOT NULL DEFAULT 0,
  fetched_at TEXT NOT NULL,
  FOREIGN KEY(subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.ensureColumn("subscriptions", "uuid", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.backfillUUIDs(); err != nil {
		return err
	}
	_, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_subscriptions_uuid ON subscriptions(uuid)`)
	return err
}

func (s *Store) ensureColumn(table, column, decl string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		_ = ctype
		if name == column {
			return nil
		}
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl)
	return err
}

func (s *Store) backfillUUIDs() error {
	rows, err := s.db.Query(`SELECT id FROM subscriptions WHERE uuid IS NULL OR uuid=''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.db.Exec(`UPDATE subscriptions SET uuid=? WHERE id=?`, uuid.NewString(), id); err != nil {
			return err
		}
	}
	return nil
}

const subSelect = `
SELECT s.id, s.uuid, s.name, s.url, s.user_agent, s.enabled, s.refresh_interval_sec,
       s.last_fetch_at, s.last_success_at, s.last_error, s.created_at, s.updated_at,
       COALESCE(c.node_count, 0), CASE WHEN c.subscription_id IS NULL THEN 0 ELSE 1 END
FROM subscriptions s
LEFT JOIN subscription_cache c ON c.subscription_id = s.id`

func (s *Store) ListSubscriptions() ([]Subscription, error) {
	rows, err := s.db.Query(subSelect + ` ORDER BY s.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Subscription
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Store) GetSubscription(id int64) (*Subscription, error) {
	row := s.db.QueryRow(subSelect+` WHERE s.id = ?`, id)
	sub, err := scanSubscription(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *Store) GetSubscriptionByUUID(u string) (*Subscription, error) {
	row := s.db.QueryRow(subSelect+` WHERE s.uuid = ?`, u)
	sub, err := scanSubscription(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSubscription(r rowScanner) (Subscription, error) {
	var sub Subscription
	var enabled int
	var lastFetch, lastSuccess sql.NullString
	var created, updated string
	var hasCache int
	err := r.Scan(
		&sub.ID, &sub.UUID, &sub.Name, &sub.URL, &sub.UserAgent, &enabled, &sub.RefreshIntervalSec,
		&lastFetch, &lastSuccess, &sub.LastError, &created, &updated,
		&sub.NodeCount, &hasCache,
	)
	if err != nil {
		return sub, err
	}
	sub.Enabled = enabled == 1
	sub.HasCache = hasCache == 1
	sub.CreatedAt, _ = time.Parse(time.RFC3339, created)
	sub.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	if lastFetch.Valid {
		t, _ := time.Parse(time.RFC3339, lastFetch.String)
		sub.LastFetchAt = &t
	}
	if lastSuccess.Valid {
		t, _ := time.Parse(time.RFC3339, lastSuccess.String)
		sub.LastSuccessAt = &t
	}
	return sub, nil
}

type CreateSubscriptionInput struct {
	Name               string `json:"name"`
	URL                string `json:"url"`
	UserAgent          string `json:"user_agent"`
	Enabled            *bool  `json:"enabled"`
	RefreshIntervalSec int    `json:"refresh_interval_sec"`
	UUID               string `json:"uuid,omitempty"` // optional restore
}

func (s *Store) CreateSubscription(in CreateSubscriptionInput) (*Subscription, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	token := in.UUID
	if token == "" {
		token = uuid.NewString()
	}
	res, err := s.db.Exec(`
INSERT INTO subscriptions (uuid, name, url, user_agent, enabled, refresh_interval_sec, last_error, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, '', ?, ?)`,
		token, in.Name, in.URL, in.UserAgent, enabled, in.RefreshIntervalSec, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetSubscription(id)
}

type UpdateSubscriptionInput struct {
	Name               *string `json:"name"`
	URL                *string `json:"url"`
	UserAgent          *string `json:"user_agent"`
	Enabled            *bool   `json:"enabled"`
	RefreshIntervalSec *int    `json:"refresh_interval_sec"`
}

func (s *Store) UpdateSubscription(id int64, in UpdateSubscriptionInput) (*Subscription, error) {
	cur, err := s.GetSubscription(id)
	if err != nil || cur == nil {
		return cur, err
	}
	if in.Name != nil {
		cur.Name = *in.Name
	}
	if in.URL != nil {
		cur.URL = *in.URL
	}
	if in.UserAgent != nil {
		cur.UserAgent = *in.UserAgent
	}
	if in.Enabled != nil {
		cur.Enabled = *in.Enabled
	}
	if in.RefreshIntervalSec != nil {
		cur.RefreshIntervalSec = *in.RefreshIntervalSec
	}
	enabled := 0
	if cur.Enabled {
		enabled = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.Exec(`
UPDATE subscriptions SET name=?, url=?, user_agent=?, enabled=?, refresh_interval_sec=?, updated_at=?
WHERE id=?`, cur.Name, cur.URL, cur.UserAgent, enabled, cur.RefreshIntervalSec, now, id)
	if err != nil {
		return nil, err
	}
	return s.GetSubscription(id)
}

func (s *Store) DeleteSubscription(id int64) error {
	_, err := s.db.Exec(`DELETE FROM subscription_cache WHERE subscription_id=?`, id)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM subscriptions WHERE id=?`, id)
	return err
}

func (s *Store) MarkFetch(id int64, fetchErr error) error {
	now := time.Now().UTC().Format(time.RFC3339)
	errMsg := ""
	if fetchErr != nil {
		errMsg = fetchErr.Error()
		_, err := s.db.Exec(`
UPDATE subscriptions SET last_fetch_at=?, last_error=?, updated_at=? WHERE id=?`,
			now, errMsg, now, id)
		return err
	}
	_, err := s.db.Exec(`
UPDATE subscriptions SET last_fetch_at=?, last_success_at=?, last_error='', updated_at=? WHERE id=?`,
		now, now, now, id)
	return err
}

func (s *Store) SaveCache(c Cache) error {
	now := c.FetchedAt.UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
INSERT INTO subscription_cache (subscription_id, raw_body, decoded_body, singbox_json, node_count, fetched_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(subscription_id) DO UPDATE SET
  raw_body=excluded.raw_body,
  decoded_body=excluded.decoded_body,
  singbox_json=excluded.singbox_json,
  node_count=excluded.node_count,
  fetched_at=excluded.fetched_at`,
		c.SubscriptionID, c.RawBody, c.DecodedBody, c.SingboxJSON, c.NodeCount, now)
	return err
}

func (s *Store) GetCache(id int64) (*Cache, error) {
	row := s.db.QueryRow(`
SELECT subscription_id, raw_body, decoded_body, singbox_json, node_count, fetched_at
FROM subscription_cache WHERE subscription_id=?`, id)
	var c Cache
	var fetched string
	var raw []byte
	err := row.Scan(&c.SubscriptionID, &raw, &c.DecodedBody, &c.SingboxJSON, &c.NodeCount, &fetched)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.RawBody = raw
	c.FetchedAt, _ = time.Parse(time.RFC3339, fetched)
	return &c, nil
}

func (s *Store) CountSubscriptions() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM subscriptions`).Scan(&n)
	return n, err
}

func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`
INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Store) ListSettings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) ClearSubscriptions() error {
	if _, err := s.db.Exec(`DELETE FROM subscription_cache`); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM subscriptions`)
	return err
}

type Session struct {
	Token      string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

// hashSessionToken stores only a digest so a DB leak cannot reuse live cookies.
func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateSession(token string, ttl time.Duration) (*Session, error) {
	now := time.Now().UTC()
	sess := &Session{
		Token:      token, // plaintext returned to caller for Set-Cookie only
		CreatedAt:  now,
		ExpiresAt:  now.Add(ttl),
		LastSeenAt: now,
	}
	_, err := s.db.Exec(`
INSERT INTO sessions (token, created_at, expires_at, last_seen_at)
VALUES (?, ?, ?, ?)`,
		hashSessionToken(token),
		sess.CreatedAt.Format(time.RFC3339),
		sess.ExpiresAt.Format(time.RFC3339),
		sess.LastSeenAt.Format(time.RFC3339),
	)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

func (s *Store) GetSession(token string) (*Session, error) {
	row := s.db.QueryRow(`
SELECT token, created_at, expires_at, last_seen_at FROM sessions WHERE token=?`, hashSessionToken(token))
	var sess Session
	var created, expires, lastSeen string
	err := row.Scan(&sess.Token, &created, &expires, &lastSeen)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Keep caller's plaintext token in the struct for Delete/Touch helpers.
	sess.Token = token
	sess.CreatedAt, _ = time.Parse(time.RFC3339, created)
	sess.ExpiresAt, _ = time.Parse(time.RFC3339, expires)
	sess.LastSeenAt, _ = time.Parse(time.RFC3339, lastSeen)
	return &sess, nil
}

// TouchSession extends idle expiry up to absoluteMax from created_at.
// Writes are throttled to at most once per minute.
func (s *Store) TouchSession(token string, idleTTL, absoluteMax time.Duration) error {
	sess, err := s.GetSession(token)
	if err != nil || sess == nil {
		return err
	}
	now := time.Now().UTC()
	if now.Sub(sess.LastSeenAt) < time.Minute {
		return nil
	}
	if idleTTL <= 0 {
		idleTTL = absoluteMax
	}
	expires := now.Add(idleTTL)
	absEnd := sess.CreatedAt.Add(absoluteMax)
	if expires.After(absEnd) {
		expires = absEnd
	}
	_, err = s.db.Exec(`
UPDATE sessions SET last_seen_at=?, expires_at=? WHERE token=?`,
		now.Format(time.RFC3339), expires.Format(time.RFC3339), hashSessionToken(token))
	return err
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=?`, hashSessionToken(token))
	return err
}

func (s *Store) DeleteAllSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions`)
	return err
}

func (s *Store) DeleteExpiredSessions(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now.UTC().Format(time.RFC3339))
	return err
}

func (s *Store) DeleteSettings(keys ...string) error {
	for _, key := range keys {
		if _, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key); err != nil {
			return err
		}
	}
	return nil
}

// ListDueSubscriptions returns enabled subscriptions with refresh_interval_sec > 0
// whose cache is missing or older than the interval.
func (s *Store) ListDueSubscriptions(now time.Time) ([]Subscription, error) {
	subs, err := s.ListSubscriptions()
	if err != nil {
		return nil, err
	}
	var due []Subscription
	for _, sub := range subs {
		if !sub.Enabled || sub.RefreshIntervalSec <= 0 {
			continue
		}
		cache, err := s.GetCache(sub.ID)
		if err != nil {
			continue
		}
		if cache == nil || now.Sub(cache.FetchedAt) >= time.Duration(sub.RefreshIntervalSec)*time.Second {
			due = append(due, sub)
		}
	}
	return due, nil
}
