// Package biz contains the backend's small shared business values.
package biz

// Actor is a server-authenticated identity. Permissions are decided at the entry point.
type Actor struct {
	ID    int64
	Name  string
	Admin bool
}
