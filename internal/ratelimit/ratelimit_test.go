package ratelimit

import (
	"net/http/httptest"
	"testing"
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
