package importer

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Log levels of the importer log.
const (
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// LogLine is a line of the progress page: when, how important and what.
type LogLine struct {
	Time  string `json:"t"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// Log keeps the last lines for the progress page and passes everything to the server log.
type Log struct {
	mu     sync.Mutex
	lines  []LogLine
	max    int
	logger *slog.Logger // also receives the lines (nil = only kept)
}

func NewLog(max int, logger *slog.Logger) *Log { return &Log{max: max, logger: logger} }

func (l *Log) add(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if l.logger != nil {
		lv := map[string]slog.Level{LevelDebug: slog.LevelDebug, LevelInfo: slog.LevelInfo, LevelWarn: slog.LevelWarn, LevelError: slog.LevelError}[level]
		l.logger.Log(context.Background(), lv, msg, "component", "import")
	}
	line := LogLine{Time: time.Now().Format("15:04:05"), Level: level, Text: msg}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
}

func (l *Log) Debugf(format string, args ...any) { l.add(LevelDebug, format, args...) }
func (l *Log) Infof(format string, args ...any)  { l.add(LevelInfo, format, args...) }
func (l *Log) Warnf(format string, args ...any)  { l.add(LevelWarn, format, args...) }
func (l *Log) Errorf(format string, args ...any) { l.add(LevelError, format, args...) }

// Printf takes the messages of the clients (prehraj.to, DAFilms) and gives them a level by what they say: the waiting for
// the request budget is debug, a failed request that is retried a warning, the rest info.
func (l *Log) Printf(format string, args ...any) {
	switch {
	case strings.Contains(format, "request budget"):
		l.add(LevelDebug, format, args...)
	case strings.Contains(format, "HTTP %d"):
		l.add(LevelWarn, format, args...)
	default:
		l.add(LevelInfo, format, args...)
	}
}

// Lines returns a copy of the kept lines, newest last.
func (l *Log) Lines() []LogLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]LogLine(nil), l.lines...)
}
