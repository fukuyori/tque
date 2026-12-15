// Package storage reads the data folders of tque 0.9 and earlier for
// tque import (design §11.2). The server keeps tasks in SQLite, so this
// package never writes: no lock file, journal recovery or repair.
package storage

import (
	"encoding/json"
	"fmt"

	"tque/internal/engine"
	"tque/internal/model"
	"tque/internal/strictjson"
)

// Store names an old data folder.
type Store struct {
	Dir         string
	journalRoot string // Test override of the old update journal location.
}

// Decode parses a single-file tasks.json of schema 2 to 6.
func Decode(data []byte) (model.Document, error) {
	d := model.Document{}
	var raw map[string]json.RawMessage
	bad := func(e error) (model.Document, error) { return d, model.Err("CorruptData", "%v", e) }
	if err := strictjson.Decode(data, &raw); err != nil {
		return bad(err)
	}
	if err := strictjson.Required(data, "schema_version"); err != nil {
		return bad(err)
	}
	var schema int
	if err := json.Unmarshal(raw["schema_version"], &schema); err != nil {
		return bad(err)
	}
	if schema < 2 || schema > model.SchemaVersion {
		return d, model.Err("UnsupportedSchema", "schema_version=%d", schema)
	}
	if err := strictjson.Required(data, "revision", "tasks"); err != nil {
		return bad(err)
	}
	if err := strictjson.Allowed(data, "schema_version", "revision", "tasks"); err != nil {
		return bad(err)
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal(raw["tasks"], &tasks); err != nil {
		return bad(err)
	}
	for i, t := range tasks {
		allowed := []string{"id", "title", "status", "progress", "progress_mode", "created_at", "completed_at", "start_date", "due_date"}
		if schema == 2 {
			allowed = append(allowed, "parent_id", "depends_on")
		} else {
			allowed = append(allowed, "internal_id", "parent_internal_id", "depends_on_internal_ids")
		}
		if schema >= 4 {
			allowed = append(allowed, "note")
		}
		if schema >= 5 {
			allowed = append(allowed, "start_at", "registrant", "assignee")
		}
		if schema >= 6 {
			allowed = append(allowed, "updated_at")
		}
		if err := strictjson.Allowed(t, allowed...); err != nil {
			return bad(err)
		}
		if err := strictjson.Required(t, "id", "title", "status", "progress", "progress_mode", "created_at"); err != nil {
			return bad(fmt.Errorf("tasks[%d]: %w", i, err))
		}
		if schema >= 3 {
			if err := strictjson.Required(t, "internal_id"); err != nil {
				return bad(err)
			}
		}
	}
	if schema == 2 {
		if err := strictjson.Decode(data, &d); err != nil {
			return bad(err)
		}
		d.SchemaVersion = model.SchemaVersion
		// Deterministic identities keep read-only v2 loads stable until first save.
		for i := range d.Tasks {
			d.Tasks[i].InternalID = fmt.Sprintf("legacy-%d", d.Tasks[i].ID)
		}
	} else {
		var err error
		d, err = decodeCurrent(data)
		if err != nil {
			return bad(err)
		}
	}
	if err := engine.Validate(d); err != nil {
		return bad(err)
	}
	return d, nil
}
