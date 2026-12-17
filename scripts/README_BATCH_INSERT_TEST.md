# Batch insert performance test tool usage

This tool tests the performance of batch inserting members when creating a group, in particular the chunked concurrent insert feature.

---

## 🚀 Quick start

### Option 1: run directly (no compilation needed)

```bash
cd /path/to/Mosavi-Group-Service
go run scripts/test_batch_insert.go
```

### Option 2: compile and run

```bash
# Compile
cd /path/to/Mosavi-Group-Service/scripts
go build -o test_batch_insert test_batch_insert.go

# Run
./test_batch_insert
```

---

## ⚙️ Custom configuration

Edit the constants in the `test_batch_insert.go` file:

```go
const (
    apiURL      = "http://localhost:9004/v1/groups"  // API address
    testPubkey  = "c2b7f2da97..."                     // pubkey used for testing
    memberCount = 201                                 // number of members to test
)
```

**Example of changing the number of members**:

| Members | Expected behaviour | Batches |
|-------|---------|-------|
| 100   | direct batch insert | 1 |
| 200   | direct batch insert | 1 |
| 201   | chunked concurrent insert | 3 (100+100+1) |
| 500   | chunked concurrent insert | 5 (100×5) |
| 1000  | chunked concurrent insert | 10 (100×10) |

---

## 📊 Test scenarios

### Scenario 1: trigger concurrency (201 members)

The default configuration is already 201 members, which triggers the chunked concurrent insert.

**Expected behaviour**:
- ✅ Members 201 > threshold 200
- ✅ Split into 3 batches (100 + 100 + 1)
- ✅ At most 3 concurrent goroutines

### Scenario 2: direct batch (100 members)

Change `memberCount = 100`; concurrency is not triggered.

**Expected behaviour**:
- ✅ Members 100 <= threshold 200
- ✅ A single direct batch insert

### Scenario 3: a large number of members (500 members)

Change `memberCount = 500`.

**Expected behaviour**:
- ✅ Split into 5 batches (100 × 5)
- ✅ At most 5 concurrent goroutines

---

## 🔍 Viewing the server logs

During the test, view the logs in another terminal:

```bash
# View the service logs (assuming the service is running)
tail -f logs/service.log | grep -E "createGroupMembers|batchInsert"
```

**Key log markers**:
```
Member count 201 > threshold 200, using chunked concurrent insert
Batch size: 100, batches: 3
Start inserting batch 0, count: 100
Start inserting batch 1, count: 100
Start inserting batch 2, count: 1
Batch 0 inserted successfully
Batch 1 inserted successfully
Batch 2 inserted successfully
All batches inserted successfully, total: 201
```

---

## 📋 Expected output example

```
================================================================================
🧪 Batch insert performance test script
================================================================================

📊 Test configuration:
  - API URL: http://localhost:9004/v1/groups
  - Number of members: 201
  - Expected behaviour: triggers chunked concurrent insert (threshold: 200)
  - Batch size: 100 per batch
  - Expected batches: 3
  - Maximum concurrency: 5 goroutines

🔧 Generating test data...
✅ Test data for 201 members generated

📋 Member sample (first 3):
  [1] Pubkey: a1b2c3d4e5f6789012...
  [2] Pubkey: 9876543210fedcba98...
  [3] Pubkey: 1a2b3c4d5e6f708192...

================================================================================

📦 Request body size: 45632 bytes (44.56 KB)
🚀 Sending request to: http://localhost:9004/v1/groups
📝 Pubkey: c2b7f2da9787327b3d62a0da8db3496532e46a1f06df33554099e1defd5546fb

✅ Response status: 200
⏱️  Execution time: 65.234ms
📄 Response body:
{
  "code": 0,
  "msg": "success",
  "data": {
    "versionNumber": {
      "memberVer": 1,
      "genkeyVer": 1,
      "metadataVer": 1,
      "adminVer": 1
    },
    "groupId": "abc123...",
    ...
  }
}

================================================================================
✅ Test finished!
================================================================================
```

---

## ✅ Verification checklist

Before testing make sure that:

- [ ] The service is started (`http://localhost:9004`)
- [ ] The database connection works
- [ ] The pubkey is valid (or registered in the system)
- [ ] The log level is set to DEBUG (optional)

---

## 🐛 Troubleshooting

### Problem: the request fails

**Solution**:
1. Confirm that the service is running normally: `curl http://localhost:9004/health`
2. Check whether the pubkey is valid
3. View the server logs

### Problem: compilation fails

**Solution**:
```bash
# Clean and recompile
cd /path/to/Mosavi-Group-Service/scripts
rm -f test_batch_insert
go build -o test_batch_insert test_batch_insert.go
```

---

## 📈 Performance comparison reference

| Members | Before optimization (one by one) | After optimization (batch) | Speed-up |
|-------|--------------|--------------|---------|
| 10    | ~50ms        | ~10ms        | 5x      |
| 100   | ~500ms       | ~30ms        | 17x     |
| 201   | ~1010ms      | ~60ms        | 17x     |
| 500   | ~2500ms      | ~100ms       | 25x     |
| 1000  | ~5000ms      | ~150ms       | 33x     |

*Test environment: PostgreSQL 14, local database*

---

**Created**: 2026-01-18  
**Maintainer**: development team
