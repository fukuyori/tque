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

// id returns a request ID of the current epoch.
func (f *fixture) id(name string) string { return f.core.Epoch + "." + name }

func (f *fixture) do(t *testing.T, r api.OpRequest) api.OpStatus {
	t.Helper()
	if r.RequestID == "" {
		r.RequestID = f.id(rid())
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
	r.RequestID = f.id("dup")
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
			r.RequestID = f.id("same")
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
	r := api.OpRequest{RequestID: f.id("bad"), Op: "edit", ID: 99, Patch: api.Patch{Title: ptr("x")}}
	st := f.do(t, r)
	if st.State != api.StateFailed || st.Error.Kind != "NotFound" {
		t.Fatal(st)
	}
	q := f.core.Query(context.Background(), f.id("bad"))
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
	q := f.core.Query(context.Background(), f.id("late"))
	if q.Status.State != api.StateCancelled {
		t.Fatal(q)
	}
	r := add("late")
	r.RequestID = f.id("late")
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
	release, _, _ := f.core.begin(f.id("busy"), "op:add", "h")
	defer release()
	if q := f.core.Query(context.Background(), f.id("busy")); q.Status.State != api.StatePending {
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
	pre.RequestID = f.id("pre")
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
	if q := g.core.Query(context.Background(), pre.RequestID); q.Status.State != api.StateUnverifiable {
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
	if o := f.core.Execute(context.Background(), api.OpRequest{RequestID: f.id("r"), Op: "add", Patch: api.Patch{Title: ptr("b")}}); o.Err == nil {
		t.Fatal("expected failure")
	}
	f.core.afterReserve = nil
	// Not committed: the request ID is unknown, the number 2 is skipped.
	if q := f.core.Query(context.Background(), f.id("r")); q.Status.State != api.StateCancelled {
		t.Fatal(q)
	}
	if res := f.ok(t, add("c")); res.ID != 3 {
		t.Fatal("reserved number reused:", res.ID)
	}
}

func TestImportOnlyIntoUninitialized(t *testing.T) {
	f := newCore(t)
	imp := api.ImportRequest{RequestID: f.id("imp"), HighID: 9, Tasks: []api.Task{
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
	imp.RequestID = f.id("imp2")
	if o := f.core.Import(context.Background(), imp); o.Status.State != api.StateFailed || o.Status.Error.Kind != "AlreadyInitialized" {
		t.Fatal("import into initialized DB", o)
	}
}

func TestImportRejectsInvalidData(t *testing.T) {
	f := newCore(t)
	imp := api.ImportRequest{RequestID: f.id("imp"), Tasks: []api.Task{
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
	r.RequestID = f.id("old")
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

// restore replaces f's database by the backup taken earlier and reopens it
// with f's server-state.json.
func restore(t *testing.T, f *fixture, backup string) *fixture {
	t.Helper()
	f.store.Close()
	dir := t.TempDir()
	copyFile(t, backup, filepath.Join(dir, "tque.db"))
	copyFile(t, filepath.Join(f.dir, "server-state.json"), filepath.Join(dir, "server-state.json"))
	return openCore(t, dir)
}

func backupOf(t *testing.T, f *fixture) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "b.db")
	if _, err := f.store.DB().Exec("VACUUM INTO ?", p); err != nil {
		t.Fatal(err)
	}
	return p
}

// A request applied after the backup has no record in the restored DB. It is
// reported unverifiable, not cancelled, and a late arrival never runs.
func TestRequestMissingFromRestoredDBIsNeverRun(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	b := backupOf(t, f)
	r := add("after backup")
	r.RequestID = f.id("after")
	f.ok(t, r)
	g := restore(t, f, b)
	if q := g.core.Query(context.Background(), r.RequestID); q.Status.State != api.StateUnverifiable {
		t.Fatal("query:", q.Status.State)
	}
	if st := g.do(t, r); st.State != api.StateUnverifiable {
		t.Fatal("late arrival:", st.State)
	}
	if ts, _ := g.core.Tasks(context.Background()); len(ts.Tasks) != 1 {
		t.Fatal("old request executed after restore")
	}
}

// Commits that only write request records also change the commit token, so a
// restore is detected even if no task changed since the backup.
func TestRecordOnlyCommitsAreDetectedOnRestore(t *testing.T) {
	for name, act := range map[string]func(f *fixture){
		"cancelled": func(f *fixture) { f.core.Query(context.Background(), f.id("unknown")) },
		"failed": func(f *fixture) {
			f.core.Execute(context.Background(), api.OpRequest{RequestID: f.id("bad"), Op: "edit", ID: 99, Patch: api.Patch{Title: ptr("x")}})
		},
		"unchanged": func(f *fixture) {
			f.core.Execute(context.Background(), api.OpRequest{RequestID: f.id("same"), Op: "edit", ID: 1, Patch: api.Patch{Title: ptr("a")}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCore(t)
			f.ok(t, add("a"))
			b := backupOf(t, f)
			act(f)
			if g := restore(t, f, b); g.core.Epoch == f.core.Epoch {
				t.Fatal("restore not detected")
			}
		})
	}
}

func TestInFlightRequestWithDifferentContentIsRefused(t *testing.T) {
	f := newCore(t)
	id := f.id("busy")
	r := add("a")
	r.RequestID = id
	h := r
	h.RequestID = ""
	release, _, ok := f.core.begin(id, "op:add", api.Hash(h))
	if !ok {
		t.Fatal("begin")
	}
	defer release()
	if st := f.do(t, r); st.State != api.StatePending {
		t.Fatal("same content:", st.State)
	}
	r.Patch.Title = ptr("b")
	if o := f.core.Execute(context.Background(), r); o.Err == nil || o.Err.Kind != "RequestIDMismatch" {
		t.Fatal("different content in flight accepted", o)
	}
}

func TestMalformedRequestIDRefused(t *testing.T) {
	f := newCore(t)
	for _, id := range []string{"noepoch", ".x", "e."} {
		if o := f.core.Execute(context.Background(), api.OpRequest{RequestID: id, Op: "add", Patch: api.Patch{Title: ptr("a")}}); o.Err == nil || o.Err.Kind != "InvalidInput" {
			t.Fatal(id, o)
		}
		if o := f.core.Query(context.Background(), id); o.Err == nil {
			t.Fatal(id, o)
		}
	}
}

func TestReserveFailureIsRecorded(t *testing.T) {
	f := newCore(t)
	f.ok(t, add("a"))
	f.core.reserve = func(int64) error { return errors.New("disk full") }
	r := add("b")
	r.RequestID = f.id("r")
	if st := f.do(t, r); st.State != api.StateFailed || st.Error.Kind != "StorageFailure" {
		t.Fatal(st)
	}
	f.core.reserve = f.core.State.Reserve
	if st := f.do(t, r); st.State != api.StateFailed {
		t.Fatal("failed request ran again", st.State)
	}
	if ts, _ := f.core.Tasks(context.Background()); len(ts.Tasks) != 1 {
		t.Fatal("task added")
	}
}

func TestEmptyImportInitializes(t *testing.T) {
	f := newCore(t)
	if o := f.core.Import(context.Background(), api.ImportRequest{RequestID: f.id("imp")}); o.Err != nil || o.Status.State != api.StateSucceeded {
		t.Fatalf("%+v %+v", o, o.Err)
	}
	if m, _ := f.store.ReadMeta(context.Background()); !m.Initialized {
		t.Fatal("empty import left the DB uninitialized")
	}
	if o := f.core.Import(context.Background(), api.ImportRequest{RequestID: f.id("imp2")}); o.Status.State != api.StateFailed || o.Status.Error.Kind != "AlreadyInitialized" {
		t.Fatal("second import accepted", o)
	}
}
