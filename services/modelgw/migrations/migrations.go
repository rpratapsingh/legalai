// Package migrations holds the model gateway's database changes: the record of
// every model call made for a matter.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
