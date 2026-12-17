package database

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
)

const (
	// This is the format for a SQL Datetime Literal.
	SQLDateTimeFormat = "2006-01-02 15:04:05"

	maxIPLength        = 45
	maxHostLength      = 253
	maxPathLength      = 2048
	maxUserAgentLength = 512

	schema = `CREATE TABLE visits (
		id integer NOT NULL PRIMARY KEY AUTOINCREMENT,
    	ip varchar(255) NOT NULL,
    	host text NOT NULL,
      	user_agent text NOT NULL,
    	path text NOT NULL,
		created_at datetime NOT NULL
	);`
	createIdxHostPathIP = `CREATE INDEX IF NOT EXISTS idx_visits_host_path_ip ON visits(host, path, ip);`
	createIdxPath       = `CREATE INDEX IF NOT EXISTS idx_visits_path ON visits(path);`
	checkIfSchemaExists = `SELECT COUNT(*) as does_exist FROM sqlite_master WHERE type='table' AND name='visits';`
	insertVisit         = `INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, ?, ?, ?, ?)`
	selectVisit         = `SELECT ip, host, path, user_agent, created_at FROM visits WHERE id = ?`
)

var (
	insertStmtMu sync.RWMutex
	insertStmtDB *sqlx.DB
	insertStmt   *sql.Stmt
)

type TableCheck struct {
	DoesExist int `db:"does_exist"`
}

