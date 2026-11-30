/*
 * Copyright © Siemens 2026 - 2026. ALL RIGHTS RESERVED.
 * Licensed under the MIT license
 * See LICENSE file in the top-level directory
 */

package app

import (
	"testing"

	log "networkservice/pkg/logger"

	"github.com/stretchr/testify/require"
)

func TestLogLevelFromEnv(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  log.LogLevel
	}{
		{name: "empty defaults to info", value: "", want: log.LevelInfo},
		{name: "blank defaults to info", value: "  ", want: log.LevelInfo},
		{name: "trace", value: "TRACE", want: log.LevelTrace},
		{name: "debug", value: "debug", want: log.LevelDebug},
		{name: "info", value: "INFO", want: log.LevelInfo},
		{name: "warn", value: "WARN", want: log.LevelWarn},
		{name: "error", value: "ERROR", want: log.LevelError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("IE_LOG_LEVEL", test.value)

			got := logLevelFromEnv()
			require.Equal(t, test.want, got)
		})
	}
}

func TestLogLevelFromEnvRejectsUnsupportedValue(t *testing.T) {
	t.Setenv("IE_LOG_LEVEL", "verbose")

	got := logLevelFromEnv()
	require.Equal(t, log.LevelInfo, got)
}
