package httpapi

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"clash2sbox/internal/auth"
	"clash2sbox/internal/fetch"
	"clash2sbox/internal/service"
	"clash2sbox/internal/settings"
	"clash2sbox/internal/store"
	"clash2sbox/web"
)

const (
	appVersion    = "0.4.0"
	maxJSONBody   = 1 << 20  // 1 MiB ordinary JSON APIs
	maxBackupBody = 16 << 20 // 16 MiB backup import
)

type Server struct {
	Svc       *service.Service
	mux       *http.ServeMux
	authLimit *ipLimiter
	gate      *concurrencyGate
}

func New(svc *service.Service) *Server {
	s := &Server{
		Svc:       svc,
		mux:       http.NewServeMux(),
		authLimit: newIPLimiter(),
		gate:      newConcurrencyGate(auth.MaxConcurrent()),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = s.requestLog(h)
	h = s.authMiddleware(h)
	h = s.limitMiddleware(h) // IP auth rate limit + non-loopback concurrency
	h = s.cors(h)
	return h
}

// LimitInfo exposes runtime limiter settings for logs / status.
func (s *Server) LimitInfo() (maxConcurrent int, argonMiB int, budgetMiB int) {
	return int(s.gate.Max()), auth.MemoryMiB(), auth.MemoryBudgetMiB
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/me", s.handleMe)
	s.mux.HandleFunc("POST /api/setup", s.handleSetup)
	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/auth/settings", s.handleGetAuthSettings)
	s.mux.HandleFunc("PUT /api/auth/settings", s.handlePutAuthSettings)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("GET /api/backup", s.handleExportBackup)
	s.mux.HandleFunc("POST /api/backup", s.handleImportBackup)
	s.mux.HandleFunc("GET /api/subscriptions", s.handleListSubs)
	s.mux.HandleFunc("POST /api/subscriptions", s.handleCreateSub)
	s.mux.HandleFunc("GET /api/subscriptions/{id}", s.handleGetSub)
	s.mux.HandleFunc("PUT /api/subscriptions/{id}", s.handleUpdateSub)
	s.mux.HandleFunc("DELETE /api/subscriptions/{id}", s.handleDeleteSub)
	s.mux.HandleFunc("POST /api/subscriptions/{id}/refresh", s.handleRefreshSub)
	s.mux.HandleFunc("GET /api/subscriptions/{id}/preview", s.handlePreviewSub)
	s.mux.HandleFunc("GET /api/subscriptions/{id}/nodes", s.handleNodes)
	s.mux.HandleFunc("GET /sub/{uuid}", s.handleSubscribe)

	s.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	static, err := fs.Sub(web.FS, ".")
	if err == nil {
		fileServer := http.FileServer(http.FS(static))
		s.mux.Handle("GET /", fileServer)
		s.mux.Handle("GET /index.html", fileServer)
		s.mux.Handle("GET /login.html", fileServer)
		s.mux.Handle("GET /setup.html", fileServer)
		s.mux.Handle("GET /forgot.html", fileServer)
		s.mux.Handle("GET /status.html", fileServer)
		s.mux.Handle("GET /app.js", fileServer)
		s.mux.Handle("GET /auth.js", fileServer)
		s.mux.Handle("GET /style.css", fileServer)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := s.Svc.Store.Ping() == nil
	app := s.Svc.AppSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"db_ok":   dbOK,
		"version": appVersion,
		"uptime":  time.Since(s.Svc.StartedAt).String(),
		"ua":      app.DefaultUA,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	count, _ := s.Svc.Store.CountSubscriptions()
	subs, _ := s.Svc.Store.ListSubscriptions()
	var lastSuccess *time.Time
	enabled := 0
	cached := 0
	nodes := 0
	for _, sub := range subs {
		if sub.Enabled {
			enabled++
		}
		if sub.HasCache {
			cached++
			nodes += sub.NodeCount
		}
		if sub.LastSuccessAt != nil {
			if lastSuccess == nil || sub.LastSuccessAt.After(*lastSuccess) {
				t := *sub.LastSuccessAt
				lastSuccess = &t
			}
		}
	}
	auth := s.Svc.AuthSettings()
	app := s.Svc.AppSettings()
	dbOK := s.Svc.Store.Ping() == nil
	started := s.Svc.StartedAt.UTC()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 dbOK,
		"listen_ok":          dbOK && s.Svc.Config.ListenAddr != "",
		"subscription_count": count,
		"enabled_count":      enabled,
		"cached_count":       cached,
		"node_total":         nodes,
		"started_at":         started.Format(time.RFC3339),
		"uptime":             time.Since(s.Svc.StartedAt).Truncate(time.Second).String(),
		"uptime_seconds":     int64(time.Since(s.Svc.StartedAt).Seconds()),
		"last_success_at":    lastSuccess,
		"version":            appVersion,
		"auth_enabled":       auth.Enabled,
		"guest_enabled":      auth.GuestEnabled,
		// Non-sensitive summary (no bind address / IP:port).
		"default_ua":    app.DefaultUA,
		"mixed_enabled": app.MixedEnabled,
		"tun_enabled":   app.TunEnabled,
		"tun_stack":     app.TunStack,
		"log_level":     app.LogLevel,
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Svc.AppSettings())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var in settings.App
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.Svc.UpdateAppSettings(in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExportBackup(w http.ResponseWriter, r *http.Request) {
	b, err := s.Svc.ExportBackup()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="clash2sbox-backup.json"`)
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleImportBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupBody)
	var req struct {
		service.Backup
		Replace bool `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.Svc.ImportBackup(r.Context(), req.Backup, service.ImportOptions{Replace: req.Replace})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": n,
		"replace":  req.Replace,
	})
}

func (s *Server) handleListSubs(w http.ResponseWriter, r *http.Request) {
	// Admin page opened: refresh subscriptions with day-old cache in the background.
	s.Svc.RefreshStaleAsync()
	subs, err := s.Svc.Store.ListSubscriptions()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if subs == nil {
		subs = []store.Subscription{}
	}
	writeJSON(w, http.StatusOK, subs)
}

func (s *Server) handleCreateSub(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var in store.CreateSubscriptionInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimSpace(in.URL)
	if in.URL == "" {
		writeErr(w, http.StatusBadRequest, errString("url is required"))
		return
	}
	if err := fetch.ValidateFetchURL(in.URL); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.Name == "" {
		in.Name = "subscription"
	}
	sub, err := s.Svc.Store.CreateSubscription(in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, _ = s.Svc.Refresh(r.Context(), sub.ID)
	sub, _ = s.Svc.Store.GetSubscription(sub.ID)
	writeJSON(w, http.StatusCreated, sub)
}

func (s *Server) handleGetSub(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sub, err := s.Svc.Store.GetSubscription(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if sub == nil {
		writeErr(w, http.StatusNotFound, errString("not found"))
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleUpdateSub(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var in store.UpdateSubscriptionInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.URL != nil {
		u := strings.TrimSpace(*in.URL)
		in.URL = &u
		if err := fetch.ValidateFetchURL(u); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	sub, err := s.Svc.Store.UpdateSubscription(id, in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if sub == nil {
		writeErr(w, http.StatusNotFound, errString("not found"))
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleDeleteSub(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Svc.Store.DeleteSubscription(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRefreshSub(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.Svc.Refresh(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	sub, _ := s.Svc.Store.GetSubscription(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"node_count":   res.NodeCount,
		"subscription": sub,
	})
}

func (s *Server) handlePreviewSub(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body, fromCache, err := s.Svc.GetSingboxConfig(r.Context(), id, false)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if fromCache {
		w.Header().Set("X-Cache", "HIT")
	} else {
		w.Header().Set("X-Cache", "MISS")
	}
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	nodes, err := s.Svc.ListNodes(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(nodes),
		"nodes": nodes,
	})
}

func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	u := strings.TrimSpace(r.PathValue("uuid"))
	if u == "" {
		writeErr(w, http.StatusBadRequest, errString("uuid required"))
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	// External subscription access: refresh stale subscriptions in the background.
	s.Svc.RefreshStaleAsync()
	body, fromCache, err := s.Svc.GetSingboxConfigByUUID(r.Context(), u, force)
	if err != nil {
		status := http.StatusBadGateway
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeErr(w, status, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Profile-Update-Interval", "24")
	if fromCache {
		w.Header().Set("X-Cache", "HIT")
	} else {
		w.Header().Set("X-Cache", "MISS")
	}
	_, _ = w.Write([]byte(body))
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

type errString string

func (e errString) Error() string { return string(e) }
