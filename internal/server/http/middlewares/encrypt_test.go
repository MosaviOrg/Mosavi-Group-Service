package middlewares

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/gin-gonic/gin"
)

const (
	testServerPrivKey = "a5b1d2df64283004310a8a29e50057bb2794603bfc5df418b2183752c365ae08"
	testClientPubkey  = "2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"
	testUserAgent     = "Version/1.8.2 Build/944 OS/ios OSVersion/26.3.1 Device/iPhone13,2 Resolution/1170*2532 Env/187 Language/zh-Hans AppName/MosaviTest BuildConfig/testFlight TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00"
	testEK            = "Av+bEZM4XDoruF6AzXnP2ZQnjyj6FMCH7BGB/Ne5LDyb5d32st6PHHLAuWVUkJYc3jIfHx6pu2PuJOxIwJHx72fVcIGzHsOt7jmUqt8P4ncbTZBE4nV45lgd89MtJsrAkKrv"
	testCT            = "bOuc9kVU8vjmKSCBk3PR82MbtzBl72iAqMO6oSu6qRQH6LHVjXfZenI+M/AjFJm3jrIODOs1IJX5kOqdxpB0tg=="
)

// setupRouter builds a test Gin Engine with EncryptMiddleware
func setupRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(EncryptMiddleware(testServerPrivKey))

	// Simulated handler: echoes the request body
	r.POST("/test", func(c *gin.Context) {
		var body map[string]any
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 6402, "msg": err.Error(), "data": gin.H{}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": body})
	})

	// Simulated handler: required field validation (triggers an error response)
	type strictBody struct {
		Name string `json:"name" binding:"required"`
	}
	r.POST("/test-strict", func(c *gin.Context) {
		var body strictBody
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 6402, "msg": err.Error(), "data": gin.H{}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": body})
	})

	// Simulated GET handler
	r.GET("/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": gin.H{"items": []string{"a", "b"}, "total": 2}})
	})

	return r
}

// decryptResponse decrypts the response body
func decryptResponse(t *testing.T, w *httptest.ResponseRecorder) []byte {
	t.Helper()
	respEK := w.Header().Get(constants.HeaderContentEK)
	if respEK == "" {
		t.Fatalf("response is missing the x-content-ek header, body: %s", w.Body.String())
	}
	plaintext, err := commonEncrypt.HybridDecryptAES(respEK, w.Body.String(), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("response decryption failed: %v", err)
	}
	return plaintext
}

// TestEncryptMiddleware_POST_Decrypt verifies POST request decryption + response encryption
func TestEncryptMiddleware_POST_Decrypt(t *testing.T) {
	r := setupRouter()

	// Build the encrypted request
	plainJSON := `{"name":"test","value":123}`
	wire, err := commonEncrypt.HybridEncryptAES([]byte(plainJSON), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("failed to encrypt the request body: %v", err)
	}

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(wire.Body.CT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// Decrypt the response
	plaintext := decryptResponse(t, w)
	t.Logf("POST decrypted response: %s", string(plaintext))

	var resp map[string]any
	if err := json.Unmarshal(plaintext, &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 0 {
		t.Fatalf("expected code=0, got: %v, msg: %v", resp["code"], resp["msg"])
	}

	data := resp["data"].(map[string]any)
	if data["name"] != "test" || data["value"].(float64) != 123 {
		t.Errorf("decrypted data does not match: %+v", data)
	}
}

// TestEncryptMiddleware_POST_RealData verifies with real encrypted data
func TestEncryptMiddleware_POST_RealData(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(testCT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, testEK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)
	t.Logf("real data decrypted response: %s", string(plaintext))

	if !bytes.Contains(plaintext, []byte(`"code":0`)) {
		t.Error("the response does not contain code:0")
	}
}

// TestEncryptMiddleware_GET_Encrypt verifies GET response encryption
func TestEncryptMiddleware_GET_Encrypt(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, "dummy-ek-for-get")
	req.Header.Set("User-Agent", testUserAgent)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)
	t.Logf("GET decrypted response: %s", string(plaintext))

	if !bytes.Contains(plaintext, []byte(`"total"`)) {
		t.Error("the decrypted GET response does not contain total")
	}
}

// TestEncryptMiddleware_NoEK_PlainResponse verifies that a request without x-content-ek is not encrypted
func TestEncryptMiddleware_NoEK_PlainResponse(t *testing.T) {
	r := setupRouter()

	body := `{"name":"plain","value":1}`
	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "application/json")
	// Do not set x-content-ek

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// The response should be plaintext JSON
	if w.Header().Get(constants.HeaderContentEK) != "" {
		t.Error("without ek the response should not have the x-content-ek header")
	}
	respBody := w.Body.String()
	if respBody[0] != '{' {
		t.Errorf("the response should be plaintext JSON, got: %s...", respBody[:min(50, len(respBody))])
	}
	t.Logf("plaintext response: %s", respBody)
}

// testAnyVersionUAs are User-Agent values with current, old, missing and malformed versions. Encryption does not depend
// on the client version: every one of them gets the same treatment.
var testAnyVersionUAs = []string{
	testUserAgent,
	"Version/1.8.1 Build/900 OS/ios OSVersion/18.0 Device/iPhone13,2",
	"Version/1.0.0 Build/18 OS/android",
	"Version/abc OS/ios",
	"OS/ios Device/iPhone13,2",
	"",
}

