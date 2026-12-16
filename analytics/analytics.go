package analytics

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"

	"github.com/jmoiron/sqlx"
)

const (
	maxDistinctLimit = 1000

	// Count the number of distinct IP addresses which have visited the host & path.
	QueryVisitorsPerHostPath = `SELECT COUNT(distinct ip) FROM visits WHERE host = ? AND path = ?;`
	// Count the number of entries with the given host & path.
	QueryVisitsPerHostPath = `SELECT COUNT(id) FROM visits WHERE host = ? AND path = ?;`
	// Count both total views and distinct visitor IPs for the given host & path.
	QueryCountsPerHostPath = `SELECT COUNT(*), COUNT(DISTINCT ip) FROM visits WHERE host = ? AND path = ?;`

	// List up to 1000 distinct paths in deterministic order via loose index scan.
	QueryAllPaths = `WITH RECURSIVE distinct_vals(val) AS (
	SELECT MIN(path) FROM visits
	UNION ALL
	SELECT (SELECT MIN(path) FROM visits WHERE path > val)
	FROM distinct_vals
	WHERE val IS NOT NULL
	LIMIT 1000
)
SELECT val FROM distinct_vals WHERE val IS NOT NULL;`

	// List up to 1000 distinct hosts in deterministic order via loose index scan.
	QueryAllHosts = `WITH RECURSIVE distinct_vals(val) AS (
	SELECT MIN(host) FROM visits
	UNION ALL
	SELECT (SELECT MIN(host) FROM visits WHERE host > val)
	FROM distinct_vals
	WHERE val IS NOT NULL
	LIMIT 1000
)
SELECT val FROM distinct_vals WHERE val IS NOT NULL;`

	queryPathsPage = `WITH RECURSIVE distinct_vals(val) AS (
	SELECT MIN(path) FROM visits
	UNION ALL
	SELECT (SELECT MIN(path) FROM visits WHERE path > val)
	FROM distinct_vals
	WHERE val IS NOT NULL
	LIMIT ?
)
SELECT val FROM distinct_vals WHERE val IS NOT NULL LIMIT ? OFFSET ?;`

	queryHostsPage = `WITH RECURSIVE distinct_vals(val) AS (
	SELECT MIN(host) FROM visits
	UNION ALL
	SELECT (SELECT MIN(host) FROM visits WHERE host > val)
	FROM distinct_vals
	WHERE val IS NOT NULL
	LIMIT ?
)
SELECT val FROM distinct_vals WHERE val IS NOT NULL LIMIT ? OFFSET ?;`
)

type cachedStmt struct {
	mu    sync.RWMutex
	query string
	db    *sqlx.DB
	stmt  *sql.Stmt
}

var (
	countsStmtCache    = cachedStmt{query: QueryCountsPerHostPath}
	pathsPageStmtCache = cachedStmt{query: queryPathsPage}
	hostsPageStmtCache = cachedStmt{query: queryHostsPage}
)

