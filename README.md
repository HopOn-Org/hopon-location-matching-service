# Passenger live driver updates

Native driver Online/Offline sessions and EMQX setup are implemented in
[Driver online sessions](docs/driver-online-emqx.md). With driver offers enabled,
GPS updates require a current server-authorized session; the vehicle-type-only
rules below describe legacy messages accepted when that integration is disabled.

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
Driver acceptance and confirmation are implemented in Step 10.6 below.

## Driver ride offers (Step 10.6)

`DriverOffers.Publish` takes a successful Step 10.4 reservation and the trusted
pickup location. It stores an offer until the reservation's Redis-time deadline.
No ownership token, driver UUID or vehicle UUID is serialized to the Driver App.
Pickup coordinates use `latitude` and `longitude`.

`GET /ws/v1/driver/offers` accepts a native WebSocket handshake with an
`Authorization: Bearer ...` header. Query-string credentials are rejected.
The JWT must have the configured issuer/audience, DRIVER role and Driver App
authorized client. Because the identity database's driver UUID differs from the
Keycloak subject, the verified token is used to resolve `/api/v1/drivers/me` at
Identity Service. Its returned driver/user association determines the private
channel; a driver ID from a WebSocket frame is never trusted. Identity mappings
are cached for at most one minute and never beyond token expiration. JWT checks
are repeated during the session; this is local JWT validation, not immediate
Keycloak session-revocation introspection.

The handler subscribes before replay, follows Gorilla's single-writer rule, and
reloads authoritative state on Pub/Sub invalidations and every five seconds.
Pub/Sub payloads are never forwarded to clients. This also replays PENDING or
CONFIRMED assignment state after reconnect. It has heartbeat/read deadlines,
frame/rate limits, bounded queues, an explicit browser-origin allowlist and a
1,000-connection cap per handler. Shutdown or failed authentication closes the
socket and unblocks its reader.

Messages:

| Direction | Type | Fields |
| --- | --- | --- |
| Server | `ride.offer` | `offer`: `offer_id`, `ride_id`, `pickup`, `expires_at` |
| Driver | `ride.offer.accept` / `ride.offer.reject` | `ride_id`, `offer_id` |
| Server | `ride.offer.pending` | `ride_id`, `offer_id` |
| Server | `ride.offer.accepted` / `ride.assigned` | `ride_id`, `offer_id` |
| Server | `ride.offer.rejected` / `ride.offer.error` | `ride_id`, `offer_id`, optional `error` |
| Server | `ride.offer.none` | Clear a previously displayed active offer |

Acceptance atomically creates `ride:<ride_id>:confirmation` and a due entry in
`hopon:assignments:pending` before contacting Ride Service. A provisional BUSY
state with `assignment_pending=1` protects the driver from expiry/reassignment.
Pending metadata and the driver hash persist without a TTL; MQTT GPS updates
preserve that protection. The normal reservation recovery cannot remove this
ownership. Ride-level reservation checks also reject pending/confirmed rides.

The service-account HTTP client uses client credentials, caches tokens, prevents
credential-bearing redirects, and calls the existing `/internal/v1/rides/{id}/assign`
endpoint with `driver_id`, `vehicle_id` and `Idempotency-Key`. Only HTTP 200 with
the matching persisted IDs and an assigned/active/completed status can confirm.
Timeouts, conflicts, cancellation and other failures stay pending for explicit
reconciliation; they never automatically free the driver. The retry worker runs
at startup and periodically on the existing shared Redis client. Successful
confirmation records `active_ride_id` and publishes a driver notification.
Confirmed receipts are retained for 24 hours; the actual ride lifecycle must
eventually release BUSY and clear `active_ride_id`.

Driver offers default to disabled so existing deployments require no new secrets.
Set these environment values in both API and worker when ready (no `.env` files
are modified by this implementation):

