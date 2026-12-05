package migrations

import "embed"

// Files embeds versioned SQL migration files for deterministic, reproducible execution.
//
//go:embed *.sql
var Files embed.FS
