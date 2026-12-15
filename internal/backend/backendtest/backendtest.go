// Package backendtest provides an in-process backend for tests.
package backendtest

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"tque/internal/backend"
	"tque/internal/server"
	"tque/internal/serverstate"
	"tque/internal/sqlstore"
)

// Open returns a service backed by a database in dir. The closer closes it.
func Open(dir string, now func() time.Time) (backend.Service, io.Closer, error) {
	st, err := sqlstore.Open(context.Background(), filepath.Join(dir, "tque.db"), sqlstore.OpenOptions{})
	if err != nil {
		return backend.Service{}, nil, err
	}
	sf, err := serverstate.Load(filepath.Join(dir, "server-state.json"))
	if err != nil {
		st.Close()
		return backend.Service{}, nil, err
	}
	m, _ := st.ReadMeta(context.Background())
	epoch, _, _, err := sf.Reconcile(m)
	if err != nil {
		st.Close()
		return backend.Service{}, nil, err
	}
	c := server.NewCore(st, sf, epoch)
	if now != nil {
		c.Now = now
	}
	return backend.Service{Remote: Local{Core: c}, Clock: now, Location: "test", Reload: true}, st, nil
}

// New returns a service backed by a fresh database in a temporary folder.
func New(t testing.TB, now func() time.Time) backend.Service {
	t.Helper()
	s, c, err := Open(t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return s
}
