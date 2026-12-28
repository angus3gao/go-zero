package monc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/stores/mon"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/mock/gomock"
)

func TestDirtyWorkerSnapshots(t *testing.T) {
	s := miniredis.RunT(t)
	now := time.Now()
	s.SetTime(now)
	r := redis.New(s.Addr(), redis.WithPrefix("app"))
	coll := mon.NewMockCollection(gomock.NewController(t))
	model := mustNewTestNodeModel(coll, r)
	model.collection = "users"
	worker := MustNewModelDirtyWorker(nil, r, ModelDirtyWorkerConf{Concurrency: 1})
	worker.collection = func(name string) mon.Collection { require.Equal(t, "users", name); return coll }
	ctx := t.Context()
	id := bson.NewObjectID()
	filter := bson.M{"_id": id, "tenant": int64(7)}
	write := func(name string) {
		require.NoError(t, model.UpdateOneWithCacheDirty(ctx, "arbitrary:key", filter, bson.M{"name": name}))
	}
	require.Error(t, model.UpdateOneWithCacheDirty(ctx, "k", bson.M{}, bson.M{"name": "x"}))
	require.Error(t, model.UpdateOneWithCacheDirty(ctx, "k", filter, bson.M{}))
	write("a")
	require.ErrorIs(t, model.UpdateOneWithCacheDirty(ctx, "arbitrary:key", filter, bson.M{"$inc": bson.M{"visits": 1}}), ErrDirtyPending)
	var cached map[string]string
	require.NoError(t, model.cache.Get("arbitrary:key", &cached))
	require.Equal(t, "a", cached["name"])
	var names []string
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, f, update any, _ ...any) (*mongo.UpdateResult, error) {
			raw := f.(bson.Raw)
			require.Equal(t, id, raw.Lookup("_id").ObjectID())
			require.Equal(t, int64(7), raw.Lookup("tenant").Int64())
			data := update.(bson.M)["$set"].(bson.Raw)
			names = append(names, data.Lookup("name").StringValue())
			switch len(names) {
			case 1:
				write("b")
			case 2:
				return &mongo.UpdateResult{}, nil
			case 3:
				return nil, errors.New("transient")
			}
			return &mongo.UpdateResult{MatchedCount: 1}, nil
		}).Times(4)
	for i := 0; i < 3; i++ {
		s.SetTime(now.Add(time.Duration(i) * time.Minute))
		_, err := worker.drain(ctx)
		require.NoError(t, err)
	}
	require.Equal(t, []string{"a", "b", "b", "b"}, names)
	require.Equal(t, []string{"app:arbitrary:key"}, s.Keys())
}

func TestDirtyWorkerLegacy(t *testing.T) {
	s := miniredis.RunT(t)
	r := redis.New(s.Addr(), redis.WithPrefix("app"))
	w := MustNewModelDirtyWorker(nil, r, ModelDirtyWorkerConf{})
	w.AddModel("users", &sync.Pool{New: func() any { return new(map[string]string) }})
	const doc = "{\"name\":\"x\"}"
	id := bson.NewObjectID()
	snapshot, err := w.legacySnapshot("cache:users:"+id.Hex(), doc)
	require.NoError(t, err)
	require.Equal(t, id, snapshot.Filter.Lookup("_id").ObjectID())
	snapshot, err = w.legacySnapshot("app:cache:users:code:a:b", doc)
	require.NoError(t, err)
	require.Equal(t, "a:b", snapshot.Filter.Lookup("code").StringValue())
	for _, key := range []string{"short", "cache:users", "cache:users:", "cache:users:bad", "cache:unregistered:id:1"} {
		_, err = w.legacySnapshot(key, doc)
		require.Error(t, err)
	}
	// The legacy queue stored physical keys only, not a separate payload.
	require.NoError(t, s.Set("app:cache:users:id:2", doc))
	_, err = r.Lpush("dirty:queue", "app:short", "app:cache:users:id:2")
	require.NoError(t, err)
	coll := mon.NewMockCollection(gomock.NewController(t))
	w.collection = func(string) mon.Collection { return coll }
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).Return(&mongo.UpdateResult{MatchedCount: 1}, nil)
	_, err = w.drain(t.Context())
	require.NoError(t, err)
	dirty, err := r.Smembers("dirty:set")
	require.NoError(t, err)
	require.Equal(t, []string{"app:short"}, dirty)
}

