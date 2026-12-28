package redis

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
)

func TestRedisPrefixIsolation(t *testing.T) {
	s := miniredis.RunT(t)
	r := New(s.Addr(), WithPrefix("a"))
	require.NoError(t, s.Set("k", "raw"))
	require.NoError(t, s.Set("b:k", "other"))
	for _, args := range [][]any{{"k", "a-value"}, {map[string]string{"k": "a-value"}}, {[]string{"k", "a-value"}}} {
		_, err := r.Mset(args...)
		require.NoError(t, err)
		got, err := r.GetEx("k", 60)
		require.NoError(t, err)
		require.Equal(t, "a-value", got)
	}
	require.NoError(t, r.CompareAndSwap(t.Context(), "k", "a-value", "changed"))
	require.Equal(t, time.Minute, s.TTL("a:k"))
	keys, err := r.Keys("*")
	require.NoError(t, err)
	require.Equal(t, []string{"k"}, keys)
	keys, _, err = r.Scan(0, "", 100)
	require.NoError(t, err)
	require.Equal(t, []string{"k"}, keys)
	got, err := r.GetDel("k")
	require.NoError(t, err)
	require.Equal(t, "changed", got)
	raw, err := s.Get("k")
	require.NoError(t, err)
	require.Equal(t, "raw", raw)
	_, err = r.Sadd("source", "value")
	require.NoError(t, err)
	_, err = r.Sunionstore("union", "source")
	require.NoError(t, err)
	require.True(t, s.Exists("a:union"))
	_, err = r.Zadd("z", 42, "item")
	require.NoError(t, err)
	store := &ZStore{Keys: []string{"z"}}
	n, err := r.Zunionstore("out", store)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	require.Equal(t, []string{"z"}, store.Keys)
}
