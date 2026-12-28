# Redis key prefix

With `Prefix: app`, the key `user:1` is stored as `app:user:1`. Callers always pass and receive keys without the prefix. Services without a prefix are not affected by the changes below.

## What changed

Earlier versions ignored the prefix in some places. A service that sets a prefix and uses any of these now reads and writes different physical keys:

| Usage | Before | Now |
| --- | --- | --- |
| `GetDel`, `GetEx`, `Mset` | `key` | `app:key` |
| `XAdd`, `XAck`, `XReadGroup`, `XGroup*`, `XInfo*` | `stream` | `app:stream` |
| `Pfmerge`, `Sunionstore` destination | `dest` | `app:dest` |
| `Zunionstore` source keys | `key` | `app:key` |
| `Keys`, `Scan` | pattern matched physical keys and returned them | pattern and results exclude the prefix, other prefixes are not visible |
| Every method of a client built with the deprecated `RedisConf.NewRedis` | `key` | `app:key` |

`CompareAndSwap` now keeps the TTL of the key instead of removing it. It uses `KEEPTTL`, which requires Redis 6.0.

`Do`, `Pipelined`, `GetNokeyPrefixCtx` and `MgetNoKeysPrefixCtx` still use physical keys. Channel names, `GetDel` results and other values are never changed.

## Before upgrading

1. Remove a prefix written by hand from `Keys` and `Scan` patterns, and stop trimming it from their results. `Keys("app:*")` would now look for `app:app:*`.
2. List the physical keys written without a prefix by the methods above. Check that the prefixed name does not exist yet, and that no other service uses the unprefixed key.
3. Stop the producers and consumers of those keys. Old and new instances running together would use different keys.
4. Move the keys with `RENAMENX key app:key`. This keeps the TTL and, for a stream, its entries, consumer groups and pending messages. A result of 0 means that the target exists: compare both keys before going on.
5. Start the new version.

On Redis Cluster, `RENAMENX` fails if both names are in different slots. Copy the value with `DUMP`, `PTTL` and `RESTORE` instead, and delete the source after checking the copy. A `PTTL` of -1 means no expiry and becomes 0 for `RESTORE`.

Cache entries can be left to expire. Destinations of `Pfmerge`, `Sunionstore` and `Zunionstore` can be computed again.

To roll back, stop the service and rename the keys in the other direction.
