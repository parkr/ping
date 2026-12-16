package database

import (
	"errors"
	"fmt"
	"strings"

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
	insertVisit         = `INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (:ip, :host, :path, :user_agent, :created_at)`
	selectVisit         = `SELECT ip, host, path, user_agent, created_at FROM visits WHERE id = ?`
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
	return fmt.Sprintf("<%s | %s requested %s%s @ %s>", v.CreatedAt, v.IP, v.Host, v.Path, v.UserAgent)
}

// Validate checks that Visit field lengths are within safe storage limits.
func (v *Visit) Validate() error {
	if v == nil {
		return errors.New("visit must not be nil")
	}
	checks := []struct {
		field string
		value string
		limit int
	}{
		{"ip", v.IP, maxIPLength},
		{"host", v.Host, maxHostLength},
		{"path", v.Path, maxPathLength},
		{"user_agent", v.UserAgent, maxUserAgentLength},
	}
	for _, c := range checks {
		if len(c.value) > c.limit {
			return fmt.Errorf("%s exceeds maximum length of %d", c.field, c.limit)
		}
	}
	return nil
}

func (v *Visit) Save(db *sqlx.DB) error {
	if err := v.Validate(); err != nil {
		return err
	}
	if db == nil {
		return errors.New("database must not be nil")
	}
	_, err := db.NamedExec(insertVisit, v)
	return err
}
