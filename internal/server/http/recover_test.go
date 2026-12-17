package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

func panickingHandler(c *gin.Context) {
	var m map[string]int
	m["x"] = 1 // nil map write panics
}

// A panic in a handler is logged once at ERROR with the route and the stack, answered with 500, and the engine keeps
// serving the next request.
func TestRecoverHandlerLogsPanicWithStack(t *testing.T) {
	gin.SetMode(gin.TestMode)
	core, logs := observer.New(zapcore.InfoLevel)
	restore := log.UseLoggerForTest(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)))
	defer restore()

	engine := gin.New()
	engine.Use(gin.CustomRecoveryWithWriter(nil, recoverHandler))
	engine.GET("/v1/groups/:groupId/boom", panickingHandler)
	engine.GET("/ok", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	req := httptest.NewRequest(http.MethodGet, "/v1/groups/g-123/boom?secret=1", nil)
	req.Header.Set(constants.HeaderTraceID, "trace-1")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}

	entries := logs.FilterMessage("panic recovered").AllUntimed()
	if len(entries) != 1 {
		t.Fatalf("want one panic entry, got %d (all: %v)", len(entries), logs.AllUntimed())
	}
	e := entries[0]
	fields := e.ContextMap()
	if e.Level != zapcore.ErrorLevel || fields["trace.id"] != "trace-1" {
		t.Errorf("unexpected entry: %v %v", e.Level, fields)
	}
	if where, _ := fields["where"].(string); where != "http handler GET /v1/groups/:groupId/boom" {
		t.Errorf("where = %q (must be the route template, without ids or query)", where)
	}
	if stack, _ := fields["stacktrace"].(string); !strings.Contains(stack, "panickingHandler") {
		t.Errorf("stack does not contain the panicking handler: %q", stack)
	}

	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if w.Code != http.StatusOK {
		t.Errorf("engine stopped serving after the panic: %d", w.Code)
	}
}
