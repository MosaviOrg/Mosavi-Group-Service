//go:build integration

// These tests need env.toml and a running Redis; run them with -tags integration.
package test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/google/uuid"
)

// TestRedisStats tests the Redis connection and views the statistics
// Run command: go test -v -tags integration ./test -run TestRedisStats
func TestRedisStats(t *testing.T) {
	// 0. Switch to the project root directory (the directory containing env.toml)
	// Get the current working directory
	currentDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("❌ failed to get the current directory: %v", err)
	}

	// If currently in the test directory, switch to the parent directory
	if filepath.Base(currentDir) == "test" {
		projectRoot := filepath.Dir(currentDir)
		if err := os.Chdir(projectRoot); err != nil {
			t.Fatalf("❌ failed to switch to the project root directory: %v", err)
		}
		log.Infof("📁 Switched to the project root directory: %s", projectRoot)

		// Restore the original directory after the test
		defer func() {
			_ = os.Chdir(currentDir)
		}()
	}

	// 1. Load the environment configuration
	log.Infof("🚀 Start loading the environment configuration...")
	env := model.NewEnv()
	log.Infof("✅ Environment configuration loaded")

	// 2. Connect to Redis
	log.Infof("🔌 Connect to Redis: %s:%d (DB: %d)", env.RedisConfig.Host, env.RedisConfig.Port, env.RedisConfig.DB)
	redisClient := infra.NewRedis(env)

	// 3. Test the connection
	pong, err := redisClient.Client.Ping().Result()
	if err != nil {
		t.Fatalf("❌ Redis connection failed: %v", err)
	}
	log.Infof("✅ Redis connected: %s", pong)

	// 4. Get the Redis information
	log.Infof("\n" + strings.Repeat("=", 80))
	log.Infof("📊 Redis statistics")
	log.Infof(strings.Repeat("=", 80))

	// 4.1 Get the memory usage information
	memoryInfo, err := redisClient.Client.Info("memory").Result()
	if err != nil {
		t.Fatalf("❌ failed to get the memory information: %v", err)
	}
	log.Infof("\n📦 Memory usage information:")
	log.Infof(strings.Repeat("-", 80))
	parseAndPrintInfo(memoryInfo, []string{
		"used_memory_human",       // used memory (human readable)
		"used_memory_rss_human",   // RSS memory (human readable)
		"used_memory_peak_human",  // peak memory (human readable)
		"used_memory_dataset",     // dataset memory
		"used_memory_overhead",    // overhead memory
		"mem_fragmentation_ratio", // memory fragmentation ratio
		"maxmemory_human",         // maximum memory limit
		"maxmemory_policy",        // memory eviction policy
	})

	// 4.2 Get the keyspace statistics
	keyspaceInfo, err := redisClient.Client.Info("keyspace").Result()
	if err != nil {
		t.Fatalf("❌ failed to get the keyspace information: %v", err)
	}
	log.Infof("\n🔑 Keyspace statistics:")
	log.Infof(strings.Repeat("-", 80))
	parseAndPrintInfo(keyspaceInfo, nil) // print all keyspace information

	// 4.3 Get the server information
	serverInfo, err := redisClient.Client.Info("server").Result()
	if err != nil {
		t.Fatalf("❌ failed to get the server information: %v", err)
	}
	log.Infof("\n🖥️  Server information:")
	log.Infof(strings.Repeat("-", 80))
	parseAndPrintInfo(serverInfo, []string{
		"redis_version",  // Redis version
		"redis_mode",     // run mode
		"os",             // operating system
		"uptime_in_days", // uptime in days
		"tcp_port",       // TCP port
	})

	// 4.4 Get the client connection information
	clientsInfo, err := redisClient.Client.Info("clients").Result()
	if err != nil {
		t.Fatalf("❌ failed to get the client information: %v", err)
	}
	log.Infof("\n👥 Client connection information:")
	log.Infof(strings.Repeat("-", 80))
	parseAndPrintInfo(clientsInfo, []string{
		"connected_clients", // number of connected clients
		"blocked_clients",   // number of blocked clients
		"maxclients",        // maximum number of clients
	})

	// 4.5 Get the statistics
	statsInfo, err := redisClient.Client.Info("stats").Result()
	if err != nil {
		t.Fatalf("❌ failed to get the statistics: %v", err)
	}
	log.Infof("\n📈 Command statistics:")
	log.Infof(strings.Repeat("-", 80))
	parseAndPrintInfo(statsInfo, []string{
		"total_commands_processed",   // total number of commands processed
		"total_connections_received", // total number of connections received
		"instantaneous_ops_per_sec",  // current operations per second
		"keyspace_hits",              // keyspace hits
		"keyspace_misses",            // keyspace misses
		"evicted_keys",               // number of evicted keys
		"expired_keys",               // number of expired keys
	})

	// 5. Calculate the cache hit rate
	hits, _ := extractValue(statsInfo, "keyspace_hits")
	misses, _ := extractValue(statsInfo, "keyspace_misses")
	if hits > 0 || misses > 0 {
		hitRate := float64(hits) / float64(hits+misses) * 100
		log.Infof("\n💯 Cache hit rate: %.2f%% (hits: %d, misses: %d)", hitRate, hits, misses)
	}

	// 6. Get the number of keys in the current database (more precise)
	dbSize, err := redisClient.Client.DBSize().Result()
	if err != nil {
		t.Fatalf("❌ failed to get the database size: %v", err)
	}
	log.Infof("\n🗄️  Total keys in the current database (DB %d): %d", env.RedisConfig.DB, dbSize)

	// 7. Statistics by key prefix (if there is data)
	if dbSize > 0 {
		log.Infof("\n🏷️  Statistics by key prefix:")
		log.Infof(strings.Repeat("-", 80))
		countKeysByPrefix(t, redisClient)
	}

	log.Infof("\n" + strings.Repeat("=", 80))
	log.Infof("✅ Redis statistics retrieved")
	log.Infof(strings.Repeat("=", 80) + "\n")
}

