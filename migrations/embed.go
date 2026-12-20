package migrations

import "embed"

// FS contains ordered SQL migration scripts applied by the Postgres store.
//
//go:embed *.sql
var FS embed.FS
