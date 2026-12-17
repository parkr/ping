package database_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
	"github.com/parkr/ping/v2/analytics"
	"github.com/parkr/ping/v2/database"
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
		name    string
		visit   database.Visit
		wantErr string
	}{
		{
			name:    "oversized IP",
			wantErr: "ip exceeds maximum length of 45",
			visit: database.Visit{
				IP:        strings.Repeat("1", 46),
				Host:      "example.org",
				Path:      "/",
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name:    "oversized Host",
			wantErr: "host exceeds maximum length of 253",
			visit: database.Visit{
				IP:        "127.0.0.1",
				Host:      strings.Repeat("h", 254),
				Path:      "/",
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name:    "oversized Path",
			wantErr: "path exceeds maximum length of 2048",
			visit: database.Visit{
				IP:        "127.0.0.1",
				Host:      "example.org",
				Path:      "/" + strings.Repeat("p", 2048),
				UserAgent: "ua",
				CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
			},
		},
		{
			name:    "oversized UserAgent",
			wantErr: "user_agent exceeds maximum length of 512",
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
			if err := tc.visit.Validate(); err == nil || err.Error() != tc.wantErr {
				t.Errorf("%s: Validate() error = %v, want %q", tc.name, err, tc.wantErr)
			}
			if err := tc.visit.Save(db); err == nil || err.Error() != tc.wantErr {
				t.Errorf("%s: Save() error = %v, want %q", tc.name, err, tc.wantErr)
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

func TestVisitString(t *testing.T) {
	v := &database.Visit{
		IP:        "192.0.2.42",
		Host:      "blog.example.org",
		Path:      "/posts/hello?x=1",
		UserAgent: "TestAgent/1.0",
		CreatedAt: "2026-12-16 20:00:00",
	}
	want := "<2026-12-16 20:00:00 | 192.0.2.42 requested blog.example.org/posts/hello?x=1 @ TestAgent/1.0>"
	if got := v.String(); got != want {
		t.Errorf("Visit.String() = %q, want %q", got, want)
	}

	empty := &database.Visit{}
	wantEmpty := "< |  requested  @ >"
	if got := empty.String(); got != wantEmpty {
		t.Errorf("empty Visit.String() = %q, want %q", got, wantEmpty)
	}
}

func assertSavedVisit(t *testing.T, db *sqlx.DB, id int, want database.Visit) {
	t.Helper()
	got, err := database.Get(db, id)
	if err != nil {
		t.Fatalf("Get(db, %d) error: %v", id, err)
	}
	parsedCreatedAt, err := time.Parse(time.RFC3339, got.CreatedAt)
	if err != nil {
		t.Fatalf("parsing CreatedAt %q as RFC3339: %v", got.CreatedAt, err)
	}
	got.CreatedAt = parsedCreatedAt.UTC().Format(database.SQLDateTimeFormat)
	if got != want {
		t.Fatalf("Get(db, %d) = %+v, want %+v", id, got, want)
	}
}

func TestVisitSave_CloseReopenAndSwapDB(t *testing.T) {
	var nilVisit *database.Visit
	if err := nilVisit.Save(nil); err == nil || err.Error() != "visit must not be nil" {
		t.Fatalf("nilVisit.Save(nil) error = %v, want %q", err, "visit must not be nil")
	}

	oversized := &database.Visit{IP: strings.Repeat("1", 46)}
	if err := oversized.Save(nil); err == nil || err.Error() != "ip exceeds maximum length of 45" {
		t.Fatalf("oversized.Save(nil) error = %v, want %q", err, "ip exceeds maximum length of 45")
	}

	v1 := database.Visit{
		IP:        "192.0.2.10",
		Host:      "one.example.org",
		Path:      "/first",
		UserAgent: "ua-1",
		CreatedAt: "2026-12-16 20:01:00",
	}
	if err := v1.Save(nil); err == nil || err.Error() != "database must not be nil" {
		t.Fatalf("v1.Save(nil) error = %v, want %q", err, "database must not be nil")
	}

	dbPath := filepath.Join(t.TempDir(), "swap.sqlite3")
	db1, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}

	if err := v1.Save(db1); err != nil {
		_ = db1.Close()
		t.Fatalf("v1.Save(db1) error: %v", err)
	}
	assertSavedVisit(t, db1, 1, v1)

	if err := db1.Close(); err != nil {
		t.Fatalf("db1.Close() error: %v", err)
	}
	if err := v1.Save(db1); err == nil {
		t.Fatal("expected error saving to closed db1, got nil")
	}

	db2, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("reopening db2 error: %v", err)
	}
	defer db2.Close()

	v2 := database.Visit{
		IP:        "192.0.2.20",
		Host:      "two.example.org",
		Path:      "/second",
		UserAgent: "ua-2",
		CreatedAt: "2026-12-16 20:02:00",
	}
	if err := v2.Save(db2); err != nil {
		t.Fatalf("v2.Save(db2) error: %v", err)
	}
	assertSavedVisit(t, db2, 2, v2)

	db3, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest() error: %v", err)
	}
	defer db3.Close()

	v3 := database.Visit{
		IP:        "192.0.2.30",
		Host:      "three.example.org",
		Path:      "/third",
		UserAgent: "ua-3",
		CreatedAt: "2026-12-16 20:03:00",
	}
	if err := v3.Save(db3); err != nil {
		t.Fatalf("v3.Save(db3) error: %v", err)
	}
	assertSavedVisit(t, db3, 1, v3)

	// Swap back to db2 to confirm the cached prepared statement transitions cleanly between live DBs.
	v4 := database.Visit{
		IP:        "192.0.2.40",
		Host:      "four.example.org",
		Path:      "/fourth",
		UserAgent: "ua-4",
		CreatedAt: "2026-12-16 20:04:00",
	}
	if err := v4.Save(db2); err != nil {
		t.Fatalf("v4.Save(db2) error: %v", err)
	}
	assertSavedVisit(t, db2, 3, v4)

	// Saving to a distinct already-closed DB exercises the slow-path Prepare error without breaking cached db2.
	closedDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest() for closedDB error: %v", err)
	}
	if err := closedDB.Close(); err != nil {
		t.Fatalf("closedDB.Close() error: %v", err)
	}
	if err := v4.Save(closedDB); err == nil {
		t.Fatal("expected error saving to distinct closedDB, got nil")
	}
	if err := v4.Save(db2); err != nil {
		t.Fatalf("v4.Save(db2) after closedDB error: %v", err)
	}
	assertSavedVisit(t, db2, 4, v4)
}

func TestVisitSave_ConcurrentDistinctDBs(t *testing.T) {
	tmpDir := t.TempDir()
	db1, err := database.Initialize(filepath.Join(tmpDir, "db1.sqlite3"))
	if err != nil {
		t.Fatalf("Initialize db1 error: %v", err)
	}
	defer db1.Close()

	db2, err := database.Initialize(filepath.Join(tmpDir, "db2.sqlite3"))
	if err != nil {
		t.Fatalf("Initialize db2 error: %v", err)
	}
	defer db2.Close()

	const (
		writersPerDB = 8
		writesEach   = 25
	)

	start := make(chan struct{})
	errCh := make(chan error, writersPerDB*writesEach*2)
	var wg sync.WaitGroup

	launchWriters := func(dbLabel string, targetDB *sqlx.DB) {
		for w := 0; w < writersPerDB; w++ {
			wg.Add(1)
			go func(workerID int) {
				defer wg.Done()
				<-start
				for i := 0; i < writesEach; i++ {
					v := &database.Visit{
						IP:        fmt.Sprintf("192.0.2.%d", workerID+1),
						Host:      dbLabel + ".example.org",
						Path:      fmt.Sprintf("/%s/%d", dbLabel, i),
						UserAgent: "concurrent-distinct-db-test",
						CreatedAt: "2026-12-16 20:05:00",
					}
					if err := v.Save(targetDB); err != nil {
						errCh <- fmt.Errorf("%s worker %d iter %d: %w", dbLabel, workerID, i, err)
						return
					}
				}
			}(w)
		}
	}

	launchWriters("db1", db1)
	launchWriters("db2", db2)

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("concurrent Save error: %v", err)
	}

	for _, tc := range []struct {
		label string
		db    *sqlx.DB
	}{
		{label: "db1", db: db1},
		{label: "db2", db: db2},
	} {
		var count int
		if err := tc.db.Get(&count, "SELECT COUNT(*) FROM visits WHERE host = ?;", tc.label+".example.org"); err != nil {
			t.Fatalf("counting %s visits: %v", tc.label, err)
		}
		if count != writersPerDB*writesEach {
			t.Errorf("%s: expected %d visits, got %d", tc.label, writersPerDB*writesEach, count)
		}
	}
}