// parseAndPrintInfo parses and prints the output of the Redis INFO command
func parseAndPrintInfo(info string, filters []string) {
	lines := splitLines(info)
	filterMap := make(map[string]bool)

	for _, line := range lines {
		line = trimSpace(line)
		if line == "" || startsWith(line, "#") {
			continue
		}

		parts := splitByColon(line)
		if len(parts) != 2 {
			continue
		}

		key := trimSpace(parts[0])
		value := trimSpace(parts[1])

		// If a filter is specified, print only the keys in the filter
		if filters != nil && !filterMap[key] {
			continue
		}

		log.Infof("  %s: %s", key, value)
	}
}

// extractValue extracts a numeric value from the INFO output
func extractValue(info string, key string) (int64, bool) {
	lines := splitLines(info)
	for _, line := range lines {
		line = trimSpace(line)
		if startsWith(line, key+":") {
			parts := splitByColon(line)
			if len(parts) == 2 {
				var value int64
				_, _ = fmt.Sscanf(parts[1], "%d", &value)
				return value, true
			}
		}
	}
	return 0, false
}

// countKeysByPrefix counts the keys by key prefix
func countKeysByPrefix(t *testing.T, redisClient *infra.Redis) {
	// Define the common key prefixes
	prefixes := []string{
		"genkey:snapshot:", // Genkey snapshot
		"lock:",            // distributed lock
	}

	prefixCounts := make(map[string]int64)
	var otherCount int64

	// Use SCAN to iterate over all keys
	cursor := uint64(0)
	for {
		keys, nextCursor, err := redisClient.Client.Scan(cursor, "*", 100).Result()
		if err != nil {
			t.Logf("⚠️  failed to scan keys: %v", err)
			break
		}

		for _, key := range keys {
			matched := false
			for _, prefix := range prefixes {
				if startsWith(key, prefix) {
					prefixCounts[prefix]++
					matched = true
					break
				}
			}
			if !matched {
				otherCount++
			}
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	// Print the statistics result
	for _, prefix := range prefixes {
		count := prefixCounts[prefix]
		if count > 0 {
			log.Infof("  %s: %d", prefix, count)
		}
	}
	if otherCount > 0 {
		log.Infof("  others: %d", otherCount)
	}
}

// Helper function: string splitting
func splitLines(s string) []string {
	result := []string{}
	current := ""
	for _, c := range s {
		if c == '\n' || c == '\r' {
			if current != "" {
				result = append(result, current)
				current = ""
			}
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

func splitByColon(s string) []string {
	result := []string{}
	current := ""
	for _, c := range s {
		if c == ':' {
			result = append(result, current)
			current = ""
		} else {
			current += string(c)
		}
	}
	result = append(result, current)
	return result
}

func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func startsWith(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// MemberItem is the member data structure
type MemberItem struct {
	GroupID   string `json:"groupId"`
	Action    string `json:"action"`
	SortID    int    `json:"sortId"`
	MemberVer int    `json:"memberVer"`
	Pubkey    string `json:"pubkey"`
}

// TestRedisSpaceComparison tests the comparison of Redis space usage
// Inserts x records each time and prints the current used_memory of Redis
// Run command: go test -v ./test -run TestRedisSpaceComparison
func TestRedisSpaceComparison(t *testing.T) {
	// 0. Switch to the project root directory
	currentDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("❌ failed to get the current directory: %v", err)
	}
	if filepath.Base(currentDir) == "test" {
		projectRoot := filepath.Dir(currentDir)
		if err := os.Chdir(projectRoot); err != nil {
			t.Fatalf("❌ failed to switch to the project root directory: %v", err)
		}
		defer func() {
			_ = os.Chdir(currentDir)
		}()
	}

	// 1. Load the environment configuration
	log.Infof("🚀 Start loading the environment configuration...")
	env := model.NewEnv()
	log.Infof("✅ Environment configuration loaded")

	// 2. Connect to Redis
	log.Infof("🔌 Connect to Redis: %s:%d (DB: %d)", env.RedisConfig.Host, env.RedisConfig.Port, env.RedisConfig.DB)
	redisClient := infra.NewRedis(env)

	// 3. Test the connection
	pong, err := redisClient.Client.Ping().Result()
	if err != nil {
		t.Fatalf("❌ Redis connection failed: %v", err)
	}
	log.Infof("✅ Redis connected: %s", pong)

	// 4. Clear all keys with the test data prefix (to avoid affecting the test)
	log.Infof("\n🧹 Cleaning up the previous test data...")
	cleanupTestData(redisClient)

	// 5. Amount of data inserted each time
	batchSize := 100  // can be changed to the number you want
	totalRounds := 10 // total number of insert rounds

	log.Infof("\n📊 Start the test - inserting %d records each time\n", batchSize)

	// 6. Get the initial memory
	previousMemory := getRedisMemoryUsage(redisClient)
	log.Infof("Initial state - used_memory: %d bytes (%s)\n", previousMemory, formatBytes(previousMemory))

	// 7. Insert data in a loop and print the memory usage and the increment
	for i := 1; i <= totalRounds; i++ {
		// Insert data
		insertTestData(redisClient, batchSize)

		// Get the current used_memory
		currentMemory := getRedisMemoryUsage(redisClient)

		// Calculate the increment
		memoryDiff := currentMemory - previousMemory

		log.Infof("Round %d - after inserting %d, used_memory: %d bytes (%s), increment: %d bytes (%s)",
			i, batchSize, currentMemory, formatBytes(currentMemory), memoryDiff, formatBytes(memoryDiff))

		// Update the previous value
		previousMemory = currentMemory
	}

	// 7. Clean up the test data
	//log.Infof("\n🧹 Cleaning up the test data...")
	//cleanupTestData(redisClient)
	//log.Infof("✅ Test finished\n")
}

// insertTestData inserts test data into Redis and returns the key name
func insertTestData(redisClient *infra.Redis, count int) string {
	// Generate the test data
	memberList := generateTestMembers(count)

	// Serialize the data to JSON
	data := map[string]interface{}{
		"memberList": memberList,
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		log.Errorf("❌ failed to serialize the data: %v", err)
		return ""
	}

	// Insert into Redis (using a test-specific key prefix)
	key := fmt.Sprintf("%s:%d", constants.RedisGenkeySnapshotPrefix+uuid.New().String(), count)
	if err := redisClient.Client.Set(key, string(jsonData), 0).Err(); err != nil {
		log.Errorf("❌ failed to insert the data: %v", err)
		return ""
	}

	return key
}

// generateTestMembers generates member data for testing
func generateTestMembers(count int) []MemberItem {
	members := make([]MemberItem, count)

	// Base template data
	templates := []MemberItem{
		{
			GroupID:   "8635392527527e711ca88954ef1543223763d45e5f4f1cecd30c3711f72fc854",
			Action:    "join",
			SortID:    1,
			MemberVer: 2,
			Pubkey:    "14d0b912a897cf015b02fe6c3c3d76355e7bf0299e2f98478fd806ec24b98b6f",
		},
		{
			GroupID:   "8635392527527e711ca88954ef1543223763d45e5f4f1cecd30c3711f72fc854",
			Action:    "join",
			SortID:    1,
			MemberVer: 2,
			Pubkey:    "3a804d0eb638f175b14c2f066bf6aa554fb2f36468c9ab71da05d0ad81edc2e0",
		},
		{
			GroupID:   "8635392527527e711ca88954ef1543223763d45e5f4f1cecd30c3711f72fc854",
			Action:    "left",
			SortID:    2,
			MemberVer: 2,
			Pubkey:    "a3a1e540387ee5b90aacee83bec5eabe38a79bcee38ff1c83b1b82251afaae91",
		},
	}

	// Generate the specified amount of data
	for i := 0; i < count; i++ {
		// Reuse the template data in a loop
		template := templates[i%len(templates)]

		// Generate a unique pubkey (adding an index to the original)
		uniquePubkey := fmt.Sprintf("%s%08x", template.Pubkey[:56], i)

		members[i] = MemberItem{
			GroupID:   template.GroupID,
			Action:    template.Action,
			SortID:    template.SortID + (i / len(templates)),
			MemberVer: template.MemberVer + (i / 1000),
			Pubkey:    uniquePubkey,
		}
	}

	return members
}

// getRedisMemoryUsage gets the Redis memory usage (human readable format)
func getRedisMemoryUsage(redisClient *infra.Redis) int64 {
	info, err := redisClient.Client.Info("memory").Result()
	if err != nil {
		return 0
	}

	lines := splitLines(info)
	for _, line := range lines {
		line = trimSpace(line)
		if startsWith(line, "used_memory:") {
			parts := splitByColon(line)
			if len(parts) == 2 {
				var value int64
				_, _ = fmt.Sscanf(parts[1], "%d", &value)
				return value
			}
		}
	}
	return 0
}

// getRedisKeyCount gets the total number of Redis keys
func getRedisKeyCount(redisClient *infra.Redis) int64 {
	count, err := redisClient.Client.DBSize().Result()
	if err != nil {
		return 0
	}
	return count
}

// cleanupTestData cleans up the test data
func cleanupTestData(redisClient *infra.Redis) {
	cursor := uint64(0)
	deletedCount := 0

	for {
		keys, nextCursor, err := redisClient.Client.Scan(cursor, "test:member_data:*", 100).Result()
		if err != nil {
			log.Errorf("⚠️  failed to scan the test data: %v", err)
			break
		}

		if len(keys) > 0 {
			if err := redisClient.Client.Del(keys...).Err(); err != nil {
				log.Errorf("⚠️  failed to delete the test data: %v", err)
			} else {
				deletedCount += len(keys)
			}
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	if deletedCount > 0 {
		log.Infof("  cleaned up %d test keys", deletedCount)
	}
}

// formatBytes formats a number of bytes into a human readable format
func formatBytes(bytes int64) string {
	if bytes < 0 {
		return fmt.Sprintf("-%s", formatBytes(-bytes))
	}

	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}

	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}

	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.2f %s", float64(bytes)/float64(div), units[exp])
}

// TestRedisCleanup cleans up the Redis test data
// Run command: go test -v ./test -run TestRedisCleanup
func TestRedisCleanup(t *testing.T) {
	// 0. Switch to the project root directory
	currentDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("❌ failed to get the current directory: %v", err)
	}
	if filepath.Base(currentDir) == "test" {
		projectRoot := filepath.Dir(currentDir)
		if err := os.Chdir(projectRoot); err != nil {
			t.Fatalf("❌ failed to switch to the project root directory: %v", err)
		}
		defer func() {
			_ = os.Chdir(currentDir)
		}()
	}

	// 1. Load the environment configuration
	log.Infof("🚀 Start loading the environment configuration...")
	env := model.NewEnv()
	log.Infof("✅ Environment configuration loaded")

	// 2. Connect to Redis
	log.Infof("🔌 Connect to Redis: %s:%d (DB: %d)", env.RedisConfig.Host, env.RedisConfig.Port, env.RedisConfig.DB)
	redisClient := infra.NewRedis(env)

	// 3. Test the connection
	pong, err := redisClient.Client.Ping().Result()
	if err != nil {
		t.Fatalf("❌ Redis connection failed: %v", err)
	}
	log.Infof("✅ Redis connected: %s", pong)

	log.Infof("\n" + strings.Repeat("=", 80))
	log.Infof("🧹 Clean up the Redis test data")
	log.Infof(strings.Repeat("=", 80))

	// 4. Get the state before cleanup
	beforeMemory := getRedisMemoryUsage(redisClient)
	beforeKeys := getRedisKeyCount(redisClient)
	log.Infof("\n📍 State before cleanup:")
	log.Infof("  Memory usage: %d bytes (%s)", beforeMemory, formatBytes(beforeMemory))
	log.Infof("  Total keys: %d", beforeKeys)

	// 5. Clean up the test data
	log.Infof("\n⏳ Cleaning up the test data...")
	cleanupTestData(redisClient)

	// 6. Get the state after cleanup
	afterMemory := getRedisMemoryUsage(redisClient)
	afterKeys := getRedisKeyCount(redisClient)
	log.Infof("\n📍 State after cleanup:")
	log.Infof("  Memory usage: %d bytes (%s)", afterMemory, formatBytes(afterMemory))
	log.Infof("  Total keys: %d", afterKeys)

	// 7. Calculate the space released
	memoryFreed := beforeMemory - afterMemory
	keysFreed := beforeKeys - afterKeys
	log.Infof("\n💾 Released:")
	log.Infof("  Memory: %d bytes (%s)", memoryFreed, formatBytes(memoryFreed))
	log.Infof("  Keys: %d", keysFreed)

	log.Infof("\n" + strings.Repeat("=", 80))
	log.Infof("✅ Cleanup finished")
	log.Infof(strings.Repeat("=", 80) + "\n")
}
