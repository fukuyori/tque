//go:build !windows

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var (
	errRunning    = errors.New("another tque server of this user is already running")
	errNotRunning = errors.New("the tque server is not running")
)

// tryLock takes the single-instance lock (R8). The kernel releases it when
// the process ends, however it ends; the file itself stays.
func tryLock(f *os.File) (bool, error) {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, unix.EINTR):
			return false, err
		}
	}
}

func acquireLock(dir string) (*os.File, error) {
	f, err := os.OpenFile(lockPath(dir), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	// isRunning holds the lock for an instant; do not mistake it for a server.
	for range 10 {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if ok {
			return f, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.Close()
	return nil, errRunning
}

func isRunning(dir string) (bool, error) {
	f, err := os.OpenFile(lockPath(dir), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	ok, err := tryLock(f)
	return !ok, err
}

// listenControl opens the control socket. The caller holds the lock, so a
// socket left by a killed server can be removed. Access is limited by the
// server folder, which only this user can enter.
func listenControl(dir string) (net.Listener, error) {
	p := socketPath(dir)
	// The system reports only "invalid argument" for a path that is too long.
	if limit := len(unix.RawSockaddrUnix{}.Path) - 1; len(p) > limit {
		return nil, fmt.Errorf("%s: the path is longer than %d bytes; the home folder's path is too long", p, limit)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", p)
}

// The protocol is one command line, answered by "ok" or "error", a newline
// and a text up to the end of the stream.
func (d *daemon) serveControl(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go d.handleControl(c)
	}
}

func (d *daemon) handleControl(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, 64)).ReadString('\n')
	if err != nil {
		return
	}
	var text string
	switch cmd := strings.TrimSpace(line); cmd {
	case "status":
		text = d.status()
	case "addrs":
		text = strings.Join(d.ctl.Snapshot().Addrs, " ")
	case "restart":
		d.logf("restart requested")
		if err = d.restart(); err == nil {
			text = d.status()
		}
	case "backup":
		if text, err = d.ctl.Backup(); err == nil {
			d.logf("backup %s", text)
		}
	case "quit":
		d.logf("quit requested by --quit")
		go d.quit() // answer first; the client then waits for the lock
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		d.logf("%s failed: %v", strings.TrimSpace(line), err)
		fmt.Fprintf(c, "error\n%v", err)
		return
	}
	fmt.Fprintf(c, "ok\n%s", text)
}

// request sends one command to the running server and returns its answer.
func request(dir, cmd string) (string, error) {
	var c net.Conn
	for i := 0; ; i++ {
		running, err := isRunning(dir)
		if err != nil {
			return "", err
		}
		if !running {
			return "", errNotRunning
		}
		if c, err = net.Dial("unix", socketPath(dir)); err == nil {
			break
		}
		if i == 20 { // a starting server opens the socket within moments
			return "", fmt.Errorf("cannot reach the tque server: %w", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer c.Close()
	if _, err := fmt.Fprintln(c, cmd); err != nil {
		return "", err
	}
	b, err := io.ReadAll(c)
	if err != nil {
		return "", err
	}
	head, text, _ := strings.Cut(string(b), "\n")
	switch head {
	case "ok":
		return text, nil
	case "error":
		return "", errors.New(text)
	}
	return "", errors.New("the tque server quit before answering")
}

// quitRunning asks the running server to quit and waits until its process
// has released the lock. A server that is not running is a success.
func quitRunning(dir string, wait time.Duration) error {
	if _, err := request(dir, "quit"); errors.Is(err, errNotRunning) {
		return nil
	} else if err != nil {
		return err
	}
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		running, err := isRunning(dir)
		if err != nil {
			return err
		}
		if !running {
			return nil
		}
	}
	return errors.New("the tque server did not exit in time")
}
