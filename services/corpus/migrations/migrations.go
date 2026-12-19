// Package migrations holds the corpus service's database changes.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
