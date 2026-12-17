# Nostr event system design

> **Last updated**: 2026-01-31  
> **Version**: v2.0  
> **Status**: migration to the Redis Pub/Sub architecture completed

---

## 📋 Table of contents

- [System overview](#system-overview)
- [Architecture evolution](#architecture-evolution)
- [Core components](#core-components)
- [Database and Redis configuration requirements](#database-and-redis-configuration-requirements)
- [Usage guide](#usage-guide)
- [Troubleshooting](#troubleshooting)
- [Performance optimization](#performance-optimization)

---

## System overview

### Description

The Nostr event system handles the broadcast of group-related Nostr events and ensures reliable delivery and data consistency. It supports storing events inside a database transaction and broadcasting them through Redis.

### Technology stack

- **Event protocol**: [go-nostr](https://github.com/nbd-wtf/go-nostr) v0.52.3
- **Message queue**: Redis Pub/Sub
- **Data storage**: PostgreSQL (relay schema)
- **Transaction management**: GORM transactions
- **Serialization**: JSON

---

## Architecture evolution

### v1.0 - WebSocket architecture (deprecated)

**Problems**:

- Frequent `"failed to write msg: failed to acquire lock: context canceled"` errors under load
- Concurrent lock contention in the WebSocket connection pool caused 5-second timeouts
- Complex connection management, poor fault tolerance

**Architecture**:

```
GroupService → NostrEventSender → WebSocket connection pool → Relay server
```

### v2.0 - Redis Pub/Sub architecture (current version)

**Advantages**:

- ✅ Eliminates the WebSocket concurrency lock problem
- ✅ Transactional consistency between events and business data
- ✅ High availability and scalability of Redis
- ✅ Integration with the standard go-nostr library
- ✅ A single event broadcast path (no duplicate sends)

**Architecture**:

```
GroupService → NostrEventStore → [DB Transaction + Redis Pub/Sub] → multiple subscribers
```

---

## Core components

### 1. NostrEventBroadcaster

**Location**: `/internal/service/nostr_event_broadcaster.go`

**Responsibilities**:

- Broadcasts Nostr events through Redis Pub/Sub
- Supports sending a single event and batches of events
- Supports broadcasting inside a transaction

**Core methods**:

```go
// broadcast a single event
func (b *NostrEventBroadcaster) BroadcastNostrEvent(ctx context.Context, event nostr.Event) error

// broadcast a list of events
func (b *NostrEventBroadcaster) BroadcastNostrEvents(ctx context.Context, events []nostr.Event) error

// schedule the broadcast asynchronously (returns immediately, the broadcast runs in a background goroutine)
func (b *NostrEventBroadcaster) ScheduleBroadcastEventList(ctx context.Context, eventList []string)
```

### 2. NostrEventStore

**Location**: `/internal/service/nostr_event_store.go`

**Responsibilities**:

- Stores Nostr events into the `relay.event` table inside a database transaction
- Broadcasts to Redis automatically after the transaction commits
- Ensures atomicity of storing and broadcasting

**Core methods**:

```go
// store the events and broadcast them after the transaction commits
func (store *NostrEventStore) StoreAndBroadcastEvents(ctx context.Context, events []nostr.Event, tx *gorm.DB) error
```

### 3. Group Service integration

**Location**: `/internal/service/group.go`

**Integration point**:

```go
// called in GroupService
func (s *GroupService) sendNostrEventList(apiCtx *apicontext.ApiContext, tx *gorm.DB, eventList []string, groupID string) error {
    // check the client events first (count, size, kind 1059, id, signature, p tag = a key of this group;
    // see "Check of the client eventList" in the README)
    if err := s.checkClientEventList(apiCtx, tx, eventList, groupID); err != nil {
        return err
    }

    // parse the events
    events, err := ParseNostrEventsFromStrings(eventList)

    // store and broadcast (sent only once)
    return s.eventStore.StoreAndBroadcastEvents(apiCtx.Context(), events, tx)
}
```

---

## Database and Redis configuration requirements

### ⚠️ Important configuration notes

> **Key requirement**: the database and Redis configuration must be the same as that of the Relay service

### Database configuration

```toml
# env.toml
[dbConfig]
Host = "same-as-relay-db-host"
Port = "5432"
Database = "same-as-relay-db-name"    # must be the same database the Relay uses
User = "same-as-relay-user"
Password = "same-as-relay-password"
Schema = "mosavi_group"               # schema of the group service's own tables
RelaySchema = "relay"                 # schema of the relay's event table (default relay)
```

**Database table**: the relay's `event` table in `RelaySchema` (`relay.event` by default) is used

- Table name: `<RelaySchema>.event` (not `nostr_events`)
- Schema: `dbConfig.RelaySchema`, default `relay`
- Must share the same PostgreSQL database instance with the Relay service

### Redis configuration

```toml
# env.toml
[redisConfig]
Host = "same-as-relay-redis-host"
Port = 6379
DB = 0                                # must be the same Redis database number the Relay uses
Password = "same-as-relay-password"
```

**Redis database number requirement**:

- The database number (`DB`) must be the same as that of the Relay service
- For example: if the Relay uses Redis DB 0, this service must use DB 0 as well
- A different Redis database number cannot be used, otherwise events are not delivered correctly

### Configuration checklist

- [ ] Database host, port and database are exactly the same as for the Relay
- [ ] The database user has read and write permission on the relay schema
- [ ] Redis host, port and database number are exactly the same as for the Relay
- [ ] The Redis credentials are the same as for the Relay
- [ ] Network connectivity has been confirmed
- [ ] The `relay.event` table exists and is accessible

---

## Usage guide

### Basic usage

1. **Sending events when a group is created**:

```go
// in the CreateGroup method
err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID)
if err != nil {
    return err // the transaction is rolled back automatically
}
```

2. **Sending events when metadata is updated**:

```go
// in the UpdateMetadata method
err := s.sendNostrEventList(apiCtx, tx, params.EventList, groupID)
if err != nil {
    return err // the transaction is rolled back automatically
}
```

### Event format

The Event struct of the standard go-nostr library is used:

```go
type Event struct {
    ID        string    `json:"id"`
    PubKey    string    `json:"pubkey"`
    CreatedAt time.Time `json:"created_at"`
    Kind      int       `json:"kind"`
    Tags      [][]string `json:"tags"`
    Content   string    `json:"content"`
    Sig       string    `json:"sig"`
}
```

### Debug mode

In a development environment, Nostr event handling can be skipped with an environment variable:

```bash
export DEBUG_MODE=true
```

---

## Troubleshooting

### Common problems

#### 1. Events are sent twice

**Symptom**: duplicate events are received in Redis  
**Cause**: the code calls both the store method and the broadcast method  
**Solution**: use only `StoreAndBroadcastEvents`, do not call the broadcast method separately

#### 2. Storing to the database fails

**Symptom**: the event is broadcast successfully but there is no record in the database  
**Cause**: wrong database configuration or mismatching table structure  
**Solution**:

- Check that the database configuration is the same as for the Relay
- Confirm that the `relay.event` table exists
- Verify the permissions of the database user

#### 3. SQL execution error

**Symptom**: `ERROR: cannot insert multiple commands into a prepared statement`  
**Cause**: a prepared statement with multiple SQL commands is used  
**Solution**: use the full table name `relay.event` and avoid `SET search_path`

#### 4. Redis connection fails

**Symptom**: the event is stored successfully but the broadcast fails  
**Cause**: the Redis configuration differs from that of the Relay  
**Solution**:

- Check the Redis host and port configuration
- Confirm that the Redis database number is the same as for the Relay
- Verify network connectivity

### Log analysis

Key log markers:

```
[SERVICE] sendNostrEventList - processing X Nostr events in the transaction
[SERVICE] StoreAndBroadcastEvents - stored X events to the database
[SERVICE] BroadcastNostrEvents - broadcast X events to Redis
```

### Performance monitoring

Metrics to monitor:

- Redis publish latency
- Database write latency
- Event processing success rate
- Transaction commit time

---

## Performance optimization

### Redis optimization

1. **Connection pool configuration**:

```go
&redis.Options{
    PoolSize:     10,
    MinIdleConns: 5,
    MaxRetries:   3,
}
```

2. **Batch sending**: prefer `BroadcastNostrEvents` for multiple events

### Database optimization

1. **Batch insert**: use `CreateInBatches` for large numbers of events
2. **Indexes**: make sure the `relay.event` table has suitable indexes
3. **Connection pool**: configure the database connection pool appropriately

### Transaction optimization

1. **Transaction granularity**: put event handling at the end of the business transaction
2. **Error handling**: make sure the whole transaction is rolled back when event handling fails
3. **Timeouts**: set a suitable timeout for long transactions

---

## TODO

- [ ] Add an event retry mechanism
- [ ] Implement event priority handling
- [ ] Add statistics and monitoring of event processing
- [ ] Consider compressed storage of events
- [ ] Implement an event cleanup policy

---

_📝 To update this document, submit a pull request_
