-- KEYS: state, tried, due, stream, confirmation, lock.
-- ARGV: mode, ride, fence token (empty only for trusted external commands/tests), a, b, c.
for i=1,6 do local k=redis.call("TYPE",KEYS[i]).ok;local want=({"hash","set","zset","stream","hash","string"})[i];if k~="none" and k~=want then return -3 end end
local mode,ride=ARGV[1],ARGV[2]
if ARGV[3]~="" and redis.call("GET",KEYS[6])~=ARGV[3] then return -2 end
local status=redis.call("HGET",KEYS[1],"status")
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
local function wake()
 redis.call("ZADD",KEYS[3],now,ride)
 redis.call("XADD",KEYS[4],"*","ride_id",ride)
end
if mode=="cancel" then
 if redis.call("HGET",KEYS[1],"finished")=="1" then redis.call("ZREM",KEYS[3],ride);return 1 end
 local driver=redis.call("HGET",KEYS[1],"driver_id")
 if driver and driver~="" then redis.call("PUBLISH","hopon:driver-offers:"..driver,"changed") end
 -- Retain a tombstone even if cancellation arrives before dispatch creation.
 redis.call("HSET",KEYS[1],"ride_id",ride,"status","CANCELLED")
 redis.call("PERSIST",KEYS[1]);wake();return 1
end
if not status then redis.call("ZREM",KEYS[3],ride);return 0 end
if mode=="schedule" or mode=="delay" or mode=="wake" then
 if redis.call("HGET",KEYS[1],"finished")=="1" then redis.call("ZREM",KEYS[3],ride);return 0 end
 local at=now
 if mode=="schedule" then at=tonumber(ARGV[4]) elseif mode=="delay" then at=now+tonumber(ARGV[4]) end
 if mode=="wake" then wake() else redis.call("ZADD",KEYS[3],at,ride) end
 return 1
end
if mode=="attach" then
 if status~="SEARCHING" or redis.call("HEXISTS",KEYS[5],"status")==1 or redis.call("SISMEMBER",KEYS[2],ARGV[4])==1 or tonumber(ARGV[6])<=now then return 0 end
 redis.call("HSET",KEYS[1],"status","OFFERED","driver_id",ARGV[4],"reservation_id",ARGV[5],"offer_expires_at_ms",ARGV[6])
 redis.call("HINCRBY",KEYS[1],"attempts",1);redis.call("SADD",KEYS[2],ARGV[4]);redis.call("PERSIST",KEYS[2])
 redis.call("ZADD",KEYS[3],math.min(now+2000,tonumber(ARGV[6])),ride);return 1
end
if mode=="clear" then
 if status~="OFFERED" or redis.call("HGET",KEYS[1],"driver_id")~=ARGV[4] or redis.call("HGET",KEYS[1],"reservation_id")~=ARGV[5] or redis.call("EXISTS",KEYS[5])==1 then return 0 end
 redis.call("HSET",KEYS[1],"status","SEARCHING");redis.call("HDEL",KEYS[1],"driver_id","reservation_id","offer_expires_at_ms");wake();return 1
end
if mode=="no-driver" then
 if status=="NO_DRIVER_PENDING" then return 1 end
 if status~="SEARCHING" or redis.call("EXISTS",KEYS[5])==1 then return 0 end
 redis.call("HSET",KEYS[1],"status","NO_DRIVER_PENDING");redis.call("ZADD",KEYS[3],now,ride);return 1
end
if mode=="finish" then
 local next=ARGV[4]
 if status=="CANCELLED" and next~="CANCELLED" then return 0 end
 if next=="NO_DRIVER_FOUND" then
  local confirmation=redis.call("HGET",KEYS[5],"status")
  if confirmation=="PENDING" or confirmation=="CONFIRMED" then return 0 end
 end
 if next=="ASSIGNED" then
  if status=="NO_DRIVER_FOUND" or status=="COMPLETED" then return 0 end
  redis.call("HSET",KEYS[1],"status",next);redis.call("ZADD",KEYS[3],now+5000,ride);return 1
 end
 if next~="NO_DRIVER_FOUND" and next~="CANCELLED" and next~="COMPLETED" then return 0 end
 redis.call("HSET",KEYS[1],"status",next,"finished","1")
 redis.call("ZREM",KEYS[3],ride);redis.call("PEXPIRE",KEYS[1],86400000);redis.call("PEXPIRE",KEYS[2],86400000);return 1
end
return -3
