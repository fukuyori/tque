package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"tque/internal/engine"
	"tque/internal/model"
)

func duplicateIDFixture(t *testing.T) *Store {
	t.Helper()
	s := splitStore(t)
	if err := os.MkdirAll(filepath.Join(s.Dir, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	task := func(key string, id int64, parent string, deps ...string) storedTask {
		return storedTask{Key: key, ParentKey: parent, DependencyKeys: deps, Task: model.Task{ID: id, Title: key, Status: "todo", Progress: 40, ProgressMode: "manual", CreatedAt: "2026-12-14T00:00:00Z", UpdatedAt: "2026-12-14T00:00:00Z", Note: "keep note", Assignee: "keep assignee"}}
	}
	for name, f := range map[string]splitFile{
		"tasks.json":   {Format: 1, HighID: 20, Branches: []string{"a", "b", "c"}, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 3, Tasks: []storedTask{task("root", 1, "")}}},
		"tasks/a.json": {Format: 1, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 4, Tasks: []storedTask{task("a", 7, "root"), task("a-child", 8, "a", "a")}}},
		"tasks/b.json": {Format: 1, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 5, Tasks: []storedTask{task("b-child", 8, "b", "b"), task("b", 7, "root")}}},
		"tasks/c.json": {Format: 1, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 6, Tasks: []storedTask{task("c", 9, "root")}}},
	} {
		writeSplitFixture(t, s, name, f)
	}
	return s
}

func writeSplitFixture(t *testing.T, s *Store, name string, f splitFile) {
	t.Helper()
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, filepath.FromSlash(name)), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSplitAutomaticallyRepairsDuplicateIDs(t *testing.T) {
	s := duplicateIDFixture(t)
	before := splitSnapshot(t, s)
	d, err := s.Read(context.Background())
	if err != nil || d.Incomplete || len(d.Tasks) != 6 || len(d.ReassignedIDs) != 2 || len(d.Warnings) != 2 {
		t.Fatal(d, err)
	}
	byKey := map[string]model.Task{}
	for _, task := range d.Tasks {
		byKey[task.InternalID] = task
	}
	if byKey["a"].ID != 7 || byKey["a-child"].ID != 8 || byKey["b"].ID != 21 || byKey["b-child"].ID != 22 {
		t.Fatal(byKey)
	}
	if *byKey["b-child"].ParentID != 21 || !reflect.DeepEqual(byKey["b-child"].DependsOn, []int64{21}) || *byKey["b"].ParentID != 1 {
		t.Fatal("references changed", byKey)
	}
	after := splitSnapshot(t, s)
	for _, name := range []string{"tasks/a.json", "tasks/c.json"} {
		if !bytes.Equal(before[name], after[name]) {
			t.Fatal("unrelated file changed", name)
		}
	}
	for _, name := range []string{"tasks.json", "tasks/b.json"} {
		if !bytes.Equal(before[name], readBytes(t, filepath.Join(s.Dir, filepath.FromSlash(name)+".backup"))) {
			t.Fatal("original backup missing", name)
		}
		old, _ := decodeSplit(before[name])
		next, _ := decodeSplit(after[name])
		if next.Revision != old.Revision+1 {
			t.Fatal("file revision not incremented", name)
		}
		for _, oldTask := range old.Tasks {
			for _, nextTask := range next.Tasks {
				if oldTask.Key == nextTask.Key {
					oldTask.ID = nextTask.ID
					if !reflect.DeepEqual(oldTask, nextTask) {
						t.Fatal("changed attributes or stable references", name, oldTask, nextTask)
					}
				}
			}
		}
	}
	common, _ := decodeSplit(after["tasks.json"])
	if common.HighID != 22 {
		t.Fatal(common.HighID)
	}
	second, err := s.Read(context.Background())
	if err != nil || len(second.ReassignedIDs) != 0 || len(second.Warnings) != 0 || second.Revision != d.Revision {
		t.Fatal(second, err)
	}
	for name, b := range after {
		if !bytes.Equal(b, splitSnapshot(t, s)[name]) {
			t.Fatal("second read rewrote files", name)
		}
	}
}

func TestSplitRepairCommonTaskReferences(t *testing.T) {
	s := duplicateIDFixture(t)
	common, err := decodeSplit(readBytes(t, filepath.Join(s.Dir, "tasks.json")))
	if err != nil {
		t.Fatal(err)
	}
	common.Tasks[0].ID = 7
	writeSplitFixture(t, s, "tasks.json", common)
	d, err := s.Read(context.Background())
	if err != nil || len(d.ReassignedIDs) != 3 {
		t.Fatal(d, err)
	}
	for _, task := range d.Tasks {
		if task.InternalID == "root" && task.ID != 23 {
			t.Fatal(task)
		}
		if task.InternalID == "a" || task.InternalID == "b" || task.InternalID == "c" {
			if *task.ParentID != 23 {
				t.Fatal(task)
			}
		}
	}
}

