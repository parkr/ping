package database_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/v2/database"
)

var benchStringSink string

func realisticVisit() database.Visit {
	return database.Visit{
		IP:        "192.0.2.42",
		Host:      "blog.example.org",
		Path:      "/2026/12/16/making-go-sqlite-writes-faster",
		UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		CreatedAt: time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC).Format(database.SQLDateTimeFormat),
	}
}

func benchmarkVisitSave(b *testing.B, db *sqlx.DB, isWAL bool) {
	b.Helper()
	b.ReportAllocs()
	v := realisticVisit()
	resetInterval := 5000
	if isWAL {
		resetInterval = 2500
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i > 0 && i%resetInterval == 0 {
			b.StopTimer()
			if _, err := db.Exec("DELETE FROM visits"); err != nil {
				b.Fatalf("DELETE FROM visits error: %v", err)
			}
			if isWAL {
				if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
					b.Fatalf("wal_checkpoint error: %v", err)
				}
			}
			b.StartTimer()
		}
		if err := v.Save(db); err != nil {
			b.Fatalf("Visit.Save() error: %v", err)
		}
	}
	b.StopTimer()
	if err := db.Close(); err != nil {
		b.Fatalf("db.Close() error: %v", err)
	}
}

func BenchmarkVisitSave_InMemory(b *testing.B) {
	db, err := database.InitializeForTest()
	if err != nil {
		b.Fatalf("InitializeForTest() error: %v", err)
	}
	benchmarkVisitSave(b, db, false)
}

func BenchmarkVisitSave_WALFile(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "bench.sqlite3")
	db, err := database.Initialize(dbPath)
	if err != nil {
		b.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}
	benchmarkVisitSave(b, db, true)
}

func BenchmarkVisitValidate(b *testing.B) {
	b.ReportAllocs()
	v := realisticVisit()
	b.ResetTimer()
	for b.Loop() {
		if err := v.Validate(); err != nil {
			b.Fatalf("Visit.Validate() error: %v", err)
		}
	}
}

func BenchmarkVisitString(b *testing.B) {
	b.ReportAllocs()
	v := realisticVisit()
	var s string
	b.ResetTimer()
	for b.Loop() {
		s = v.String()
	}
	benchStringSink = s
}
