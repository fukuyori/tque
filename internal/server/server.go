package server

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"tque/internal/backup"
	"tque/internal/fsutil"
	"tque/internal/serverdir"
	"tque/internal/serverstate"
	"tque/internal/sqlstore"
)

// DBFile is the database file name inside db_dir.
const DBFile = "tque.db"

// StopTimeout is how long Stop waits for work in progress (§9.1).
const StopTimeout = 30 * time.Second

// Config configures a server.
type Config struct {
	DBDir     string // database and backup/ folder
	StateDir  string // token, certificate, key, server-state.json
	Listen    string // loopback plain HTTP, e.g. 127.0.0.1:8765
	ListenTLS string // optional LAN TLS, e.g. 0.0.0.0:8766
	// Access limits the PCs that may connect to ListenTLS (allow/deny).
	Access  Access
	Version string
	Logf    func(format string, args ...any)
	Now     func() time.Time
	// BackupEvery is the interval of scheduled backups (default 24h).
	BackupEvery time.Duration
	// OnBackup is told the result of the start-up and scheduled backups, so
	// the tray can show a failure (§10.1).
	OnBackup func(path string, err error)
}

func (c Config) backupDone(path string, err error) {
	if err != nil {
		c.logf("backup failed: %v", err)
	} else {
		c.logf("backup %s", path)
	}
	if c.OnBackup != nil {
		c.OnBackup(path, err)
	}
}

func (c Config) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// ValidateListen rejects a plain listener that is not loopback (§8.1).
func ValidateListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen %q: %w", addr, err)
	}
	if err := validPort(port); err != nil {
		return fmt.Errorf("listen %q: %w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("listen %q: plain HTTP is only allowed on a loopback address; use listen_tls for the LAN", addr)
	}
	return nil
}

// ValidateListenTLS checks the form and port of listen_tls (any host), so
// that a wrong value is a configuration error rather than a failed start.
func ValidateListenTLS(addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(NormalizeTLS(addr))
	if err != nil {
		return fmt.Errorf("listen_tls %q: %w", addr, err)
	}
	// A host with a colon must be an IPv6 address (0.0.0.0:1:2 is not).
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return fmt.Errorf("listen_tls %q: %q is not an address", addr, host)
	}
	if err := validPort(port); err != nil {
		return fmt.Errorf("listen_tls %q: %w", addr, err)
	}
	return nil
}

// validPort accepts a decimal port 0-65535 (0 lets the system choose).
func validPort(port string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 || port != strconv.Itoa(n) {
		return fmt.Errorf("port %q is not a number from 0 to 65535", port)
	}
	return nil
}

// DefaultTLSPort is used when listen_tls has no port (§8.1).
const DefaultTLSPort = "8766"

// NormalizeTLS adds the default port when listen_tls has none.
func NormalizeTLS(addr string) string {
	if addr == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return net.JoinHostPort(addr, DefaultTLSPort)
	}
	return addr
}

// Server is a running server.
type Server struct {
	cfg      Config
	store    *sqlstore.Store
	core     *Core
	servers  []*http.Server
	addrs    []string
	stopBg   chan struct{}
	bg       sync.WaitGroup // scheduled jobs and backups
	mu       sync.Mutex
	stopping bool
	closed   chan struct{}
}

