package storage

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"tque/internal/engine"
)

func splitStore(t *testing.T) *Store {
	t.Helper()
	return &Store{Dir: t.TempDir(), Split: true, journalRoot: t.TempDir()}
}

func splitAdd(t *testing.T, s *Store, title string, parent int64) engine.Result {
	t.Helper()
	r := addRequest(title)
	if parent != 0 {
		r.Patch.ParentSet, r.Patch.Parent = true, &parent
	}
	res, err := svc(s).Execute(context.Background(), nil, r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func splitSnapshot(t *testing.T, s *Store) map[string][]byte {
	t.Helper()
	inputs, _, err := s.splitInputs()
	if err != nil {
		t.Fatal(err)
	}
	return inputs
}

func TestSplitOnlyChangedBranchIsWritten(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "project", 0)
	a := splitAdd(t, s, "branch A", 1)
	keyA := a.Document.Tasks[1].InternalID
	b := splitAdd(t, s, "branch B", 1)
	keyB := b.Document.Tasks[2].InternalID
	splitAdd(t, s, "child", 2)
	before := splitSnapshot(t, s)
	common, err := decodeSplit(before["tasks.json"])
	if err != nil || len(common.Tasks) != 1 || len(common.Branches) != 2 {
		t.Fatal(common, err)
	}
	f, err := decodeSplit(before[branchName(keyA)])
	if err != nil || len(f.Tasks) != 2 {
		t.Fatal(f, err)
	}
	title := "edited"
	res, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 4, Patch: engine.Patch{Title: &title}})
	if err != nil || !res.Changed {
		t.Fatal(res, err)
	}
	after := splitSnapshot(t, s)
	if !bytes.Equal(before["tasks.json"], after["tasks.json"]) || !bytes.Equal(before[branchName(keyB)], after[branchName(keyB)]) || bytes.Equal(before[branchName(keyA)], after[branchName(keyA)]) {
		t.Fatal("unrelated files changed, or edit missing")
	}
	if !bytes.Equal(before[branchName(keyA)], readBytes(t, filepath.Join(s.Dir, filepath.FromSlash(branchName(keyA))+".backup"))) {
		t.Fatal("branch backup differs")
	}
	oldRevision := res.Document.Revision
	if _, err := svc(s).Execute(context.Background(), &a.Document.Revision, engine.Request{Op: "edit", ID: 4, Patch: engine.Patch{Title: &title}}); kind(err) != "RevisionConflict" {
		t.Fatal(err)
	}
	res, err = svc(s).Execute(context.Background(), &oldRevision, engine.Request{Op: "edit", ID: 4, Patch: engine.Patch{Title: &title}})
	if err != nil || res.Changed {
		t.Fatal("no-op changed storage", err)
	}
}

func TestSplitRestrictionsAndRenumber(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "root", 0)
	splitAdd(t, s, "branch", 1)
	splitAdd(t, s, "child", 2)
	splitAdd(t, s, "other child", 2)
	splitAdd(t, s, "other branch", 1)
	ctx := context.Background()
	if _, err := svc(s).Execute(ctx, nil, engine.Request{Op: "edit", ID: 3, Patch: engine.Patch{DepsSet: true, Deps: []int64{4}}}); err != nil {
		t.Fatal(err)
	}
	before := splitSnapshot(t, s)
	for _, dep := range []int64{1, 5} {
		if _, err := svc(s).Execute(ctx, nil, engine.Request{Op: "edit", ID: 3, Patch: engine.Patch{DepsSet: true, Deps: []int64{dep}}}); kind(err) != "CrossFileDependency" {
			t.Fatal(err)
		}
	}
	parent := int64(1)
	if _, err := svc(s).Execute(ctx, nil, engine.Request{Op: "edit", ID: 3, Patch: engine.Patch{ParentSet: true, Parent: &parent, DepsSet: true}}); kind(err) != "HierarchyMove" {
		t.Fatal(err)
	}
	for name, b := range before {
		if !bytes.Equal(b, splitSnapshot(t, s)[name]) {
			t.Fatal("rejected edit changed data")
		}
	}
	r, err := svc(s).Execute(ctx, nil, engine.Request{Op: "renumber", ID: 2, NewID: 5})
	if err != nil || len(r.Document.Tasks) != 5 {
		t.Fatal(r, err)
	}
	for _, task := range r.Document.Tasks {
		if task.Title == "child" && (*task.ParentID != 5 || len(task.DependsOn) != 1 || task.DependsOn[0] != 3) {
			t.Fatal(task)
		}
	}
}

