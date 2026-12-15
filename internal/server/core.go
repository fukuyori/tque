// Package server implements the tque server: the write path of §4.6, request
// IDs (§5.2), the HTTP API (§5.1) and the start/stop lifecycle (§9.1).
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"tque/internal/api"
	"tque/internal/engine"
	"tque/internal/model"
	"tque/internal/serverstate"
	"tque/internal/sqlstore"
)

// ResultRetention is how long result details are kept (§5.2).
const ResultRetention = 7 * 24 * time.Hour

// Core executes requests against an open store. It is safe for concurrent use.
type Core struct {
	Store *sqlstore.Store
	State *serverstate.File
	Epoch string
	Now   func() time.Time

	mu       sync.Mutex // guards inflight
	inflight map[string]flight
	writeMu  sync.Mutex // one write transaction at a time in this process
	// hook for tests: called after the max-used reservation, before Save,
	// to simulate a crash there.
	afterReserve func() error
	// reserve writes the max used ID outside the DB; tests replace it.
	reserve func(int64) error
}

// flight is a request being executed: its content, so that a second arrival
// of the same ID with different content is refused at once (§5.2).
type flight struct{ op, hash string }

// NewCore returns a core for an opened store and reconciled state.
func NewCore(st *sqlstore.Store, state *serverstate.File, epoch string) *Core {
	return &Core{Store: st, State: state, Epoch: epoch, Now: time.Now, inflight: map[string]flight{}, reserve: state.Reserve}
}

func (c *Core) now() time.Time { return c.Now() }

// Status returns the current status.
func (c *Core) Status(ctx context.Context, version string) (api.Status, error) {
	m, err := c.Store.ReadMeta(ctx)
	if err != nil {
		return api.Status{}, err
	}
	return api.Status{Version: version, DBEpoch: c.Epoch, Revision: m.Revision, Initialized: m.Initialized}, nil
}

// Tasks returns every task at one point in time.
func (c *Core) Tasks(ctx context.Context) (api.Tasks, error) {
	snap, err := c.Store.Read(ctx)
	if err != nil {
		return api.Tasks{}, err
	}
	out := api.Tasks{DBEpoch: c.Epoch, Revision: snap.Meta.Revision, MaxUsedID: c.maxUsed(snap.Meta), Tasks: []api.Task{}}
	for _, t := range snap.Document.Tasks {
		out.Tasks = append(out.Tasks, api.FromModel(t))
	}
	return out, nil
}

func (c *Core) maxUsed(m sqlstore.Meta) int64 { return max(m.MaxUsedID, c.State.Get().MaxUsedID) }

// RequestEpoch returns the DB epoch a request ID was issued for. Request IDs
// are "<epoch>.<random>" (client.NewRequestID), so a request prepared before
// a restore is never executed against the restored database, even when the
// restored database has no record of it (§10.3).
func RequestEpoch(id string) (string, bool) {
	epoch, rest, ok := strings.Cut(id, ".")
	return epoch, ok && epoch != "" && rest != ""
}

// checkID validates a request ID and reports whether it belongs to the
// current epoch.
func (c *Core) checkID(id string) (current bool, err *api.Error) {
	epoch, ok := RequestEpoch(id)
	if !ok {
		return false, &api.Error{Kind: "InvalidInput", Message: "invalid request ID " + id, RequestID: id}
	}
	return epoch == c.Epoch, nil
}

// commit stamps a new commit token, commits, and records the token outside
// the DB (§10.3). A failure to record only makes the next start assign a new
// epoch.
func (c *Core) commit(tx *sqlstore.Tx) error {
	m, err := tx.Stamp()
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = c.State.Committed(m)
	return nil
}

// begin registers id as in flight and returns a release function. A second
// arrival of the same ID while the first is running is reported as pending,
// or refused when its content differs.
func (c *Core) begin(id, op, hash string) (func(), *api.Error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f, busy := c.inflight[id]; busy {
		if f.op != op || f.hash != hash {
			return nil, &api.Error{Kind: "RequestIDMismatch", Message: "request ID reused with different content", RequestID: id}, false
		}
		return nil, nil, false
	}
	c.inflight[id] = flight{op, hash}
	return func() {
		c.mu.Lock()
		delete(c.inflight, id)
		c.mu.Unlock()
	}, nil, true
}

type record struct {
	op, hash, epoch, state string
	result                 sql.NullString
}

