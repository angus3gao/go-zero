package redis

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
)

func TestDirtySnapshots(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr(), WithPrefix("app"))
	ctx := t.Context()
	require.NoError(t, r.SetAndMarkDirty(ctx, "k", "v1", 1))
	first, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, "v1", first.Payload)
	require.NoError(t, r.SetAndMarkDirty(ctx, "k", "v2", 1))
	require.NoError(t, r.FinishDirty(ctx, first, 0))
	s.FastForward(2 * time.Second)
	second, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, second)
	require.Equal(t, "v2", second.Payload)
	require.NoError(t, r.FinishDirty(ctx, second, 0))
	require.Empty(t, s.Keys())
}

func TestDirtyLease(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr())
	ctx := t.Context()
	now := time.Now()
	s.SetTime(now)
	require.NoError(t, r.Set("k", "v"))
	require.NoError(t, r.MarkDirty(ctx, "k"))
	a, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, a)
	none, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.Nil(t, none)
	s.SetTime(now.Add(2 * time.Minute))
	b, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, b)
	require.ErrorIs(t, r.FinishDirty(ctx, a, 0), ErrModified)
	require.NoError(t, r.FinishDirty(ctx, b, 10*time.Second))
	s.SetTime(now.Add(3 * time.Minute))
	c, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, c)
	require.Equal(t, "v", c.Payload)
	require.NoError(t, r.FinishDirty(ctx, c, 0))
}

func TestDirtyClusterSlot(t *testing.T) {
	r := New("", Cluster())
	require.Error(t, r.MarkDirty(t.Context(), "key"))
	s := miniredis.RunT(t)
	r = New(s.Addr(), Cluster(), WithPrefix("app:{users}"))
	require.NoError(t, r.SetAndMarkDirty(t.Context(), "user:1", "v", 60))
	task, err := r.ClaimDirty(t.Context(), time.Minute)
	require.NoError(t, err)
	require.NotNil(t, task)
	require.NoError(t, r.FinishDirty(t.Context(), task, 0))
}

func TestDirtyLegacyOrphan(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr(), WithPrefix("app"))
	ctx := t.Context()
	_, err := r.Sadd("dirty:set", "app:orphan")
	require.NoError(t, err)
	require.NoError(t, r.SetAndMarkDirty(ctx, "orphan", "v", 60))
	task, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, task)
	require.Equal(t, "v", task.Payload)
	require.NoError(t, r.FinishDirty(ctx, task, 0))
}

func TestDirtyDiscard(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr(), WithPrefix("app"))
	ctx := t.Context()
	// Still queued.
	require.NoError(t, r.SetAndMarkDirty(ctx, "k", "v", 60))
	require.NoError(t, r.DiscardDirty(ctx, "k"))
	require.Equal(t, []string{"app:k"}, s.Keys())
	// Claimed by a worker.
	require.NoError(t, r.SetAndMarkDirty(ctx, "k", "v", 60))
	task, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NoError(t, r.DiscardDirty(ctx, "k"))
	require.ErrorIs(t, r.FinishDirty(ctx, task, time.Second), ErrModified)
	require.Equal(t, []string{"app:k"}, s.Keys())
	// A cluster without a hash tag cannot hold dirty writes.
	require.NoError(t, New("", Cluster()).DiscardDirty(ctx, "k"))
}

func TestDirtyDeadLetter(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr(), WithPrefix("app"))
	ctx := t.Context()
	reject := func() bool {
		task, err := r.ClaimDirty(ctx, time.Minute)
		require.NoError(t, err)
		require.NotNil(t, task)
		require.Equal(t, "a\nb", task.Payload)
		require.True(t, task.Custom)
		dead, err := r.RejectDirty(ctx, task, time.Second, 1)
		require.NoError(t, err)
		return dead
	}
	require.NoError(t, r.SetAndMarkDirtyWithPayload(ctx, "k", "v", 60, []byte("a\nb")))
	require.ErrorIs(t, r.RetryDeadDirty(ctx, "k"), Nil)
	require.True(t, reject())
	require.Equal(t, []string{"app:dirty:dead"}, s.Keys())
	require.NoError(t, r.RetryDeadDirty(ctx, "k"))
	require.True(t, reject())
	// A new snapshot replaces the dead letter.
	require.NoError(t, r.SetAndMarkDirty(ctx, "k", "v2", 60))
	require.False(t, s.Exists("app:dirty:dead"))
	require.ErrorIs(t, r.RetryDeadDirty(ctx, "k"), Nil)
}

func TestDirtyDeadLetterLegacy(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr())
	ctx := t.Context()
	require.NoError(t, s.Set("k", "v"))
	_, err := r.Lpush("dirty:queue", "k")
	require.NoError(t, err)
	task, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	// The claimed copy survives expiry of the only cached value.
	s.Del("k")
	dead, err := r.RejectDirty(ctx, task, time.Second, 1)
	require.NoError(t, err)
	require.True(t, dead)
	require.NoError(t, r.RetryDeadDirty(ctx, "k"))
	task, err = r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.Equal(t, "v", task.Payload)
	require.NoError(t, r.FinishDirty(ctx, task, 0))
	require.Empty(t, s.Keys())
}

func TestDirtyLegacyDuplicates(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr())
	ctx := t.Context()
	require.NoError(t, s.Set("a", "1"))
	require.NoError(t, s.Set("b", "2"))
	_, err := r.Lpush("dirty:queue", "a", "a", "a", "b")
	require.NoError(t, err)
	first, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.Equal(t, "a", first.Key)
	second, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, second)
	require.Equal(t, "b", second.Key)
	none, err := r.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	require.Nil(t, none)
}
