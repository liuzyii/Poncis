package api

import (
	"strconv"

	"poncis/backend/internal/biz"
)

func invalid(message string) error { return &biz.Error{Code: biz.CodeInvalid, Message: message} }
func notFound() error              { return &biz.Error{Code: biz.CodeNotFound, Message: "Not found"} }
func forbidden() error             { return &biz.Error{Code: biz.CodeForbidden, Message: "Permission denied"} }
func unauthorized() error {
	return &biz.Error{Code: biz.CodeUnauthorized, Message: "Authentication required"}
}
func validID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

// Route and query IDs have already been validated by security before a handler runs.
func requestID(value string) int64 {
	id, _ := strconv.ParseInt(value, 10, 64)
	return id
}

func wireIDs(values []int64) []string {
	ids := make([]string, len(values))
	for i, value := range values {
		ids[i] = strconv.FormatInt(value, 10)
	}
	return ids
}
