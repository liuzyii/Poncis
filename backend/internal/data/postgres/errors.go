package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// Kind classifies a storage failure so the layers above can answer without knowing the driver.
type Kind int

const (
	KindUnknown Kind = iota
	KindConflict
	KindInvalid
)

// ErrConflict and ErrInvalid are storage-level failures with a classification. The transport
// layer turns them into a response; the storage layer never chooses a status code.
type classified struct {
	kind    Kind
	message string
}

func (e *classified) Error() string { return e.message }

func ErrConflict(message string) error { return &classified{kind: KindConflict, message: message} }
func ErrInvalid(message string) error  { return &classified{kind: KindInvalid, message: message} }

// UniqueViolation reports whether the database refused a write because a unique constraint was
// already satisfied.
func UniqueViolation(err error) bool {
	var p *pgconn.PgError
	return errors.As(err, &p) && p.Code == "23505"
}

// Classify reports how a storage error should be answered: a conflict, an invalid request, or
// nothing recognisable. The transport layer owns the mapping to a status code.
func Classify(err error) (Kind, bool) {
	var c *classified
	if errors.As(err, &c) {
		return c.kind, true
	}
	var p *pgconn.PgError
	if errors.As(err, &p) {
		switch p.Code {
		case "23505", "40001", "40P01":
			return KindConflict, true
		case "23503", "23514", "22P02":
			return KindInvalid, true
		}
	}
	return KindUnknown, false
}
