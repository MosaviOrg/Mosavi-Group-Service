# Mosavi-Group-Service

The group chat service of Mosavi: a microservice written in Go on top of the Gin framework, with a dependency injection architecture and a modular design. It handles group creation, membership, group keys ("genkey"), group metadata, group notices and group owner transfer, and it publishes Nostr events and push messages (Switchboard) for every change.

---

## Tech stack

- **Go**: see `go.mod` for the required version
- **Web framework**: Gin
- **Dependency injection**: Uber-go/fx
- **Database**: PostgreSQL (GORM)
- **Cache**: Redis
- **Logging**: Zap (JSON lines on stderr)

## Architecture overview

```
main.go              entry point (go run .)
cmd/server/          server start-up (fx application)
internal/server/     HTTP server, router and middlewares
internal/controller/ HTTP handlers (request parsing, Swagger annotations)
internal/service/    business logic (groups, members, admins, genkeys, notices, owner transfer, sync)
internal/repo/       database access (GORM)
internal/model/      configuration, GORM models, request / response / DTO structs, error codes
internal/infra/      infrastructure clients (database, Redis, transactions)
internal/constants/  constants (routes, actions, limits, error messages)
docs/                generated Swagger documentation
```

## Quick start (local build and run)

1. Install Go (the version required by `go.mod`).
2. Create the configuration file `env.toml` from the sample (see [Configuration](#configuration)):

   ```bash
   cp env.toml.sample env.toml
   ```

3. (Optional) Regenerate the Swagger documentation before running the project:

   ```shell
   # run only once to install the tool
   go install github.com/swaggo/swag/cmd/swag@latest

   swag init -g ./internal/server/http/create.go -o ./docs
   ```

4. Build and run:

   ```bash
   go build ./...
   go run .
   ```

After the application has started, the Swagger UI is available at http://localhost:9004/groups/swagger/index.html

Useful `make` targets: `make build`, `make test`, `make lint`, `make fmt`, `make vet`, `make swag` (run `make help` for the full list).

## Configuration

The configuration is read from `env.toml` (see `env.toml.sample` for every key, all values in the sample are placeholders). The definition of the configuration structure is in `internal/model/env.go`.

### Database configuration

**Important**: the database must share the same PostgreSQL instance with the Relay service.

```toml
# env.toml
[dbConfig]
Host = "same-as-relay-db-host"
Database = "same-as-relay-db-name"    # must be the same as the Relay
Schema = "mosavi_group"
```

The relay schema that stores Nostr events can be set with `RelaySchema` (the default is `relay`).

### Redis configuration

**Important**: the Redis database number must be the same as the one of the Relay service.

```toml
# env.toml
[redisConfig]
Host = "same-as-relay-redis-host"
DB = 0                                # must be the same as the Relay
```

### Nostr event system

- Uses a Redis Pub/Sub architecture instead of WebSocket
- Events are stored in the `relay.event` table
- Supports transaction-level data consistency

See: [Nostr event system design](docs/NOSTR_EVENT_SYSTEM.md)

### Check of the client eventList

Group requests carry an `eventList` that this service writes straight into the relay's `event` table and broadcasts,
without the relay's own ingest checks. The Mosavi clients put only group notifications there: kind 1059 gift wraps
(NIP-59), signed with a one-time random key and addressed (`p` tag) to a generation of the group key (the current one,
or the new one written by the same request). Before anything is stored, every event is checked:

- at most 10 events per request, each at most 1 MiB of JSON;
- kind 1059 only;
- the `id` matches the recomputed id and the signature is valid;
- there is at least one `p` tag, and every `p` tag is a group key public key recorded in the change log of this group
  (including a new generation written by the same request).

The `pubkey` of a gift wrap is a one-time key, so it cannot be bound to the caller; the real author is inside the
encrypted seal and is verified by the receiving clients.

| Setting (`Basic`) | Environment variable (takes precedence) | Default | Meaning |
|---|---|---|---|
| `EventListCheckMode` | `GROUP_EVENTLIST_CHECK_MODE` | `enforce` | `enforce`: one failing event rejects the whole request with **6400** (`eventList: event N rejected: <reason>`); the transaction is rolled back and nothing is stored or broadcast. `report`: failing events are only logged (warning `eventList check (report)` with the group id, event id, reason, kind, client OS / version and the shortened caller pubkey) and are stored as before; use it for a while when existing clients or imported groups might fail the check. `off`: no check. Startup fails on any other value |

When a group imported from another system has no `gen_pubkey` in its change log, its notifications fail the recipient
check; run with `report` first and look for `p tag is not a key of this group` before switching to `enforce`.

The count limit (10 events) is also checked when the request is parsed, before any other work, in every mode (see
below).

### Request size limits

Every request is checked before any database, Redis or signature work; a request above a limit gets **6400** with the
reason in `msg`:

- the request body (as sent, encrypted or not): at most `MaxRequestBodyBytes`, `request body too large (max N bytes)`.
  A larger `Content-Length` is refused without reading the body; a chunked body is cut off at the limit. The default
  (16 MiB) covers everything the other limits allow (3000 members with their keys and 10 events of up to 1 MiB each,
  encrypted); the apps send far less;
- `eventList` of every route: at most 10 events, `eventList: too many events (max 10)`;
- `groupList` of `genkey/list`, `metadata/list`, `member/list`: at most `MaxSyncGroupListItems` (the apps list every
  group they hold a key for, including groups they have left), `groupList: too many groups (max N)`;
- `groupList` of `upgrade`: at most `MaxUpgradeGroupListItems` (the apps build it from `latestGenkey/list`, which also
  returns groups the caller has left);
- member lists that are not already limited by their route (`inviteeGenkeyList` of `member/invite`, `memberGenkeyList`
  of `member/quit`, `owner/change/:apply_id` and `joinRequests/handle`, `rejectList`): at most 3000 (the group member
  limit);
- `noticeIds` of `removeNotices`: at most 100, the most group notices a user holds (older ones are removed when a new
  one is stored), `noticeIds: too many notices (max 100)`; the apps send one id, or none to clear all.

| Setting (`Basic`) | Default | Meaning |
|---|---|---|
| `MaxRequestBodyBytes` | `0` = 16 MiB | largest request body in bytes; negative = unlimited |
| `MaxSyncGroupListItems` | `0` = 10000 | longest `groupList` of the sync lists; negative = unlimited |
| `MaxUpgradeGroupListItems` | `0` = 10000 | longest `groupList` of `upgrade`; negative = unlimited |

A gateway in front of the service may set its own, smaller body limit.

### Switch: disable joining without review

| Setting | Default | Deployments that set it |
|---|---|---|
| `Basic.NoReviewJoinDisabled` | `false` (false when not configured) | Set to `true` only in the configuration of the deployments that must disable joining without review (`ENV_CONTENTS` JSON / `[basic]` of `env.toml`, or the environment variable `GROUP_NO_REVIEW_JOIN_DISABLED`, which takes precedence) |

- `false`: groups may be created with `requireReview=false`, and such groups can be joined directly.
- `true`:
  - `requireReview=false` in group creation / `metadata/update` returns **6631** (`groups without join review are disabled, requireReview must be true`).
  - `encryptedGenkeyWithClientKey` in every request is ignored: it is not saved to `group_client_gen_keys`, and it is not echoed in the `metadata/update` response / push.
  - `member/join` (QR code / group card) of a no-review group writes a review request instead and returns `{"state":"applied"}`; the group owner / admins approve it with the existing `joinRequests/handle`. `member/join/genkey` returns 6610 (no join ticket, see below), or 6400 `group requires review` when `Basic.JoinGenkeyTicketDisabled=true`.
  - An admin leaving a no-review group (`member/quit`) no longer needs `encryptedGenkeyWithClientKey`.
  - One line `Basic.NoReviewJoinDisabled=true` is printed at startup.
- Rollback: set it back to `false`. While the switch is `true` no `group_client_gen_keys` records are written, so for groups without such a record, joining by code fails until the next generation change of the group or until an admin disables review again.

### Join ticket and join rate limit

- When `member/join` verifies the invitation signature of a no-review group and returns `{"state":"pending"}`, it stores
  a join ticket for `(groupId, applicant pubkey)` in Redis (30 minutes, `gs:join:ticket:*`).
- `member/join/genkey`: a new member must hold a ticket, otherwise **6610** is returned (the same as an expired
  invitation). This check runs before the group state and version checks, so a caller without a ticket learns neither
  the current version nor whether the group exists. Members already in the group can retry without a ticket. The ticket
  is deleted after a successful join.
- Rate limit: when one pubkey joins (or applies to) more **distinct groups** per hour than allowed, `member/join` /
  `member/join/genkey` return **6633** (`too many groups joined recently, please try again later`). Retrying the same
  group does not count again. On a Redis error the rate limit lets the request through, the join ticket does not.
- All rate limits of this section and the next run after the other checks of a request (invitation, membership,
  permissions, group state), so a request rejected by those checks uses up nobody's quota. All counters of one request
  are checked and updated in one atomic Redis script (Lua): a request over any limit counts nowhere. A counted entry is
  never taken back, so a request that passed every check and then fails at commit (rare) still counts; taking entries
  back would let concurrent requests undo each other's counts. A Redis that refuses scripts behaves like a Redis error
  (the rate limits let requests through).

| Setting (`Basic`) | Environment variable (takes precedence) | Default | Meaning |
|---|---|---|---|
| `JoinGenkeyTicketDisabled` | `GROUP_JOIN_GENKEY_TICKET_DISABLED` | `false` (check on) | emergency fallback only; `true` restores the behaviour without tickets |
| `JoinRateLimitDisabled` | `GROUP_JOIN_RATE_LIMIT_DISABLED` | `false` (limit on) | |
| `JoinRateLimitPerPubkeyHourly` | — | `0` = 10 | negative = unlimited |
| `JoinRateLimitPerIPHourly` | — | `0` = unlimited | the IP is gin's `ClientIP()`, which by default also reads `X-Forwarded-For` / `X-Real-IP`; behind the gateway it may be the gateway's address for every user. Enable it only when the real client IP reaches this service reliably |

### Invite rate limit (member/invite, and the sharer of member/join for no-review groups)

- `member/invite` (member invitation of a no-review group) first checks that the operator is a member of the group
  (non-members always get 6604, so they learn neither the current version through 6621 nor whether the group requires
  review or is disbanded), then counts regular members; above the limit it returns **6634**
  (`too many invitations recently, please try again later`) and nobody of the batch joins.
- The no-review branch of `member/join` counts per **sharer** (invitation signer) before it hands out the group key
  encrypted with CLIENT_KEY; above the limit it returns **6634**. The sharer count is separate from the inviter count of
  `member/invite` (same limit), so people joining through a member's shared invitation cannot block that member's own
  invitations.
- The group owner and admins (`groups.owner_pubkey` / `groups.admin_list`) are not limited, and their invitations do
  not count for the invitee either. A repeated element does not count again (a retry after a version conflict is not
  affected). On a Redis error the request is allowed.
- Known limit of the design: the per-invitee count can be filled by a regular member who actually adds someone to many
  groups; that person then cannot be added by other regular members for the rest of the hour (owners / admins and
  joining by QR code are not affected).
- Every time the no-review branch hands out the group key, one log line `client genkey issued` is written (sharer and
  applicant shortened), to spot applicants that take the key without joining.
- These limits cannot stop a member from handing out no-review group keys entirely; only disabling joining without
  review (`Basic.NoReviewJoinDisabled`, above) does that.

| Setting (`Basic`) | Environment variable (takes precedence) | Default | Meaning |
|---|---|---|---|
| `InviteRateLimitDisabled` | `GROUP_INVITE_RATE_LIMIT_DISABLED` | `false` (limit on) | emergency fallback |
| `InviteRateGroupsPerInviterHourly` | — | `0` = 10 | distinct groups one regular member is involved in per hour as inviter, and separately as sharer; negative = unlimited |
| `InviteRateInviteesPerInviterHourly` | — | `0` = 50 | people one regular member adds through member/invite per hour (deduplicated by group + invitee); negative = unlimited |
| `InviteRateGroupsPerInviteeHourly` | — | `0` = 10 | distinct groups one pubkey is added to through member/invite per hour; negative = unlimited |

### Group creation limits

`create` adds every listed pubkey to the new group at once, without their consent. Repeated creates could push a chosen
pubkey towards the limit of 5000 groups, after which it can no longer join or be added to any group. Creation is
therefore limited **per creator**; it uses up nothing that belongs to the people listed (their `member/invite` count
stays untouched, and owners / admins can still add them):

- at most `CreateRateGroupsPerCreatorHourly` groups per creator and hour, above that **6635** (`too many groups created
  recently, please try again later`). Counted like the other rate limits: after every other check of the request, in
  one atomic Redis script, never taken back; the same seed again (a retry) does not count again; on a Redis error the
  request is allowed;
- at most `MaxOwnedGroupsPerPubkey` active (not disbanded) groups owned, above that **6616** (`user owned group limit
  exceeded`); the same cap applies when accepting an owner transfer. It is counted inside the create (or acceptance)
  transaction under a per-owner PostgreSQL advisory lock, so concurrent requests for one pubkey cannot together exceed it;
- at most `CreateMaxInitialMembers` members (creator included) in one `create`, above that **6625** (`batch operation
  size limit exceeded`). The Mosavi apps let the creator pick at most 50 people per batch (remote config
  `batch_member_max_count`); if you raise that, raise this limit too.

Known limitation (not fixed): all three limits are per creator key, and keys are free. One person who generates many
keys gets a fresh hourly rate, owned-group cap and member allowance with each of them, and every key can add the same
pubkey to new groups. The limits therefore slow down pushing a pubkey towards the 5000-group limit, but they do not stop
someone who uses many keys. Closing it needs a consent step (the person accepts before being added), which the protocol
does not have.

| Setting (`Basic`) | Environment variable (takes precedence) | Default | Meaning |
|---|---|---|---|
| `CreateRateLimitDisabled` | `GROUP_CREATE_RATE_LIMIT_DISABLED` | `false` (limit on) | emergency fallback |
| `CreateRateGroupsPerCreatorHourly` | — | `0` = 20 | groups one pubkey may create per hour; negative = unlimited |
| `CreateMaxInitialMembers` | — | `0` = 200 | members one `create` may list; negative = only the group member limit (3000) |
| `MaxOwnedGroupsPerPubkey` | — | `0` = 5000 | active groups one pubkey may own; negative = unlimited |

### Required: owner transfer validity

`Basic.OwnerTransferExpirationSec` (seconds) has no default. Set it (the sample uses `604800`, 7 days); with `0` a group
owner transfer request expires as soon as it is created.

### Optional integrations

Both are optional; the service runs without them.

- **Push server** (`[pushServer] BaseUrl`, `PushGroupMessage`): mobile push for group owner transfers (requested,
  accepted, rejected, expired). No push server is published with Mosavi; any HTTP service can take its place. The
  service sends `POST BaseUrl + PushGroupMessage` with a JSON body
  `{"msgType":int,"chatType":int,"chatId":"<group id>","username":"<title>","content":"<English text>","extra":"<JSON string>","eventId":"","members":[],"shouldRing":false}`,
  where `extra` is `{"pubkey":"<recipient pubkey>","message":{"<language>":{"title":"...","body":"..."}}}` (texts in
  `internal/constants/notification_constants.go`), with the header `pubkey` set to the acting user when known, and
  expects HTTP 200. When the keys are empty no mobile push is
  sent; the in-app notice and the WebSocket push still happen.
- **Mosavi-Api-Service lookup** (`Basic.MossApiBaseURL` and the other `MossApi*` keys, `MossGroupEphemeralConfigPath`,
  `MossGatewayBaseUrl`): during `POST /v1/groups/upgrade`, a group whose metadata has no burn-after-reading value gets
  it from `GET MossApiBaseURL + MossGroupEphemeralConfigPath + "/<group id>"` of Mosavi-Api-Service. The request is
  signed like an app request (timestamp from Mosavi-Gateway-Service `MossGatewayBaseUrl + MossApiTimeStampPath`,
  key and token from `MossApiRequestPubkey` / `MossApiRequestPrikey` / `MossApiRequestToken`). Mosavi-Api-Service
  answers this route only for trusted service keys: `MossApiRequestPubkey` must equal its `[Relays] MossApiRequestPubkey`
  or be listed in its `[Basic] TrustedServicePubkeys`. When the keys are empty or the call fails, burn-after-reading is
  stored as disabled. The key names keep their historical prefix.

### Emergency switches

| Setting | Environment variable (takes precedence) | Default | Effect when `true` |
|---|---|---|---|
| `Basic.GroupSyncMemberCheckDisabled` | `GROUP_SYNC_MEMBER_CHECK_DISABLED` | `false` | `metadata/list` and `member/list` no longer check that the caller is or was a member |
| `Basic.GroupUpgradeAuthCheckDisabled` | `GROUP_UPGRADE_AUTH_CHECK_DISABLED` | `false` | `groups/upgrade` no longer checks the caller |
| `Basic.JoinGenkeyTicketDisabled` | `GROUP_JOIN_GENKEY_TICKET_DISABLED` | `false` | `member/join/genkey` no longer requires a join ticket |
| `Basic.JoinRateLimitDisabled` | `GROUP_JOIN_RATE_LIMIT_DISABLED` | `false` | no join rate limit |
| `Basic.InviteRateLimitDisabled` | `GROUP_INVITE_RATE_LIMIT_DISABLED` | `false` | no invite rate limit |
| `Basic.CreateRateLimitDisabled` | `GROUP_CREATE_RATE_LIMIT_DISABLED` | `false` | no per-creator rate limit on `create` |

Keep them `false`; they only restore older behaviour. Other optional keys (`MinAppVersion`, `MosaviServiceNesc`,
`dbConfig.RelaySchema`) are described in `env.toml.sample`.

### Log level and format

The log level and format are configured in `[basic]` (`env.toml` or `ENV_CONTENTS`) and take effect when the
configuration has been read:

| Setting (`Basic`) | Default | Meaning |
|---|---|---|
| `LogLevel` | `info` | `debug`, `info`, `warn` or `error`. `debug` adds per-request details (request summaries, every Switchboard message, every database step); use it only while investigating |
| `LogFormat` | `json` | `json` (one JSON object per line) or `console` (human-readable, for local development) |

The environment variable `LOG_LEVEL` overrides `LogLevel`. An unknown value falls back to the default and logs a
warning at start-up.

## API overview

The endpoints are registered under the `/v1` prefix (internal service-to-service endpoints under `/internal/v1`); see the routes in `internal/constants/route_constants.go`. The endpoints are grouped as follows:

| Area | Examples |
|---|---|
| Group | create group, update metadata, disband, upgrade |
| Members and admins | add / remove members, invite without review, leave, join by QR code, add / remove admins, change nickname |
| Join requests | list join requests, approve / reject |
| Group owner transfer | request, accept / reject / cancel |
| Data synchronization | genkey list, metadata list, member list, single-group sync, latest genkey |
| Group notices | get notices, delete notices |
| Internal | active member list (service-to-service), scheduled expiry scan of owner transfers |

For details see:

- [API reference](docs/API_REFERENCE.md)
- [Data synchronization APIs](docs/DATA_SYNC_APIS.md)
- [Nostr event system design](docs/NOSTR_EVENT_SYSTEM.md)
- [Database ER diagram](docs/design/ER.md)

The generated Swagger documentation is in `docs/` (`docs.go`, `swagger.json`, `swagger.yaml`).

## Health check

After the service has started, the service status can be checked with:

```bash
curl http://localhost:9004/health
```

## Logging

The service logs with Zap: one JSON object per line on stderr (`LogFormat = "console"` for local development).

- Levels: `error` is a server-side fault that needs an operator (database or Redis failure, unexpected internal
  error, recovered panic), logged once where the request or job ends, with a stack trace; `warn` is a degraded but
  handled situation (a push that could not be delivered, a fallback); `info` is start-up, shutdown, the effective
  configuration and state changes such as a group being created or disbanded; `debug` is per-request and
  per-message detail.
- A request refused for a client reason (invalid parameters, version mismatch, not a member, permission, limits,
  rate limits) is logged once, at `debug` (64xx, 6621) or `info` (other 66xx), never at `error`.
- Slow database statements (over 200 ms) and database errors are logged at `warn` without their parameter values.
- Logs never contain full public keys (first 4 + last 4 characters only), IP addresses, keys, tokens, signatures,
  request or response bodies or message content; database and network errors are logged without connection details.
- Trace-Id and Root-Trace-Id are read from the HTTP headers.

### Trace ID mapping

```
HTTP Header "Trace-Id"       -> log field trace.id
HTTP Header "Root-Trace-Id"  -> log field root.trace.id
```

### Log format example

```json
{"level":"info","ts":"2026-01-08T13:57:56.912+0900","caller":"controller/group.go:82","msg":"[Controller] CreateGroup - group created, GroupID=...","trace.id":"abc-123","root.trace.id":"def-456"}
```

## Testing

```bash
make test-unit          # unit tests (internal/...)
make test               # go test ./... (no external services needed)
make test-integration   # integration tests (need PostgreSQL / Redis and a running service)
```

- Unit tests under `internal/` need no external services.
- Tests that need PostgreSQL read the connection string from the environment variable `GS_TEST_PG_DSN` (point it to a dedicated test database) and are skipped when it is not set.
- Tests under `test/` carry the `integration` build tag (`go test -tags integration ./test/...`) and need `env.toml`, a running service, a database and Redis; see `test/integration/README.md` for details. Tests under `tests/integration/` that need a database are skipped when it is not configured.
- API tests: `tests/api` (Postman / Newman collections), `tests/hurl` (Hurl), `tests/performance` (k6).

## Use with the Mosavi backend

- Create the PostgreSQL schema named in `dbConfig.Schema` (`mosavi_group`) before the first start; the tables are
  created at startup. The service also reads the relay's event table (`dbConfig.RelaySchema`, default `relay`).
- `[switchboard] SwitchboardCategory` is required: the service does not start without it. It is also the category
  of the pushes sent to clients; the Mosavi apps expect `group-chat`. Messages from Switchboard and pushes to clients
  both go through Redis streams in `redisConfig.SwitchboardDB`.
- `redisConfig.DB` must be the Redis database the relay uses; `redisConfig.SwitchboardDB` is the one
  Mosavi-WsGateway-Service reads pushes from (`GW_PUSH_REDIS_URL`).
- Requests need the `Pubkey` header. The client version (`User-Agent`) is not checked and every client is handled the
  same way: a request with `x-content-ek` is always decrypted and answered encrypted, and when `MosaviServiceNesc` is
  set every push to clients is encrypted for its recipient. The service does not verify signatures; run it behind
  Mosavi-Gateway-Service and keep its port on a private network.
- Listening address: the sample listens on `127.0.0.1:9004`, reachable only from the same host. The service trusts the
  `Pubkey` header (anyone who reaches the port can act as any user) and `/internal/v1/*` has no authentication, so
  bind another address (for example a private interface, or `0.0.0.0` inside a container) only on purpose, when the
  gateway runs on another host or container, and make sure that only the gateway and the services that call
  `/internal/v1/*` can reach the port (firewall, security group, container network).

A complete walk-through for all services is in [Running the Mosavi backend yourself](https://github.com/MosaviOrg/Mosavi-Gateway-Service/blob/main/docs/SELF_HOSTING.md).

## Trademarks

"Mosavi" and the Mosavi logo are trademarks and are not licensed under the AGPL. If you distribute a
modified version or run it as a public service, use your own name and logo so that it cannot be confused with the
official Mosavi service.

## License

Copyright (C) 2026 Mosavi

Mosavi-Group-Service is licensed under the [GNU Affero General Public License v3.0](LICENSE).
