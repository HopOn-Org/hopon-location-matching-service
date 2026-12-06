# Passenger live driver updates

Driver MQTT location and availability payloads now require `vehicle_id`
(a string or integer), uppercase `vehicle_type`, and boolean `matching_eligible`.
For example, a location payload is:

```json
{"latitude":6.9271,"longitude":79.8612,"recorded_at_ms":1795824000000,"vehicle_id":456,"vehicle_type":"TUK","matching_eligible":true}
```

An offline payload on `hopon/drivers/123/availability` is:

```json
{"status":"OFFLINE","event_at_ms":1795824001000,"vehicle_id":456,"vehicle_type":"TUK","matching_eligible":true}
```

These fields are stored in `driver:123:state`. A new vehicle location activates
the driver; an ineligible vehicle is excluded from the available index and search.
An explicit OFFLINE event removes index membership and retains the hash for
`REDIS_DRIVER_TTL` (default 60 seconds). Same-type location and availability events
are rejected without refreshing that TTL. A different type can replace the offline
vehicle immediately; its location activates it. Different-type events are rejected
while the stored vehicle is online. An availability-first switch clears the previous
vehicle's coordinates until the new location arrives. Existing timestamp checks
still apply. After expiry, either type can start again. This intentionally uses
vehicle types rather than session versions and accepts the limitations discussed:
same-type reconnects are blocked during retention, and a delayed different-type
event can be mistaken for a switch. MQTT publishers must send the new fields;
payloads omitting them are rejected. Public passenger messages are unchanged.

The API serves `GET /api/v1/drivers/live` as a WebSocket upgrade on the same
port as the REST API. Use `wss://` through your TLS reverse proxy and enable
WebSocket upgrades there. Supply `Authorization: Bearer <Keycloak access token>`;
the token must have the `PASSENGER` realm role. Connections close at token expiry;
refresh the token and reconnect. Tokens are never accepted in URL parameters.
Native mobile WebSocket clients can supply the header. Browser WebSocket APIs
cannot set it; browser support will require a separate ticket or cookie flow.
Browser origins currently must match the API host.

After the optional initial REST search, send:

```json
{"type":"subscribe","latitude":6.9271,"longitude":79.8612,"radius_meters":3000}
```

The server replies with `{"type":"subscribed","drivers":[...]}` containing
the authoritative snapshot for the area. Replace the map's marker set with this
snapshot to reconcile changes between REST and subscription. Each marker uses
the REST response format. A new subscription replaces the previous area; send
at most one subscription per second. Radius, cell and result limits use the
existing nearby-search configuration, and snapshots use `SEARCH_MAX_RESULTS`.

Subsequent messages are:

```json
{"type":"driver_location_updated","marker_id":"opaque-id","latitude":6.929,"longitude":79.862}
```

```json
{"type":"driver_removed","marker_id":"opaque-id"}
```

Upsert or animate markers by `marker_id`, and remove them on `driver_removed`.
IDs use the existing shared marker secret and rotate every 15 minutes; rotation
is represented by removals and new markers. Driver IDs and H3 cells stay internal.
Invalid subscriptions receive `{"type":"error","message":"..."}`. Malformed,
oversized or overly frequent messages close the connection. Reconnect and
resubscribe after a disconnect.

Accepted location and availability Lua updates atomically publish internal
notifications to Redis channel `hopon:driver:changes`. Each API instance has its
own subscriber and routes invalidations using the old and new H3 cells. Live
queries reuse the REST search's exact distance, availability and freshness checks.
Updates are coalesced to one refresh per second per connection; reconciliation
every five seconds handles stale drivers and missed Pub/Sub events. Redis Pub/Sub
is transient. Clients should clear stale markers when disconnected.

Connections have ping/pong liveness, write deadlines, a 1 KiB inbound message
limit and a cap of 1,000 concurrent live connections per API process. This initial
implementation re-runs a bounded nearby query per affected subscription; capacity
testing is needed before increasing that cap. No new environment variables are
required; API and worker must share Redis and H3 configuration.

## Matching pickup ETAs (Step 10.2)

`CalculatePickupETAs` enriches the Step 10.1 candidates with optional
`PickupETASeconds` and `PickupRoadDistanceMeters`, preserving input order and
leaving the input slice unchanged. Missing routes leave both fields nil.
Shortlist the nearest 10 candidates initially; both use case and adapter enforce
a hard maximum of 50 origins per call. No automatic retries or live API calls
occur during tests.

Construct `maps.NewGoogleETAProvider(serverSideAPIKey, timeout)` once and inject
it into `usecase.NewCalculatePickupETAs(provider)`. Pass the pickup and
`FindMatchingDriversResult.Candidates` to `Execute`. The adapter uses Google
Routes Compute Route Matrix with `DRIVE` and `TRAFFIC_AWARE`; DRIVE is an
approximation for TUK vehicles. The default HTTP timeout is four seconds.
Per-element failures remain unavailable; provider failures return an error.

