package database_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
	"github.com/parkr/ping/analytics"
	"github.com/parkr/ping/database"
)

func TestInitialize_RejectsEmptyAndInvalidDB(t *testing.T) {
	for _, conn := range []string{"", "   ", "\t\n"} {
		db, err := database.Initialize(conn)
		if err == nil {
			if db != nil {
				_ = db.Close()
			}
			t.Fatalf("Initialize(%q) expected error, got nil", conn)
		}
		if db != nil {
			_ = db.Close()
			t.Fatalf("Initialize(%q) expected nil db on error, got non-nil", conn)
		}
	}

	corruptPath := filepath.Join(t.TempDir(), "corrupt.sqlite3")
	if err := os.WriteFile(corruptPath, []byte("not a valid sqlite database"), 0600); err != nil {
		t.Fatalf("writing corrupt file: %v", err)
	}
	db, err := database.Initialize(corruptPath)
	if err == nil {
		_ = db.Close()
		t.Fatal("Initialize(corruptPath) expected error, got nil")
	}
	if db != nil {
		_ = db.Close()
		t.Fatal("Initialize(corruptPath) expected nil db on error, got non-nil")
	}
}

func TestInitialize_WALAndBusyTimeout(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ping.sqlite3")
	db, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}
	defer db.Close()

	if maxConns := db.Stats().MaxOpenConnections; maxConns != 1 {
		t.Errorf("expected MaxOpenConnections=1, got %d", maxConns)
	}

	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("querying journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("expected journal_mode=wal, got %q", journalMode)
	}

	var busyTimeout int
	if err := db.QueryRow("PRAGMA busy_timeout;").Scan(&busyTimeout); err != nil {
		t.Fatalf("querying busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("expected busy_timeout=5000, got %d", busyTimeout)
	}

	var synchronous int
	if err := db.QueryRow("PRAGMA synchronous;").Scan(&synchronous); err != nil {
		t.Fatalf("querying synchronous: %v", err)
	}
	if synchronous != 1 {
		t.Errorf("expected synchronous=1 (NORMAL), got %d", synchronous)
	}

	var tempStore int
	if err := db.QueryRow("PRAGMA temp_store;").Scan(&tempStore); err != nil {
		t.Fatalf("querying temp_store: %v", err)
	}
	if tempStore != 2 {
		t.Errorf("expected temp_store=2 (MEMORY), got %d", tempStore)
	}
}

