package settings

import (
	"encoding/json"
	"strings"

	"clash2sbox/internal/config"
	"clash2sbox/internal/convert"
)

const KeyApp = "app"

// App holds mutable global settings persisted in SQLite.
type App struct {
	DefaultUA       string `json:"default_ua"`
	MixedEnabled    bool   `json:"mixed_enabled"`
	MixedListen     string `json:"mixed_listen"`
	MixedPort       int    `json:"mixed_port"`
	TunEnabled      bool   `json:"tun_enabled"`
	TunInterface    string `json:"tun_interface"`
	TunStack        string `json:"tun_stack"`
	TunAutoRoute    bool   `json:"tun_auto_route"`
	TunStrictRoute  bool   `json:"tun_strict_route"`
	LogLevel        string `json:"log_level"`
	RemoteDNS       string `json:"remote_dns"`
	LocalDNS        string `json:"local_dns"`
	IncludeCNDirect bool   `json:"include_cn_direct"`
}

func Default(cfg *config.Config) App {
	return App{
		DefaultUA:       cfg.DefaultUA,
		MixedEnabled:    true,
		MixedListen:     cfg.MixedListen,
		MixedPort:       cfg.MixedPort,
		TunEnabled:      true,
		TunInterface:    "sb-tun",
		TunStack:        "mixed",
		TunAutoRoute:    true,
		TunStrictRoute:  true,
		LogLevel:        "info",
		RemoteDNS:       "8.8.8.8",
		LocalDNS:        "223.5.5.5",
		IncludeCNDirect: true,
	}
}

func (a App) Normalize(cfg *config.Config) App {
	d := Default(cfg)
	if a.DefaultUA == "" {
		a.DefaultUA = d.DefaultUA
	}
	if a.MixedListen == "" {
		a.MixedListen = d.MixedListen
	}
	if a.MixedPort == 0 {
		a.MixedPort = d.MixedPort
	}
	if a.TunInterface == "" {
		a.TunInterface = d.TunInterface
	}
	if a.TunStack == "" {
		a.TunStack = d.TunStack
	}
	if a.LogLevel == "" {
		a.LogLevel = d.LogLevel
	}
	if a.RemoteDNS == "" {
		a.RemoteDNS = d.RemoteDNS
	}
	if a.LocalDNS == "" {
		a.LocalDNS = d.LocalDNS
	}
	return a
}

func (a App) ConvertOptions() convert.Options {
	return convert.Options{
		MixedEnabled:    a.MixedEnabled,
		MixedListen:     a.MixedListen,
		MixedPort:       a.MixedPort,
		TunEnabled:      a.TunEnabled,
		TunInterface:    a.TunInterface,
		TunStack:        a.TunStack,
		TunAutoRoute:    a.TunAutoRoute,
		TunStrictRoute:  a.TunStrictRoute,
		LogLevel:        a.LogLevel,
		RemoteDNS:       a.RemoteDNS,
		LocalDNS:        a.LocalDNS,
		IncludeCNDirect: a.IncludeCNDirect,
	}
}

func Encode(a App) (string, error) {
	b, err := json.Marshal(a)
	return string(b), err
}

func Decode(raw string, cfg *config.Config) (App, error) {
	app := Default(cfg)
	if strings.TrimSpace(raw) == "" {
		return app, nil
	}
	if err := json.Unmarshal([]byte(raw), &app); err != nil {
		return app, err
	}
	return app.Normalize(cfg), nil
}
