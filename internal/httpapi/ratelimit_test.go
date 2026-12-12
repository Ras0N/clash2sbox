package httpapi

import (
	"testing"
	"time"

	"clash2sbox/internal/auth"
)

func TestIPLimiterAllowsFiveThenBlocks(t *testing.T) {
	l := newIPLimiter()
	ip := "203.0.113.10"
	for i := 0; i < authRateLimitMax; i++ {
		ok, _ := l.Allow(ip)
		if !ok {
			t.Fatalf("attempt %d should allow", i+1)
		}
	}
	ok, retry := l.Allow(ip)
	if ok {
		t.Fatal("6th attempt should deny")
	}
	if retry < 25*time.Second {
		t.Fatalf("retry_after too small: %v", retry)
	}
}

func TestIPLimiterIgnoresLoopback(t *testing.T) {
	l := newIPLimiter()
	for i := 0; i < 20; i++ {
		ok, _ := l.Allow("127.0.0.1")
		if !ok {
			t.Fatal("loopback should never rate-limit")
		}
	}
}

func TestConcurrencyGate(t *testing.T) {
	g := newConcurrencyGate(2)
	if !g.TryAcquire() || !g.TryAcquire() {
		t.Fatal("should acquire up to max")
	}
	if g.TryAcquire() {
		t.Fatal("should reject over max")
	}
	g.Release()
	if !g.TryAcquire() {
		t.Fatal("should acquire after release")
	}
}

func TestMaxConcurrentMath(t *testing.T) {
	want := auth.MemoryBudgetMiB / auth.MemoryMiB()
	if auth.MaxConcurrent() != want {
		t.Fatalf("MaxConcurrent=%d want %d", auth.MaxConcurrent(), want)
	}
	if auth.MemoryMiB() != 16 {
		t.Fatalf("expected 16MiB argon, got %d", auth.MemoryMiB())
	}
	if want != 32 {
		t.Fatalf("expected 512/16=32, got %d", want)
	}
}
