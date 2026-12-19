// Package migrations holds the research service's database changes.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
