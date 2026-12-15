package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"tque/internal/model"
)

func kind(e error) string {
	var v *model.Error
	if errors.As(e, &v) {
		return v.Kind
	}
	return ""
}

// encode writes a document as tque 0.9 did (schema 6), for test fixtures.
func encode(d model.Document) ([]byte, error) {
	keys := map[int64]string{}
	seen := map[string]bool{}
	for _, t := range d.Tasks {
		if t.InternalID == "" || seen[t.InternalID] {
			return nil, fmt.Errorf("missing/duplicate internal ID for #%d", t.ID)
		}
		keys[t.ID] = t.InternalID
		seen[t.InternalID] = true
	}
	out := storedDocument{SchemaVersion: model.SchemaVersion, Revision: d.Revision, Tasks: []storedTask{}}
	for _, t := range d.Tasks {
		s := storedTask{Task: t, Key: t.InternalID}
		if t.ParentID != nil {
			var ok bool
			s.ParentKey, ok = keys[*t.ParentID]
			if !ok {
				return nil, fmt.Errorf("missing parent of #%d", t.ID)
			}
		}
		for _, id := range t.DependsOn {
			key, ok := keys[id]
			if !ok {
				return nil, fmt.Errorf("missing dependency of #%d", t.ID)
			}
			s.DependencyKeys = append(s.DependencyKeys, key)
		}
		sort.Strings(s.DependencyKeys)
		out.Tasks = append(out.Tasks, s)
	}
	return json.MarshalIndent(out, "", "  ")
}

// task is a stored task for split fixtures.
func task(key string, id int64, parent string, deps ...string) storedTask {
	return storedTask{Key: key, ParentKey: parent, DependencyKeys: deps, Task: model.Task{ID: id, Title: key, Status: "todo", Progress: 40, ProgressMode: "manual", CreatedAt: "2026-12-14T00:00:00Z", UpdatedAt: "2026-12-14T00:00:00Z", Note: "keep note", Assignee: "keep assignee"}}
}

func common(high int64, branches []string, tasks ...storedTask) splitFile {
	return splitFile{Format: 1, HighID: high, Branches: branches, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 1, Tasks: tasks}}
}

func branch(tasks ...storedTask) splitFile {
	return splitFile{Format: 1, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Revision: 1, Tasks: tasks}}
}

// writeSplit writes split files (name -> content) into a new folder.
func writeSplit(t *testing.T, files map[string]splitFile) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tasks"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, f := range files {
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, name, b)
	}
	return dir
}

func writeFile(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), b, 0o600); err != nil {
		t.Fatal(err)
	}
}
