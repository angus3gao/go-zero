-- KEYS: dirtyKeys (see dirty.go), cache key. ARGV: version for legacy records.
local key = KEYS[10]
local dead = redis.call('HGET', KEYS[9], key)
if not dead or redis.call('SISMEMBER', KEYS[1], key) == 1 then return 0 end
local sep = string.find(dead, '\n', 1, true)
local version = string.sub(dead, 1, sep - 1)
if version == '' then version = ARGV[1] end
redis.call('HSET', KEYS[3], key, version)
redis.call('HSET', KEYS[4], key, string.sub(dead, sep + 1))
redis.call('HDEL', KEYS[9], key)
redis.call('SADD', KEYS[1], key)
redis.call('LPUSH', KEYS[2], key)
return 1
