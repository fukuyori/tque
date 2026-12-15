// Package serverstate keeps the information that must survive restoring the
// database from a backup (§10.3): the DB epoch, the highest display ID ever
// allocated, and the identity of the database last seen.
package serverstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"tque/internal/fsutil"
	"tque/internal/sqlstore"
)

// State is the content of server-state.json.
type State struct {
	DBEpoch      string `json:"db_epoch"`
	MaxUsedID    int64  `json:"max_used_id"`
	DBInstanceID string `json:"db_instance_id"`
	CommitToken  string `json:"commit_token"`
}

// File is server-state.json; methods are safe for concurrent use.
type File struct {
	path string
	mu   sync.Mutex
	cur  State
}

// Load reads path; a missing file yields an empty state.
func Load(path string) (*File, error) {
	f := &File{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &f.cur); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// Get returns the current state.
func (f *File) Get() State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

func (f *File) write(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := fsutil.WriteFile(f.path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	f.cur = s
	return nil
}

// Reserve durably raises the recorded max used ID before the database commit
// that allocates it (R2). It never lowers the value.
func (f *File) Reserve(maxUsed int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if maxUsed <= f.cur.MaxUsedID {
		return nil
	}
	s := f.cur
	s.MaxUsedID = maxUsed
	return f.write(s)
}

// Committed records the database identity after a commit.
func (f *File) Committed(m sqlstore.Meta) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.cur
	s.DBInstanceID, s.CommitToken = m.DBInstanceID, m.CommitToken
	s.MaxUsedID = max(s.MaxUsedID, m.MaxUsedID)
	return f.write(s)
}

// Reconcile is called at start, before any schema migration. When the
// database is not the one last seen (restored or recreated) it assigns a new
// epoch. It returns the epoch and the max used ID the server must honour.
func (f *File) Reconcile(m sqlstore.Meta) (epoch string, maxUsed int64, changed bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.cur
	same := s.DBEpoch != "" && s.DBInstanceID == m.DBInstanceID && s.CommitToken == m.CommitToken
	if !same {
		if s.DBEpoch, err = sqlstore.RandomToken(); err != nil {
			return "", 0, false, err
		}
	}
	s.DBInstanceID, s.CommitToken = m.DBInstanceID, m.CommitToken
	s.MaxUsedID = max(s.MaxUsedID, m.MaxUsedID)
	if s != f.cur {
		if err := f.write(s); err != nil {
			return "", 0, false, err
		}
	}
	return s.DBEpoch, s.MaxUsedID, !same, nil
}
