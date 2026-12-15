// Package api defines the HTTP+JSON wire types shared by the tque server and
// its clients (§5.1). They are separate from the CLI's public --json format.
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"tque/internal/engine"
	"tque/internal/model"
)

// HeaderVersion carries the client's application version; the server requires
// an exact match (§12).
const HeaderVersion = "X-Tque-Version"

// Paths.
const (
	PathStatus = "/v1/status"
	PathTasks  = "/v1/tasks"
	PathOps    = "/v1/ops"
	PathImport = "/v1/import"
)

// Task is a task with its stable identity and per-task version.
type Task struct {
	InternalID   string  `json:"internal_id"`
	Version      int64   `json:"version"`
	ID           int64   `json:"id"`
	Title        string  `json:"title"`
	Status       string  `json:"status"`
	ParentID     *int64  `json:"parent_id,omitempty"`
	DependsOn    []int64 `json:"depends_on,omitempty"`
	StartDate    string  `json:"start_date,omitempty"`
	StartAt      string  `json:"start_at,omitempty"`
	DueDate      string  `json:"due_date,omitempty"`
	Registrant   string  `json:"registrant,omitempty"`
	Assignee     string  `json:"assignee,omitempty"`
	Progress     int     `json:"progress"`
	ProgressMode string  `json:"progress_mode"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at,omitempty"`
	CompletedAt  string  `json:"completed_at,omitempty"`
	Note         string  `json:"note,omitempty"`
}

// FromModel converts a model task.
func FromModel(t model.Task) Task {
	return Task{t.InternalID, t.Version, t.ID, t.Title, t.Status, t.ParentID, t.DependsOn, t.StartDate, t.StartAt,
		t.DueDate, t.Registrant, t.Assignee, t.Progress, t.ProgressMode, t.CreatedAt, t.UpdatedAt, t.CompletedAt, t.Note}
}

// Model converts to a model task.
func (t Task) Model() model.Task {
	return model.Task{InternalID: t.InternalID, Version: t.Version, ID: t.ID, Title: t.Title, Status: t.Status,
		ParentID: t.ParentID, DependsOn: t.DependsOn, StartDate: t.StartDate, StartAt: t.StartAt, DueDate: t.DueDate,
		Registrant: t.Registrant, Assignee: t.Assignee, Progress: t.Progress, ProgressMode: t.ProgressMode,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, CompletedAt: t.CompletedAt, Note: t.Note}
}

// Status is GET /v1/status.
type Status struct {
	Version     string `json:"version"`
	DBEpoch     string `json:"db_epoch"`
	Revision    int64  `json:"revision"`
	Initialized bool   `json:"initialized"`
}

// Tasks is GET /v1/tasks: all tasks at one point in time.
type Tasks struct {
	DBEpoch   string `json:"db_epoch"`
	Revision  int64  `json:"revision"`
	MaxUsedID int64  `json:"max_used_id"`
	Tasks     []Task `json:"tasks"`
}

// Document converts to a model document (schema version of this build).
func (t Tasks) Document() model.Document {
	d := model.Empty()
	d.Revision = t.Revision
	d.MaxUsedID = t.MaxUsedID
	for _, task := range t.Tasks {
		d.Tasks = append(d.Tasks, task.Model())
	}
	return d
}

// Patch mirrors engine.Patch.
type Patch struct {
	Title      *string `json:"title,omitempty"`
	Progress   *string `json:"progress,omitempty"`
	Start      *string `json:"start,omitempty"`
	Due        *string `json:"due,omitempty"`
	StartAt    *string `json:"start_at,omitempty"`
	Registrant *string `json:"registrant,omitempty"`
	Assignee   *string `json:"assignee,omitempty"`
	Note       *string `json:"note,omitempty"`
	ParentSet  bool    `json:"parent_set,omitempty"`
	Parent     *int64  `json:"parent,omitempty"`
	DepsSet    bool    `json:"deps_set,omitempty"`
	Deps       []int64 `json:"deps,omitempty"`
}

// Expect identifies a task the client saw: display ID, identity and version.
type Expect struct {
	ID         int64  `json:"id"`
	InternalID string `json:"internal_id"`
	Version    int64  `json:"version"`
}

// Check is the TUI's conflict check (§4.2). The CLI sends none.
type Check struct {
	DBEpoch string `json:"db_epoch"`
	Target  Expect `json:"target"`
	// Removal is the full set a cascade delete will remove, hidden
	// descendants included. Required for cascade deletes.
	Removal []Expect `json:"removal,omitempty"`
}

