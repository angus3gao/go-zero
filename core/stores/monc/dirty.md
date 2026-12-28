# MongoDB write-behind cache

Use `UpdateOneWithCacheDirty` for a complete document snapshot. Give each document and filter a stable, unique cache key. Use separate Redis namespaces for separate databases. A new snapshot replaces the previous pending snapshot for that key. Reads use JSON, while the worker receives a separate BSON record containing the collection, typed filter and document. MongoDB applies the document using `$set`. The method returns after Redis accepts the snapshot.

Operator updates such as `$inc` and MongoDB pipelines run synchronously. If a snapshot for that key is pending, the method returns `monc.ErrDirtyPending`. Retry after the worker has applied the snapshot. Avoid concurrent writes through other APIs to the same document while a snapshot is pending.

## Deployment

- Use the same Redis node and prefix for the worker and producer. Run a worker for each cache node. On Redis Cluster use a prefix containing a nonempty hash tag such as `app:{users}`. Each prefix puts the queue and cache keys in one slot. Choose multiple tagged prefixes for independent shards. Changing a prefix changes the physical keys.
- Reserve `dirty:*` for internal keys. Use a Redis version supporting LPOS and KEEPTTL. Configure persistence and eviction for pending writes. The worker keeps a copy independent of cache expiry, but losing Redis data can still lose uncommitted writes.
- During upgrade, pause producers and stop old workers before starting the new workers. Register legacy model pools with `AddModel`. The worker can read old queue entries of the form `cache:collection:objectID` or `cache:collection:field:value`. Reconcile old entries whose data expired or whose filters cannot be recovered, then resume with the new producers. Do not run legacy workers against new records.
- For rollback, drain new records first. Check `dirty:set` and `dirty:leases` as well as `dirty:queue`. An empty ready list alone does not mean every write succeeded.

## Recovery

A worker claims a key for one minute and limits each database operation to 30 seconds. Acknowledgement checks both ownership and snapshot version. An interrupted write can be retried, so delivery is at least once. Zero matches, invalid records and database errors retain their tasks for retry. Monitor the pending set and worker error logs. For persistent failures, correct the document or publish a corrected snapshot under the same key.
