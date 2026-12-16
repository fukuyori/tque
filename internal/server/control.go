package server

import (
	"context"
	"errors"
	"sync"
	"time"
)

// State is the tray-visible server state (§9.1).
type State int

const (
	Stopped State = iota
	Starting
	Running
	Stopping
	Failed
)

// Label is the Japanese name shown in the tray.
func (s State) Label() string {
	return [...]string{"停止済み", "開始中", "稼働中", "停止中", "失敗"}[s]
}

// Snapshot is the controller state at one moment.
type Snapshot struct {
	State State
	// DBClosed reports that the database file is closed and may be replaced.
	DBClosed bool
	Err      error
	Addrs    []string
	// BackupErr is the result of the latest backup; nil after a success.
	BackupErr error
}

// Controller runs the start/stop state machine of §9.1 around Start/Stop.
type Controller struct {
	Config Config
	// Load, when set, rereads the configuration at every start, so that a
	// stop and start applies edited settings.
	Load        func() (Config, error)
	StopTimeout time.Duration
	// OnChange is called after every state change (from any goroutine).
	OnChange func(Snapshot)

	mu        sync.Mutex
	state     State
	closed    bool
	err       error
	backupErr error
	srv       *Server
	cancel    context.CancelFunc
	// quitting is set by Quit and never cleared: no start may follow a quit
	// (a restart that stopped just before the quit must not start again).
	quitting bool
}

// NewController returns a stopped controller.
func NewController(cfg Config) *Controller {
	return &Controller{Config: cfg, StopTimeout: StopTimeout, closed: true}
}

// Snapshot returns the current state.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snap()
}

func (c *Controller) snap() Snapshot {
	s := Snapshot{State: c.state, DBClosed: c.closed, Err: c.err, BackupErr: c.backupErr}
	if c.srv != nil && c.state == Running {
		s.Addrs = c.srv.Addrs()
	}
	return s
}

func (c *Controller) set(st State, closed bool, err error) {
	c.state, c.closed, c.err = st, closed, err
	c.notify()
}

func (c *Controller) notify() {
	s := c.snap()
	if c.OnChange != nil {
		go c.OnChange(s)
	}
}

// CanStart, CanStop and CanBackup tell which menu items are enabled.
func (s Snapshot) CanStart() bool  { return s.State == Stopped || (s.State == Failed && s.DBClosed) }
func (s Snapshot) CanStop() bool   { return s.State == Running || (s.State == Failed && !s.DBClosed) }
func (s Snapshot) CanBackup() bool { return s.State == Running }

// CanRestart tells whether 再起動 is enabled: only while running.
func (s Snapshot) CanRestart() bool { return s.State == Running }

// ErrBusy means the operation is not allowed in the current state.
var ErrBusy = errors.New("not allowed in the current state")

// Start opens the database and starts listening. A quit during start
// cancels it, rolling back a schema migration.
func (c *Controller) Start() error {
	c.mu.Lock()
	if c.quitting || !c.snap().CanStart() {
		c.mu.Unlock()
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.set(Starting, true, nil)
	c.mu.Unlock()
	cfg := c.Config
	var err error
	if c.Load != nil {
		if cfg, err = c.Load(); err != nil {
			// A configuration error leaves the server stopped, so it can be
			// started again once the file is fixed.
			c.mu.Lock()
			defer c.mu.Unlock()
			c.cancel = nil
			cancel()
			c.set(Stopped, true, err)
			return err
		}
	}
	var srv *Server
	cfg.OnBackup = c.backupDone
	srv, err = Start(ctx, cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel = nil
	cancel()
	if err != nil {
		c.set(Failed, true, err)
		return err
	}
	c.Config = cfg
	c.srv = srv
	c.set(Running, false, nil)
	return nil
}

func (c *Controller) backupDone(_ string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.backupErr = err
	c.notify()
}

// Stop stops the server. After StopTimeout it reports Failed with the
// database still open, and moves to Stopped by itself once work finishes.
// The returned channel is closed when the database is closed.
func (c *Controller) Stop() (<-chan struct{}, error) {
	c.mu.Lock()
	if !c.snap().CanStop() || c.srv == nil {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	srv := c.srv
	c.set(Stopping, false, nil)
	c.mu.Unlock()
	closed, err := srv.Stop(c.StopTimeout)
	return c.finishStop(srv, closed, err)
}

// finishStop records the result of stopping srv. Every path checks that srv
// is still the current server: a retried stop can return after an earlier
// stop has finished and a new server has started.
func (c *Controller) finishStop(srv *Server, closed <-chan struct{}, err error) (<-chan struct{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.srv != srv {
		// A finished earlier stop already reported this server stopped,
		// and a new one may have started since; leave that one alone.
		return closed, nil
	}
	if err != nil {
		c.set(Failed, false, err)
		go func() {
			<-closed
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.srv == srv {
				c.srv = nil
				c.set(Stopped, true, nil)
			}
		}()
		return closed, err
	}
	c.srv = nil
	c.set(Stopped, true, nil)
	return closed, nil
}

// Restart stops the server and starts it again, rereading the
// configuration (Load). If the stop fails, the server is not started: the
// state stays Failed as after Stop.
func (c *Controller) Restart() error {
	if !c.Snapshot().CanRestart() {
		return ErrBusy
	}
	if _, err := c.Stop(); err != nil {
		return err
	}
	return c.Start()
}

// Backup runs a backup now.
func (c *Controller) Backup() (string, error) {
	c.mu.Lock()
	srv := c.srv
	ok := c.snap().CanBackup()
	c.mu.Unlock()
	if !ok || srv == nil {
		return "", ErrBusy
	}
	p, err := srv.Backup(context.Background())
	c.backupDone(p, err)
	return p, err
}

// Quit cancels a start in progress, stops a running server and waits until
// the database is closed.
func (c *Controller) Quit() {
	c.mu.Lock()
	c.quitting = true
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
	for {
		s := c.Snapshot()
		switch {
		case s.State == Starting || s.State == Stopping:
			time.Sleep(50 * time.Millisecond)
		case s.CanStop():
			if closed, err := c.Stop(); err != nil && closed != nil {
				<-closed
			}
		default:
			return
		}
	}
}