// OpRequest is POST /v1/ops.
type OpRequest struct {
	RequestID string `json:"request_id"`
	Op        string `json:"op"`
	ID        int64  `json:"id,omitempty"`
	Patch     Patch  `json:"patch"`
	Cascade   bool   `json:"cascade,omitempty"`
	NewID     int64  `json:"new_id,omitempty"`
	Check     *Check `json:"check,omitempty"`
}

// Engine converts to an engine request.
func (r OpRequest) Engine() engine.Request {
	p := r.Patch
	return engine.Request{Op: r.Op, ID: r.ID, Cascade: r.Cascade, NewID: r.NewID, Patch: engine.Patch{
		Title: p.Title, Progress: p.Progress, Start: p.Start, Due: p.Due, StartAt: p.StartAt,
		Registrant: p.Registrant, Assignee: p.Assignee, Note: p.Note,
		ParentSet: p.ParentSet, Parent: p.Parent, DepsSet: p.DepsSet, Deps: p.Deps}}
}

// FromEngine builds an op request from an engine request.
func FromEngine(requestID string, r engine.Request, check *Check) OpRequest {
	p := r.Patch
	return OpRequest{RequestID: requestID, Op: r.Op, ID: r.ID, Cascade: r.Cascade, NewID: r.NewID, Check: check, Patch: Patch{
		Title: p.Title, Progress: p.Progress, Start: p.Start, Due: p.Due, StartAt: p.StartAt,
		Registrant: p.Registrant, Assignee: p.Assignee, Note: p.Note,
		ParentSet: p.ParentSet, Parent: p.Parent, DepsSet: p.DepsSet, Deps: p.Deps}}
}

// IDChange is one renumbered task.
type IDChange struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// OpResult is the outcome of a successful operation.
type OpResult struct {
	ID         int64      `json:"id,omitempty"`
	Removed    []int64    `json:"removed,omitempty"`
	Changed    bool       `json:"changed"`
	Renumbered []IDChange `json:"renumbered,omitempty"`
	Revision   int64      `json:"revision"`
	// Import reports the max used ID by origin (§11.4).
	Import *ImportResult `json:"import,omitempty"`
}

// ImportResult describes an import.
type ImportResult struct {
	Count           int   `json:"count"`
	SourceMaxUsedID int64 `json:"source_max_used_id"`
	StateMaxUsedID  int64 `json:"state_max_used_id"`
	MaxUsedID       int64 `json:"max_used_id"`
}

// State is a request's processing state (§5.2).
type State string

const (
	StatePending      State = "pending"      // 処理中
	StateSucceeded    State = "succeeded"    // 成功
	StateFailed       State = "failed"       // 失敗確定
	StateCancelled    State = "cancelled"    // 取消済み
	StateUnverifiable State = "unverifiable" // 確認不能
	StateExpired      State = "expired"      // 期限切れ
)

// Label is the Japanese name of a state.
func (s State) Label() string {
	switch s {
	case StatePending:
		return "処理中"
	case StateSucceeded:
		return "成功"
	case StateFailed:
		return "失敗確定"
	case StateCancelled:
		return "取消済み"
	case StateUnverifiable:
		return "確認不能"
	case StateExpired:
		return "期限切れ"
	}
	return string(s)
}

// OpStatus is GET /v1/ops/{id} and the body of a successful POST.
type OpStatus struct {
	RequestID string    `json:"request_id"`
	State     State     `json:"state"`
	Result    *OpResult `json:"result,omitempty"`
	Error     *Error    `json:"error,omitempty"`
}

// Error is the common error body.
type Error struct {
	Kind          string `json:"kind"`
	Message       string `json:"message"`
	ServerVersion string `json:"server_version,omitempty"`
	ClientVersion string `json:"client_version,omitempty"`
	RequestID     string `json:"request_id,omitempty"`
	State         State  `json:"state,omitempty"`
}

func (e *Error) Error() string { return e.Kind + ": " + e.Message }

// ImportRequest is POST /v1/import.
type ImportRequest struct {
	RequestID  string `json:"request_id"`
	Tasks      []Task `json:"tasks"`
	HighID     int64  `json:"high_id"`
	Incomplete bool   `json:"incomplete"`
}

// Hash returns the content hash bound to a request ID: the canonical JSON of
// v with its request ID cleared.
func Hash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
