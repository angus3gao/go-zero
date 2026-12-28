package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// dirtyKeys are passed to every dirty script in this order, followed by the
// cache key where one is needed. The scripts refer to them by position.
var dirtyKeys = []string{
	"dirty:set",      // 1: keys with a pending or in-flight snapshot
	"dirty:queue",    // 2: keys ready to be claimed
	"dirty:versions", // 3: key -> snapshot version
	"dirty:payloads", // 4: key -> snapshot
	"dirty:leases",   // 5: key -> lease or retry deadline
	"dirty:owners",   // 6: key -> current lease owner
	"dirty:attempts", // 7: key -> rejected attempts
	"dirty:digests",  // 8: key -> SHA1 of the cache value written with the snapshot
	"dirty:dead",     // 9: key -> version and snapshot given up on
}

func dirtyKeysWith(key string) []string {
	return append(dirtyKeys[:len(dirtyKeys):len(dirtyKeys)], key)
}

// DirtyEntry is a leased snapshot. Key is logical, without Redis.Prefix.
type DirtyEntry struct {
	Key     string
	Payload string
	Custom  bool
	version string
	owner   string
}

// In cluster mode a hash tag in the prefix puts the data and the queue in
// the same slot. Reject incompatible layouts before changing any key.
func (r *Redis) checkDirtySlot() error {
	if r.Type == ClusterType {
		_, rest, open := strings.Cut(r.Prefix, "{")
		tag, _, closeTag := strings.Cut(rest, "}")
		if !open || !closeTag || tag == "" {
			return errors.New("redis: dirty writes require a cluster prefix with a hash tag, e.g. {users}")
		}
	}
	return nil
}

// IsDirty reports whether the key has a pending or in-flight snapshot.
func (r *Redis) IsDirty(ctx context.Context, key string) (bool, error) {
	return r.SismemberCtx(ctx, dirtyKeys[0], r.keyPrefix(key))
}

// MarkDirty schedules the current value of an existing key for persistence.
func (r *Redis) MarkDirty(ctx context.Context, key string) error {
	return r.markDirty(ctx, key, "", "", nil)
}

// SetAndMarkDirty atomically updates the cache and schedules a snapshot.
func (r *Redis) SetAndMarkDirty(ctx context.Context, key, value string, seconds int) error {
	return r.SetAndMarkDirtyWithPayload(ctx, key, value, seconds, nil)
}

// SetAndMarkDirtyWithPayload stores an optional persistence record separate
// from the cache value. Each key represents one replaceable snapshot.
func (r *Redis) SetAndMarkDirtyWithPayload(ctx context.Context, key, value string, seconds int, payload []byte) error {
	if seconds <= 0 {
		return errors.New("redis: dirty cache TTL must be positive")
	}
	return r.markDirty(ctx, key, value, seconds, payload)
}

func (r *Redis) markDirty(ctx context.Context, key, value string, ttl any, payload []byte) error {
	if err := r.checkDirtySlot(); err != nil {
		return err
	}
	version := uuid.NewString()
	if payload != nil {
		version = "custom:" + version
	}
	args := []any{version, value, ttl}
	if payload != nil {
		args = append(args, payload)
	}
	n, err := r.runScriptCtx(ctx, markDirtyScript, dirtyKeysWith(key), args...).Int()
	if err == nil && n == 0 {
		return Nil
	}
	return err
}

// ClaimDirty reserves a snapshot until FinishDirty or lease expiry. It returns
// nil, nil when no work is ready. Older queues contain physical keys only.
func (r *Redis) ClaimDirty(ctx context.Context, lease time.Duration) (*DirtyEntry, error) {
	if err := r.checkDirtySlot(); err != nil {
		return nil, err
	}
	if lease < time.Second {
		return nil, errors.New("redis: dirty lease must be at least one second")
	}
	owner := uuid.NewString()
	fields, err := r.runScriptCtx(ctx, claimDirtyScript, dirtyKeys, owner, int64(lease/time.Second)).Strings()
	if err != nil || len(fields) == 0 {
		return nil, err
	}
	if len(fields) != 3 {
		return nil, fmt.Errorf("redis: unexpected dirty claim length %d", len(fields))
	}
	key, ok := strings.CutPrefix(fields[0], r.keyPrefix(""))
	if !ok {
		return nil, errors.New("redis: dirty key outside configured prefix")
	}
	entry := &DirtyEntry{
		Key:     key,
		Payload: fields[2],
		Custom:  strings.HasPrefix(fields[1], "custom:"),
		version: fields[1],
		owner:   owner,
	}
	if entry.version == "" {
		entry.Payload, err = r.GetCtx(ctx, key)
		if err != nil {
			return nil, err
		}
	}
	return entry, nil
}

// FinishDirty acknowledges this version only. A positive retry delay keeps
// the task leased for a later attempt. A stale owner cannot acknowledge it.
func (r *Redis) FinishDirty(ctx context.Context, entry *DirtyEntry, retry time.Duration) error {
	_, err := r.finishDirty(ctx, entry, retry, 0)
	return err
}

// RejectDirty records an attempt that cannot succeed without outside changes.
// The task is retried after the delay, or moved to dirty:dead once maxAttempts
// is reached. It reports whether the task was moved.
func (r *Redis) RejectDirty(ctx context.Context, entry *DirtyEntry, retry time.Duration, maxAttempts int) (bool, error) {
	if retry <= 0 || maxAttempts <= 0 {
		return false, errors.New("redis: dirty rejection requires a delay and an attempt limit")
	}
	return r.finishDirty(ctx, entry, retry, maxAttempts)
}

// DiscardDirty forgets any snapshot or dead letter of a deleted document.
func (r *Redis) DiscardDirty(ctx context.Context, key string) error {
	if r.checkDirtySlot() != nil {
		// Dirty writes are impossible with this layout, so nothing is pending.
		return nil
	}
	return r.runScriptCtx(ctx, discardDirtyScript, dirtyKeysWith(key)).Err
}

// RetryDeadDirty queues a dead letter again. It returns Nil if the key has no
// dead letter or a newer snapshot is pending.
func (r *Redis) RetryDeadDirty(ctx context.Context, key string) error {
	if err := r.checkDirtySlot(); err != nil {
		return err
	}
	n, err := r.runScriptCtx(ctx, retryDeadDirtyScript, dirtyKeysWith(key), uuid.NewString()).Int()
	if err == nil && n == 0 {
		return Nil
	}
	return err
}

func (r *Redis) finishDirty(ctx context.Context, entry *DirtyEntry, retry time.Duration, maxAttempts int) (bool, error) {
	if entry == nil || entry.owner == "" || retry < 0 {
		return false, errors.New("redis: invalid dirty acknowledgement")
	}
	var delay any = ""
	if retry > 0 {
		delay = max(1, int64(retry/time.Second))
	}
	legacy := ""
	if entry.version == "" {
		legacy = entry.Payload
	}
	n, err := r.runScriptCtx(ctx, finishDirtyScript, dirtyKeysWith(entry.Key),
		entry.owner, entry.version, delay, legacy, maxAttempts).Int()
	if err == nil && n == 0 {
		return false, ErrModified
	}
	return n == 2, err
}
