package analytics

import (
	"fmt"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/parkr/ping/database"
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
