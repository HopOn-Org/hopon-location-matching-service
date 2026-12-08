# Driver online sessions and EMQX

The Location & Matching API now implements:

```text
POST /api/v1/drivers/me/online
GET  /api/v1/drivers/me/online-session?online_session_id=...
POST /api/v1/drivers/me/offline
```

They use the Driver App's Keycloak access token, DRIVER role, Location audience
and configured Driver App client. Driver identity is resolved through Identity
Service, not supplied in the request body. Online and renewal read current
Identity eligibility and verify the selected approved vehicle belongs to that
driver. Request bodies accept only `vehicle_id` or `online_session_id` respectively.

Online returns the existing app contract: status AVAILABLE/BUSY, driver ID,
vehicle ID/type, an opaque online session ID and temporary MQTT credentials.
The session is stored at `driver:<driver_id>:online` with a 90-second sliding
lease. The native app renews approximately every 15 seconds and sends fresh GPS
approximately every 5 seconds. Renewals retain the same client ID/password.
Only fresh, authorized GPS adds the driver to an H3 available index.

Offline deletes that session and removes available index membership atomically.
RESERVED/BUSY remain protected and record OFFLINE intent. A stale offline request
cannot close a newer session; HTTP 409 lets the old app clear its local session.
Expired/revoked sessions cannot publish matching updates, reserve drivers, create
offers, or accept offers. Trip completion/cancellation invalidates online intent;
a fresh Online request can authorize a new session after cleanup.

The worker requires session IDs whenever `DRIVER_OFFERS_ENABLED=true`. Legacy
MQTT publishers without session IDs work only when that integration is disabled.
Coordinate API, worker and native app rollout; drain old reservations first.

## Required EMQX setup

The code supplies HTTP authentication and authorization callbacks for EMQX 5+.
The broker must be configured to call them; no deployed broker settings are
changed by the implementation. Use a deployed HTTPS Location API URL reachable
from EMQX. For local testing it must be reachable from the broker host.

Use EMQX Dashboard **Access Control → Authentication → Create → Password-Based
→ HTTP Server**. Set POST and move this authenticator before the existing worker
authentication provider. Non-driver client IDs return `ignore`, allowing the
existing worker provider to continue.

URL:

```text
https://YOUR-LOCATION-API/internal/v1/mqtt/authenticate
```

Headers:

```text
Content-Type: application/json
Authorization: Bearer YOUR-BROKER-CALLBACK-SECRET
```

Body template (these are literal EMQX placeholders):

```json
{
  "username": "${username}",
  "clientid": "${clientid}",
  "password": "${password}"
}
```

Then add an HTTP source under **Access Control → Authorization**, before other
authorization sources. Use POST, the same headers, and this URL:

```text
https://YOUR-LOCATION-API/internal/v1/mqtt/authorize
```

Body template:

```json
{
  "username": "${username}",
  "clientid": "${clientid}",
  "action": "${action}",
  "topic": "${topic}",
  "qos": "${qos}",
  "retain": "${retain}"
}
```

Disable authorization caching (`authorization.cache.enable = false`) so offline
and expired sessions are checked on the next operation. Disable authentication
caching if your edition exposes it. Set authorization's no-match behavior to
**deny**. Remove broad fallback allow-all rules and legacy driver credentials
that could bypass these checks. Retain an explicit worker-only provider/rule for
the existing backend subscriber; never distribute its credentials to the app.
HTTP failures can fall through to later EMQX providers, so that chain must also
default to deny. These settings are required to enforce the temporary credentials.

Valid driver credentials receive `result: allow`, `is_superuser: false`.
They can publish only non-retained messages to
`hopon/drivers/<their-driver-id>/location`. Subscriptions, wildcards, another
driver's topic and availability publishing are denied. Offline is an authenticated
HTTP operation instead. Credential expiry is the Redis lease, rechecked through
HTTP authorization and independently in worker Lua; renewing the lease does not
require a broker reconnect. No Keycloak or backend MQTT password is given to apps.

