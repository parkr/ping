package secgpc

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type benchResponseWriter struct {
	h      http.Header
	status int
}

func (w *benchResponseWriter) Header() http.Header         { return w.h }
func (w *benchResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *benchResponseWriter) WriteHeader(statusCode int)  { w.status = statusCode }

func BenchmarkRequestsGlobalPrivacyControl_Absent(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	b.ReportAllocs()
	for b.Loop() {
		if RequestsGlobalPrivacyControl(req) {
			b.Fatal("expected false")
		}
	}
}

func BenchmarkRequestsGlobalPrivacyControl_PresentSingle(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(SecGPCHeaderName, SecGPCHeaderValue)
	b.ReportAllocs()
	for b.Loop() {
		if !RequestsGlobalPrivacyControl(req) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkRequestsGlobalPrivacyControl_PresentCommaList(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(SecGPCHeaderName, "0, 1")
	b.ReportAllocs()
	for b.Loop() {
		if !RequestsGlobalPrivacyControl(req) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkSecGPCMiddleware_PassThrough(b *testing.B) {
	handler := NewMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	rw := &benchResponseWriter{h: make(http.Header, 4)}
	cc := []string{"no-store"}

	b.ReportAllocs()
	for b.Loop() {
		clear(rw.h)
		rw.h["Cache-Control"] = cc
		rw.status = 0
		handler.ServeHTTP(rw, req)
	}
}

func BenchmarkSecGPCMiddleware_OptOut(b *testing.B) {
	handler := NewMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(SecGPCHeaderName, SecGPCHeaderValue)
	rw := &benchResponseWriter{h: make(http.Header, 4)}
	cc := []string{"no-store"}

	b.ReportAllocs()
	for b.Loop() {
		clear(rw.h)
		rw.h["Cache-Control"] = cc
		rw.status = 0
		handler.ServeHTTP(rw, req)
	}
}
