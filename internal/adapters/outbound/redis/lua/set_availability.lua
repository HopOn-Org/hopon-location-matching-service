-- KEYS[1] = driver state Hash
-- KEYS[2] = driver's currently stored H3 Sorted Set
--
-- ARGV[1] = driver ID
-- ARGV[2] = desired availability
-- ARGV[3] = event timestamp milliseconds
-- ARGV[4] = backend now milliseconds
-- ARGV[5] = state TTL milliseconds
-- ARGV[6] = expected cell ID
-- ARGV[7] = expected resolution
-- ARGV[8] = maximum fresh GPS age milliseconds
-- ARGV[9..11] = vehicle ID, vehicle type, matching eligible
--
-- Return:
-- 0 = success
-- 1 = cell changed; retry
-- 2 = stale status event
-- 4 = intent recorded; matching-controlled availability preserved

local cell =
    redis.call("HGET", KEYS[1], "h3_cell") or ""

local resolution =
    redis.call("HGET", KEYS[1], "h3_resolution") or ""

if cell ~= ARGV[6]
    or resolution ~= ARGV[7] then
    return 1
end

local previousStatusAt = tonumber(
    redis.call(
        "HGET",
        KEYS[1],
        "status_event_at"
    ) or "-1"
)

local incomingStatusAt = tonumber(ARGV[3])

if incomingStatusAt <= previousStatusAt then
    return 2
end

local currentAvailability =
    redis.call(
        "HGET",
        KEYS[1],
        "availability"
    ) or "OFFLINE"

local requested = ARGV[2]
if requested ~= "AVAILABLE" and requested ~= "OFFLINE" then return 2 end

local sessionAuthorized=false
if ARGV[13]=="true" or (ARGV[12] and ARGV[12]~="") then
 local clock=redis.call("TIME");local serverNow=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
 if not ARGV[12] or ARGV[12]=="" or redis.call("HGET",KEYS[3],"session_id")~=ARGV[12]
  or tonumber(redis.call("HGET",KEYS[3],"expires_at_ms") or "0")<=serverNow
  or redis.call("HGET",KEYS[1],"online_session_id")~=ARGV[12]
  or redis.call("HGET",KEYS[3],"vehicle_id")~=ARGV[9]
  or redis.call("HGET",KEYS[3],"vehicle_type")~=ARGV[10] or ARGV[11]~="true" then return 5 end
 sessionAuthorized=true
end
local oldType = redis.call("HGET", KEYS[1], "vehicle_type") or ""
local oldVehicle = redis.call("HGET", KEYS[1], "vehicle_id") or ""
local hasVehicle = ARGV[10] ~= ""
local switching = oldType ~= "" and oldType ~= ARGV[10]
if not sessionAuthorized and oldType ~= "" then
    if not hasVehicle then return 2 end
    if currentAvailability == "OFFLINE" then
        -- Rejected events do not extend the offline hash's expiry.
        if oldType == ARGV[10] or requested ~= "AVAILABLE" then return 2 end
    elseif switching or oldVehicle ~= ARGV[9] then
        return 2
    end
end
local lastRecorded = tonumber(redis.call("HGET", KEYS[1], "recorded_at") or "-1")
if hasVehicle and incomingStatusAt < lastRecorded then return 2 end
if hasVehicle then
    redis.call("HSET", KEYS[1], "vehicle_id", ARGV[9],
        "vehicle_type", ARGV[10], "matching_eligible", ARGV[11])
end
-- Apply the existing vehicle/event gates before recording intent. Drivers cannot
-- switch vehicles while RESERVED/BUSY or bypass verification with missing data.
if currentAvailability == "RESERVED" or currentAvailability == "BUSY" then
    redis.call("HSET", KEYS[1], "availability_intent", requested, "status_event_at", ARGV[3])
    local ttl = redis.call("PTTL", KEYS[1])
    if ttl >= 0 and ttl < tonumber(ARGV[5]) then redis.call("PEXPIRE", KEYS[1], tonumber(ARGV[5])) end
    return 4
end
-- Never reuse the previous vehicle's coordinates for the newly selected one.
if switching then
    redis.call("HDEL", KEYS[1], "lat", "lng", "h3_cell", "h3_resolution",
        "recorded_at", "updated_at")
end

redis.call(
    "HSET",
    KEYS[1],
    "availability", requested,
    "availability_intent", requested,
    "status_event_at", ARGV[3]
)

redis.call("PEXPIRE", KEYS[1], tonumber(ARGV[5]))

if cell ~= "" then
    -- Always clear previous available membership.
    redis.call("ZREM", KEYS[2], ARGV[1])

    -- A transition to AVAILABLE may reuse recent GPS.
    if requested == "AVAILABLE" and not switching
        and (not hasVehicle or ARGV[11] == "true") then

        local lastGPS = tonumber(
            redis.call(
                "HGET",
                KEYS[1],
                "updated_at"
            ) or "-1"
        )

        local nowMs = tonumber(ARGV[4])
        local freshAgeMs = tonumber(ARGV[8])

        if lastGPS >= nowMs - freshAgeMs
            and lastGPS <= nowMs then

            redis.call(
                "ZADD",
                KEYS[2],
                lastGPS,
                ARGV[1]
            )

            redis.call(
                "PEXPIRE",
                KEYS[2],
                tonumber(ARGV[5])
            )
        end
    end
end

redis.call("PUBLISH", "hopon:driver:changes", cjson.encode({
    type = "driver_availability_updated", driver_id = ARGV[1], h3_cell = cell
}))
return 0
