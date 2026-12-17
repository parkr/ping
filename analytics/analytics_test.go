package analytics

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/v2/database"
)

func initDB() (*sqlx.DB, error) {
	db, err := database.InitializeForTest()
	if err != nil {
		return db, err
	}
	_, err = db.Exec(`
		INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES
		('127.0.0.1', 'example.org', '/root', 'go test client', datetime('now')),
		('127.0.0.1', 'example.org', '/foo', 'go test client', datetime('now'));`)
	return db, err
}

func TestVisitorsForPath(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	visitors, err := VisitorsForHostPath(db, "example.org", "/root")

	if err != nil {
		t.Fatal(err)
	}

	if visitors != 1 {
		t.Errorf("expected 1 visitor, got: %d", visitors)
	}
}

func TestViewsForHostPath(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	views, err := ViewsForHostPath(db, "example.org", "/root")

	if err != nil {
		t.Fatal(err)
	}

	if views != 1 {
		t.Errorf("expected 1 view, got: %d", views)
	}
}

func TestAllPaths(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	paths, err := AllPaths(db)

	if err != nil {
		t.Fatal(err)
	}

	if len(paths) != 2 {
		t.Fatalf("Got %d paths, want 2", len(paths))
	}

	expected := "/foo"

	if paths[0] != expected {
		t.Errorf("Got %v want %v", paths[0], expected)
	}

	expected = "/root"

	if paths[1] != expected {
		t.Errorf("Got %v want: %v", paths[1], expected)
	}
}

func TestAllHosts(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	hosts, err := AllHosts(db)

	if err != nil {
		t.Fatal(err)
	}

	expected := "example.org"

	if hosts[0] != expected {
		t.Errorf("Got %v want %v", hosts[0], expected)
	}
}

func TestListDistinctColumnHost(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	hosts, err := ListDistinctColumn(db, "host")

	if err != nil {
		t.Fatal(err)
	}

	expected := "example.org"

	if hosts[0] != expected {
		t.Errorf("Got %v want %v", hosts[0], expected)
	}

	if len(hosts) > 1 {
		t.Errorf("Got %d hosts, wanted 1", len(hosts))
	}
}

func TestListDistinctColumnPath(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	paths, err := ListDistinctColumn(db, "path")

	if err != nil {
		t.Fatal(err)
	}

	if len(paths) != 2 {
		t.Fatalf("Got %d paths, want 2", len(paths))
	}

	if paths[0] != "/foo" {
		t.Errorf("Got %v want %v", paths[0], "/foo")
	}

	if paths[1] != "/root" {
		t.Errorf("Got %v want %v", paths[1], "/root")
	}
}

func TestListDistinctColumnError(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	hosts, err := ListDistinctColumn(db, "mehehe")

	if err == nil {
		t.Errorf("Expected an SQL error, got %v", hosts)
	}
}

