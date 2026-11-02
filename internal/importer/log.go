package importer

import (
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Log keeps the last lines for the progress page and passes everything to the server log.
type Log struct {
	mu     sync.Mutex
	lines  []string
	max    int
	logger *slog.Logger // also receives the lines (nil = only kept)
}

func NewLog(max int, logger *slog.Logger) *Log { return &Log{max: max, logger: logger} }

func (l *Log) Printf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if l.logger != nil {
		l.logger.Info(msg, "component", "import")
	}
	line := time.Now().Format("15:04:05") + " " + msg
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
}

// Lines returns a copy of the kept lines, newest last.
func (l *Log) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}
