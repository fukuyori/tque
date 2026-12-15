// Package client talks to the tque server over HTTP (§5, §8). It enforces the
// client-side transport rules and classifies failures into "not sent"
// (exit code 4) and "result unknown" (exit code 3).
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	"tque/internal/api"
	"tque/internal/config"
	"tque/internal/model"
)

// Target is a server and its credentials.
type Target struct {
	Name        string
	URL         string
	Token       string
	Fingerprint string
}

// NotSentError means the request was certainly not delivered; it is safe to
// retry (exit code 4).
type NotSentError struct {
	URL string
	Err error
}

func (e *NotSentError) Error() string {
	return fmt.Sprintf("cannot connect to the tque server %s: %v", e.URL, e.Err)
}
func (e *NotSentError) Unwrap() error { return e.Err }

// UnknownError means the request may have been delivered but no valid
// response came back (exit code 3).
type UnknownError struct {
	URL       string
	RequestID string
	Err       error
}

func (e *UnknownError) Error() string {
	if e.RequestID != "" {
		return fmt.Sprintf("result unknown (request ID %s, server %s): %v; check it with `tque request %s`", e.RequestID, e.URL, e.Err, e.RequestID)
	}
	return fmt.Sprintf("no valid response from the tque server %s: %v", e.URL, e.Err)
}
func (e *UnknownError) Unwrap() error { return e.Err }

// LocalTokenFunc reads the token of the server running on this PC.
type LocalTokenFunc func() (string, error)

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Resolve picks the target from --server/TQUE_SERVER (override), the
// configured default, or the local server (§8.1).
func Resolve(c config.Config, override string, local LocalTokenFunc) (Target, error) {
	name := strings.TrimSpace(override)
	if name == "" {
		name = c.Server
	}
	var t Target
	switch e, ok := c.Servers[name]; {
	case name == "":
		listen := c.Listen
		if listen == "" {
			listen = config.DefaultListen
		}
		t = Target{Name: "local", URL: "http://" + listen}
	case ok:
		t = Target{Name: name, URL: e.URL, Token: e.Token, Fingerprint: e.Fingerprint}
	case strings.Contains(name, "://"):
		t = Target{URL: name}
		for n, e := range c.Servers {
			if strings.TrimRight(e.URL, "/") == strings.TrimRight(name, "/") {
				t = Target{Name: n, URL: e.URL, Token: e.Token, Fingerprint: e.Fingerprint}
			}
		}
	default:
		return Target{}, model.Err("ConfigError", "server %q is not defined in servers", name)
	}
	t.URL = strings.TrimRight(t.URL, "/")
	u, err := url.Parse(t.URL)
	if err != nil || u.Host == "" {
		return Target{}, model.Err("ConfigError", "invalid server URL %q", t.URL)
	}
	if t.Token == "" && isLoopbackHost(u.Hostname()) && local != nil {
		if tok, err := local(); err == nil {
			t.Token = tok
		}
	}
	return t, check(t, u)
}

func check(t Target, u *url.URL) error {
	switch u.Scheme {
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return model.Err("ConfigError", "refusing plain HTTP to %s; use https with a fingerprint", u.Host)
		}
	case "https":
		if t.Fingerprint == "" {
			return model.Err("ConfigError", "no fingerprint configured for %s; copy it from 接続情報を表示 in the tque server tray menu on the server PC", t.URL)
		}
	default:
		return model.Err("ConfigError", "unsupported URL scheme %q", u.Scheme)
	}
	if t.Token == "" {
		return model.Err("ConfigError", "no token configured for %s; copy it from 接続情報を表示 in the tque server tray menu on the server PC", t.URL)
	}
	return nil
}

// Client is a connection to one server.
type Client struct {
	Target  Target
	Version string
	hc      *http.Client
}

// New returns a client. The TLS certificate is accepted only if its
// SubjectPublicKeyInfo matches the configured fingerprint.
func New(t Target, version string) (*Client, error) {
	u, err := url.Parse(t.URL)
	if err != nil {
		return nil, err
	}
	if err := check(t, u); err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if u.Scheme == "https" {
		want := strings.ToLower(strings.TrimPrefix(t.Fingerprint, "sha256:"))
		tr.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // replaced by the pin check below
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if len(raw) == 0 {
					return errors.New("no server certificate")
				}
				cert, err := x509.ParseCertificate(raw[0])
				if err != nil {
					return err
				}
				sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
				if hex.EncodeToString(sum[:]) != want {
					return errors.New("server certificate fingerprint does not match the configured fingerprint")
				}
				return nil
			},
		}
	}
	hc := &http.Client{Transport: tr, Timeout: 60 * time.Second,
		// The API never redirects. Following one would skip the checks
		// above (plain HTTP off loopback, pinning) and resend the token.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{Target: t, Version: version, hc: hc}, nil
}

