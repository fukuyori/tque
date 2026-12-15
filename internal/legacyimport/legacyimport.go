// Package legacyimport reads the data of tque 0.9 and earlier for
// `tque import` (§11). It never writes to the old folder.
package legacyimport

import (
	"tque/internal/model"
	"tque/internal/storage"
)

// Source is the data to send to the server.
type Source struct {
	Tasks  []model.Task
	HighID int64
}

// Read reads dir without modifying it.
func Read(dir string) (Source, error) {
	src, err := storage.ReadForImport(dir)
	if err != nil {
		return Source{}, err
	}
	return Source{Tasks: src.Document.Tasks, HighID: src.HighID}, nil
}
