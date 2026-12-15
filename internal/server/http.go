package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"tque/internal/api"
)

// maxBody bounds request bodies; an import of a large task list fits easily.
const maxBody = 64 << 20

// Handler serves the API for one running core.
type Handler struct {
	Core    *Core
	Version string
	// Token returns the current token; it is re-read so renewal takes effect
	// immediately (§8.4).
	Token func() (string, error)
}

func (h *Handler) send(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set(api.HeaderVersion, h.Version)
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, code int, e *api.Error) {
	e.ServerVersion = h.Version
	e.ClientVersion = r.Header.Get(api.HeaderVersion)
	h.send(w, code, e)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tok, err := h.Token()
	if err != nil {
		h.fail(w, r, http.StatusInternalServerError, &api.Error{Kind: "Internal", Message: "token unavailable"})
		return
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
		h.fail(w, r, http.StatusUnauthorized, &api.Error{Kind: "Unauthorized", Message: "invalid token"})
		return
	}
	if v := r.Header.Get(api.HeaderVersion); v != h.Version {
		h.fail(w, r, http.StatusConflict, &api.Error{Kind: "VersionMismatch",
			Message: "client and server versions differ; update both to the same version"})
		return
	}
	ctx := r.Context()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == api.PathStatus:
		st, err := h.Core.Status(ctx, h.Version)
		h.reply(w, r, st, err)
	case r.Method == http.MethodGet && r.URL.Path == api.PathTasks:
		ts, err := h.Core.Tasks(ctx)
		h.reply(w, r, ts, err)
	case r.Method == http.MethodPost && r.URL.Path == api.PathOps:
		var req api.OpRequest
		if !h.decode(w, r, &req) {
			return
		}
		h.outcome(w, r, h.Core.Execute(ctx, req))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, api.PathOps+"/"):
		h.outcome(w, r, h.Core.Query(ctx, strings.TrimPrefix(r.URL.Path, api.PathOps+"/")))
	case r.Method == http.MethodPost && r.URL.Path == api.PathImport:
		var req api.ImportRequest
		if !h.decode(w, r, &req) {
			return
		}
		h.outcome(w, r, h.Core.Import(ctx, req))
	default:
		h.fail(w, r, http.StatusNotFound, &api.Error{Kind: "NotFound", Message: r.Method + " " + r.URL.Path})
	}
}

func (h *Handler) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		h.fail(w, r, http.StatusBadRequest, &api.Error{Kind: "InvalidInput", Message: "bad request body: " + err.Error()})
		return false
	}
	return true
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err != nil {
		h.fail(w, r, http.StatusInternalServerError, apiErr(err))
		return
	}
	h.send(w, http.StatusOK, v)
}

// outcome writes an operation status. The HTTP status mirrors the state so
// that clients can tell recorded results from transport problems.
func (h *Handler) outcome(w http.ResponseWriter, r *http.Request, o Outcome) {
	if o.Err != nil {
		code := http.StatusInternalServerError
		var ae *api.Error = o.Err
		if ae.Kind == "InvalidInput" || ae.Kind == "RequestIDMismatch" {
			code = http.StatusBadRequest
		}
		h.fail(w, r, code, ae)
		return
	}
	h.send(w, http.StatusOK, o.Status)
}

var errStopped = errors.New("server stopped")
