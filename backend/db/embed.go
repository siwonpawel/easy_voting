// Package dbmigrations embeds the golang-migrate migration files so the
// server can apply them on startup without any external assets.
package dbmigrations

import (
	"embed"
	"io/fs"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// FS returns the migrations directory as an fs.FS rooted at "migrations"
// (the layout golang-migrate's iofs source expects).
func FS() (fs.FS, error) {
	return fs.Sub(migrationsFS, "migrations")
}
