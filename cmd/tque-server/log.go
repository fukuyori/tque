package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Log retention: server.log keeps the lines of the last 90 days. Older lines
// are removed when the log is opened, and by the first line written 24 hours
// or more after the previous removal.
const (
	logKeep  = 90 * 24 * time.Hour
	logPrune = 24 * time.Hour
)

type logFile struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	pruned time.Time
	now    func() time.Time
}

func openLog(dir string) (*logFile, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &logFile{path: filepath.Join(dir, "server.log"), now: time.Now}
	l.prune()
	return l, l.open()
}

func (l *logFile) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		l.f = nil
		return err
	}
	l.f = f
	return nil
}

// Printf writes one timestamped line. If the file could not be reopened
// after a removal, every later line tries again, so a passing failure loses
// only the lines written while it lasts.
func (l *logFile) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.now().Sub(l.pruned) >= logPrune {
		l.f.Close()
		l.f = nil
		l.prune()
	}
	if l.f == nil && l.open() != nil {
		return
	}
	fmt.Fprintf(l.f, "%s %s\n", l.now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// prune rewrites server.log without the lines older than logKeep. The file
// must be closed. A line that does not start with a time (the rest of a
// message that held a line break) goes with the line before it. On an error
// the log is left as it is.
func (l *logFile) prune() {
	l.pruned = l.now()
	data, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	kept := pruneLines(data, l.now().Add(-logKeep))
	if len(kept) == len(data) {
		return
	}
	tmp := l.path + ".tmp"
	if os.WriteFile(tmp, kept, 0o600) != nil {
		os.Remove(tmp)
		return
	}
	if os.Rename(tmp, l.path) != nil {
		os.Remove(tmp)
	}
}

// pruneLines returns the lines of data written at or after cutoff.
func pruneLines(data []byte, cutoff time.Time) []byte {
	var out bytes.Buffer
	keep := true
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), len(data)+1)
	for sc.Scan() {
		line := sc.Bytes()
		if sp := bytes.IndexByte(line, ' '); sp > 0 {
			if t, err := time.Parse(time.RFC3339, string(line[:sp])); err == nil {
				keep = !t.Before(cutoff)
			}
		}
		if keep {
			out.Write(line)
			out.WriteByte('\n')
		}
	}
	if sc.Err() != nil {
		return data
	}
	return out.Bytes()
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	return f.Close()
}