func TestDirtyWorkerCancellation(t *testing.T) {
	s := miniredis.RunT(t)
	w := MustNewModelDirtyWorker(nil, redis.New(s.Addr()), ModelDirtyWorkerConf{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); w.DirtyWorker(ctx) }()
	require.Eventually(t, func() bool { return s.CommandCount() > 0 }, time.Second, time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestDirtyOperatorUpdate(t *testing.T) {
	s := miniredis.RunT(t)
	coll := mon.NewMockCollection(gomock.NewController(t))
	m := mustNewTestNodeModel(coll, redis.New(s.Addr()))
	m.collection = "users"
	filter := bson.M{"id": 7}
	update := bson.M{"$inc": bson.M{"count": 1}}
	coll.EXPECT().UpdateOne(gomock.Any(), filter, update).Return(&mongo.UpdateResult{MatchedCount: 1}, nil)
	require.NoError(t, m.UpdateOneWithCacheDirty(t.Context(), "key", filter, update))
	require.Empty(t, s.Keys())
}

func newDirtyFixture(t *testing.T) (*miniredis.Miniredis, *mon.MockCollection, *Model, *ModelDirtyWorker) {
	s := miniredis.RunT(t)
	r := redis.New(s.Addr(), redis.WithPrefix("app"))
	coll := mon.NewMockCollection(gomock.NewController(t))
	model := mustNewTestNodeModel(coll, r)
	model.collection = "users"
	worker := MustNewModelDirtyWorker(nil, r, ModelDirtyWorkerConf{MaxReject: 3, Concurrency: 1})
	worker.collection = func(string) mon.Collection { return coll }
	return s, coll, model, worker
}

func TestDirtyDeleteDiscardsSnapshot(t *testing.T) {
	s, coll, model, worker := newDirtyFixture(t)
	ctx := t.Context()
	filter := bson.M{"_id": 1}
	write := func() {
		require.NoError(t, model.UpdateOneWithCacheDirty(ctx, "k", filter, bson.M{"n": "a"}))
	}
	// A delete that matched nothing says nothing about the snapshot.
	write()
	coll.EXPECT().DeleteOne(gomock.Any(), gomock.Any()).Return(&mongo.DeleteResult{}, nil)
	_, err := model.DeleteOne(ctx, "k", filter)
	require.NoError(t, err)
	require.True(t, s.Exists("app:dirty:set"))

	coll.EXPECT().DeleteOne(gomock.Any(), gomock.Any()).Return(&mongo.DeleteResult{DeletedCount: 1}, nil).Times(2)
	_, err = model.DeleteOne(ctx, "k", filter)
	require.NoError(t, err)
	require.Empty(t, s.Keys())

	write()
	coll.EXPECT().FindOneAndDelete(gomock.Any(), gomock.Any()).
		Return(mongo.NewSingleResultFromDocument(bson.M{"n": "old"}, nil, nil), nil)
	require.NoError(t, model.FindOneAndDelete(ctx, "k", &bson.M{}, filter))
	require.Empty(t, s.Keys())

	// Deleted while the worker is applying the snapshot.
	write()
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, any, any, ...any) (*mongo.UpdateResult, error) {
			_, err := model.DeleteOne(ctx, "k", filter)
			require.NoError(t, err)
			return &mongo.UpdateResult{}, nil
		})
	_, err = worker.drain(ctx)
	require.NoError(t, err)
	require.Empty(t, s.Keys())
}

func TestDirtyRejectLimit(t *testing.T) {
	duplicate := mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000}}}
	for _, test := range []struct {
		name string
		res  *mongo.UpdateResult
		err  error
		dead bool
	}{
		{"missing document", &mongo.UpdateResult{}, nil, true},
		{"rejected write", nil, duplicate, true},
		{"outage", nil, errors.New("connection refused"), false},
		{"write concern", nil, mongo.WriteException{WriteConcernError: &mongo.WriteConcernError{}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, coll, model, worker := newDirtyFixture(t)
			ctx := t.Context()
			attempts := 0
			coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(context.Context, any, any, ...any) (*mongo.UpdateResult, error) {
					attempts++
					return test.res, test.err
				}).AnyTimes()
			require.NoError(t, model.UpdateOneWithCacheDirty(ctx, "k", bson.M{"_id": 1}, bson.M{"n": "a"}))
			now := time.Now()
			for i := 0; i < 6; i++ {
				s.SetTime(now.Add(time.Duration(i) * time.Minute))
				_, err := worker.drain(ctx)
				require.NoError(t, err)
			}
			pending, err := worker.redis.IsDirty(ctx, "k")
			require.NoError(t, err)
			require.Equal(t, !test.dead, pending)
			if test.dead {
				require.Equal(t, 3, attempts)
				require.Equal(t, []string{"app:dirty:dead"}, s.Keys())
			} else {
				require.Equal(t, 6, attempts)
			}
		})
	}
}