func lookup(tx *sqlstore.Tx, id string) (*record, error) {
	var r record
	err := tx.QueryRow("SELECT op, content_hash, db_epoch, state, result FROM requests WHERE request_id=?", id).
		Scan(&r.op, &r.hash, &r.epoch, &r.state, &r.result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

// stored states in the requests table.
const (
	recSucceeded = "succeeded"
	recFailed    = "failed"
	recCancelled = "cancelled"
)

// status converts a stored record to the API state.
func (c *Core) status(id string, r *record) api.OpStatus {
	st := api.OpStatus{RequestID: id}
	switch {
	case r.epoch != c.Epoch:
		st.State = api.StateUnverifiable
	case r.state == recCancelled:
		st.State = api.StateCancelled
	case !r.result.Valid:
		st.State = api.StateExpired
	case r.state == recSucceeded:
		st.State = api.StateSucceeded
		var res api.OpResult
		if json.Unmarshal([]byte(r.result.String), &res) == nil {
			st.Result = &res
		}
	default:
		st.State = api.StateFailed
		var e api.Error
		if json.Unmarshal([]byte(r.result.String), &e) == nil {
			st.Error = &e
		}
	}
	return st
}

func (c *Core) put(tx *sqlstore.Tx, id, op, hash, state string, result any) error {
	var res any
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			return err
		}
		res = string(b)
	}
	_, err := tx.Exec("INSERT INTO requests VALUES (?,?,?,?,?,?,?)", id, op, hash, c.Epoch, state, res, c.now().UTC().Format(time.RFC3339))
	return err
}

// Outcome is what Execute returns: a status to send to the client. Err is
// set for errors that were not recorded (the request did not take effect).
type Outcome struct {
	Status api.OpStatus
	Err    *api.Error
}

func apiErr(err error) *api.Error {
	var me *model.Error
	if errors.As(err, &me) {
		return &api.Error{Kind: me.Kind, Message: me.Message}
	}
	var ae *api.Error
	if errors.As(err, &ae) {
		return ae
	}
	return &api.Error{Kind: "Internal", Message: err.Error()}
}

// mutation is the part of a write that differs between ops and import.
// It receives the document (with MaxUsedID already raised to the state
// file's value) and returns the document to save plus the success result.
type mutation func(snap sqlstore.Snapshot, d *model.Document) (*api.OpResult, error)

// verifier checks the saved data inside the transaction before commit.
type verifier func(tx *sqlstore.Tx, res *api.OpResult) error

// write runs the §4.6 transaction for one request ID.
func (c *Core) write(ctx context.Context, id, op, hash string, m mutation, verify verifier) Outcome {
	if id == "" {
		return Outcome{Err: &api.Error{Kind: "InvalidInput", Message: "request_id is required"}}
	}
	current, bad := c.checkID(id)
	if bad != nil {
		return Outcome{Err: bad}
	}
	if !current {
		// Issued for another DB generation: never executed here.
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StateUnverifiable}}
	}
	release, mismatch, ok := c.begin(id, op, hash)
	if mismatch != nil {
		return Outcome{Err: mismatch}
	}
	if !ok {
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StatePending}}
	}
	defer release()
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	tx, err := c.Store.Begin(ctx)
	if err != nil {
		return Outcome{Err: apiErr(err)}
	}
	defer tx.Rollback()
	// 1. duplicate check, before any check against the data.
	rec, err := lookup(tx, id)
	if err != nil {
		return Outcome{Err: apiErr(err)}
	}
	if rec != nil {
		if rec.state != recCancelled && (rec.op != op || rec.hash != hash) {
			return Outcome{Err: &api.Error{Kind: "RequestIDMismatch", Message: "request ID reused with different content", RequestID: id}}
		}
		return Outcome{Status: c.status(id, rec)}
	}
	// 2. load the latest state.
	snap, err := tx.Load()
	if err != nil {
		return Outcome{Err: apiErr(err)}
	}
	if err := tx.Savepoint("op"); err != nil {
		return Outcome{Err: apiErr(err)}
	}
	fail := func(e error) Outcome {
		if err := tx.RollbackTo("op"); err != nil {
			return Outcome{Err: apiErr(err)}
		}
		ae := apiErr(e)
		ae.RequestID = id
		ae.State = api.StateFailed
		if err := c.put(tx, id, op, hash, recFailed, ae); err != nil {
			return Outcome{Err: apiErr(err)}
		}
		if err := c.commit(tx); err != nil {
			return Outcome{Err: apiErr(err)}
		}
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StateFailed, Error: ae}}
	}
	d := snap.Document.Clone()
	d.MaxUsedID = c.maxUsed(snap.Meta)
	// 3-6. resolve, check, apply, validate (in memory).
	res, err := m(snap, &d)
	if err != nil {
		return fail(err)
	}
	if err := engine.Validate(d); err != nil {
		return fail(err)
	}
	// 7. reserve the max used ID outside the DB before committing (R2).
	newMax := d.MaxUsedID
	for _, t := range d.Tasks {
		newMax = max(newMax, t.ID)
	}
	if err := c.reserve(newMax); err != nil {
		// Recorded like any failure, so the same request ID is not run
		// again later (§5.2).
		return fail(model.Err("StorageFailure", "cannot reserve the max used ID in server-state.json: %v", err))
	}
	if c.afterReserve != nil {
		if err := c.afterReserve(); err != nil {
			return Outcome{Err: apiErr(err)}
		}
	}
	saved, err := tx.Save(snap, d)
	if err != nil {
		return fail(err)
	}
	res.Changed = len(saved.Changed) != 0 || len(saved.Removed) != 0
	res.Revision = saved.Meta.Revision
	if verify != nil {
		if err := verify(tx, res); err != nil {
			return fail(err)
		}
	}
	// 8. record the result in the same transaction.
	if err := tx.Release("op"); err != nil {
		return Outcome{Err: apiErr(err)}
	}
	if err := c.put(tx, id, op, hash, recSucceeded, res); err != nil {
		return Outcome{Err: apiErr(err)}
	}
	if err := c.commit(tx); err != nil {
		return Outcome{Err: apiErr(err)}
	}
	return Outcome{Status: api.OpStatus{RequestID: id, State: api.StateSucceeded, Result: res}}
}

