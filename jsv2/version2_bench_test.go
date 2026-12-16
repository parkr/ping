package jsv2

import (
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
		header: make(http.Header, 4),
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

func BenchmarkWrite_WithBaseURL(b *testing.B) {
	w := newBenchResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		w.reset()
		Write(w, http.StatusOK, "https://ping.example.org")
		if w.code != http.StatusOK {
			b.Fatalf("status = %d, want %d", w.code, http.StatusOK)
		}
	}
}

func BenchmarkWrite_EmptyBaseURL(b *testing.B) {
	w := newBenchResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		w.reset()
		Write(w, http.StatusOK, "")
		if w.code != http.StatusOK {
			b.Fatalf("status = %d, want %d", w.code, http.StatusOK)
		}
	}
}

func BenchmarkScriptWrite(b *testing.B) {
	script := NewScript("https://ping.example.org")
	w := newBenchResponseWriter()
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		w.reset()
		script.Write(w, http.StatusOK)
		if w.code != http.StatusOK {
			b.Fatalf("status = %d, want %d", w.code, http.StatusOK)
		}
	}
}
