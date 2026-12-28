-- KEYS: dirtyKeys (see dirty.go), cache key.
-- Forget a snapshot whose document was deleted. An in-flight worker loses its lease.
local key = KEYS[10]
redis.call('HDEL', KEYS[9], key)
if redis.call('SREM', KEYS[1], key) == 0 then return 0 end
-- A leased task is not in the ready list.
if redis.call('ZREM', KEYS[5], key) == 0 then
    redis.call('LREM', KEYS[2], 0, key)
end
for _, i in ipairs({3, 4, 6, 7, 8}) do
    redis.call('HDEL', KEYS[i], key)
end
return 1
