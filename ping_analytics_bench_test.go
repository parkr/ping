package ping

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/database"
)

func silenceLogForBench(b *testing.B) {
	b.Helper()
	orig := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		log.SetOutput(orig)
	})
}

func seedPingBenchDB(b *testing.B, totalRows, hostCount, pathCount int) *sqlx.DB {
	b.Helper()

	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		b.Fatalf("InitializeForTest error: %v", err)
	}
	db = testDB
	b.Cleanup(func() {
		db = origDB
		_ = testDB.Close()
	})

	tx, err := testDB.Begin()
	if err != nil {
		b.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, ?, ?, 'bench-ua', '2026-01-01 00:00:00')`)
	if err != nil {
		_ = tx.Rollback()
		b.Fatalf("prepare insert: %v", err)
	}

	hosts := make([]string, hostCount)
	for i := range hosts {
		if i == 0 {
			hosts[i] = "example.org"
		} else {
			hosts[i] = fmt.Sprintf("site-%02d.example.org", i)
		}
	}

	paths := make([]string, pathCount)
	for i := range paths {
		if i == 0 {
			paths[i] = "/post-1"
		} else {
			paths[i] = fmt.Sprintf("/post-%04d", i+1)
		}
	}

	ips := make([]string, 250)
	for i := range ips {
		ips[i] = fmt.Sprintf("198.51.100.%d", (i%254)+1)
	}

	for i := 0; i < totalRows; i++ {
		host := hosts[i%hostCount]
		path := paths[i%pathCount]
		if i%13 == 0 && pathCount <= 100 {
			host = "example.org"
			path = "/post-1"
		}
		ip := ips[i%len(ips)]
		if _, err := stmt.Exec(ip, host, path); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatalf("insert row %d: %v", i, err)
		}
	}

	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		b.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit tx: %v", err)
	}

	return testDB
}

func BenchmarkCountsEndpoint(b *testing.B) {
	silenceLogForBench(b)
	seedPingBenchDB(b, 5000, 5, 100)

	handler := NewHandler([]string{"example.org"}, "")

	// Warmup and sanity check.
	req, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/post-1", nil)
	if err != nil {
		b.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("warmup /counts status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		b.Fatalf("warmup /counts invalid json: %v", err)
	}
	if payload["views"] == 0 || payload["visitors"] == 0 {
		b.Fatalf("expected non-zero warmup counts, got %+v", payload)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/post-1", nil)
		if err != nil {
			b.Fatal(err)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status=%d", rec.Code)
		}
	}
}

func BenchmarkAllEndpoint_DefaultPage(b *testing.B) {
	silenceLogForBench(b)
	seedPingBenchDB(b, 5000, 5, 1005)

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	// Warmup and sanity check.
	req, err := http.NewRequest(http.MethodGet, "/all?type=path", nil)
	if err != nil {
		b.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("warmup /all?type=path status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Entries []string `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		b.Fatalf("warmup /all?type=path invalid json: %v", err)
	}
	if len(payload.Entries) != 100 {
		b.Fatalf("expected 100 entries on default page, got %d", len(payload.Entries))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := http.NewRequest(http.MethodGet, "/all?type=path", nil)
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status=%d", rec.Code)
		}
	}
}

func BenchmarkAllEndpoint_Hosts(b *testing.B) {
	silenceLogForBench(b)
	seedPingBenchDB(b, 5000, 5, 100)

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	// Warmup and sanity check.
	req, err := http.NewRequest(http.MethodGet, "/all?type=host", nil)
	if err != nil {
		b.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("warmup /all?type=host status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Entries []string `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		b.Fatalf("warmup /all?type=host invalid json: %v", err)
	}
	if len(payload.Entries) != 5 {
		b.Fatalf("expected 5 host entries, got %d", len(payload.Entries))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := http.NewRequest(http.MethodGet, "/all?type=host", nil)
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status=%d", rec.Code)
		}
	}
}
