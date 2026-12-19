//go:build !windows

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"tque/internal/fsutil"
	"tque/internal/server"
	"tque/internal/serverdir"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run starts the server in the foreground, or performs one option against the
// running server (§9.3).
func run(args []string, in io.Reader, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("tque-server", flag.ContinueOnError)
	fs.SetOutput(errOut)
	actions := []struct {
		name, help string
		f          func(dir string, in io.Reader, out io.Writer) error
	}{
		{"status", "動作中のサーバーの状態と待受アドレスを表示（稼働中以外は終了コード1）", showStatus},
		{"restart", "動作中のサーバーを停止し、設定を読み直して開始", func(dir string, _ io.Reader, out io.Writer) error { return show(dir, "restart", out) }},
		{"backup", "動作中のサーバーのDBを今すぐバックアップ", func(dir string, _ io.Reader, out io.Writer) error { return show(dir, "backup", out) }},
		{"quit", "動作中のサーバーを終了し、終了を待つ", func(dir string, _ io.Reader, _ io.Writer) error { return quitRunning(dir, quitWait) }},
		{"show-connection", "クライアントの設定に写すトークンとフィンガープリントを表示", showConnection},
		{"renew-token", "確認後にトークンを再発行（古いトークンは直ちに無効）", renewToken},
	}
	set := make([]*bool, len(actions))
	for i, a := range actions {
		set[i] = fs.Bool(a.name, false, a.help)
	}
	showVersion := fs.Bool("version", false, "版番号を表示")
	fs.Usage = func() {
		fmt.Fprintln(errOut, "使い方: tque-server [オプション]\nオプションなしでサーバーを起動します。オプションは1つだけ指定できます。")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if fs.NArg() > 0 || fs.NFlag() > 1 {
		fs.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(errOut, "tque-server:", err)
		return 1
	}
	if *showVersion {
		fmt.Fprintln(out, "tque-server version", strings.TrimSpace(version))
		return 0
	}
	dir, err := serverdir.Dir()
	if err != nil {
		return fail(err)
	}
	for i, a := range actions {
		if *set[i] {
			if err := a.f(dir, in, out); err != nil {
				return fail(err)
			}
			return 0
		}
	}
	if err := serve(dir, errOut); err != nil {
		return fail(err)
	}
	return 0
}

// daemon is the running server process.
type daemon struct {
	ctl  *server.Controller
	logf func(string, ...any)

	op       sync.Mutex // one start or restart at a time
	quitOnce sync.Once
	quitting chan struct{} // closed when a quit is requested
	done     chan struct{} // closed when the database is closed after a quit
}

// serve runs the server until a signal or --quit. A failed first start ends
// the process, so that the service manager sees it.
func serve(dir string, errOut io.Writer) error {
	if err := checkVersion(); err != nil {
		return err
	}
	// Everything the server writes is for this user only.
	syscall.Umask(0o077)
	if err := fsutil.MakePrivate(dir); err != nil {
		return err
	}
	lock, err := acquireLock(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	log, err := openLog(dir)
	if err != nil {
		return err
	}
	defer log.Close()
	logf := func(format string, args ...any) {
		log.Printf(format, args...)
		fmt.Fprintf(errOut, format+"\n", args...)
	}
	d := &daemon{logf: logf, quitting: make(chan struct{}), done: make(chan struct{})}
	d.ctl = server.NewController(server.Config{})
	d.ctl.Load = func() (server.Config, error) { return loadConfig(dir, logf) }

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	if !signal.Ignored(syscall.SIGHUP) { // keep nohup working
		signal.Notify(sigs, syscall.SIGHUP)
	}
	defer signal.Stop(sigs)
	go func() {
		select {
		case s := <-sigs:
			signal.Stop(sigs) // a second signal ends the process at once
			logf("quit requested by signal: %v", s)
			d.quit()
		case <-d.done:
		}
	}()

	ln, err := listenControl(dir)
	if err != nil {
		return fmt.Errorf("control socket: %w", err)
	}
	defer ln.Close()
	go d.serveControl(ln)

	if err := d.start(); err != nil {
		select {
		case <-d.quitting: // the quit cancelled the start
		default:
			log.Printf("start failed: %v", err)
			return err
		}
	}
	<-d.done
	logf("stopped")
	return nil
}

var errQuitting = errors.New("the server is quitting")

func (d *daemon) start() error {
	d.op.Lock()
	defer d.op.Unlock()
	return d.startLocked()
}

func (d *daemon) startLocked() error {
	select {
	case <-d.quitting:
		return errQuitting
	default:
		return d.ctl.Start()
	}
}

// restart stops and starts with the configuration reread. A configuration
// error is reported before stopping, so the server keeps running. After a
// failed start the process stays, and restart can be repeated.
func (d *daemon) restart() error {
	d.op.Lock()
	defer d.op.Unlock()
	if _, err := d.ctl.Load(); err != nil {
		return err
	}
	if d.ctl.Snapshot().CanStop() {
		if _, err := d.ctl.Stop(); err != nil {
			return err
		}
	}
	return d.startLocked()
}

// quit stops the server, cancelling a start or migration in progress.
func (d *daemon) quit() {
	d.quitOnce.Do(func() {
		close(d.quitting)
		d.ctl.Quit()
		// A start that passed the quitting check may have begun since.
		d.op.Lock()
		defer d.op.Unlock()
		d.ctl.Quit()
		close(d.done)
	})
}

func (d *daemon) status() string {
	s := d.ctl.Snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "状態: %s\n", s.State.Label())
	if len(s.Addrs) > 0 {
		fmt.Fprintf(&b, "待受: %s\n", strings.Join(s.Addrs, ", "))
	}
	if s.State == server.Failed && !s.DBClosed {
		b.WriteString("DBは開いたままです。置き換えないでください\n")
	}
	if s.Err != nil {
		fmt.Fprintf(&b, "エラー: %v\n", s.Err)
	}
	if s.BackupErr != nil {
		fmt.Fprintf(&b, "バックアップ失敗: %v\n", s.BackupErr)
	}
	fmt.Fprintf(&b, "バージョン: %s", strings.TrimSpace(version))
	return b.String()
}

func show(dir, cmd string, out io.Writer) error {
	text, err := request(dir, cmd)
	if err == nil {
		fmt.Fprintln(out, text)
	}
	return err
}

func showStatus(dir string, _ io.Reader, out io.Writer) error {
	text, err := request(dir, "status")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, text)
	if !strings.HasPrefix(text, "状態: "+server.Running.Label()+"\n") {
		return errors.New("the server is not accepting requests")
	}
	return nil
}

