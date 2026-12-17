//go:build integration
// +build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/res"
	"github.com/stretchr/testify/assert"
)

// TestConcurrentCreateGroup is the concurrent group creation integration test
// Tests the scenario of creating the same group concurrently through the HTTP interface
//
// Note: this test is only for temporary local testing and is not run when packaging or in normal tests
//
// How to run:
//
//	go test -tags=integration ./test/integration/...
func TestConcurrentCreateGroup(t *testing.T) {

	// Test configuration
	baseURL := "http://localhost:9004"
	apiPath := "/v1/groups/create"

	// Headers
	userAgent := "Version/1.8.2 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 Resolution/1179*2556 Env/98 Language/zh-Hans AppName/Mosavi BuildConfig/Release TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00"
	pubkey := "c2b7f2da9787327b3d62a0da8db3496532e46a1f06df33554099e1defd5546fb"

	// Prepare the request body (using the model structs)
	params := req.PostCreateGroupParams{
		Seed:      "o4v1v0uxb9pto4pok82agky1tnebxesn3ka6wsvjqnlhxa3l7xo6bxhmm6zj0w3s",
		GenPubkey: "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		MemberGenkeyList: []req.EncryptedKey{
			{
				Pubkey:       "14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f",
				EncryptedKey: "slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA=",
			},
			{
				Pubkey:       "c2b7f2da9787327b3d62a0da8db3496532e46a1f06df33554099e1defd5546fb",
				EncryptedKey: "qhyjwROHOpZ5AG/C1q2PnJDoRUBje6vxHargtI9vwToULPjSAytkNyFIVt8BUPBUTUCPynfoHFA916EwQUi268s5Ror4z3MN7lGqjla1ZyBzQlUoAWBZBSm1VdHQl2qWcUbJUJqJGKU1d+X31WHvD1LgXkTUOLu/oCt+10q2neOnY3c=",
			},
			{
				Pubkey:       "3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0",
				EncryptedKey: "MAJdIP6+zz+4JC+y37i4Zyse/lLn03lJjm37H6Ikx5fQ8iz3IVV9NboB8OoosXbwja7EGxulQ+0wv5I3rM+N/3cqD1c76zrvfJxyOVqQgYHH2+o5tL7/9NWBXhtkbZVFL86lAjgyBliM/+qv+a22y/bp6CVgANDJjdEckiz+ZyxCZyk=",
			},
			{
				Pubkey:       "a3a1e540387ee5b90aacee83bec5eabe38a79bcee38ff1c83b1b82251afaae91",
				EncryptedKey: "slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA=",
			},
		},
		Metadata: req.GroupMetadata{
			Name:                         "Biggest group ever ☺️🙃😘🥰😍😌22222",
			Picture:                      "https://example.com/api/v1/download/3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0/da6fd9ac4a00ab7531c4088e67637b1393b3a83c70a20748cb255ee33b76f6b1/fca483a8f7c3eb0e6345f14e516782a1668615da3ab491ab4db46e6382fe8423.PNG",
			RequireReview:                false,
			EncryptedGenkeyWithClientKey: "encryptedGenkeyWithClientKeyf5687dcdd157e6382f716d84942d614dd6ce",
			MetadataEncryptPubkey:        "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		},
		EventList: []string{},
	}

	// Concurrency test
	concurrentCount := 10
	var wg sync.WaitGroup
	results := make(chan *res.Result[any], concurrentCount)

	t.Logf("Start the concurrency test: %d requests create the group at the same time", concurrentCount)
	t.Logf("API address: %s%s", baseURL, apiPath)

	// Use a channel to synchronize, so that all requests are sent almost simultaneously
	startSignal := make(chan struct{})

	// Start the concurrent requests
	for i := 0; i < concurrentCount; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()

			// Wait for the start signal
			<-startSignal

			// Call the API
			resp := callCreateGroupAPI(t, baseURL+apiPath, userAgent, pubkey, params)
			t.Logf("[Request %d] Code: %d, Msg: %s", index, resp.Code, resp.Msg)
			results <- resp
		}(i)
	}

	// Release all goroutines at the same time
	close(startSignal)

	// Wait for all requests to finish
	wg.Wait()
	close(results)

	// Count the results
	var successCount int
	var alreadyExistsCount int
	var otherErrorCount int

	for resp := range results {
		switch resp.Code {
		case 0:
			successCount++
		case 6602: // GroupAlreadyExists
			alreadyExistsCount++
		default:
			otherErrorCount++
			t.Logf("Other error: Code=%d, Msg=%s", resp.Code, resp.Msg)
		}
	}

	// Print the results
	t.Logf("\n=== Concurrency test results ===")
	t.Logf("Total requests: %d", concurrentCount)
	t.Logf("Created successfully: %d", successCount)
	t.Logf("Already exists: %d", alreadyExistsCount)
	t.Logf("Other errors: %d", otherErrorCount)

	// Assertions
	assert.Equal(t, 1, successCount, "exactly one request should create the group successfully")
	assert.Equal(t, concurrentCount-1, alreadyExistsCount, "the other requests should return the already-exists error")
	assert.Equal(t, 0, otherErrorCount, "there should be no other errors")

	t.Logf("\n✅ Concurrency test passed!")
}

// callCreateGroupAPI calls the create group API
func callCreateGroupAPI(t *testing.T, url, userAgent, pubkey string, params req.PostCreateGroupParams) *res.Result[any] {
	t.Helper()

	// Serialize the request body
	jsonData, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("serialization failed: %v", err)
	}

	// Create the request
	httpReq, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		t.Fatalf("failed to create the request: %v", err)
	}

	// Set the Headers
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", userAgent)
	httpReq.Header.Set("pubkey", pubkey)

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(httpReq)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Read the response
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read the response: %v", err)
	}

	// Parse the response
	var result res.Result[any]
	if err := json.Unmarshal(bodyBytes, &result); err != nil {
		t.Fatalf("failed to parse the response: %v, body: %s", err, string(bodyBytes))
	}

	return &result
}
