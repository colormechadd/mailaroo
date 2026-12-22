package db

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

// Dialect identifies the active SQL database backend.
type Dialect string

const (
	DialectPostgres Dialect = "postgres"
	DialectSQLite   Dialect = "sqlite"
)

type DB struct {
	*sqlx.DB
	dialect Dialect
}

// Dialect returns the database dialect (postgres or sqlite).
func (db *DB) Dialect() Dialect {
	if db.dialect == "" {
		return DialectPostgres
	}
	return db.dialect
}

func (db *DB) IsSQLite() bool {
	return db.Dialect() == DialectSQLite
}

func (db *DB) IsPostgres() bool {
	return db.Dialect() == DialectPostgres
}

// DetectDialect determines whether rawURL targets SQLite or PostgreSQL.
func DetectDialect(rawURL string) Dialect {
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if strings.HasPrefix(lower, "sqlite://") ||
		strings.HasPrefix(lower, "sqlite3://") ||
		strings.HasPrefix(lower, "sqlite:") ||
		strings.HasPrefix(lower, "file:") ||
		lower == ":memory:" {
		return DialectSQLite
	}
	return DialectPostgres
}

func Connect(rawURL string) (*DB, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, fmt.Errorf("database URL is required")
	}

	dialect := DetectDialect(rawURL)
	if dialect == DialectSQLite {
		return connectSQLite(rawURL)
	}

	conn, err := sqlx.Connect("postgres", rawURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &DB{DB: conn, dialect: DialectPostgres}, nil
}

func connectSQLite(rawURL string) (*DB, error) {
	dsn, filePath, isMemory, err := buildSQLiteDSN(rawURL)
	if err != nil {
		return nil, err
	}

	if !isMemory && filePath != "" {
		dir := filepath.Dir(filePath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("failed to create sqlite directory %q: %w", dir, err)
			}
		}
	}

	conn, err := sqlx.Connect("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to sqlite database: %w", err)
	}

	// SQLite only supports a single writer at a time. Serializing in-process access
	// through a single connection prevents SQLITE_BUSY contention between concurrent
	// SMTP, pipeline, outbound queue, and webmail goroutines while WAL + busy_timeout
	// allow external CLI invocations (e.g. `mailaroo admin ...`) to coexist safely.
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to ping sqlite database: %w", err)
	}

	return &DB{DB: conn, dialect: DialectSQLite}, nil
}

// buildSQLiteDSN normalizes sqlite://, sqlite3://, sqlite:, file:, and :memory:
// URLs into a modernc.org/sqlite DSN with Mailaroo's required pragmas and options.
func buildSQLiteDSN(rawURL string) (dsn string, filePath string, isMemory bool, err error) {
	trimmed := strings.TrimSpace(rawURL)
	lower := strings.ToLower(trimmed)

	var pathPart, rawQuery string
	switch {
	case strings.HasPrefix(lower, "sqlite://"):
		rest := trimmed[len("sqlite://"):]
		pathPart, rawQuery, _ = strings.Cut(rest, "?")
	case strings.HasPrefix(lower, "sqlite3://"):
		rest := trimmed[len("sqlite3://"):]
		pathPart, rawQuery, _ = strings.Cut(rest, "?")
	case strings.HasPrefix(lower, "sqlite:"):
		rest := trimmed[len("sqlite:"):]
		pathPart, rawQuery, _ = strings.Cut(rest, "?")
	case strings.HasPrefix(lower, "file:"):
		rest := trimmed[len("file:"):]
		pathPart, rawQuery, _ = strings.Cut(rest, "?")
	case lower == ":memory:":
		pathPart = ":memory:"
	default:
		return "", "", false, fmt.Errorf("unsupported sqlite URL %q", rawURL)
	}

	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", "", false, fmt.Errorf("invalid sqlite URL query parameters: %w", err)
	}

	isMemory = pathPart == ":memory:" || strings.EqualFold(q.Get("mode"), "memory")

	hasPragma := func(prefix string) bool {
		for _, p := range q["_pragma"] {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), prefix) {
				return true
			}
		}
		return false
	}

	if !hasPragma("foreign_keys") {
		q.Add("_pragma", "foreign_keys(ON)")
	}
	if !hasPragma("busy_timeout") {
		q.Add("_pragma", "busy_timeout(5000)")
	}
	if !hasPragma("synchronous") {
		q.Add("_pragma", "synchronous(NORMAL)")
	}
	if !isMemory && !hasPragma("journal_mode") {
		q.Add("_pragma", "journal_mode(WAL)")
	}
	if q.Get("_txlock") == "" {
		q.Set("_txlock", "immediate")
	}
	if q.Get("_time_format") == "" {
		q.Set("_time_format", "sqlite")
	}
	if q.Get("_timezone") == "" {
		q.Set("_timezone", "UTC")
	}

	encoded := q.Encode()
	if isMemory && pathPart == ":memory:" {
		return ":memory:?" + encoded, "", true, nil
	}
	return "file:" + pathPart + "?" + encoded, pathPart, isMemory, nil
}

func (db *DB) Close() error {
	return db.DB.Close()
}

// Transaction helper
func (db *DB) WithTx(ctx context.Context, fn func(tx *sqlx.Tx) error) (err error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() {
		if p := recover(); p != nil {
			tx.Rollback()
			panic(p)
		} else if err != nil {
			tx.Rollback()
		} else {
			err = tx.Commit()
		}
	}()

	err = fn(tx)
	return err
}

func ParseUUID(s string) (uuid.UUID, error) {
	return uuid.Parse(s)
}
