# Data sync APIs - complete documentation

> **Version**: v1.0  
> **Last updated**: 2026-02-02  
> **Status**: ✅ production ready

---

## 📋 Table of contents

- [Overview](#overview)
- [Common design](#common-design)
- [GetGenkeyList - key list](#getgenkeylist---key-list)
- [GetGroupMemberList - member list](#getgroupmemberlist---member-list)
- [GetMetadataList - metadata list](#getmetadatalist---metadata-list)
- [Best practices](#best-practices)

---

## Overview

The three data sync APIs provide a unified paged query and incremental update mechanism that lets clients synchronize group data efficiently.

### Core features

| Feature | Description |
|-----|------|
| 🔄 **Paging** | Redis batch snapshot, supports resuming from a breakpoint |
| 📊 **Incremental update** | Differential sync based on version ranges |
| 💾 **Smart batching** | Small groups are merged, large groups are paged |
| ⚡ **High performance** | Batch queries, fewer database accesses |
| 🎯 **Stable ordering** | Three levels of sorting guarantee paging consistency |

### API overview

| API | Purpose | Data source | Special logic |
|-----|------|--------|---------|
| **GetGenkeyList** | Group encryption keys | `group_gen_keys` | Version range query |
| **GetGroupMemberList** | Group member changes | `group_members` | Supports joining and leaving multiple times |
| **GetMetadataList** | Group metadata | `group_metadata_history` | left_info parsing |

---

## Common design

### 1. Request format

All three APIs use the same request format:

```json
{
  "requestId": "xxx-aaa-yyy",
  "index": "1",
  "groupList": [
    {
      "groupId": "group_A",
      "versionNumber": {
        "memberVer": 5,
        "genkeyVer": 3,
        "metadataVer": 2
      }
    }
  ]
}
```

**Parameters**:
- `requestId` (required): unique identifier of the request, used for the Redis snapshot cache
- `index` (optional): paging index; empty in the first request, afterwards the index returned by the previous response
- `groupList` (required for first request): the groups known to the client and their version information

### 2. Response format

```json
{
  "code": 0,
  "msg": "success",
  "data": {
    "index": "1",  // index of the next page, null means there is no more data
    "genkeyList": [...],      // GetGenkeyList
    "memberList": [...],      // GetGroupMemberList
    "metadataList": [...]     // GetMetadataList
  }
}
```

### 3. Data flow

```
Client request
    │
    ├─── First request (index = null)
    │    ├─ findNewGroupIDs - find new groups
    │    ├─ buildVersionRanges - build the version ranges
    │    ├─ createAndCacheIncrementalBatches - create the batch snapshot
    │    └─ executeBatchQuery - query the first batch of data
    │
    └─── Paging request (index = "1")
         ├─ Get*Batches - get the snapshot from Redis
         ├─ Verify - the public key matches, the index is valid
         ├─ Extend*BatchesTTL - extend the TTL asynchronously
         └─ executeBatchQuery - query the next batch of data
```

### 4. Redis snapshot design

**Key format**:
- `genkey_snapshot:{requestID}`
- `member_snapshot:{requestID}`
- `metadata_snapshot:{requestID}`

**TTL**: 5 minutes

**Structure**:
```go
type BatchesSnapshot struct {
    Pubkey     string      // user public key
    RequestID  string      // request ID
    Batches    []BatchInfo // batch information
    TotalCount int         // total amount of data
    Timestamp  int64       // creation time
}

type BatchInfo struct {
    BatchIndex     int
    BatchType      string  // "small" / "large"
    GroupIDs       []string
    EstimatedCount int
    VersionRanges  map[string]VersionRange
}
```

### 5. Batch allocation strategy

```go
const (
    MinBatchSize = 200  // minimum batch size
    MaxBatchSize = 500  // maximum batch size
)

// small batch: several groups merged
if estimatedCount < MaxBatchSize {
    batches = append(batches, BatchInfo{
        BatchType: "small",
        GroupIDs:  [groupA, groupB, groupC],
    })
}

// large batch: a single group, paged
if estimatedCount >= MaxBatchSize {
    for offset := 0; offset < estimatedCount; offset += MaxBatchSize {
        batches = append(batches, BatchInfo{
            BatchType:  "large",
            GroupIDs:   [groupA],
            PageOffset: offset,
            PageSize:   MaxBatchSize,
        })
    }
}
```

### 6. Three levels of sorting

To keep the order of paged results stable:

#### Level 1: ordering in the SQL query
```sql
ORDER BY action, sort_id, pubkey
```

#### Level 2: ordering in the repo layer
```go
// the BatchGet* methods sort by groupID
sort.Strings(groupIDs)
for _, groupID := range groupIDs {
    // process in a fixed order
}
```

#### Level 3: ordering in the service layer
```go
// final sort in convertTo*Items
sort.Slice(items, func(i, j int) bool {
    if items[i].Action != items[j].Action {
        return items[i].Action < items[j].Action
    }
    if items[i].SortID != items[j].SortID {
        return items[i].SortID < items[j].SortID
    }
    return items[i].Pubkey < items[j].Pubkey
})
```

---

## GetGenkeyList - key list

### API endpoint

```
POST /v1/groups/genkey/list?requestId={requestId}
```

### Description

Queries the encryption key list of the groups; supports incremental updates based on version ranges.

### Core SQL

```sql
SELECT gk.*, gm.encrypt_pubkey
FROM group_gen_keys gk
LEFT JOIN group_members gm 
  ON gk.group_id = gm.group_id 
  AND gk.member_pubkey = gm.member_pubkey
WHERE gk.member_pubkey = ?
  AND (gk.group_id, gk.ver) IN (
    SELECT group_id, ver FROM group_gen_keys
    WHERE group_id = ? AND ver > ? AND ver <= ?
  )
ORDER BY gk.group_id, gk.ver
```

### Response example

```json
{
  "code": 0,
  "data": {
    "index": null,
    "genkeyList": [
      {
        "groupId": "group_A",
        "encryptedKey": "slPB2U8klZj0...",
        "sortId": 1,
        "ver": 1,
        "encryptPubkey": "pubkey..."
      }
    ]
  }
}
```

### Special handling

- **Version range**: queries the keys in the range `fromVer < ver <= toVer`
- **Encryption public key**: joins the `group_members` table to get `encrypt_pubkey`
- **Batch allocation**: supports paged queries for large groups

---

## GetGroupMemberList - member list

### API endpoint

```
POST /v1/groups/member/list?requestId={requestId}
```

### Description

Queries the list of group member changes; supports users joining and leaving a group multiple times.

### Special optimizations

#### Batch prefetch of the disband state (performance optimization)

**Optimization strategy**:

The disband state of all groups is prefetched in batch at the `BatchGetMemberChangesByVersionRanges` level, to avoid repeated queries per group.

```go
// 1. prefetch the disband state in batch (one query for all groups)
disbandedGroups := SELECT * FROM groups 
                   WHERE group_id IN (groupIDs) AND disbanded = true

// 2. iterate over the groups
for groupID in groupIDs {
    if isDisbanded {
        // the group is disbanded: return the leave record of the user directly
        return [{
            action: "DELETE",
            memberPubkey: userPubkey,
            latestVer: group.memberVer,     // version at the time of the disband
            sortID: group.updatedAt         // disband time
        }]
        // skip the complex member change query
    }
    
    // the group is not disbanded: query the member changes normally
    return GetMemberChangesByVersionRange(...)
}
```

**Effect**:
- ✅ **Batch query**: N separate queries become 1 batch query
- ✅ **Early return**: disbanded groups skip the complex CTE SQL query
- ✅ **Performance**: far fewer database round trips and lower query complexity

**Example scenario**:
```
A user is in 100 groups, 10 of which are disbanded:
- Before: 100 separate queries (one per group)
- After: 1 batch query + 90 normal queries
- Gain: 10 complex SQL queries fewer
```

#### Check first whether the user has left (single-group case)

**Check first whether the user has left**:

When querying a single group, the `v_user_left_groups` view is used first to check whether the current user has left the group.

```go
// check whether the user has left the group
if userInLeftGroups {
    // return the leave record of the user directly (with the version number at the time of leaving)
    return [{
        action: "DELETE",
        memberPubkey: userPubkey,
        latestVer: leftVer,              // version at the time of leaving
        sortID: leftAt                   // leave time
    }]
}

// the user is still in the group: query all member changes normally
```

**Scenarios covered**:
1. ✅ The user quits voluntarily (`QuitMember`)
2. ✅ The user is removed (`RemoveMember`)
3. ✅ The group is disbanded (`DisbandGroup` - if `left_ver` of the members has been set)

### Core SQL

The query is based on a complex state computation:

```sql
WITH src AS (
    SELECT group_id, member_pubkey, join_ver, left_ver, 
           alias, inserted_at
    FROM group_members
    WHERE group_id = $1
      AND (join_ver <= $2 OR (left_ver IS NOT NULL AND left_ver <= $2))
),
agg AS (
    SELECT
        group_id, member_pubkey,
        -- in-group count at fromVer
        SUM(CASE WHEN join_ver <= $3 THEN 1 ELSE 0 END) -
        SUM(CASE WHEN left_ver IS NOT NULL AND left_ver <= $3 THEN 1 ELSE 0 END) AS cnt_from,
        -- in-group count at toVer
        SUM(CASE WHEN join_ver <= $2 THEN 1 ELSE 0 END) -
        SUM(CASE WHEN left_ver IS NOT NULL AND left_ver <= $2 THEN 1 ELSE 0 END) AS cnt_to,
        -- fetch the related columns
        (SELECT inserted_at FROM group_members m2 
         WHERE ... AND left_ver IS NULL 
         ORDER BY join_ver DESC LIMIT 1) AS join_inserted_at,
        (SELECT inserted_at FROM group_members m2 
         WHERE ... AND left_ver IS NOT NULL 
         ORDER BY left_ver DESC LIMIT 1) AS left_inserted_at
    FROM src
    GROUP BY group_id, member_pubkey
)
SELECT
    CASE
        WHEN cnt_from <= 0 AND cnt_to > 0 THEN 'ADD'
        WHEN cnt_from > 0 AND cnt_to <= 0 THEN 'DELETE'
    END AS action,
    group_id, member_pubkey,
    CASE
        WHEN cnt_from <= 0 AND cnt_to > 0 THEN join_inserted_at
        WHEN cnt_from > 0 AND cnt_to <= 0 THEN left_inserted_at
    END AS sort_id
FROM agg
WHERE (cnt_from <= 0 AND cnt_to > 0) OR (cnt_from > 0 AND cnt_to <= 0)
ORDER BY action, sort_id, member_pubkey
```

### Response example

```json
{
  "code": 0,
  "data": {
    "index": null,
    "memberList": [
      {
        "groupId": "group_A",
        "action": "join",
        "sortId": 1738478891650,
        "memberVer": 1,
        "pubkey": "3a804d0e...",
        "role": "owner",
        "alias": "Alice"
      }
    ]
  }
}
```

### Special handling

- **Joining and leaving multiple times**: a user can join / leave the same group several times
- **State computation**: computes the in-group state at the two points fromVer and toVer
- **sortID**: uses the `inserted_at` timestamp (milliseconds)
- **Role detection**: owner/admin/member are identified automatically

---

## GetMetadataList - metadata list

### API endpoint

```
POST /v1/groups/metadata/list?requestId={requestId}
```

### Description

Queries the group metadata list and returns different versions of the data depending on the membership state of the user.

### Data retrieval strategy

#### Still in the group
- **Data source**: the `group_metadata_history` table
- **Query**: get the metadata with the largest `ver`

```sql
SELECT * FROM group_metadata_history
WHERE group_id = ?
ORDER BY ver DESC
LIMIT 1
```

#### Left the group
- **Data source**: the `group_members.left_info` JSON + `group_metadata_history`
- **Steps**:
  1. Use the `v_user_left_groups` view to query the groups that have been left
  2. Parse the `left_info` JSON to get `metadataVer`, `genkeyVer` and `memberVer`
  3. Query the metadata of the corresponding version

```json
// left_info structure (all fields)
{
  "groupId": "group_A",
  "metadataVer": 17,
  "genkeyVer": 15,
  "memberVer": 20
}
```

**⚠️ Important**:
- `left_info` records the **version numbers before the user left** (a snapshot of the group state at the time of leaving)
- This is the last group state the user saw, not the new version produced by the leave operation
- Example: the group version is v5 when the user leaves and the leave operation updates it to v6; `left_info` then records v5
- This design guarantees that the client can query the historical data corresponding to the version numbers in `left_info`

**Use cases**:
- Quitting voluntarily (`QuitMember`): records the version numbers before quitting
- Being removed (`RemoveMember`): records the version numbers before the removal
- Group disband (`DisbandGroup`): records the version numbers before the disband

### Response example

```json
{
  "code": 0,
  "data": {
    "index": null,
    "metadataList": [
      {
        "groupId": "group_A",
        "versionNumber": {
          "memberVer": 5,
          "genkeyVer": 3,
          "metadataVer": 3
        },
        "owner": "owner_pubkey",
        "metadata": {
          "encryptedMetadata": [
            ["name", "encrypted_name"],
            ["picture", "encrypted_picture"],
            ["notice", "encrypted_notice"]
          ],
          "requireReview": false,
          "disbanded": false,
          "version": "1.0.0",
          "metadataEncryptPubkey": "encrypt_pubkey",
          "createdAt": 1738478891
        },
        "adminList": ["admin1", "admin2"]
      }
    ]
  }
}
```

### Special handling

- **View query**: uses `v_user_left_groups` to query the groups that have been left in batch
- **left_info parsing**: JSON parsing to obtain the historical version numbers
- **Batch optimization**: metadata is simple, small batches are always used

---

## Best practices

### 1. Client integration

```javascript
// first request
async function syncData(requestId) {
  let index = null;
  let allData = [];
  
  do {
    const response = await fetch(`/v1/groups/genkey/list?requestId=${requestId}`, {
      method: 'POST',
      body: JSON.stringify({
        index: index,
        groupList: index === null ? getLocalGroupList() : null
      })
    });
    
    const data = await response.json();
    allData = [...allData, ...data.data.genkeyList];
    index = data.data.index;
    
  } while (index !== null);
  
  return allData;
}
```

### 2. Error handling

```javascript
try {
  const data = await syncData(requestId);
} catch (error) {
  if (error.code === 6408) {
    // the snapshot has expired: start again with a first request
    await syncData(newRequestId());
  }
}
```

### 3. Version management

```javascript
// store the version information locally
const groupVersions = {
  "group_A": {
    memberVer: 5,
    genkeyVer: 3,
    metadataVer: 2
  }
};

// update the version
function updateVersion(groupId, versionNumber) {
  groupVersions[groupId] = versionNumber;
  saveToLocalStorage(groupVersions);
}
```

### 4. RequestID generation

```javascript
function generateRequestId() {
  return `${Date.now()}-${Math.random().toString(36).substr(2, 9)}`;
}
```

---

## Performance figures

| Scenario | Groups | Amount of data | Response time | Batches |
|-----|-------|--------|---------|--------|
| Small | 10 | ~100 | <100ms | 1 |
| Medium | 50 | ~1000 | <300ms | 2-3 |
| Large | 100+ | ~5000 | <500ms | 5-10 |

---

## FAQ

### Q: How is an expired snapshot handled?

A: The snapshot TTL is 5 minutes. After expiry the client receives error code 6408 (query session expired) and has to start again with a first request.

### Q: Why are three levels of sorting needed?

A: To make the order of paged results fully consistent and avoid duplicated or missing data.

### Q: How is the batch size determined?

A: It is allocated automatically from the estimated amount of data:
- < 500: small batch (several groups merged)
- >= 500: large batch (a single group, paged)

### Q: How are newly joined groups handled?

A: `findNewGroupIDs` automatically identifies the groups the client does not know about and sets their version range to `[0, currentVer]`.
