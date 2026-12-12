package main

import (
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"clash2sbox/internal/config"
	"clash2sbox/internal/httpapi"
	"clash2sbox/internal/service"
	"clash2sbox/internal/store"
)

func main() {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	svc := service.New(st, cfg)

	if err := svc.EnsureAuthDefaults(); err != nil {
		log.Fatalf("auth defaults: %v", err)
	}

	// Invalidate every saved login on each process start.
	if err := st.DeleteAllSessions(); err != nil {
		log.Fatalf("clear sessions: %v", err)
	}
	log.Printf("all sessions invalidated on startup")

	if cfg.ResetAuth {
		if cfg.SetPassword == "" {
			log.Fatalf("--reset-auth requires --set-password 'newpassword'")
		}
		if err := svc.ResetAuth(); err != nil {
			log.Fatalf("reset-auth: %v", err)
		}
		if err := svc.SetInitialPassword(cfg.SetPassword, true); err != nil {
			log.Fatalf("set-password after reset-auth: %v", err)
		}
		log.Printf("auth reset complete (new password set; sessions cleared)")
		return
	}
	if cfg.SetPassword != "" {
		if err := svc.SetInitialPassword(cfg.SetPassword, false); err != nil {
			log.Fatalf("set-password: %v", err)
		}
		log.Printf("admin password updated")
	}
	if cfg.EnableAuth {
		if err := svc.EnableAuth(); err != nil {
			log.Fatalf("enable-auth: %v (set a password first via --set-password)", err)
		}
		log.Printf("authentication enabled")
	}

	svc.StartAutoRefresh(30 * time.Second)
	defer svc.StopAutoRefresh()

	// Startup check: refresh subscriptions whose cached data is older than a day.
	svc.RefreshStaleAsync()

	api := httpapi.New(svc)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	go func() {
		authCfg := svc.AuthSettings()
		maxConc, argonMiB, budgetMiB := api.LimitInfo()
		log.Printf("clash2sbox listening on %s (db=%s ua=%q auth=%v guest=%v allow_lan=%v trust_proxy=%v)",
			cfg.ListenAddr, cfg.DBPath, svc.AppSettings().DefaultUA, authCfg.Enabled, authCfg.GuestEnabled, cfg.AllowLAN, cfg.TrustProxy)
		log.Printf("limits: argon2id=%dMiB memory_budget=%dMiB max_concurrent_nonlocal=%d (loopback excluded); login rate=5/30s per IP",
			argonMiB, budgetMiB, maxConc)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	log.Printf("shutting down")
	_ = srv.Close()
}
