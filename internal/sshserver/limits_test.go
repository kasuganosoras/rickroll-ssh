package sshserver

import (
	"net"
	"testing"
)

func TestIPLimiter(t *testing.T) {
	limiter := newIPLimiter(2)
	if !limiter.acquire("192.0.2.1") || !limiter.acquire("192.0.2.1") {
		t.Fatal("first two slots should be granted")
	}
	if limiter.acquire("192.0.2.1") {
		t.Fatal("third slot should be rejected")
	}
	if !limiter.acquire("192.0.2.2") {
		t.Fatal("a different IP should have its own budget")
	}
	if got := limiter.count("192.0.2.1"); got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
	limiter.release("192.0.2.1")
	if !limiter.acquire("192.0.2.1") {
		t.Fatal("released slot was not reusable")
	}
	limiter.release("192.0.2.1")
	limiter.release("192.0.2.1")
	if got := limiter.count("192.0.2.1"); got != 0 {
		t.Fatalf("count after release = %d, want 0", got)
	}
}

func TestIPLimiterDisabled(t *testing.T) {
	limiter := newIPLimiter(0)
	for i := 0; i < 100; i++ {
		if !limiter.acquire("192.0.2.1") {
			t.Fatal("disabled limiter rejected a connection")
		}
	}
	if got := limiter.count("192.0.2.1"); got != 0 {
		t.Fatalf("disabled limiter tracked %d connections", got)
	}
}

func TestClientIPNormalizesMappedIPv4(t *testing.T) {
	addr := &net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1"), Port: 2222}
	if got := clientIP(addr); got != "127.0.0.1" {
		t.Fatalf("clientIP = %q, want 127.0.0.1", got)
	}
}
