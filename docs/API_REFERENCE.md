# API endpoint overview

> **Purpose**: list and description of the API endpoints, for troubleshooting and maintenance. The routes are registered in
> `internal/controller/*.go` (paths in `internal/constants/route_constants.go`); the generated Swagger is in `docs/`.

---

## 📋 API categories

### 1. Basic group management (3 endpoints)

#### 1.1 Create group
- **Path**: `POST /v1/groups/create`
- **Controller**: `Group.CreateGroup`
- **Service**: `GroupService.CreateGroup`
- **Function**: creates a new group
- **Request parameters**: `req.PostCreateGroupParams`
- **Response data**: `res.PostCreateGroupResponseData`
- **Swagger**: ✅

#### 1.2 Update group metadata
- **Path**: `POST /v1/groups/:group_id/metadata/update`
- **Controller**: `Group.UpdateMetadata`
- **Service**: `GroupService.UpdateMetadata`
- **Function**: updates the metadata of a group (name, notice, ...)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostUpdateMetadataParams`
- **Response data**: `res.PostUpdateMetadataResponseData`
- **Version check**: ✅
- **Swagger**: ✅

#### 1.3 Group upgrade
- **Path**: `POST /v1/groups/upgrade`
- **Controller**: `Group.UpgradeGroups`
- **Service**: `GroupService.UpgradeGroups`
- **Function**: uploads group metadata in batch and fills in the missing seed
- **Request parameters**: `req.PostGroupUpgradeParams`
- **Response data**: `res.PostGroupUpgradeResponseData`
- **Swagger**: ✅

---

### 2. Admin management (2 endpoints)

#### 2.1 Add admin
- **Path**: `POST /v1/groups/:group_id/admin/add`
- **Controller**: `GroupMemberManagement.AddAdmin`
- **Service**: `GroupService.AddAdmin`
- **Function**: adds an admin to the group (group owner only)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostAdminOperationParams`
- **Response data**: `res.PostAdminOperationResponseData`
- **Required permission**: group owner
- **Version check**: ✅
- **Swagger**: ✅

#### 2.2 Remove admin
- **Path**: `POST /v1/groups/:group_id/admin/remove`
- **Controller**: `GroupMemberManagement.RemoveAdmin`
- **Service**: `GroupService.RemoveAdmin`
- **Function**: removes an admin from the group (group owner only)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostAdminOperationParams`
- **Response data**: `res.PostAdminOperationResponseData`
- **Required permission**: group owner
- **Version check**: ✅
- **Swagger**: ✅

---

### 3. Member management (7 endpoints)

#### 3.1 Add member
- **Path**: `POST /v1/groups/:group_id/member/add`
- **Controller**: `GroupMemberManagement.AddMember`
- **Service**: `GroupService.AddMember`
- **Function**: adds new members to the group (admin / group owner operation)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberOperationParams`
- **Response data**: `res.PostMemberOperationResponseData`
- **Required permission**: admin or group owner
- **Version check**: ✅
- **Swagger**: ✅

#### 3.2 Invite member (no review)
- **Path**: `POST /v1/groups/:group_id/member/invite`
- **Controller**: `GroupMemberManagement.InviteMemberNoReview`
- **Service**: `GroupService.InviteMemberNoReview`
- **Function**: a regular member invites others into the group (no review required)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberInviteNoReviewParams`
- **Response data**: `res.PostMemberInviteNoReviewResponseData`
- **Required permission**: group member
- **Version check**: ✅
- **Swagger**: ✅

#### 3.3 Remove member
- **Path**: `POST /v1/groups/:group_id/member/remove`
- **Controller**: `GroupMemberManagement.RemoveMember`
- **Service**: `GroupService.RemoveMember`
- **Function**: removes the specified members from the group (admin / group owner operation)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberOperationParams`
- **Response data**: `res.PostMemberOperationResponseData`
- **Required permission**: admin or group owner
- **Version check**: ✅
- **Special handling**: records `left_info` (snapshot of the version numbers before the removal)
- **Swagger**: ✅

#### 3.4 Quit group
- **Path**: `POST /v1/groups/:group_id/member/quit`
- **Controller**: `GroupMemberManagement.QuitMember`
- **Service**: `GroupService.QuitMember`
- **Function**: a user quits the group voluntarily
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberQuitParams`
- **Response data**: `res.PostMemberQuitResponseData`
- **Version check**: ✅
- **Special handling**: records `left_info` (snapshot of the version numbers before quitting)
- **Swagger**: ✅

#### 3.5 Apply to join a group
- **Path**: `POST /v1/groups/:group_id/member/join`
- **Controller**: `GroupMemberManagement.JoinMember`
- **Service**: `GroupService.JoinMember`
- **Function**: a user applies to join the group (admin review required)
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberJoinParams`
- **Response data**: `res.PostMemberJoinResponseData`
- **Swagger**: ✅

