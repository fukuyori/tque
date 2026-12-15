package server

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"tque/internal/api"
	"tque/internal/serverstate"
	"tque/internal/sqlstore"
)

func ptr[T any](v T) *T { return &v }

type fixture struct {
	core  *Core
	dir   string
	store *sqlstore.Store
}

func newCore(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	return openCore(t, dir)
}

func openCore(t *testing.T, dir string) *fixture {
	t.Helper()
	st, err := sqlstore.Open(context.Background(), filepath.Join(dir, "tque.db"), sqlstore.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sf, err := serverstate.Load(filepath.Join(dir, "server-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := st.ReadMeta(context.Background())
	epoch, _, _, err := sf.Reconcile(m)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCore(st, sf, epoch)
	c.Now = func() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }
	return &fixture{core: c, dir: dir, store: st}
}

var seq int

func rid() string {
	seq++
	return "req-" + time.Now().Format("150405.000000000") + "-" + string(rune('a'+seq%26)) + string(rune('a'+seq/26%26))
}

func (f *fixture) do(t *testing.T, r api.OpRequest) api.OpStatus {
	t.Helper()
	if r.RequestID == "" {
		r.RequestID = rid()
	}
	o := f.core.Execute(context.Background(), r)
	if o.Err != nil {
		t.Fatal(o.Err)
	}
	return o.Status
}

func (f *fixture) ok(t *testing.T, r api.OpRequest) *api.OpResult {
	t.Helper()
	st := f.do(t, r)
	if st.State != api.StateSucceeded {
		t.Fatalf("%+v %+v", st, st.Error)
	}
	return st.Result
}

func add(title string) api.OpRequest {
	return api.OpRequest{Op: "add", Patch: api.Patch{Title: ptr(title)}}
}

func (f *fixture) task(t *testing.T, id int64) api.Task {
	t.Helper()
	ts, err := f.core.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range ts.Tasks {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("no task #%d", id)
	return api.Task{}
}

func TestDuplicateRequestRunsOnce(t *testing.T) {
	f := newCore(t)
	r := add("a")
	r.RequestID = "dup"
	first := f.ok(t, r)
	second := f.ok(t, r)
	if first.ID != second.ID {
		t.Fatal(first, second)
	}
	ts, _ := f.core.Tasks(context.Background())
	if len(ts.Tasks) != 1 {
		t.Fatal("executed twice")
	}
	r.Patch.Title = ptr("other")
	if o := f.core.Execute(context.Background(), r); o.Err == nil || o.Err.Kind != "RequestIDMismatch" {
		t.Fatal("different content accepted", o)
	}
}

func TestConcurrentSameRequestIDRunsOnce(t *testing.T) {
	f := newCore(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := add("a")
			r.RequestID = "same"
			f.core.Execute(context.Background(), r)
		}()
	}
	wg.Wait()
	ts, _ := f.core.Tasks(context.Background())
	if len(ts.Tasks) != 1 {
		t.Fatal(len(ts.Tasks))
	}
}

func TestFailureIsRecordedAndNotRetried(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	r := api.OpRequest{RequestID: "bad", Op: "edit", ID: 99, Patch: api.Patch{Title: ptr("x")}}
	st := f.do(t, r)
	if st.State != api.StateFailed || st.Error.Kind != "NotFound" {
		t.Fatal(st)
	}
	q := f.core.Query(context.Background(), "bad")
	if q.Status.State != api.StateFailed {
		t.Fatal(q)
	}
	m, _ := f.store.ReadMeta(context.Background())
	if m.Revision != 1 {
		t.Fatal("failed request changed data")
	}
}

func TestQueryCancelsUnknownRequest(t *testing.T) {
	f := newCore(t)
	q := f.core.Query(context.Background(), "late")
	if q.Status.State != api.StateCancelled {
		t.Fatal(q)
	}
	r := add("late")
	r.RequestID = "late"
	if st := f.do(t, r); st.State != api.StateCancelled {
		t.Fatal("late request executed", st)
	}
	ts, _ := f.core.Tasks(context.Background())
	if len(ts.Tasks) != 0 {
		t.Fatal("late request executed")
	}
}

func TestQueryWhileInFlightIsPending(t *testing.T) {
	f := newCore(t)
	release, _ := f.core.begin("busy")
	defer release()
	if q := f.core.Query(context.Background(), "busy"); q.Status.State != api.StatePending {
		t.Fatal(q)
	}
}

func TestVersionConflict(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	seen := f.task(t, 1)
	check := &api.Check{DBEpoch: f.core.Epoch, Target: api.Expect{ID: 1, InternalID: seen.InternalID, Version: seen.Version}}
	f.ok(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("b")}, Check: check})
	st := f.do(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("c")}, Check: check})
	if st.State != api.StateFailed || st.Error.Kind != "Conflict" {
		t.Fatal("stale version accepted", st)
	}
	// CLI (no check) always applies to the latest.
	f.ok(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("d")}})
}

