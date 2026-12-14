package storage

import (
	"bytes"
	"context"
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
	"tque/internal/engine"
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
	return out, len(out) != 0 || s.Split, nil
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

func (s *Store) readSplit() (model.Document, bool, error) {
	inputs, ok, err := s.splitInputs()
	if err != nil {
		return model.Document{}, ok, err
	}
	if !ok {
		return model.Document{}, false, nil
	}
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
			return d, true, model.Err("CorruptData", "%s: %v", name, err)
		}
		files[name] = f
		fileKey := ""
		if name != "tasks.json" {
			fileKey = strings.TrimSuffix(strings.TrimPrefix(name, "tasks/"), ".json")
			if len(f.Tasks) == 0 {
				return d, true, model.Err("CorruptData", "%s: empty branch", name)
			}
			if len(f.Branches) != 0 || f.HighID != 0 {
				return d, true, model.Err("CorruptData", "%s: common-only metadata", name)
			}
		}
		for _, t := range f.Tasks {
			if !safeKey(t.Key) {
				return d, true, model.Err("CorruptData", "%s: invalid internal ID", name)
			}
			if _, exists := byKey[t.Key]; exists {
				return d, true, model.Err("CorruptData", "duplicate internal ID %s", t.Key)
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
				return d, true, model.Err("CorruptData", "common task %s has a parent", key)
			}
		} else if key == fileKey {
			if t.ParentKey == "" {
				return d, true, model.Err("CorruptData", "branch %s has no parent", key)
			}
			if parent, exists := byKey[t.ParentKey]; exists {
				if parent.ParentKey != "" || d.FileKeys[parent.Key] != "" {
					return d, true, model.Err("CorruptData", "invalid branch parent for %s", key)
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
					return d, true, model.Err("CorruptData", "invalid branch ancestry for %s", key)
				}
				seen[p], p = true, parent.ParentKey
			}
			if _, exists := byKey[fileKey]; !exists {
				return d, true, model.Err("CorruptData", "missing branch root %s", fileKey)
			}
		}
		for _, dep := range t.DependencyKeys {
			if _, exists := byKey[dep]; !exists || d.FileKeys[dep] != fileKey {
				return d, true, model.Err("CorruptData", "cross-file or missing dependency for %s", key)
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
		return d, true, err
	}
	for _, task := range combined.Tasks {
		d.IDFloor = max(d.IDFloor, task.ID)
	}
	b, err := json.Marshal(combined)
	if err != nil {
		return d, true, err
	}
	loaded, err := Decode(b)
	if err != nil {
		return d, true, err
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
	return d, true, nil
}

// fileAssignments is also used to reject cross-file dependencies at migration.
func fileAssignments(d model.Document) (map[string]string, map[string]int, error) {
	byID := map[int64]model.Task{}
	for _, t := range d.Tasks {
		byID[t.ID] = t
	}
	groups, depths := map[string]string{}, map[string]int{}
	for _, task := range d.Tasks {
		t, path := task, []model.Task{task}
		for t.ParentID != nil {
			var ok bool
			t, ok = byID[*t.ParentID]
			if !ok || len(path) > len(d.Tasks) {
				return nil, nil, model.Err("InvalidInput", "invalid parent chain")
			}
			path = append(path, t)
		}
		group := ""
		if len(path) > 1 {
			group = path[len(path)-2].InternalID
		}
		if origin, orphan := d.MissingParents[t.InternalID]; orphan && origin != "" {
			group = d.FileKeys[task.InternalID]
		}
		groups[task.InternalID], depths[task.InternalID] = group, len(path)-1
	}
	for _, t := range d.Tasks {
		for _, dep := range t.DependsOn {
			if groups[t.InternalID] != groups[byID[dep].InternalID] {
				return nil, nil, model.Err("CrossFileDependency", "#%d depends on #%d in another file", t.ID, dep)
			}
		}
	}
	return groups, depths, nil
}

func (s *Store) updateSplit(ctx context.Context, expected *int64, before model.Document, mutate func(*model.Document) error) (model.Document, error) {
	if expected != nil && *expected != before.Revision {
		return before, model.Err("RevisionConflict", "data files changed; reload before editing")
	}
	next := before.Clone()
	next.Split = true
	if err := mutate(&next); err != nil {
		return before, err
	}
	if next.SchemaVersion != before.SchemaVersion || next.Revision != before.Revision {
		return before, model.Err("InvalidInput", "transaction changed protected fields")
	}
	if err := engine.Validate(next); err != nil {
		return before, err
	}
	groups, depths, err := fileAssignments(next)
	if err != nil {
		return before, err
	}
	oldGroups, oldDepths, err := fileAssignments(before)
	if err != nil {
		return before, err
	}
	oldTasks := map[string]model.Task{}
	for _, t := range before.Tasks {
		oldTasks[t.InternalID] = t
	}
	for _, t := range next.Tasks {
		if old, exists := oldTasks[t.InternalID]; exists {
			if groups[t.InternalID] != oldGroups[t.InternalID] || depths[t.InternalID] != oldDepths[t.InternalID] {
				return before, model.Err("HierarchyMove", "moving #%d across levels or files is not supported", t.ID)
			}
			if before.Incomplete && (old.ID != t.ID || (oldGroups[t.InternalID] == "" && t.Status == "done" && old.Status != "done")) {
				return before, model.Err("IncompleteData", "cannot renumber or complete a common task while files are missing")
			}
			delete(oldTasks, t.InternalID)
		} else if before.Incomplete {
			// Without the common file the reserved display-number range is unknown.
			if _, err := os.Stat(filepath.Join(s.Dir, "tasks.json")); os.IsNotExist(err) {
				return before, model.Err("IncompleteData", "cannot allocate a display ID without tasks.json")
			}
		}
	}
	for key := range oldTasks {
		if before.Incomplete && oldGroups[key] == "" {
			return before, model.Err("IncompleteData", "cannot delete a common task while files are missing")
		}
	}
	if err := s.saveSplit(ctx, next, groups, false); err != nil {
		return before, err
	}
	d, _, err := s.read(ctx)
	return d, err
}

type splitChange struct {
	Name   string `json:"name"`
	Data   []byte `json:"data,omitempty"`
	Delete bool   `json:"delete,omitempty"`
}
type splitTransaction struct {
	Changes []splitChange `json:"changes"`
}

// The recovery journal must not be replicated by Dropbox. A remote journal
// replay could overwrite newer local files. Keep it in this PC's cache instead.
func (s *Store) transactionStore() (*Store, error) {
	root := s.journalRoot
	if root == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return nil, model.Err("StorageFailure", "local transaction directory: %v", err)
		}
		path, err := filepath.Abs(s.Dir)
		if err != nil {
			return nil, err
		}
		if os.PathSeparator == '\\' {
			path = strings.ToLower(path)
		}
		key := sha256.Sum256([]byte(filepath.Clean(path)))
		root = filepath.Join(cache, "tque", "transactions", fmt.Sprintf("%x", key))
	}
	return &Store{Dir: root, fault: s.fault, replaceFile: s.replaceFile, retryDelays: s.retryDelays}, nil
}