func TestCountsForHostPath(t *testing.T) {
	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES
		('10.0.0.1', 'example.org', '/post', 'ua1', datetime('now')),
		('10.0.0.1', 'example.org', '/post', 'ua1', datetime('now')),
		('10.0.0.2', 'example.org', '/post', 'ua2', datetime('now')),
		('10.0.0.3', 'other.org', '/post', 'ua3', datetime('now'));`)
	if err != nil {
		t.Fatalf("unable to insert test visits: %v", err)
	}

	views, visitors, err := CountsForHostPath(db, "example.org", "/post")
	if err != nil {
		t.Fatalf("CountsForHostPath returned error: %v", err)
	}
	if views != 3 {
		t.Errorf("expected 3 views, got %d", views)
	}
	if visitors != 2 {
		t.Errorf("expected 2 visitors, got %d", visitors)
	}

	views, visitors, err = CountsForHostPath(db, "example.org", "/missing")
	if err != nil {
		t.Fatalf("CountsForHostPath returned error on missing path: %v", err)
	}
	if views != 0 || visitors != 0 {
		t.Errorf("expected (0, 0) for missing path, got (%d, %d)", views, visitors)
	}
}

func TestEmptyDBResultsNonNil(t *testing.T) {
	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	paths, err := AllPaths(db)
	if err != nil {
		t.Fatalf("AllPaths error: %v", err)
	}
	if paths == nil || len(paths) != 0 {
		t.Errorf("expected non-nil empty slice from AllPaths, got %#v", paths)
	}

	hosts, err := AllHosts(db)
	if err != nil {
		t.Fatalf("AllHosts error: %v", err)
	}
	if hosts == nil || len(hosts) != 0 {
		t.Errorf("expected non-nil empty slice from AllHosts, got %#v", hosts)
	}

	for _, col := range []string{"host", "path"} {
		entries, err := ListDistinctColumn(db, col)
		if err != nil {
			t.Fatalf("ListDistinctColumn(%q) error: %v", col, err)
		}
		if entries == nil || len(entries) != 0 {
			t.Errorf("expected non-nil empty slice for %q, got %#v", col, entries)
		}
	}
}

func TestAllPathsAndHosts_DeterministicOrderAndLimit(t *testing.T) {
	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, ?, ?, 'ua', datetime('now'))`)
	if err != nil {
		t.Fatalf("prepare stmt: %v", err)
	}
	for i := 1005; i >= 1; i-- {
		host := fmt.Sprintf("h-%04d.example.org", i)
		path := fmt.Sprintf("/p-%04d", i)
		if _, err := stmt.Exec("127.0.0.1", host, path); err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	paths, err := AllPaths(db)
	if err != nil {
		t.Fatalf("AllPaths error: %v", err)
	}
	if len(paths) != 1000 {
		t.Fatalf("expected 1000 paths (limit), got %d", len(paths))
	}
	if paths[0] != "/p-0001" || paths[999] != "/p-1000" {
		t.Errorf("unexpected path bounds: first=%q last=%q", paths[0], paths[999])
	}

	hosts, err := AllHosts(db)
	if err != nil {
		t.Fatalf("AllHosts error: %v", err)
	}
	if len(hosts) != 1000 {
		t.Fatalf("expected 1000 hosts (limit), got %d", len(hosts))
	}
	if hosts[0] != "h-0001.example.org" || hosts[999] != "h-1000.example.org" {
		t.Errorf("unexpected host bounds: first=%q last=%q", hosts[0], hosts[999])
	}
}

func TestExplainQueryPlan_DistinctQueriesUseIndexes(t *testing.T) {
	db, err := initDB()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	cases := []struct {
		name      string
		query     string
		args      []any
		wantIndex string
	}{
		{
			name:      "QueryAllHosts",
			query:     "EXPLAIN QUERY PLAN " + QueryAllHosts,
			wantIndex: "idx_visits_host_path_ip",
		},
		{
			name:      "QueryAllPaths",
			query:     "EXPLAIN QUERY PLAN " + QueryAllPaths,
			wantIndex: "idx_visits_path",
		},
		{
			name:      "queryHostsPage",
			query:     "EXPLAIN QUERY PLAN " + queryHostsPage,
			args:      []any{100, 100, 0},
			wantIndex: "idx_visits_host_path_ip",
		},
		{
			name:      "queryPathsPage",
			query:     "EXPLAIN QUERY PLAN " + queryPathsPage,
			args:      []any{100, 100, 0},
			wantIndex: "idx_visits_path",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := db.Query(tc.query, tc.args...)
			if err != nil {
				t.Fatalf("querying plan: %v", err)
			}
			defer rows.Close()

			var details []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatalf("scanning query plan: %v", err)
				}
				details = append(details, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("iterating query plan: %v", err)
			}

			joined := strings.Join(details, " | ")
			t.Logf("%s plan: %s", tc.name, joined)
			if !strings.Contains(joined, tc.wantIndex) {
				t.Errorf("expected query plan for %s to use %q, got %q", tc.name, tc.wantIndex, joined)
			}
		})
	}
}

