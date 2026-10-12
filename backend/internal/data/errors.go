package data

import (
	"errors"
	"poncis/backend/internal/biz"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/postgres"
)

// storageError is the one persistence-to-business error conversion boundary.
func storageError(err error) error {
	if err == nil {
		return nil
	}
	var business *biz.Error
	if errors.As(err, &business) {
		return err
	}
	if postgres.NoRows(err) || entmodel.IsNotFound(err) {
		return &biz.Error{Code: biz.CodeNotFound, Message: "Resource not found", Cause: err}
	}
	// Storage failures are classified once, by the storage layer itself.
	if kind, known := postgres.Classify(err); known {
		switch kind {
		case postgres.KindConflict:
			return &biz.Error{Code: biz.CodeConflict, Message: "Concurrent change or duplicate resource", Cause: err}
		case postgres.KindInvalid:
			return &biz.Error{Code: biz.CodeInvalid, Message: "Invalid relationship or field value", Cause: err}
		}
	}
	// Unknown failures keep their cause so the HTTP layer can hide the detail and log it.
	return err
}
