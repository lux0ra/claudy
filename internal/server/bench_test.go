package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"macshot-go/internal/storage"
)

func BenchmarkDetectAnyFormatPNG(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = storage.DetectAnyFormat(samplePNG, "test.png")
	}
}

func BenchmarkHealthEndpoint(b *testing.B) {
	env := newTestEnv(&testing.T{}, 2, 100<<20)
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		env.ts.Config.Handler.ServeHTTP(w, req)
	}
}
