package importer

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

// logFileMax is the size at which the log file is rotated (one older file is kept as <path>.1).
const logFileMax = 4 << 20

// Log levels of the importer log.
const (
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// LogLine is a line of the progress page: when, how important and what.
type LogLine struct {
	Time  string    `json:"t"` // time of day, for the progress page
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

// Log keeps the last lines for the progress page, appends everything to a file (when it has one, so the whole history
// since the start can be searched) and passes it to the server log.
type Log struct {
	mu     sync.Mutex
	lines  []LogLine
	max    int
	logger *slog.Logger // also receives the lines (nil = only kept)
	path   string       // JSON lines file ("" = memory only)
	file   *os.File
	size   int64
}

func NewLog(max int, logger *slog.Logger) *Log { return &Log{max: max, logger: logger} }

// OpenLog is NewLog with a file; the history of the previous run is dropped (the file starts empty).
func OpenLog(path string, max int, logger *slog.Logger) (*Log, error) {
	l := NewLog(max, logger)
	l.path = path
	os.Remove(path + ".1")
	if err := os.Truncate(path, 0); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("importer log: %w", err)
	}
	if err := l.openFile(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Log) openFile() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("importer log: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return fmt.Errorf("importer log: %w", err)
	}
	l.file, l.size = f, st.Size()
	return nil
}

// write appends the line to the file and rotates it when it grows too big; a failing disk must not stop the importer.
func (l *Log) write(line LogLine) {
	if l.file == nil {
		return
	}
	b, _ := json.Marshal(line)
	b = append(b, '\n')
	n, err := l.file.Write(b)
	l.size += int64(n)
	if err != nil || l.size < logFileMax {
		return
	}
	l.file.Close()
	l.file = nil
	if os.Rename(l.path, l.path+".1") == nil {
		l.openFile()
	}
}

func readLogFile(path string) []LogLine {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []LogLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ln LogLine
		if json.Unmarshal(sc.Bytes(), &ln) == nil {
			out = append(out, ln)
		}
	}
	return out
}

// readLogFiles returns the lines of the older file and the current one, oldest first.
func readLogFiles(path string) []LogLine { return append(readLogFile(path+".1"), readLogFile(path)...) }

// Search returns the matching lines of the whole history (the file, or only the kept lines without one), see Filter.
func (l *Log) Search(minLevel, q string, since time.Time, limit int) []LogLine {
	if l.path == "" {
		return Filter(l.Lines(), minLevel, q, since, limit)
	}
	l.mu.Lock() // the file must not be rotated while it is read
	defer l.mu.Unlock()
	return Filter(readLogFiles(l.path), minLevel, q, since, limit)
}

func (l *Log) add(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if l.logger != nil {
		lv := map[string]slog.Level{LevelDebug: slog.LevelDebug, LevelInfo: slog.LevelInfo, LevelWarn: slog.LevelWarn, LevelError: slog.LevelError}[level]
		l.logger.Log(context.Background(), lv, msg, "component", "import")
	}
	now := time.Now()
	line := LogLine{Time: now.Format("15:04:05"), At: now, Level: level, Text: msg}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write(line)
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

var levelRank = map[string]int{LevelDebug: 0, LevelInfo: 1, LevelWarn: 2, LevelError: 3}

// Filter returns the lines of at least the given level (empty = all) that contain q (case-insensitive, empty = all) and
// are not older than since (zero = all), the newest limit of them (limit <= 0 = no limit), newest last.
func Filter(lines []LogLine, minLevel, q string, since time.Time, limit int) []LogLine {
	q = strings.ToLower(q)
	out := []LogLine{}
	for _, l := range lines {
		if levelRank[l.Level] < levelRank[minLevel] || !strings.Contains(strings.ToLower(l.Text), q) || l.At.Before(since) {
			continue
		}
		out = append(out, l)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
