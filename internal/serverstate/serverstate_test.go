package serverstate

import (
	"path/filepath"
	"testing"

	"tque/internal/sqlstore"
)

func TestReconcileDetectsRestore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server-state.json")
	f, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	m := sqlstore.Meta{DBInstanceID: "db1", CommitToken: "t1", MaxUsedID: 3}
	e1, max1, changed, err := f.Reconcile(m)
	if err != nil || !changed || max1 != 3 || e1 == "" {
		t.Fatal(e1, max1, changed, err)
	}
	// Same database again: same epoch.
	f, _ = Load(p)
	if e, _, changed, _ := f.Reconcile(m); e != e1 || changed {
		t.Fatal("same database got a new epoch")
	}
	// Reserve 10, commit with token t2, then restore the backup taken at t1.
	if err := f.Reserve(10); err != nil {
		t.Fatal(err)
	}
	if err := f.Committed(sqlstore.Meta{DBInstanceID: "db1", CommitToken: "t2", MaxUsedID: 10}); err != nil {
		t.Fatal(err)
	}
	f, _ = Load(p)
	e2, max2, changed, err := f.Reconcile(m)
	if err != nil || !changed || e2 == e1 || max2 != 10 {
		t.Fatal("restore not detected or max lowered", e2, max2, changed, err)
	}
}

func TestReserveSurvivesCrashBeforeCommitted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server-state.json")
	f, _ := Load(p)
	f.Reconcile(sqlstore.Meta{DBInstanceID: "db1", CommitToken: "t1"})
	f.Reserve(7) // DB commit then crash before Committed
	f, _ = Load(p)
	// The DB moved on to token t2, so it is treated as a different database,
	// but the reserved number is kept.
	_, maxUsed, changed, _ := f.Reconcile(sqlstore.Meta{DBInstanceID: "db1", CommitToken: "t2", MaxUsedID: 7})
	if !changed || maxUsed != 7 {
		t.Fatal(maxUsed, changed)
	}
	if f.Reserve(5); f.Get().MaxUsedID != 7 {
		t.Fatal("reserve lowered the value")
	}
}
