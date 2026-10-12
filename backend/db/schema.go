// Package dbinit carries the database initialization set: one file per table plus
// schema functions, retention triggers and foreign keys. It is applied only to an
// empty database, in filename order.
package dbinit

import "embed"

//go:embed *.sql
var Files embed.FS
