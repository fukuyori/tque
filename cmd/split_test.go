package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"tque/internal/engine"
	"tque/internal/storage"
)

func TestSplitInstallationCLI(t *testing.T) {
	h := t.TempDir()
	dir := filepath.Join(h, ".tque")
	legacy := engine.Service{Repo: &storage.Store{Dir: dir}}
	title := "original"
	if _, err := legacy.Execute(context.Background(), nil, engine.Request{Op: "add", Patch: engine.Patch{Title: &title}}); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(h, "edit", "1", "--title", "blocked"); err == nil || !strings.Contains(err.Error(), "MigrationRequired") {
		t.Fatal(err)
	}
	if out, err := run(h, "migrate-split"); err != nil || !strings.Contains(out, "完了") {
		t.Fatal(out, err)
	}
	backup, err := os.ReadFile(filepath.Join(dir, "tasks.before-split.backup"))
	if err != nil || !bytes.Equal(original, backup) {
		t.Fatal("migration backup", err)
	}
	if out, err := run(h, "edit", "1", "--title", "updated"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := run(h, "migrate-split"); err != nil {
		t.Fatal(out, err)
	}
}

func TestSplitCLIWarningDoesNotBreakJSON(t *testing.T) {
	h := t.TempDir()
	for _, args := range [][]string{{"new", "root"}, {"add", "branch", "--parent", "1"}} {
		if out, err := run(h, args...); err != nil {
			t.Fatal(out, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(h, ".tque", "tasks"))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if err := os.Remove(filepath.Join(h, ".tque", "tasks", entries[0].Name())); err != nil {
		t.Fatal(err)
	}
	c := New(Options{Home: func() (string, error) { return h, nil }})
	out, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	c.SetOut(out)
	c.SetErr(stderr)
	c.SetArgs([]string{"ls", "--all", "--json"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	var rows []engine.View
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 1 || !strings.Contains(stderr.String(), "missing file") {
		t.Fatal(out.String(), stderr.String(), err)
	}
}
