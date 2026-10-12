package api

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
)

// pageResponse only adapts query parameters and the cursor header to domain readers.
func pageResponse[T, R any](c *gin.Context, read func(biz.Page) (biz.PageResult[T], error), view func(T) R) ([]R, error) {
	limit, err := pageLimit(c)
	if err != nil {
		return nil, err
	}
	page := biz.Page{Limit: limit}
	if raw := c.Query("after"); raw != "" {
		if !validID(raw) {
			return nil, invalid("Invalid cursor")
		}
		page.After = requestID(raw)
	}
	result, e := read(page)
	if e != nil {
		return nil, e
	}
	if result.NextCursor != 0 {
		c.Header("X-Next-Cursor", strconv.FormatInt(result.NextCursor, 10))
	}
	return mapItems(result.Items, view), nil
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
