package db

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/colormechadd/mailaroo/db/migrations"
	"github.com/jmoiron/sqlx"
)

const migrationAdvisoryLockKey = "mailaroo_schema_migrations"

// Migration represents a single parsed SQL migration file with up and down blocks.
type Migration struct {
	Version string
	Name    string
	Up      string
	Down    string
	UpTx    bool
	DownTx  bool
}

// MigrationStatus describes whether a known migration has been applied to the database.
type MigrationStatus struct {
	Version string
	Name    string
	Applied bool
}

// LoadMigrations reads, parses, and sorts all *.sql migration files from fsys.
func LoadMigrations(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("failed to read migrations directory: %w", err)
	}

	seen := make(map[string]string)
	var list []Migration

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filename := entry.Name()
		if !strings.HasSuffix(filename, ".sql") {
			continue
		}

		version, name, err := parseMigrationFilename(filename)
		if err != nil {
			return nil, err
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("duplicate migration version %q in %q and %q", version, prev, filename)
		}
		seen[version] = filename

		raw, err := fs.ReadFile(fsys, filename)
		if err != nil {
			return nil, fmt.Errorf("failed to read migration %q: %w", filename, err)
		}

		m, err := parseMigrationSQL(version, name, string(raw))
		if err != nil {
			return nil, fmt.Errorf("failed to parse migration %q: %w", filename, err)
		}
		list = append(list, m)
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].Version < list[j].Version
	})

	return list, nil
}

func parseMigrationFilename(filename string) (version, name string, err error) {
	base := strings.TrimSuffix(path.Base(filename), ".sql")
	idx := strings.IndexByte(base, '_')
	if idx <= 0 || idx == len(base)-1 {
		return "", "", fmt.Errorf("invalid migration filename %q: expected <version>_<name>.sql", filename)
	}
	return base[:idx], base[idx+1:], nil
}

func parseMigrationSQL(version, name, content string) (Migration, error) {
	const (
		sectionNone = iota
		sectionUp
		sectionDown
	)

	m := Migration{
		Version: version,
		Name:    name,
		UpTx:    true,
		DownTx:  true,
	}

	section := sectionNone
	foundUp := false
	var upLines, downLines []string

	scanner := bufio.NewScanner(strings.NewReader(content))
	// Allow long lines in SQL files (default 64KB can be tight for large seed/schema lines).
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)

		if dir, opts, ok := parseDirective(trimmed); ok {
			switch dir {
			case "up":
				if foundUp {
					return Migration{}, fmt.Errorf("multiple -- migrate:up directives")
				}
				foundUp = true
				section = sectionUp
				if opts["transaction"] == "false" {
					m.UpTx = false
				}
			case "down":
				section = sectionDown
				if opts["transaction"] == "false" {
					m.DownTx = false
				}
			}
			continue
		}

		switch section {
		case sectionUp:
			upLines = append(upLines, line)
		case sectionDown:
			downLines = append(downLines, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return Migration{}, err
	}

	if !foundUp {
		return Migration{}, fmt.Errorf("missing -- migrate:up directive")
	}

	m.Up = strings.TrimSpace(strings.Join(upLines, "\n"))
	m.Down = strings.TrimSpace(strings.Join(downLines, "\n"))

	if m.Up == "" {
		return Migration{}, fmt.Errorf("empty -- migrate:up section")
	}

	return m, nil
}

func parseDirective(trimmedLine string) (direction string, opts map[string]string, ok bool) {
	if !strings.HasPrefix(trimmedLine, "--") {
		return "", nil, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmedLine, "--"))
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", nil, false
	}

	switch fields[0] {
	case "migrate:up":
		direction = "up"
	case "migrate:down":
		direction = "down"
	default:
		return "", nil, false
	}

	opts = make(map[string]string)
	for _, field := range fields[1:] {
		if k, v, hasSep := strings.Cut(field, ":"); hasSep {
			opts[strings.ToLower(k)] = strings.ToLower(v)
		}
	}
	return direction, opts, true
}

