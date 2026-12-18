package ratelimit

import (
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestProxyTrust(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-For", "192.0.2.3, 192.0.2.4")
	r.RemoteAddr = "192.0.2.1:42"
	if ClientIP(r, true) != "192.0.2.1" {
		t.Fatal("untrusted header")
	}
	r.RemoteAddr = "127.0.0.1:42"
	if ClientIP(r, true) != "192.0.2.4" {
		t.Fatal("wrong hop")
	}
}

func TestCapacityPreservesActiveLimit(t *testing.T) {
	l := New(1, 1)
	if !l.Allow("active") {
		t.Fatal()
	}
	for i := 1; i < maxBuckets; i++ {
		l.buckets[strconv.Itoa(i)] = &bucket{lastSeen: time.Now()}
	}
	if l.Allow("new") || l.Allow("active") {
		t.Fatal("capacity reset active limit")
	}
	l.buckets["1"].lastSeen = time.Now().Add(-2 * time.Minute)
	l.lastGC = time.Time{}
	if !l.Allow("new") || l.Allow("active") {
		t.Fatal("eviction must only reclaim fully refilled buckets")
	}
}
