package main

import (
	"strings"
	"sync"
	"time"
)

// journal keeps the last lines in memory. Writing never waits for the window,
// so whatever happens on screen cannot stop the bridge.
type journal struct {
	mu    sync.Mutex
	lines []string
	total int // lines ever written
}

const maxLines = 500

func (j *journal) Write(b []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			j.lines = append(j.lines, time.Now().Format("15:04:05")+"  "+line)
			j.total++
		}
	}
	if n := len(j.lines) - maxLines; n > 0 {
		j.lines = append([]string(nil), j.lines[n:]...)
	}
	return len(b), nil
}

// since returns the lines after position from, and the new position.
func (j *journal) since(from int) ([]string, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := min(j.total-from, len(j.lines))
	return append([]string(nil), j.lines[len(j.lines)-n:]...), j.total
}
