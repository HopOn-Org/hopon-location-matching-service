-- Standalone Redis only. All decisions and writes occur in one script.
-- KEYS: state, driver lease, ride lease, current available H3 index, deadlines.
-- ARGV: driver, ride, vehicle, type, token, lease ms, GPS age ms,
--       expected cell, resolution, future skew ms, minimum state TTL ms.
-- Codes: 0 created, 1 reused, 2 unavailable, 3 driver locked, 4 ride locked,
--        5 vehicle/eligibility changed, 6 stale GPS, 7 cell changed,
--        8 missing/stale index membership, 9 inconsistent state.
local function rejected(code) return {code, "", "0"} end

-- Validate types before any mutation: Lua runtime errors do not undo writes.
for i = 1, 6 do
    local kind = redis.call("TYPE", KEYS[i]).ok
    local expected = "hash"
    if i == 4 or i == 5 then expected = "zset" end
    if kind ~= "none" and kind ~= expected then return rejected(9) end
end

-- Optional dispatch lease fences worker reservations; standalone reservation API remains supported.
if ARGV[12] and ARGV[12]~="" then
 if redis.call("GET",KEYS[8])~=ARGV[12] or redis.call("HGET",KEYS[7],"status")~="SEARCHING" then return rejected(4) end
end
-- Pending/confirmed assignment ownership outlives temporary reservation keys.
if redis.call("EXISTS", KEYS[6]) == 1 then return rejected(4) end
local clock = redis.call("TIME")
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
if redis.call("HEXISTS",KEYS[1],"online_session_id")==1 and tonumber(redis.call("HGET",KEYS[1],"online_session_expires_at_ms") or "0")<=now then return rejected(2) end
if ARGV[13]=="true" and redis.call("HEXISTS",KEYS[1],"online_session_id")==0 then return rejected(2) end
local leaseMs = tonumber(ARGV[6])
local ageMs = tonumber(ARGV[7])
local skewMs = tonumber(ARGV[10])
local stateTTL = tonumber(ARGV[11])
if not leaseMs or leaseMs < 1 or leaseMs > 30000 or not ageMs or ageMs < 1
    or not skewMs or skewMs < 0 or not stateTTL or stateTTL < leaseMs then
    return rejected(9)
end

local driverLeaseExists = redis.call("EXISTS", KEYS[2]) == 1
local rideLeaseExists = redis.call("EXISTS", KEYS[3]) == 1
local ownerRide = redis.call("HGET", KEYS[2], "ride_id")
local ownerDriver = redis.call("HGET", KEYS[3], "driver_id")

if driverLeaseExists or rideLeaseExists then
    if ownerRide == ARGV[2] and ownerDriver == ARGV[1] then
        local token = redis.call("HGET", KEYS[2], "reservation_id")
        local expiry = tonumber(redis.call("HGET", KEYS[2], "expires_at_ms") or "0")
        if token and token ~= "" and token == redis.call("HGET", KEYS[3], "reservation_id")
            and redis.call("HGET", KEYS[2], "vehicle_id") == ARGV[3]
            and redis.call("HGET", KEYS[2], "vehicle_type") == ARGV[4]
            and redis.call("HGET", KEYS[1], "vehicle_id") == ARGV[3]
            and redis.call("HGET", KEYS[1], "vehicle_type") == ARGV[4]
            and redis.call("HGET", KEYS[1], "matching_eligible") == "true"
            and redis.call("HGET", KEYS[1], "availability") == "RESERVED"
            and redis.call("HGET", KEYS[1], "reservation_id") == token
            and redis.call("HGET", KEYS[1], "reserved_ride_id") == ARGV[2]
            and tonumber(redis.call("HGET", KEYS[1], "reservation_expires_at_ms") or "") == expiry
            and tonumber(redis.call("ZSCORE", KEYS[5], ARGV[1]) or "") == expiry
            and expiry and expiry > now
            and redis.call("PTTL", KEYS[2]) > 0 and redis.call("PTTL", KEYS[3]) > 0 then
            -- Idempotency does not extend the original lease.
            return {1, token, tostring(expiry)}
        end
        return rejected(9)
    end
    -- A ride-level conflict is terminal even if this driver is also locked.
    if ownerDriver and ownerDriver ~= ARGV[1] then return rejected(4) end
    if ownerRide and ownerRide ~= ARGV[2] then return rejected(3) end
    return rejected(9)
end

if redis.call("HGET", KEYS[1], "availability") ~= "AVAILABLE" then return rejected(2) end
if redis.call("HEXISTS",KEYS[1],"assignment_pending")==1 or redis.call("HEXISTS",KEYS[1],"active_ride_id")==1 then return rejected(9) end
-- Legacy or corrupt ownership must be reconciled, never overwritten.
if redis.call("HEXISTS", KEYS[1], "reservation_id") == 1
    or redis.call("HEXISTS", KEYS[1], "reserved_ride_id") == 1
    or redis.call("HEXISTS", KEYS[1], "reservation_expires_at_ms") == 1 then return rejected(9) end
if redis.call("HGET", KEYS[1], "vehicle_id") ~= ARGV[3]
    or redis.call("HGET", KEYS[1], "vehicle_type") ~= ARGV[4]
    or redis.call("HGET", KEYS[1], "matching_eligible") ~= "true" then
    return rejected(5)
end
if redis.call("HGET", KEYS[1], "h3_cell") ~= ARGV[8]
    or redis.call("HGET", KEYS[1], "h3_resolution") ~= ARGV[9] then return rejected(7) end

local gps = tonumber(redis.call("HGET", KEYS[1], "updated_at") or "")
local lat = tonumber(redis.call("HGET", KEYS[1], "lat") or "")
local lng = tonumber(redis.call("HGET", KEYS[1], "lng") or "")
if not gps or gps ~= gps or gps < now - ageMs or gps > now + skewMs
    or not lat or lat ~= lat or lat < -90 or lat > 90
    or not lng or lng ~= lng or lng < -180 or lng > 180 then return rejected(6) end
local score = tonumber(redis.call("ZSCORE", KEYS[4], ARGV[1]) or "")
if not score or score ~= score or score < now - ageMs or score > now + skewMs then return rejected(8) end

local expiry = now + leaseMs
redis.call("HSET", KEYS[2], "ride_id", ARGV[2], "reservation_id", ARGV[5],
    "vehicle_id", ARGV[3], "vehicle_type", ARGV[4], "expires_at_ms", tostring(expiry))
redis.call("PEXPIREAT", KEYS[2], expiry)
redis.call("HSET", KEYS[3], "driver_id", ARGV[1], "reservation_id", ARGV[5])
redis.call("PEXPIREAT", KEYS[3], expiry)
redis.call("HSET", KEYS[1], "availability", "RESERVED", "availability_intent", "AVAILABLE",
    "reservation_id", ARGV[5], "reserved_ride_id", ARGV[2], "reservation_expires_at_ms", tostring(expiry))
redis.call("ZADD", KEYS[5], expiry, ARGV[1])
redis.call("ZREM", KEYS[4], ARGV[1])
local ttl = redis.call("PTTL", KEYS[1])
-- Preserve a persistent hash; extend only an existing finite TTL.
if ttl >= 0 and ttl < stateTTL then redis.call("PEXPIRE", KEYS[1], stateTTL) end
redis.call("PUBLISH", "hopon:driver:changes", cjson.encode({
    type = "driver_availability_updated", driver_id = ARGV[1], h3_cell = ARGV[8]
}))
return {0, ARGV[5], tostring(expiry)}
