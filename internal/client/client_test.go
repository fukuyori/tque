package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"tque/internal/api"
)

func TestRedirectIsNotFollowed(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := New(Target{URL: srv.URL, Token: "secret"}, "1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Tasks(context.Background()); err == nil {
		t.Fatal("redirect accepted")
	}
	if hits.Load() != 0 {
		t.Fatal("redirect followed; the token was sent elsewhere")
	}
}

// A request ID carries the epoch the server reported; a failure to learn the
// epoch means nothing was sent (exit code 4).
func TestRequestIDCarriesEpoch(t *testing.T) {
	var body atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/status":
			w.Write([]byte(`{"version":"1","db_epoch":"E1"}`))
		default:
			b := new(strings.Builder)
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			b.Write(buf[:n])
			body.Store(b.String())
			w.Write([]byte(`{"request_id":"x","state":"succeeded"}`))
		}
	}))
	defer srv.Close()
	c, _ := New(Target{URL: srv.URL, Token: "t"}, "1")
	if _, err := c.Op(context.Background(), apiAdd()); err != nil {
		t.Fatal(err)
	}
	if s, _ := body.Load().(string); !strings.Contains(s, `"request_id":"E1.`) {
		t.Fatal(s)
	}
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close() // connection obtained, no response
	}))
	defer broken.Close()
	c, _ = New(Target{URL: broken.URL, Token: "t"}, "1")
	_, err := c.Op(context.Background(), apiAdd())
	var ns *NotSentError
	if !errors.As(err, &ns) {
		t.Fatalf("status failure before sending must be NotSentError: %T %v", err, err)
	}
}

func apiAdd() api.OpRequest {
	title := "a"
	return api.OpRequest{Op: "add", Patch: api.Patch{Title: &title}}
}
