package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/colormechadd/mailaroo/db/migrations"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadEmbeddedMigrations(t *testing.T) {
	for name, fsys := range map[string]fs.FS{
		"postgres": migrations.FS,
		"sqlite":   migrations.SQLiteFS(),
	} {
		t.Run(name, func(t *testing.T) {
			list, err := LoadMigrations(fsys)
			require.NoError(t, err)
			require.NotEmpty(t, list)

			for i, m := range list {
				assert.NotEmpty(t, m.Version, "migration %d missing version", i)
				assert.NotEmpty(t, m.Name, "migration %d missing name", i)
				assert.NotEmpty(t, m.Up, "migration %s_%s missing up SQL", m.Version, m.Name)
				assert.NotEmpty(t, m.Down, "migration %s_%s missing down SQL", m.Version, m.Name)
				assert.True(t, m.UpTx, "migration %s_%s should run in transaction by default", m.Version, m.Name)
				assert.True(t, m.DownTx, "migration %s_%s down should run in transaction by default", m.Version, m.Name)
				if i > 0 {
					assert.Less(t, list[i-1].Version, m.Version, "migrations must be sorted ascending")
				}
			}
		})
	}
}

func TestLoadMigrations_Parsing(t *testing.T) {
	fsys := fstest.MapFS{
		"20260102000000_second.sql": &fstest.MapFile{
			Data: []byte("-- migrate:up transaction:false\r\nCREATE INDEX CONCURRENTLY idx_a ON a(id);\r\n-- migrate:down transaction:false\r\nDROP INDEX CONCURRENTLY idx_a;\r\n"),
		},
		"20260101000000_first.sql": &fstest.MapFile{
			Data: []byte("-- header comment\n-- migrate:up\nCREATE TABLE a (id int);\n-- migrate:down\nDROP TABLE a;\n"),
		},
		"README.md": &fstest.MapFile{
			Data: []byte("ignored non-sql file"),
		},
	}

	list, err := LoadMigrations(fsys)
	require.NoError(t, err)
	require.Len(t, list, 2)

	assert.Equal(t, "20260101000000", list[0].Version)
	assert.Equal(t, "first", list[0].Name)
	assert.Equal(t, "CREATE TABLE a (id int);", list[0].Up)
	assert.Equal(t, "DROP TABLE a;", list[0].Down)
	assert.True(t, list[0].UpTx)
	assert.True(t, list[0].DownTx)

	assert.Equal(t, "20260102000000", list[1].Version)
	assert.Equal(t, "second", list[1].Name)
	assert.Equal(t, "CREATE INDEX CONCURRENTLY idx_a ON a(id);", list[1].Up)
	assert.Equal(t, "DROP INDEX CONCURRENTLY idx_a;", list[1].Down)
	assert.False(t, list[1].UpTx)
	assert.False(t, list[1].DownTx)
}

func TestLoadMigrations_Errors(t *testing.T) {
	tests := []struct {
		name  string
		files fstest.MapFS
	}{
		{
			name: "missing up directive",
			files: fstest.MapFS{
				"20260101000000_bad.sql": &fstest.MapFile{Data: []byte("CREATE TABLE a (id int);")},
			},
		},
		{
			name: "empty up section",
			files: fstest.MapFS{
				"20260101000000_empty.sql": &fstest.MapFile{Data: []byte("-- migrate:up\n\n-- migrate:down\nDROP TABLE a;")},
			},
		},
		{
			name: "duplicate version",
			files: fstest.MapFS{
				"20260101000000_one.sql": &fstest.MapFile{Data: []byte("-- migrate:up\nSELECT 1;")},
				"20260101000000_two.sql": &fstest.MapFile{Data: []byte("-- migrate:up\nSELECT 2;")},
			},
		},
		{
			name: "invalid filename without underscore",
			files: fstest.MapFS{
				"20260101000000.sql": &fstest.MapFile{Data: []byte("-- migrate:up\nSELECT 1;")},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadMigrations(tc.files)
			assert.Error(t, err)
		})
	}
}