func TestIdentityConflictAfterRenumber(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	f.ok(t, add("b"))
	a := f.task(t, 1)
	f.ok(t, api.OpRequest{Op: "renumber", ID: 2, NewID: 1})
	check := &api.Check{DBEpoch: f.core.Epoch, Target: api.Expect{ID: 1, InternalID: a.InternalID, Version: a.Version}}
	st := f.do(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("x")}, Check: check})
	if st.State != api.StateFailed || st.Error.Kind != "Conflict" {
		t.Fatal(st)
	}
}

func TestCascadeDeleteRejectsNewDescendant(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("root"))
	child := add("child")
	child.Patch.ParentSet, child.Patch.Parent = true, ptr(int64(1))
	f.ok(t, child)
	root, c := f.task(t, 1), f.task(t, 2)
	check := &api.Check{DBEpoch: f.core.Epoch, Target: api.Expect{ID: 1, InternalID: root.InternalID, Version: root.Version},
		Removal: []api.Expect{{ID: 1, InternalID: root.InternalID, Version: root.Version}, {ID: 2, InternalID: c.InternalID, Version: c.Version}}}
	grand := add("grandchild")
	grand.Patch.ParentSet, grand.Patch.Parent = true, ptr(int64(2))
	f.ok(t, grand)
	st := f.do(t, api.OpRequest{Op: "rm", ID: 1, Cascade: true, Check: check})
	if st.State != api.StateFailed || st.Error.Kind != "Conflict" {
		t.Fatal("cascade delete ignored a new descendant", st)
	}
}

func TestEpochMismatchIsConflict(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	a := f.task(t, 1)
	st := f.do(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("x")},
		Check: &api.Check{DBEpoch: "old", Target: api.Expect{ID: 1, InternalID: a.InternalID, Version: a.Version}}})
	if st.State != api.StateFailed || st.Error.Kind != "Conflict" {
		t.Fatal(st)
	}
}

func TestDependencyCycleRejected(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	f.ok(t, add("b"))
	f.ok(t, api.OpRequest{Op: "edit", ID: 1, Patch: api.Patch{DepsSet: true, Deps: []int64{2}}})
	st := f.do(t, api.OpRequest{Op: "edit", ID: 2, Patch: api.Patch{DepsSet: true, Deps: []int64{1}}})
	if st.State != api.StateFailed {
		t.Fatal("cycle saved")
	}
}

// R2: a reservation written before the commit survives restoring an old
// backup, so the number is not handed out again.
func TestRestoreDoesNotReuseIDs(t *testing.T) {
	dir := t.TempDir()
	f := openCore(t, dir)
	pre := add("a")
	pre.RequestID = "pre"
	f.ok(t, pre)
	backup := filepath.Join(dir, "backup.db")
	if _, err := f.store.DB().Exec("VACUUM INTO ?", backup); err != nil {
		t.Fatal(err)
	}
	f.ok(t, add("b"))
	f.ok(t, add("c"))
	f.store.Close()
	// Restore: replace the database by the backup with one task.
	restored := t.TempDir()
	copyFile(t, backup, filepath.Join(restored, "tque.db"))
	copyFile(t, filepath.Join(dir, "server-state.json"), filepath.Join(restored, "server-state.json"))
	g := openCore(t, restored)
	if g.core.Epoch == f.core.Epoch {
		t.Fatal("restore not detected")
	}
	res := g.ok(t, add("d"))
	if res.ID != 4 {
		t.Fatal("ID reused after restore:", res.ID)
	}
	// A request recorded before the restore cannot be confirmed.
	if q := g.core.Query(context.Background(), "pre"); q.Status.State != api.StateUnverifiable {
		t.Fatal(q)
	}
	if st := g.do(t, pre); st.State != api.StateUnverifiable {
		t.Fatal("old-epoch request re-executed", st)
	}
}

