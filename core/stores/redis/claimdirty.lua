-- KEYS: dirty set, ready list, versions, payloads, leases, owners.
-- Recover abandoned work even when new tasks arrive continuously.
local now = tonumber(redis.call('TIME')[1])
local expired = redis.call('ZRANGEBYSCORE', KEYS[5], '-inf', now, 'LIMIT', 0, 1)
local key = expired[1] or redis.call('RPOP', KEYS[2])
if not key then return {} end
if not expired[1] and redis.call('ZSCORE', KEYS[5], key) then
    -- Duplicate entry left by a legacy producer. The existing lease owns it.
    return {}
end
redis.call('SADD', KEYS[1], key)
redis.call('PERSIST', KEYS[1])
redis.call('ZADD', KEYS[5], now + tonumber(ARGV[2]), key)
redis.call('HSET', KEYS[6], key, ARGV[1])
return {key, redis.call('HGET', KEYS[3], key) or '', redis.call('HGET', KEYS[4], key) or ''}
