package api

import (
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

func (a *API) security() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		for _, p := range c.Params {
			if !validID(p.Value) {
				a.fail(c, invalid("Invalid resource ID"))
				return
			}
		}
		query, err := url.ParseQuery(c.Request.URL.RawQuery)
		if err != nil {
			a.fail(c, invalid("Invalid query parameters"))
			return
		}
		for key, values := range query {
			if len(values) != 1 && (strings.HasSuffix(key, "_id") || key == "after" || key == "limit" || key == "expected_version" || key == "variant") {
				a.fail(c, invalid("Query parameters must have one value"))
				return
			}
			if !strings.HasSuffix(key, "_id") {
				continue
			}
			if values[0] != "" && !validID(values[0]) {
				a.fail(c, invalid("Invalid resource ID query"))
				return
			}
		}
		if c.Request.Method != "GET" && c.Request.Method != "HEAD" && c.Request.Method != "OPTIONS" {
			if origin := c.GetHeader("Origin"); origin != "" && origin != a.Config.PublicURL {
				a.fail(c, forbidden())
				return
			}
		}
		c.Next()
	}
}