func assertReadOnlyEnforcement(t *testing.T, roDB *sqlx.DB, wantCount int) {
	t.Helper()

	var queryOnly int
	if err := roDB.QueryRow("PRAGMA query_only;").Scan(&queryOnly); err != nil {
		t.Fatalf("querying PRAGMA query_only: %v", err)
	}
	if queryOnly != 1 {
		t.Errorf("expected PRAGMA query_only=1, got %d", queryOnly)
	}

	var busyTimeout int
	if err := roDB.QueryRow("PRAGMA busy_timeout;").Scan(&busyTimeout); err != nil {
		t.Fatalf("querying PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("expected PRAGMA busy_timeout=5000, got %d", busyTimeout)
	}

	var count int
	if err := roDB.Get(&count, "SELECT COUNT(*) FROM visits;"); err != nil {
		t.Fatalf("SELECT COUNT(*) on read-only db failed: %v", err)
	}
	if count != wantCount {
		t.Errorf("SELECT COUNT(*) = %d, want %d", count, wantCount)
	}

	writeStmts := []struct {
		name string
		sql  string
	}{
		{
			name: "INSERT",
			sql:  `INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES ('127.0.0.1', 'example.org', '/blocked', 'ua', '2026-12-17 00:00:00')`,
		},
		{
			name: "UPDATE",
			sql:  `UPDATE visits SET path = '/mutated'`,
		},
		{
			name: "DELETE",
			sql:  `DELETE FROM visits`,
		},
		{
			name: "CREATE TABLE",
			sql:  `CREATE TABLE blocked_write (id integer PRIMARY KEY)`,
		},
	}

	for _, stmt := range writeStmts {
		if _, err := roDB.Exec(stmt.sql); err == nil {
			t.Errorf("%s unexpectedly succeeded on read-only connection", stmt.name)
		}
	}
}

func TestInitializeReadOnly_RejectsInvalidAndNonexistentInputs(t *testing.T) {
	tmpDir := t.TempDir()
	existingPath := filepath.Join(tmpDir, "existing.sqlite3")
	wdb, err := database.Initialize(existingPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", existingPath, err)
	}
	_ = wdb.Close()

	missingPath := filepath.Join(tmpDir, "missing.sqlite3")
	missingURIPath := filepath.Join(tmpDir, "missing-uri.sqlite3")
	corruptPath := filepath.Join(tmpDir, "corrupt.sqlite3")
	if err := os.WriteFile(corruptPath, []byte("not a valid sqlite database"), 0600); err != nil {
		t.Fatalf("writing corrupt file: %v", err)
	}

	invalidCases := []struct {
		name string
		conn string
	}{
		{name: "empty", conn: ""},
		{name: "spaces", conn: "   "},
		{name: "tabs and newlines", conn: "\t\n"},
		{name: "in-memory", conn: ":memory:"},
		{name: "in-memory with whitespace", conn: " :memory: "},
		{name: "file URI empty", conn: "file:"},
		{name: "file URI empty with query", conn: "file:?mode=ro"},
		{name: "file URI :memory:", conn: "file::memory:"},
		{name: "file URI :memory: shared", conn: "file::memory:?cache=shared"},
		{name: "file URI mode=memory", conn: "file:" + filepath.ToSlash(existingPath) + "?mode=memory"},
		{name: "file URI conflicting mode=ro and mode=memory", conn: "file:" + filepath.ToSlash(existingPath) + "?mode=ro&mode=memory"},
		{name: "file URI invalid query escape", conn: "file:" + filepath.ToSlash(existingPath) + "?bad=%ZZ"},
		{name: "nonexistent plain path", conn: missingPath},
		{name: "nonexistent file URI with rwc", conn: "file:" + filepath.ToSlash(missingURIPath) + "?mode=rwc&_query_only=0"},
		{name: "corrupt db file", conn: corruptPath},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			roDB, err := database.InitializeReadOnly(tc.conn)
			if err == nil {
				if roDB != nil {
					_ = roDB.Close()
				}
				t.Fatalf("InitializeReadOnly(%q) expected error, got nil", tc.conn)
			}
			if roDB != nil {
				_ = roDB.Close()
				t.Fatalf("InitializeReadOnly(%q) expected nil db on error, got non-nil", tc.conn)
			}
		})
	}

	for _, p := range []string{missingPath, missingURIPath} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("InitializeReadOnly unexpectedly created nonexistent file %q (stat err=%v)", p, err)
		}
	}
}

