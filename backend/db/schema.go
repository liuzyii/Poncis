// Package dbinit carries the database initialization set: one file per table plus
// shared clock functions, read projections and foreign keys. It is applied only to an
// empty database, in filename order.
package dbinit

import "embed"

//go:embed *.sql
var Files embed.FS
