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

func duplicateDisplayIDs(t *testing.T, home string) {
	t.Helper()
	for _, args := range [][]string{{"new", "root"}, {"add", "branch", "--parent", "1"}, {"add", "child", "--parent", "2"}} {
		if out, err := run(home, args...); err != nil {
			t.Fatal(out, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(home, ".tque", "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".tque", "tasks", entries[0].Name())
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	var tasks []map[string]json.RawMessage
	if err := json.Unmarshal(f["tasks"], &tasks); err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		task["id"] = json.RawMessage("2")
	}
	f["tasks"], err = json.Marshal(tasks)
	if err != nil {
		t.Fatal(err)
	}
	b, err = json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSplitCLIAutomaticDisplayIDRepair(t *testing.T) {
	h := t.TempDir()
	duplicateDisplayIDs(t, h)
	c := New(Options{Home: func() (string, error) { return h, nil }})
	out, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	c.SetOut(out)
	c.SetErr(stderr)
	c.SetArgs([]string{"ls", "--all", "--json"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	var rows []engine.View
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 3 || !strings.Contains(stderr.String(), "表示番号の重複を自動修正") {
		t.Fatal(out.String(), stderr.String(), err)
	}
	seen := map[int64]bool{}
	for _, row := range rows {
		if seen[row.ID] {
			t.Fatal("duplicate ID", rows)
		}
		seen[row.ID] = true
	}
	if !seen[1] || !seen[2] || !seen[4] {
		t.Fatal(rows)
	}
}

func TestSplitCLIRejectsUpdateAfterAutomaticRepair(t *testing.T) {
	h := t.TempDir()
	duplicateDisplayIDs(t, h)
	if out, err := run(h, "edit", "2", "--title", "must not apply"); err == nil || !strings.Contains(err.Error(), "RevisionConflict") || !strings.Contains(out, "表示番号の重複を自動修正") {
		t.Fatal(out, err)
	}
	if out, err := run(h, "ls", "--all"); err != nil || strings.Contains(out, "must not apply") {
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