func TestInitializeReadOnly_EnforcesReadOnlyAndSpecialPathsAndOverrides(t *testing.T) {
	tmpDir := t.TempDir()
	specialDir := filepath.Join(tmpDir, "dir with spaces")
	if err := os.MkdirAll(specialDir, 0750); err != nil {
		t.Fatalf("mkdir %q: %v", specialDir, err)
	}
	specialName := "visit #1 %25test%.sqlite3"
	specialPath := filepath.Join(specialDir, specialName)

	writerDB, err := database.Initialize(specialPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", specialPath, err)
	}
	defer writerDB.Close()

	seed := &database.Visit{
		IP:        "192.0.2.5",
		Host:      "example.org",
		Path:      "/special",
		UserAgent: "test-ua",
		CreatedAt: "2026-12-17 00:00:00",
	}
	if err := seed.Save(writerDB); err != nil {
		t.Fatalf("seeding specialPath: %v", err)
	}

	roSpecial, err := database.InitializeReadOnly(specialPath)
	if err != nil {
		t.Fatalf("InitializeReadOnly(%q) error: %v", specialPath, err)
	}
	defer roSpecial.Close()

	wantMaxConns := min(max(runtime.GOMAXPROCS(0), 2), 8)
	if got := roSpecial.Stats().MaxOpenConnections; got != wantMaxConns {
		t.Errorf("expected MaxOpenConnections=%d, got %d", wantMaxConns, got)
	}
	assertReadOnlyEnforcement(t, roSpecial, 1)

	// Hold multiple connections simultaneously to verify pool-wide PRAGMA enforcement.
	ctx := context.Background()
	conns := make([]*sql.Conn, 0, wantMaxConns)
	for i := 0; i < wantMaxConns; i++ {
		c, err := roSpecial.Conn(ctx)
		if err != nil {
			t.Fatalf("acquiring pooled conn %d: %v", i, err)
		}
		conns = append(conns, c)
		var qOnly, timeout int
		if err := c.QueryRowContext(ctx, "PRAGMA query_only;").Scan(&qOnly); err != nil || qOnly != 1 {
			t.Errorf("conn %d PRAGMA query_only = (%d, %v), want (1, nil)", i, qOnly, err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout;").Scan(&timeout); err != nil || timeout != 5000 {
			t.Errorf("conn %d PRAGMA busy_timeout = (%d, %v), want (5000, nil)", i, timeout, err)
		}
	}
	for _, c := range conns {
		_ = c.Close()
	}

	assertNoUnexpectedFiles := func(dir, dbName string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if name != dbName && name != dbName+"-wal" && name != dbName+"-shm" {
				t.Errorf("unexpected file created in %q: %q", dir, name)
			}
		}
	}

	// Confirm escaping prevented creating truncated files at '#'.
	assertNoUnexpectedFiles(specialDir, specialName)

	// Also verify a literal '?' in the filename (alongside '#', '%', and spaces)
	// is escaped properly rather than parsed as a URI query string.
	qDir := filepath.Join(tmpDir, "question dir")
	if err := os.MkdirAll(qDir, 0750); err != nil {
		t.Fatalf("mkdir %q: %v", qDir, err)
	}
	seedPath := filepath.Join(qDir, "seed.sqlite3")
	seedDB, err := database.Initialize(seedPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", seedPath, err)
	}
	if err := seed.Save(seedDB); err != nil {
		_ = seedDB.Close()
		t.Fatalf("seeding qDir db: %v", err)
	}
	if err := seedDB.Close(); err != nil {
		t.Fatalf("closing seedDB: %v", err)
	}
	qName := "visit #1?%25test%.sqlite3"
	qPath := filepath.Join(qDir, qName)
	if err := os.Rename(seedPath, qPath); err != nil {
		t.Fatalf("renaming to %q: %v", qPath, err)
	}
	roQ, err := database.InitializeReadOnly(qPath)
	if err != nil {
		t.Fatalf("InitializeReadOnly(%q) error: %v", qPath, err)
	}
	defer roQ.Close()
	assertReadOnlyEnforcement(t, roQ, 1)
	assertNoUnexpectedFiles(qDir, qName)

	// Verify file: URI query parameter overrides force read-only enforcement.
	stdPath := filepath.Join(tmpDir, "uri-override.sqlite3")
	stdWriter, err := database.Initialize(stdPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", stdPath, err)
	}
	defer stdWriter.Close()
	if err := seed.Save(stdWriter); err != nil {
		t.Fatalf("seeding stdPath: %v", err)
	}

	slashPath := filepath.ToSlash(stdPath)
	uriCases := []struct {
		name string
		dsn  string
	}{
		{
			name: "plain file URI",
			dsn:  "file:" + slashPath,
		},
		{
			name: "overrides mode=rwc, _query_only=0, _busy_timeout=0, _timeout=0, strips fragment",
			dsn:  "file:" + slashPath + "?mode=rwc&_query_only=0&_busy_timeout=0&_timeout=0#fragment",
		},
		{
			name: "overrides mode=rw and _query_only=false",
			dsn:  "file:" + slashPath + "?cache=private&mode=rw&_query_only=false",
		},
	}

	for _, tc := range uriCases {
		t.Run(tc.name, func(t *testing.T) {
			roURI, err := database.InitializeReadOnly(tc.dsn)
			if err != nil {
				t.Fatalf("InitializeReadOnly(%q) error: %v", tc.dsn, err)
			}
			defer roURI.Close()
			assertReadOnlyEnforcement(t, roURI, 1)
		})
	}
}

