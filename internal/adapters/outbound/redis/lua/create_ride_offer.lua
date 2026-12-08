-- Dispatch cancellation/ownership guard (KEYS[7]).
if redis.call("HGET",KEYS[7],"status")~="OFFERED" or redis.call("HGET",KEYS[7],"driver_id")~=ARGV[2] or redis.call("HGET",KEYS[7],"reservation_id")~=ARGV[4] then return 2 end
-- KEYS: state, driver lease, ride lease, offer, channel, confirmation.
-- ARGV: ride, driver, vehicle, reservation token, offer token, lat, lng, vehicle type.
for i=1,4 do local k=redis.call("TYPE",KEYS[i]).ok;if k~="none" and k~="hash" then return 3 end end
if redis.call("EXISTS",KEYS[6])==1 then return 2 end
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
if redis.call("HEXISTS",KEYS[1],"online_session_id")==1 and tonumber(redis.call("HGET",KEYS[1],"online_session_expires_at_ms") or "0")<=now then return 2 end
local expiry=tonumber(redis.call("HGET",KEYS[1],"reservation_expires_at_ms") or "")
if not expiry or expiry<=now or redis.call("HGET",KEYS[1],"availability")~="RESERVED"
    or redis.call("HGET",KEYS[1],"reserved_ride_id")~=ARGV[1]
    or redis.call("HGET",KEYS[1],"reservation_id")~=ARGV[4]
    or redis.call("HGET",KEYS[1],"vehicle_id")~=ARGV[3]
    or redis.call("HGET",KEYS[1],"vehicle_type")~=ARGV[8]
    or redis.call("HGET",KEYS[1],"matching_eligible")~="true"
    or redis.call("HGET",KEYS[1],"availability_intent")~="AVAILABLE"
    or redis.call("HGET",KEYS[2],"ride_id")~=ARGV[1] or redis.call("HGET",KEYS[2],"reservation_id")~=ARGV[4]
    or redis.call("HGET",KEYS[3],"driver_id")~=ARGV[2] or redis.call("HGET",KEYS[3],"reservation_id")~=ARGV[4] then return 2 end
if redis.call("HGET",KEYS[4],"reservation_id")==ARGV[4] and redis.call("HGET",KEYS[4],"ride_id")==ARGV[1] then return 1 end
redis.call("DEL",KEYS[4])
redis.call("HSET",KEYS[4],"offer_id",ARGV[5],"ride_id",ARGV[1],"driver_id",ARGV[2],"vehicle_id",ARGV[3],"vehicle_type",ARGV[8],"reservation_id",ARGV[4],"pickup_lat",ARGV[6],"pickup_lng",ARGV[7],"expires_at_ms",tostring(expiry))
redis.call("PEXPIREAT",KEYS[4],expiry)
redis.call("PUBLISH",KEYS[5],"changed")
return 0