func ensureIndexes(db *sqlx.DB) error {
	for _, stmt := range []string{createIdxHostPathIP, createIdxPath} {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// InitializeForTest creates an in-memory SQL database for tests only.
func InitializeForTest() (*sqlx.DB, error) {
	db, err := sqlx.Connect("sqlite3", "") // An empty string appears to create a one-off, in-memory database.
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err = ensureIndexes(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func Initialize(connection string) (*sqlx.DB, error) {
	if strings.TrimSpace(connection) == "" {
		return nil, errors.New("database connection path must not be empty")
	}
	db, err := sqlx.Connect("sqlite3", connection)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA temp_store=MEMORY;",
	}
	for _, pragma := range pragmas {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	var check TableCheck
	if err := db.Get(&check, checkIfSchemaExists); err != nil {
		_ = db.Close()
		return nil, err
	}
	if check.DoesExist < 1 {
		if _, err := db.Exec(schema); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	if err := ensureIndexes(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

const (
	minReadOnlyMaxConns = 2
	maxReadOnlyMaxConns = 8
)

var plainPathURIEscaper = strings.NewReplacer(
	"%", "%25",
	"?", "%3f",
	"#", "%23",
)

func readOnlyDSN(connection string) (string, error) {
	trimmed := strings.TrimSpace(connection)
	if trimmed == "" {
		return "", errors.New("database connection path must not be empty")
	}
	if trimmed == ":memory:" {
		return "", errors.New("read-only connection does not support in-memory databases")
	}

	if strings.HasPrefix(connection, "file:") {
		// Strip any URI fragment before parsing so SQLite C (which stops at '#')
		// and go-sqlite3 (which splits at '?') observe identical query options.
		withoutFrag, _, _ := strings.Cut(connection, "#")
		base, rawQuery, hasQuery := strings.Cut(withoutFrag, "?")

		uriPath := strings.TrimPrefix(base, "file:")
		if strings.HasPrefix(uriPath, "//") {
			rest := uriPath[2:]
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				uriPath = rest[idx:]
			} else {
				uriPath = ""
			}
		}
		if decoded, err := url.PathUnescape(uriPath); err == nil {
			uriPath = decoded
		}
		if uriPath == "" || uriPath == ":memory:" {
			return "", errors.New("read-only connection requires a file-backed database")
		}

		params := url.Values{}
		if hasQuery && rawQuery != "" {
			parsed, err := url.ParseQuery(rawQuery)
			if err != nil {
				return "", fmt.Errorf("invalid sqlite URI query: %w", err)
			}
			for _, mode := range parsed["mode"] {
				if strings.EqualFold(mode, "memory") {
					return "", errors.New("read-only connection does not support in-memory databases")
				}
			}
			params = parsed
		}

		// Delete _timeout because go-sqlite3 lets _timeout override _busy_timeout.
		params.Del("_timeout")
		params.Set("mode", "ro")
		params.Set("_query_only", "1")
		params.Set("_busy_timeout", "5000")
		return base + "?" + params.Encode(), nil
	}

	escaped := plainPathURIEscaper.Replace(filepath.ToSlash(connection))
	return "file:" + escaped + "?mode=ro&_query_only=1&_busy_timeout=5000", nil
}

// InitializeReadOnly opens a pooled read-only SQLite connection for concurrent
// WAL reads. It enforces mode=ro, PRAGMA query_only=1, and busy_timeout=5000.
func InitializeReadOnly(connection string) (*sqlx.DB, error) {
	dsn, err := readOnlyDSN(connection)
	if err != nil {
		return nil, err
	}
	db, err := sqlx.Connect("sqlite3", dsn)
	if err != nil {
		if db != nil {
			_ = db.Close()
		}
		return nil, err
	}

	maxConns := runtime.GOMAXPROCS(0)
	if maxConns < minReadOnlyMaxConns {
		maxConns = minReadOnlyMaxConns
	} else if maxConns > maxReadOnlyMaxConns {
		maxConns = maxReadOnlyMaxConns
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}

	var queryOnly int
	if err := db.QueryRow("PRAGMA query_only;").Scan(&queryOnly); err != nil {
		_ = db.Close()
		return nil, err
	}
	if queryOnly != 1 {
		_ = db.Close()
		return nil, fmt.Errorf("expected read-only connection with PRAGMA query_only=1, got %d", queryOnly)
	}

	return db, nil
}

func Get(db *sqlx.DB, id int) (Visit, error) {
	row := db.QueryRow(selectVisit, id)
	if row.Err() != nil {
		return Visit{}, row.Err()
	}
	visit := Visit{}
	err := row.Scan(&visit.IP, &visit.Host, &visit.Path, &visit.UserAgent, &visit.CreatedAt)
	return visit, err
}

type Visit struct {
	IP        string `db:"ip"`
	Host      string `db:"host"`
	Path      string `db:"path"`
	UserAgent string `db:"user_agent"`
	CreatedAt string `db:"created_at"`
}

func (v *Visit) String() string {
	return "<" + v.CreatedAt + " | " + v.IP + " requested " + v.Host + v.Path + " @ " + v.UserAgent + ">"
}

// Validate checks that Visit field lengths are within safe storage limits.
func (v *Visit) Validate() error {
	if v == nil {
		return errors.New("visit must not be nil")
	}
	if len(v.IP) > maxIPLength {
		return fmt.Errorf("ip exceeds maximum length of %d", maxIPLength)
	}
	if len(v.Host) > maxHostLength {
		return fmt.Errorf("host exceeds maximum length of %d", maxHostLength)
	}
	if len(v.Path) > maxPathLength {
		return fmt.Errorf("path exceeds maximum length of %d", maxPathLength)
	}
	if len(v.UserAgent) > maxUserAgentLength {
		return fmt.Errorf("user_agent exceeds maximum length of %d", maxUserAgentLength)
	}
	return nil
}

func execInsertVisit(db *sqlx.DB, v *Visit) error {
	insertStmtMu.RLock()
	if insertStmtDB == db && insertStmt != nil {
		_, err := insertStmt.Exec(v.IP, v.Host, v.Path, v.UserAgent, v.CreatedAt)
		insertStmtMu.RUnlock()
		return err
	}
	insertStmtMu.RUnlock()

	insertStmtMu.Lock()
	defer insertStmtMu.Unlock()
	if insertStmtDB != db || insertStmt == nil {
		stmt, err := db.Prepare(insertVisit)
		if err != nil {
			return err
		}
		if insertStmt != nil {
			_ = insertStmt.Close()
		}
		insertStmtDB = db
		insertStmt = stmt
	}
	_, err := insertStmt.Exec(v.IP, v.Host, v.Path, v.UserAgent, v.CreatedAt)
	return err
}

func (v *Visit) Save(db *sqlx.DB) error {
	if err := v.Validate(); err != nil {
		return err
	}
	if db == nil {
		return errors.New("database must not be nil")
	}
	return execInsertVisit(db, v)
}
