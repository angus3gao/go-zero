-- KEYS: dirty set, ready list, versions, payloads, leases, owners, cache key.
local key = KEYS[7]
if redis.call('HGET', KEYS[6], key) ~= ARGV[1] then return 0 end
local version = redis.call('HGET', KEYS[3], key) or ''
if version ~= ARGV[2] or (version == '' and (redis.call('GET', key) or '') ~= ARGV[4]) then
    -- A newer write arrived while MongoDB was applying the snapshot.
    redis.call('LPUSH', KEYS[2], key)
elseif ARGV[3] ~= '' then
    -- Leave a failed task recoverable after a delay, without blocking other keys.
    redis.call('ZADD', KEYS[5], tonumber(redis.call('TIME')[1]) + tonumber(ARGV[3]), key)
    redis.call('HDEL', KEYS[6], key)
    return 1
else
    redis.call('SREM', KEYS[1], key)
    redis.call('HDEL', KEYS[3], key)
    redis.call('HDEL', KEYS[4], key)
end
redis.call('ZREM', KEYS[5], key)
redis.call('HDEL', KEYS[6], key)
return 1