func TestMigrateUpDownAndStatus(t *testing.T) {
	forEachTestDB(t, func(t *testing.T, database *DB) {
		ctx := context.Background()

		// All embedded migrations should already be applied by setupTestDB.
		statuses, err := database.MigrationStatus(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, statuses)
		for _, s := range statuses {
			assert.True(t, s.Applied, "expected migration %s_%s to be applied", s.Version, s.Name)
		}

		// Re-running MigrateUp should be a no-op.
		applied, err := database.MigrateUp(ctx)
		require.NoError(t, err)
		assert.Empty(t, applied)

		// Roll back the latest migration and verify status.
		last := statuses[len(statuses)-1]
		rolledBack, err := database.MigrateDown(ctx, 1)
		require.NoError(t, err)
		require.Len(t, rolledBack, 1)
		assert.Equal(t, last.Version, rolledBack[0].Version)

		statusesAfterDown, err := database.MigrationStatus(ctx)
		require.NoError(t, err)
		assert.False(t, statusesAfterDown[len(statusesAfterDown)-1].Applied)

		// Re-apply it.
		reapplied, err := database.MigrateUp(ctx)
		require.NoError(t, err)
		require.Len(t, reapplied, 1)
		assert.Equal(t, last.Version, reapplied[0].Version)

		// Verify failed migration rolls back cleanly without recording version.
		badFS := fstest.MapFS{
			"99999999999999_broken.sql": &fstest.MapFile{
				Data: []byte("-- migrate:up\nCREATE TABLE tmp_should_rollback (id int);\nTHIS IS INVALID SQL;\n-- migrate:down\nDROP TABLE tmp_should_rollback;\n"),
			},
		}
		_, err = database.MigrateUpFS(ctx, badFS)
		require.Error(t, err)

		var count int
		err = database.GetContext(ctx, &count, "SELECT COUNT(*) FROM schema_migrations WHERE version = '99999999999999'")
		require.NoError(t, err)
		assert.Equal(t, 0, count)
	})
}

// --- In-memory sql/driver fake for unit-testing MigrateUp/Down/Status without Postgres ---

type fakeMigState struct {
	mu          sync.Mutex
	applied     map[string]bool
	execLog     []string
	failOn      string
	committed   int
	rolledBack  int
	inTx        bool
	pendingAdd  []string
	pendingDel  []string
}

type fakeMigDriver struct {
	state *fakeMigState
}

func (d *fakeMigDriver) Open(string) (driver.Conn, error) {
	return &fakeMigConn{state: d.state}, nil
}

type fakeMigConn struct {
	state *fakeMigState
}

func (c *fakeMigConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *fakeMigConn) Close() error                        { return nil }
func (c *fakeMigConn) Begin() (driver.Tx, error)           { return c.BeginTx(context.Background(), driver.TxOptions{}) }

func (c *fakeMigConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.inTx = true
	c.state.pendingAdd = nil
	c.state.pendingDel = nil
	return &fakeMigTx{state: c.state}, nil
}

func (c *fakeMigConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	c.state.execLog = append(c.state.execLog, query)
	if c.state.failOn != "" && strings.Contains(query, c.state.failOn) {
		return nil, errors.New("injected SQL failure")
	}

	switch {
	case strings.HasPrefix(query, "INSERT INTO schema_migrations"):
		v := args[0].Value.(string)
		if c.state.inTx {
			c.state.pendingAdd = append(c.state.pendingAdd, v)
		} else {
			c.state.applied[v] = true
		}
	case strings.HasPrefix(query, "DELETE FROM schema_migrations"):
		v := args[0].Value.(string)
		if c.state.inTx {
			c.state.pendingDel = append(c.state.pendingDel, v)
		} else {
			delete(c.state.applied, v)
		}
	}
	return driver.RowsAffected(1), nil
}

func (c *fakeMigConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	versions := make([]string, 0, len(c.state.applied))
	for v := range c.state.applied {
		versions = append(versions, v)
	}
	// Sort ascending or descending to match ORDER BY version ASC/DESC.
	desc := strings.Contains(query, "DESC")
	for i := 0; i < len(versions); i++ {
		for j := i + 1; j < len(versions); j++ {
			if (!desc && versions[j] < versions[i]) || (desc && versions[j] > versions[i]) {
				versions[i], versions[j] = versions[j], versions[i]
			}
		}
	}
	return &fakeMigRows{versions: versions}, nil
}

type fakeMigTx struct {
	state *fakeMigState
}

func (t *fakeMigTx) Commit() error {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	for _, v := range t.state.pendingAdd {
		t.state.applied[v] = true
	}
	for _, v := range t.state.pendingDel {
		delete(t.state.applied, v)
	}
	t.state.pendingAdd = nil
	t.state.pendingDel = nil
	t.state.inTx = false
	t.state.committed++
	return nil
}