func TestDistinctPages_ValidationAndEdgeCases(t *testing.T) {
	t.Run("nil db", func(t *testing.T) {
		if _, _, err := CountsForHostPath(nil, "example.org", "/"); err == nil {
			t.Error("expected error for nil db in CountsForHostPath")
		}
		for _, call := range []func() ([]string, error){
			func() ([]string, error) { return PathsPage(nil, 10, 0) },
			func() ([]string, error) { return HostsPage(nil, 10, 0) },
			func() ([]string, error) { return ListDistinctColumnPage(nil, "path", 10, 0) },
		} {
			got, err := call()
			if err == nil {
				t.Error("expected error for nil db")
			}
			if got == nil || len(got) != 0 {
				t.Errorf("expected non-nil empty slice on nil db error, got %#v", got)
			}
		}
	})

	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	t.Run("invalid arguments", func(t *testing.T) {
		for _, limit := range []int{0, -1, -100} {
			if _, err := PathsPage(db, limit, 0); err == nil {
				t.Errorf("PathsPage(limit=%d) expected error, got nil", limit)
			}
			if _, err := HostsPage(db, limit, 0); err == nil {
				t.Errorf("HostsPage(limit=%d) expected error, got nil", limit)
			}
		}
		for _, offset := range []int{-1, -50} {
			if _, err := PathsPage(db, 10, offset); err == nil {
				t.Errorf("PathsPage(offset=%d) expected error, got nil", offset)
			}
			if _, err := HostsPage(db, 10, offset); err == nil {
				t.Errorf("HostsPage(offset=%d) expected error, got nil", offset)
			}
		}
		for _, col := range []string{"", "ip", "user_agent", "mehehe"} {
			if _, err := ListDistinctColumnPage(db, col, 10, 0); err == nil {
				t.Errorf("ListDistinctColumnPage(col=%q) expected error, got nil", col)
			}
			// Invalid column must fail even when offset >= maxDistinctLimit.
			if _, err := ListDistinctColumnPage(db, col, 10, maxDistinctLimit); err == nil {
				t.Errorf("ListDistinctColumnPage(col=%q, offset=1000) expected error, got nil", col)
			}
		}
	})

	t.Run("empty db", func(t *testing.T) {
		for _, tc := range []struct {
			limit, offset int
		}{
			{1, 0},
			{100, 0},
			{10, 5},
			{10, maxDistinctLimit},
		} {
			paths, err := PathsPage(db, tc.limit, tc.offset)
			if err != nil {
				t.Fatalf("PathsPage(%d, %d) error: %v", tc.limit, tc.offset, err)
			}
			if paths == nil || len(paths) != 0 {
				t.Errorf("PathsPage(%d, %d) = %#v, want non-nil empty slice", tc.limit, tc.offset, paths)
			}

			hosts, err := HostsPage(db, tc.limit, tc.offset)
			if err != nil {
				t.Fatalf("HostsPage(%d, %d) error: %v", tc.limit, tc.offset, err)
			}
			if hosts == nil || len(hosts) != 0 {
				t.Errorf("HostsPage(%d, %d) = %#v, want non-nil empty slice", tc.limit, tc.offset, hosts)
			}
		}
	})

	t.Run("empty string values and duplicates", func(t *testing.T) {
		_, err := db.Exec(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES
			('127.0.0.1', '', '', 'ua', datetime('now')),
			('127.0.0.2', '', '', 'ua', datetime('now')),
			('127.0.0.1', 'a.example.org', '/a', 'ua', datetime('now')),
			('127.0.0.2', 'a.example.org', '/a', 'ua', datetime('now')),
			('127.0.0.1', 'b.example.org', '/b', 'ua', datetime('now'));`)
		if err != nil {
			t.Fatalf("insert test rows: %v", err)
		}

		wantPaths := []string{"", "/a", "/b"}
		wantHosts := []string{"", "a.example.org", "b.example.org"}

		gotPaths, err := AllPaths(db)
		if err != nil || !slices.Equal(gotPaths, wantPaths) {
			t.Fatalf("AllPaths = (%v, %v), want (%v, nil)", gotPaths, err, wantPaths)
		}
		gotHosts, err := AllHosts(db)
		if err != nil || !slices.Equal(gotHosts, wantHosts) {
			t.Fatalf("AllHosts = (%v, %v), want (%v, nil)", gotHosts, err, wantHosts)
		}

		// Verify exact CTE LIMIT/NULL boundary across small distinct sets.
		for _, tc := range []struct {
			limit, offset int
			wantP         []string
			wantH         []string
		}{
			{1, 0, []string{""}, []string{""}},
			{3, 0, wantPaths, wantHosts},
			{10, 0, wantPaths, wantHosts},
			{2, 1, []string{"/a", "/b"}, []string{"a.example.org", "b.example.org"}},
			{5, 2, []string{"/b"}, []string{"b.example.org"}},
			{5, 3, []string{}, []string{}},
		} {
			p, err := PathsPage(db, tc.limit, tc.offset)
			if err != nil || !slices.Equal(p, tc.wantP) {
				t.Errorf("PathsPage(%d, %d) = (%v, %v), want (%v, nil)", tc.limit, tc.offset, p, err, tc.wantP)
			}
			h, err := HostsPage(db, tc.limit, tc.offset)
			if err != nil || !slices.Equal(h, tc.wantH) {
				t.Errorf("HostsPage(%d, %d) = (%v, %v), want (%v, nil)", tc.limit, tc.offset, h, err, tc.wantH)
			}
		}
	})
}

func TestDistinctPages_DifferentialAndBoundaries(t *testing.T) {
	db, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unable to initialize db: %v", err)
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, ?, ?, 'ua', datetime('now'))`)
	if err != nil {
		t.Fatalf("prepare stmt: %v", err)
	}
	// Insert 1005 distinct hosts and paths in reverse order, each duplicated twice.
	for dup := 0; dup < 2; dup++ {
		for i := 1005; i >= 1; i-- {
			host := fmt.Sprintf("h-%04d.example.org", i)
			path := fmt.Sprintf("/p-%04d", i)
			if _, err := stmt.Exec(fmt.Sprintf("10.0.0.%d", dup+1), host, path); err != nil {
				t.Fatalf("insert row %d: %v", i, err)
			}
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	var refPaths []string
	if err := db.Select(&refPaths, `SELECT DISTINCT path FROM visits ORDER BY path LIMIT 1000;`); err != nil {
		t.Fatalf("reference paths query: %v", err)
	}
	var refHosts []string
	if err := db.Select(&refHosts, `SELECT DISTINCT host FROM visits ORDER BY host LIMIT 1000;`); err != nil {
		t.Fatalf("reference hosts query: %v", err)
	}
	if len(refPaths) != 1000 || len(refHosts) != 1000 {
		t.Fatalf("expected 1000 reference rows, got paths=%d hosts=%d", len(refPaths), len(refHosts))
	}

	gotAllPaths, err := AllPaths(db)
	if err != nil || !slices.Equal(gotAllPaths, refPaths) {
		t.Fatalf("AllPaths mismatch vs reference: err=%v len=%d", err, len(gotAllPaths))
	}
	gotAllHosts, err := AllHosts(db)
	if err != nil || !slices.Equal(gotAllHosts, refHosts) {
		t.Fatalf("AllHosts mismatch vs reference: err=%v len=%d", err, len(gotAllHosts))
	}

	pages := []struct {
		limit  int
		offset int
	}{
		{1, 0},
		{100, 0},
		{50, 25},
		{10, 995},
		{5, 995},
		{1, 999},
		{10, 1000},
		{100, 1500},
		{1500, 0},
		{500, 800},
	}

	for _, pg := range pages {
		wantSlice := func(ref []string) []string {
			if pg.offset >= len(ref) {
				return []string{}
			}
			end := min(pg.offset+pg.limit, len(ref))
			return ref[pg.offset:end]
		}

		gotP, err := PathsPage(db, pg.limit, pg.offset)
		if err != nil {
			t.Fatalf("PathsPage(%d, %d) error: %v", pg.limit, pg.offset, err)
		}
		if wantP := wantSlice(refPaths); !slices.Equal(gotP, wantP) {
			t.Errorf("PathsPage(%d, %d): len=%d want=%d (first=%v)", pg.limit, pg.offset, len(gotP), len(wantP), gotP[:min(3, len(gotP))])
		}

		gotH, err := HostsPage(db, pg.limit, pg.offset)
		if err != nil {
			t.Fatalf("HostsPage(%d, %d) error: %v", pg.limit, pg.offset, err)
		}
		if wantH := wantSlice(refHosts); !slices.Equal(gotH, wantH) {
			t.Errorf("HostsPage(%d, %d): len=%d want=%d", pg.limit, pg.offset, len(gotH), len(wantH))
		}
	}

	// offset >= maxDistinctLimit must return immediately without querying DB (even if closed).
	closedDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("init closedDB: %v", err)
	}
	_ = closedDB.Close()
	if got, err := PathsPage(closedDB, 10, maxDistinctLimit); err != nil || got == nil || len(got) != 0 {
		t.Errorf("PathsPage on closed DB with offset>=1000: got (%#v, %v), want ([], nil)", got, err)
	}
}

func TestCountsForHostPath_DBCloseReopenSwapRace(t *testing.T) {
	newSeededDB := func(views int) *sqlx.DB {
		db, err := database.InitializeForTest()
		if err != nil {
			t.Fatalf("InitializeForTest: %v", err)
		}
		for i := 0; i < views; i++ {
			_, err := db.Exec(
				`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, 'example.org', '/swap', 'ua', datetime('now'))`,
				fmt.Sprintf("192.0.2.%d", i+1),
			)
			if err != nil {
				_ = db.Close()
				t.Fatalf("seed row: %v", err)
			}
		}
		return db
	}

	db1 := newSeededDB(2)
	db2 := newSeededDB(5)
	defer db2.Close()

	var currentDB atomic.Pointer[sqlx.DB]
	currentDB.Store(db1)

	const workers = 8
	const iters = 40
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				target := currentDB.Load()
				views, visitors, err := CountsForHostPath(target, "example.org", "/swap")
				if err != nil {
					errCh <- err
					return
				}
				if (views != 2 && views != 5) || visitors != views {
					errCh <- fmt.Errorf("unexpected counts (%d, %d)", views, visitors)
					return
				}
			}
		}()
	}

	// Swap DB pointer repeatedly while concurrent readers run CountsForHostPath.
	for i := 0; i < 20; i++ {
		if i%2 == 0 {
			currentDB.Store(db2)
		} else {
			currentDB.Store(db1)
		}
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("concurrent swap error: %v", err)
	}

	// Close db1 and verify CountsForHostPath returns an error on closed DB.
	if err := db1.Close(); err != nil {
		t.Fatalf("closing db1: %v", err)
	}
	if _, _, err := CountsForHostPath(db1, "example.org", "/swap"); err == nil {
		t.Error("expected error calling CountsForHostPath on closed db1")
	}

	// Verify reopened DB (db3) works cleanly after db1 close.
	db3 := newSeededDB(3)
	defer db3.Close()
	views, visitors, err := CountsForHostPath(db3, "example.org", "/swap")
	if err != nil {
		t.Fatalf("CountsForHostPath on reopened db3 error: %v", err)
	}
	if views != 3 || visitors != 3 {
		t.Errorf("expected (3, 3) on db3, got (%d, %d)", views, visitors)
	}
}