func TestSplitMissingAndCorruptFiles(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "root", 0)
	a := splitAdd(t, s, "branch", 1)
	key := a.Document.Tasks[1].InternalID
	splitAdd(t, s, "other", 1)
	path := filepath.Join(s.Dir, filepath.FromSlash(branchName(key)))
	data := readBytes(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	d, err := s.Read(context.Background())
	if err != nil || !d.Incomplete || len(d.Tasks) != 2 {
		t.Fatal(d, err)
	}
	title := "available edit"
	if _, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 3, Patch: engine.Patch{Title: &title}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing branch recreated")
	}
	r := splitAdd(t, s, "new", 1)
	if r.ID != 4 {
		t.Fatal("reused missing display number", r.ID)
	}
	if _, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "rm", ID: 1, Cascade: true}); kind(err) != "IncompleteData" {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	d, err = s.Read(context.Background())
	if err != nil || d.Incomplete || len(d.Tasks) != 4 {
		t.Fatal(d, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background()); kind(err) != "CorruptData" {
		t.Fatal(err)
	}
	if _, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 3, Patch: engine.Patch{Title: &title}}); kind(err) != "CorruptData" {
		t.Fatal(err)
	}
}

func TestSplitMissingCommonPreservesParent(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "root", 0)
	splitAdd(t, s, "branch", 1)
	splitAdd(t, s, "child", 2)
	common := readBytes(t, filepath.Join(s.Dir, "tasks.json"))
	if err := os.Remove(filepath.Join(s.Dir, "tasks.json")); err != nil {
		t.Fatal(err)
	}
	d, err := s.Read(context.Background())
	if err != nil || !d.Incomplete || len(d.Tasks) != 2 {
		t.Fatal(d, err)
	}
	title := "orphan edit"
	if _, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 2, Patch: engine.Patch{Title: &title}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "tasks.json")); !os.IsNotExist(err) {
		t.Fatal("recreated common file")
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "tasks.json"), common, 0600); err != nil {
		t.Fatal(err)
	}
	d, err = s.Read(context.Background())
	if err != nil || d.Incomplete || *d.Tasks[1].ParentID != 1 || d.Tasks[1].Title != title {
		t.Fatal(d, err)
	}
}

func TestSplitMigration(t *testing.T) {
	s := splitStore(t)
	legacy := &Store{Dir: s.Dir, journalRoot: s.journalRoot}
	splitAdd(t, legacy, "root", 0)
	splitAdd(t, legacy, "branch", 1)
	splitAdd(t, legacy, "child", 2)
	original := readBytes(t, filepath.Join(s.Dir, "tasks.json"))
	if _, err := svc(s).Execute(context.Background(), nil, addRequest("blocked")); kind(err) != "MigrationRequired" {
		t.Fatal(err)
	}
	if err := s.MigrateSplit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, readBytes(t, filepath.Join(s.Dir, "tasks.before-split.backup"))) {
		t.Fatal("original not retained")
	}
	if err := s.MigrateSplit(context.Background()); err != nil {
		t.Fatal("idempotent migration", err)
	}
	d, err := s.Read(context.Background())
	if err != nil || len(d.Tasks) != 3 || !d.Split || *d.Tasks[2].ParentID != 2 {
		t.Fatal(d, err)
	}
}

