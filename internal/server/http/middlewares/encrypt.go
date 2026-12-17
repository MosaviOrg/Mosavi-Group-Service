package middlewares

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// SkipGzipForEncrypt skips Gzip compression for encrypted requests
// The Gzip middleware checks the Accept-Encoding header to decide whether to compress
// This middleware runs before Gzip and removes Accept-Encoding under the same condition as EncryptMiddleware
// (the request carries x-content-ek).
// Note: it does not create an ApiContext (to avoid a TraceId different from the one EncryptMiddleware generates)
func SkipGzipForEncrypt() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader(constants.HeaderContentEK) != "" {
			c.Request.Header.Del("Accept-Encoding")
		}
		c.Next()
	}
}

// EncryptMiddleware is the encrypted transport middleware
// POST: request decryption + response encryption
// GET:  response encryption
// Condition: x-content-ek != "". The client version (User-Agent) plays no part: a request with x-content-ek is always
// decrypted and its response always encrypted.
func EncryptMiddleware(serverPrivateKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ek := c.GetHeader(constants.HeaderContentEK)
		if ek == "" {
			c.Next()
			return
		}

		apiCtx := apicontext.NewApiContext(c)
		pubkey := apiCtx.GetPubkey()
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// ===== Request decryption (POST only) =====
		if c.Request.Method == http.MethodPost {
			bodyBytes, err := io.ReadAll(c.Request.Body)
			if err != nil {
				logger.Debugf("[Encrypt] failed to read request body - Path: %s, Error: %v", c.Request.URL.Path, log.SafeErr(err))
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					response.Error(c, request.BodyTooLargeError(tooLarge.Limit))
				} else {
					response.Error(c, xerror.DecryptRequestFailed)
				}
				c.Abort()
				return
			}

			logger.Debugf("[Encrypt] encrypted request - Method: %s, Path: %s, CT: %d bytes",
				c.Request.Method, c.Request.URL.Path, len(bodyBytes))

			plaintext, err := commonEncrypt.HybridDecryptAES(ek, string(bodyBytes), pubkey, serverPrivateKey)
			if err != nil {
				logger.Infof("[Encrypt] request decryption failed - Path: %s, Error: %v", c.Request.URL.Path, log.SafeErr(err))
				response.Error(c, xerror.DecryptRequestFailed)
				c.Abort()
				return
			}

			logger.Debugf("[Encrypt] decryption succeeded - Path: %s, Plaintext: %d bytes",
				c.Request.URL.Path, len(plaintext))

			// Replace the body with the plaintext so that ShouldBind can parse it normally
			c.Request.Body = io.NopCloser(bytes.NewReader(plaintext))
			c.Request.ContentLength = int64(len(plaintext))
			c.Request.Header.Set("Content-Type", "application/json")
		}

		// ===== Replace the ResponseWriter =====
		ew := &encryptResponseWriter{
			ResponseWriter: c.Writer,
			body:           &bytes.Buffer{},
			statusCode:     http.StatusOK,
		}
		c.Writer = ew

		c.Next()

		// ===== Response encryption =====
		originalBody := ew.body.Bytes()
		if len(originalBody) == 0 {
			c.Writer = ew.ResponseWriter
			c.Writer.WriteHeader(ew.statusCode)
			return
		}

		logger.Debugf("[Encrypt] plaintext before encryption - Path: %s, %d bytes", c.Request.URL.Path, len(originalBody))

		wire, err := commonEncrypt.HybridEncryptAES(originalBody, pubkey, serverPrivateKey)
		if err != nil {
			// Encryption failed, fall back to plaintext
			logger.Warnf("[Encrypt] response encryption failed, falling back to plaintext - Path: %s, Error: %v", c.Request.URL.Path, log.SafeErr(err))
			ew.ResponseWriter.WriteHeader(ew.statusCode)
			_, _ = ew.ResponseWriter.Write(originalBody)
			return
		}

		logger.Debugf("[Encrypt] encrypted response - Path: %s, CT: %d bytes", c.Request.URL.Path, len(wire.Body.CT))

		// Write the encrypted response
		c.Writer = ew.ResponseWriter
		c.Writer.Header().Del("Content-Encoding")
		c.Header(constants.HeaderContentEK, wire.Header.EK)
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.Writer.WriteHeader(ew.statusCode)
		_, _ = c.Writer.Write([]byte(wire.Body.CT))
	}
}

// encryptResponseWriter wraps gin.ResponseWriter and captures the handler output into a buffer
// It overrides the three methods Write / WriteString / WriteHeader to intercept the output
// Note: other methods of gin.ResponseWriter such as Flush are not overridden; if a handler calls them directly they bypass the buffer
// Currently all handlers write through c.JSON / response.Success and the like via Write, so they are not affected
type encryptResponseWriter struct {
	gin.ResponseWriter
	body       *bytes.Buffer
	statusCode int
}

// Write intercepts: writes to the buffer instead of outputting directly
func (w *encryptResponseWriter) Write(b []byte) (int, error) {
	return w.body.Write(b)
}

// WriteString intercepts: prevents c.String() / io.WriteString from bypassing the buffer
func (w *encryptResponseWriter) WriteString(s string) (int, error) {
	return w.body.WriteString(s)
}

// WriteHeader intercepts: records the status code and does not output it yet
func (w *encryptResponseWriter) WriteHeader(code int) {
	w.statusCode = code
}
