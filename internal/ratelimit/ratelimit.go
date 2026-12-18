package ratelimit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxBuckets = 50_000

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// Limiter implements a lightweight per-IP token bucket rate limiter.
type Limiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
	lastGC  time.Time
}

func New(perMinute int, burst int) *Limiter {
	if perMinute < 1 {
		perMinute = 60
	}
	if burst < 1 {
		burst = 1
	}
	return &Limiter{
		rate:    float64(perMinute) / 60.0,
		burst:   float64(burst),
		buckets: make(map[string]*bucket),
		lastGC:  time.Now(),
	}
}

func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastGC) >= time.Minute {
		for k, b := range l.buckets {
			if b.tokens+now.Sub(b.lastSeen).Seconds()*l.rate >= l.burst {
				delete(l.buckets, k)
			}
		}
		l.lastGC = now
	}
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxBuckets {
			return false
		}
		l.buckets[key] = &bucket{
			tokens:   l.burst - 1,
			lastSeen: now,
		}
		return true
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	b.lastSeen = now
	b.tokens += elapsed * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens -= 1
	return true
}

func ClientIP(r *http.Request, trustProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if trustProxy && net.ParseIP(host).IsLoopback() {
		for _, key := range []string{"X-Forwarded-For", "X-Real-IP"} {
			v := r.Header.Get(key)
			if v == "" {
				continue
			}
			if ip := net.ParseIP(strings.TrimSpace(v[strings.LastIndexByte(v, ',')+1:])); ip != nil {
				return ip.String()
			}
			break
		}
	}
	return host
}