func TestInitializeReadOnly_ConcurrentWritersAndReaders_NoBusyError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wal-ro-stress.sqlite3")
	writerDB, err := database.Initialize(dbPath)
	if err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}
	defer writerDB.Close()

	readerDB, err := database.InitializeReadOnly(dbPath)
	if err != nil {
		t.Fatalf("InitializeReadOnly(%q) error: %v", dbPath, err)
	}
	defer readerDB.Close()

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
					Path:      "/concurrent-ro",
					UserAgent: "stress-test",
					CreatedAt: time.Now().UTC().Format(database.SQLDateTimeFormat),
				}
				if err := v.Save(writerDB); err != nil {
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
				views, visitors, err := analytics.CountsForHostPath(readerDB, "example.org", "/concurrent-ro")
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
		t.Errorf("concurrent read/write error: %v", err)
	}

	views, visitors, err := analytics.CountsForHostPath(readerDB, "example.org", "/concurrent-ro")
	if err != nil {
		t.Fatalf("final CountsForHostPath(readerDB) error: %v", err)
	}
	if views != writers*writesPerWriter {
		t.Errorf("expected %d views, got %d", writers*writesPerWriter, views)
	}
	if visitors != writers {
		t.Errorf("expected %d visitors, got %d", writers, visitors)
	}
}