// Execute runs one operation (POST /v1/ops).
func (c *Core) Execute(ctx context.Context, r api.OpRequest) Outcome {
	h := r
	h.RequestID = ""
	return c.write(ctx, r.RequestID, "op:"+r.Op, api.Hash(h), func(snap sqlstore.Snapshot, d *model.Document) (*api.OpResult, error) {
		if r.Check != nil {
			if err := check(snap.Document, c.Epoch, r); err != nil {
				return nil, err
			}
		}
		er := r.Engine()
		old := map[string]int64{}
		for _, t := range d.Tasks {
			old[t.InternalID] = t.ID
		}
		id, removed, err := engine.Apply(d, er, c.now())
		if err != nil {
			return nil, err
		}
		res := &api.OpResult{ID: id, Removed: removed}
		if r.Op == "renumber" {
			for _, t := range d.Tasks {
				if from := old[t.InternalID]; from != t.ID {
					res.Renumbered = append(res.Renumbered, api.IDChange{From: from, To: t.ID})
				}
			}
			slices.SortFunc(res.Renumbered, func(a, b api.IDChange) int { return int(sign(a.From - b.From)) })
		}
		return res, nil
	}, nil)
}

func sign(v int64) int64 {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}

// check implements §4.2 against the latest document.
func check(d model.Document, epoch string, r api.OpRequest) error {
	ch := r.Check
	if ch.DBEpoch != epoch {
		return model.Err("Conflict", "the database was restored or recreated; reload")
	}
	if ch.Target.ID != r.ID {
		return model.Err("InvalidInput", "check target #%d does not match request #%d", ch.Target.ID, r.ID)
	}
	byID := map[int64]model.Task{}
	for _, t := range d.Tasks {
		byID[t.ID] = t
	}
	t, ok := byID[r.ID]
	if !ok {
		return model.Err("Conflict", "task #%d no longer exists", r.ID)
	}
	if t.InternalID != ch.Target.InternalID {
		return model.Err("Conflict", "#%d now refers to a different task", r.ID)
	}
	if t.Version != ch.Target.Version {
		return model.Err("Conflict", "#%d was changed by another client", r.ID)
	}
	if r.Op == "rm" && r.Cascade {
		ids, err := engine.Removal(d, r.ID, true)
		if err != nil {
			return err
		}
		want := map[string]int64{}
		for _, e := range ch.Removal {
			want[e.InternalID] = e.Version
		}
		if len(want) != len(ids) {
			return model.Err("Conflict", "the descendants of #%d changed", r.ID)
		}
		for _, id := range ids {
			cur := byID[id]
			if v, ok := want[cur.InternalID]; !ok || v != cur.Version {
				return model.Err("Conflict", "the descendants of #%d changed", r.ID)
			}
		}
	}
	return nil
}