func (s *Store) saveSplit(ctx context.Context, d model.Document, groups map[string]string, migration bool) error {
	inputs, _, err := s.splitInputs()
	if err != nil {
		return err
	}
	if !migration && revisionOf(inputs) != d.Revision {
		return model.Err("RevisionConflict", "data files changed before saving; reload")
	}
	if migration {
		inputs = map[string][]byte{}
	}
	encoded, err := encode(d)
	if err != nil {
		return err
	}
	var full storedDocument
	if err := json.Unmarshal(encoded, &full); err != nil {
		return err
	}
	wanted := map[string]splitFile{}
	common := splitFile{Format: splitFormat, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Tasks: []storedTask{}}, HighID: d.IDFloor}
	if !d.Incomplete {
		common.HighID = 0
	}
	for _, task := range full.Tasks {
		common.HighID = max(common.HighID, task.ID)
		group := groups[task.Key]
		if group == "" {
			common.Tasks = append(common.Tasks, task)
			continue
		}
		if parent, orphan := d.MissingParents[task.Key]; orphan {
			task.ParentKey = parent
		}
		name := branchName(group)
		f, exists := wanted[name]
		if !exists {
			f = splitFile{Format: splitFormat, storedDocument: storedDocument{SchemaVersion: model.SchemaVersion, Tasks: []storedTask{}}}
		}
		f.Tasks = append(f.Tasks, task)
		wanted[name] = f
	}
	for name := range wanted {
		common.Branches = append(common.Branches, strings.TrimSuffix(strings.TrimPrefix(name, "tasks/"), ".json"))
	}
	if b, exists := inputs["tasks.json"]; exists {
		old, err := decodeSplit(b)
		if err != nil {
			return err
		}
		for _, key := range old.Branches {
			if _, loaded := inputs[branchName(key)]; !loaded {
				common.Branches = append(common.Branches, key)
			}
		}
	}
	sort.Strings(common.Branches)
	common.Branches = slices.Compact(common.Branches)
	// Do not recreate an absent common file using an incomplete view.
	if _, exists := inputs["tasks.json"]; exists || !d.Incomplete {
		wanted["tasks.json"] = common
	}
	changes := []splitChange{}
	for name, f := range wanted {
		slices.SortFunc(f.Tasks, func(a, b storedTask) int { return strings.Compare(a.Key, b.Key) })
		if oldBytes, exists := inputs[name]; exists {
			old, err := decodeSplit(oldBytes)
			if err != nil {
				return err
			}
			f.Revision = old.Revision
			oldCanonical, _ := json.Marshal(old)
			newCanonical, _ := json.Marshal(f)
			if bytes.Equal(oldCanonical, newCanonical) {
				continue
			}
			if f.Revision == math.MaxInt64 {
				return model.Err("InvalidInput", "file revision exhausted")
			}
		}
		f.Revision++
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			return err
		}
		changes = append(changes, splitChange{Name: name, Data: append(b, '\n')})
	}
	for name := range inputs {
		if _, keep := wanted[name]; !keep && !(name == "tasks.json" && d.Incomplete) {
			changes = append(changes, splitChange{Name: name, Delete: true})
		}
	}
	if len(changes) == 0 {
		return nil
	}
	slices.SortFunc(changes, func(a, b splitChange) int { return strings.Compare(a.Name, b.Name) })
	if err := os.MkdirAll(filepath.Join(s.Dir, "tasks"), 0700); err != nil {
		return model.Err("StorageFailure", "%v", err)
	}
	for _, change := range changes {
		if old, exists := inputs[change.Name]; exists {
			if _, err := s.atomic(ctx, change.Name+".backup", old); err != nil {
				return model.Err("StorageFailure", "backup %s: %v", change.Name, err)
			}
		}
	}
	journal, err := json.Marshal(splitTransaction{Changes: changes})
	if err != nil {
		return err
	}
	local, err := s.transactionStore()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(local.Dir, 0700); err != nil {
		return model.Err("StorageFailure", "local transaction directory: %v", err)
	}
	uncertain, err := local.atomic(ctx, "split-transaction.json", journal)
	if err != nil {
		if uncertain {
			return model.Err("CommitUncertain", "transaction prepare: %v", err)
		}
		return model.Err("StorageFailure", "transaction prepare: %v", err)
	}
	if err := s.recoverSplit(ctx); err != nil {
		return model.Err("CommitUncertain", "transaction recorded; recovery required: %v", err)
	}
	return nil
}