func TestSplitMigrationRejectsCrossFileDependencies(t *testing.T) {
	s := splitStore(t)
	legacy := &Store{Dir: s.Dir, journalRoot: s.journalRoot}
	splitAdd(t, legacy, "root", 0)
	splitAdd(t, legacy, "branch", 1)
	if _, err := svc(legacy).Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 2, Patch: engine.Patch{DepsSet: true, Deps: []int64{1}}}); err != nil {
		t.Fatal(err)
	}
	original := readBytes(t, filepath.Join(s.Dir, "tasks.json"))
	if err := s.MigrateSplit(context.Background()); kind(err) != "CrossFileDependency" {
		t.Fatal(err)
	}
	if !bytes.Equal(original, readBytes(t, filepath.Join(s.Dir, "tasks.json"))) {
		t.Fatal("migration modified source")
	}
}

func TestSplitRecoveryAfterInterruptedMultiFileUpdate(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "root", 0)
	splitAdd(t, s, "branch", 1)
	s.fault = func(stage string) error {
		if stage == "tasks.json:replace" {
			return fmt.Errorf("interrupted")
		}
		return nil
	}
	_, err := svc(s).Execute(context.Background(), nil, engine.Request{Op: "renumber", ID: 1, NewID: 2})
	if kind(err) != "CommitUncertain" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "split-transaction.json")); !os.IsNotExist(err) {
		t.Fatal("journal in Dropbox dataset")
	}
	s.fault = nil
	d, err := s.Read(context.Background())
	if err != nil || len(d.Tasks) != 2 || d.Tasks[1].Title != "root" || *d.Tasks[0].ParentID != 2 {
		t.Fatal(d, err)
	}
	if _, err := os.Stat(filepath.Join(s.journalRoot, "split-transaction.json")); !os.IsNotExist(err) {
		t.Fatal("journal left after recovery")
	}
}

func TestSplitConcurrentLocalCreates(t *testing.T) {
	s := splitStore(t)
	splitAdd(t, s, "root", 0)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			p := int64(1)
			r := addRequest(fmt.Sprintf("branch %d", n))
			r.Patch.ParentSet, r.Patch.Parent = true, &p
			_, err := svc(&Store{Dir: s.Dir, Split: true, journalRoot: s.journalRoot}).Execute(context.Background(), nil, r)
			errors <- err
		}(i)
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Read(context.Background())
	if err != nil || len(d.Tasks) != 9 {
		t.Fatal(d, err)
	}
	for i, task := range d.Tasks {
		if task.ID != int64(i+1) {
			t.Fatal("duplicate or missing ID", d.Tasks)
		}
	}
}

func TestSplitMigrationFailures(t *testing.T) {
	for _, stage := range []string{"tasks.before-split.backup:write", "split-transaction.json:write", "split-transaction.json:durability", "tasks.json:replace", "branch:replace"} {
		t.Run(stage, func(t *testing.T) {
			s := splitStore(t)
			legacy := &Store{Dir: s.Dir, journalRoot: s.journalRoot}
			splitAdd(t, legacy, "root", 0)
			r := splitAdd(t, legacy, "branch", 1)
			key := r.Document.Tasks[1].InternalID
			original := readBytes(t, filepath.Join(s.Dir, "tasks.json"))
			s.fault = func(at string) error {
				if at == stage || stage == "branch:replace" && at == branchName(key)+":replace" {
					return fmt.Errorf("injected %s", stage)
				}
				return nil
			}
			err := s.MigrateSplit(context.Background())
			if err == nil {
				t.Fatal("expected failure")
			}
			s.fault = nil
			if stage == "tasks.before-split.backup:write" || stage == "split-transaction.json:write" {
				if !bytes.Equal(original, readBytes(t, filepath.Join(s.Dir, "tasks.json"))) {
					t.Fatal("source changed before commit")
				}
				if err := s.MigrateSplit(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else if kind(err) != "CommitUncertain" {
				t.Fatal(err)
			}
			d, err := s.Read(context.Background())
			if err != nil || !d.Split || len(d.Tasks) != 2 || *d.Tasks[1].ParentID != 1 {
				t.Fatal(d, err)
			}
			if !bytes.Equal(original, readBytes(t, filepath.Join(s.Dir, "tasks.before-split.backup"))) {
				t.Fatal("migration original lost")
			}
		})
	}
}
