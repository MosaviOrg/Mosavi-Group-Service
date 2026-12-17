package middlewares

import (
	"time"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap/zapcore"
)

// slowRequestThreshold: requests that take longer are logged at INFO
const slowRequestThreshold = time.Second

// RequestLogger writes one access line per request when it is done: method, route path (no query string), status and
// latency. The line is DEBUG; it is INFO when the request was slow or answered with a 5xx status (a recovered panic
// is logged separately at ERROR). Business errors are answered with HTTP 200 and logged by the handler.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()

		// Create the API context
		apiCtx := apicontext.NewApiContext(c)
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// Process the request
		c.Next()

		latency := time.Since(startTime)
		statusCode := c.Writer.Status()
		level := accessLogLevel(statusCode, latency)
		logger.Logf(level, "[Request] %s %s - Status: %d, Latency: %v",
			c.Request.Method, c.Request.URL.Path, statusCode, latency)
	}
}

// accessLogLevel is INFO for slow requests and 5xx answers, DEBUG otherwise
func accessLogLevel(statusCode int, latency time.Duration) zapcore.Level {
	if statusCode >= 500 || latency > slowRequestThreshold {
		return zapcore.InfoLevel
	}
	return zapcore.DebugLevel
}
