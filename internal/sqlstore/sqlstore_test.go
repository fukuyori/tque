package sqlstore

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"tque/internal/engine"
	"tque/internal/model"
)

var now = time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "tque.db"), OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// write applies r in one transaction the way the server will.
func write(t *testing.T, s *Store, r engine.Request) SaveResult {
	t.Helper()
	tx, err := s.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	snap, err := tx.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := snap.Document.Clone()
	if _, _, err := engine.Apply(&d, r, now); err != nil {
		t.Fatal(err)
	}
	if err := engine.Validate(d); err != nil {
		t.Fatal(err)
	}
	res, err := tx.Save(snap, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return res
}

func read(t *testing.T, s *Store) Snapshot {
	t.Helper()
	snap, err := s.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func add(title string, parent *int64, deps ...int64) engine.Request {
	r := engine.Request{Op: "add", Patch: engine.Patch{Title: ptr(title)}}
	if parent != nil {
		r.Patch.ParentSet, r.Patch.Parent = true, parent
	}
	if len(deps) > 0 {
		r.Patch.DepsSet, r.Patch.Deps = true, deps
	}
	return r
}

func TestNewDatabaseIsUninitialized(t *testing.T) {
	s := open(t)
	m := read(t, s).Meta
	if m.Initialized || m.Revision != 0 || m.MaxUsedID != 0 || m.SchemaVersion != SchemaVersion || len(m.DBInstanceID) != 32 {
		t.Fatalf("%+v", m)
	}
	write(t, s, add("a", nil))
	if m2 := read(t, s).Meta; !m2.Initialized || m2.Revision != 1 || m2.CommitToken == m.CommitToken {
		t.Fatalf("%+v", m2)
	}
}

func TestRoundTripAndVersions(t *testing.T) {
	s := open(t)
	write(t, s, add("parent", nil))
	write(t, s, add("child", ptr(int64(1))))
	write(t, s, add("dep", nil, 2))
	write(t, s, engine.Request{Op: "edit", ID: 2, Patch: engine.Patch{Note: ptr("line1\nline2"), Due: ptr("2026-12-31")}})
	d := read(t, s).Document
	if len(d.Tasks) != 3 || *d.Tasks[1].ParentID != 1 || d.Tasks[2].DependsOn[0] != 2 {
		t.Fatalf("%+v", d.Tasks)
	}
	if d.Tasks[1].Note == "" || d.Tasks[1].DueDate != "2026-12-31" || d.Tasks[0].DueDate != "" {
		t.Fatalf("%+v", d.Tasks[1])
	}
	if d.Tasks[0].Version != 1 || d.Tasks[1].Version != 2 || d.Tasks[2].Version != 1 {
		t.Fatal("versions", d.Tasks[0].Version, d.Tasks[1].Version, d.Tasks[2].Version)
	}
	if err := engine.Validate(d); err != nil {
		t.Fatal(err)
	}
}

func TestSwapAndRenumberKeepRelations(t *testing.T) {
	s := open(t)
	write(t, s, add("a", nil))
	write(t, s, add("b", ptr(int64(1))))
	write(t, s, add("c", nil, 1))
	// Moving 3 to 1 shifts 1->2 and 2->3: every task changes ID.
	res := write(t, s, engine.Request{Op: "renumber", ID: 3, NewID: 1})
	if len(res.Changed) != 3 {
		t.Fatal(res.Changed)
	}
	d := read(t, s).Document
	byTitle := map[string]model.Task{}
	for _, task := range d.Tasks {
		byTitle[task.Title] = task
	}
	if byTitle["c"].ID != 1 || byTitle["a"].ID != 2 || *byTitle["b"].ParentID != 2 || byTitle["c"].DependsOn[0] != 2 {
		t.Fatalf("%+v", d.Tasks)
	}
	if read(t, s).Meta.MaxUsedID != 3 {
		t.Fatal("max used")
	}
}

func TestChildWithSmallerIDThanParent(t *testing.T) {
	s := open(t)
	write(t, s, add("child-to-be", nil))
	write(t, s, add("parent", nil))
	write(t, s, engine.Request{Op: "edit", ID: 1, Patch: engine.Patch{ParentSet: true, Parent: ptr(int64(2))}})
	// Delete everything in one save: rows reference each other.
	write(t, s, engine.Request{Op: "rm", ID: 2, Cascade: true})
	if n := len(read(t, s).Document.Tasks); n != 0 {
		t.Fatal(n)
	}
	if m := read(t, s).Meta; m.MaxUsedID != 2 {
		t.Fatal("max used decreased", m.MaxUsedID)
	}
	write(t, s, add("next", nil))
	if id := read(t, s).Document.Tasks[0].ID; id != 3 {
		t.Fatal("reused", id)
	}
}

func TestNoChangeWritesNothing(t *testing.T) {
	s := open(t)
	write(t, s, add("a", nil))
	before := read(t, s).Meta
	tx, _ := s.Begin(context.Background())
	snap, _ := tx.Load()
	res, err := tx.Save(snap, snap.Document.Clone())
	if err != nil || len(res.Changed) != 0 {
		t.Fatal(err, res)
	}
	tx.Commit()
	if after := read(t, s).Meta; after != before {
		t.Fatalf("%+v %+v", before, after)
	}
}

func TestSavepointRollbackKeepsOuterWrites(t *testing.T) {
	s := open(t)
	write(t, s, add("a", nil))
	tx, err := s.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := tx.Load()
	if err := tx.Savepoint("op"); err != nil {
		t.Fatal(err)
	}
	d := snap.Document.Clone()
	d.Tasks = append(d.Tasks, model.Task{InternalID: "dup", ID: 1, Title: "x", Status: "todo", ProgressMode: "auto", CreatedAt: "2026-12-15T00:00:00Z"})
	if _, err := tx.Save(snap, d); err == nil {
		t.Fatal("duplicate display ID accepted by the database")
	}
	if err := tx.RollbackTo("op"); err != nil {
		t.Fatal(err)
	}
	tx.Release("op")
	if _, err := tx.Exec("INSERT INTO requests VALUES ('r1','add','h','e','failed',NULL,'now')"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	snap2 := read(t, s)
	if len(snap2.Document.Tasks) != 1 || snap2.Meta.Revision != 1 {
		t.Fatalf("%+v", snap2.Meta)
	}
	var n int
	s.DB().QueryRow("SELECT count(*) FROM requests").Scan(&n)
	if n != 1 {
		t.Fatal("failure record lost")
	}
}

func TestBrokenReferenceFailsAtCommit(t *testing.T) {
	s := open(t)
	tx, _ := s.Begin(context.Background())
	defer tx.Rollback()
	tx.Exec("INSERT INTO tasks (internal_id,id,parent_id,version,title,status,progress,progress_mode,created_at) VALUES ('a',1,'missing',1,'t','todo',0,'auto','x')")
	if err := tx.Commit(); err == nil {
		t.Fatal("dangling parent committed")
	}
}

func TestReopenKeepsDataAndSchema(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tque.db")
	s, err := Open(context.Background(), p, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	write(t, s, add("a", nil))
	id := read(t, s).Meta.DBInstanceID
	s.Close()
	called := false
	s, err = Open(context.Background(), p, OpenOptions{BeforeMigrate: func(*sql.DB, int, int) error { called = true; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if called || read(t, s).Meta.DBInstanceID != id || len(read(t, s).Document.Tasks) != 1 {
		t.Fatal("reopen changed the database")
	}
}

func TestNewerSchemaRejected(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tque.db")
	s, _ := Open(context.Background(), p, OpenOptions{})
	s.DB().Exec("UPDATE meta SET schema_version=99")
	s.Close()
	if _, err := Open(context.Background(), p, OpenOptions{}); err == nil {
		t.Fatal("newer schema accepted")
	}
}
