package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Log rotation: one previous file is kept.
const maxLog = 1 << 20

type logFile struct {
	mu   sync.Mutex
	path string
	f    *os.File
}

func openLog(dir string) (*logFile, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &logFile{path: filepath.Join(dir, "server.log")}
	return l, l.open()
}

func (l *logFile) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	l.f = f
	return nil
}

// Printf writes one timestamped line.
func (l *logFile) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, err := l.f.Stat(); err == nil && st.Size() > maxLog {
		l.f.Close()
		os.Rename(l.path, l.path+".1")
		if l.open() != nil {
			return
		}
	}
	fmt.Fprintf(l.f, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
