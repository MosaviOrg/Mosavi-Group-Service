package middlewares

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/util/response"
)

// bodyLimitRouter: BodyLimit + EncryptMiddleware + a handler that parses the body like the real controllers
func bodyLimitRouter(limit int64, reached *bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BodyLimit(limit))
	r.Use(EncryptMiddleware(testServerPrivKey))
	r.POST("/test", func(c *gin.Context) {
		*reached = true
		if _, err := request.BodyParse[req.PostDisbandGroupParams](c); err != nil {
			response.Error(c, err)
			return
		}
		response.Success(c, gin.H{})
	})
	return r
}

func bodyLimitCall(t *testing.T, r *gin.Engine, body string, chunked bool, header map[string]string) (int, string) {
	t.Helper()
	var rd io.Reader = strings.NewReader(body)
	if chunked {
		rd = io.MultiReader(rd) // no length known: the request is sent chunked
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/test", rd)
	if chunked {
		httpReq.ContentLength = -1
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		httpReq.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httpReq)
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %q", w.Body.String())
	}
	return out.Code, out.Msg
}

func TestBodyLimit(t *testing.T) {
	small := `{"versionNumber":{"memberVer":1,"genkeyVer":1,"metadataVer":1},"eventList":[]}`
	big := `{"versionNumber":{"memberVer":1,"genkeyVer":1,"metadataVer":1},"eventList":["` + strings.Repeat("x", 300) + `"]}`

	var reached bool
	r := bodyLimitRouter(200, &reached)

	// a body within the limit is handled normally
	if code, msg := bodyLimitCall(t, r, small, false, nil); code != 0 {
		t.Fatalf("a small body should pass, got %d %s", code, msg)
	}
	// Content-Length above the limit: refused before any handler runs
	reached = false
	code, msg := bodyLimitCall(t, r, big, false, nil)
	if code != 6400 || msg != "request body too large (max 200 bytes)" || reached {
		t.Fatalf("an announced large body should get 6400 before the handler, got %d %q (handler reached: %v)", code, msg, reached)
	}
	// chunked body above the limit: the read fails, the parser answers 6400
	if code, msg := bodyLimitCall(t, r, big, true, nil); code != 6400 || !strings.HasPrefix(msg, "request body too large") {
		t.Fatalf("a large chunked body should get 6400, got %d %q", code, msg)
	}
	// encrypted request (x-content-ek), chunked and too large: 6400, not the decryption error 6409
	if code, msg := bodyLimitCall(t, r, strings.Repeat("A", 300), true, map[string]string{constants.HeaderContentEK: testEK, constants.HeaderPubkey: testClientPubkey}); code != 6400 || !strings.HasPrefix(msg, "request body too large") {
		t.Fatalf("a large encrypted body should get 6400, got %d %q", code, msg)
	}
	// limit <= 0: no limit
	r0 := bodyLimitRouter(0, &reached)
	if code, msg := bodyLimitCall(t, r0, big, true, nil); code != 0 {
		t.Fatalf("without a limit the body should pass, got %d %s", code, msg)
	}
}
