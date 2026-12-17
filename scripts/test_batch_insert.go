package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// MemberGenkey is the member key structure
type MemberGenkey struct {
	Pubkey       string `json:"pubkey"`
	EncryptedKey string `json:"encryptedKey"`
}

// Metadata is the metadata structure
type Metadata struct {
	Name                         string `json:"name"`
	Picture                      string `json:"picture"`
	RequireReview                bool   `json:"requireReview"`
	EncryptedGenkeyWithClientKey string `json:"encryptedGenkeyWithClientKey"`
	MetadataEncryptPubkey        string `json:"metadataEncryptPubkey"`
}

// CreateGroupRequest is the create group request
type CreateGroupRequest struct {
	Seed             string         `json:"seed"`
	GenPubkey        string         `json:"genPubkey"`
	MemberGenkeyList []MemberGenkey `json:"memberGenkeyList"`
	Metadata         Metadata       `json:"metadata"`
	EventList        []string       `json:"eventList"`
}

// Generate a random hex string (simulating a pubkey)
func generateRandomHex(length int) string {
	b := make([]byte, length/2)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Generate a random base64 string (simulating an encryptedKey)
func generateRandomBase64() string {
	// Simplified here: a fixed test string is used directly
	return "slPB2U8klZj0LyLmav2Iggfd+GrPMuE8Er0wQe1ssK3NGPv6Nlq9scpcCAgcCuA7xjBAyj+ewgdS21PUAcIc7AwfbcKHYaJHgzh//rb4zFKS3vVaHiabkReHIUnsOjIpfAvgwik6qYzTzFGUAES+dGxGq0uuH45n6c21dlcTO46bGbA="
}

// Generate the specified number of members
func generateMemberGenkeyList(count int) []MemberGenkey {
	members := make([]MemberGenkey, count)
	for i := 0; i < count; i++ {
		members[i] = MemberGenkey{
			Pubkey:       generateRandomHex(64), // generate a 64-character hex string (32 bytes)
			EncryptedKey: generateRandomBase64(),
		}
	}
	return members
}

// Create the test request
func createTestRequest(memberCount int) CreateGroupRequest {
	return CreateGroupRequest{
		Seed:             "pm70h9j8cyymnil9veo9pmubsdxd6b08e7o6ne5aiuuk29bj1x9c7r0trgx8wh70",
		GenPubkey:        "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		MemberGenkeyList: generateMemberGenkeyList(memberCount),
		Metadata: Metadata{
			Name:                         "Biggest group ever ",
			Picture:                      "https://example.com/api/v1/download/3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0/da6fd9ac4a00ab7531c4088e67637b1393b3a83c70a20748cb255ee33b76f6b1/fca483a8f7c3eb0e6345f14e516782a1668615da3ab491ab4db46e6382fe8423.PNG",
			RequireReview:                false,
			EncryptedGenkeyWithClientKey: "encryptedGenkeyWithClientKeyf5687dcdd157e6382f716d84942d614dd6ce",
			MetadataEncryptPubkey:        "d69cb4833843a4342bbc4060478604cdaece82903d14c1fac7fff4757219ef2c",
		},
		EventList: []string{},
	}
}

// Send the create group request
func sendCreateGroupRequest(apiURL string, pubkey string, request CreateGroupRequest) error {

	jsonData, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("failed to serialize the request: %v", err)
	}

	fmt.Printf("\nRequest body size: %d bytes (%.2f KB)\n", len(jsonData), float64(len(jsonData))/1024)

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create the request: %v", err)
	}

	// Set the request headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Version/1.8.2 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 Resolution/1179*2556 Env/98 Language/zh-Hans AppName/Mosavi BuildConfig/Release TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00")
	req.Header.Set("pubkey", pubkey)
	req.Header.Set("trace-id", fmt.Sprintf("test-%d", time.Now().UnixNano()))

	fmt.Printf("Sending request to: %s\n", apiURL)
	fmt.Printf("Pubkey: %s\n", maskKey(pubkey))

	// Send the request
	startTime := time.Now()
	client := &http.Client{
		Timeout: 30 * time.Second,
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send the request: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	duration := time.Since(startTime)

	// Read the response
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read the response: %v", err)
	}

	// Print the result: status, business code and message, body size (the body itself holds the group data)
	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	_ = json.Unmarshal(body, &result)
	fmt.Printf("\nResponse status: %d, code: %d, msg: %s, body: %d bytes\n", resp.StatusCode, result.Code, result.Msg, len(body))
	fmt.Printf("Execution time: %v\n", duration)

	if resp.StatusCode != 200 {
		return fmt.Errorf("request failed, status code: %d", resp.StatusCode)
	}

	return nil
}

func main() {
	fmt.Println(strings.Repeat("=", 80))
	fmt.Println("Batch insert performance test script")
	fmt.Println(strings.Repeat("=", 80))

	// Configuration parameters
	const (
		apiURL      = "http://localhost:9004/v1/groups/create"                           // API address
		testPubkey  = "3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0" // pubkey used for testing
		memberCount = 500                                                                // number of members to test
	)

	fmt.Printf("\nTest configuration:\n")
	fmt.Printf("  - API URL: %s\n", apiURL)
	fmt.Printf("  - Number of members: %d\n", memberCount)
	fmt.Printf("  - Batch size: 100 per batch (uniform chunking)\n")
	fmt.Printf("  - Expected batches: %d\n", (memberCount+99)/100)
	fmt.Printf("  - Execution: serial (inside the transaction)\n\n")

	// Generate the test request
	fmt.Println("Generating test data...")
	request := createTestRequest(memberCount)
	fmt.Printf("Test data for %d members generated\n", len(request.MemberGenkeyList))

	// Optional: print a sample of the first 3 members
	fmt.Println("\nMember sample (first 3):")
	for i := 0; i < 3 && i < len(request.MemberGenkeyList); i++ {
		fmt.Printf("  [%d] Pubkey: %s\n", i+1, maskKey(request.MemberGenkeyList[i].Pubkey))
	}

	// Send the request
	fmt.Println("\n" + strings.Repeat("=", 80))
	if err := sendCreateGroupRequest(apiURL, testPubkey, request); err != nil {
		fmt.Printf("\nTest failed: %v\n", err)
		return
	}

	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Println("Test finished!")
	fmt.Println(strings.Repeat("=", 80))
}

// maskKey keeps the first 4 and last 4 characters of a public key
func maskKey(s string) string {
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}
