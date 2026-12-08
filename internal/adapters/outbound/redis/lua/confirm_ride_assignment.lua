if redis.call("HGET",KEYS[5],"status")=="CANCELLED" then return 2 end
-- KEYS: state, confirmation, pending, channel. ARGV: ride, driver, offer, token, vehicle.
for i=1,3 do local k=redis.call("TYPE",KEYS[i]).ok;local want="hash";if i==3 then want="zset" end;if k~="none" and k~=want then return 2 end end
if redis.call("HGET",KEYS[2],"ride_id")~=ARGV[1] or redis.call("HGET",KEYS[2],"driver_id")~=ARGV[2]
    or redis.call("HGET",KEYS[2],"offer_id")~=ARGV[3] or redis.call("HGET",KEYS[2],"reservation_id")~=ARGV[4]
    or redis.call("HGET",KEYS[2],"vehicle_id")~=ARGV[5] then return 2 end
local status=redis.call("HGET",KEYS[2],"status")
if status=="CONFIRMED" then return 1 end
if status~="PENDING" or redis.call("HGET",KEYS[1],"availability")~="BUSY"
    or redis.call("HGET",KEYS[1],"assignment_pending")~="1"
    or redis.call("HGET",KEYS[1],"reserved_ride_id")~=ARGV[1]
    or redis.call("HGET",KEYS[1],"reservation_id")~=ARGV[4]
    or redis.call("HGET",KEYS[1],"vehicle_id")~=ARGV[5] then return 2 end
redis.call("HSET",KEYS[1],"active_ride_id",ARGV[1])
redis.call("HDEL",KEYS[1],"assignment_pending","reserved_ride_id","reservation_id","reservation_expires_at_ms")
redis.call("HSET",KEYS[2],"status","CONFIRMED")
redis.call("PERSIST",KEYS[2])
redis.call("ZREM",KEYS[3],ARGV[1])
redis.call("PUBLISH",KEYS[4],"changed")
return 0
