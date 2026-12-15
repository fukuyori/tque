package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"tque/internal/model"
	"tque/internal/strictjson"
)

const splitFormat = 1

type splitFile struct {
	Format int `json:"storage_format"`
	storedDocument
	Branches []string `json:"branches,omitempty"`
	HighID   int64    `json:"high_id,omitempty"`
}

func safeKey(key string) bool {
	if key == "" {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func branchName(key string) string { return "tasks/" + key + ".json" }

func decodeSplit(b []byte) (splitFile, error) {
	var f splitFile
	if err := strictjson.Allowed(b, "storage_format", "schema_version", "revision", "tasks", "branches", "high_id"); err != nil {
		return f, err
	}
	if err := strictjson.Required(b, "storage_format", "schema_version", "revision", "tasks"); err != nil {
		return f, err
	}
	if err := strictjson.Decode(b, &f); err != nil {
		return f, err
	}
	if f.Format != splitFormat {
		return f, model.Err("UnsupportedSchema", "storage_format=%d", f.Format)
	}
	if f.SchemaVersion != model.SchemaVersion || f.Revision < 0 || f.Tasks == nil || f.HighID < 0 {
		return f, fmt.Errorf("invalid split file header")
	}
	seen := map[string]bool{}
	for _, key := range f.Branches {
		if !safeKey(key) || seen[key] {
			return f, fmt.Errorf("invalid/duplicate branch key %q", key)
		}
		seen[key] = true
	}
	// Reuse the full task-field validation even when parents live in another
	// file. Relationship resolution is performed after collecting all files.
	var raw struct {
		Tasks []json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return f, err
	}
	for _, task := range raw.Tasks {
		if err := strictjson.Required(task, "internal_id", "id", "title", "status", "progress", "progress_mode", "created_at"); err != nil {
			return f, err
		}
		if err := strictjson.Allowed(task, "internal_id", "id", "title", "status", "progress", "progress_mode", "created_at", "completed_at", "start_date", "due_date", "parent_internal_id", "depends_on_internal_ids", "note", "start_at", "registrant", "assignee", "updated_at"); err != nil {
			return f, err
		}
	}
	return f, nil
}

// splitInputs includes declared files even if absent and discovers files that
// Dropbox delivered before their common-file entry. Neither case is corruption.
func (s *Store) splitInputs() (map[string][]byte, bool, error) {
	out := map[string][]byte{}
	b, err := os.ReadFile(filepath.Join(s.Dir, "tasks.json"))
	if err != nil && !os.IsNotExist(err) {
		return nil, false, err
	}
	if err == nil {
		var header struct {
			Format *int `json:"storage_format"`
		}
		if err := json.Unmarshal(b, &header); err != nil {
			return nil, false, model.Err("CorruptData", "tasks.json: %v", err)
		}
		if header.Format == nil {
			return nil, false, nil
		}
		out["tasks.json"] = b
	}
	entries, err := os.ReadDir(filepath.Join(s.Dir, "tasks"))
	if err != nil && !os.IsNotExist(err) {
		return nil, false, err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		key := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || !safeKey(key) {
			return nil, true, model.Err("CorruptData", "invalid task filename %q", entry.Name())
		}
		name := branchName(key)
		b, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(name)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, true, err
		}
		out[name] = b
	}
	return out, len(out) != 0, nil
}

func revisionOf(inputs map[string][]byte) int64 {
	if len(inputs) == 0 {
		return 0
	}
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		fmt.Fprintf(h, "%d:%s:%d:", len(name), name, len(inputs[name]))
		h.Write(inputs[name])
	}
	return int64(binary.BigEndian.Uint64(h.Sum(nil)[:8]) & math.MaxInt64)
}

// Repair display numbers before resolving internal-ID references. Sorting by
// internal identity makes the winner independent of file/task arrival order.
func reassignDuplicateIDs(tasks []storedTask, highID int64) ([]model.IDReassignment, error) {
	indices := make([]int, len(tasks))
	for i, task := range tasks {
		if task.ID <= 0 {
			return nil, model.Err("CorruptData", "invalid task ID #%d", task.ID)
		}
		highID = max(highID, task.ID)
		indices[i] = i
	}
	slices.SortFunc(indices, func(a, b int) int { return strings.Compare(tasks[a].Key, tasks[b].Key) })
	seen := map[int64]bool{}
	changes := []model.IDReassignment{}
	for _, i := range indices {
		old := tasks[i].ID
		if !seen[old] {
			seen[old] = true
			continue
		}
		if highID == math.MaxInt64 {
			return nil, model.Err("InvalidInput", "display ID limit reached during automatic renumbering")
		}
		highID++
		tasks[i].ID = highID
		changes = append(changes, model.IDReassignment{InternalID: tasks[i].Key, From: old, To: highID})
	}
	return changes, nil
}

