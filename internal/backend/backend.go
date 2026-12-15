// Package backend adapts the server API to what the CLI and TUI need:
// documents in the model form, engine requests, and errors the existing
// exit-code and conflict handling understand.
package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"tque/internal/api"
	"tque/internal/client"
	"tque/internal/engine"
	"tque/internal/model"
)

// Remote is the server API. *client.Client implements it; tests use backendtest.Local.
type Remote interface {
	Status(ctx context.Context) (api.Status, error)
	Tasks(ctx context.Context) (api.Tasks, error)
	Op(ctx context.Context, r api.OpRequest) (api.OpStatus, error)
	Query(ctx context.Context, id string) (api.OpStatus, error)
	Import(ctx context.Context, r api.ImportRequest) (api.OpStatus, error)
}

// Service is what the CLI and TUI use.
type Service struct {
	Remote Remote
	Clock  func() time.Time
	// Location is shown to the user (the server URL).
	Location string
	// Reload makes Execute return the full document after a success (TUI).
	Reload bool
}

// Now returns the current time.
func (s Service) Now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

// Read returns all tasks.
func (s Service) Read(ctx context.Context) (model.Document, error) {
	ts, err := s.Remote.Tasks(ctx)
	if err != nil {
		return model.Document{}, Convert(err)
	}
	d := ts.Document()
	d.Epoch = ts.DBEpoch
	return d, nil
}

// Status returns the server status.
func (s Service) Status(ctx context.Context) (api.Status, error) {
	st, err := s.Remote.Status(ctx)
	return st, Convert(err)
}

// Convert maps transport errors: an unknown result becomes CommitUncertain
// (exit code 3); NotSentError is kept (exit code 4).
func Convert(err error) error {
	var unknown *client.UnknownError
	if errors.As(err, &unknown) {
		return &model.Error{Kind: "CommitUncertain", Message: unknown.Error(), RequestID: unknown.RequestID}
	}
	var ae *api.Error
	if errors.As(err, &ae) {
		return &model.Error{Kind: ae.Kind, Message: ae.Message}
	}
	return err
}

// StatusError converts a non-success state to an error.
func StatusError(st api.OpStatus) error {
	switch st.State {
	case api.StateSucceeded:
		return nil
	case api.StateFailed:
		if st.Error != nil {
			return &model.Error{Kind: st.Error.Kind, Message: st.Error.Message}
		}
		return model.Err("Failed", "request %s failed", st.RequestID)
	case api.StateCancelled:
		return model.Err("NotExecuted", "request %s was not executed (cancelled); it is safe to run it again", st.RequestID)
	default:
		return &model.Error{Kind: "CommitUncertain", Message: fmt.Sprintf("result of request %s is %s (%s)", st.RequestID, st.State, st.State.Label()), RequestID: st.RequestID}
	}
}

// Query returns the state of a request (§5.2).
func (s Service) Query(ctx context.Context, id string) (api.OpStatus, error) {
	st, err := s.Remote.Query(ctx, id)
	return st, Convert(err)
}

// Execute runs r. check is the TUI's conflict check; the CLI passes nil.
func (s Service) Execute(ctx context.Context, check *api.Check, r engine.Request) (engine.Result, error) {
	st, err := s.Remote.Op(ctx, api.FromEngine("", r, check))
	if err != nil {
		return engine.Result{}, Convert(err)
	}
	if err := StatusError(st); err != nil {
		return engine.Result{}, err
	}
	res := engine.Result{}
	if st.Result != nil {
		res.ID, res.Removed, res.Changed = st.Result.ID, st.Result.Removed, st.Result.Changed
		for _, c := range st.Result.Renumbered {
			res.Renumbered = append(res.Renumbered, engine.IDChange{From: c.From, To: c.To})
		}
	}
	if s.Reload {
		d, err := s.Read(ctx)
		if err != nil {
			// The operation took effect; only the reload failed. This is
			// not NotSentError (exit code 4), which would invite a resend.
			return res, &model.Error{Kind: "ReloadFailed", Message: "saved, but reloading failed: " + err.Error()}
		}
		res.Document = d
	}
	return res, nil
}
