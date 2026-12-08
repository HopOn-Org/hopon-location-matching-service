local dispatchStatus=redis.call("HGET",KEYS[9],"status")
if dispatchStatus=="CANCELLED" or dispatchStatus=="COMPLETED" or dispatchStatus=="NO_DRIVER_FOUND" then return 3 end
-- KEYS: state, driver lease, ride lease, offer, confirmation, pending,
-- deadlines, channel. ARGV: driver, ride, offer, max GPS age ms.
for i=1,7 do local k=redis.call("TYPE",KEYS[i]).ok;local want="hash";if i>=6 then want="zset" end;if k~="none" and k~=want then return 4 end end
local status=redis.call("HGET",KEYS[5],"status")
if status then
    if redis.call("HGET",KEYS[5],"driver_id")~=ARGV[1] or redis.call("HGET",KEYS[5],"ride_id")~=ARGV[2] or redis.call("HGET",KEYS[5],"offer_id")~=ARGV[3] then return 4 end
    if status=="CONFIRMED" then return 2 end
    if status=="PENDING" and redis.call("HGET",KEYS[1],"assignment_pending")=="1"
        and redis.call("HGET",KEYS[1],"availability")=="BUSY"
        and redis.call("HGET",KEYS[1],"reserved_ride_id")==ARGV[2]
        and redis.call("HGET",KEYS[1],"reservation_id")==redis.call("HGET",KEYS[5],"reservation_id") then return 1 end
    return 4
end
if redis.call("HGET",KEYS[9],"status")~="OFFERED" or redis.call("HGET",KEYS[9],"driver_id")~=ARGV[1] then return 3 end
if redis.call("EXISTS",KEYS[5])==1 then return 4 end
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
if redis.call("HGET",KEYS[4],"offer_id")~=ARGV[3] or redis.call("HGET",KEYS[4],"ride_id")~=ARGV[2] or redis.call("HGET",KEYS[4],"driver_id")~=ARGV[1] then return 3 end
local token=redis.call("HGET",KEYS[4],"reservation_id");local vehicle=redis.call("HGET",KEYS[4],"vehicle_id")
if redis.call("HGET",KEYS[9],"reservation_id")~=token then return 3 end
if redis.call("HEXISTS",KEYS[1],"online_session_id")==1 and tonumber(redis.call("HGET",KEYS[1],"online_session_expires_at_ms") or "0")<=now then return 3 end
local expiry=tonumber(redis.call("HGET",KEYS[1],"reservation_expires_at_ms") or "")
local gps=tonumber(redis.call("HGET",KEYS[1],"updated_at") or "")
if not token or not vehicle or not expiry or expiry<=now
    or tonumber(redis.call("HGET",KEYS[4],"expires_at_ms") or "")~=expiry
    or redis.call("HGET",KEYS[1],"availability")~="RESERVED"
    or redis.call("HGET",KEYS[1],"availability_intent")~="AVAILABLE"
    or redis.call("HGET",KEYS[1],"matching_eligible")~="true"
    or not gps or gps~=gps or gps<now-tonumber(ARGV[4]) or gps>now+5000
    or redis.call("HGET",KEYS[1],"reserved_ride_id")~=ARGV[2] or redis.call("HGET",KEYS[1],"reservation_id")~=token
    or redis.call("HGET",KEYS[1],"vehicle_id")~=vehicle
    or redis.call("HGET",KEYS[1],"vehicle_type")~=redis.call("HGET",KEYS[4],"vehicle_type")
    or redis.call("HGET",KEYS[2],"ride_id")~=ARGV[2] or redis.call("HGET",KEYS[2],"reservation_id")~=token
    or redis.call("HGET",KEYS[3],"driver_id")~=ARGV[1] or redis.call("HGET",KEYS[3],"reservation_id")~=token then return 3 end
redis.call("HSET",KEYS[5],"ride_id",ARGV[2],"driver_id",ARGV[1],"vehicle_id",vehicle,"offer_id",ARGV[3],"reservation_id",token,"status","PENDING")
redis.call("ZADD",KEYS[6],now,ARGV[2])
redis.call("HSET",KEYS[1],"availability","BUSY","assignment_pending","1")
redis.call("PERSIST",KEYS[1])
redis.call("ZREM",KEYS[7],ARGV[1])
redis.call("DEL",KEYS[2],KEYS[3],KEYS[4])
redis.call("PUBLISH",KEYS[8],"changed")
return 0
