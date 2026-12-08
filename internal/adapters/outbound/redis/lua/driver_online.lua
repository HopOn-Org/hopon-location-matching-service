-- KEYS: online-session Hash, driver state Hash, current available H3 index.
-- ARGV: mode, driver, proposed/expected session, vehicle, type, TTL ms,
--       expected cell, resolution.
-- Returns {code, session, vehicle, type, status, expires_ms}.
for i=1,3 do local k=redis.call("TYPE",KEYS[i]).ok;local want="hash";if i==3 then want="zset" end;if k~="none" and k~=want then return {4} end end
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
local mode,driver,id=ARGV[1],ARGV[2],ARGV[3]
local cell=redis.call("HGET",KEYS[2],"h3_cell") or ""
local resolution=redis.call("HGET",KEYS[2],"h3_resolution") or ""
if mode~="read" and (cell~=ARGV[7] or resolution~=ARGV[8]) then return {3} end
local current=redis.call("HGET",KEYS[1],"session_id")
local stateID=redis.call("HGET",KEYS[2],"online_session_id")
local expires=tonumber(redis.call("HGET",KEYS[1],"expires_at_ms") or "0")
local availability=redis.call("HGET",KEYS[2],"availability") or "OFFLINE"
local protected=availability=="RESERVED" or availability=="BUSY" or redis.call("HEXISTS",KEYS[2],"active_ride_id")==1 or redis.call("HEXISTS",KEYS[2],"assignment_pending")==1
local function result()
 local status="AVAILABLE";if protected then status="BUSY" end
 return {0,current,redis.call("HGET",KEYS[1],"vehicle_id"),redis.call("HGET",KEYS[1],"vehicle_type"),status,tostring(expires)}
end
if mode=="read" then
 if not current or expires<=now or stateID~=current or redis.call("HGET",KEYS[2],"availability_intent")~="AVAILABLE" then return {1} end
 return result()
end
if mode=="offline" then
 if (current and current~=id) or (stateID and stateID~=id) then return {2} end
 redis.call("DEL",KEYS[1])
 if redis.call("EXISTS",KEYS[2])==1 then
  redis.call("HSET",KEYS[2],"availability_intent","OFFLINE","online_session_expires_at_ms",0,"status_event_at",now)
  if not protected then redis.call("HSET",KEYS[2],"availability","OFFLINE");redis.call("PEXPIRE",KEYS[2],60000) end
  redis.call("ZREM",KEYS[3],driver)
  redis.call("PUBLISH","hopon:driver:changes",cjson.encode({type="driver_availability_updated",driver_id=driver,h3_cell=cell}))
 end
 return {0}
end
if mode=="renew" then
 if not current or current~=id or expires<=now or stateID~=id or redis.call("HGET",KEYS[2],"availability_intent")~="AVAILABLE" then return {2} end
elseif mode=="online" then
 -- Fresh eligibility authorization may start a new session after trip cleanup.
 if current and stateID==current and not protected and redis.call("HGET",KEYS[2],"availability_intent")=="OFFLINE" then current=nil;redis.call("DEL",KEYS[1]) end
 if protected and (redis.call("HGET",KEYS[2],"vehicle_id")~=ARGV[4] or redis.call("HGET",KEYS[2],"vehicle_type")~=ARGV[5]) then return {2} end
 if current and expires>now then
  if redis.call("HGET",KEYS[1],"vehicle_id")~=ARGV[4] or redis.call("HGET",KEYS[1],"vehicle_type")~=ARGV[5] then return {2} end
  if stateID~=current or redis.call("HGET",KEYS[2],"availability_intent")~="AVAILABLE" then return {2} end
 else
  current=id
  redis.call("HSET",KEYS[1],"session_id",id,"driver_id",driver,"vehicle_id",ARGV[4],"vehicle_type",ARGV[5],"created_at_ms",now)
  -- A new authorization never inherits the previous session's GPS.
  redis.call("ZREM",KEYS[3],driver)
  if not protected then
   redis.call("HDEL",KEYS[2],"lat","lng","h3_cell","h3_resolution","recorded_at","updated_at")
   redis.call("HSET",KEYS[2],"availability","AVAILABLE")
  end
  redis.call("HSET",KEYS[2],"vehicle_id",ARGV[4],"vehicle_type",ARGV[5],"matching_eligible","true","availability_intent","AVAILABLE","online_session_id",id,"status_event_at",now)
 end
else return {4} end
expires=now+tonumber(ARGV[6])
redis.call("HSET",KEYS[1],"expires_at_ms",expires);redis.call("PEXPIREAT",KEYS[1],expires)
redis.call("HSET",KEYS[2],"online_session_expires_at_ms",expires)
local ttl=redis.call("PTTL",KEYS[2]);if not protected then redis.call("PEXPIRE",KEYS[2],tonumber(ARGV[6])+60000) elseif ttl>=0 and ttl<tonumber(ARGV[6])+60000 then redis.call("PEXPIRE",KEYS[2],tonumber(ARGV[6])+60000) end
return result()
