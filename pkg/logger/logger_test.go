/*
 * Copyright © Siemens 2026 - 2026. ALL RIGHTS RESERVED.
 * Licensed under the MIT license
 * See LICENSE file in the top-level directory
 */

package logger

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewReturnsSingleton(t *testing.T) {
	resetSingletonForTest()
	t.Cleanup(resetSingletonForTest)

	first := New()
	second := New()

	require.NotNil(t, first)
	require.Same(t, first, second)
	assert.NotNil(t, second.logger)
}

func TestLoggerLogHonorsConfiguredLevel(t *testing.T) {
	resetSingletonForTest()
	t.Cleanup(resetSingletonForTest)

	l := New()
	l.SetLogLevel(LevelWarn)

	var buffer bytes.Buffer
	l.logger = slog.New(&slogHandler{writer: &buffer})

	INFO("suppressed message")
	assert.Empty(t, buffer.String())

	ERROR("visible message")
	assert.Regexp(t, regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z ERROR visible message\n$`), buffer.String())
}

func TestPackageLevelLoggingUsesSingletonState(t *testing.T) {
	resetSingletonForTest()
	t.Cleanup(resetSingletonForTest)

	l := New()
	l.SetLogLevel(LevelInfo)

	var buffer bytes.Buffer
	l.logger = slog.New(&slogHandler{writer: &buffer})

	DEBUG("hidden")
	assert.Empty(t, buffer.String())

	ERROR("shown")
	assert.Regexp(t, regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z ERROR shown\n$`), buffer.String())
}

func TestLoggingArgumentSpacing(t *testing.T) {
	tests := []struct {
		name string
		args []interface{}
		want string
	}{
		{name: "implicit separator", args: []interface{}{"message", 42}, want: "message 42"},
		{name: "trailing space", args: []interface{}{"interface ", "eth0"}, want: "interface eth0"},
		{name: "leading space", args: []interface{}{"interface", " eth0"}, want: "interface eth0"},
		{name: "error details", args: []interface{}{"Failed to get interface ", "eth0", ": ", errors.New("device unavailable")}, want: "Failed to get interface eth0 : device unavailable"},
		{name: "numeric arguments", args: []interface{}{12, 42}, want: "12 42"},
		{name: "internal spaces preserved", args: []interface{}{"value: ", "a  b"}, want: "value: a  b"},
		{name: "single argument", args: []interface{}{"message"}, want: "message"},
		{name: "no arguments", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resetSingletonForTest()
			t.Cleanup(resetSingletonForTest)
			l := New()
			var buffer bytes.Buffer
			l.logger = slog.New(&slogHandler{writer: &buffer})

			INFO(test.args...)
			assert.Regexp(t, `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z INFO `+regexp.QuoteMeta(test.want)+`\n$`, buffer.String())

		})
	}
}

func TestPackageLoggingLevels(t *testing.T) {
	tests := []struct {
		name  string
		log   func(...interface{})
		level LogLevel
		want  string
	}{
		{name: "TRACE", log: TRACE, level: LevelTrace, want: " TRACE message 42\n"},
		{name: "DEBUG", log: DEBUG, level: LevelDebug, want: " DEBUG message 42\n"},
		{name: "INFO", log: INFO, level: LevelInfo, want: " INFO message 42\n"},
		{name: "WARN", log: WARN, level: LevelWarn, want: " WARN message 42\n"},
		{name: "ERROR", log: ERROR, level: LevelError, want: " ERROR message 42\n"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resetSingletonForTest()
			t.Cleanup(resetSingletonForTest)
			logger := New()
			var buffer bytes.Buffer
			logger.logger = slog.New(&slogHandler{writer: &buffer})
			logger.SetLogLevel(test.level)

			test.log("message", 42)
			assert.True(t, strings.HasSuffix(buffer.String(), test.want), "unexpected output: %q", buffer.String())

			buffer.Reset()
			logger.SetLogLevel(test.level + 1)
			test.log("suppressed")
			assert.Empty(t, buffer.String())
		})
	}
}

func TestEntryHandlerFormatsStructuredFields(t *testing.T) {
	var buffer bytes.Buffer
	handler := &slogHandler{writer: &buffer}
	record := slog.NewRecord(testTime(), slog.LevelWarn, "structured message", 0)
	record.AddAttrs(slog.String("device", "eth0"), slog.Int("metric", 12))

	err := handler.Handle(context.Background(), record)

	require.NoError(t, err)
	assert.Regexp(t, regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z WARN structured message device=eth0 metric=12\n$`), buffer.String())
}

func TestLogLevelsMatchSlogLevels(t *testing.T) {
	assert.Equal(t, slog.LevelDebug-4, LevelTrace)
	assert.Equal(t, slog.LevelDebug, LevelDebug)
	assert.Equal(t, slog.LevelInfo, LevelInfo)
	assert.Equal(t, slog.LevelWarn, LevelWarn)
	assert.Equal(t, slog.LevelError, LevelError)
}

func TestFormatEntryIncludesTimeLevelMessageAndTrailingNewline(t *testing.T) {
	entry := formatEntry(LevelTrace, "hello world")

	assert.Regexp(t, regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z TRACE hello world\n$`), entry)
}

func TestFormatEntryEscapesLineBreaks(t *testing.T) {
	entry := formatEntry(LevelInfo, "message\r\nforged", Field{
		Key:   "key\ninjected",
		Value: "value\r\nforged",
	})

	assert.True(t, strings.HasSuffix(entry, `message\r\nforged key\ninjected=value\r\nforged`+"\n"))
	assert.Equal(t, 1, strings.Count(entry, "\n"))
	assert.NotContains(t, entry, "\r")
}

func TestLevelLabelReturnsExpectedValues(t *testing.T) {
	assert.Equal(t, "TRACE", levelLabel(LevelTrace))
	assert.Equal(t, "DEBUG", levelLabel(LevelDebug))
	assert.Equal(t, "INFO", levelLabel(LevelInfo))
	assert.Equal(t, "WARN", levelLabel(LevelWarn))
	assert.Equal(t, "ERROR", levelLabel(LevelError))
	assert.Equal(t, "ERROR", levelLabel(LogLevel(99)))
}

func resetSingletonForTest() {
	instance = nil
	instanceOnce = sync.Once{}
}

func testTime() time.Time {
	return time.Unix(0, 0)
}
