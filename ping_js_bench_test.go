package ping

import (
	"net/http"
	"testing"
)

func BenchmarkStatsEndpoint(b *testing.B) {
	silenceBenchmarkLogs(b)

	handler := NewHandler([]string{"example.org"}, "https://ping.example.org")
	baseReq, err := http.NewRequest(http.MethodGet, "/stats.js", nil)
	if err != nil {
		b.Fatal(err)
	}
	baseReq.Header.Set("Origin", "https://example.org")

	w := newBenchResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		req := *baseReq
		w.reset()
		handler.ServeHTTP(w, &req)
		if w.status != http.StatusOK || w.bytes == 0 {
			b.Fatalf("unexpected response: status=%d bytes=%d", w.status, w.bytes)
		}
	}
}

func BenchmarkPingV2Endpoint(b *testing.B) {
	silenceBenchmarkLogs(b)

	handler := NewHandler([]string{"example.org"}, "https://ping.example.org")
	baseReq, err := http.NewRequest(http.MethodGet, "/ping?v=2", nil)
	if err != nil {
		b.Fatal(err)
	}
	baseReq.Header.Set("Referer", "https://example.org/post")

	w := newBenchResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		req := *baseReq
		w.reset()
		handler.ServeHTTP(w, &req)
		if w.status != http.StatusOK || w.bytes == 0 {
			b.Fatalf("unexpected response: status=%d bytes=%d", w.status, w.bytes)
		}
	}
}
