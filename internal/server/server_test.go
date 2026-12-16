package server_test

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tque/internal/api"
	"tque/internal/backup"
	"tque/internal/client"
	"tque/internal/server"
	"tque/internal/serverdir"
)

func ptr[T any](v T) *T { return &v }

func start(t *testing.T, tlsAddr string) (*server.Server, server.Config) {
	t.Helper()
	root := t.TempDir()
	cfg := server.Config{DBDir: filepath.Join(root, "db"), StateDir: filepath.Join(root, "server"),
		Listen: "127.0.0.1:0", ListenTLS: tlsAddr, Version: "1.0.0", Logf: t.Logf}
	s, err := server.Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Stop(5 * time.Second) })
	return s, cfg
}

func TestPlainLoopbackRoundTrip(t *testing.T) {
	s, cfg := start(t, "")
	tok, _ := serverdir.ReadToken(cfg.StateDir)
	c, err := client.New(client.Target{URL: "http://" + s.Addrs()[0], Token: tok}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := c.Op(ctx, api.OpRequest{Op: "add", Patch: api.Patch{Title: ptr("hello")}})
	if err != nil || st.State != api.StateSucceeded || st.Result.ID != 1 {
		t.Fatal(st, err)
	}
	ts, err := c.Tasks(ctx)
	if err != nil || len(ts.Tasks) != 1 || ts.Tasks[0].Version != 1 || ts.DBEpoch == "" {
		t.Fatal(ts, err)
	}
	status, err := c.Status(ctx)
	if err != nil || status.Revision != 1 || status.DBEpoch != ts.DBEpoch || !status.Initialized {
		t.Fatal(status, err)
	}
	// start-up backup exists
	if gens, _ := backup.Generations(filepath.Join(cfg.DBDir, "backup")); len(gens) != 1 {
		t.Fatal("no start-up backup", gens)
	}
}

func TestAuthAndVersionChecks(t *testing.T) {
	s, cfg := start(t, "")
	tok, _ := serverdir.ReadToken(cfg.StateDir)
	url := "http://" + s.Addrs()[0]
	bad, _ := client.New(client.Target{URL: url, Token: "wrong"}, "1.0.0")
	var ae *api.Error
	if _, err := bad.Status(context.Background()); !errors.As(err, &ae) || ae.Kind != "Unauthorized" {
		t.Fatal(err)
	}
	old, _ := client.New(client.Target{URL: url, Token: tok}, "0.9.2")
	if _, err := old.Status(context.Background()); !errors.As(err, &ae) || ae.Kind != "VersionMismatch" || !strings.Contains(ae.Message, "0.9.2") {
		t.Fatal(err)
	}
	// Renewal takes effect immediately.
	if _, err := serverdir.RenewToken(cfg.StateDir); err != nil {
		t.Fatal(err)
	}
	stale, _ := client.New(client.Target{URL: url, Token: tok}, "1.0.0")
	if _, err := stale.Status(context.Background()); !errors.As(err, &ae) || ae.Kind != "Unauthorized" {
		t.Fatal("old token still accepted", err)
	}
}

func TestTLSPinning(t *testing.T) {
	s, cfg := start(t, "127.0.0.1:0")
	id, _ := serverdir.Load(cfg.StateDir)
	url := "https://" + s.Addrs()[1]
	good, err := client.New(client.Target{URL: url, Token: id.Token, Fingerprint: id.Fingerprint}, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := good.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	wrong, _ := client.New(client.Target{URL: url, Token: id.Token, Fingerprint: "sha256:00"}, "1.0.0")
	var ns *client.NotSentError
	if _, err := wrong.Status(context.Background()); !errors.As(err, &ns) {
		t.Fatal("pin mismatch accepted or misclassified", err)
	}
	if _, err := client.New(client.Target{URL: url, Token: id.Token}, "1.0.0"); err == nil {
		t.Fatal("TLS without fingerprint allowed")
	}
	if _, err := client.New(client.Target{URL: "http://192.168.1.10:8765", Token: id.Token}, "1.0.0"); err == nil {
		t.Fatal("plain HTTP to LAN allowed")
	}
}

func TestPlainListenMustBeLoopback(t *testing.T) {
	root := t.TempDir()
	_, err := server.Start(context.Background(), server.Config{DBDir: filepath.Join(root, "db"), StateDir: filepath.Join(root, "s"), Listen: "0.0.0.0:0", Version: "1"})
	if err == nil {
		t.Fatal("non-loopback plain listener accepted")
	}
}

func TestStopThenNotSent(t *testing.T) {
	s, cfg := start(t, "")
	tok, _ := serverdir.ReadToken(cfg.StateDir)
	c, _ := client.New(client.Target{URL: "http://" + s.Addrs()[0], Token: tok}, "1.0.0")
	if _, err := s.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	var ns *client.NotSentError
	if _, err := c.Op(context.Background(), api.OpRequest{Op: "add", Patch: api.Patch{Title: ptr("x")}}); !errors.As(err, &ns) {
		t.Fatal(err)
	}
	// Restart on the same folders: same epoch, data kept.
	s2, err := server.Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Stop(5 * time.Second)
}

// allow/deny limit the PCs that may use the LAN listener; deny wins, and the
// loopback listener is never limited.
func TestAllowAndDenyLimitTheLANListener(t *testing.T) {
	cases := []struct {
		name   string
		access server.Access
		ok     bool
	}{
		{"none", server.Access{}, true},
		{"allowed", server.Access{Allow: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}, true},
		{"not allowed", server.Access{Allow: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}}, false},
		{"denied", server.Access{Deny: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}, false},
		{"deny wins", server.Access{Allow: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, Deny: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := server.Config{DBDir: filepath.Join(root, "db"), StateDir: filepath.Join(root, "server"),
				Listen: "127.0.0.1:0", ListenTLS: "127.0.0.1:0", Access: tc.access, Version: "1.0.0", Logf: t.Logf}
			s, err := server.Start(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Stop(5 * time.Second)
			id, _ := serverdir.Load(cfg.StateDir)
			lan, _ := client.New(client.Target{URL: "https://" + s.Addrs()[1], Token: id.Token, Fingerprint: id.Fingerprint}, "1.0.0")
			_, err = lan.Status(context.Background())
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
			var ns *client.NotSentError
			if err != nil && !errors.As(err, &ns) {
				t.Fatal("refusal must look like not sent", err)
			}
			local, _ := client.New(client.Target{URL: "http://" + s.Addrs()[0], Token: id.Token}, "1.0.0")
			if _, err := local.Status(context.Background()); err != nil {
				t.Fatal("loopback limited", err)
			}
		})
	}
}

func TestAccessPermits(t *testing.T) {
	a := server.Access{
		Allow: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fd00::/8")},
		Deny:  []netip.Prefix{netip.MustParsePrefix("192.168.1.50/32")},
	}
	for addr, want := range map[string]bool{
		"192.168.1.10": true, "192.168.1.50": false, "192.168.2.1": false,
		"::ffff:192.168.1.10": true, "fd00::1": true, "fe80::1": false,
	} {
		if got := a.Permits(netip.MustParseAddr(addr)); got != want {
			t.Error(addr, got)
		}
	}
	if !(server.Access{Deny: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}).Permits(netip.MustParseAddr("192.168.1.1")) {
		t.Error("deny only must accept the rest")
	}
	// A link-local peer arrives with a zone; deny and allow still apply.
	ll := netip.MustParseAddr("fe80::1234%12")
	if (server.Access{Deny: []netip.Prefix{netip.MustParsePrefix("fe80::/10")}}).Permits(ll) {
		t.Error("deny must match a zoned peer")
	}
	if !(server.Access{Allow: []netip.Prefix{netip.MustParsePrefix("fe80::/10")}}).Permits(ll) {
		t.Error("allow must match a zoned peer")
	}
}

func TestValidateListenPorts(t *testing.T) {
	for _, a := range []string{"127.0.0.1:8765", "127.0.0.1:0", "localhost:65535"} {
		if err := server.ValidateListen(a); err != nil {
			t.Error(a, err)
		}
	}
	for _, a := range []string{"127.0.0.1:70000", "127.0.0.1:-1", "127.0.0.1:http", "127.0.0.1:080"} {
		if server.ValidateListen(a) == nil {
			t.Error("accepted", a)
		}
	}
	for _, a := range []string{"", "0.0.0.0:8766", "0.0.0.0", ":8766", "[::]:8766"} {
		if err := server.ValidateListenTLS(a); err != nil {
			t.Error(a, err)
		}
	}
	for _, a := range []string{"0.0.0.0:70000", "0.0.0.0:x", "0.0.0.0:1:2"} {
		if server.ValidateListenTLS(a) == nil {
			t.Error("accepted", a)
		}
	}
}