func TestDirtyFlushDropsStaleCache(t *testing.T) {
	_, coll, model, worker := newDirtyFixture(t)
	ctx := t.Context()
	filter := bson.M{"_id": 1}
	stored := "old"
	coll.EXPECT().FindOne(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, any, ...any) (*mongo.SingleResult, error) {
			return mongo.NewSingleResultFromDocument(bson.M{"n": stored}, nil, nil), nil
		}).Times(2)
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, any, any, ...any) (*mongo.UpdateResult, error) {
			stored = "new"
			return &mongo.UpdateResult{MatchedCount: 1}, nil
		})
	require.NoError(t, model.UpdateOneWithCacheDirty(ctx, "k", filter, bson.M{"n": "new"}))
	require.NoError(t, model.DelCache(ctx, "k"))
	read := func() string {
		var doc struct{ N string }
		require.NoError(t, model.FindOne(ctx, "k", &doc, filter))
		return doc.N
	}
	require.Equal(t, "old", read())
	_, err := worker.drain(ctx)
	require.NoError(t, err)
	require.Equal(t, "new", read())
}

func TestDirtyWorkerConcurrency(t *testing.T) {
	s, coll, model, worker := newDirtyFixture(t)
	worker.conf.Concurrency = 4
	worker.conf.OneNum = 20
	ctx := t.Context()
	const total = 30
	for i := range total {
		require.NoError(t, model.UpdateOneWithCacheDirty(ctx, fmt.Sprint(i), bson.M{"_id": i}, bson.M{"n": i}))
	}
	var lock sync.Mutex
	var active, peak int
	seen := map[string]int{}
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, filter, _ any, _ ...any) (*mongo.UpdateResult, error) {
			lock.Lock()
			active++
			peak = max(peak, active)
			seen[filter.(bson.Raw).String()]++
			lock.Unlock()
			time.Sleep(5 * time.Millisecond)
			lock.Lock()
			active--
			lock.Unlock()
			return &mongo.UpdateResult{MatchedCount: 1}, nil
		}).Times(total)
	wait, err := worker.drain(ctx)
	require.NoError(t, err)
	require.Zero(t, wait)
	require.Len(t, seen, 20)
	wait, err = worker.drain(ctx)
	require.NoError(t, err)
	require.Positive(t, wait)
	require.Len(t, seen, total)
	require.Greater(t, peak, 1)
	require.LessOrEqual(t, peak, 4)
	require.False(t, s.Exists("app:dirty:set"))
}

func TestDirtyPipelineTypes(t *testing.T) {
	stage := bson.D{{Key: "$set", Value: bson.D{{Key: "n", Value: 1}}}}
	_, coll, model, _ := newDirtyFixture(t)
	for _, update := range []any{
		mongo.Pipeline{stage}, []bson.D{stage}, bson.A{stage}, []bson.M{{"$set": bson.M{"n": 1}}},
	} {
		coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), update).Return(&mongo.UpdateResult{MatchedCount: 1}, nil)
		require.NoError(t, model.UpdateOneWithCacheDirty(t.Context(), "k", bson.M{"_id": 1}, update))
	}
	raw, err := bson.Marshal(bson.M{"n": 1})
	require.NoError(t, err)
	for _, doc := range []any{bson.D{{Key: "n", Value: 1}}, bson.Raw(raw), raw, bson.M{"n": 1}, struct{ N int }{1}, nil} {
		require.False(t, isPipeline(doc))
	}
}

func TestDirtyWorkerConcurrentErrors(t *testing.T) {
	s, coll, model, worker := newDirtyFixture(t)
	worker.conf.Concurrency = 10
	ctx := t.Context()
	for i := range 20 {
		require.NoError(t, model.UpdateOneWithCacheDirty(ctx, fmt.Sprint(i), bson.M{"_id": i}, bson.M{"n": i}))
	}
	var calls atomic.Int32
	coll.EXPECT().UpdateOne(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, any, any, ...any) (*mongo.UpdateResult, error) {
			if calls.Add(1) == 5 {
				s.SetError("LOADING")
			}
			return &mongo.UpdateResult{MatchedCount: 1}, nil
		}).AnyTimes()
	_, err := worker.drain(ctx)
	require.Error(t, err)
}
