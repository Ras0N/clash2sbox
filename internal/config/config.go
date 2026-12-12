package config

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultListenHost = "127.0.0.1"
	DefaultListenPort = "1089"
	DefaultListenAddr = DefaultListenHost + ":" + DefaultListenPort
	DefaultDataDir    = "data"
	DefaultUserAgent  = "clash-verge/v2.5.10"
	DefaultMixedPort  = 2080
)

// Config holds process-level settings.
type Config struct {
	ListenAddr   string
	DataDir      string
	DBPath       string
	DefaultUA    string
	MixedListen  string
	MixedPort    int
	FetchTimeout int // seconds
	AllowLAN     bool
	TrustProxy   bool // honor X-Real-IP / X-Forwarded-For from trusted peers

	ResetAuth   bool
	SetPassword string
	EnableAuth  bool
}

func Load() *Config {
	cfg := &Config{
		ListenAddr:   envOr("LISTEN_ADDR", DefaultListenAddr),
		DataDir:      envOr("DATA_DIR", DefaultDataDir),
		DefaultUA:    envOr("DEFAULT_UA", DefaultUserAgent),
		MixedListen:  envOr("MIXED_LISTEN", "127.0.0.1"),
		MixedPort:    envIntOr("MIXED_PORT", DefaultMixedPort),
		FetchTimeout: envIntOr("FETCH_TIMEOUT", 30),
		AllowLAN:     envBool("ALLOW_LAN", false),
		TrustProxy:   envBool("TRUST_PROXY", true), // default on for nginx reverse proxy
		SetPassword:  os.Getenv("ADMIN_PASSWORD"),
		EnableAuth:   envBool("ENABLE_AUTH", false),
	}

	prog := filepath.Base(os.Args[0])
	if wantsHelp(os.Args[1:]) {
		PrintUsage(os.Stdout, prog)
		os.Exit(0)
	}

	fs := flag.NewFlagSet(prog, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // custom usage only
	fs.Usage = func() {
		PrintUsage(os.Stderr, prog)
	}

	listen := fs.String("listen", cfg.ListenAddr, "")
	fs.StringVar(listen, "l", *listen, "")
	dataDir := fs.String("data", cfg.DataDir, "")
	fs.StringVar(dataDir, "d", *dataDir, "")
	ua := fs.String("ua", cfg.DefaultUA, "")
	fs.StringVar(ua, "u", *ua, "")
	allowLAN := fs.Bool("allow-lan", cfg.AllowLAN, "")
	fs.BoolVar(allowLAN, "a", *allowLAN, "")
	trustProxy := fs.Bool("trust-proxy", cfg.TrustProxy, "")
	fs.BoolVar(trustProxy, "t", *trustProxy, "")
	resetAuth := fs.Bool("reset-auth", false, "")
	setPassword := fs.String("set-password", cfg.SetPassword, "")
	enableAuth := fs.Bool("enable-auth", cfg.EnableAuth, "")

	args, err := normalizeArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		PrintUsage(os.Stderr, prog)
		os.Exit(2)
	}
	if err := fs.Parse(args); err != nil {
		// ContinueOnError already printed nothing (Discard); show our help.
		if err == flag.ErrHelp {
			PrintUsage(os.Stdout, prog)
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		PrintUsage(os.Stderr, prog)
		os.Exit(2)
	}

	cfg.ListenAddr = *listen
	cfg.DataDir = *dataDir
	cfg.DefaultUA = *ua
	cfg.AllowLAN = *allowLAN
	cfg.TrustProxy = *trustProxy
	cfg.ResetAuth = *resetAuth
	cfg.SetPassword = *setPassword
	cfg.EnableAuth = *enableAuth
	cfg.DBPath = cfg.DataDir + string(os.PathSeparator) + "clash2sbox.db"

	host, port, err := splitListen(cfg.ListenAddr)
	if err != nil || port == "" {
		port = DefaultListenPort
		host = DefaultListenHost
	}
	if cfg.AllowLAN {
		switch strings.ToLower(host) {
		case "", "127.0.0.1", "localhost", "::1":
			cfg.ListenAddr = net.JoinHostPort("0.0.0.0", port)
		default:
			cfg.ListenAddr = net.JoinHostPort(host, port)
		}
	} else {
		cfg.ListenAddr = net.JoinHostPort(DefaultListenHost, port)
	}
	return cfg
}

// PrintUsage writes CLI help with GNU-style --long / -x forms.
func PrintUsage(w io.Writer, prog string) {
	if prog == "" {
		prog = "clash2sbox"
	}
	fmt.Fprintf(w, `Usage: %s [options]

Option syntax:
  Long options:   --name          or  --name=value
  Short options:  -x              or  -x value   (single letter only)
  Help:           -h, --help

  Note: forms like -listen are rejected; use --listen or -l.

Options:
  -h, --help                 Show this help and exit
  -l, --listen <addr>        HTTP listen address (default %s)
  -a, --allow-lan            Listen on all interfaces (0.0.0.0); default is loopback only
  -t, --trust-proxy          Trust X-Real-IP / X-Forwarded-For from loopback/private peers (default on)
  -d, --data <dir>           Data directory for SQLite (default %q)
  -u, --ua <string>          Default User-Agent for subscription fetch
                             (default %q)
      --set-password <pass>  Set/update admin password (Argon2id) and continue
      --enable-auth          Turn authentication on (password must already exist)
      --reset-auth           Clear auth state then set a new password (requires --set-password) and exit

Environment (override defaults before flags):
  LISTEN_ADDR      Same as --listen
  ALLOW_LAN        1/true to enable --allow-lan
  TRUST_PROXY      1/true to enable --trust-proxy
  DATA_DIR         Same as --data
  DEFAULT_UA       Same as --ua
  ADMIN_PASSWORD   Same as --set-password
  ENABLE_AUTH      1/true to enable --enable-auth
  MIXED_PORT       Mixed inbound port in generated Sing-box config (default %d)

Examples:
  %s --listen 127.0.0.1:8889
  %s -l 127.0.0.1:8889 --allow-lan
  %s --listen 127.0.0.1:1089 --trust-proxy
  %s --set-password 'secret' --enable-auth
  %s --reset-auth --set-password 'newsecret'
`, prog, DefaultListenAddr, DefaultDataDir, DefaultUserAgent, DefaultMixedPort, prog, prog, prog, prog, prog)
}

func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// normalizeArgs rejects multi-character single-dash flags like -listen.
// Allowed: --long-name, -x, -x=value, -- (passthrough).
func normalizeArgs(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "--") {
			out = append(out, a)
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			body := strings.TrimPrefix(a, "-")
			name, _, _ := strings.Cut(body, "=")
			if len(name) != 1 {
				hint := name
				if name == "help" {
					return nil, fmt.Errorf("invalid flag %q (use --help or -h)", a)
				}
				return nil, fmt.Errorf("invalid flag %q (use --%s or a single-letter -%c)", a, hint, firstLetter(name))
			}
			out = append(out, a)
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func firstLetter(s string) rune {
	for _, r := range s {
		return r
	}
	return '?'
}

func splitListen(addr string) (host, port string, err error) {
	if strings.HasPrefix(addr, ":") {
		return "", strings.TrimPrefix(addr, ":"), nil
	}
	return net.SplitHostPort(addr)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "TRUE", "yes", "on":
		return true
	case "0", "false", "FALSE", "no", "off":
		return false
	default:
		return fallback
	}
}
