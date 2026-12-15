package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tque/internal/client"
	"tque/internal/serverdir"
)

func TestExitCodeNotSentAndUnknown(t *testing.T) {
	if ExitCode(&client.NotSentError{URL: "x", Err: errors.New("refused")}) != 4 {
		t.Fatal("not sent must be 4")
	}
	// Request IDs are "<epoch>.<random>"; anything else is refused.
	if _, err := run(t.TempDir(), "request", "unknown-id"); ExitCode(err) != 1 {
		t.Fatal(err)
	}
}

func TestRequestExportAndImport(t *testing.T) {
	h := t.TempDir()
	// A request of another DB generation is never run and cannot be confirmed.
	if out, err := run(h, "request", "old-epoch.never-sent"); err != nil || !strings.Contains(out, "確認不能") {
		t.Fatal(out, err)
	}
	for _, args := range [][]string{{"new", "a"}, {"new", "b"}, {"done", "2"}} {
		if out, err := run(h, args...); err != nil {
			t.Fatal(out, err)
		}
	}
	out, err := run(h, "export")
	var rows []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 2 || strings.Contains(out, "internal") {
		t.Fatal(out, err)
	}
	file := filepath.Join(t.TempDir(), "out.json")
	if _, err := run(h, "export", file); err != nil {
		t.Fatal(err)
	}
	if _, err := run(h, "export", file); ExitCode(err) != 1 {
		t.Fatal("export overwrote an existing file", err)
	}
	// The database is initialized, so import is refused.
	old := t.TempDir()
	os.WriteFile(filepath.Join(old, "tasks.json"), []byte(`{"schema_version":6,"revision":1,"tasks":[]}`), 0o600)
	if _, err := run(h, "import", old); ExitCode(err) != 1 || !strings.Contains(err.Error(), "AlreadyInitialized") {
		t.Fatal(err)
	}
	// A fresh database accepts the import.
	if out, err := run(t.TempDir(), "import", old); err != nil || !strings.Contains(out, "取り込みました: 0件") {
		t.Fatal(out, err)
	}
}

func TestTokenCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	id, err := serverdir.Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{Version: "test", Connect: testConnect, ServerDir: func() (string, error) { return dir, nil }, Home: func() (string, error) { return t.TempDir(), nil }})
	var b strings.Builder
	c.SetOut(&b)
	c.SetArgs([]string{"token", "show"})
	if err := c.Execute(); err != nil || !strings.Contains(b.String(), id.Token) || !strings.Contains(b.String(), id.Fingerprint) {
		t.Fatal(b.String(), err)
	}
	c = New(Options{Version: "test", Connect: testConnect, ServerDir: func() (string, error) { return filepath.Join(t.TempDir(), "none"), nil }, Home: func() (string, error) { return t.TempDir(), nil }})
	c.SetArgs([]string{"token", "renew"})
	if err := c.Execute(); err == nil {
		t.Fatal("renew without a server folder")
	}
}

// The split-file limits of 0.9 are gone: parents may move across levels and
// dependencies may cross level-two subtrees.
func TestMovesAndDependenciesAcrossSubtrees(t *testing.T) {
	h := t.TempDir()
	for _, args := range [][]string{
		{"new", "root"}, {"add", "a", "--parent", "1"}, {"add", "b", "--parent", "1"},
		{"add", "a-child", "--parent", "2"},
		{"edit", "4", "--dep", "3"},
		{"edit", "4", "--parent", "1"},
		{"edit", "3", "--parent", "2"},
	} {
		if out, err := run(h, args...); err != nil {
			t.Fatal(args, out, err)
		}
	}
	out, err := run(h, "show", "3")
	if err != nil || !strings.Contains(out, "#2") {
		t.Fatal(out, err)
	}
}
