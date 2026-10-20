package api

import (
	"encoding/json"
	"io"
	"net/http"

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