func (db *DB) withMigrationConn(ctx context.Context, fn func(conn *sqlx.Conn) error) error {
	conn, err := db.Connx(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire database connection for migrations: %w", err)
	}
	defer conn.Close()

	if db.DriverName() == "postgres" {
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext($1))", migrationAdvisoryLockKey); err != nil {
			return fmt.Errorf("failed to acquire migration advisory lock: %w", err)
		}
		defer func() {
			_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext($1))", migrationAdvisoryLockKey)
		}()
	}

	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version VARCHAR(255) NOT NULL PRIMARY KEY
		)
	`); err != nil {
		return fmt.Errorf("failed to ensure schema_migrations table: %w", err)
	}

	return fn(conn)
}

func getAppliedVersions(ctx context.Context, conn *sqlx.Conn, desc bool) ([]string, error) {
	order := "ASC"
	if desc {
		order = "DESC"
	}
	var versions []string
	if err := conn.SelectContext(ctx, &versions, fmt.Sprintf("SELECT version FROM schema_migrations ORDER BY version %s", order)); err != nil {
		return nil, fmt.Errorf("failed to query applied migrations: %w", err)
	}
	return versions, nil
}

func (db *DB) embeddedMigrationsFS() fs.FS {
	if db.IsSQLite() {
		return migrations.SQLiteFS()
	}
	return migrations.FS
}

// MigrateUp applies all pending embedded migrations in ascending version order.
func (db *DB) MigrateUp(ctx context.Context) ([]Migration, error) {
	return db.MigrateUpFS(ctx, db.embeddedMigrationsFS())
}

// MigrateUpFS applies all pending migrations from fsys in ascending version order.
func (db *DB) MigrateUpFS(ctx context.Context, fsys fs.FS) ([]Migration, error) {
	all, err := LoadMigrations(fsys)
	if err != nil {
		return nil, err
	}

	var applied []Migration
	err = db.withMigrationConn(ctx, func(conn *sqlx.Conn) error {
		existing, err := getAppliedVersions(ctx, conn, false)
		if err != nil {
			return err
		}
		appliedSet := make(map[string]bool, len(existing))
		for _, v := range existing {
			appliedSet[v] = true
		}

		insertQuery := conn.Rebind("INSERT INTO schema_migrations (version) VALUES (?)")

		for _, m := range all {
			if appliedSet[m.Version] {
				continue
			}

			if err := execMigrationStep(ctx, conn, m.Up, m.UpTx, insertQuery, m.Version); err != nil {
				return fmt.Errorf("migration %s_%s (up) failed: %w", m.Version, m.Name, err)
			}
			applied = append(applied, m)
		}
		return nil
	})
	return applied, err
}

// MigrateDown rolls back the most recent steps applied embedded migrations.
func (db *DB) MigrateDown(ctx context.Context, steps int) ([]Migration, error) {
	return db.MigrateDownFS(ctx, db.embeddedMigrationsFS(), steps)
}

// MigrateDownFS rolls back the most recent steps applied migrations using definitions from fsys.
func (db *DB) MigrateDownFS(ctx context.Context, fsys fs.FS, steps int) ([]Migration, error) {
	if steps <= 0 {
		return nil, nil
	}

	all, err := LoadMigrations(fsys)
	if err != nil {
		return nil, err
	}
	byVersion := make(map[string]Migration, len(all))
	for _, m := range all {
		byVersion[m.Version] = m
	}

	var rolledBack []Migration
	err = db.withMigrationConn(ctx, func(conn *sqlx.Conn) error {
		existing, err := getAppliedVersions(ctx, conn, true)
		if err != nil {
			return err
		}

		deleteQuery := conn.Rebind("DELETE FROM schema_migrations WHERE version = ?")

		limit := steps
		if limit > len(existing) {
			limit = len(existing)
		}

		for _, v := range existing[:limit] {
			m, ok := byVersion[v]
			if !ok {
				return fmt.Errorf("applied migration version %q not found in migration files", v)
			}
			if m.Down == "" {
				return fmt.Errorf("migration %s_%s has no -- migrate:down SQL", m.Version, m.Name)
			}

			if err := execMigrationStep(ctx, conn, m.Down, m.DownTx, deleteQuery, m.Version); err != nil {
				return fmt.Errorf("migration %s_%s (down) failed: %w", m.Version, m.Name, err)
			}
			rolledBack = append(rolledBack, m)
		}
		return nil
	})
	return rolledBack, err
}

// MigrationStatus returns the applied/pending state of all embedded migrations.
func (db *DB) MigrationStatus(ctx context.Context) ([]MigrationStatus, error) {
	return db.MigrationStatusFS(ctx, db.embeddedMigrationsFS())
}

// MigrationStatusFS returns the applied/pending state of all migrations in fsys.
func (db *DB) MigrationStatusFS(ctx context.Context, fsys fs.FS) ([]MigrationStatus, error) {
	all, err := LoadMigrations(fsys)
	if err != nil {
		return nil, err
	}

	var statuses []MigrationStatus
	err = db.withMigrationConn(ctx, func(conn *sqlx.Conn) error {
		existing, err := getAppliedVersions(ctx, conn, false)
		if err != nil {
			return err
		}
		appliedSet := make(map[string]bool, len(existing))
		for _, v := range existing {
			appliedSet[v] = true
		}

		statuses = make([]MigrationStatus, len(all))
		for i, m := range all {
			statuses[i] = MigrationStatus{
				Version: m.Version,
				Name:    m.Name,
				Applied: appliedSet[m.Version],
			}
		}
		return nil
	})
	return statuses, err
}

func execMigrationStep(ctx context.Context, conn *sqlx.Conn, sqlText string, useTx bool, recordQuery, version string) error {
	if !useTx {
		if _, err := conn.ExecContext(ctx, sqlText); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, recordQuery, version)
		return err
	}

	tx, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, sqlText); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, recordQuery, version); err != nil {
		return err
	}
	return tx.Commit()
}
