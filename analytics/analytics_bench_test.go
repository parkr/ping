package analytics

import (
	"fmt"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/v2/database"
)

func seedAnalyticsBenchDB(b *testing.B, totalRows, hostCount, pathCount int) *sqlx.DB {
	b.Helper()

	db, err := database.InitializeForTest()
	if err != nil {
		b.Fatalf("InitializeForTest error: %v", err)
	}
	b.Cleanup(func() {
		_ = db.Close()
	})

	tx, err := db.Begin()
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
		paths[i] = fmt.Sprintf("/post-%d", i+1)
	}

	ips := make([]string, 250)
	for i := range ips {
		ips[i] = fmt.Sprintf("192.0.2.%d", (i%254)+1)
	}

	for i := 0; i < totalRows; i++ {
		host := hosts[i%hostCount]
		path := paths[i%pathCount]
		// Ensure repeated visits to ("example.org", "/post-1") with varied IPs;
		// stride 13 is coprime to 5 and 100 so all other hosts/paths still appear.
		if i%13 == 0 {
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

	return db
}

func BenchmarkCountsForHostPath(b *testing.B) {
	db := seedAnalyticsBenchDB(b, 5000, 5, 100)

	views, visitors, err := CountsForHostPath(db, "example.org", "/post-1")
	if err != nil {
		b.Fatalf("CountsForHostPath warmup failed: %v", err)
	}
	if views == 0 || visitors == 0 {
		b.Fatalf("expected non-zero warmup counts, got views=%d visitors=%d", views, visitors)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, u, err := CountsForHostPath(db, "example.org", "/post-1")
		if err != nil {
			b.Fatalf("CountsForHostPath failed: %v", err)
		}
		if v != views || u != visitors {
			b.Fatalf("unexpected counts: got (%d, %d), want (%d, %d)", v, u, views, visitors)
		}
	}
}

func BenchmarkAllHosts(b *testing.B) {
	db := seedAnalyticsBenchDB(b, 5000, 5, 100)

	hosts, err := AllHosts(db)
	if err != nil {
		b.Fatalf("AllHosts warmup failed: %v", err)
	}
	if len(hosts) != 5 {
		b.Fatalf("expected 5 distinct hosts, got %d", len(hosts))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := AllHosts(db)
		if err != nil {
			b.Fatalf("AllHosts failed: %v", err)
		}
		if len(got) != 5 {
			b.Fatalf("expected 5 hosts, got %d", len(got))
		}
	}
}

func BenchmarkAllPaths(b *testing.B) {
	db := seedAnalyticsBenchDB(b, 5000, 5, 100)

	paths, err := AllPaths(db)
	if err != nil {
		b.Fatalf("AllPaths warmup failed: %v", err)
	}
	if len(paths) != 100 {
		b.Fatalf("expected 100 distinct paths, got %d", len(paths))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := AllPaths(db)
		if err != nil {
			b.Fatalf("AllPaths failed: %v", err)
		}
		if len(got) != 100 {
			b.Fatalf("expected 100 paths, got %d", len(got))
		}
	}
}
