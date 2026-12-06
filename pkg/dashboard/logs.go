package dashboard

import (
	"fmt"
	"sort"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// LogEntry is a log message shown in the dashboard
type LogEntry struct {
	Seq     uint64            `json:"seq"`
	Time    time.Time         `json:"time"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// LogBuffer is a logrus hook that keeps the most recent log entries in memory.
// Only entries at info level or above are kept: debug and trace logs can include credentials.
type LogBuffer struct {
	mutex   sync.RWMutex
	entries []LogEntry
	size    int
	seq     uint64
}

// NewLogBuffer creates a buffer holding up to size entries
func NewLogBuffer(size int) *LogBuffer {
	return &LogBuffer{size: size, entries: make([]LogEntry, 0, size)}
}

// Levels implements logrus.Hook
func (b *LogBuffer) Levels() []log.Level {
	return []log.Level{log.PanicLevel, log.FatalLevel, log.ErrorLevel, log.WarnLevel, log.InfoLevel}
}

// Fire implements logrus.Hook
func (b *LogBuffer) Fire(entry *log.Entry) error {
	var fields map[string]string
	for key, value := range entry.Data {
		if key == "notify" {
			continue
		}
		if fields == nil {
			fields = map[string]string{}
		}
		if err, ok := value.(error); ok {
			fields[key] = err.Error()
		} else {
			fields[key] = fmt.Sprint(value)
		}
	}

	b.mutex.Lock()
	defer b.mutex.Unlock()

	b.seq++
	if len(b.entries) == b.size {
		copy(b.entries, b.entries[1:])
		b.entries = b.entries[:b.size-1]
	}
	b.entries = append(b.entries, LogEntry{
		Seq:     b.seq,
		Time:    entry.Time,
		Level:   entry.Level.String(),
		Message: entry.Message,
		Fields:  fields,
	})
	return nil
}

// Since returns the entries logged after the entry with the given sequence number
func (b *LogBuffer) Since(seq uint64) []LogEntry {
	b.mutex.RLock()
	defer b.mutex.RUnlock()

	start := sort.Search(len(b.entries), func(i int) bool { return b.entries[i].Seq > seq })
	return append([]LogEntry{}, b.entries[start:]...)
}
