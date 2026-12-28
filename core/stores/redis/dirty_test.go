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
