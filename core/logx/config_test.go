package logx_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
)

func TestLogLevelConfig(t *testing.T) {
	for _, level := range []string{"debug", "info", "warning", "warn", "error", "neces", "severe"} {
		var c logx.LogConf
		require.NoError(t, conf.LoadFromYamlBytes([]byte("Level: "+level), &c))
		require.Equal(t, level, c.Level)
	}
	var c logx.LogConf
	require.NoError(t, conf.LoadFromYamlBytes([]byte("{}"), &c))
	require.Equal(t, "info", c.Level)
	require.Error(t, conf.LoadFromYamlBytes([]byte("Level: unknown"), &c))
}
