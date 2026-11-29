// Package web contains Gin middleware shared by Guava's HTTP services.
package web

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
)

// SecurityHeaders adds the shared content-sniffing protection header to every
// response handled by the engine.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Next()
	}
}

// EmbeddedStaticFiles serves an embedded filesystem below a URL prefix. Register
// it only on explicit asset routes so directory listings and unrelated files
// in the filesystem are not exposed.
func EmbeddedStaticFiles(files fs.FS, urlPrefix string) gin.HandlerFunc {
	fileServer := http.StripPrefix(urlPrefix, http.FileServer(http.FS(files)))
	return func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=3600")
		fileServer.ServeHTTP(c.Writer, c.Request)
	}
}
