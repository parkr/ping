package ping

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/v2/database"
)

func silenceLogForBench(b *testing.B) {
	b.Helper()
	orig := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		log.SetOutput(orig)
	})
}

func seedVisitsData(b *testing.B, targetDB *sqlx.DB, totalRows, hostCount, pathCount int) {
	b.Helper()

	tx, err := targetDB.Begin()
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

	seedVisitsData(b, testDB, totalRows, hostCount, pathCount)
	return testDB
}

func seedWALBenchDB(b *testing.B, totalRows, hostCount, pathCount int) {
	b.Helper()

	dbPath := filepath.Join(b.TempDir(), "bench-wal.sqlite3")
	if err := Initialize(dbPath); err != nil {
		b.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}
	b.Cleanup(func() {
		if err := Close(); err != nil {
			b.Errorf("Close() error: %v", err)
		}
	})

	seedVisitsData(b, db, totalRows, hostCount, pathCount)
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

func warmupWALCounts(b *testing.B, handler http.Handler) {
	b.Helper()
	req, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/post-1", nil)
	if err != nil {
		b.Fatal(err)
	}
	req.Header.Set("Referer", "https://example.org/post-1")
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
}

func BenchmarkCountsEndpoint_WALParallel(b *testing.B) {
	silenceLogForBench(b)
	seedWALBenchDB(b, 5000, 5, 100)

	handler := NewHandler([]string{"example.org"}, "")
	warmupWALCounts(b, handler)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		w := newBenchResponseWriter()
		baseReq, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/post-1", nil)
		if err != nil {
			b.Error(err)
			return
		}
		baseReq.Header.Set("Referer", "https://example.org/post-1")

		for pb.Next() {
			w.reset()
			req := *baseReq
			req.Form = nil
			req.PostForm = nil
			req.Body = http.NoBody
			handler.ServeHTTP(w, &req)
			if w.status != http.StatusOK {
				b.Errorf("unexpected /counts status=%d", w.status)
				return
			}
		}
	})
}

func BenchmarkMixedPingAndCounts_WALParallel(b *testing.B) {
	silenceLogForBench(b)
	seedWALBenchDB(b, 5000, 5, 100)

	handler := NewHandler([]string{"example.org"}, "")
	warmupWALCounts(b, handler)

	pingWarmupReq, err := http.NewRequest(http.MethodGet, "/ping", nil)
	if err != nil {
		b.Fatal(err)
	}
	pingWarmupReq.Header.Set("Referer", "https://example.org/live")
	pingWarmupReq.Header.Set("User-Agent", "bench-client/1.0")
	pingWarmupReq.RemoteAddr = "198.51.100.10:54321"
	pingWarmupRec := httptest.NewRecorder()
	handler.ServeHTTP(pingWarmupRec, pingWarmupReq)
	if pingWarmupRec.Code != http.StatusCreated {
		b.Fatalf("warmup /ping status=%d body=%s", pingWarmupRec.Code, pingWarmupRec.Body.String())
	}

	var workerSeq atomic.Uint64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		workerID := workerSeq.Add(1)
		w := newBenchResponseWriter()

		baseCountsReq, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/post-1", nil)
		if err != nil {
			b.Error(err)
			return
		}
		baseCountsReq.Header.Set("Referer", "https://example.org/post-1")

		basePingReq, err := http.NewRequest(http.MethodGet, "/ping", nil)
		if err != nil {
			b.Error(err)
			return
		}
		basePingReq.Header.Set("Referer", "https://example.org/live")
		basePingReq.Header.Set("User-Agent", "bench-client/1.0")
		basePingReq.RemoteAddr = "198.51.100.10:54321"

		iter := workerID
		for pb.Next() {
			w.reset()
			if iter&7 == 0 {
				req := *basePingReq
				req.Form = nil
				req.PostForm = nil
				req.Body = http.NoBody
				handler.ServeHTTP(w, &req)
				if w.status != http.StatusCreated {
					b.Errorf("unexpected /ping status=%d", w.status)
					return
				}
			} else {
				req := *baseCountsReq
				req.Form = nil
				req.PostForm = nil
				req.Body = http.NoBody
				handler.ServeHTTP(w, &req)
				if w.status != http.StatusOK {
					b.Errorf("unexpected /counts status=%d", w.status)
					return
				}
			}
			iter++
		}
	})
}
