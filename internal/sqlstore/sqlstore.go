// Package sqlstore keeps the task document in a SQLite database owned by the
// tque server. It provides the transaction primitives the server composes:
// a BEGIN IMMEDIATE write transaction, savepoints, a diff-based save that
// maintains per-task versions, and the request-ID records.
package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"

	"tque/internal/model"

	_ "modernc.org/sqlite"
)

// SchemaVersion is the database layout version written by this build.
const SchemaVersion = 1

// Meta is the single row of the meta table.
type Meta struct {
	SchemaVersion int
	DBInstanceID  string
	CommitToken   string
	Revision      int64
	MaxUsedID     int64
	Initialized   bool
}

// Store is an open database.
type Store struct {
	db   *sql.DB
	Path string
}

// OpenOptions customises Open.
type OpenOptions struct {
	// BeforeMigrate runs before an existing database is migrated to
	// SchemaVersion. Returning an error aborts the open without changes.
	BeforeMigrate func(db *sql.DB, from, to int) error
}

// DSN returns the connection string with the pragmas the design requires.
func DSN(path string) string {
	q := url.Values{}
	q.Set("_txlock", "immediate")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(DELETE)")
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "synchronous(FULL)")
	// macOS: fsync alone does not flush the drive cache. No effect elsewhere.
	q.Add("_pragma", "fullfsync(1)")
	return "file:" + filepath.ToSlash(path) + "?" + q.Encode()
}

const schemaV1 = `
CREATE TABLE meta (
  schema_version  INTEGER NOT NULL,
  db_instance_id  TEXT    NOT NULL,
  commit_token    TEXT    NOT NULL,
  revision        INTEGER NOT NULL,
  max_used_id     INTEGER NOT NULL,
  initialized     INTEGER NOT NULL
);
CREATE TABLE tasks (
  internal_id   TEXT PRIMARY KEY,
  id            INTEGER NOT NULL UNIQUE CHECK (id <> 0),
  parent_id     TEXT REFERENCES tasks(internal_id),
  version       INTEGER NOT NULL,
  title         TEXT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('todo','done')),
  progress      INTEGER NOT NULL CHECK (progress BETWEEN 0 AND 100),
  progress_mode TEXT NOT NULL,
  start_date TEXT, start_at TEXT, due_date TEXT,
  registrant TEXT, assignee TEXT,
  created_at TEXT NOT NULL, updated_at TEXT, completed_at TEXT,
  note TEXT
);
CREATE INDEX tasks_parent ON tasks(parent_id);
CREATE TABLE task_deps (
  task_id    TEXT NOT NULL REFERENCES tasks(internal_id),
  depends_on TEXT NOT NULL REFERENCES tasks(internal_id),
  PRIMARY KEY (task_id, depends_on)
);
CREATE TABLE requests (
  request_id   TEXT PRIMARY KEY,
  op           TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  db_epoch     TEXT NOT NULL,
  state        TEXT NOT NULL,
  result       TEXT,
  created_at   TEXT NOT NULL
);
`

// migrations[v] upgrades a database from schema v to v+1.
var migrations = map[int]func(*sql.Tx) error{}

// RandomToken returns 16 random bytes as hex.
func RandomToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Open opens path, creating an empty uninitialised database when it does not
// exist, and migrates an older schema after calling BeforeMigrate.
func Open(ctx context.Context, path string, o OpenOptions) (*Store, error) {
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, Path: path}
	if err := s.prepare(ctx, o); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) prepare(ctx context.Context, o OpenOptions) error {
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='meta'").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return s.create(ctx)
	}
	var v int
	if err := s.db.QueryRowContext(ctx, "SELECT schema_version FROM meta").Scan(&v); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if v > SchemaVersion {
		return model.Err("SchemaTooNew", "database schema %d is newer than supported %d", v, SchemaVersion)
	}
	if v == SchemaVersion {
		return nil
	}
	if o.BeforeMigrate != nil {
		if err := o.BeforeMigrate(s.db, v, SchemaVersion); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for ; v < SchemaVersion; v++ {
		m := migrations[v]
		if m == nil {
			return fmt.Errorf("no migration from schema %d", v)
		}
		if err := m(tx); err != nil {
			return fmt.Errorf("migrate schema %d: %w", v, err)
		}
	}
	if _, err := tx.Exec("UPDATE meta SET schema_version=?", SchemaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) create(ctx context.Context) error {
	id, err := RandomToken()
	if err != nil {
		return err
	}
	tok, err := RandomToken()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schemaV1); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO meta VALUES (?,?,?,0,0,0)", SchemaVersion, id, tok); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the handle for maintenance such as VACUUM INTO.
func (s *Store) DB() *sql.DB { return s.db }

// Snapshot is a consistent read of the whole store.
type Snapshot struct {
	Meta     Meta
	Document model.Document
}

// Read returns a consistent snapshot without taking the write lock.
func (s *Store) Read(ctx context.Context) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	return load(ctx, tx)
}

