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
}

// Controller runs the start/stop state machine of §9.1 around Start/Stop.
type Controller struct {
	Config      Config
	StopTimeout time.Duration
	// OnChange is called after every state change (from any goroutine).
	OnChange func(Snapshot)

	mu     sync.Mutex
	state  State
	closed bool
	err    error
	srv    *Server
	cancel context.CancelFunc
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
	s := Snapshot{State: c.state, DBClosed: c.closed, Err: c.err}
	if c.srv != nil && c.state == Running {
		s.Addrs = c.srv.Addrs()
	}
	return s
}

func (c *Controller) set(st State, closed bool, err error) {
	c.state, c.closed, c.err = st, closed, err
	s := c.snap()
	if c.OnChange != nil {
		go c.OnChange(s)
	}
}

// CanStart, CanStop and CanBackup tell which menu items are enabled.
func (s Snapshot) CanStart() bool  { return s.State == Stopped || (s.State == Failed && s.DBClosed) }
func (s Snapshot) CanStop() bool   { return s.State == Running || (s.State == Failed && !s.DBClosed) }
func (s Snapshot) CanBackup() bool { return s.State == Running }

// ErrBusy means the operation is not allowed in the current state.
var ErrBusy = errors.New("not allowed in the current state")

// Start opens the database and starts listening. A quit during start
// cancels it, rolling back a schema migration.
func (c *Controller) Start() error {
	c.mu.Lock()
	if !c.snap().CanStart() {
		c.mu.Unlock()
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.set(Starting, true, nil)
	c.mu.Unlock()
	srv, err := Start(ctx, c.Config)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel = nil
	cancel()
	if err != nil {
		c.set(Failed, true, err)
		return err
	}
	c.srv = srv
	c.set(Running, false, nil)
	return nil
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
	c.mu.Lock()
	defer c.mu.Unlock()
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

// Backup runs a backup now.
func (c *Controller) Backup() (string, error) {
	c.mu.Lock()
	srv := c.srv
	ok := c.snap().CanBackup()
	c.mu.Unlock()
	if !ok || srv == nil {
		return "", ErrBusy
	}
	return srv.Backup(context.Background())
}

// Quit cancels a start in progress, stops a running server and waits until
// the database is closed.
func (c *Controller) Quit() {
	c.mu.Lock()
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
