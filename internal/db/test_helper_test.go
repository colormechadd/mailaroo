package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
)

func setupSQLiteTestDB(t *testing.T) (*DB, func()) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "mailaroo_test.db")
	database, err := Connect("sqlite://" + dbPath)
	if err != nil {
		t.Fatalf("failed to connect to sqlite test database: %v", err)
	}
	if _, err := database.MigrateUp(context.Background()); err != nil {
		database.Close()
		t.Fatalf("failed to apply embedded sqlite migrations: %v", err)
	}
	return database, func() { database.Close() }
}

func setupPostgresTestDB(t *testing.T) (*DB, func()) {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping Postgres integration test in short mode")
	}

	url := os.Getenv("MAILAROO_TEST_DATABASE_URL")
	if url == "" {
		devURL := os.Getenv("DATABASE_URL")
		if devURL == "" {
			t.Skipf("DATABASE_URL or MAILAROO_TEST_DATABASE_URL must be set for Postgres tests")
		}
		devURL = os.ExpandEnv(devURL)
		url = strings.Replace(devURL, "/mailaroo?", "/mailaroo_test?", 1)
	}
	if DetectDialect(url) != DialectPostgres {
		t.Skipf("test database URL is not PostgreSQL: %s", url)
	}

	adminURL := strings.Replace(url, "/mailaroo_test?", "/postgres?", 1)
	adminDB, err := sqlx.Connect("postgres", adminURL)
	if err != nil {
		t.Skipf("skipping Postgres integration test: failed to connect to postgres: %v", err)
	}
	_, _ = adminDB.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'mailaroo_test' AND pid <> pg_backend_pid()")
	_, _ = adminDB.Exec("DROP DATABASE IF EXISTS mailaroo_test")
	if _, err = adminDB.Exec("CREATE DATABASE mailaroo_test"); err != nil {
		t.Fatalf("failed to create test database: %v", err)
	}
	adminDB.Close()

	database, err := Connect(url)
	if err != nil {
		t.Fatalf("failed to connect to test database: %v", err)
	}

	if _, err := database.MigrateUp(context.Background()); err != nil {
		database.Close()
		t.Fatalf("failed to apply embedded migrations: %v", err)
	}

	return database, func() { database.Close() }
}

// forEachTestDB runs fn against an embedded SQLite database (always) and against
// PostgreSQL when not in -short mode and a Postgres test URL is reachable.
func forEachTestDB(t *testing.T, fn func(t *testing.T, database *DB)) {
	t.Helper()

	t.Run("sqlite", func(t *testing.T) {
		database, cleanup := setupSQLiteTestDB(t)
		defer cleanup()
		fn(t, database)
	})

	if !testing.Short() {
		t.Run("postgres", func(t *testing.T) {
			database, cleanup := setupPostgresTestDB(t)
			defer cleanup()
			fn(t, database)
		})
	}
}
