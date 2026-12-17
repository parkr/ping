package ping

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parkr/ping/v2/database"
)

var (
	benchStringSink string
	benchBoolSink   bool
)

type benchResponseWriter struct {
	header http.Header
	status int
	bytes  int
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{header: make(http.Header, 8)}
}

func (w *benchResponseWriter) Header() http.Header {
	return w.header
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.bytes += len(p)
	return len(p), nil
}

func (w *benchResponseWriter) WriteHeader(statusCode int) {
	w.status = statusCode
}

func (w *benchResponseWriter) reset() {
	clear(w.header)
	w.status = 0
	w.bytes = 0
}

type reusableStringBody struct {
	*strings.Reader
}

func (reusableStringBody) Close() error {
	return nil
}

func silenceBenchmarkLogs(b *testing.B) {
	b.Helper()
	orig := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		log.SetOutput(orig)
	})
}

func setupBenchmarkDB(b *testing.B) {
	b.Helper()
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		b.Fatalf("unexpected error initializing database: %v", err)
	}
	db = testDB
	b.Cleanup(func() {
		_ = testDB.Close()
		db = origDB
	})
}

func BenchmarkSanitizeUserInput_CleanASCII(b *testing.B) {
	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.10.100 Safari/537.36"
	b.ReportAllocs()
	var out string
	for i := 0; i < b.N; i++ {
		out = sanitizeUserInput(ua)
	}
	benchStringSink = out
}

func BenchmarkSanitizeUserInput_CleanUnicode(b *testing.B) {
	const path = "/café/日本語/2026/12/hello-world-ümlaut"
	b.ReportAllocs()
	var out string
	for i := 0; i < b.N; i++ {
		out = sanitizeUserInput(path)
	}
	benchStringSink = out
}

func BenchmarkSanitizeUserInput_WithControls(b *testing.B) {
	const raw = "/2026/12/post\r\nforged-log-entry\x1b[31mred\x1b[0m\u2028trailing"
	b.ReportAllocs()
	var out string
	for i := 0; i < b.N; i++ {
		out = sanitizeUserInput(raw)
	}
	benchStringSink = out
}

func BenchmarkExtractClientIP_Direct(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.RemoteAddr = "198.51.100.10:54321"
	b.ReportAllocs()
	b.ResetTimer()
	var out string
	for i := 0; i < b.N; i++ {
		out = extractClientIP(req, defaultTrustedProxies)
	}
	benchStringSink = out
}

func BenchmarkExtractClientIP_TrustedProxyXFF(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set(xForwardedForHeaderName, "203.0.113.5, 198.51.100.2, 127.0.0.1")
	b.ReportAllocs()
	b.ResetTimer()
	var out string
	for i := 0; i < b.N; i++ {
		out = extractClientIP(req, defaultTrustedProxies)
	}
	benchStringSink = out
}

func BenchmarkHostAuthMiddleware(b *testing.B) {
	silenceBenchmarkLogs(b)
	handler := NewHostAuthMiddleware([]string{"example.org"}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Referer", "https://example.org/2026/12/post")
	w := newBenchResponseWriter()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		handler.ServeHTTP(w, req)
	}
}

func BenchmarkIsValidHost(b *testing.B) {
	cases := []struct {
		name string
		host string
	}{
		{name: "hostname", host: "example.org"},
		{name: "hostname_with_port", host: "sub.example.org:8080"},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var ok bool
			for i := 0; i < b.N; i++ {
				ok = isValidHost(tc.host)
			}
			benchBoolSink = ok
		})
	}
}

func BenchmarkIsValidPath(b *testing.B) {
	const path = "/2026/12/hello-world?utm_source=feed"
	b.ReportAllocs()
	var ok bool
	for i := 0; i < b.N; i++ {
		ok = isValidPath(path)
	}
	benchBoolSink = ok
}

func BenchmarkLimitBodyMiddleware_GET(b *testing.B) {
	silenceBenchmarkLogs(b)
	handler := limitBodyMiddleware(maxBodyBytes, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseReq, err := http.NewRequest(http.MethodGet, "/ping", nil)
	if err != nil {
		b.Fatal(err)
	}
	w := newBenchResponseWriter()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		req := *baseReq
		req.Form = nil
		req.PostForm = nil
		req.Body = http.NoBody
		handler.ServeHTTP(w, &req)
	}
}

func BenchmarkLimitBodyMiddleware_POST(b *testing.B) {
	silenceBenchmarkLogs(b)
	const body = "host=example.org&path=%2Fpost"
	handler := limitBodyMiddleware(maxBodyBytes, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseReq, err := http.NewRequest(http.MethodPost, "/submit.js", nil)
	if err != nil {
		b.Fatal(err)
	}
	baseReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	baseReq.ContentLength = int64(len(body))
	bodyReader := &reusableStringBody{Reader: strings.NewReader(body)}
	w := newBenchResponseWriter()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		bodyReader.Reset(body)
		req := *baseReq
		req.Body = bodyReader
		req.Form = nil
		req.PostForm = nil
		handler.ServeHTTP(w, &req)
	}
}

func BenchmarkPingV1(b *testing.B) {
	silenceBenchmarkLogs(b)
	setupBenchmarkDB(b)

	handler := NewHandler([]string{"example.org"}, "")
	baseReq, err := http.NewRequest(http.MethodGet, "/ping", nil)
	if err != nil {
		b.Fatal(err)
	}
	baseReq.Header.Set("Referer", "https://example.org/2026/12/post")
	baseReq.Header.Set("User-Agent", "Mozilla/5.0")
	baseReq.RemoteAddr = "198.51.100.10:54321"
	w := newBenchResponseWriter()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		req := *baseReq
		req.Form = nil
		req.PostForm = nil
		req.Body = http.NoBody
		handler.ServeHTTP(w, &req)
		if w.status != http.StatusCreated {
			b.Fatalf("unexpected status: %d", w.status)
		}
	}
}

func BenchmarkSubmitV2(b *testing.B) {
	silenceBenchmarkLogs(b)
	setupBenchmarkDB(b)

	const body = "host=example.org&path=%2F2026%2F12%2Fpost"
	handler := NewHandler([]string{"example.org"}, "")
	baseReq, err := http.NewRequest(http.MethodPost, "/submit.js", nil)
	if err != nil {
		b.Fatal(err)
	}
	baseReq.Header.Set("Origin", "https://example.org")
	baseReq.Header.Set("Referer", "https://example.org/2026/12/post")
	baseReq.Header.Set("User-Agent", "Mozilla/5.0")
	baseReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	baseReq.ContentLength = int64(len(body))
	baseReq.RemoteAddr = "198.51.100.10:54321"
	bodyReader := &reusableStringBody{Reader: strings.NewReader(body)}
	w := newBenchResponseWriter()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		bodyReader.Reset(body)
		req := *baseReq
		req.Body = bodyReader
		req.Form = nil
		req.PostForm = nil
		handler.ServeHTTP(w, &req)
		if w.status != http.StatusCreated {
			b.Fatalf("unexpected status: %d", w.status)
		}
	}
}
