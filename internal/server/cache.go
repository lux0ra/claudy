package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"macshot-go/internal/db"
)

type cacheEntry struct {
	rec     db.FileRecord
	expires time.Time
}

// metaCache is a bounded, short-TTL in-memory metadata cache to cut SQLite reads on hot links.
type metaCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
	maxSize int
	ttl     time.Duration
}

func newMetaCache(maxSize int, ttl time.Duration) *metaCache {
	initCap := min(maxSize, 64)
	return &metaCache{
		entries: make(map[string]cacheEntry, initCap),
		maxSize: maxSize,
		ttl:     ttl,
	}
}

func (c *metaCache) Get(id string) (db.FileRecord, bool) {
	c.mu.RLock()
	e, ok := c.entries[id]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expires) {
		return db.FileRecord{}, false
	}
	return e.rec, true
}

func (c *metaCache) Set(rec db.FileRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxSize {
		now := time.Now()
		for k, v := range c.entries {
			if now.After(v.expires) || len(c.entries) >= c.maxSize {
				delete(c.entries, k)
				if len(c.entries) < c.maxSize/2 {
					break
				}
			}
		}
	}
	c.entries[rec.ID] = cacheEntry{rec: rec, expires: time.Now().Add(c.ttl)}
}

func (c *metaCache) Invalidate(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

func (c *metaCache) Clear() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}

var gzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compressing bool
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	ct := strings.ToLower(g.Header().Get("Content-Type"))
	if code == http.StatusOK && isCompressible(ct) && g.Header().Get("Content-Encoding") == "" {
		g.compressing = true
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Add("Vary", "Accept-Encoding")
		g.Header().Del("Content-Length")
		gw := gzipPool.Get().(*gzip.Writer)
		gw.Reset(g.ResponseWriter)
		g.gz = gw
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.compressing && g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
		gzipPool.Put(g.gz)
		g.gz = nil
	}
}

func isCompressible(ct string) bool {
	return strings.HasPrefix(ct, "application/json") ||
		strings.HasPrefix(ct, "text/") ||
		strings.HasPrefix(ct, "application/javascript") ||
		strings.HasPrefix(ct, "image/svg+xml")
}
