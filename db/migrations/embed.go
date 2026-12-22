package migrations

import (
	"embed"
	"io/fs"
)

// FS embeds all PostgreSQL SQL migration files in this directory.
//
//go:embed *.sql
var FS embed.FS

//go:embed sqlite/*.sql
var sqliteRawFS embed.FS

// SQLiteFS returns an fs.FS rooted at the embedded SQLite SQL migration files.
func SQLiteFS() fs.FS {
	sub, err := fs.Sub(sqliteRawFS, "sqlite")
	if err != nil {
		panic(err)
	}
	return sub
}