// Query reports a request's state (GET /v1/ops/{id}). When the server has
// neither a record nor the request in flight, it atomically records the ID as
// cancelled so a late arrival is never executed (R1).
func (c *Core) Query(ctx context.Context, id string) Outcome {
	if id == "" {
		return Outcome{Err: &api.Error{Kind: "InvalidInput", Message: "request ID is required"}}
	}
	current, bad := c.checkID(id)
	if bad != nil {
		return Outcome{Err: bad}
	}
	if !current {
		// A request of another DB generation: whether it took effect
		// before the restore cannot be told, and it never runs here.
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StateUnverifiable}}
	}
	c.mu.Lock()
	_, pending := c.inflight[id]
	c.mu.Unlock()
	if pending {
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StatePending}}
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	tx, err := c.Store.Begin(ctx)
	if err != nil {
		return Outcome{Err: apiErr(err)}
	}
	defer tx.Rollback()
	rec, err := lookup(tx, id)
	if err != nil {
		return Outcome{Err: apiErr(err)}
	}
	if rec == nil {
		if err := c.put(tx, id, "", "", recCancelled, nil); err != nil {
			return Outcome{Err: apiErr(err)}
		}
		if err := c.commit(tx); err != nil {
			return Outcome{Err: apiErr(err)}
		}
		return Outcome{Status: api.OpStatus{RequestID: id, State: api.StateCancelled}}
	}
	return Outcome{Status: c.status(id, rec)}
}

// Import loads old-format data into an uninitialised database (§11).
func (c *Core) Import(ctx context.Context, r api.ImportRequest) Outcome {
	h := r
	h.RequestID = ""
	return c.write(ctx, r.RequestID, "import", api.Hash(h), func(snap sqlstore.Snapshot, d *model.Document) (*api.OpResult, error) {
		if snap.Meta.Initialized {
			return nil, model.Err("AlreadyInitialized", "the database is already initialized; import needs a new database")
		}
		if r.Incomplete {
			return nil, model.Err("IncompleteData", "the source data has missing files")
		}
		if len(d.Tasks) != 0 {
			return nil, model.Err("AlreadyInitialized", "the database has tasks")
		}
		source := r.HighID
		for _, t := range r.Tasks {
			t.Version = 0
			d.Tasks = append(d.Tasks, t.Model())
			source = max(source, t.ID)
		}
		stateMax := c.State.Get().MaxUsedID
		d.MaxUsedID = max(source, stateMax, d.MaxUsedID)
		return &api.OpResult{Import: &api.ImportResult{Count: len(r.Tasks), SourceMaxUsedID: source, StateMaxUsedID: stateMax, MaxUsedID: d.MaxUsedID}}, nil
	}, func(tx *sqlstore.Tx, res *api.OpResult) error {
		snap, err := tx.Load()
		if err != nil {
			return err
		}
		return verifyImport(snap, r, *res.Import)
	})
}

// Purge drops result details older than ResultRetention, keeping the IDs.
func (c *Core) Purge(ctx context.Context) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	cut := c.now().Add(-ResultRetention).UTC().Format(time.RFC3339)
	tx, err := c.Store.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("UPDATE requests SET result=NULL WHERE result IS NOT NULL AND created_at < ?", cut)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil
	}
	return c.commit(tx)
}

// verifyImport compares the stored data with what was sent (§11.4).
func verifyImport(snap sqlstore.Snapshot, r api.ImportRequest, res api.ImportResult) error {
	norm := func(t api.Task) string {
		t.Version = 0
		t.DependsOn = slices.Sorted(slices.Values(t.DependsOn))
		if len(t.DependsOn) == 0 {
			t.DependsOn = nil
		}
		return api.Hash(t)
	}
	if len(snap.Document.Tasks) != len(r.Tasks) {
		return model.Err("ImportMismatch", "task count %d, sent %d", len(snap.Document.Tasks), len(r.Tasks))
	}
	got := map[string]string{}
	for _, t := range snap.Document.Tasks {
		got[t.InternalID] = norm(api.FromModel(t))
	}
	for _, t := range r.Tasks {
		if g, ok := got[t.InternalID]; !ok || g != norm(t) {
			return model.Err("ImportMismatch", "task %s (#%d) differs after import", t.InternalID, t.ID)
		}
	}
	if snap.Meta.MaxUsedID != res.MaxUsedID {
		return model.Err("ImportMismatch", "max used ID %d, expected %d", snap.Meta.MaxUsedID, res.MaxUsedID)
	}
	return nil
}
