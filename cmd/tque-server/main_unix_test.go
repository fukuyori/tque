//go:build !windows

package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tque/internal/backup"
	"tque/internal/serverdir"
)

// testHome gives the server a private home. It is in /tmp because a socket
// path is limited to about 100 bytes and the macOS TMPDIR is long.
func testHome(t *testing.T, conf string) string {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "tq")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	old := version
	version = "1.2.3"
	t.Cleanup(func() { version = old })
	writeConf(t, home, conf)
	return home
}

func writeConf(t *testing.T, home, conf string) {
	t.Helper()
	dir := filepath.Join(home, ".tque")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
}

func cli(in string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(in), &out, &errOut)
	return code, out.String(), errOut.String()
}

func startServer(t *testing.T) <-chan int {
	t.Helper()
	exit := make(chan int, 1)
	var errOut bytes.Buffer // read only after the server has exited
	go func() { exit <- run(nil, nil, io.Discard, &errOut) }()
	t.Cleanup(func() { cli("", "--quit") })
	for range 100 {
		if code, _, _ := cli("", "--status"); code == 0 {
			return exit
		}
		select {
		case code := <-exit:
			t.Fatalf("the server exited with %d:\n%s", code, errOut.String())
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatal("the server did not start")
	return nil
}

func TestOptionsWithoutServer(t *testing.T) {
	testHome(t, `{}`)
	if code, _, e := cli("", "--quit"); code != 0 {
		t.Fatal("--quit of a stopped server must succeed", code, e)
	}
	for _, opt := range []string{"--status", "--restart", "--backup", "--show-connection", "--renew-token"} {
		if code, _, _ := cli("y\n", opt); code != 1 {
			t.Fatal(opt, code)
		}
	}
	for _, args := range [][]string{{"--status", "--quit"}, {"stop"}, {"--nope"}} {
		if code, _, _ := cli("", args...); code != 2 {
			t.Fatal(args, code)
		}
	}
	if code, out, _ := cli("", "--version"); code != 0 || !strings.Contains(out, "1.2.3") {
		t.Fatal(code, out)
	}
}

func TestServerLifecycle(t *testing.T) {
	home := testHome(t, `{"listen":"127.0.0.1:0"}`)
	exit := startServer(t)
	dir, _ := serverdir.Dir()
	dbDir, _ := serverdir.DefaultDBDir()
	if !strings.HasPrefix(dir, home) || strings.Contains(strings.ToLower(dir), "cache") {
		t.Fatal(dir)
	}
	for _, p := range []string{dir, dbDir, filepath.Join(dbDir, "backup")} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatal(p, st, err)
		}
	}
	if st, err := os.Stat(filepath.Join(dbDir, "tque.db")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal(st, err)
	}
	if code, _, e := cli(""); code != 1 || !strings.Contains(e, "already running") {
		t.Fatal("a second server must be refused", code, e)
	}
	if code, out, e := cli("", "--backup"); code != 0 || !strings.Contains(out, "tque-") {
		t.Fatal(code, out, e)
	}
	if gens, _ := backup.Generations(filepath.Join(dbDir, "backup")); len(gens) != 2 {
		t.Fatal(gens)
	}

	tok, _ := serverdir.ReadToken(dir)
	if code, out, _ := cli("", "--show-connection"); code != 0 || !strings.Contains(out, tok) || !strings.Contains(out, "待受: 127.0.0.1:") {
		t.Fatal(code, out)
	}
	if code, _, _ := cli("\n", "--renew-token"); code != 1 {
		t.Fatal("renewed without confirmation")
	}
	if now, _ := serverdir.ReadToken(dir); now != tok {
		t.Fatal("token changed without confirmation")
	}
	code, out, _ := cli("y\n", "--renew-token")
	if now, _ := serverdir.ReadToken(dir); code != 0 || now == tok || !strings.Contains(out, now) {
		t.Fatal(code, out)
	}

	// A configuration error leaves the server running.
	writeConf(t, home, `{"listen":`)
	if code, _, _ := cli("", "--restart"); code != 1 {
		t.Fatal(code)
	}
	if code, out, _ := cli("", "--status"); code != 0 {
		t.Fatal(out)
	}
	// restart applies the edited configuration.
	writeConf(t, home, `{"listen":"127.0.0.1:0","listen_tls":"127.0.0.1:0"}`)
	if code, out, e := cli("", "--restart"); code != 0 || strings.Count(out, "127.0.0.1:") != 2 {
		t.Fatal(code, out, e)
	}
	if code, _, e := cli("", "--quit"); code != 0 {
		t.Fatal(code, e)
	}
	if code := <-exit; code != 0 {
		t.Fatal("exit code after --quit", code)
	}
}

// A start that fails on a used port ends the process and makes no backup, so
// that retries by a service manager do not push out older generations. After
// a failed restart the process stays and can be restarted again.
func TestUsedPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	used := `{"listen":"` + ln.Addr().String() + `"}`
	home := testHome(t, used)
	if code, _, _ := cli(""); code != 1 {
		t.Fatal(code)
	}
	dbDir, _ := serverdir.DefaultDBDir()
	if gens, _ := backup.Generations(filepath.Join(dbDir, "backup")); len(gens) != 0 {
		t.Fatal("backup made by a failed start", gens)
	}

	writeConf(t, home, `{"listen":"127.0.0.1:0"}`)
	startServer(t)
	writeConf(t, home, used)
	if code, _, _ := cli("", "--restart"); code != 1 {
		t.Fatal(code)
	}
	if code, out, _ := cli("", "--status"); code != 1 || !strings.Contains(out, "失敗") {
		t.Fatal(code, out)
	}
	writeConf(t, home, `{"listen":"127.0.0.1:0"}`)
	if code, _, e := cli("", "--restart"); code != 0 {
		t.Fatal(code, e)
	}
}

func TestLongSocketPath(t *testing.T) {
	home := testHome(t, `{"listen":"127.0.0.1:0"}`)
	t.Setenv("HOME", filepath.Join(home, strings.Repeat("x", 100)))
	if code, _, e := cli(""); code != 1 || !strings.Contains(e, "too long") {
		t.Fatal(code, e)
	}
}
