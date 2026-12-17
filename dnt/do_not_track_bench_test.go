package dnt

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

func BenchmarkRequestsDoNotTrack_Absent(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	b.ReportAllocs()
	for b.Loop() {
		if RequestsDoNotTrack(req) {
			b.Fatal("expected false")
		}
	}
}

func BenchmarkRequestsDoNotTrack_PresentSingle(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(DoNotTrackHeaderName, DoNotTrackHeaderValue)
	b.ReportAllocs()
	for b.Loop() {
		if !RequestsDoNotTrack(req) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkRequestsDoNotTrack_PresentCommaList(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(DoNotTrackHeaderName, "0, 1")
	b.ReportAllocs()
	for b.Loop() {
		if !RequestsDoNotTrack(req) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkDNTMiddleware_PassThrough(b *testing.B) {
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

func BenchmarkDNTMiddleware_OptOut(b *testing.B) {
	handler := NewMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(DoNotTrackHeaderName, DoNotTrackHeaderValue)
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