| Variable | Value/default |
| --- | --- |
| `DRIVER_OFFERS_ENABLED` | `true` to enable |
| `RIDE_SERVICE_URL` | Required trusted HTTPS base URL |
| `IDENTITY_SERVICE_URL` | Required trusted HTTPS base URL |
| `KEYCLOAK_ISSUER` | Required realm issuer |
| `KEYCLOAK_JWKS_URL` / `KEYCLOAK_TOKEN_URL` | Derived from issuer unless overridden |
| `KEYCLOAK_LOCATION_AUDIENCE` | Existing `KEYCLOAK_AUDIENCE`, otherwise `hopon-location-matching-service` |
| `KEYCLOAK_DRIVER_CLIENT_ID` | `hopon-driver-app` |
| `MATCHING_SERVICE_CLIENT_ID` | `hopon-location-matching-service` |
| `MATCHING_SERVICE_CLIENT_SECRET` | Required; inject from Secret Manager |
| `ASSIGNMENT_CONFIRMATION_RETRY_INTERVAL` | `5s` |
| `DRIVER_OFFER_ALLOWED_ORIGINS` | Empty; comma-separated actual Driver App origins only |

The Driver App token must include both the Location and Identity API audiences.
The service account must have MATCHING_SERVICE and the Ride API audience. No
deployed Keycloak configuration is changed automatically. Remote URLs require
HTTPS; local HTTP is allowed only for tests/development on localhost.

The companion Ride Service change makes identical assignment callbacks
idempotent, including concurrent retries, without treating CANCELLED or
NO_DRIVER_FOUND as confirmation. The companion native Driver App card uses its
existing token refresh flow, expiry countdown and accept/decline controls;
background push delivery and browser ticket authentication remain future work.

Step 10.7 connects the incoming matching queue, next-candidate dispatch,
no-driver callbacks, passenger cancellation, and confirmed-trip cleanup below.
Driver App availability-session integration must still be verified with the
deployed Identity and MQTT services before a live booking test. Deploy compatible reservation/offer scripts together after draining
older leases. No live callback, Keycloak configuration change or deployment is
performed by the test suite.

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
go test ./... -count=1
go test -race ./internal/application/usecase ./internal/adapters/inbound/websocket ./internal/adapters/outbound/redis ./internal/adapters/outbound/ride
```

The Redis/WebSocket integration test simulates a saved Ride Service assignment
whose callback response fails, then verifies pending replay, callback retry and
the eventual `ride.assigned` notification. Signed-JWT tests use a local JWKS and
Identity endpoint; production Keycloak/Ride Service end-to-end verification is
still required with your deployed audiences and credentials.

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
go test ./internal/adapters/outbound/redis -run 'TestReservationRepository|TestReservationLifecycle' -count=1 -v
go test -race ./internal/application/usecase ./internal/adapters/outbound/redis ./internal/adapters/inbound/scheduler
```


## Step 10.7 ? dispatch orchestration

Enable `DISPATCH_ENABLED=true` in **both** API and worker, alongside the existing
`DRIVER_OFFERS_ENABLED=true` settings. The API durably enqueues work before
returning 202. The worker uses the existing candidate search, Google Routes ETA,
ranking, reservation and offer use cases. It considers up to `SEARCH_MAX_RESULTS`
untried candidates geographically, then requests ETAs for a bounded shortlist.
Rejected and timed-out drivers remain in the ride's tried set.

| Setting | Default / requirement |
| --- | --- |
| `DISPATCH_ENABLED` | `false`; requires driver offers and callback credentials |
| `KEYCLOAK_RIDE_SERVICE_CLIENT_ID` | `hopon-ride-service`; incoming JWT `azp` |
| `GOOGLE_MAPS_API_KEY` | Required when dispatch is enabled |
| `DISPATCH_SEARCH_WINDOW` | `60s`, at most `10m` |
| `DISPATCH_RETRY_DELAY` | `2s` |
| `DISPATCH_MAX_ATTEMPTS` | `10`, at most `50` offers |
| `DISPATCH_CANDIDATE_LIMIT` | `10` road ETA candidates per pass |
| `DISPATCH_RADIUS_METERS` | `3000`, within `SEARCH_MAX_RADIUS_METERS` |
| `DRIVER_RESERVATION_TTL` | `20s`, at most `30s` |
| `SEARCH_MAX_RESULTS` | `50`, at least the dispatch candidate limit |
| `SEARCH_MAX_CELLS`, `SEARCH_MAX_CANDIDATES`, `SEARCH_TIMEOUT` | Existing search bounds, defaults `2000`, `2000`, `2s` |

