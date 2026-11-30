/*
 * Copyright © Siemens 2026 - 2026. ALL RIGHTS RESERVED.
 * Licensed under the MIT license
 * See LICENSE file in the top-level directory
 */

package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

// LogLevel is an alias for slog.Level.
type LogLevel = slog.Level

const (
	LevelTrace LogLevel = slog.LevelDebug - 4
	LevelDebug LogLevel = slog.LevelDebug
	LevelInfo  LogLevel = slog.LevelInfo
	LevelWarn  LogLevel = slog.LevelWarn
	LevelError LogLevel = slog.LevelError
)

// Field is a structured key/value pair appended to a log entry.
type Field struct {
	Key   string
	Value string
}

// Logger is an instance with its own service name, level, and writer.
type logger struct {
	level  LogLevel
	logger *slog.Logger
	mu     sync.RWMutex
}

var (
	instance     *logger
	instanceOnce sync.Once
	lineEscaper  = strings.NewReplacer("\r", `\r`, "\n", `\n`)
)

type slogHandler struct {
	writer io.Writer
	mu     sync.Mutex
}

func (h *slogHandler) Enabled(ctx context.Context, log slog.Level) bool { return true }

func (h *slogHandler) Handle(ctx context.Context, record slog.Record) error {
	fields := make([]Field, 0, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {

		fields = append(fields, Field{Key: attr.Key, Value: fmt.Sprint(attr.Value.Any())})
		return true
	})
	line := formatEntry(record.Level, record.Message, fields...)
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.writer, line)
	return err
}

func (h *slogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *slogHandler) WithGroup(string) slog.Handler      { return h }

// New returns the singleton Logger instance.
// It initializes the logger if it hasn't been created yet.
func New() *logger {
	logger := defaultLogger()
	return logger
}

// SetLogLevel configures the minimum log level for this instance.
func (l *logger) SetLogLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level = level
}

func (l *logger) log(level LogLevel, msg ...interface{}) {
	l.mu.RLock()
	logger := l.logger
	minLevel := l.level
	l.mu.RUnlock()

	if level < minLevel {
		return
	}
	var text strings.Builder
	for i, arg := range msg {
		part := fmt.Sprint(arg)
		// Keep caller-supplied spacing without adding a second separator.
		if i > 0 && !strings.HasSuffix(text.String(), " ") && !strings.HasPrefix(part, " ") {
			text.WriteByte(' ')
		}
		text.WriteString(part)
	}
	logger.LogAttrs(context.Background(), level, strings.TrimRight(text.String(), "\n"))
}

func TRACE(msg ...interface{}) {
	defaultLogger().log(LevelTrace, msg...)
}
func DEBUG(msg ...interface{}) {
	defaultLogger().log(LevelDebug, msg...)
}
func INFO(msg ...interface{}) {
	defaultLogger().log(LevelInfo, msg...)
}
func WARN(msg ...interface{}) {
	defaultLogger().log(LevelWarn, msg...)
}
func ERROR(msg ...interface{}) {
	defaultLogger().log(LevelError, msg...)
}
func defaultLogger() *logger {
	instanceOnce.Do(func() {
		instance = &logger{
			level:  LevelInfo,
			logger: slog.New(&slogHandler{writer: os.Stdout}),
		}
	})
	return instance

}

// ---------------------------------------------------------------------------
// Formatting — pure functions, no I/O
// ---------------------------------------------------------------------------

func formatEntry(level slog.Level, message string, fields ...Field) string {
	var b strings.Builder
	b.WriteString(time.Now().UTC().Format(time.RFC3339))
	b.WriteByte(' ')
	b.WriteString(levelLabel(level))
	b.WriteByte(' ')

	b.WriteString(lineEscaper.Replace(message))
	for _, field := range fields {
		b.WriteByte(' ')
		b.WriteString(lineEscaper.Replace(field.Key))
		b.WriteByte('=')
		b.WriteString(lineEscaper.Replace(field.Value))
	}
	b.WriteByte('\n')
	return b.String()
}

func levelLabel(level slog.Level) string {
	switch {
	case level <= slog.LevelDebug-4:
		return "TRACE"
	case level <= slog.LevelDebug:
		return "DEBUG"
	case level <= slog.LevelInfo:
		return "INFO"
	case level <= slog.LevelWarn:
		return "WARN"
	default:
		return "ERROR"
	}
}
