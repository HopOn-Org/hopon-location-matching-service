# Passenger live driver updates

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
