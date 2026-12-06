-- KEYS[1] = driver state Hash
-- KEYS[2] = previous H3 Sorted Set
-- KEYS[3] = new H3 Sorted Set
--
-- ARGV[1]  = driver ID
-- ARGV[2]  = latitude
-- ARGV[3]  = longitude
-- ARGV[4]  = new cell ID
-- ARGV[5]  = new resolution
-- ARGV[6]  = GPS recorded_at milliseconds
-- ARGV[7]  = backend updated_at milliseconds
-- ARGV[8]  = TTL milliseconds
-- ARGV[9]  = expected previous cell
-- ARGV[10] = expected previous resolution
-- ARGV[11..13] = vehicle ID, vehicle type, matching eligible
--
-- Return:
-- 0 = success
-- 1 = previous cell changed; retry
-- 2 = stale or duplicate GPS event

local oldCell =
    redis.call("HGET", KEYS[1], "h3_cell") or ""

local oldResolution =
    redis.call("HGET", KEYS[1], "h3_resolution") or ""

if oldCell ~= ARGV[9]
    or oldResolution ~= ARGV[10] then
    return 1
end

local lastRecordedAt = tonumber(
    redis.call("HGET", KEYS[1], "recorded_at") or "-1"
)

local incomingRecordedAt = tonumber(ARGV[6])
local nowMs = tonumber(ARGV[7])
local ttlMs = tonumber(ARGV[8])

if incomingRecordedAt <= lastRecordedAt then
    return 2
end

local availability =
    redis.call("HGET", KEYS[1], "availability") or "OFFLINE"

local oldType = redis.call("HGET", KEYS[1], "vehicle_type") or ""
local oldVehicle = redis.call("HGET", KEYS[1], "vehicle_id") or ""
local statusAt = tonumber(redis.call("HGET", KEYS[1], "status_event_at") or "-1")
local hasVehicle = ARGV[12] ~= ""
if oldType ~= "" then
    -- Missing metadata cannot bypass the vehicle gate.
    if not hasVehicle then return 2 end
    if availability == "OFFLINE" and statusAt >= 0 then
        if oldType == ARGV[12] or incomingRecordedAt <= statusAt then return 2 end
    elseif oldType ~= ARGV[12] or oldVehicle ~= ARGV[11] then
        return 2
    end
end

-- A new vehicle's location activates it, including immediately after switching.
if hasVehicle and (oldType == "" or oldType ~= ARGV[12]) then
    availability = "AVAILABLE"
    redis.call("HSET", KEYS[1], "availability", availability,
        "availability_intent", "AVAILABLE",
        "status_event_at", ARGV[6])
end
if hasVehicle then
    redis.call("HSET", KEYS[1], "vehicle_id", ARGV[11],
        "vehicle_type", ARGV[12], "matching_eligible", ARGV[13])
end

-- Remove old membership if the cell changed,
-- or the driver is not available.
if oldCell ~= "" then
    if oldCell ~= ARGV[4]
        or oldResolution ~= ARGV[5]
        or availability ~= "AVAILABLE"
        or (hasVehicle and ARGV[13] ~= "true") then
        redis.call("ZREM", KEYS[2], ARGV[1])
    end
end

-- Preserve OFFLINE as the default state.
redis.call(
    "HSETNX",
    KEYS[1],
    "availability",
    "OFFLINE"
)

-- Update exact GPS and timestamps.
redis.call(
    "HSET",
    KEYS[1],
    "lat", ARGV[2],
    "lng", ARGV[3],
    "h3_cell", ARGV[4],
    "h3_resolution", ARGV[5],
    "recorded_at", ARGV[6],
    "updated_at", ARGV[7]
)

local stateTTL = redis.call("PTTL", KEYS[1])
if availability ~= "RESERVED" and availability ~= "BUSY" then
    redis.call("PEXPIRE", KEYS[1], ttlMs)
elseif stateTTL >= 0 and stateTTL < ttlMs then
    redis.call("PEXPIRE", KEYS[1], ttlMs)
end

-- Only available drivers may enter the index.
if availability == "AVAILABLE" and (not hasVehicle or ARGV[13] == "true") then

    redis.call(
        "ZREMRANGEBYSCORE",
        KEYS[3],
        "-inf",
        nowMs - ttlMs
    )

    redis.call(
        "ZADD",
        KEYS[3],
        nowMs,
        ARGV[1]
    )

    redis.call("PEXPIRE", KEYS[3], ttlMs)
end

redis.call("PUBLISH", "hopon:driver:changes", cjson.encode({
    type = "driver_location_updated", driver_id = ARGV[1],
    latitude = tonumber(ARGV[2]), longitude = tonumber(ARGV[3]),
    h3_cell = ARGV[4], previous_h3_cell = oldCell
}))
return 0
