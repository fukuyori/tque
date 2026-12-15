package storage

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			out = append(out, p+":"+info.ModTime().String())
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func readImport(t *testing.T, dir string) (ImportSource, error) {
	t.Helper()
	before := listFiles(t, dir)
	s := &Store{Dir: dir, journalRoot: t.TempDir()}
	src, err := s.readForImport()
	after := listFiles(t, dir)
	if len(before) != len(after) {
		t.Fatal("files changed", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatal("files changed", before[i], after[i])
		}
	}
	if _, e := os.Stat(filepath.Join(dir, "lock")); e == nil {
		t.Fatal("lock file created")
	}
	return src, err
}

func TestReadForImportSingleFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "tasks.json", []byte(legacyTasks))
	src, err := readImport(t, dir)
	if err != nil || len(src.Document.Tasks) != 4 || src.HighID != 0 || len(src.Files) != 1 {
		t.Fatal(src, err)
	}
	child := src.Document.Tasks[3]
	if child.InternalID != "legacy-9" || *child.ParentID != 8 || len(child.DependsOn) != 2 {
		t.Fatal(child)
	}
}

func TestReadForImportSplit(t *testing.T) {
	dir := writeSplit(t, map[string]splitFile{
		"tasks.json":   common(20, []string{"a"}, task("root", 1, "")),
		"tasks/a.json": branch(task("a", 2, "root"), task("a-child", 3, "a", "a")),
	})
	src, err := readImport(t, dir)
	if err != nil || len(src.Document.Tasks) != 3 || src.HighID != 20 || len(src.Files) != 2 {
		t.Fatal(src, err)
	}
	c := src.Document.Tasks[2]
	if c.ID != 3 || *c.ParentID != 2 || c.DependsOn[0] != 2 || c.Note != "keep note" || c.Assignee != "keep assignee" {
		t.Fatal(c)
	}
}

func TestReadForImportRefusals(t *testing.T) {
	ok := map[string]splitFile{
		"tasks.json":   common(0, []string{"a", "b"}, task("root", 1, "")),
		"tasks/a.json": branch(task("a", 2, "root")),
		"tasks/b.json": branch(task("b", 3, "root")),
	}
	clone := func(edit func(map[string]splitFile)) map[string]splitFile {
		m := map[string]splitFile{}
		for k, v := range ok {
			m[k] = v
		}
		edit(m)
		return m
	}
	for name, c := range map[string]struct {
		files map[string]splitFile
		kind  string
	}{
		"missing branch": {clone(func(m map[string]splitFile) { delete(m, "tasks/b.json") }), "IncompleteData"},
		"missing common": {clone(func(m map[string]splitFile) { delete(m, "tasks.json") }), "IncompleteData"},
		"duplicate IDs":  {clone(func(m map[string]splitFile) { m["tasks/b.json"] = branch(task("b", 2, "root")) }), "DuplicateIDs"},
		"cross-file dependency": {clone(func(m map[string]splitFile) {
			m["tasks/b.json"] = branch(task("b", 3, "root", "a"))
		}), "CorruptData"},
		"duplicate internal ID": {clone(func(m map[string]splitFile) { m["tasks/b.json"] = branch(task("a", 3, "root")) }), "CorruptData"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readImport(t, writeSplit(t, c.files)); kind(err) != c.kind {
				t.Fatal(err)
			}
		})
	}
	dir := writeSplit(t, ok)
	writeFile(t, dir, "tasks/a.json", []byte("{"))
	if _, err := readImport(t, dir); kind(err) != "CorruptData" {
		t.Fatal(err)
	}
}

func TestReadForImportRefusesUnfinishedJournal(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "tasks.json", []byte(legacyTasks))
	journal := t.TempDir()
	writeFile(t, journal, "split-transaction.json", []byte(`{"changes":[]}`))
	s := &Store{Dir: dir, journalRoot: journal}
	if _, err := s.readForImport(); kind(err) != "RecoveryPending" {
		t.Fatal(err)
	}
}

func TestReadForImportRejectsMissingData(t *testing.T) {
	if _, err := ReadForImport(t.TempDir()); kind(err) != "NotFound" {
		t.Fatal(err)
	}
	if _, err := ReadForImport(filepath.Join(t.TempDir(), "none")); kind(err) != "NotFound" {
		t.Fatal(err)
	}
}
