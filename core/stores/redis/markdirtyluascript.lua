-- Keep the latest snapshot until acknowledged, independently of the cache TTL.
-- KEYS: dirtyKeys (see dirty.go), cache key.
local key = KEYS[10]
local value = ARGV[2]
if ARGV[3] == '' then
    value = redis.call('GET', key)
    if not value then return 0 end
else
    redis.call('SET', key, value, 'EX', ARGV[3])
end
local first = redis.call('HSET', KEYS[3], key, ARGV[1])
redis.call('HSET', KEYS[4], key, ARGV[4] or value)
redis.call('HSET', KEYS[8], key, redis.sha1hex(value))
-- A new snapshot supersedes earlier failures and any dead letter.
redis.call('HDEL', KEYS[7], key)
redis.call('HDEL', KEYS[9], key)
local added = redis.call('SADD', KEYS[1], key)
-- A crashed legacy worker could leave a set member without a queued task.
-- Only scan the list when upgrading one of these unversioned members.
if added == 1 or (first == 1 and not redis.call('ZSCORE', KEYS[5], key)
    and not redis.call('LPOS', KEYS[2], key)) then
    redis.call('LPUSH', KEYS[2], key)
end
-- Older producers used a five minute TTL on the whole set.
redis.call('PERSIST', KEYS[1])
return 1
