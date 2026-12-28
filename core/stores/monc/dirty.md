# MongoDB write-behind cache

Use `UpdateOneWithCacheDirty` for a complete document snapshot. Give each document and filter a stable, unique cache key. Use separate Redis namespaces for separate databases. A new snapshot replaces the previous pending snapshot for that key. Reads use JSON, while the worker receives a separate BSON record containing the collection, typed filter and document. MongoDB applies the document using `$set`. The method returns after Redis accepts the snapshot.

Operator updates such as `$inc` and MongoDB pipelines run synchronously. If a snapshot for that key is pending, the method returns `monc.ErrDirtyPending`. Retry after the worker has applied the snapshot. Avoid concurrent writes through other APIs to the same document while a snapshot is pending.

`DeleteOne` and `FindOneAndDelete` also drop the pending snapshot of their key. `DeleteOneNoCache`, `FindOneAndDeleteNoCache` and deletes outside this package do not, so such a snapshot ends up as a dead letter.

If the cache entry expires or is deleted while a snapshot is pending, reads return the older MongoDB document until the worker applies the snapshot. The worker then removes a cache entry that differs from the snapshot.

## Deployment

- Use the same Redis node and prefix for the worker and producer. Run a worker for each cache node. On Redis Cluster use a prefix containing a nonempty hash tag such as `app:{users}`. Each prefix puts the queue and cache keys in one slot. Choose multiple tagged prefixes for independent shards. Changing a prefix changes the physical keys. See [the prefix notes](../redis/prefix.md).
- Reserve `dirty:*` for internal keys. Use a Redis version supporting LPOS and KEEPTTL. Configure persistence and eviction for pending writes. The worker keeps a copy independent of cache expiry, but losing Redis data can still lose uncommitted writes.
- During upgrade, pause producers and stop old workers before starting the new workers. Register legacy model pools with `AddModel`. The worker can read old queue entries of the form `cache:collection:objectID` or `cache:collection:field:value`. Reconcile old entries whose data expired or whose filters cannot be recovered, then resume with the new producers. Do not run legacy workers against new records.
- For rollback, drain new records first. Check `dirty:set`, `dirty:leases` and `dirty:dead` as well as `dirty:queue`. An empty ready list alone does not mean every write succeeded.

## Recovery

A worker writes up to `Concurrency` keys in parallel (10 by default). If a custom `ModelPoolPackage` is not safe for concurrent use, set it to 1.

A worker claims a key for one minute and limits each database operation to 30 seconds. Acknowledgement checks both ownership and snapshot version. An interrupted write can be retried, so delivery is at least once. Database outages are retried without limit.

Zero matches, undecodable records and writes that MongoDB rejects (such as a duplicate key) are retried every `ErrorWait` seconds, up to `MaxReject` attempts (10 by default). The snapshot then moves to the `dirty:dead` hash, its cache entry is removed, and the key accepts operator updates again. Register every legacy model before starting the worker, since an unregistered model counts as undecodable.

Monitor the pending set, the size of `dirty:dead` and the worker error logs. `HKEYS dirty:dead` lists the affected keys, including the Redis prefix. After correcting the cause, either publish a new snapshot under the same key, which replaces the dead letter, or call `Redis.RetryDeadDirty` with the key without its prefix. A retried dead letter overwrites changes made to the same fields in the meantime.
