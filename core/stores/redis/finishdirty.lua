-- KEYS: dirtyKeys (see dirty.go), cache key.
-- ARGV: owner, version, retry delay, legacy payload, max attempts.
-- Returns 0 when the lease was lost, 2 when the task became a dead letter.
local key = KEYS[10]
if redis.call('HGET', KEYS[6], key) ~= ARGV[1] then return 0 end
local version = redis.call('HGET', KEYS[3], key) or ''
local cached = redis.call('GET', key)
local result = 1
if version ~= ARGV[2] or (version == '' and cached and cached ~= ARGV[4]) then
    -- A newer write arrived while MongoDB was applying the snapshot.
    redis.call('LPUSH', KEYS[2], key)
else
    if ARGV[3] ~= '' then
        local limit = tonumber(ARGV[5])
        if limit == 0 or redis.call('HINCRBY', KEYS[7], key, 1) < limit then
            -- Leave a failed task recoverable after a delay, without blocking other keys.
            redis.call('ZADD', KEYS[5], tonumber(redis.call('TIME')[1]) + tonumber(ARGV[3]), key)
            redis.call('HDEL', KEYS[6], key)
            return 1
        end
        local payload = redis.call('HGET', KEYS[4], key) or ARGV[4]
        redis.call('HSET', KEYS[9], key, version .. '\n' .. payload)
        -- The cached value never reached MongoDB, so stop serving it.
        redis.call('DEL', key)
        result = 2
    elseif version ~= '' and cached and redis.sha1hex(cached) ~= redis.call('HGET', KEYS[8], key) then
        -- The cache was refilled from MongoDB before this snapshot was applied.
        redis.call('DEL', key)
    end
    redis.call('SREM', KEYS[1], key)
    redis.call('HDEL', KEYS[3], key)
    redis.call('HDEL', KEYS[4], key)
    redis.call('HDEL', KEYS[8], key)
end
redis.call('HDEL', KEYS[7], key)
redis.call('ZREM', KEYS[5], key)
redis.call('HDEL', KEYS[6], key)
return result