// lockStmt returns a prepared *sql.Stmt for db while holding an RLock (or write
// Lock when preparing after a DB change). Callers must invoke unlockStmt(writeLocked).
func (c *cachedStmt) lockStmt(db *sqlx.DB) (stmt *sql.Stmt, writeLocked bool, err error) {
	c.mu.RLock()
	if c.db == db && c.stmt != nil {
		return c.stmt, false, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	if c.db != db || c.stmt == nil {
		if c.stmt != nil {
			_ = c.stmt.Close()
			c.stmt = nil
			c.db = nil
		}
		prepared, err := db.Prepare(c.query)
		if err != nil {
			c.mu.Unlock()
			return nil, false, err
		}
		c.stmt = prepared
		c.db = db
	}
	return c.stmt, true, nil
}

func (c *cachedStmt) unlockStmt(writeLocked bool) {
	if writeLocked {
		c.mu.Unlock()
		return
	}
	c.mu.RUnlock()
}

// Fetch a count of all the visitors for the given path. This is done by
// counting the distinct IP addresses which have visited the path.
func VisitorsForHostPath(db *sqlx.DB, host string, path string) (count int, err error) {
	err = db.Get(&count, QueryVisitorsPerHostPath, host, path)
	return count, err
}

// Fetch a count of all the views of the path.
func ViewsForHostPath(db *sqlx.DB, host string, path string) (count int, err error) {
	err = db.Get(&count, QueryVisitsPerHostPath, host, path)
	return count, err
}

// CountsForHostPath fetches both total views and distinct visitors for the given host and path.
func CountsForHostPath(db *sqlx.DB, host string, path string) (views int, visitors int, err error) {
	if db == nil {
		return 0, 0, errors.New("database must not be nil")
	}
	stmt, writeLocked, err := countsStmtCache.lockStmt(db)
	if err != nil {
		return 0, 0, err
	}
	defer countsStmtCache.unlockStmt(writeLocked)

	err = stmt.QueryRow(host, path).Scan(&views, &visitors)
	return views, visitors, err
}

// Fetch all the paths in the database (up to 1000).
func AllPaths(db *sqlx.DB) (paths []string, err error) {
	return PathsPage(db, maxDistinctLimit, 0)
}

// Fetch all the hosts in the database (up to 1000).
func AllHosts(db *sqlx.DB) (hosts []string, err error) {
	return HostsPage(db, maxDistinctLimit, 0)
}

// Fetch the distinct entries of an arbitrary column in the database (up to 1000).
func ListDistinctColumn(db *sqlx.DB, col string) (entries []string, err error) {
	return ListDistinctColumnPage(db, col, maxDistinctLimit, 0)
}

// PathsPage fetches a page of distinct paths ordered lexicographically within the 1000-entry cap.
func PathsPage(db *sqlx.DB, limit, offset int) ([]string, error) {
	return ListDistinctColumnPage(db, "path", limit, offset)
}

// HostsPage fetches a page of distinct hosts ordered lexicographically within the 1000-entry cap.
func HostsPage(db *sqlx.DB, limit, offset int) ([]string, error) {
	return ListDistinctColumnPage(db, "host", limit, offset)
}

// ListDistinctColumnPage fetches a page of distinct entries for an allowlisted column
// ("host" or "path"), capped at maxDistinctLimit (1000) total ordered rows.
func ListDistinctColumnPage(db *sqlx.DB, col string, limit, offset int) ([]string, error) {
	if db == nil {
		return []string{}, errors.New("database must not be nil")
	}
	if limit <= 0 {
		return []string{}, fmt.Errorf("invalid limit %d: must be positive", limit)
	}
	if offset < 0 {
		return []string{}, fmt.Errorf("invalid offset %d: must be non-negative", offset)
	}

	var cache *cachedStmt
	switch col {
	case "host":
		cache = &hostsPageStmtCache
	case "path":
		cache = &pathsPageStmtCache
	default:
		return []string{}, fmt.Errorf("unable to query distinct column %s", col)
	}

	if offset >= maxDistinctLimit {
		return []string{}, nil
	}

	remaining := maxDistinctLimit - offset
	effectiveLimit := limit
	if effectiveLimit > remaining {
		effectiveLimit = remaining
	}
	innerLimit := offset + effectiveLimit

	stmt, writeLocked, err := cache.lockStmt(db)
	if err != nil {
		return []string{}, err
	}
	defer cache.unlockStmt(writeLocked)

	rows, err := stmt.Query(innerLimit, effectiveLimit, offset)
	if err != nil {
		return []string{}, err
	}
	defer rows.Close()

	var entries []string
	if effectiveLimit <= 0 {
		entries = []string{}
	} else if effectiveLimit <= 128 {
		entries = make([]string, 0, effectiveLimit)
	} else {
		entries = make([]string, 0, 128)
	}
	for rows.Next() {
		var val string
		if err := rows.Scan(&val); err != nil {
			return []string{}, err
		}
		entries = append(entries, val)
	}
	if err := rows.Err(); err != nil {
		return []string{}, err
	}
	return entries, nil
}
