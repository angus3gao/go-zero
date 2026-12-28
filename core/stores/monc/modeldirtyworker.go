package monc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/mon"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"github.com/zeromicro/go-zero/core/threading"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Bound each individual write well inside the Redis lease.
const dirtyLease = time.Minute

type (
	ModelPoolPackage interface {
		Get() any
		Put(any)
	}

	ModelDirtyWorkerConf struct {
		ErrorWait int `json:",default=10"`  // retry delay, seconds
		NilWait   int `json:",default=30"`  // idle delay, seconds
		OneNum    int `json:",default=100"` // maximum entries per pass
		// Concurrency is the number of entries written in parallel. Every
		// ModelPoolPackage must be safe for concurrent use if it exceeds 1.
		Concurrency int `json:",default=10"`
		MaxReject   int `json:",default=10"` // rejected attempts before a snapshot becomes a dead letter
	}

	// Use BSON for persistence. JSON is only the cache representation.
	dirtySnapshot struct {
		Collection string
		Filter     bson.Raw
		Data       bson.Raw
	}

	// invalidSnapshotError marks a record that no retry can decode.
	invalidSnapshotError struct{ error }

	ModelDirtyWorker struct {
		collection func(string) mon.Collection
		redis      *redis.Redis
		models     sync.Map
		conf       ModelDirtyWorkerConf
	}
)

func MustNewModelDirtyWorker(mongo *mon.Database, redis *redis.Redis, conf ModelDirtyWorkerConf) *ModelDirtyWorker {
	if conf.ErrorWait <= 0 {
		conf.ErrorWait = 10
	}
	if conf.NilWait <= 0 {
		conf.NilWait = 30
	}
	if conf.OneNum <= 0 {
		conf.OneNum = 100
	}
	if conf.Concurrency <= 0 {
		conf.Concurrency = 10
	}
	if conf.MaxReject <= 0 {
		conf.MaxReject = 10
	}

	return &ModelDirtyWorker{collection: mongo.Collection, redis: redis, conf: conf}
}

// AddModel registers the decoder for legacy JSON snapshots.
func (mdw *ModelDirtyWorker) AddModel(name string, pool ModelPoolPackage) {
	mdw.models.Store(name, pool)
}

func (mdw *ModelDirtyWorker) DirtyWorker(ctx context.Context) {
	for ctx.Err() == nil {
		wait, err := mdw.drain(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logx.Errorf("dirty queue: %v", err)
			wait = mdw.conf.ErrorWait
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(wait) * time.Second):
			}
		}
	}
}

// drain processes up to OneNum entries and returns the seconds to wait before
// the next pass. A lease keeps each key with one goroutine at a time.
func (mdw *ModelDirtyWorker) drain(ctx context.Context) (int, error) {
	idle := min(mdw.conf.NilWait, mdw.conf.ErrorWait)
	// Process one entry alone. After a Redis restart this loads the scripts
	// once, where parallel NOSCRIPT replies would open the circuit breaker.
	if ok, err := mdw.process(ctx); err != nil {
		return 0, err
	} else if !ok {
		return idle, nil
	}

	var (
		taken atomic.Int64
		more  atomic.Bool
		fail  atomic.Pointer[error]
		group = threading.NewRoutineGroup()
	)
	taken.Store(1)
	for i := 0; i < min(mdw.conf.Concurrency, mdw.conf.OneNum); i++ {
		group.Run(func() {
			for ctx.Err() == nil && fail.Load() == nil {
				if taken.Add(1) > int64(mdw.conf.OneNum) {
					more.Store(true)
					return
				}
				if ok, err := mdw.process(ctx); err != nil {
					fail.CompareAndSwap(nil, &err)
					return
				} else if !ok {
					return
				}
			}
		})
	}
	group.Wait()

	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := fail.Load(); err != nil {
		return 0, *err
	}
	if more.Load() {
		return 0, nil
	}
	return idle, nil
}

// process handles one entry. It returns false if none is ready.
func (mdw *ModelDirtyWorker) process(ctx context.Context) (bool, error) {
	entry, err := mdw.redis.ClaimDirty(ctx, dirtyLease)
	if err != nil || entry == nil {
		return false, err
	}

	// A bulk matched count cannot identify which documents were missed.
	// Confirm only the key whose write is known to have succeeded.
	err = mdw.apply(ctx, entry)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// ErrModified means the document was deleted or the lease expired.
	// Either way this worker no longer owns the task.
	if err := mdw.finish(ctx, entry, err); err != nil && !errors.Is(err, redis.ErrModified) {
		return false, err
	}
	return true, nil
}

