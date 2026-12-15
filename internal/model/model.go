package model

import "fmt"

type Task struct {
	// InternalID is stable identity. ID and the in-memory relationship fields
	// are display numbers; storage translates relationships to stable identities.
	InternalID string `json:"-"`
	// Version is the server's per-task update counter used for conflict checks.
	// It is not part of exported JSON and is ignored by change detection.
	Version      int64   `json:"-"`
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
	// Note is free multi-line text; see engine.Note for the stored form.
	Note string `json:"note,omitempty"`
}

type Document struct {
	SchemaVersion int    `json:"schema_version"`
	Revision      int64  `json:"revision"`
	Tasks         []Task `json:"tasks"`
	// Split-storage metadata is local to the persistence boundary, not CLI JSON.
	Split          bool              `json:"-"`
	Incomplete     bool              `json:"-"`
	IDFloor        int64             `json:"-"`
	Warnings       []string          `json:"-"`
	FileKeys       map[string]string `json:"-"`
	MissingParents map[string]string `json:"-"`
	ReassignedIDs  []IDReassignment  `json:"-"`
	// MaxUsedID is the highest display ID ever allocated. It never decreases,
	// so deleted or renumbered IDs are not handed out again. Zero means unknown.
	MaxUsedID int64 `json:"-"`
	// Epoch is the server's DB epoch (§10.3) the document was read from.
	Epoch string `json:"-"`
}

// IDReassignment describes an automatic display-ID repair. Internal identity
// and all persisted relationship keys remain unchanged.
type IDReassignment struct {
	InternalID string
	From, To   int64
}

// SchemaVersion 6 adds automatic task update timestamps to version 5. Older
// single-file data can be read; production updates require explicit split migration.
const SchemaVersion = 6

func Empty() Document { return Document{SchemaVersion: SchemaVersion, Tasks: []Task{}} }

func (d Document) Clone() Document {
	d.Tasks = append([]Task{}, d.Tasks...)
	for i := range d.Tasks {
		d.Tasks[i].DependsOn = append([]int64(nil), d.Tasks[i].DependsOn...)
		if p := d.Tasks[i].ParentID; p != nil {
			v := *p
			d.Tasks[i].ParentID = &v
		}
	}
	return d
}

type Error struct {
	Kind, Message string
	// RequestID is set for CommitUncertain: the request to query (§5.2).
	RequestID string
}

func (e *Error) Error() string { return e.Kind + ": " + e.Message }
func Err(kind, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
