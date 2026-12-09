// Package migrations holds the SQL migration files, embedded in the binary so
// the API and the seed command can apply them without any extra files.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
