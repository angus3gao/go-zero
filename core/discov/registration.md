# Service registration format

An RPC server registers its address in etcd as JSON, for example `{"Addr":"10.0.0.1:8080","ServerName":""}`. Consumers accept JSON and a bare `host:port`, and skip invalid records.

Earlier consumers of this fork read JSON only, and one bare address makes them drop other valid addresses too. Upstream go-zero consumers read bare addresses only.

- With the default settings, servers and consumers of this fork can be upgraded in any order.
- To serve upstream consumers, first upgrade every consumer of this fork that watches the key, then set `PlainAddr: true` in the server's `Etcd` section. It has no effect when `ServerName` is set, since a bare address cannot carry the name.
- Before rolling a consumer back, unset `PlainAddr` and restart the servers.