func TestInitialize_PreExistingDBCreatesIndexesAndUsesQueryPlans(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite3")

	// Simulate an existing DB created before indexes existed.
	legacyDB, err := sqlx.Connect("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("opening legacy db: %v", err)
	}
	_, err = legacyDB.Exec(`CREATE TABLE visits (
		id integer NOT NULL PRIMARY KEY AUTOINCREMENT,
		ip varchar(255) NOT NULL,
		host text NOT NULL,
		user_agent text NOT NULL,
		path text NOT NULL,
		created_at datetime NOT NULL
	);`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatalf("creating legacy table: %v", err)
	}
	_, err = legacyDB.Exec(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES
		('127.0.0.1', 'example.org', '/root', 'ua', datetime('now')),
		('127.0.0.2', 'example.org', '/foo', 'ua', datetime('now'));`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatalf("seeding legacy table: %v", err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("closing legacy db: %v", err)
	}

	db, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("Initialize on pre-existing db failed: %v", err)
	}
	defer db.Close()

	assertIndexesAndPlans(t, db)

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest failed: %v", err)
	}
	defer testDB.Close()

	assertIndexesAndPlans(t, testDB)
}

func assertIndexesAndPlans(t *testing.T, db *sqlx.DB) {
	t.Helper()

	var indexes []string
	err := db.Select(&indexes, `SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='visits' ORDER BY name;`)
	if err != nil {
		t.Fatalf("listing indexes: %v", err)
	}
	wantIndexes := map[string]bool{
		"idx_visits_host_path_ip": false,
		"idx_visits_path":         false,
	}
	for _, idx := range indexes {
		if _, ok := wantIndexes[idx]; ok {
			wantIndexes[idx] = true
		}
	}
	for name, found := range wantIndexes {
		if !found {
			t.Errorf("expected index %q to exist; got indexes %v", name, indexes)
		}
	}

	planQueries := []struct {
		query     string
		args      []any
		wantIndex string
	}{
		{
			query:     "EXPLAIN QUERY PLAN " + analytics.QueryCountsPerHostPath,
			args:      []any{"example.org", "/root"},
			wantIndex: "idx_visits_host_path_ip",
		},
		{
			query:     "EXPLAIN QUERY PLAN " + analytics.QueryAllPaths,
			wantIndex: "idx_visits_path",
		},
	}

	for _, pq := range planQueries {
		rows, err := db.Query(pq.query, pq.args...)
		if err != nil {
			t.Fatalf("querying plan %q: %v", pq.query, err)
		}
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				_ = rows.Close()
				t.Fatalf("scanning query plan: %v", err)
			}
			details = append(details, detail)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("iterating query plan: %v", err)
		}
		_ = rows.Close()

		joined := strings.Join(details, " | ")
		if !strings.Contains(joined, pq.wantIndex) {
			t.Errorf("expected query plan for %q to use %q, got %q", pq.query, pq.wantIndex, joined)
		}
	}
}

func TestVisitValidateAndSave(t *testing.T) {
	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest error: %v", err)
	}
	defer db.Close()

	var nilVisit *database.Visit
	if err := nilVisit.Validate(); err == nil {
		t.Error("expected error validating nil visit")
	}

	maxValid := database.Visit{
		IP:        strings.Repeat("a", 45),
		Host:      strings.Repeat("b", 253),
		Path:      "/" + strings.Repeat("c", 2047),
		UserAgent: strings.Repeat("d", 512),
		CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
	}
	if err := maxValid.Save(db); err != nil {
		t.Fatalf("expected boundary visit to save, got: %v", err)
	}

	emptyFieldsValid := database.Visit{
		IP:        "",
		Host:      "example.org",
		Path:      "",
		UserAgent: "ua",
		CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
	}
	if err := emptyFieldsValid.Save(db); err != nil {
		t.Fatalf("expected empty IP/Path visit to save, got: %v", err)
	}

	invalidCases := []struct {
		name  string
		visit database.Visit
	}{
		{
			name: "oversized IP",
			visit: database.Visit{
				IP:        strings.Repeat("1", 46),
				Host:      "example.org",
				Path:      "/",
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name: "oversized Host",
			visit: database.Visit{
				IP:        "127.0.0.1",
				Host:      strings.Repeat("h", 254),
				Path:      "/",
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name: "oversized Path",
			visit: database.Visit{
				IP:        "127.0.0.1",
				Host:      "example.org",
				Path:      "/" + strings.Repeat("p", 2048),
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name: "oversized UserAgent",
			visit: database.Visit{
				IP:        "127.0.0.1",
				Host:      "example.org",
				Path:      "/",
				UserAgent: strings.Repeat("u", 513),
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.visit.Validate(); err == nil {
				t.Errorf("%s: expected Validate() error, got nil", tc.name)
			}
			if err := tc.visit.Save(db); err == nil {
				t.Errorf("%s: expected Save() error, got nil", tc.name)
			}
		})
	}

	var count int
	if err := db.Get(&count, "SELECT COUNT(*) FROM visits;"); err != nil {
		t.Fatalf("counting visits: %v", err)
	}
	if count != 2 {
		t.Errorf("expected only 2 valid visits in db, got %d", count)
	}
}

func TestConcurrentSavesAndCounts_NoBusyError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent.sqlite3")
	db, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}
	defer db.Close()

	const (
		writers         = 16
		writesPerWriter = 25
		readers         = 16
		readsPerReader  = 25
	)

	start := make(chan struct{})
	errCh := make(chan error, writers*writesPerWriter+readers*readsPerReader)
	var wg sync.WaitGroup

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			<-start
			ip := fmt.Sprintf("192.0.2.%d", workerID+1)
			for i := 0; i < writesPerWriter; i++ {
				v := &database.Visit{
					IP:        ip,
					Host:      "example.org",
					Path:      "/concurrent",
					UserAgent: "stress-test",
					CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
				}
				if err := v.Save(db); err != nil {
					errCh <- fmt.Errorf("writer %d iter %d: %w", workerID, i, err)
					return
				}
			}
		}(w)
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(readerID int) {
			defer wg.Done()
			<-start
			for i := 0; i < readsPerReader; i++ {
				views, visitors, err := analytics.CountsForHostPath(db, "example.org", "/concurrent")
				if err != nil {
					errCh <- fmt.Errorf("reader %d iter %d: %w", readerID, i, err)
					return
				}
				if visitors > views {
					errCh <- fmt.Errorf("reader %d iter %d: visitors (%d) > views (%d)", readerID, i, visitors, views)
					return
				}
			}
		}(r)
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("concurrent access error: %v", err)
	}

	views, visitors, err := analytics.CountsForHostPath(db, "example.org", "/concurrent")
	if err != nil {
		t.Fatalf("final CountsForHostPath error: %v", err)
	}
	if views != writers*writesPerWriter {
		t.Errorf("expected %d views, got %d", writers*writesPerWriter, views)
	}
	if visitors != writers {
		t.Errorf("expected %d visitors, got %d", writers, visitors)
	}
}
