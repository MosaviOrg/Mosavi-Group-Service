package infra

import (
	"crypto/tls"
	"encoding/json"
	"strconv"
	"time"

	"github.com/go-redis/redis"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
)

type Redis struct {
	Client *redis.Client
}

func NewRedis(config model.Env) *Redis {
	envRedis := config.RedisConfig

	options := &redis.Options{
		Addr:     envRedis.Host + ":" + strconv.Itoa(envRedis.Port),
		Password: envRedis.Password,
		DB:       envRedis.DB,
	}

	if envRedis.TLS {
		options.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
	}

	client := redis.NewClient(options)

	return &Redis{Client: client}
}

func (r *Redis) TryLock(key string, expiration time.Duration) (bool, error) {
	// Try to set the key; it succeeds if the key does not exist, and returns false if it exists
	result, err := r.Client.SetNX(key, constants.RedisLockValue, expiration).Result()
	return result, err
}

func (r *Redis) ReleaseLock(key string) error {
	return r.Client.Del(key).Err()
}

// BatchesSnapshot is the batch snapshot (used to cache paging batch information)
// A generic structure usable for paged queries of Genkey, Metadata, Member and other kinds of data
type BatchesSnapshot struct {
	Pubkey     string      `json:"pubkey"`     // user public key
	RequestID  string      `json:"requestId"`  // request ID
	Batches    []BatchInfo `json:"batches"`    // all batch information
	TotalCount int         `json:"totalCount"` // total number of items
	Timestamp  int64       `json:"timestamp"`  // query timestamp
}

// BatchInfo is the information of a single batch
type BatchInfo struct {
	BatchIndex     int      `json:"batchIndex"`     // batch index (starting from 0)
	BatchType      string   `json:"batchType"`      // batch type: "small" (small batch, several groups) or "large" (large batch, a single group paged)
	GroupIDs       []string `json:"groupIds"`       // list of group IDs contained in this batch
	EstimatedCount int      `json:"estimatedCount"` // estimated number of items in this batch

	// Large batch fields (a single group, needs paging)
	SingleGroupID string `json:"singleGroupId,omitempty"` // the single group ID of a large batch
	PageOffset    int    `json:"pageOffset,omitempty"`    // offset within the single group
	PageSize      int    `json:"pageSize,omitempty"`      // page size

	// Version range field (used for incremental queries)
	VersionRanges map[string]VersionRange `json:"versionRanges,omitempty"` // version range mapping of each group
}

// GenkeyBatchesSnapshot is the group key query batch snapshot (deprecated, kept for backward compatibility)
// Deprecated: use BatchesSnapshot instead
type GenkeyBatchesSnapshot = BatchesSnapshot

// GenkeyBatchInfo is the information of a single batch (deprecated, kept for backward compatibility)
// Deprecated: use BatchInfo instead
type GenkeyBatchInfo = BatchInfo

// VersionRange is the version range information
type VersionRange struct {
	GroupID string `json:"groupId"` // group ID
	FromVer int    `json:"fromVer"` // start version (exclusive, i.e. the client's current version)
	ToVer   int    `json:"toVer"`   // end version (inclusive, i.e. the latest server version)
}

// VersionNumber is the version number information
type VersionNumber struct {
	MemberVer   int64 `json:"memberVer"`   // member version
	GenkeyVer   int64 `json:"genkeyVer"`   // generated key version
	MetadataVer int64 `json:"metadataVer"` // metadata version
}

// GroupVersionInfo is the group version information
type GroupVersionInfo struct {
	GroupID       string        `json:"groupId"`       // group ID
	VersionNumber VersionNumber `json:"versionNumber"` // version number information
}

// ========== Generic snapshot operations ==========

// CacheSnapshot caches a snapshot (generic method, supports all snapshot types)
// snapshotPrefix: snapshot type prefix (genkey_snapshot:, metadata_snapshot:, member_snapshot:)
func (r *Redis) CacheSnapshot(snapshotPrefix, requestID string, snapshot BatchesSnapshot, ttl time.Duration) error {
	key := snapshotPrefix + requestID
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}

	return r.Client.Set(key, data, ttl).Err()
}

// GetSnapshot gets a snapshot (generic method, supports all snapshot types)
// snapshotPrefix: snapshot type prefix (genkey_snapshot:, metadata_snapshot:, member_snapshot:)
func (r *Redis) GetSnapshot(snapshotPrefix, requestID string) (*BatchesSnapshot, error) {
	key := snapshotPrefix + requestID

	data, err := r.Client.Get(key).Result()
	if err != nil {
		return nil, err
	}

	var snapshot BatchesSnapshot
	err = json.Unmarshal([]byte(data), &snapshot)
	return &snapshot, err
}