// parseSplit decodes split files already read into memory. It does not touch
// the file system, so import can hash and parse the same bytes (§11.2).
func parseSplit(inputs map[string][]byte) (model.Document, error) {
	var err error
	d := model.Empty()
	d.Split = true
	d.FileKeys = map[string]string{}
	d.MissingParents = map[string]string{}
	combined := storedDocument{SchemaVersion: model.SchemaVersion, Tasks: []storedTask{}}
	byKey := map[string]storedTask{}
	files := map[string]splitFile{}
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f, err := decodeSplit(inputs[name])
		if err != nil {
			return d, model.Err("CorruptData", "%s: %v", name, err)
		}
		files[name] = f
		fileKey := ""
		if name != "tasks.json" {
			fileKey = strings.TrimSuffix(strings.TrimPrefix(name, "tasks/"), ".json")
			if len(f.Tasks) == 0 {
				return d, model.Err("CorruptData", "%s: empty branch", name)
			}
			if len(f.Branches) != 0 || f.HighID != 0 {
				return d, model.Err("CorruptData", "%s: common-only metadata", name)
			}
		}
		for _, t := range f.Tasks {
			if !safeKey(t.Key) {
				return d, model.Err("CorruptData", "%s: invalid internal ID", name)
			}
			if _, exists := byKey[t.Key]; exists {
				return d, model.Err("CorruptData", "duplicate internal ID %s", t.Key)
			}
			byKey[t.Key] = t
			d.FileKeys[t.Key] = fileKey
			d.IDFloor = max(d.IDFloor, t.ID)
			combined.Tasks = append(combined.Tasks, t)
		}
	}
	common, hasCommon := files["tasks.json"]
	if hasCommon {
		d.IDFloor = max(d.IDFloor, common.HighID)
		for _, key := range common.Branches {
			if _, exists := files[branchName(key)]; !exists {
				d.Warnings = append(d.Warnings, "missing file: "+branchName(key))
			}
		}
	} else if len(inputs) != 0 {
		d.Warnings = append(d.Warnings, "missing file: tasks.json")
	}
	for key, t := range byKey {
		fileKey := d.FileKeys[key]
		if fileKey == "" {
			if t.ParentKey != "" {
				return d, model.Err("CorruptData", "common task %s has a parent", key)
			}
		} else if key == fileKey {
			if t.ParentKey == "" {
				return d, model.Err("CorruptData", "branch %s has no parent", key)
			}
			if parent, exists := byKey[t.ParentKey]; exists {
				if parent.ParentKey != "" || d.FileKeys[parent.Key] != "" {
					return d, model.Err("CorruptData", "invalid branch parent for %s", key)
				}
			} else {
				d.MissingParents[key] = t.ParentKey
				d.Warnings = append(d.Warnings, "missing parent: "+t.ParentKey)
			}
		} else {
			p := t.ParentKey
			seen := map[string]bool{key: true}
			for p != fileKey {
				parent, exists := byKey[p]
				if !exists || seen[p] || d.FileKeys[p] != fileKey {
					return d, model.Err("CorruptData", "invalid branch ancestry for %s", key)
				}
				seen[p], p = true, parent.ParentKey
			}
			if _, exists := byKey[fileKey]; !exists {
				return d, model.Err("CorruptData", "missing branch root %s", fileKey)
			}
		}
		for _, dep := range t.DependencyKeys {
			if _, exists := byKey[dep]; !exists || d.FileKeys[dep] != fileKey {
				return d, model.Err("CorruptData", "cross-file or missing dependency for %s", key)
			}
		}
	}
	for i := range combined.Tasks {
		if _, missing := d.MissingParents[combined.Tasks[i].Key]; missing {
			combined.Tasks[i].ParentKey = ""
		}
	}
	d.ReassignedIDs, err = reassignDuplicateIDs(combined.Tasks, d.IDFloor)
	if err != nil {
		return d, err
	}
	for _, task := range combined.Tasks {
		d.IDFloor = max(d.IDFloor, task.ID)
	}
	b, err := json.Marshal(combined)
	if err != nil {
		return d, err
	}
	loaded, err := Decode(b)
	if err != nil {
		return d, err
	}
	d.Tasks = loaded.Tasks
	slices.SortFunc(d.Tasks, func(a, b model.Task) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	d.Incomplete = len(d.Warnings) != 0
	d.Revision = revisionOf(inputs)
	return d, nil
}

// journalDir is where tque 0.9 kept the update journal of this folder: in
// the PC's cache, never in the synchronized folder. A journal left there
// means an unfinished update that only the old tque can recover.
func (s *Store) journalDir() (string, error) {
	if s.journalRoot != "" {
		return s.journalRoot, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", model.Err("StorageFailure", "local transaction directory: %v", err)
	}
	path, err := filepath.Abs(s.Dir)
	if err != nil {
		return "", err
	}
	if os.PathSeparator == '\\' {
		path = strings.ToLower(path)
	}
	key := sha256.Sum256([]byte(filepath.Clean(path)))
	return filepath.Join(cache, "tque", "transactions", fmt.Sprintf("%x", key)), nil
}