// ReadIdentity reads the meta row from a raw handle; the server uses it to
// compare the database with server-state.json before any migration (§10.3).
// The meta columns it reads must stay stable across schema versions.
func ReadIdentity(ctx context.Context, db *sql.DB) (Meta, error) { return readMeta(ctx, db) }

// ReadMeta returns only the meta row.
func (s *Store) ReadMeta(ctx context.Context) (Meta, error) {
	return readMeta(ctx, s.db)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readMeta(ctx context.Context, q queryer) (Meta, error) {
	var m Meta
	var init int
	err := q.QueryRowContext(ctx, "SELECT schema_version, db_instance_id, commit_token, revision, max_used_id, initialized FROM meta").
		Scan(&m.SchemaVersion, &m.DBInstanceID, &m.CommitToken, &m.Revision, &m.MaxUsedID, &init)
	m.Initialized = init != 0
	return m, err
}

func ns(v sql.NullString) string { return v.String }
func nv(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func load(ctx context.Context, q queryer) (Snapshot, error) {
	m, err := readMeta(ctx, q)
	if err != nil {
		return Snapshot{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT internal_id, id, parent_id, version, title, status, progress, progress_mode,
		start_date, start_at, due_date, registrant, assignee, created_at, updated_at, completed_at, note
		FROM tasks ORDER BY id`)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	d := model.Empty()
	parents := map[int]string{}
	byInternal := map[string]int64{}
	for rows.Next() {
		var t model.Task
		var parent, sd, sa, dd, rg, as, ua, ca, note sql.NullString
		if err := rows.Scan(&t.InternalID, &t.ID, &parent, &t.Version, &t.Title, &t.Status, &t.Progress, &t.ProgressMode,
			&sd, &sa, &dd, &rg, &as, &t.CreatedAt, &ua, &ca, &note); err != nil {
			return Snapshot{}, err
		}
		t.StartDate, t.StartAt, t.DueDate = ns(sd), ns(sa), ns(dd)
		t.Registrant, t.Assignee = ns(rg), ns(as)
		t.UpdatedAt, t.CompletedAt, t.Note = ns(ua), ns(ca), ns(note)
		if parent.Valid {
			parents[len(d.Tasks)] = parent.String
		}
		byInternal[t.InternalID] = t.ID
		d.Tasks = append(d.Tasks, t)
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, err
	}
	for i, p := range parents {
		id, ok := byInternal[p]
		if !ok {
			return Snapshot{}, fmt.Errorf("task %s: parent %s missing", d.Tasks[i].InternalID, p)
		}
		d.Tasks[i].ParentID = &id
	}
	index := map[string]int{}
	for i, t := range d.Tasks {
		index[t.InternalID] = i
	}
	deps, err := q.QueryContext(ctx, "SELECT task_id, depends_on FROM task_deps")
	if err != nil {
		return Snapshot{}, err
	}
	defer deps.Close()
	for deps.Next() {
		var a, b string
		if err := deps.Scan(&a, &b); err != nil {
			return Snapshot{}, err
		}
		i, ok1 := index[a]
		id, ok2 := byInternal[b]
		if !ok1 || !ok2 {
			return Snapshot{}, fmt.Errorf("dependency %s -> %s refers to a missing task", a, b)
		}
		d.Tasks[i].DependsOn = append(d.Tasks[i].DependsOn, id)
	}
	if err := deps.Err(); err != nil {
		return Snapshot{}, err
	}
	for i := range d.Tasks {
		slices.Sort(d.Tasks[i].DependsOn)
	}
	d.Revision = m.Revision
	d.MaxUsedID = m.MaxUsedID
	return Snapshot{Meta: m, Document: d}, nil
}

// Tx is a write transaction started with BEGIN IMMEDIATE.
type Tx struct {
	ctx  context.Context
	conn *sql.Conn
	tx   *sql.Tx
	done bool
}

// Begin starts a write transaction. Writers are serialised by SQLite.
func (s *Store) Begin(ctx context.Context) (*Tx, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
		tx.Rollback()
		conn.Close()
		return nil, err
	}
	return &Tx{ctx: ctx, conn: conn, tx: tx}, nil
}

// Load reads the snapshot inside the transaction.
func (t *Tx) Load() (Snapshot, error) { return load(t.ctx, t.tx) }

// Exec runs a statement inside the transaction.
func (t *Tx) Exec(q string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(t.ctx, q, args...)
}

// QueryRow runs a single-row query inside the transaction.
func (t *Tx) QueryRow(q string, args ...any) *sql.Row { return t.tx.QueryRowContext(t.ctx, q, args...) }

// Savepoint, RollbackTo and Release manage a named savepoint.
// Stamp gives the transaction a new random commit token and returns the
// metadata it will commit. Every commit is stamped, including those that only
// write request records, so that a restored database is always detected
// (§10.3).
func (t *Tx) Stamp() (Meta, error) {
	tok, err := RandomToken()
	if err != nil {
		return Meta{}, err
	}
	if _, err := t.Exec("UPDATE meta SET commit_token=?", tok); err != nil {
		return Meta{}, err
	}
	return readMeta(t.ctx, t.tx)
}

func (t *Tx) Savepoint(name string) error { _, err := t.Exec("SAVEPOINT " + name); return err }
func (t *Tx) RollbackTo(name string) error {
	_, err := t.Exec("ROLLBACK TO " + name)
	return err
}
func (t *Tx) Release(name string) error { _, err := t.Exec("RELEASE " + name); return err }

// Commit commits and releases the connection.
func (t *Tx) Commit() error {
	if t.done {
		return errors.New("transaction already finished")
	}
	t.done = true
	err := t.tx.Commit()
	t.conn.Close()
	return err
}

// Rollback aborts; it is safe to call after Commit.
func (t *Tx) Rollback() {
	if t.done {
		return
	}
	t.done = true
	t.tx.Rollback()
	t.conn.Close()
}

// SaveResult reports what Save wrote.
type SaveResult struct {
	Meta    Meta
	Changed []string // internal IDs whose version advanced, including new tasks
	Removed []string
}

func sameTask(a, b model.Task) bool {
	if (a.ParentID == nil) != (b.ParentID == nil) || (a.ParentID != nil && *a.ParentID != *b.ParentID) {
		return false
	}
	if !slices.Equal(a.DependsOn, b.DependsOn) {
		return false
	}
	return a.InternalID == b.InternalID && a.ID == b.ID && a.Title == b.Title && a.Status == b.Status &&
		a.StartDate == b.StartDate && a.StartAt == b.StartAt && a.DueDate == b.DueDate &&
		a.Registrant == b.Registrant && a.Assignee == b.Assignee && a.Progress == b.Progress &&
		a.ProgressMode == b.ProgressMode && a.CreatedAt == b.CreatedAt && a.UpdatedAt == b.UpdatedAt &&
		a.CompletedAt == b.CompletedAt && a.Note == b.Note
}

// Plan computes the changes Save would write without touching the database.
func Plan(before, after model.Document) (changed, removed []string) {
	old := map[string]model.Task{}
	for _, t := range before.Tasks {
		old[t.InternalID] = t
	}
	seen := map[string]bool{}
	for _, t := range after.Tasks {
		seen[t.InternalID] = true
		if o, ok := old[t.InternalID]; !ok || !sameTask(o, t) {
			changed = append(changed, t.InternalID)
		}
	}
	for _, t := range before.Tasks {
		if !seen[t.InternalID] {
			removed = append(removed, t.InternalID)
		}
	}
	return changed, removed
}

// Save writes the difference between before (as loaded in this transaction)
// and after, advances the version of every changed task, increments the
// revision, raises max_used_id, replaces commit_token and marks the database
// initialized (§11.3: the first successful write initializes it). The caller must
// have validated after with engine.Validate. When nothing changed it writes
// nothing and returns the unchanged meta.
func (t *Tx) Save(before Snapshot, after model.Document) (SaveResult, error) {
	changed, removed := Plan(before.Document, after)
	maxUsed := max(before.Meta.MaxUsedID, after.MaxUsedID)
	internalOf := map[int64]string{}
	for _, task := range after.Tasks {
		internalOf[task.ID] = task.InternalID
		maxUsed = max(maxUsed, task.ID)
	}
	res := SaveResult{Meta: before.Meta, Changed: changed, Removed: removed}
	// A successful write of an uninitialized database initializes it even
	// without changes, for example an import of no tasks (§11.3).
	if len(changed) == 0 && len(removed) == 0 && maxUsed == before.Meta.MaxUsedID && before.Meta.Initialized {
		return res, nil
	}
	old := map[string]model.Task{}
	for _, task := range before.Document.Tasks {
		old[task.InternalID] = task
	}
	newTask := map[string]model.Task{}
	for _, task := range after.Tasks {
		newTask[task.InternalID] = task
	}
	// Dependency rows go first, so no row can point at a task being removed.
	for _, k := range append(append([]string{}, changed...), removed...) {
		if _, err := t.Exec("DELETE FROM task_deps WHERE task_id=?", k); err != nil {
			return res, err
		}
	}
	for _, k := range removed {
		if _, err := t.Exec("DELETE FROM task_deps WHERE depends_on=?", k); err != nil {
			return res, err
		}
		if _, err := t.Exec("DELETE FROM tasks WHERE internal_id=?", k); err != nil {
			return res, err
		}
	}
	// Move every renumbered task to a negative temporary ID first; UNIQUE is
	// checked per statement and cannot be deferred.
	for _, k := range changed {
		o, existed := old[k]
		if existed && o.ID != newTask[k].ID {
			if _, err := t.Exec("UPDATE tasks SET id=? WHERE internal_id=?", -o.ID, k); err != nil {
				return res, err
			}
		}
	}
	for _, k := range changed {
		task := newTask[k]
		var parent any
		if task.ParentID != nil {
			p, ok := internalOf[*task.ParentID]
			if !ok {
				return res, model.Err("InvalidInput", "parent #%d not found", *task.ParentID)
			}
			parent = p
		}
		version := int64(1)
		if o, ok := old[k]; ok {
			version = o.Version + 1
		}
		args := []any{task.ID, parent, version, task.Title, task.Status, task.Progress, task.ProgressMode,
			nv(task.StartDate), nv(task.StartAt), nv(task.DueDate), nv(task.Registrant), nv(task.Assignee),
			task.CreatedAt, nv(task.UpdatedAt), nv(task.CompletedAt), nv(task.Note), k}
		if _, ok := old[k]; ok {
			_, err := t.Exec(`UPDATE tasks SET id=?, parent_id=?, version=?, title=?, status=?, progress=?, progress_mode=?,
				start_date=?, start_at=?, due_date=?, registrant=?, assignee=?, created_at=?, updated_at=?, completed_at=?, note=?
				WHERE internal_id=?`, args...)
			if err != nil {
				return res, err
			}
		} else {
			_, err := t.Exec(`INSERT INTO tasks (id, parent_id, version, title, status, progress, progress_mode,
				start_date, start_at, due_date, registrant, assignee, created_at, updated_at, completed_at, note, internal_id)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
			if err != nil {
				return res, err
			}
		}
	}
	for _, k := range changed {
		for _, dep := range newTask[k].DependsOn {
			target, ok := internalOf[dep]
			if !ok {
				return res, model.Err("InvalidInput", "dependency #%d not found", dep)
			}
			if _, err := t.Exec("INSERT INTO task_deps VALUES (?,?)", k, target); err != nil {
				return res, err
			}
		}
	}
	tok, err := RandomToken()
	if err != nil {
		return res, err
	}
	m := before.Meta
	m.Revision++
	m.MaxUsedID = maxUsed
	m.CommitToken = tok
	m.Initialized = true
	if _, err := t.Exec("UPDATE meta SET revision=?, max_used_id=?, commit_token=?, initialized=1", m.Revision, m.MaxUsedID, m.CommitToken); err != nil {
		return res, err
	}
	res.Meta = m
	return res, nil
}