// Recovery runs under the same local OS lock as reads and writes. This is not
// an atomic transaction across Dropbox replicas; Dropbox owns replication.
func (s *Store) recoverSplit(ctx context.Context) error {
	local, err := s.transactionStore()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(local.Dir, "split-transaction.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return model.Err("StorageFailure", "read transaction: %v", err)
	}
	var tx splitTransaction
	if err := strictjson.Allowed(b, "changes"); err != nil {
		return model.Err("CorruptData", "transaction: %v", err)
	}
	if err := strictjson.Decode(b, &tx); err != nil || len(tx.Changes) == 0 {
		return model.Err("CorruptData", "invalid split transaction")
	}
	seen := map[string]bool{}
	for _, c := range tx.Changes {
		valid := c.Name == "tasks.json"
		if strings.HasPrefix(c.Name, "tasks/") && strings.HasSuffix(c.Name, ".json") {
			valid = safeKey(strings.TrimSuffix(strings.TrimPrefix(c.Name, "tasks/"), ".json"))
		}
		if !valid || seen[c.Name] {
			return model.Err("CorruptData", "invalid transaction path %q", c.Name)
		}
		seen[c.Name] = true
		if c.Delete && (len(c.Data) != 0 || c.Name == "tasks.json") || !c.Delete && len(c.Data) == 0 {
			return model.Err("CorruptData", "invalid transaction action for %s", c.Name)
		}
		if !c.Delete {
			if _, err := decodeSplit(c.Data); err != nil {
				return model.Err("CorruptData", "transaction data %s: %v", c.Name, err)
			}
		}
	}
	for _, c := range tx.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(s.Dir, filepath.FromSlash(c.Name))), 0700); err != nil {
			return err
		}
		if c.Delete {
			err := os.Remove(filepath.Join(s.Dir, filepath.FromSlash(c.Name)))
			if err != nil && !os.IsNotExist(err) {
				return model.Err("StorageFailure", "remove %s: %v", c.Name, err)
			}
			if err := syncDirectory(filepath.Dir(filepath.Join(s.Dir, filepath.FromSlash(c.Name)))); err != nil {
				return err
			}
		} else {
			current, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(c.Name)))
			if err == nil && bytes.Equal(current, c.Data) {
				continue
			}
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if _, err := s.atomic(ctx, c.Name, c.Data); err != nil {
				return model.Err("StorageFailure", "apply %s: %v", c.Name, err)
			}
		}
	}
	if err := syncDirectory(s.Dir); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(local.Dir, "split-transaction.json")); err != nil {
		return err
	}
	return syncDirectory(local.Dir)
}

