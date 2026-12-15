package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func controller(t *testing.T) *Controller {
	t.Helper()
	root := t.TempDir()
	return NewController(Config{DBDir: filepath.Join(root, "db"), StateDir: filepath.Join(root, "s"), Listen: "127.0.0.1:0", Version: "1"})
}

func TestControllerStates(t *testing.T) {
	c := controller(t)
	if s := c.Snapshot(); s.State != Stopped || !s.CanStart() || s.CanStop() || !s.DBClosed {
		t.Fatalf("%+v", s)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	s := c.Snapshot()
	if s.State != Running || s.DBClosed || !s.CanStop() || !s.CanBackup() || s.CanStart() || len(s.Addrs) != 1 {
		t.Fatalf("%+v", s)
	}
	if _, err := c.Backup(); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != ErrBusy {
		t.Fatal("double start", err)
	}
	if _, err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if s := c.Snapshot(); s.State != Stopped || !s.DBClosed {
		t.Fatalf("%+v", s)
	}
	// Restart after stop.
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.Quit()
	if s := c.Snapshot(); s.State != Stopped || !s.DBClosed {
		t.Fatalf("%+v", s)
	}
}

func TestControllerStopTimeoutThenRecovers(t *testing.T) {
	c := controller(t)
	c.StopTimeout = 50 * time.Millisecond
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	// Hold a background job so the stop cannot finish in time.
	c.mu.Lock()
	srv := c.srv
	c.mu.Unlock()
	srv.bg.Add(1)
	closed, err := c.Stop()
	if err == nil {
		t.Fatal("expected timeout")
	}
	if s := c.Snapshot(); s.State != Failed || s.DBClosed || !s.CanStop() || s.CanStart() {
		t.Fatalf("%+v", s)
	}
	srv.bg.Done()
	<-closed
	deadline := time.Now().Add(2 * time.Second)
	for c.Snapshot().State != Stopped && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s := c.Snapshot(); s.State != Stopped || !s.DBClosed {
		t.Fatalf("did not recover: %+v", s)
	}
}

func TestControllerStartFailureAllowsRetry(t *testing.T) {
	c := controller(t)
	c.Config.Listen = "0.0.0.0:0" // rejected
	if err := c.Start(); err == nil {
		t.Fatal("expected failure")
	}
	if s := c.Snapshot(); s.State != Failed || !s.DBClosed || !s.CanStart() {
		t.Fatalf("%+v", s)
	}
	c.Config.Listen = "127.0.0.1:0"
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.Quit()
	_ = context.Background()
}
