package tui

import (
	"context"
	"encoding/json"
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

func TestSplitTUIRejectsAmbiguousEditDuringAutomaticRenumber(t *testing.T) {
	dir := t.TempDir()
	s := engine.Service{Repo: &storage.Store{Dir: dir, Split: true}}
	var r engine.Result
	for i, title := range []string{"root", "branch", "child"} {
		req := engine.Request{Op: "add", Patch: engine.Patch{Title: &title}}
		if i > 0 {
			parent := int64(i)
			req.Patch.ParentSet, req.Patch.Parent = true, &parent
		}
		var err error
		r, err = s.Execute(context.Background(), nil, req)
		if err != nil {
			t.Fatal(err)
		}
	}
	m := New(s, dir, r.Document)
	m.selected = 2
	press(m, "e")
	m.input.set("must not apply")
	entries, err := os.ReadDir(filepath.Join(dir, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tasks", entries[0].Name())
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
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("no save request")
	}
	m.Update(cmd())
	if m.mode != "list" || !strings.Contains(m.notice, "番号") || len(m.doc.Tasks) != 3 {
		t.Fatal(m.mode, m.notice, m.doc)
	}
	seen := map[int64]bool{}
	for _, task := range m.doc.Tasks {
		if task.Title == "must not apply" || seen[task.ID] {
			t.Fatal(task)
		}
		seen[task.ID] = true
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
