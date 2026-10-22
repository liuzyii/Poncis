package api

import (
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
)

const StorageReadPath = "/api/storage/read"

func (a *API) readLocalObject(c *gin.Context) {
	if a.LocalRead == nil {
		a.fail(c, notFound())
		return
	}
	object, err := a.LocalRead.OpenSigned(c.Request.Context(), c.Request.URL.RawQuery)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer object.Body.Close()
	c.Header("Content-Type", object.ContentType)
	c.Header("Cache-Control", "private, no-store")
	name := object.DownloadName
	// Only raster images may render on the application origin; other content downloads sandboxed.
	switch object.ContentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
	default:
		if name == "" {
			name = object.Name
		}
	}
	if name != "" {
		c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	http.ServeContent(c.Writer, c.Request, object.Name, object.ModifiedAt, object.Body)
}