// do sends one request. A failure before a connection was obtained is
// NotSentError; any later transport failure is UnknownError.
func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	connected := false
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected = true }})
	req, err := http.NewRequestWithContext(ctx, method, c.Target.URL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Target.Token)
	req.Header.Set(api.HeaderVersion, c.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if !connected {
			return &NotSentError{URL: c.Target.URL, Err: err}
		}
		return &UnknownError{URL: c.Target.URL, Err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return &UnknownError{URL: c.Target.URL, Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		var e api.Error
		if json.Unmarshal(b, &e) != nil || e.Kind == "" {
			return &UnknownError{URL: c.Target.URL, Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
		}
		if e.Kind == "VersionMismatch" {
			e.Message = fmt.Sprintf("tque version mismatch: client %s, server %s; update tque on every PC to the same version", c.Version, e.ServerVersion)
		}
		if e.Kind == "Internal" {
			return &UnknownError{URL: c.Target.URL, Err: &e}
		}
		return &e
	}
	if err := json.Unmarshal(b, out); err != nil {
		return &UnknownError{URL: c.Target.URL, Err: err}
	}
	return nil
}

// Status is GET /v1/status.
func (c *Client) Status(ctx context.Context) (api.Status, error) {
	var s api.Status
	return s, c.do(ctx, http.MethodGet, api.PathStatus, nil, &s)
}

// Tasks is GET /v1/tasks.
func (c *Client) Tasks(ctx context.Context) (api.Tasks, error) {
	var t api.Tasks
	return t, c.do(ctx, http.MethodGet, api.PathTasks, nil, &t)
}

// Query is GET /v1/ops/{id}.
func (c *Client) Query(ctx context.Context, id string) (api.OpStatus, error) {
	var s api.OpStatus
	return s, c.do(ctx, http.MethodGet, api.PathOps+"/"+url.PathEscape(id), nil, &s)
}

// NewRequestID returns a random request ID for the given DB epoch:
// "<epoch>.<random>". The server never executes a request of another epoch
// and reports it as unverifiable (§10.3).
func NewRequestID(epoch string) string {
	var b [16]byte
	if _, err := io.ReadFull(randReader, b[:]); err != nil {
		panic(err)
	}
	return epoch + "." + hex.EncodeToString(b[:])
}

// newID asks the server for its current epoch and returns a request ID for
// it. Nothing has been sent yet, so a transport failure is NotSentError.
func (c *Client) newID(ctx context.Context) (string, error) {
	st, err := c.Status(ctx)
	if err != nil {
		var unknown *UnknownError
		if errors.As(err, &unknown) {
			return "", &NotSentError{URL: c.Target.URL, Err: unknown.Err}
		}
		return "", err
	}
	return NewRequestID(st.DBEpoch), nil
}

// send posts a request with an ID; when the result is unknown it queries the
// ID once (§5.2) and otherwise reports UnknownError with the ID.
func (c *Client) send(ctx context.Context, path, id string, body any) (api.OpStatus, error) {
	var st api.OpStatus
	err := c.do(ctx, http.MethodPost, path, body, &st)
	var unknown *UnknownError
	if errors.As(err, &unknown) || (err == nil && st.State == api.StatePending) {
		q, qerr := c.Query(ctx, id)
		if qerr == nil && q.State != api.StatePending {
			return q, nil
		}
		cause := err
		if cause == nil {
			cause = errors.New("still in progress")
		} else if qerr != nil {
			cause = fmt.Errorf("%v; query: %v", err, qerr)
		}
		return api.OpStatus{}, &UnknownError{URL: c.Target.URL, RequestID: id, Err: cause}
	}
	return st, err
}

// Op is POST /v1/ops.
func (c *Client) Op(ctx context.Context, r api.OpRequest) (api.OpStatus, error) {
	if r.RequestID == "" {
		id, err := c.newID(ctx)
		if err != nil {
			return api.OpStatus{}, err
		}
		r.RequestID = id
	}
	return c.send(ctx, api.PathOps, r.RequestID, r)
}

// Import is POST /v1/import.
func (c *Client) Import(ctx context.Context, r api.ImportRequest) (api.OpStatus, error) {
	if r.RequestID == "" {
		id, err := c.newID(ctx)
		if err != nil {
			return api.OpStatus{}, err
		}
		r.RequestID = id
	}
	return c.send(ctx, api.PathImport, r.RequestID, r)
}
