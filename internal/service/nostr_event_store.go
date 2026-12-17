package service

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/nbd-wtf/go-nostr"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
)

// NostrEventStore is responsible for storing and publishing Nostr events inside database transactions
type NostrEventStore struct {
	eventBroadcaster *NostrEventBroadcaster
}

// NewNostrEventStore creates a new event store
func NewNostrEventStore(broadcaster *NostrEventBroadcaster) *NostrEventStore {
	return &NostrEventStore{
		eventBroadcaster: broadcaster,
	}
}

// StoreAndBroadcastEvents stores the events in the DB inside a transaction and broadcasts them through Redis
func (s *NostrEventStore) StoreAndBroadcastEvents(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	events []nostr.Event,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(events) == 0 {
		return nil
	}

	logger.Debugf("%s StoreAndBroadcastEvents - preparing to store %d events in the relay DB", constants.LogPrefixService, len(events))

	// 1. Store the events in the event table of the relay schema inside the transaction
	for i, event := range events {
		query, params, err := s.saveEventSql(apiCtx, &event)
		if err != nil {
			logger.Debugf("%s StoreAndBroadcastEvents - failed to generate SQL (event %d): %v", constants.LogPrefixService, i+1, log.SafeErr(err))
			return err
		}

		// Execute the query directly, using the full name of the relay event table (the schema comes from DBConfig.RelaySchema)
		if err := tx.Exec(query, params...).Error; err != nil {
			logger.Debugf("%s StoreAndBroadcastEvents - failed to store the event in the relay DB (event %d): %v", constants.LogPrefixService, i+1, log.SafeErr(err))
			return err
		}
	}

	logger.Debugf("%s StoreAndBroadcastEvents - stored %d events in the relay DB", constants.LogPrefixService, len(events))

	// 2. Prepare the Redis broadcast (executed after the transaction commits)
	eventStrings := make([]string, 0, len(events))
	for _, event := range events {
		eventJson, err := json.Marshal(event)
		if err != nil {
			logger.Debugf("%s StoreAndBroadcastEvents - failed to serialize event (event_id=%s): %v", constants.LogPrefixService, event.ID, log.SafeErr(err))
			return fmt.Errorf("failed to serialize event (event_id=%s): %w", event.ID, err)
		}
		eventStrings = append(eventStrings, string(eventJson))
	}

	// 3. Broadcast to Redis asynchronously (without blocking the transaction)
	if s.eventBroadcaster != nil && len(eventStrings) > 0 {
		s.eventBroadcaster.ScheduleBroadcastEventList(apiCtx, eventStrings)
	}

	return nil
}

// saveEventSql generates the SQL statement that stores an event (based on the logic you provided)
func (s *NostrEventStore) saveEventSql(ctx *apicontext.ApiContext, evt *nostr.Event) (string, []interface{}, error) {
	// For kind=1059 events, extract the k and p tag values and store them in dedicated columns
	if evt.Kind == 1059 {
		query := fmt.Sprintf(`INSERT INTO %s (
			id, pubkey, created_at, kind, tags, expiration_at, content, sig, ktag, ptag)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING`, model.EnvConfig.DBConfig.GetRelayEventTable())

		tagsj, err := s.marshalEventTags(ctx, evt)
		if err != nil {
			return "", nil, fmt.Errorf("failed to serialize event tags (event_id=%s): %w", evt.ID, err)
		}

		var (
			expAt  = s.extractExpirationAt(ctx, evt.ID, evt.Tags)
			kTag   = s.extractFirstTagValue(evt.Tags, "k")
			pTag   = s.extractFirstTagValue(evt.Tags, "p")
			params = []interface{}{evt.ID, evt.PubKey, int64(evt.CreatedAt), evt.Kind, tagsj, expAt, evt.Content, evt.Sig, kTag, pTag}
		)

		return query, params, nil
	} else {
		// For events other than kind=1059, use the original logic
		query := fmt.Sprintf(`INSERT INTO %s (
			id, pubkey, created_at, kind, tags, expiration_at, content, sig)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (id) DO NOTHING`, model.EnvConfig.DBConfig.GetRelayEventTable())

		tagsj, err := s.marshalEventTags(ctx, evt)
		if err != nil {
			return "", nil, fmt.Errorf("failed to serialize event tags (event_id=%s): %w", evt.ID, err)
		}

		var (
			expAt  = s.extractExpirationAt(ctx, evt.ID, evt.Tags)
			params = []interface{}{evt.ID, evt.PubKey, int64(evt.CreatedAt), evt.Kind, tagsj, expAt, evt.Content, evt.Sig}
		)

		return query, params, nil
	}
}

// marshalEventTags marshals the event tags to JSON, logs any error, and returns the error to prevent inserting invalid data
func (s *NostrEventStore) marshalEventTags(ctx *apicontext.ApiContext, evt *nostr.Event) ([]byte, error) {
	tagsj, err := json.Marshal(evt.Tags)
	if err != nil {
		logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())
		logger.Debugf("%s marshalEventTags - JSON marshaling failed for event tags (kind=%d, event=%s): %v",
			constants.LogPrefixService, evt.Kind, evt.ID, log.SafeErr(err))
		return nil, fmt.Errorf("failed to marshal event tags: %w", err)
	}
	return tagsj, nil
}

// extractFirstTagValue extracts the first value of the given tag
func (s *NostrEventStore) extractFirstTagValue(tags nostr.Tags, tagName string) sql.NullString {
	for _, tag := range tags {
		if len(tag) >= 2 && tag[0] == tagName {
			return sql.NullString{String: tag[1], Valid: true}
		}
	}
	return sql.NullString{Valid: false}
}

// extractExpirationAt extracts the expiration time
func (s *NostrEventStore) extractExpirationAt(ctx *apicontext.ApiContext, eventID string, tags nostr.Tags) sql.NullInt64 {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	for _, tag := range tags {
		if len(tag) < 2 || tag[0] != "expiration" {
			continue
		}
		value, err := strconv.ParseInt(tag[1], 10, 64)
		if err != nil {
			logger.Debugf("%s extractExpirationAt - invalid expiration tag value, event=%s, value_len=%d",
				constants.LogPrefixService, eventID, len(tag[1]))
			return sql.NullInt64{Valid: false}
		}
		return sql.NullInt64{Int64: value, Valid: true}
	}
	return sql.NullInt64{Valid: false}
}

// ParseNostrEventsFromStrings parses Nostr events from a list of strings
func ParseNostrEventsFromStrings(eventStrings []string) ([]nostr.Event, error) {
	events := make([]nostr.Event, 0, len(eventStrings))

	for i, eventStr := range eventStrings {
		var event nostr.Event
		if err := json.Unmarshal([]byte(eventStr), &event); err != nil {
			return nil, fmt.Errorf("failed to parse event %d: %v", i+1, err)
		}
		events = append(events, event)
	}

	return events, nil
}
