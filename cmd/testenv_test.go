package cmd

import (
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"tque/internal/backend"
	"tque/internal/backend/backendtest"
	"tque/internal/config"
)

// Each test home gets its own in-process server database, kept outside the
// home so t.TempDir cleanup does not race with the open database.
var (
	envMu    sync.Mutex
	envs     = map[string]backend.Service{}
	closers  []io.Closer
	envRoot  string
	testTime = func() time.Time { return time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC) }
)

func TestMain(m *testing.M) {
	var err error
	envRoot, err = os.MkdirTemp("", "tque-cmd-test-")
	if err != nil {
		panic(err)
	}
	code := m.Run()
	for _, c := range closers {
		c.Close()
	}
	os.RemoveAll(envRoot)
	os.Exit(code)
}

func testConnect(c config.Config, _ string) (backend.Service, error) {
	envMu.Lock()
	defer envMu.Unlock()
	if s, ok := envs[c.DataDir]; ok {
		s.Reload = false
		return s, nil
	}
	dir, err := os.MkdirTemp(envRoot, "db-")
	if err != nil {
		return backend.Service{}, err
	}
	s, closer, err := backendtest.Open(dir, testTime)
	if err != nil {
		return backend.Service{}, err
	}
	closers = append(closers, closer)
	envs[c.DataDir] = s
	s.Reload = false
	return s, nil
}
