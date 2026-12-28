package load

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/zeromicro/go-zero/core/logx/logtest"
)

func TestSheddingStat(t *testing.T) {
	st := NewSheddingStat("any")
	for i := 0; i < 3; i++ {
		st.IncrementTotal()
	}
	for i := 0; i < 5; i++ {
		st.IncrementPass()
	}
	for i := 0; i < 7; i++ {
		st.IncrementDrop()
	}
	result := st.reset()
	assert.Equal(t, int64(3), result.Total)
	assert.Equal(t, int64(5), result.Pass)
	assert.Equal(t, int64(7), result.Drop)
}

func TestSheddingStatLogInterval(t *testing.T) {
	defer logEnabled.Set(logEnabled.True())
	logEnabled.Set(true)
	buf := logtest.NewCollector(t)
	st := &SheddingStat{name: "api"}
	for _, tc := range []struct {
		drop  bool
		label string
	}{
		{false, "(api) shedding_stat [5m]"},
		{true, "(api) shedding_stat_drop [5m]"},
	} {
		buf.Reset()
		if tc.drop {
			st.IncrementDrop()
		}
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		close(ch)
		st.loop(ch)
		assert.Contains(t, buf.Content(), tc.label)
	}
}

func TestLoopFalseAndDrop(t *testing.T) {
	defer logEnabled.Set(logEnabled.True())
	ch := make(chan time.Time, 1)
	ch <- time.Now()
	close(ch)
	st := new(SheddingStat)
	st.IncrementDrop()
	logEnabled.Set(false)
	st.loop(ch)
}
