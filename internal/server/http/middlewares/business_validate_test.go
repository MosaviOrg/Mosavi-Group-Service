package middlewares

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
)

// BusinessValidate checks only the Pubkey header: requests with current, old, missing and malformed User-Agent
// versions are all let through, and a request without Pubkey is rejected whatever its version.
func TestBusinessValidate_IgnoresClientVersion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BusinessValidate())
	r.GET("/v1/groups", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"code": 0}) })

	for _, withPubkey := range []bool{true, false} {
		for _, ua := range testAnyVersionUAs {
			req := httptest.NewRequest(http.MethodGet, "/v1/groups", nil)
			if withPubkey {
				req.Header.Set(constants.HeaderPubkey, testClientPubkey)
			}
			if ua != "" {
				req.Header.Set("User-Agent", ua)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("pubkey=%v ua=%q: json.Unmarshal failed: %v, body: %s", withPubkey, ua, err, w.Body.String())
			}
			want := float64(0)
			if !withPubkey {
				want = 6404
			}
			if resp["code"] != want {
				t.Errorf("pubkey=%v ua=%q: code = %v, want %v", withPubkey, ua, resp["code"], want)
			}
		}
	}
}