// DeleteSnapshot deletes a snapshot (generic method, supports all snapshot types)
// snapshotPrefix: snapshot type prefix (genkey_snapshot:, metadata_snapshot:, member_snapshot:)
func (r *Redis) DeleteSnapshot(snapshotPrefix, requestID string) error {
	key := snapshotPrefix + requestID
	return r.Client.Del(key).Err()
}

// ExtendSnapshotTTL extends the expiry time of a snapshot (generic method, supports all snapshot types)
// snapshotPrefix: snapshot type prefix (genkey_snapshot:, metadata_snapshot:, member_snapshot:)
func (r *Redis) ExtendSnapshotTTL(snapshotPrefix, requestID string, ttl time.Duration) error {
	key := snapshotPrefix + requestID
	return r.Client.Expire(key, ttl).Err()
}

// DeleteAllSnapshots deletes the snapshots of all types (used to clear all caches related to a request)
func (r *Redis) DeleteAllSnapshots(requestID string) error {
	for _, prefix := range constants.RedisSnapshotPrefixList {
		key := prefix + requestID
		if err := r.Client.Del(key).Err(); err != nil {
			// Record the error but continue deleting the other snapshots
			return err
		}
	}
	return nil
}

// ========== Genkey snapshot specific methods (kept for backward compatibility) ==========

// CacheGenkeyBatches caches the group key query batch snapshot
func (r *Redis) CacheGenkeyBatches(key string, snapshot BatchesSnapshot, ttl time.Duration) error {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}

	return r.Client.Set(key, data, ttl).Err()
}

// GetGenkeyBatches gets the group key query batch snapshot
func (r *Redis) GetGenkeyBatches(requestId string) (*BatchesSnapshot, error) {
	return r.GetSnapshot(constants.RedisGenkeySnapshotPrefix, requestId)
}

// DeleteGenkeyBatches deletes the group key query batch snapshot
func (r *Redis) DeleteGenkeyBatches(requestId string) error {
	return r.DeleteSnapshot(constants.RedisGenkeySnapshotPrefix, requestId)
}

// ExtendGenkeyBatchesTTL extends the expiry time of the batch snapshot
func (r *Redis) ExtendGenkeyBatchesTTL(requestId string, ttl time.Duration) error {
	return r.ExtendSnapshotTTL(constants.RedisGenkeySnapshotPrefix, requestId, ttl)
}

// ========== Metadata snapshot specific methods ==========

// GetMetadataBatches gets the group metadata query batch snapshot
func (r *Redis) GetMetadataBatches(requestId string) (*BatchesSnapshot, error) {
	return r.GetSnapshot(constants.RedisMetadataSnapshotPrefix, requestId)
}

// DeleteMetadataBatches deletes the group metadata query batch snapshot
func (r *Redis) DeleteMetadataBatches(requestId string) error {
	return r.DeleteSnapshot(constants.RedisMetadataSnapshotPrefix, requestId)
}

// ExtendMetadataBatchesTTL extends the expiry time of the metadata batch snapshot
func (r *Redis) ExtendMetadataBatchesTTL(requestId string, ttl time.Duration) error {
	return r.ExtendSnapshotTTL(constants.RedisMetadataSnapshotPrefix, requestId, ttl)
}

// ========== Member snapshot specific methods ==========

// GetMemberBatches gets the group member query batch snapshot
func (r *Redis) GetMemberBatches(requestId string) (*BatchesSnapshot, error) {
	return r.GetSnapshot(constants.RedisMemberSnapshotPrefix, requestId)
}

// DeleteMemberBatches deletes the group member query batch snapshot
func (r *Redis) DeleteMemberBatches(requestId string) error {
	return r.DeleteSnapshot(constants.RedisMemberSnapshotPrefix, requestId)
}

// ExtendMemberBatchesTTL extends the expiry time of the member batch snapshot
func (r *Redis) ExtendMemberBatchesTTL(requestId string, ttl time.Duration) error {
	return r.ExtendSnapshotTTL(constants.RedisMemberSnapshotPrefix, requestId, ttl)
}

// ParseBatchIndex parses the batch index
func ParseBatchIndex(indexStr string) (int, error) {
	if indexStr == "" {
		return 0, nil
	}
	return strconv.Atoi(indexStr)
}

// CalculateBatchIndex calculates the batch index
func CalculateBatchIndex(batchIndex int) string {
	return strconv.Itoa(batchIndex)
}
