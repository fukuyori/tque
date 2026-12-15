package storage

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"

	"tque/internal/engine"
	"tque/internal/model"
)

// ImportSource is old-format data read for import (§11.2).
type ImportSource struct {
	Document model.Document
	// HighID is the split format's high_id (0 for single-file data).
	HighID int64
	// Files is the SHA-256 of every data file read.
	Files map[string][32]byte
}

func hashAll(inputs map[string][]byte) map[string][32]byte {
	out := map[string][32]byte{}
	for name, b := range inputs {
		out[name] = sha256.Sum256(b)
	}
	return out
}

func sameFiles(a, b map[string][32]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

// ReadForImport reads old data without writing anything: no lock file, no
// journal recovery, no automatic display-ID repair. It refuses data that would
// need any of those, and data that changed while it was read. Each file is
// read once; the same bytes are hashed and parsed.
func ReadForImport(dir string) (ImportSource, error) {
	return (&Store{Dir: dir}).readForImport()
}

func (s *Store) readForImport() (ImportSource, error) {
	dir := s.Dir
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ImportSource{}, model.Err("NotFound", "%s is not a tque data folder", dir)
	}
	journal, err := s.journalDir()
	if err != nil {
		return ImportSource{}, err
	}
	if _, err := os.Stat(filepath.Join(journal, "split-transaction.json")); err == nil {
		return ImportSource{}, model.Err("RecoveryPending", "an unfinished update journal exists on this PC; start the old tque once to recover it, then import again")
	} else if !errors.Is(err, os.ErrNotExist) {
		return ImportSource{}, model.Err("StorageFailure", "check journal: %v", err)
	}
	readSingle := func() (map[string][]byte, error) {
		b, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, model.Err("NotFound", "%s has no tasks.json", dir)
		}
		if err != nil {
			return nil, model.Err("StorageFailure", "read tasks.json: %v", err)
		}
		return map[string][]byte{"tasks.json": b}, nil
	}
	inputs, split, err := s.splitInputs()
	if err != nil {
		return ImportSource{}, err
	}
	var src ImportSource
	if split {
		d, err := parseSplit(inputs)
		if err != nil {
			return ImportSource{}, err
		}
		if d.Incomplete {
			return ImportSource{}, model.Err("IncompleteData", "split files are missing (%v); wait for synchronization or repair with the old tque", d.Warnings)
		}
		if len(d.ReassignedIDs) != 0 {
			return ImportSource{}, model.Err("DuplicateIDs", "duplicate display IDs exist; start the old tque once to repair them, then import again")
		}
		src = ImportSource{Document: d, HighID: d.IDFloor}
	} else {
		if inputs, err = readSingle(); err != nil {
			return ImportSource{}, err
		}
		d, err := Decode(inputs["tasks.json"])
		if err != nil {
			return ImportSource{}, err
		}
		src = ImportSource{Document: d}
	}
	if err := engine.Validate(src.Document); err != nil {
		return ImportSource{}, err
	}
	src.Files = hashAll(inputs)
	// Detect files added, removed or changed while reading. This only helps
	// detection; a single point in time is ensured by stopping the old tque.
	var again map[string][]byte
	if split {
		again, _, err = s.splitInputs()
	} else {
		again, err = readSingle()
	}
	if err != nil {
		return ImportSource{}, err
	}
	if !sameFiles(src.Files, hashAll(again)) {
		return ImportSource{}, model.Err("DataChanged", "the data changed while it was read; stop the old tque and synchronization, then import again")
	}
	return src, nil
}
