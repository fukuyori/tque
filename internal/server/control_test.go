package server

import (
	"context"
	"errors"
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

// No start may follow a quit: a restart that stopped just before the quit
// must not open the database again.
func TestNoStartAfterQuit(t *testing.T) {
	c := controller(t)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	c.Quit() // finds the server stopped, as between a restart's stop and start
	if err := c.Start(); err != ErrBusy {
		t.Fatalf("start after quit: %v", err)
	}
	if s := c.Snapshot(); s.State != Stopped {
		t.Fatalf("%+v", s)
	}
}

// A retried stop that returns after the server was already reported stopped
// and a new server started must not touch the new one (§9.1).
func TestStaleStopLeavesNewServerAlone(t *testing.T) {
	c := controller(t)
	c.StopTimeout = 50 * time.Millisecond
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	old := c.srv
	c.mu.Unlock()
	old.bg.Add(1)
	closed, err := c.Stop()
	if err == nil {
		t.Fatal("expected timeout")
	}
	old.bg.Done()
	<-closed
	deadline := time.Now().Add(2 * time.Second)
	for c.Snapshot().State != Stopped && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	// The retried stop of the old server finishes now.
	c.finishStop(old, closed, nil)
	if s := c.Snapshot(); s.State != Running || s.DBClosed {
		t.Fatalf("new server lost: %+v", s)
	}
	c.mu.Lock()
	cur := c.srv
	c.mu.Unlock()
	if cur == nil || cur == old {
		t.Fatal("server reference lost")
	}
	c.Quit()
}

func TestStartRereadsConfigAndBackupErrorsAreShown(t *testing.T) {
	c := controller(t)
	base := c.Config
	loads := 0
	c.Load = func() (Config, error) {
		loads++
		cfg := base
		return cfg, nil
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if loads != 1 {
		t.Fatal("config not reread", loads)
	}
	c.backupDone("", errors.New("disk full"))
	if s := c.Snapshot(); s.BackupErr == nil {
		t.Fatal("backup error not kept")
	}
	if _, err := c.Backup(); err != nil {
		t.Fatal(err)
	}
	if s := c.Snapshot(); s.BackupErr != nil {
		t.Fatal("backup error not cleared by a success", s.BackupErr)
	}
	if _, err := c.Stop(); err != nil { // not Quit: no start may follow a quit
		t.Fatal(err)
	}
	c.Load = func() (Config, error) { return Config{}, errors.New("bad config") }
	if err := c.Start(); err == nil {
		t.Fatal("start with a bad config")
	}
	if s := c.Snapshot(); s.State != Stopped || !s.DBClosed || !s.CanStart() || s.Err == nil {
		t.Fatalf("%+v", s)
	}
}

// 再起動 stops, rereads the configuration and starts again; it is offered
// only while running.
func TestRestartRereadsConfig(t *testing.T) {
	c := controller(t)
	if err := c.Restart(); err != ErrBusy {
		t.Fatal("restart while stopped", err)
	}
	base := c.Config
	loads := 0
	c.Load = func() (Config, error) { loads++; return base, nil }
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if s := c.Snapshot(); !s.CanRestart() {
		t.Fatalf("%+v", s)
	}
	if err := c.Restart(); err != nil {
		t.Fatal(err)
	}
	if s := c.Snapshot(); s.State != Running || s.DBClosed || loads != 2 {
		t.Fatalf("%+v loads=%d", s, loads)
	}
	// A bad configuration leaves the server stopped with the DB closed.
	c.Load = func() (Config, error) { return Config{}, errors.New("bad config") }
	if err := c.Restart(); err == nil {
		t.Fatal("restart with a bad config")
	}
	if s := c.Snapshot(); s.State != Stopped || !s.DBClosed || !s.CanStart() || s.CanRestart() || s.Err == nil {
		t.Fatalf("%+v", s)
	}
	c.Quit()
}