func (mdw *ModelDirtyWorker) finish(ctx context.Context, entry *redis.DirtyEntry, cause error) error {
	if cause == nil {
		return mdw.redis.FinishDirty(ctx, entry, 0)
	}
	logx.Errorf("dirty write failed for %q: %v", entry.Key, cause)
	retry := time.Duration(mdw.conf.ErrorWait) * time.Second
	if !rejected(cause) {
		return mdw.redis.FinishDirty(ctx, entry, retry)
	}
	dead, err := mdw.redis.RejectDirty(ctx, entry, retry, mdw.conf.MaxReject)
	if dead {
		logx.Errorf("dirty snapshot for %q moved to dirty:dead after %d rejected attempts", entry.Key, mdw.conf.MaxReject)
	}
	return err
}

// rejected tells a snapshot that MongoDB cannot apply from an outage. Outages
// are retried without limit, so that they never turn writes into dead letters.
func rejected(err error) bool {
	var invalid invalidSnapshotError
	var write mongo.WriteException
	return errors.Is(err, ErrNotFound) || errors.As(err, &invalid) ||
		errors.As(err, &write) && len(write.WriteErrors) > 0
}

func (mdw *ModelDirtyWorker) decode(entry *redis.DirtyEntry) (snapshot dirtySnapshot, err error) {
	if entry.Custom {
		err = bson.Unmarshal([]byte(entry.Payload), &snapshot)
	} else {
		snapshot, err = mdw.legacySnapshot(entry.Key, entry.Payload)
	}
	if err == nil && (snapshot.Collection == "" || len(snapshot.Filter) <= 5 || len(snapshot.Data) <= 5) {
		err = errors.New("incomplete dirty snapshot")
	}
	return snapshot, err
}

func (mdw *ModelDirtyWorker) apply(ctx context.Context, entry *redis.DirtyEntry) error {
	snapshot, err := mdw.decode(entry)
	if err != nil {
		return invalidSnapshotError{err}
	}
	ctx, cancel := context.WithTimeout(ctx, dirtyLease/2)
	defer cancel()
	res, err := mdw.collection(snapshot.Collection).UpdateOne(ctx, snapshot.Filter, bson.M{"$set": snapshot.Data})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// Legacy producers stored only a physical cache key and a JSON document.
// Accept cache:collection:objectID and cache:collection:field:value, with
// an optional application prefix. Do not split colons within a field value.
func (mdw *ModelDirtyWorker) legacySnapshot(key, value string) (dirtySnapshot, error) {
	var snapshot dirtySnapshot
	if _, suffix, ok := strings.Cut(key, ":cache:"); ok && !strings.HasPrefix(key, "cache:") {
		key = "cache:" + suffix
	}
	rest, ok := strings.CutPrefix(key, "cache:")
	name, tail, found := strings.Cut(rest, ":")
	if !ok || !found || name == "" || tail == "" {
		return snapshot, errors.New("invalid legacy dirty key")
	}
	field, id, explicit := strings.Cut(tail, ":")
	if !explicit {
		field, id = "_id", tail
	}
	if field == "" || strings.HasPrefix(field, "$") || id == "" {
		return snapshot, errors.New("invalid legacy dirty filter")
	}
	var filterValue any = id
	if field == "_id" {
		if oid, err := bson.ObjectIDFromHex(id); err == nil {
			filterValue = oid
		} else if !explicit {
			return snapshot, err
		}
	}
	p, ok := mdw.models.Load(name)
	if !ok {
		return snapshot, fmt.Errorf("unregistered legacy model %q", name)
	}
	pool := p.(ModelPoolPackage)
	model := pool.Get()
	v := reflect.ValueOf(model)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return snapshot, errors.New("expected a non-nil model pointer")
	}
	defer pool.Put(model)
	v.Elem().SetZero()
	if err := json.Unmarshal([]byte(value), model); err != nil {
		return snapshot, err
	}
	data, err := bson.Marshal(model)
	if err != nil {
		return snapshot, err
	}
	filter, err := bson.Marshal(bson.M{field: filterValue})
	return dirtySnapshot{Collection: name, Filter: filter, Data: data}, err
}
