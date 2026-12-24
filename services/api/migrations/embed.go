// Package migrations embeds the SQL migration files so the API binary can
// migrate itself without the golang-migrate CLI installed.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