// TestEncryptMiddleware_AnyVersion_RoundTrip verifies that a request with x-content-ek is decrypted and its response
// encrypted whatever version the User-Agent claims.
func TestEncryptMiddleware_AnyVersion_RoundTrip(t *testing.T) {
	r := setupRouter()
	for _, ua := range testAnyVersionUAs {
		wire, err := commonEncrypt.HybridEncryptAES([]byte(`{"name":"any-version","value":7}`), testClientPubkey, testServerPrivKey)
		if err != nil {
			t.Fatalf("failed to encrypt the request body: %v", err)
		}
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(wire.Body.CT))
		req.Header.Set(constants.HeaderPubkey, testClientPubkey)
		req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		req.Header.Set("Content-Type", "text/plain")

		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var resp map[string]any
		if err := json.Unmarshal(decryptResponse(t, w), &resp); err != nil {
			t.Fatalf("ua=%q: json.Unmarshal failed: %v", ua, err)
		}
		if resp["code"].(float64) != 0 {
			t.Fatalf("ua=%q: expected code=0, got: %v, msg: %v", ua, resp["code"], resp["msg"])
		}
		if data := resp["data"].(map[string]any); data["name"] != "any-version" {
			t.Errorf("ua=%q: decrypted data does not match: %+v", ua, data)
		}
	}
}

// TestEncryptMiddleware_AnyVersion_PlaintextBodyRejected verifies that a client cannot skip encryption by claiming an
// old, missing or malformed version: a request with x-content-ek whose body is not ciphertext is rejected with 6409
// and never reaches the handler as plaintext.
func TestEncryptMiddleware_AnyVersion_PlaintextBodyRejected(t *testing.T) {
	r := setupRouter()
	for _, ua := range testAnyVersionUAs {
		req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"name":"plain","value":2}`))
		req.Header.Set(constants.HeaderPubkey, testClientPubkey)
		req.Header.Set(constants.HeaderContentEK, "some-ek")
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("ua=%q: json.Unmarshal failed: %v, body: %s", ua, err, w.Body.String())
		}
		if resp["code"] != float64(6409) {
			t.Errorf("ua=%q: expected code=6409, got: %v", ua, resp)
		}
	}
}

// TestSkipGzipForEncrypt_AnyVersion verifies that every request with x-content-ek gets its Accept-Encoding stripped,
// whatever version the User-Agent claims, and a request without it keeps gzip.
func TestSkipGzipForEncrypt_AnyVersion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, withEK := range []bool{true, false} {
		for _, ua := range testAnyVersionUAs {
			r := gin.New()
			r.Use(SkipGzipForEncrypt())
			r.POST("/v1/groups", func(c *gin.Context) {
				got := c.Request.Header.Get("Accept-Encoding")
				if withEK && got != "" {
					t.Errorf("ua=%q: a request with x-content-ek should have Accept-Encoding stripped, but it is still: %q", ua, got)
				}
				if !withEK && got != "gzip" {
					t.Errorf("ua=%q: a request without x-content-ek should keep Accept-Encoding=gzip, got: %q", ua, got)
				}
				c.JSON(http.StatusOK, gin.H{"code": 0})
			})

			req := httptest.NewRequest("POST", "/v1/groups", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			if withEK {
				req.Header.Set(constants.HeaderContentEK, "some-ek")
			}
			if ua != "" {
				req.Header.Set("User-Agent", ua)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("ua=%q: expected 200, got: %d", ua, w.Code)
			}
		}
	}
}

// TestEncryptMiddleware_DecryptFailure verifies that a decryption failure returns an error
func TestEncryptMiddleware_DecryptFailure(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString("invalid-ct"))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, "invalid-ek")
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// When decryption fails the writer is not replaced and the response is plaintext
	respEK := w.Header().Get(constants.HeaderContentEK)
	if respEK != "" {
		t.Error("the response should not have x-content-ek when decryption fails")
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 6409 {
		t.Errorf("expected code=6409, got: %v", resp["code"])
	}
	t.Logf("decryption failure response (plaintext): %s", w.Body.String())
}

// TestEncryptMiddleware_ErrorResponse_Encrypted verifies that error responses are encrypted too
func TestEncryptMiddleware_ErrorResponse_Encrypted(t *testing.T) {
	r := setupRouter()

	// Send an encrypted request to /test-strict with the required field name missing -> the handler returns a 6402 error
	plainJSON := `{"invalid": true}`
	wire, _ := commonEncrypt.HybridEncryptAES([]byte(plainJSON), testClientPubkey, testServerPrivKey)

	req := httptest.NewRequest("POST", "/test-strict", bytes.NewBufferString(wire.Body.CT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// The error response should be encrypted too
	plaintext := decryptResponse(t, w)
	t.Logf("error response decrypted: %s", string(plaintext))

	var resp map[string]any
	if err := json.Unmarshal(plaintext, &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 6402 {
		t.Errorf("expected code=6402, got: %v", resp["code"])
	}
}
