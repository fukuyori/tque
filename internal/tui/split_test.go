package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"tque/internal/engine"
	"tque/internal/storage"
)

func TestSplitBranchExternalChangeAndMissingFile(t *testing.T) {
	dir := t.TempDir()
	s := engine.Service{Repo: &storage.Store{Dir: dir, Split: true}}
	add := func(title string, parent int64) engine.Result {
		t.Helper()
		r := engine.Request{Op: "add", Patch: engine.Patch{Title: &title}}
		if parent != 0 {
			r.Patch.ParentSet, r.Patch.Parent = true, &parent
		}
		res, err := s.Execute(context.Background(), nil, r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	add("root", 0)
	r := add("branch", 1)
	key := r.Document.Tasks[1].InternalID
	m := New(s, dir, r.Document)
	common, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	title := "external branch edit"
	if _, err := s.Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 2, Patch: engine.Patch{Title: &title}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil || string(after) != string(common) {
		t.Fatal("common file changed", err)
	}
	cmd := m.watch()
	if cmd == nil {
		t.Fatal("branch change not detected")
	}
	m.Update(cmd())
	if m.doc.Tasks[1].Title != title {
		t.Fatal("external branch change not applied")
	}
	if err := os.Remove(filepath.Join(dir, "tasks", key+".json")); err != nil {
		t.Fatal(err)
	}
	cmd = m.watch()
	if cmd == nil {
		t.Fatal("missing branch not detected")
	}
	m.Update(cmd())
	if !m.doc.Incomplete || len(m.doc.Tasks) != 1 || !strings.Contains(m.notice, "missing file") {
		t.Fatal(m.doc, m.notice)
	}
}

func TestSplitInitialTUIAdd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	s := engine.Service{Repo: &storage.Store{Dir: dir, Split: true}}
	d, err := s.Repo.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := New(s, dir, d)
	press(m, "a")
	press(m, "x")
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("no save")
	}
	m.Update(cmd())
	if len(m.doc.Tasks) != 1 || m.doc.Tasks[0].Title != "x" || !m.doc.Split {
		t.Fatal(m.doc, m.notice)
	}
}