#### 3.6 Join a group (obtain the key)
- **Path**: `POST /v1/groups/:group_id/member/join/genkey`
- **Controller**: `GroupMemberManagement.JoinMemberGenkey`
- **Service**: `GroupService.JoinMemberGenkey`
- **Function**: obtains the key after the user has joined the group
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostMemberJoinGenkeyParams`
- **Response data**: `res.PostMemberJoinGenkeyResponseData`
- **Swagger**: ✅

#### 3.7 Change the nickname in a group
- **Path**: `POST /v1/groups/:group_id/member/alias`
- **Controller**: `GroupMemberManagement.UpdateNickname`
- **Service**: `GroupService.UpdateNickname`
- **Function**: a user changes their own nickname in the group
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostUpdateNicknameParams`
- **Response data**: `res.PostUpdateNicknameResponseData`
- **Swagger**: ✅

---

### 4. Join request management (2 endpoints)

#### 4.1 List join requests
- **Path**: `GET /v1/groups/:group_id/joinRequests`
- **Controller**: `GroupMemberManagement.GetJoinRequests`
- **Service**: `GroupService.GetJoinRequests`
- **Function**: returns the list of pending join requests of the group
- **Path parameters**: `group_id` (group ID)
- **Response data**: `res.GetJoinRequestsResponseData`
- **Required permission**: admin or group owner
- **Swagger**: ✅

#### 4.2 Handle join requests
- **Path**: `POST /v1/groups/:group_id/joinRequests/handle`
- **Controller**: `GroupMemberManagement.HandleJoinRequests`
- **Service**: `GroupService.HandleJoinRequests`
- **Function**: approves or rejects join requests in batch
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostHandleJoinRequestsParams`
- **Response data**: `res.PostHandleJoinRequestsResponseData`
- **Required permission**: admin or group owner
- **Version check**: ✅
- **Swagger**: ✅

---

### 5. Data sync endpoints (7 endpoints) ⭐

#### 5.1 List group keys
- **Path**: `POST /v1/groups/genkey/list`
- **Controller**: `GroupDataSync.GetGenkeyList`
- **Service**: `GroupSyncGenkeyService.GetGenkeyList`
- **Function**: returns the group key list of the user page by page; supports differential updates and Redis caching
- **Query parameters**:
  - `requestId` (required): unique identifier of the request
  - `index` (optional): paging index
- **Request parameters**: `req.GenkeyListBodyParams` (contains the group list in the first request)
- **Response data**: `res.GenkeyListResponse`
- **Core mechanism**: Redis batch snapshot + incremental update
- **Details**: [DATA_SYNC_APIS.md](DATA_SYNC_APIS.md)
- **Swagger**: ✅

#### 5.2 List group metadata
- **Path**: `POST /v1/groups/metadata/list`
- **Controller**: `GroupDataSync.GetMetadataList`
- **Service**: `GroupSyncMetadataService.GetMetadataList`
- **Function**: returns the group metadata list of the user page by page; supports differential updates and caching
- **Query parameters**:
  - `requestId` (required): unique identifier of the request
  - `index` (optional): paging index
- **Request parameters**: `req.MetadataListBodyParams` (contains the group list in the first request)
- **Response data**: `res.MetadataListResponse`
- **Core mechanism**: Redis batch snapshot + incremental update
- **Details**: [DATA_SYNC_APIS.md](DATA_SYNC_APIS.md)
- **Note**: the cache created by genkey/list is used preferentially
- **Swagger**: ✅

#### 5.3 List group members
- **Path**: `POST /v1/groups/member/list`
- **Controller**: `GroupDataSync.GetGroupMemberList`
- **Service**: `GroupSyncMemberService.GetGroupMemberList`
- **Function**: returns the list of group member changes of the user page by page; supports differential updates
- **Query parameters**:
  - `requestId` (required): unique identifier of the request
  - `index` (optional): paging index
- **Request parameters**: `req.MemberListBodyParams` (contains the group list in the first request)
- **Response data**: `res.GroupMemberListResponse`
- **Core mechanism**: Redis batch snapshot + incremental update
- **Special logic**:
  - Only the final state of each user is returned (de-duplicated)
  - Detection of the unhandled state (ADD operations only)
- **Details**: [DATA_SYNC_APIS.md](DATA_SYNC_APIS.md)
- **Note**: the cache created by genkey/list is used preferentially
- **Swagger**: ✅

#### 5.4 List the latest keys
- **Path**: `GET /v1/groups/latestGenkey/list`
- **Controller**: `GroupDataSync.GetLatestGenkeyList`
- **Service**: `GroupSyncGenkeyService.GetLatestGenkeyList`
- **Function**: returns the latest GenKey of the groups of the user that have not been upgraded
- **Response data**: `res.GetLatestGenkeyListResponseData`
- **Swagger**: ✅

#### 5.5 Update the group key
- **Path**: `POST /v1/groups/:group_id/genkey/update`
- **Controller**: `GroupDataSync.PostGenkeyUpdate`
- **Service**: `GroupSyncGenkeyService.PostGenkeyUpdate`
- **Function**: the group owner / an admin actively updates the group key
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostGenkeyUpdateParams`
- **Response data**: `res.PostGenkeyUpdateResponseData`
- **Required permission**: admin or group owner
- **Swagger**: ✅

