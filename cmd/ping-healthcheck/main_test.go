package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParsePort(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to 8000", raw: "", want: "8000"},
		{name: "valid 8080", raw: "8080", want: "8080"},
		{name: "min valid port", raw: "1", want: "1"},
		{name: "max valid port", raw: "65535", want: "65535"},
		{name: "zero", raw: "0", wantErr: true},
		{name: "above 65535", raw: "70000", wantErr: true},
		{name: "negative", raw: "-1", wantErr: true},
		{name: "plus prefix", raw: "+8000", wantErr: true},
		{name: "userinfo injection", raw: "8000@evil.com", wantErr: true},
		{name: "path injection", raw: "8000/foo", wantErr: true},
		{name: "query injection", raw: "8000?foo=bar", wantErr: true},
		{name: "whitespace", raw: " 8000", wantErr: true},
		{name: "non-numeric", raw: "abc", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePort(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parsePort(%q) = %q, nil; want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePort(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("parsePort(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func serverPort(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", srv.URL, err)
	}
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("expected test server on 127.0.0.1, got %q", u.Hostname())
	}
	return u.Port()
}

func TestCheckHealthSuccess(t *testing.T) {
	type reqInfo struct {
		method string
		path   string
	}
	reqs := make(chan reqInfo, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs <- reqInfo{method: r.Method, path: r.URL.Path}
		if r.Method != http.MethodGet || r.URL.Path != "/_health" {
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("healthy"))
	}))
	defer srv.Close()

	if err := checkHealth(context.Background(), srv.Client(), serverPort(t, srv)); err != nil {
		t.Fatalf("checkHealth returned unexpected error: %v", err)
	}

	got := <-reqs
	if got.method != http.MethodGet || got.path != "/_health" {
		t.Fatalf("request = %s %s, want GET /_health", got.method, got.path)
	}
}

func TestCheckHealthErrorBodyCapped(t *testing.T) {
	prefix := bytes.Repeat([]byte("A"), maxErrorBodyBytes)
	suffix := bytes.Repeat([]byte("B"), maxErrorBodyBytes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write(prefix)
		_, _ = w.Write(suffix)
	}))
	defer srv.Close()

	err := checkHealth(context.Background(), srv.Client(), serverPort(t, srv))
	if err == nil {
		t.Fatal("checkHealth succeeded on 500 response, want error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "got 500") {
		t.Fatalf("expected status 500 in error, got %q", msg)
	}
	if !strings.Contains(msg, string(prefix)) {
		t.Fatalf("expected first %d bytes in error message, got len=%d", maxErrorBodyBytes, len(msg))
	}
	if strings.Contains(msg, "B") {
		t.Fatalf("expected error body to be capped at %d bytes, found trailing bytes in error", maxErrorBodyBytes)
	}
}

func TestCheckHealthTimeout(t *testing.T) {
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(unblock)

	client := &http.Client{Timeout: 50 * time.Millisecond}
	err := checkHealth(context.Background(), client, serverPort(t, srv))
	if err == nil {
		t.Fatal("checkHealth succeeded on stalled handler, want timeout error")
	}

	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("expected timeout error, got %T: %v", err, err)
	}
}

func TestCheckHealthInvalidPortAndCanceledContext(t *testing.T) {
	if err := checkHealth(context.Background(), &http.Client{Timeout: time.Second}, "8000@evil.com"); err == nil {
		t.Fatal("expected error for invalid port, got nil")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := checkHealth(ctx, srv.Client(), serverPort(t, srv))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