func TestReservationFailureStopsCommitAndCrashAfterReserveKeepsNumber(t *testing.T) {
	dir := t.TempDir()
	f := openCore(t, dir)
	f.ok(t, add("a"))
	f.core.afterReserve = func() error { return errors.New("crash") }
	if o := f.core.Execute(context.Background(), api.OpRequest{RequestID: "r", Op: "add", Patch: api.Patch{Title: ptr("b")}}); o.Err == nil {
		t.Fatal("expected failure")
	}
	f.core.afterReserve = nil
	// Not committed: the request ID is unknown, the number 2 is skipped.
	if q := f.core.Query(context.Background(), "r"); q.Status.State != api.StateCancelled {
		t.Fatal(q)
	}
	if res := f.ok(t, add("c")); res.ID != 3 {
		t.Fatal("reserved number reused:", res.ID)
	}
}

func TestImportOnlyIntoUninitialized(t *testing.T) {
	f := newCore(t)
	imp := api.ImportRequest{RequestID: "imp", HighID: 9, Tasks: []api.Task{
		{InternalID: "aaaa", ID: 5, Title: "parent", Status: "todo", ProgressMode: "auto", CreatedAt: "2026-01-01T00:00:00Z"},
		{InternalID: "bbbb", ID: 2, Title: "child", Status: "todo", ProgressMode: "auto", CreatedAt: "2026-01-01T00:00:00Z", ParentID: ptr(int64(5)), DependsOn: []int64{5}},
	}}
	o := f.core.Import(context.Background(), imp)
	if o.Err != nil || o.Status.State != api.StateSucceeded || o.Status.Result.Import.MaxUsedID != 9 {
		t.Fatalf("%+v %+v", o, o.Err)
	}
	if res := f.ok(t, add("next")); res.ID != 10 {
		t.Fatal(res.ID)
	}
	imp.RequestID = "imp2"
	if o := f.core.Import(context.Background(), imp); o.Status.State != api.StateFailed || o.Status.Error.Kind != "AlreadyInitialized" {
		t.Fatal("import into initialized DB", o)
	}
}

func TestImportRejectsInvalidData(t *testing.T) {
	f := newCore(t)
	imp := api.ImportRequest{RequestID: "imp", Tasks: []api.Task{
		{InternalID: "a", ID: 1, Title: "x", Status: "todo", ProgressMode: "auto", CreatedAt: "2026-01-01T00:00:00Z"},
		{InternalID: "b", ID: 1, Title: "y", Status: "todo", ProgressMode: "auto", CreatedAt: "2026-01-01T00:00:00Z"},
	}}
	if o := f.core.Import(context.Background(), imp); o.Status.State != api.StateFailed {
		t.Fatal("duplicate IDs imported")
	}
	if m, _ := f.store.ReadMeta(context.Background()); m.Initialized {
		t.Fatal("failed import initialized the DB")
	}
}

func TestPurgeExpiresResultsButKeepsIDs(t *testing.T) {
	f := newCore(t)
	r := add("a")
	r.RequestID = "old"
	f.ok(t, r)
	f.core.Now = func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }
	if err := f.core.Purge(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := f.do(t, r); st.State != api.StateExpired {
		t.Fatal(st)
	}
	ts, _ := f.core.Tasks(context.Background())
	if len(ts.Tasks) != 1 {
		t.Fatal("re-executed after expiry")
	}
}
