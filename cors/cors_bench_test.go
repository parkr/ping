package cors

import (
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
)

type benchResponseWriter struct {
	header http.Header
	code   int
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{
		header: make(http.Header, 4),
	}
}

func (w *benchResponseWriter) Header() http.Header {
	return w.header
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	return len(p), nil
}

func (w *benchResponseWriter) WriteHeader(statusCode int) {
	w.code = statusCode
}

func (w *benchResponseWriter) reset() {
	clear(w.header)
	w.code = 0
}

func benchmarkCORSMiddleware(b *testing.B, method, target, origin string) {
	b.Helper()

	orig := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		log.SetOutput(orig)
	})

	allowedHosts := []string{"example.org", "blog.example.org", "docs.example.org:8443"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	middleware := NewMiddleware(allowedHosts, next)

	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		b.Fatal(err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	rw := newBenchResponseWriter()
	b.ReportAllocs()
	for b.Loop() {
		rw.reset()
		middleware.ServeHTTP(rw, req)
	}
}

func BenchmarkCORSMiddleware_AllowedLowercase(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodGet, "/counts", "https://example.org")
}

func BenchmarkCORSMiddleware_AllowedMixedCase(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodGet, "/counts", "HTTPS://EXAMPLE.ORG")
}

func BenchmarkCORSMiddleware_Disallowed(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodGet, "/counts", "https://evil.org")
}

func BenchmarkCORSMiddleware_DisallowedMalformed(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodOptions, "/counts", "https://example.org/"+strings.Repeat("a", 500))
}

func BenchmarkCORSMiddleware_PreflightOptions(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodOptions, "/counts", "https://example.org")
}

func BenchmarkCORSMiddleware_NoOrigin(b *testing.B) {
	benchmarkCORSMiddleware(b, http.MethodGet, "/stats.js", "")
}
