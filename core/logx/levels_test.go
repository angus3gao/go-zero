package logx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func captureLevels(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := writer.Swap(NewWriter(&buf))
	previousLevel := atomic.SwapUint32(&logLevel, DebugLevel)
	previousEncoding := atomic.SwapUint32(&encoding, jsonEncodingType)
	t.Cleanup(func() {
		writer.Store(previous)
		SetLevel(previousLevel)
		atomic.StoreUint32(&encoding, previousEncoding)
	})
	return &buf
}

func TestLevelThresholds(t *testing.T) {
	buf := captureLevels(t)
	// The existing Severe writer uses "fatal" in its output.
	levels := []string{"debug", "info", "warning", "error", "neces", "fatal"}
	for _, tc := range []struct {
		config string
		first  int
	}{
		{"debug", 0}, {"info", 1}, {"warning", 2}, {"warn", 2},
		{"error", 3}, {"neces", 4}, {"severe", 5},
	} {
		t.Run(tc.config, func(t *testing.T) {
			buf.Reset()
			setupLogLevel(tc.config)
			Debug("debug")
			Info("info")
			Warning("warning")
			Error("error")
			Neces("neces")
			Severe("severe")

			var got []string
			dec := json.NewDecoder(buf)
			for dec.More() {
				var entry map[string]any
				require.NoError(t, dec.Decode(&entry))
				got = append(got, entry[levelKey].(string))
				if entry[levelKey] == "neces" {
					require.Equal(t, "neces", entry[contentKey])
				}
			}
			require.Equal(t, levels[tc.first:], got)
		})
	}
}

func TestWarningNecesFieldsAndCaller(t *testing.T) {
	buf := captureLevels(t)
	_, _, line, _ := runtime.Caller(0)
	Warningf("retry %d", 2, NewLogFields(Field("job", "sync")))
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "retry 2", entry[contentKey])
	require.Equal(t, "sync", entry["job"])
	require.Equal(t, fmt.Sprintf("logx/levels_test.go:%d", line+1), entry[callerKey])

	buf.Reset()
	ctx := ContextWithFields(t.Context(), Field("request", "r1"))
	logger := WithContext(ctx).WithFields(Field("job", "save")).WithDuration(time.Second)
	_, _, line, _ = runtime.Caller(0)
	logger.Necesw("service started", Field("node", "db"))
	entry = nil
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "neces", entry[levelKey])
	require.Equal(t, "save", entry["job"])
	require.Equal(t, "db", entry["node"])
	require.Equal(t, "r1", entry["request"])
	require.NotEmpty(t, entry[durationKey])
	require.Equal(t, fmt.Sprintf("logx/levels_test.go:%d", line+1), entry[callerKey])
}

func TestWarningNecesLazy(t *testing.T) {
	buf := captureLevels(t)
	calls := 0
	fn := func() any { calls++; return "expensive" }
	SetLevel(SevereLevel)
	Warningfn(fn)
	Necesfn(fn)
	require.Zero(t, calls)
	require.Empty(t, buf.String())

	SetLevel(ErrorLevel)
	WithContext(t.Context()).Warningfn(fn)
	WithContext(t.Context()).Necesfn(fn)
	require.Equal(t, 1, calls)
	require.Contains(t, buf.String(), "expensive")
}

func TestWarningNecesWriterRouting(t *testing.T) {
	access := captureLevels(t)
	var errs bytes.Buffer
	writer.Load().(*concreteWriter).errorLog = NewWriter(&errs).(*concreteWriter).errorLog
	legacy := new(mockWriter)
	AddWriter(legacy)
	Warningw("retry", Field("request", "r1"))
	Necesf("db %s", "ready", NewLogFields(Field("node", "db1")))
	require.Contains(t, access.String(), `"level":"warning"`)
	require.Contains(t, access.String(), `"level":"neces"`)
	require.Contains(t, access.String(), `"node":"db1"`)
	require.Empty(t, errs.String())
	require.NotContains(t, legacy.String(), `"level":"error"`)
	require.Contains(t, legacy.String(), `"severity":"warning"`)
	require.Contains(t, legacy.String(), `"severity":"neces"`)

	access.Reset()
	errs.Reset()
	atomic.StoreUint32(&encoding, plainEncodingType)
	Warningv("retry")
	Necesv("service started")
	require.Contains(t, access.String(), "warning")
	require.Contains(t, access.String(), "neces")
	require.Empty(t, errs.String())
	Error("failed")
	require.Contains(t, errs.String(), "failed")
	require.NotContains(t, access.String(), "failed")
}

func TestBiIndependentOfLevel(t *testing.T) {
	buf := captureLevels(t)
	event := map[string]string{"base_key": "Purchase", "order_id": "test"}
	for _, threshold := range []uint32{DebugLevel, InfoLevel, WarningLevel, ErrorLevel, NecesLevel, SevereLevel} {
		buf.Reset()
		SetLevel(threshold)
		Bi(event)
		require.JSONEq(t, `{"base_key":"Purchase","order_id":"test"}`, buf.String())
	}

	buf.Reset()
	Info("filtered")
	Stat("filtered")
	require.Empty(t, buf.String())
	Disable()
	Bi(event)
	require.Empty(t, buf.String())
}