#### 5.6 Sync a single group
- **Path**: `POST /v1/groups/:group_id/sync`
- **Controller**: `GroupDataSync.SyncGroupByVersion`
- **Service**: `GroupSyncGenkeyService.SyncGroupByVersion`
- **Function**: when the client's version numbers of a group do not match, returns the genkey, metadata and member differences of that group
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostGroupSyncParams` (client version numbers)
- **Response data**: `res.GroupSyncResponseData`
- **Swagger**: ✅

#### 5.7 Report a decryption error
- **Path**: `POST /v1/groups/decryption/error/report`
- **Controller**: `GroupDataSync.PostDecryptionErrorReport`
- **Service**: `GroupDecryptionErrorService.ReportDecryptionError`
- **Function**: the client reports that it could not decrypt group metadata or a genkey; the report is stored in `group_decryption_errors`
- **Request parameters**: `req.PostDecryptionErrorReportParams`
- **Response data**: empty object
- **Swagger**: ✅

---

### 6. Ownership transfer (2 endpoints)

#### 6.1 Request an ownership transfer
- **Path**: `POST /v1/groups/:group_id/owner/change`
- **Controller**: `GroupTransferOwner.RequestOwnerTransfer`
- **Service**: `GroupOwnerTransferService.RequestOwnerTransfer`
- **Function**: the current group owner requests to transfer the ownership
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostOwnerTransferRequestParams`
- **Response data**: `res.PostOwnerTransferRequestResponseData`
- **Required permission**: group owner
- **Version check**: ✅
- **Swagger**: ✅

#### 6.2 Handle an ownership transfer request
- **Path**: `POST /v1/groups/:group_id/owner/change/:apply_id`
- **Controller**: `GroupTransferOwner.HandleOwnerTransfer`
- **Service**: `GroupOwnerTransferService.HandleOwnerTransfer`
- **Function**: the transferee accepts or rejects the ownership transfer
- **Path parameters**:
  - `group_id` (group ID)
  - `apply_id` (request ID)
- **Request parameters**: `req.PostOwnerTransferHandleParams`
- **Response data**: `res.PostOwnerTransferHandleResponseData`
- **Required permission**: transferee
- **Swagger**: ✅

---

### 7. Group disband (1 endpoint)

#### 7.1 Disband group
- **Path**: `POST /v1/groups/:group_id/disband`
- **Controller**: `GroupMemberManagement.DisbandGroup`
- **Service**: `GroupService.DisbandGroup`
- **Function**: the group owner disbands the group
- **Path parameters**: `group_id` (group ID)
- **Request parameters**: `req.PostDisbandGroupParams`
- **Response data**: `res.PostDisbandGroupResponseData`
- **Required permission**: group owner
- **Special handling**: records `left_info` for all members (snapshot of the version numbers before the disband)
- **Swagger**: ✅

---

### 8. Group notices (2 endpoints)

#### 8.1 Get group notices
- **Path**: `GET /v1/groups/notices`
- **Controller**: `GroupNotice.GetGroupNotices`
- **Service**: `GroupNoticeService.GetGroupNotices`
- **Function**: returns the caller's group notice snapshot and advances the read watermark
- **Response data**: `res.GetGroupNoticesResponseData`
- **Swagger**: ✅

#### 8.2 Delete group notices
- **Path**: `POST /v1/groups/removeNotices`
- **Controller**: `GroupNotice.RemoveGroupNotices`
- **Service**: `GroupNoticeService.RemoveGroupNotices`
- **Function**: deletes the listed notices (`{"noticeIds":["12345"]}`), or all read notices of the caller (`{"noticeIds":[]}`)
- **Request parameters**: `req.RemoveGroupNoticesParams`
- **Response data**: `res.RemoveGroupNoticesResponseData`
- **Swagger**: ✅

---

### 9. Internal endpoints (2 endpoints, `/internal/v1`, no pubkey check; keep them on a private network)

#### 9.1 Active members of a group
- **Path**: `GET /internal/v1/groups/:group_id/members`
- **Controller**: `GroupMembersInternal.GetActiveMembers`
- **Function**: returns the pubkeys of the members with `left_at IS NULL` (`{"groupMembers":[...]}`)
- **Swagger**: ✅