func TestSplitRepairWhileFilesMissing(t *testing.T) {
	for _, missing := range []string{"tasks/c.json", "tasks.json"} {
		t.Run(missing, func(t *testing.T) {
			s := duplicateIDFixture(t)
			if err := os.Remove(filepath.Join(s.Dir, filepath.FromSlash(missing))); err != nil {
				t.Fatal(err)
			}
			d, err := s.Read(context.Background())
			if err != nil || !d.Incomplete || len(d.ReassignedIDs) != 2 {
				t.Fatal(d, err)
			}
			if _, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(missing))); !os.IsNotExist(err) {
				t.Fatal("missing file recreated", err)
			}
			if missing == "tasks.json" {
				branch, err := decodeSplit(readBytes(t, filepath.Join(s.Dir, "tasks/b.json")))
				if err != nil {
					t.Fatal(err)
				}
				for _, task := range branch.Tasks {
					if task.Key == "b" && task.ParentKey != "root" {
						t.Fatal("orphan parent reference lost", task)
					}
				}
			}
		})
	}
}

func TestSplitRepairRefusesPendingUpdate(t *testing.T) {
	s := duplicateIDFixture(t)
	title := "must not be applied"
	r, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 7, Patch: engine.Patch{Title: &title}})
	if kind(err) != "RevisionConflict" || r.Changed || len(r.Document.ReassignedIDs) != 2 {
		t.Fatal(r, err)
	}
	d, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range d.Tasks {
		if task.Title == title {
			t.Fatal("pending update applied to ambiguous number")
		}
	}
	if _, err := svc(s).Execute(context.Background(), &d.Revision, engine.Request{Op: "edit", ID: 21, Patch: engine.Patch{Title: &title}}); err != nil {
		t.Fatal(err)
	}
}

func TestSplitInvalidDataDoesNotTriggerRepair(t *testing.T) {
	for _, invalid := range []string{"title", "nonpositive ID", "internal ID", "overflow"} {
		t.Run(invalid, func(t *testing.T) {
			s := duplicateIDFixture(t)
			name := "tasks/b.json"
			if invalid == "overflow" {
				name = "tasks.json"
			}
			f, err := decodeSplit(readBytes(t, filepath.Join(s.Dir, filepath.FromSlash(name))))
			if err != nil {
				t.Fatal(err)
			}
			switch invalid {
			case "title":
				f.Tasks[0].Title = "invalid\a"
			case "nonpositive ID":
				f.Tasks[0].ID = 0
			case "internal ID":
				f.Tasks[0].Key = "a-child"
			case "overflow":
				f.HighID = math.MaxInt64
			}
			writeSplitFixture(t, s, name, f)
			before := splitSnapshot(t, s)
			if _, err := s.Read(context.Background()); err == nil {
				t.Fatal("expected error")
			}
			for name, b := range before {
				if !bytes.Equal(b, splitSnapshot(t, s)[name]) {
					t.Fatal("invalid input was rewritten", name)
				}
				if _, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(name)+".backup")); !os.IsNotExist(err) {
					t.Fatal("invalid input backed up", name)
				}
			}
		})
	}
}

func TestSplitRepairInterruptedSaveRecovers(t *testing.T) {
	s := duplicateIDFixture(t)
	s.fault = func(stage string) error {
		if stage == "tasks/b.json:replace" {
			return fmt.Errorf("interrupted repair")
		}
		return nil
	}
	if _, err := s.Read(context.Background()); kind(err) != "CommitUncertain" {
		t.Fatal(err)
	}
	s.fault = nil
	d, err := s.Read(context.Background())
	if err != nil || len(d.Tasks) != 6 || len(d.ReassignedIDs) != 0 {
		t.Fatal(d, err)
	}
	seen := map[int64]bool{}
	for _, task := range d.Tasks {
		if seen[task.ID] {
			t.Fatal("duplicate after recovery")
		}
		seen[task.ID] = true
	}
}

func TestSplitRepairDoesNotOverwriteChangedSnapshot(t *testing.T) {
	s := duplicateIDFixture(t)
	d, _, err := s.readSplit()
	if err != nil {
		t.Fatal(err)
	}
	f, err := decodeSplit(readBytes(t, filepath.Join(s.Dir, "tasks/c.json")))
	if err != nil {
		t.Fatal(err)
	}
	f.Tasks[0].Title = "arrived after initial read"
	writeSplitFixture(t, s, "tasks/c.json", f)
	groups, _, err := fileAssignments(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveSplit(context.Background(), d, groups, false); kind(err) != "RevisionConflict" {
		t.Fatal(err)
	}
	b := readBytes(t, filepath.Join(s.Dir, "tasks/c.json"))
	if !strings.Contains(string(b), "arrived after initial read") {
		t.Fatal("new input overwritten")
	}
}
