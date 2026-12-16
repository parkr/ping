package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewServerConfig(t *testing.T) {
	called := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	srv := newServer(":8080", handler)

	if srv.Addr != ":8080" {
		t.Errorf("expected Addr :8080, got %q", srv.Addr)
	}
	if srv.Handler == nil {
		t.Fatal("expected non-nil Handler")
	}
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_health", nil))
	if !called || rec.Code != http.StatusOK {
		t.Errorf("expected server Handler to delegate to passed handler, called=%v code=%d", called, rec.Code)
	}

	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("expected ReadHeaderTimeout 5s, got %v", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 10*time.Second {
		t.Errorf("expected ReadTimeout 10s, got %v", srv.ReadTimeout)
	}
	if srv.WriteTimeout != 10*time.Second {
		t.Errorf("expected WriteTimeout 10s, got %v", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Errorf("expected IdleTimeout 60s, got %v", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes != 16<<10 {
		t.Errorf("expected MaxHeaderBytes %d, got %d", 16<<10, srv.MaxHeaderBytes)
	}
}

func TestNewServerSlowHeaderTimeout(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.ReadHeaderTimeout = 50 * time.Millisecond
	srv.ReadTimeout = 200 * time.Millisecond

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-serveErrCh
	})

	// Confirm normal request succeeds.
	resp, err := http.Get("http://" + ln.Addr().String() + "/_health")
	if err != nil {
		t.Fatalf("expected normal GET to succeed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	// Open a raw TCP connection and send incomplete headers (slowloris style).
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("failed to dial: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("GET /_health HTTP/1.1\r\nHost: localhost\r\n")); err != nil {
		t.Fatalf("failed writing partial headers: %v", err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("failed setting read deadline: %v", err)
	}

	buf := make([]byte, 1024)
	var body strings.Builder
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			body.Write(buf[:n])
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				t.Fatalf("server did not close slow-header connection within ReadHeaderTimeout: %v", err)
			}
			break
		}
	}

	if got := body.String(); got != "" && !strings.Contains(got, "408 Request Timeout") {
		t.Fatalf("unexpected response from slow-header timeout: %q", got)
	}
}

func TestNewServerMaxHeaderBytes(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-serveErrCh
	})

	req, err := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/_health", nil)
	if err != nil {
		t.Fatalf("failed building request: %v", err)
	}
	req.Header.Set("X-Oversized", strings.Repeat("a", 22<<10))

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("expected 431 Request Header Fields Too Large, got %d", resp.StatusCode)
	}
}

func TestNewServerGracefulShutdown(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("expected clean Shutdown, got: %v", err)
	}

	if err := <-serveErrCh; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("expected http.ErrServerClosed after Shutdown, got: %v", err)
	}
}

func TestParseAllowedHosts(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "empty string returns empty slice",
			raw:  "",
			want: []string{},
		},
		{
			name: "only commas and whitespace returns empty slice",
			raw:  " , , \t , ",
			want: []string{},
		},
		{
			name: "single host",
			raw:  "example.org",
			want: []string{"example.org"},
		},
		{
			name: "trims whitespace, lowercases, preserves port, and drops empties",
			raw:  " example.org , , Sub.Example.COM:8443 ",
			want: []string{"example.org", "sub.example.com:8443"},
		},
		{
			name: "multiple mixed-case hosts with trailing comma",
			raw:  "Foo.Example.ORG,BAR.example.org,",
			want: []string{"foo.example.org", "bar.example.org"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseAllowedHosts(tc.raw)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseAllowedHosts(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}
