-- KEYS: state, confirmation, pending, channel, current H3 index.
-- ARGV: ride, driver, token, terminal status, expected cell, resolution.
for i=1,5 do if i~=4 then local k=redis.call("TYPE",KEYS[i]).ok;local want="hash";if i==3 or i==5 then want="zset" end;if k~="none" and k~=want then return 2 end end end
local ride,driver,token,terminal=ARGV[1],ARGV[2],ARGV[3],ARGV[4]
if terminal~="CANCELLED" and terminal~="COMPLETED" and terminal~="NO_DRIVER_FOUND" then return 2 end
local status=redis.call("HGET",KEYS[2],"status")
if not status then return 2 end
if redis.call("HGET",KEYS[2],"ride_id")~=ride or redis.call("HGET",KEYS[2],"driver_id")~=driver or redis.call("HGET",KEYS[2],"reservation_id")~=token then return 2 end
if status=="ABORTED" or status=="COMPLETED" then redis.call("ZREM",KEYS[3],ride);return 1 end
local reserved=redis.call("HGET",KEYS[1],"reserved_ride_id")
local active=redis.call("HGET",KEYS[1],"active_ride_id")
if reserved==ride or active==ride then
 if reserved==ride and redis.call("HGET",KEYS[1],"reservation_id")~=token then return 2 end
 if (redis.call("HGET",KEYS[1],"h3_cell") or "")~=ARGV[5] or (redis.call("HGET",KEYS[1],"h3_resolution") or "")~=ARGV[6] then return 3 end
 -- Fail closed after a confirmed trip. Fresh availability/eligibility must
 -- explicitly reactivate the driver; an old completion cannot unlock a new ride.
 redis.call("HSET",KEYS[1],"availability","OFFLINE","availability_intent","OFFLINE","last_ride_id",ride)
 redis.call("HDEL",KEYS[1],"reserved_ride_id","reservation_id","reservation_expires_at_ms","assignment_pending","active_ride_id")
 redis.call("PEXPIRE",KEYS[1],60000);redis.call("ZREM",KEYS[5],driver)
end
local receipt="ABORTED";if terminal=="COMPLETED" then receipt="COMPLETED" end
redis.call("HSET",KEYS[2],"status",receipt);redis.call("EXPIRE",KEYS[2],86400);redis.call("ZREM",KEYS[3],ride)
redis.call("PUBLISH",KEYS[4],"changed")
return 0
