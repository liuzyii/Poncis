package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

func decode[T any](c *gin.Context) (T, error) {
	return decodeLimit[T](c, 1024*1024)
}
func decodeLimit[T any](c *gin.Context, limit int64) (T, error) {
	var v T
	var value *T
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	if c.ContentType() != "application/json" {
		return v, invalid("Content-Type must be application/json")
	}
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil || value == nil {
		return v, invalid("Invalid JSON request")
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return v, invalid("Request must contain one JSON object")
	}
	return *value, nil
}

func requiredVersion(v *int64, create bool) (int64, error) {
	if v == nil || *v < 0 || (!create && *v == 0) {
		return 0, invalid("expected_version is required")
	}
	return *v, nil
}
func requireID(id int64) error {
	if id <= 0 {
		return invalid("Valid ID required")
	}
	return nil
}

func validID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

// Route and query IDs are validated by security before a handler runs.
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

func pageLimit(c *gin.Context) (int, error) {
	raw := c.Query("limit")
	if raw == "" {
		return 200, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > 500 {
		return 0, invalid("limit must be between 1 and 500")
	}
	return limit, nil
}