Runtime bootstrap and environment loading are deferred to the matching workflow.
`GOOGLE_MAPS_API_KEY` and `GOOGLE_MATRIX_TIMEOUT` are intended configuration names,
but are not read by the current configuration loader. Enable Routes API and supply
a restricted server-side key when wiring it; never use a client app key.
No dispatch endpoint, ETA ranking, or reservations are added by this step.

Run `go test ./internal/application/usecase ./internal/adapters/outbound/maps`
for the offline use-case and HTTP adapter tests.

## Atomic reservations (Step 10.4)

Inject `redis.NewReservationRepository(sharedRedisClient)` into
`usecase.NewReserveDriver(repository, 20*time.Second, 30*time.Second)` and pass
the ranked candidates with the trusted ride UUID and requested vehicle type.
Candidate conflicts advance to the next driver; ride conflicts, inconsistent
state and infrastructure errors stop the operation. A reservation is a temporary
lease, not driver acceptance or a Ride Service assignment.

The Lua script rechecks current vehicle metadata, explicit eligibility, GPS
freshness, cell and available-index membership, then creates driver and ride
leases, sets `RESERVED`, removes H3 membership, and publishes the existing
availability notification. Same-pair retries reuse the token and expiry. The
lease is bounded to 30 seconds; the state hash is retained through the lease plus
60 seconds. The current multi-key layout requires standalone Redis.

Lease expiry removes the two temporary keys **without restoring availability**.
The Step 10.5 recovery worker reconciles the durable state and deadline index
before restoring availability. Driver offers remain a later workflow.

For real Redis tests, start an isolated instance (never the deployed Redis):

```powershell
docker run --rm --name hopon-redis-test -p 127.0.0.1:6399:6379 redis:7.4-alpine
```

In another PowerShell session:

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
go test ./internal/adapters/outbound/redis -run TestReservationRepository -count=1 -v
go test -race ./internal/application/usecase -run TestReserveDriver
```

Tests permit only `127.0.0.1:6399` or `localhost:6399`, use unique keys, and clean
up their own fixtures without flushing Redis. They cover driver and ride races,
concurrent retries, state rejection, MQTT guards, and expiry boundaries.

## Reservation release and recovery (Step 10.5)

Reservations also store `reserved_ride_id`, `reservation_id`, and
`reservation_expires_at_ms` in the driver hash and a driver deadline in
`hopon:reservations:deadlines`. These survive temporary lease-key expiry until
the state hash's normal TTL expires. The deadline index has no expiry; it is
cleaned by successful reconciliation or orphan cleanup.

`ReleaseDriverReservation` requires the exact ride, driver and owner token from
the trusted matching workflow. `RecoverExpiredReservations` uses Redis time and
processes a bounded batch. Both use the same atomic Lua finalization checks.
Late releases cannot unlock a newer reservation, and recovery never changes
`BUSY` to `AVAILABLE`. Drivers return to AVAILABLE only with AVAILABLE intent,
explicit verified eligibility, valid metadata/coordinates and fresh GPS;
otherwise a RESERVED driver becomes OFFLINE. Vehicle and event-order gates are
preserved when recording intent during RESERVED/BUSY. GPS and intent updates do
not shorten the reservation-protected state TTL.

The existing MQTT worker runs recovery immediately at startup and periodically,
sharing its Redis client, context, logger and joined shutdown. No additional
service is required. Optional environment overrides (defaults work without an
`.env` change):

| Variable | Default |
| --- | --- |
| `RESERVATION_RECOVERY_INTERVAL` | `2s` |
| `RESERVATION_RECOVERY_BATCH_SIZE` | `100` (maximum `500`) |
| `RESERVATION_MAX_GPS_AGE` | `SEARCH_FRESHNESS`, otherwise `30s` |

The reservation lease remains a constructor argument (recommended `20s`, maximum
`30s`); `DRIVER_RESERVATION_TTL` is not read until the dispatch workflow is wired.
Each recovery pass has a five-second timeout. Inconsistent entries are retained
for inspection and reported with driver IDs; recovery never guesses ownership.

Deploy compatible API/worker scripts together after draining Step 10.4 leases.
Older RESERVED hashes without ownership metadata/deadlines require separate
inspection and reconciliation; this worker deliberately does not unlock them.
This step does not implement driver acceptance or the transition to BUSY.

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
go test ./internal/adapters/outbound/redis -run 'TestReservationRepository|TestReservationLifecycle' -count=1 -v
go test -race ./internal/application/usecase ./internal/adapters/outbound/redis ./internal/adapters/inbound/scheduler
```
