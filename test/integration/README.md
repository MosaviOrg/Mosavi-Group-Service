# Integration test guide

## 📋 Description

This directory contains integration tests that need a real running service.

**Characteristics**:
- `group_concurrent_test.go` depends on a locally running service (localhost:9004) with a real database and Redis
- `group_push_notification_test.go` needs no external service (it uses a local `httptest` server as the push server)
- Marked with the `integration` build tag
- Not run by a plain `go test ./...`

---

## 🚀 Running the integration tests

### Method 1: use the build tag (recommended)

```bash
# Run all integration tests
go test -tags=integration ./test/integration/...

# Run a specific test
go test -tags=integration ./test/integration/... -run TestConcurrentCreateGroup

# Show verbose output
go test -tags=integration -v ./test/integration/...
```

### Method 2: environment variable guard (optional pattern for new tests)

The current tests do not read `RUN_INTEGRATION_TESTS`; new tests may check it as an extra guard (see the template below):

```bash
RUN_INTEGRATION_TESTS=1 go test -tags=integration ./test/integration/...
```

---

## ⚙️ Prerequisites

### 1. Start the local service

```bash
# Start the service in the project root directory
go run .
```

The service should run at `http://localhost:9004`

### 2. Make sure the database and Redis are available

Check the `env.toml` configuration:

```toml
[dbConfig]
Host = "localhost"
Port = "5432"
Database = "your_db_name"
Schema = "mosavi_group"

[redisConfig]
Host = "localhost"
Port = 6379
DB = 0
```

See `env.toml.sample` in the project root for all keys.

---

## 📝 Test list

### 1. TestConcurrentCreateGroup

**What it tests**: concurrent group creation

**Verification points**:
- 10 concurrent requests create the same group
- Only 1 request succeeds
- The other 9 return `GroupAlreadyExists` (6602)

**Expected result**:
```
Created successfully: 1
Already exists: 9
Other errors: 0
```

### 2. TestPushGroupMessage_* (group_push_notification_test.go)

**What it tests**: the push server client used for group owner transfer notifications

**Verification points**:
- the request body fields sent to `PushServer.BaseUrl + PushServer.PushGroupMessage`
- an HTTP 500 from the push server is returned as an error
- an empty push server configuration is returned as an error
- all 4 transfer notification keys can be sent

---

## 🔧 Adding a new integration test

When creating a new integration test file, remember to add the build tag:

```go
//go:build integration
// +build integration

package integration

import (
    "os"
    "testing"
)

func TestYourIntegration(t *testing.T) {
    // Optional: check the environment variable
    if os.Getenv("RUN_INTEGRATION_TESTS") == "" {
        t.Skip("Skipping the integration test: RUN_INTEGRATION_TESTS=1 must be set")
    }

    // Your test code...
}
```

---

## ⚠️ Notes

1. **Do not run in CI/CD** (unless a test environment is configured)
   - A plain `go test ./...` does not run these tests
   - `-tags=integration` must be specified explicitly

2. **Data isolation**
   - Integration tests may modify the database
   - A dedicated test database is recommended
   - Clean up the data after testing

3. **Concurrency safety**
   - Concurrent tests may affect each other
   - Use different test data (such as different seeds)

---

## 📊 VS Code configuration

Add this to `.vscode/settings.json`:

```json
{
  "go.testTags": "integration",
  "go.testEnvVars": {
    "RUN_INTEGRATION_TESTS": "1"
  }
}
```

This way integration tests can be run directly in VS Code.

---

## 🎯 Best practices

### ✅ Recommended

- Isolate integration tests with a build tag
- State the prerequisites in the test comments
- Provide clear run documentation

### ❌ Avoid

- Do not depend on external services in unit tests
- Do not use hard-coded test data in integration tests (it may conflict)
- Do not run integration tests on a production database

---

**Last updated**: 2024-02-07