#### 9.2 Expire owner transfers
- **Path**: `POST /internal/v1/groups/cron/owner-transfer-expire`
- **Controller**: `Cron.ExpireOwnerTransfers`
- **Function**: scans expired pending owner transfer requests, marks them expired and sends the notifications; called periodically by an external scheduler
- **Response data**: `{"expiredCount": n}`
- **Swagger**: ✅

---

## 📊 Endpoint statistics

### By module

| Module | Endpoints | Controller file |
|------|---------|----------------|
| Basic group management | 3 | `group.go` |
| Admin management | 2 | `group_member_management.go` |
| Member management | 7 | `group_member_management.go` |
| Join request management | 2 | `group_member_management.go` |
| Data sync | 5 | `group_data_sync.go` |
| Ownership transfer | 2 | `group_transfer_owner.go` |
| Group disband | 1 | `group_member_management.go` |
| Data sync (single group, decryption report) | 2 | `group_data_sync.go` |
| Group notices | 2 | `group_notice.go` |
| **Total `/v1`** | **26** | **5 files** |
| Internal (`/internal/v1`) | 2 | `group_members_internal.go`, `cron.go` |

### By HTTP method

| Method | Count |
|------|------|
| POST | 23 |
| GET | 3 |
| **Total `/v1`** | **26** |

The two internal endpoints are one GET and one POST.

---

## 🔍 Endpoint details

### Distribution over controller files

#### 1. group.go (3 endpoints)
- CreateGroup - create group
- UpdateMetadata - update metadata
- UpgradeGroups - group upgrade

#### 2. group_member_management.go (12 endpoints)
- AddAdmin - add admin
- RemoveAdmin - remove admin
- AddMember - add member
- InviteMemberNoReview - invite member (no review)
- RemoveMember - remove member
- QuitMember - quit voluntarily
- JoinMember - apply to join
- JoinMemberGenkey - obtain the key after joining
- UpdateNickname - change nickname
- GetJoinRequests - list join requests
- HandleJoinRequests - handle join requests
- DisbandGroup - disband group

#### 3. group_data_sync.go (7 endpoints)
- GetGenkeyList - list keys
- GetMetadataList - list metadata
- GetGroupMemberList - list members
- SyncGroupByVersion - single-group sync
- GetLatestGenkeyList - latest keys
- PostGenkeyUpdate - update key
- PostDecryptionErrorReport - decryption error report

#### 4. group_transfer_owner.go (2 endpoints)
- RequestOwnerTransfer - request transfer
- HandleOwnerTransfer - handle transfer

#### 5. group_notice.go (2 endpoints)
- GetGroupNotices - get notices
- RemoveGroupNotices - delete notices

#### 6. group_members_internal.go and cron.go (internal, 1 endpoint each)
- GetActiveMembers - active member pubkeys
- ExpireOwnerTransfers - expire owner transfers

---

## 🎯 Notes on important endpoints

### Data sync endpoints (core)

The three data sync endpoints (genkey/member/metadata list) are the core feature of the project:

**Core mechanism**:
1. **Redis batch snapshot**: the paging state is cached in Redis
2. **Incremental update**: differential sync based on version numbers
3. **Smart batching**: small groups are merged, large groups are paged
4. **Consistency guarantee**: requestId guarantees data consistency within the same request

**Call flow**:
```
First request (no index)
├─ findNewGroupIDs - find new groups
├─ buildVersionRanges - build the version ranges
├─ createAndCacheIncrementalBatches - create the Redis snapshot
└─ return the first batch of data

Paging request (with index)
├─ get the batch snapshot from Redis
├─ verify the public key and the index
└─ return the data of the specified batch
```

**Cache reuse**:
- member/list and metadata/list now preferentially use the cache created by genkey/list
- This avoids overwriting an existing cache

---

## 🔧 Version number management

### Endpoints that require a version check (10)

| Endpoint | Version numbers affected |
|------|------------|
| UpdateMetadata | metadataVer++ |
| AddAdmin | metadataVer++ |
| RemoveAdmin | metadataVer++ |
| AddMember | memberVer++, genkeyVer++ |
| InviteMemberNoReview | memberVer++, genkeyVer++ |
| RemoveMember | memberVer++, genkeyVer++ |
| QuitMember | memberVer++, genkeyVer++ |
| HandleJoinRequests | memberVer++, genkeyVer++ |
| RequestOwnerTransfer | metadataVer++ |
| HandleOwnerTransfer | metadataVer++ |

**Version number types**:
- `memberVer`: member change version
- `genkeyVer`: key change version
- `metadataVer`: metadata change version

---

## 📚 Related documents

- [DATA_SYNC_APIS.md](DATA_SYNC_APIS.md) - complete documentation of the data sync APIs
- [NOSTR_EVENT_SYSTEM.md](NOSTR_EVENT_SYSTEM.md) - the Nostr event system
