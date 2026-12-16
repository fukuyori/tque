package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneLines(t *testing.T) {
	cutoff := time.Date(2026, 9, 17, 0, 0, 0, 0, time.UTC)
	in := strings.Join([]string{
		"2026-09-16T23:59:59Z old",
		"rest of the old message",
		"2026-09-17T00:00:00Z kept at the cutoff",
		"rest of the kept message",
		"2026-12-16T09:00:00+09:00 new",
		"",
	}, "\n")
	want := strings.Join([]string{
		"2026-09-17T00:00:00Z kept at the cutoff",
		"rest of the kept message",
		"2026-12-16T09:00:00+09:00 new",
		"",
	}, "\n")
	if got := string(pruneLines([]byte(in), cutoff)); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestLogPrunesOnOpenAndDaily(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.log")
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	old := now.Add(-91 * 24 * time.Hour).Format(time.RFC3339)
	edge := now.Add(-89 * 24 * time.Hour).Format(time.RFC3339)
	if err := os.WriteFile(path, []byte(old+" old\n"+edge+" edge\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	l := &logFile{path: path, now: func() time.Time { return now }}
	l.prune()
	if err := l.open(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Printf("first")
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), " old") || !strings.Contains(string(b), " edge") || !strings.Contains(string(b), " first") {
		t.Fatalf("after open:\n%s", b)
	}

	// Two days later the edge line is older than 90 days.
	now = now.Add(2 * 24 * time.Hour)
	l.Printf("second")
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), " edge") || !strings.Contains(string(b), " first") || !strings.Contains(string(b), " second") {
		t.Fatalf("after a day:\n%s", b)
	}
}

// A failed reopen is retried by the next line instead of writing to the
// closed file until the next removal.
func TestLogRetriesAFailedOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.log")
	l := &logFile{path: path, now: time.Now}
	l.pruned = time.Now()
	l.f = nil // as after a failed reopen
	l.Printf("after the failure")
	defer l.Close()
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), " after the failure") {
		t.Fatalf("not written:\n%s", b)
	}
}
