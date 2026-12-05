package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LogBuffer keeps a bounded in-memory tail of a host's log and appends to a
// file when one is configured. It is safe for concurrent tsnet and HTTP use.
type LogBuffer struct {
	mu    sync.Mutex
	lines []string
	max   int
	file  *os.File
}

func NewLogBuffer(path, name string, max int) *LogBuffer {
	if max <= 0 {
		max = 2000
	}
	b := &LogBuffer{max: max}
	if path == "" {
		return b
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			b.file = f
		}
	}
	return b
}

// Logf implements the logger.Logf shape used by tsnet.
func (b *LogBuffer) Logf(format string, a ...any) {
	if b == nil {
		return
	}
	b.Write([]byte(fmt.Sprintf(format, a...)))
}

func (b *LogBuffer) Write(p []byte) (int, error) {
	if b == nil {
		return len(p), nil
	}
	line := time.Now().Format(time.RFC3339) + " " + string(p)
	b.mu.Lock()
	b.lines = append(b.lines, line)
	if len(b.lines) > b.max {
		b.lines = b.lines[len(b.lines)-b.max:]
	}
	if b.file != nil {
		_, _ = b.file.WriteString(line)
	}
	b.mu.Unlock()
	return len(p), nil
}

// Lines returns up to n of the most recent lines. n <= 0 returns all buffered.
func (b *LogBuffer) Lines(n int) []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.lines) {
		n = len(b.lines)
	}
	out := make([]string, n)
	copy(out, b.lines[len(b.lines)-n:])
	return out
}

func (b *LogBuffer) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.file != nil {
		_ = b.file.Close()
		b.file = nil
	}
	b.mu.Unlock()
}