func loadIdentity(dir string) (serverdir.Identity, error) {
	id, err := serverdir.Load(dir)
	if err != nil {
		return id, fmt.Errorf("接続情報がありません。サーバーを一度起動してください: %w", err)
	}
	return id, nil
}

func printConnection(dir string, id serverdir.Identity, out io.Writer) {
	var addrs []string
	if text, err := request(dir, "addrs"); err == nil { // absent when not running
		addrs = strings.Fields(text)
	}
	fmt.Fprintln(out, connectionText(id, addrs))
}

func showConnection(dir string, _ io.Reader, out io.Writer) error {
	id, err := loadIdentity(dir)
	if err == nil {
		printConnection(dir, id, out)
	}
	return err
}

func renewToken(dir string, in io.Reader, out io.Writer) error {
	id, err := loadIdentity(dir)
	if err != nil {
		return err
	}
	fmt.Fprint(out, "トークンを再発行します。古いトークンは直ちに使えなくなり、すべてのクライアントの設定を書き直す必要があります。続けますか [y/N]: ")
	answer, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return errors.New("取り消しました")
	}
	if id.Token, err = serverdir.RenewToken(dir); err != nil {
		return err
	}
	fmt.Fprintln(out, "トークンを再発行しました。")
	printConnection(dir, id, out)
	return nil
}

func lockPath(dir string) string   { return filepath.Join(dir, "server.lock") }
func socketPath(dir string) string { return filepath.Join(dir, "server.sock") }