// Start opens the database (reconciling server-state.json before any
// migration, §10.3), binds the addresses, takes the start-up backup and starts
// serving.
func Start(ctx context.Context, cfg Config) (s *Server, err error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.BackupEvery == 0 {
		cfg.BackupEvery = 24 * time.Hour
	}
	if err := ValidateListen(cfg.Listen); err != nil {
		return nil, err
	}
	cfg.ListenTLS = NormalizeTLS(cfg.ListenTLS)
	id, err := serverdir.Ensure(cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("server folder: %w", err)
	}
	// A database folder the server creates is made private to this user. An
	// existing folder chosen in db_dir keeps its access rights; the backup
	// folder inside it is always private.
	if _, err := os.Stat(cfg.DBDir); errors.Is(err, os.ErrNotExist) {
		if err := fsutil.MakePrivate(cfg.DBDir); err != nil {
			return nil, fmt.Errorf("database folder: %w", err)
		}
	} else if err != nil {
		return nil, err
	}
	state, err := serverstate.Load(filepath.Join(cfg.StateDir, serverdir.StateFile))
	if err != nil {
		return nil, err
	}
	var epoch string
	reconcile := func(db *sql.DB) error {
		m, err := sqlstore.ReadIdentity(ctx, db)
		if err != nil {
			return err
		}
		first := state.Get().DBEpoch == ""
		e, maxUsed, changed, err := state.Reconcile(m)
		if err != nil {
			return fmt.Errorf("server-state.json: %w", err)
		}
		if first {
			cfg.logf("first start; epoch %s", e)
		} else if changed {
			cfg.logf("database differs from the last one seen (restored or recreated); new epoch %s, max used ID %d", e, maxUsed)
		}
		epoch = e
		return nil
	}
	backupDir := filepath.Join(cfg.DBDir, "backup")
	if err := fsutil.MakePrivate(backupDir); err != nil {
		return nil, fmt.Errorf("backup folder: %w", err)
	}
	st, err := sqlstore.Open(ctx, filepath.Join(cfg.DBDir, DBFile), sqlstore.OpenOptions{
		BeforeMigrate: func(db *sql.DB, from, to int) error {
			if err := reconcile(db); err != nil {
				return err
			}
			p, err := backup.PreMigration(ctx, db, backupDir, from, cfg.Now())
			if err != nil {
				return fmt.Errorf("backup before migration failed; not migrating: %w", err)
			}
			cfg.logf("migrating schema %d to %d; backup %s", from, to, p)
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			st.Close()
		}
	}()
	if epoch == "" {
		if err := reconcile(st.DB()); err != nil {
			return nil, err
		}
	}
	core := NewCore(st, state, epoch)
	core.Now = cfg.Now
	if err := core.Purge(ctx); err != nil {
		return nil, err
	}
	s = &Server{cfg: cfg, store: st, core: core, stopBg: make(chan struct{})}
	h := &Handler{Core: core, Version: cfg.Version, Token: tokenReader(cfg.StateDir)}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, err
	}
	listeners := []net.Listener{ln}
	if cfg.ListenTLS != "" {
		tln, err := net.Listen("tcp", cfg.ListenTLS)
		if err != nil {
			ln.Close()
			return nil, err
		}
		tln = limitListener{Listener: tln, access: cfg.Access, logf: cfg.logf}
		listeners = append(listeners, tls.NewListener(tln, &tls.Config{Certificates: []tls.Certificate{id.Cert}, MinVersion: tls.VersionTLS12}))
	}
	// Back up only once the addresses are ours: a service manager retrying a
	// start that fails on a used port must not push out older generations.
	cfg.backupDone(s.Backup(ctx))
	for _, l := range listeners {
		hs := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
		s.servers = append(s.servers, hs)
		s.addrs = append(s.addrs, l.Addr().String())
		go func(l net.Listener) {
			if err := hs.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				cfg.logf("serve %s: %v", l.Addr(), err)
			}
		}(l)
	}
	s.bg.Add(1)
	go s.schedule()
	cfg.logf("listening on %v", s.addrs)
	return s, nil
}

func tokenReader(dir string) func() (string, error) {
	var mu sync.Mutex
	var cached string
	var stamp time.Time
	return func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		fi, err := os.Stat(filepath.Join(dir, serverdir.TokenFile))
		if err != nil {
			return "", err
		}
		if cached == "" || !fi.ModTime().Equal(stamp) {
			t, err := serverdir.ReadToken(dir)
			if err != nil {
				return "", err
			}
			cached, stamp = t, fi.ModTime()
		}
		return cached, nil
	}
}

func (s *Server) schedule() {
	defer s.bg.Done()
	t := time.NewTicker(s.cfg.BackupEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stopBg:
			return
		case <-t.C:
			ctx := context.Background()
			s.cfg.backupDone(s.runBackup(ctx))
			if err := s.core.Purge(ctx); err != nil {
				s.cfg.logf("purge failed: %v", err)
			}
		}
	}
}

// Addrs lists the listening addresses.
func (s *Server) Addrs() []string { return s.addrs }

// Core exposes the core (tests, tray status).
func (s *Server) Core() *Core { return s.core }

// Backup runs a backup now ("今すぐバックアップ").
func (s *Server) Backup(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return "", errStopped
	}
	s.bg.Add(1)
	s.mu.Unlock()
	defer s.bg.Done()
	return backup.Run(ctx, s.store.DB(), filepath.Join(s.cfg.DBDir, "backup"), s.cfg.Now())
}

func (s *Server) runBackup(ctx context.Context) (string, error) {
	return backup.Run(ctx, s.store.DB(), filepath.Join(s.cfg.DBDir, "backup"), s.cfg.Now())
}

// ErrStopTimeout means work was still running after StopTimeout; the
// database is still open and must not be replaced yet.
var ErrStopTimeout = errors.New("work still in progress after the stop timeout")

// Stop stops accepting requests, waits up to timeout for requests, imports,
// backups and scheduled jobs, then closes the database (§9.1). On timeout it
// returns ErrStopTimeout and keeps waiting in the background; closed is
// closed once the database has been closed.
func (s *Server) Stop(timeout time.Duration) (closed <-chan struct{}, err error) {
	s.mu.Lock()
	first := !s.stopping
	s.stopping = true
	if first {
		s.closed = make(chan struct{})
	}
	done := s.closed
	s.mu.Unlock()
	if first {
		close(s.stopBg)
		go s.shutdown(done)
	}
	select {
	case <-done:
		return done, nil
	case <-time.After(timeout):
		return done, ErrStopTimeout
	}
}

func (s *Server) shutdown(done chan struct{}) {
	func() {
		var wg sync.WaitGroup
		for _, hs := range s.servers {
			wg.Add(1)
			go func(hs *http.Server) {
				defer wg.Done()
				hs.Shutdown(context.Background()) // waits for active handlers
			}(hs)
		}
		wg.Wait()
		s.bg.Wait()
		if err := s.store.Close(); err != nil {
			s.cfg.logf("close database: %v", err)
		}
	}()
	close(done)
}
