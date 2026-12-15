package backendtest

import (
	"context"

	"tque/internal/api"
	"tque/internal/client"
	"tque/internal/server"
)

// Local calls a server core in-process. Tests use it in place of HTTP.
type Local struct{ Core *server.Core }

func (l Local) Status(ctx context.Context) (api.Status, error) { return l.Core.Status(ctx, "local") }
func (l Local) Tasks(ctx context.Context) (api.Tasks, error)   { return l.Core.Tasks(ctx) }
func (l Local) Op(ctx context.Context, r api.OpRequest) (api.OpStatus, error) {
	if r.RequestID == "" {
		r.RequestID = client.NewRequestID(l.Core.Epoch)
	}
	return outcome(l.Core.Execute(ctx, r))
}
func (l Local) Query(ctx context.Context, id string) (api.OpStatus, error) {
	return outcome(l.Core.Query(ctx, id))
}
func (l Local) Import(ctx context.Context, r api.ImportRequest) (api.OpStatus, error) {
	if r.RequestID == "" {
		r.RequestID = client.NewRequestID(l.Core.Epoch)
	}
	return outcome(l.Core.Import(ctx, r))
}

func outcome(o server.Outcome) (api.OpStatus, error) {
	if o.Err != nil {
		return api.OpStatus{}, o.Err
	}
	return o.Status, nil
}
