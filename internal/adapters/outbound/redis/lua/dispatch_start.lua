-- KEYS: state, stream, due. ARGV: ride, lat, lng, category, window ms.
for i=1,3 do local k=redis.call("TYPE",KEYS[i]).ok;local want=({"hash","stream","zset"})[i];if k~="none" and k~=want then return 3 end end
if redis.call("EXISTS",KEYS[1])==1 then
 if redis.call("HGET",KEYS[1],"ride_id")==ARGV[1] and redis.call("HGET",KEYS[1],"pickup_lat")==ARGV[2] and redis.call("HGET",KEYS[1],"pickup_lng")==ARGV[3] and redis.call("HGET",KEYS[1],"vehicle_type")==ARGV[4] then return 1 end
 return 2
end
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
redis.call("HSET",KEYS[1],"ride_id",ARGV[1],"pickup_lat",ARGV[2],"pickup_lng",ARGV[3],"vehicle_type",ARGV[4],"status","SEARCHING","attempts",0,"deadline_ms",now+tonumber(ARGV[5]))
-- Active work has no TTL. Terminal records receive a bounded retention period.
redis.call("ZADD",KEYS[3],now,ARGV[1])
redis.call("XADD",KEYS[2],"*","ride_id",ARGV[1])
return 0
