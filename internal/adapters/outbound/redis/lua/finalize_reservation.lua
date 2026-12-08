-- Worker release is fenced as well as dispatch-state writes.
if ARGV[10] and ARGV[10]~="" and redis.call("GET",KEYS[6])~=ARGV[10] then return -2 end
-- KEYS: driver state, driver lease, ride lease, current H3 index, deadlines.
-- ARGV: mode, driver, ride, token, expected cell, resolution, GPS age ms,
--       future skew ms, index TTL ms.
-- Codes: 0 available, 1 offline, 2 cleaned unchanged, 3 orphan,
--        4 not due, 5 not owner, 6 cell changed, 7 missing state, 8 inconsistent.
local mode, driver, ride, token = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
if mode ~= "release" and mode ~= "expire" then return 8 end
for i = 1, 5 do
    local kind = redis.call("TYPE", KEYS[i]).ok
    local expected = "hash"
    if i >= 4 then expected = "zset" end
    if kind ~= "none" and kind ~= expected then return 8 end
end
local age, skew, indexTTL = tonumber(ARGV[7]), tonumber(ARGV[8]), tonumber(ARGV[9])
if not age or age < 1 or not skew or skew < 0 or not indexTTL or indexTTL < 1 then return 8 end
local clock = redis.call("TIME")
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local deadline = tonumber(redis.call("ZSCORE", KEYS[5], driver) or "")
if mode == "expire" and (not deadline or deadline > now) then return 4 end
if redis.call("EXISTS", KEYS[1]) == 0 then
    if mode == "expire" then redis.call("ZREM", KEYS[5], driver); return 3 end
    return 7
end
local cell = redis.call("HGET", KEYS[1], "h3_cell") or ""
local resolution = redis.call("HGET", KEYS[1], "h3_resolution") or ""
if cell ~= ARGV[5] or resolution ~= ARGV[6] then return 6 end
local availability = redis.call("HGET", KEYS[1], "availability") or "OFFLINE"
-- A pending cross-service confirmation owns this driver, even if an old deadline reappears.
if redis.call("HGET", KEYS[1], "assignment_pending") == "1" then
    if mode == "release" then return 5 end
    return 4
end
local storedRide = redis.call("HGET", KEYS[1], "reserved_ride_id")
local storedToken = redis.call("HGET", KEYS[1], "reservation_id")
local expiry = tonumber(redis.call("HGET", KEYS[1], "reservation_expires_at_ms") or "")

-- Already-processed/legacy non-reserved state: remove only the stale deadline.
-- Never guess an owner or make an unowned RESERVED driver available.
if mode == "expire" and availability ~= "RESERVED" and not storedRide and not storedToken then
    redis.call("ZREM", KEYS[5], driver)
    return 3
end
if not storedRide or storedRide == "" or not storedToken or storedToken == "" then
    if mode == "release" then return 5 end
    return 8
end
if storedRide ~= ride or storedToken ~= token then return 5 end
if not expiry or expiry <= 0 or not deadline or deadline ~= expiry then return 8 end
if mode == "expire" and expiry > now then return 4 end
if mode == "release" and availability ~= "RESERVED" then return 5 end

-- Existing lease hashes must contain complete, matching ownership. A missing
-- token in a partially written/corrupt hash must not authorize its deletion.
if redis.call("EXISTS", KEYS[2]) == 1 then
    if redis.call("HGET", KEYS[2], "reservation_id") ~= token
        or redis.call("HGET", KEYS[2], "ride_id") ~= ride then return 8 end
end
if redis.call("EXISTS", KEYS[3]) == 1 then
    if redis.call("HGET", KEYS[3], "reservation_id") ~= token
        or redis.call("HGET", KEYS[3], "driver_id") ~= driver then return 8 end
end

local intent = redis.call("HGET", KEYS[1], "availability_intent") or "OFFLINE"
local eligible = redis.call("HGET", KEYS[1], "matching_eligible") == "true"
local vehicle = redis.call("HGET", KEYS[1], "vehicle_id") or ""
local category = redis.call("HGET", KEYS[1], "vehicle_type") or ""
local gps = tonumber(redis.call("HGET", KEYS[1], "updated_at") or "")
local lat = tonumber(redis.call("HGET", KEYS[1], "lat") or "")
local lng = tonumber(redis.call("HGET", KEYS[1], "lng") or "")
local compact = string.gsub(vehicle, "%-", "")
local validVehicle = #vehicle == 36 and #compact == 32 and string.match(compact, "^%x+$")
    and string.sub(vehicle, 9, 9) == "-" and string.sub(vehicle, 14, 14) == "-"
    and string.sub(vehicle, 19, 19) == "-" and string.sub(vehicle, 24, 24) == "-"
    and compact ~= "00000000000000000000000000000000"
local validCategory = #category <= 32 and string.match(category, "^[A-Z][A-Z0-9_]*$")
local fresh = gps and gps == gps and gps >= now - age and gps <= now + skew
local validPoint = lat and lat == lat and lat >= -90 and lat <= 90
    and lng and lng == lng and lng >= -180 and lng <= 180
local online=true
if redis.call("HEXISTS",KEYS[1],"online_session_id")==1 then online=tonumber(redis.call("HGET",KEYS[1],"online_session_expires_at_ms") or "0")>now end
local restore = online and intent == "AVAILABLE" and eligible and validVehicle and validCategory and fresh and validPoint

-- All validation precedes mutation. Never change BUSY/OFFLINE to AVAILABLE.
redis.call("HDEL", KEYS[1], "reserved_ride_id", "reservation_id", "reservation_expires_at_ms")
redis.call("DEL", KEYS[2], KEYS[3])
redis.call("ZREM", KEYS[5], driver)
redis.call("ZREM", KEYS[4], driver)
local code = 2
if availability == "RESERVED" then
    if restore then
        redis.call("HSET", KEYS[1], "availability", "AVAILABLE")
        redis.call("ZADD", KEYS[4], gps, driver)
        -- Do not shorten a shared cell's longer finite TTL.
        local ttl = redis.call("PTTL", KEYS[4])
        if ttl == -1 or ttl < indexTTL then
            -- A newly created index has no expiry; an existing persistent one
            -- is also safe to put under the normal cleanup TTL.
            redis.call("PEXPIRE", KEYS[4], indexTTL)
        end
        code = 0
    else
        redis.call("HSET", KEYS[1], "availability", "OFFLINE")
        code = 1
    end
end
redis.call("PUBLISH", "hopon:driver:changes", cjson.encode({
    type = "driver_availability_updated", driver_id = driver, h3_cell = cell
}))
return code
