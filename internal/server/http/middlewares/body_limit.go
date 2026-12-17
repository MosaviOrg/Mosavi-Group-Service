package middlewares

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// BodyLimit caps the request body at maxBytes (Basic.MaxRequestBodyBytes; <= 0 = no cap). A request whose
// Content-Length is larger is answered with 6400 at once, without reading the body; a body that turns out larger while
// it is read (chunked transfer) makes the read fail, which the encryption middleware and request.BodyParse answer with
// the same 6400.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes <= 0 || c.Request.Body == nil || c.Request.Body == http.NoBody {
			c.Next()
			return
		}
		if c.Request.ContentLength > maxBytes {
			response.Error(c, request.BodyTooLargeError(maxBytes))
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
