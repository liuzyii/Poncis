// Package meta owns offline import evidence. The application never imports this package.
package meta

import "embed"

//go:embed *.sql
var Files embed.FS