func (t *fakeMigTx) Rollback() error {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	t.state.pendingAdd = nil
	t.state.pendingDel = nil
	t.state.inTx = false
	t.state.rolledBack++
	return nil
}

type fakeMigRows struct {
	versions []string
	idx      int
}

func (r *fakeMigRows) Columns() []string { return []string{"version"} }
func (r *fakeMigRows) Close() error      { return nil }
func (r *fakeMigRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.versions) {
		return io.EOF
	}
	dest[0] = r.versions[r.idx]
	r.idx++
	return nil
}

var (
	fakeDriverOnce sync.Once
	fakeState      = &fakeMigState{applied: map[string]bool{}}
)

func openFakeMigrationDB(t *testing.T) (*DB, *fakeMigState) {
	t.Helper()
	fakeDriverOnce.Do(func() {
		sql.Register("fake_mig_driver", &fakeMigDriver{state: fakeState})
	})
	fakeState.mu.Lock()
	fakeState.applied = map[string]bool{}
	fakeState.execLog = nil
	fakeState.failOn = ""
	fakeState.committed = 0
	fakeState.rolledBack = 0
	fakeState.inTx = false
	fakeState.mu.Unlock()

	rawDB, err := sql.Open("fake_mig_driver", "")
	require.NoError(t, err)
	t.Cleanup(func() { rawDB.Close() })

	return &DB{DB: sqlx.NewDb(rawDB, "fake_mig_driver"), dialect: DialectSQLite}, fakeState
}

func TestMigrateExecutionFlow_Unit(t *testing.T) {
	database, state := openFakeMigrationDB(t)
	ctx := context.Background()

	fsys := fstest.MapFS{
		"20260101000000_create_a.sql": &fstest.MapFile{
			Data: []byte("-- migrate:up\nCREATE TABLE a (id int);\n-- migrate:down\nDROP TABLE a;\n"),
		},
		"20260102000000_index_a.sql": &fstest.MapFile{
			Data: []byte("-- migrate:up transaction:false\nCREATE INDEX CONCURRENTLY idx_a ON a(id);\n-- migrate:down transaction:false\nDROP INDEX CONCURRENTLY idx_a;\n"),
		},
	}

	// 1. Initial status: both pending
	statuses, err := database.MigrationStatusFS(ctx, fsys)
	require.NoError(t, err)
	require.Len(t, statuses, 2)
	assert.False(t, statuses[0].Applied)
	assert.False(t, statuses[1].Applied)

	// 2. MigrateUp applies both (first in tx, second without tx)
	applied, err := database.MigrateUpFS(ctx, fsys)
	require.NoError(t, err)
	require.Len(t, applied, 2)
	assert.Equal(t, "20260101000000", applied[0].Version)
	assert.Equal(t, "20260102000000", applied[1].Version)
	assert.Equal(t, 1, state.committed, "only the transactional migration should commit a tx")

	// 3. Re-running MigrateUp is a no-op
	appliedAgain, err := database.MigrateUpFS(ctx, fsys)
	require.NoError(t, err)
	assert.Empty(t, appliedAgain)

	// 4. Status shows both applied
	statuses, err = database.MigrationStatusFS(ctx, fsys)
	require.NoError(t, err)
	assert.True(t, statuses[0].Applied)
	assert.True(t, statuses[1].Applied)

	// 5. MigrateDown(1) rolls back only the latest (20260102000000)
	rolledBack, err := database.MigrateDownFS(ctx, fsys, 1)
	require.NoError(t, err)
	require.Len(t, rolledBack, 1)
	assert.Equal(t, "20260102000000", rolledBack[0].Version)

	statuses, err = database.MigrationStatusFS(ctx, fsys)
	require.NoError(t, err)
	assert.True(t, statuses[0].Applied)
	assert.False(t, statuses[1].Applied)

	// 6. Failing transactional migration rolls back and does not record version
	badFS := fstest.MapFS{
		"20260101000000_create_a.sql": fsys["20260101000000_create_a.sql"],
		"20260103000000_broken.sql": &fstest.MapFile{
			Data: []byte("-- migrate:up\nBOOM_SQL;\n-- migrate:down\nSELECT 1;\n"),
		},
	}
	state.failOn = "BOOM_SQL"
	_, err = database.MigrateUpFS(ctx, badFS)
	require.Error(t, err)
	assert.Equal(t, 1, state.rolledBack)
	assert.False(t, state.applied["20260103000000"])
}
