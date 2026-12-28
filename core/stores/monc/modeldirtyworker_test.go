package monc

import (
	"context"
	"errors"
	"sync"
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
	worker := MustNewModelDirtyWorker(nil, r, ModelDirtyWorkerConf{})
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
