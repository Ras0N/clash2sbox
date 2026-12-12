package config

import (
	"os"
	"strings"
	"testing"
)

func TestNormalizeArgsRejectsLongSingleDash(t *testing.T) {
	_, err := normalizeArgs([]string{"-listen", ":1089"})
	if err == nil {
		t.Fatal("expected error for -listen")
	}
}

func TestNormalizeArgsAllowsShortAndLong(t *testing.T) {
	out, err := normalizeArgs([]string{"--listen", "127.0.0.1:1089", "-a", "-d", "data"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 5 {
		t.Fatalf("got %#v", out)
	}
}

func TestLoadDefaultsLoopback(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"clash2sbox"}
	cfg := Load()
	if cfg.ListenAddr != "127.0.0.1:1089" {
		t.Fatalf("listen=%s", cfg.ListenAddr)
	}
	if cfg.AllowLAN {
		t.Fatal("allow-lan should be false")
	}
}

func TestLoadAllowLAN(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"clash2sbox", "--allow-lan", "-l", "127.0.0.1:8889"}
	cfg := Load()
	if cfg.ListenAddr != "0.0.0.0:8889" {
		t.Fatalf("listen=%s", cfg.ListenAddr)
	}
	if !cfg.AllowLAN {
		t.Fatal("allow-lan should be true")
	}
}

func TestWantsHelp(t *testing.T) {
	if !wantsHelp([]string{"--help"}) || !wantsHelp([]string{"-h"}) {
		t.Fatal("expected help")
	}
	if wantsHelp([]string{"--listen", "127.0.0.1:1"}) {
		t.Fatal("unexpected help")
	}
}

func TestPrintUsageMentionsHelpAndLongFlags(t *testing.T) {
	var b strings.Builder
	PrintUsage(&b, "clash2sbox")
	out := b.String()
	for _, want := range []string{"-h, --help", "-l, --listen", "-a, --allow-lan", "-t, --trust-proxy", "-d, --data", "-u, --ua", "--set-password", "--enable-auth", "--reset-auth"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n  -listen ") {
		t.Fatal("usage should not list Go-style single-dash long names")
	}
}