The new internal endpoints require a signed Keycloak access token with the
Location API audience, the configured Ride Service client as `azp`, and the
`RIDE_SERVICE` role. Passenger and Driver App tokens cannot enqueue or cancel
backend matching. Driver WebSocket authentication still resolves the authenticated
Identity user to their actual driver ID.

```
POST /internal/v1/matches
POST /internal/v1/matches/{rideId}/cancel
```

The companion Ride Service exposes a `MATCHING_SERVICE` protected
`GET /internal/v1/rides/{rideId}/dispatch-state`. Its outgoing matching adapter
now obtains and caches client-credentials tokens. Configure `MATCHING_SERVICE_URL`,
`KEYCLOAK_TOKEN_URL`, `RIDE_SERVICE_CLIENT_ID`, and
`RIDE_SERVICE_CLIENT_SECRET` in Ride Service. Its service account needs the
Location API audience and `RIDE_SERVICE` role. In the reverse direction, Matching
Service needs the Ride API audience and `MATCHING_SERVICE` role. The old static
`MATCHING_SERVICE_TOKEN` is no longer used by Ride Service's API bootstrap.
No `.env` or deployed Keycloak settings are modified automatically.

Dispatch state uses `hopon:dispatch:<ride_id>:state` and `:tried`, the
`hopon:dispatch:events` stream and `hopon:dispatch:due` schedule. A unique worker
consumer ID is generated from hostname and random bytes. The consumer group
reclaims abandoned events with XAUTOCLAIM. Acknowledged events are deleted;
**this stream belongs exclusively to the dispatch worker consumer group**.
Malformed events are retained in the bounded `hopon:dispatch:dead-letter` stream.
Use standalone Redis with AOF and persistent storage for crash durability.
Multi-key scripts require a different slot layout before Redis Cluster support.

Active dispatches and active assignment receipts persist until reconciliation.
Completed records retain 24 hours of idempotency history. Scheduled work is not
removed until the next state is durable; expired worker locks fence reservation,
release and dispatch-state mutations. A crash between reservation and dispatch
attachment is recovered from the ownership hashes. A crash before publication
reuses the attached reservation. Cancellation tombstones block delayed starts;
Lua ownership checks also block cancelled offer creation, replay and acceptance.

Ride Service remains authoritative. The coordinator continues checking assigned
rides, so a missed cancellation notification or trip completion clears the same
ride's pending/confirmed BUSY lock. Terminal cleanup leaves the driver OFFLINE
and requires fresh online authorization before matching again. It never unlocks
a newer ride. The native Driver App handles `ride.cancelled` and `ride.completed`,
clears the offer card, and ignores late confirmation messages. The Passenger App
already polls Ride Service status and needs no protocol change.

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
$env:RUN_REDIS_INTEGRATION = "1"
$env:REDIS_URL = "redis://127.0.0.1:6399/0"
go test ./... -count=1
go test -race ./internal/application/usecase ./internal/adapters/inbound/scheduler ./internal/adapters/inbound/websocket ./internal/adapters/outbound/redis ./internal/adapters/outbound/ride ./internal/bootstrap
go vet ./...
go build ./cmd/api
go build ./cmd/worker
```

The Streams integration tests use database 14 on the mandatory dedicated local
Redis server, unique ride/driver keys, and deterministic candidate/ETA/Ride Service
ports; they do not flush databases or call deployed services. Other integration
tests exercise the real reservation and offer Lua scripts. Signed JWT tests use
a local JWKS server. Run the companion Ride Service tests and Driver App
`test:offers`, `typecheck` and `lint` checks as well.

Remaining deployment checks: real Keycloak client roles/audiences, Google Routes,
MQTT eligibility, and a passenger/driver booking on devices. Ride creation's
initial matching call and the post-commit cancellation notification remain
best effort in Ride Service; a PostgreSQL transactional outbox is still needed
to close the commit-before-notification crash gap. Existing dispatches reconcile
missed cancellation notifications, but a ride whose initial enqueue never arrives
cannot be discovered by the Redis worker. Persistent assignment conflicts stay
locked and logged for authoritative reconciliation rather than automatically
releasing a potentially assigned driver. Monitor callback errors, pending receipts,
due dispatches, dead letters, and Redis persistence before production rollout.
