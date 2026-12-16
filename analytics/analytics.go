package analytics

import (
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
)

const (
	// Count the number of distinct IP addresses which have visited the host & path.
	QueryVisitorsPerHostPath = `SELECT COUNT(distinct ip) FROM visits WHERE host = ? AND path = ?;`
	// Count the number of entries with the given host & path.
	QueryVisitsPerHostPath = `SELECT COUNT(id) FROM visits WHERE host = ? AND path = ?;`
	// Count both total views and distinct visitor IPs for the given host & path.
	QueryCountsPerHostPath = `SELECT COUNT(*), COUNT(DISTINCT ip) FROM visits WHERE host = ? AND path = ?;`

	// List all the distinct paths in the database.
	QueryAllPaths = `SELECT DISTINCT path FROM visits ORDER BY path LIMIT 1000;`
	// List all the distinct hosts in the database.
	QueryAllHosts = `SELECT DISTINCT host FROM visits ORDER BY host LIMIT 1000;`
)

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
	err = db.QueryRow(QueryCountsPerHostPath, host, path).Scan(&views, &visitors)
	return views, visitors, err
}

// Fetch all the paths in the database.
func AllPaths(db *sqlx.DB) (paths []string, err error) {
	return ListDistinctColumn(db, "path")
}

// Fetch all the hosts in the database.
func AllHosts(db *sqlx.DB) (hosts []string, err error) {
	return ListDistinctColumn(db, "host")
}

// Fetch the distinct entries of an arbitrary column in the database.
func ListDistinctColumn(db *sqlx.DB, col string) (entries []string, err error) {
	entries = []string{}
	if db == nil {
		return entries, errors.New("database must not be nil")
	}
	switch col {
	case "host":
		err = db.Select(&entries, QueryAllHosts)
	case "path":
		err = db.Select(&entries, QueryAllPaths)
	default:
		return entries, fmt.Errorf("unable to query distinct column %s", col)
	}
	if entries == nil {
		entries = []string{}
	}
	return entries, err
}