Protocol references: [EMQX HTTP authentication](https://docs.emqx.com/en/emqx/latest/guides/access-control/authn/http.html)
and [EMQX HTTP authorization](https://docs.emqx.com/en/emqx/latest/guides/access-control/authz/http.html).

## Callback secret and existing configuration

No `.env` files are edited. Online endpoints are wired with driver offers enabled
and use its existing Identity URL, issuer, audiences and Driver App client ID.

The broker callback secret is separate from app/internal tokens. Optionally set
`MQTT_AUTH_CALLBACK_SECRET` to a backend-only secret of at least 32 characters.
Otherwise it is deterministically derived from `MAP_MARKER_SECRET` using
HMAC-SHA256 with the context `hopon/emqx-callback/v1`.

From the repository root, with the same environment as the API, copy it directly
to your Windows clipboard:

```powershell
go run ./cmd/mqtt-auth-secret | Set-Clipboard
```

Paste it after `Bearer ` in both EMQX HTTP providers' Authorization headers.
Do not paste this secret into chat, screenshots, mobile configuration or Git.
All API replicas must use the same secret; update the broker headers if rotating
the root/override. The helper is operator-only and never runs during API startup.

MQTT driver passwords use a separate HMAC context and a random session ID.
`MQTT_DRIVER_CREDENTIAL_SECRET` can override their root; otherwise the existing
`MAP_MARKER_SECRET` is used with domain separation. The temporary password is
never stored in plaintext in Redis. `DRIVER_MQTT_URL` defaults to
`wss://hopon-mqtt.duckdns.org/mqtt`, matching the native app's trusted broker URL.
Changing brokers also requires updating that trusted app URL.

## Verification

```powershell
$env:HOPON_TEST_REDIS_ADDR = "127.0.0.1:6399"
go test ./... -count=1
go test -race ./internal/application/usecase ./internal/adapters/inbound/http ./internal/adapters/outbound/redis ./internal/adapters/outbound/identity
go vet ./...
go build ./cmd/api
go build ./cmd/worker
```

The dedicated Redis tests use unique keys without flushing databases. The HTTP
flow test uses Redis, Identity HTTP, real H3 indexing, the MQTT parser and actual
state Lua scripts. It exercises authorization, GPS indexing, renewal, revocation,
offline retries, wrong topics and broker callback authentication. Identity/JWT
signature policy is covered separately with local signed tokens/JWKS.

In Driver App, run `npm run test:tracking`, `npm run test:offers`,
`npm run typecheck`, and `npm run lint`.

After configuring EMQX and deploying compatible API/worker versions, verify on a
driver device: Online → temporary MQTT connection → GPS visible in Redis/H3;
Offline → immediate index removal; reconnect → fresh authorization; revoked
vehicle approval → renewal denied and GPS stopped. Confirm another driver's topic
and subscriptions are denied. Actual deployed EMQX and device verification remain
separate from the local automated tests.

## Online GPS works but no ride offer appears

Driver offers use a separate authenticated WebSocket at
`/ws/v1/driver/offers`. React Native Android automatically inserts an HTTPS Origin
header unless explicitly overridden. The native adapter sends `Origin: ""` so
the server's native-client policy accepts the handshake; browser origins still
require an explicit allowlist. The driver JWT remains required in Authorization.
Do not add a wildcard browser origin to work around a native handshake failure.

Reload the Driver App after updating `src/services/driver-offers.ts`, restart the
API to enable delivery logging, and wait for **Waiting for ride requests** in the
driver's ride-request card before creating a fresh passenger booking. Going
Online enables GPS separately and does not itself prove the offer socket connected.

The API now logs `Driver offer WebSocket connected`,
`Driver offer WebSocket rejected` (with a safe reason), and
`Driver ride offer sent` (with ride/driver IDs). Tokens, MQTT passwords, and
reservation ownership tokens are never included. Cancelled bookings are terminal
and will not send offers again after reconnecting.
