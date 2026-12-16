package ping

import (
	"io"
	"log"
	"net/http"
	"testing"
)

type benchResponseWriter struct {
	header http.Header
	code   int
	bytes  int
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{
		header: make(http.Header, 8),
	}
}

func (w *benchResponseWriter) Header() http.Header {
	return w.header
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	w.bytes += len(p)
	return len(p), nil
}

func (w *benchResponseWriter) WriteHeader(statusCode int) {
	w.code = statusCode
}

func (w *benchResponseWriter) reset() {
	clear(w.header)
	w.code = 0
	w.bytes = 0
}

func silenceBenchLogs(b *testing.B) {
	b.Helper()
	orig := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		log.SetOutput(orig)
	})
}

func BenchmarkStatsEndpoint(b *testing.B) {
	silenceBenchLogs(b)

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
		if w.code != http.StatusOK || w.bytes == 0 {
			b.Fatalf("unexpected response: status=%d bytes=%d", w.code, w.bytes)
		}
	}
}

func BenchmarkPingV2Endpoint(b *testing.B) {
	silenceBenchLogs(b)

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
		if w.code != http.StatusOK || w.bytes == 0 {
			b.Fatalf("unexpected response: status=%d bytes=%d", w.code, w.bytes)
		}
	}
}
