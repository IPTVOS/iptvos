package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// EnvFD names the descriptor of the handover socket in the new process.
const EnvFD = "IPTV_AGENT_HANDOVER"

// Hello is the new process's first frame: it loaded its configuration and
// can take over.
type Hello struct {
	Proto   int    `json:"proto"`
	Version string `json:"version"`
	PID     int    `json:"pid"`
	// Caps names what the new process can take over beyond the protocol's
	// version (absent from an older one): the old process hands over nothing
	// that the new one does not name.
	Caps []string `json:"caps,omitempty"`
}

// Can tells whether the new process named capability c.
func (h Hello) Can(c string) bool { return slices.Contains(h.Caps, c) }

// Listener is a listening socket handed over.
type Listener struct {
	Name string   `json:"name"`
	Addr string   `json:"addr"` // the address the old process was configured with
	File *os.File `json:"-"`
}

// HandedConn is an open connection handed over with what the receiver
// needs to continue it.
type HandedConn struct {
	Meta json.RawMessage
	File *os.File
}

// Handoff is everything the old process gives the new one.
type Handoff struct {
	Listeners []Listener
	Conns     []HandedConn
	State     json.RawMessage
}

// Close closes every descriptor of the handoff.
func (h *Handoff) Close() {
	if h == nil {
		return
	}
	for _, l := range h.Listeners {
		l.File.Close()
	}
	for _, c := range h.Conns {
		c.File.Close()
	}
}

// Listener returns the handed listener name (nil when there is none).
func (h *Handoff) Listener(name string) *Listener {
	if h == nil {
		return nil
	}
	for i := range h.Listeners {
		if h.Listeners[i].Name == name {
			return &h.Listeners[i]
		}
	}
	return nil
}

type frame struct {
	Type      string            `json:"type"` // hello, listeners, conns, state, done, ready, abort
	Hello     *Hello            `json:"hello,omitempty"`
	Listeners []Listener        `json:"listeners,omitempty"`
	Metas     []json.RawMessage `json:"metas,omitempty"`
	State     json.RawMessage   `json:"state,omitempty"`
	Err       string            `json:"err,omitempty"`
}

// Options of Run.
type Options struct {
	Binary string   // the new program
	Args   []string // its arguments (without the program name)
	Env    []string // its environment (default: this process's)
	// PrepareTimeout: the new process must say hello this soon (default 30 s);
	// ReadyTimeout: then ready this soon after the handoff (default 20 s).
	PrepareTimeout time.Duration
	ReadyTimeout   time.Duration
	Stdout, Stderr io.Writer // default: this process's
	Log            *slog.Logger
}