// MigrateSplit is an explicit installation step. It never changes user data
// silently to remove forbidden dependencies and retains the original bytes.
func (s *Store) MigrateSplit(ctx context.Context) (err error) {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if e := release(); e != nil {
			if err == nil {
				err = e
			} else {
				err = fmt.Errorf("%w; unlock: %v", err, e)
			}
		}
	}()
	if err := s.recoverSplit(ctx); err != nil {
		return err
	}
	d, raw, err := s.read(ctx)
	if err != nil {
		return err
	}
	if d.Split {
		if d.Incomplete {
			return model.Err("IncompleteData", "cannot install with missing split files")
		}
		if _, err := os.Stat(filepath.Join(s.Dir, "tasks.json")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if d.Incomplete {
		return model.Err("IncompleteData", "cannot migrate incomplete data")
	}
	groups, _, err := fileAssignments(d)
	if err != nil {
		return err
	}
	if raw != nil {
		path := filepath.Join(s.Dir, "tasks.before-split.backup")
		old, err := os.ReadFile(path)
		if err == nil && !bytes.Equal(old, raw) {
			return model.Err("StorageFailure", "migration backup already exists with different content")
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if os.IsNotExist(err) {
			if _, err := s.atomic(ctx, "tasks.before-split.backup", raw); err != nil {
				return err
			}
		}
	}
	return s.saveSplit(ctx, d, groups, true)
}