// Result describes the new process.
type Result struct {
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

// ErrRolledBack reports a new process that failed after the old one had
// committed; rollback ran and the old process serves again.
var ErrRolledBack = errors.New("upgrade: new process failed after the handoff; rolled back")

// Run starts the new process and hands over to it.
//
// check may refuse the new process after its hello (nothing has changed
// yet). commit freezes the old process and returns what it hands over; on
// success Run closes the handoff's descriptors and the caller exits. When
// the new process fails after commit it is killed and rollback gets the
// handoff (descriptors still open) to resume serving; Run then returns an
// error wrapping ErrRolledBack.
func Run(ctx context.Context, o Options, check func(Hello) error, commit func() (*Handoff, error), rollback func(*Handoff)) (Result, error) {
	if o.PrepareTimeout <= 0 {
		o.PrepareTimeout = 30 * time.Second
	}
	if o.ReadyTimeout <= 0 {
		o.ReadyTimeout = 20 * time.Second
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Env == nil {
		o.Env = os.Environ()
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	mine, theirs, err := Pair()
	if err != nil {
		return Result{}, err
	}
	conn, err := FileConn(mine)
	if err != nil {
		theirs.Close()
		return Result{}, err
	}
	defer conn.Close()
	cmd := exec.Command(o.Binary, o.Args...)
	cmd.Env = append(append([]string(nil), o.Env...), EnvFD+"=3")
	cmd.ExtraFiles = []*os.File{theirs}
	cmd.Stdout, cmd.Stderr = o.Stdout, o.Stderr
	err = cmd.Start()
	theirs.Close()
	if err != nil {
		return Result{}, fmt.Errorf("upgrade: start %s: %w", o.Binary, err)
	}
	// The new process is waited for only when it failed. When it took over it is
	// the service's main process and this one may stay for a while: if it dies
	// then, this one must not take its exit status: this one ends too, and
	// the service manager gets the status. Its socket tells when it exits.
	kill := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	// One ordered stream of what the new process sent, ending with the read
	// error: a frame sent just before the process closed the socket or
	// exited (ready, then exit) is always seen before the end of the stream.
	type msg struct {
		f   frame
		err error
	}
	in := make(chan msg, 4)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			var f frame
			files, err := conn.Recv(&f)
			for _, x := range files { // the new process sends no descriptors
				x.Close()
			}
			select {
			case in <- msg{f, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	wait := func(want string, d time.Duration) (frame, error) {
		t := time.NewTimer(d)
		defer t.Stop()
		got := func(m msg) (frame, error) {
			f := m.f
			switch {
			case errors.Is(m.err, io.EOF), errors.Is(m.err, syscall.ECONNRESET):
				return frame{}, errors.New("upgrade: new process exited")
			case m.err != nil:
				return frame{}, fmt.Errorf("upgrade: new process: %w", m.err)
			case f.Type == "abort":
				return f, fmt.Errorf("upgrade: new process gave up: %s", f.Err)
			case f.Type != want:
				return f, fmt.Errorf("upgrade: new process sent %q, want %q", f.Type, want)
			}
			return f, nil
		}
		select {
		case m := <-in:
			return got(m)
		case <-t.C:
			return frame{}, fmt.Errorf("upgrade: new process not %s within %s", want, d)
		case <-ctx.Done():
			return frame{}, ctx.Err()
		}
	}
	hf, err := wait("hello", o.PrepareTimeout)
	if err == nil && (hf.Hello == nil || hf.Hello.Proto < 1) {
		err = errors.New("upgrade: new process sent no hello")
	}
	if err == nil && check != nil {
		err = check(*hf.Hello)
	}
	if err != nil {
		kill()
		return Result{}, err
	}
	res := Result{PID: cmd.Process.Pid, Version: hf.Hello.Version}
	o.Log.Info("upgrade: new process prepared; handing over", "pid", res.PID, "version", res.Version)

	h, err := commit()
	if err != nil {
		kill()
		if h != nil {
			rollback(h)
		}
		return Result{}, fmt.Errorf("upgrade: commit: %w (%w)", err, ErrRolledBack)
	}
	if err := send(conn, h); err != nil {
		kill()
		rollback(h)
		return Result{}, fmt.Errorf("upgrade: sending the handoff: %w (%w)", err, ErrRolledBack)
	}
	if _, err := wait("ready", o.ReadyTimeout); err != nil {
		kill()
		rollback(h)
		return Result{}, fmt.Errorf("%w (%w)", err, ErrRolledBack)
	}
	h.Close()
	return res, nil
}

func send(c *Conn, h *Handoff) error {
	if len(h.Listeners) > MaxFDs {
		return errors.New("upgrade: too many listeners")
	}
	files := make([]*os.File, len(h.Listeners))
	for i, l := range h.Listeners {
		files[i] = l.File
	}
	if err := c.Send(frame{Type: "listeners", Listeners: h.Listeners}, files); err != nil {
		return err
	}
	for i := 0; i < len(h.Conns); i += MaxFDs {
		part := h.Conns[i:min(i+MaxFDs, len(h.Conns))]
		metas := make([]json.RawMessage, len(part))
		files := make([]*os.File, len(part))
		for j, hc := range part {
			metas[j], files[j] = hc.Meta, hc.File
		}
		if err := c.Send(frame{Type: "conns", Metas: metas}, files); err != nil {
			return err
		}
	}
	if err := c.Send(frame{Type: "state", State: h.State}, nil); err != nil {
		return err
	}
	return c.Send(frame{Type: "done"}, nil)
}

// Child is the new process's end of the handover.
type Child struct{ c *Conn }

// FromEnv returns the handover socket when this process was started by
// Run, nil otherwise. The variable is removed so later child processes do
// not see it.
func FromEnv() (*Child, error) {
	v := os.Getenv(EnvFD)
	if v == "" {
		return nil, nil
	}
	os.Unsetenv(EnvFD)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("upgrade: bad %s=%q", EnvFD, v)
	}
	c, err := FileConn(os.NewFile(uintptr(fd), "handover"))
	if err != nil {
		return nil, err
	}
	return &Child{c: c}, nil
}

// Hello tells the old process that this one is prepared.
// caps are the capabilities it has (Hello.Caps).
func (c *Child) Hello(version string, caps ...string) error {
	return c.c.Send(frame{Type: "hello", Hello: &Hello{Proto: Proto, Version: version, PID: os.Getpid(), Caps: caps}}, nil)
}

// Receive reads the handoff; the caller owns its descriptors.
func (c *Child) Receive(timeout time.Duration) (*Handoff, error) {
	if timeout > 0 {
		_ = c.c.c.SetReadDeadline(time.Now().Add(timeout))
		defer c.c.c.SetReadDeadline(time.Time{})
	}
	h := &Handoff{}
	for {
		var f frame
		files, err := c.c.Recv(&f)
		if err != nil {
			h.Close()
			for _, x := range files {
				x.Close()
			}
			return nil, err
		}
		switch f.Type {
		case "listeners":
			if len(files) != len(f.Listeners) {
				h.Close()
				return nil, errors.New("upgrade: listener descriptors do not match")
			}
			for i := range f.Listeners {
				f.Listeners[i].File = files[i]
			}
			h.Listeners = append(h.Listeners, f.Listeners...)
		case "conns":
			if len(files) != len(f.Metas) {
				for _, x := range files {
					x.Close()
				}
				h.Close()
				return nil, errors.New("upgrade: connection descriptors do not match")
			}
			for i := range files {
				h.Conns = append(h.Conns, HandedConn{Meta: f.Metas[i], File: files[i]})
			}
		case "state":
			h.State = f.State
		case "done":
			return h, nil
		default: // a newer old process: frames this one does not know are skipped
			for _, x := range files {
				x.Close()
			}
		}
	}
}

// Ready tells the old process that this one serves now; the socket is
// closed.
func (c *Child) Ready() error {
	err := c.c.Send(frame{Type: "ready"}, nil)
	c.c.Close()
	return err
}

// Abort tells the old process that this one gives up (it rolls back).
func (c *Child) Abort(reason error) {
	_ = c.c.Send(frame{Type: "abort", Err: reason.Error()}, nil)
	c.c.Close()
}
