package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// File names in a worker's directory.
const (
	ctlName   = "ctl.sock"
	pidName   = "pid"
	crashName = "crash"
	logName   = "log"
)

// redactErr keeps only scheme and host of the URLs in err for the log: a
// provider's login often sits in the path or query (an account of the
// provider pool, #119, too).
func redactErr(err error) string {
	if err == nil {
		return ""
	}
	return logsafe.URLs(err.Error())
}

// SpecHash identifies a source's settings (URL and headers).
func SpecHash(s source.Spec) string {
	b, _ := json.Marshal(s) // map keys come out sorted
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// validID is 16 lower-case hex digits; it becomes a file name.
func validID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Server is the worker process's side: it runs the sessions the agent opens.
type Server struct {
	Dir       string        // the worker's own directory
	ID        string        // worker id, reported in hello
	Dedicated string        // channel id when this is a quarantine worker
	Orphan    time.Duration // exit (and end a session) after this long without an agent; default 60 min
	Reader    *source.Reader
	Log       *slog.Logger
	// QueueBatches bounds the batches waiting for a slow agent; more are
	// dropped. Default 8.
	QueueBatches int
	// BatchPackets is the source batch size. Default 16 (3 KB).
	BatchPackets int

	counts atomic.Bool // the agent that said hello last reads counts packets

	mu       sync.Mutex
	ctl      *Conn
	ctlGone  time.Time // when the last control connection ended
	sessions map[string]*wsession
	wg       sync.WaitGroup
}

type wsession struct {
	srv      *Server
	id       string
	channel  string
	specHash string
	spec     source.Spec
	via      *srcproxy.Proxy // the proxy the agent chose for it
	direct   bool            // or the route's direct way
	stall    atomic.Int64
	ln       *net.UnixListener
	path     string
	ctx      context.Context
	cancel   context.CancelFunc
	started  chan struct{}
	start    sync.Once
	q        chan qbatch
	gen      atomic.Uint64 // goes up when the data connection goes: batches queued before are stale
	dropped  atomic.Uint64
	detached atomic.Int64 // unix nanos since no data connection; 0 while attached

	mu   sync.Mutex
	data net.Conn
}

func (s *Server) defaults() {
	if s.Orphan <= 0 {
		s.Orphan = 60 * time.Minute
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.QueueBatches <= 0 {
		s.QueueBatches = 8
	}
	if s.BatchPackets <= 0 {
		s.BatchPackets = 16
	}
	if s.Reader == nil {
		s.Reader = source.NewReader()
	}
	if s.Reader.BatchPackets <= 0 {
		s.Reader.BatchPackets = s.BatchPackets
	}
	if s.Reader.ReadBuffer <= 0 {
		s.Reader.ReadBuffer = 8 << 10
	}
}

// Run serves until ctx ends or no agent was connected for Orphan. It
// removes its sockets and pid file when it returns.
func (s *Server) Run(ctx context.Context) error {
	s.defaults()
	s.sessions = map[string]*wsession{}
	s.ctlGone = time.Now()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	ctlPath := filepath.Join(s.Dir, ctlName)
	_ = os.Remove(ctlPath)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: ctlPath, Net: "unix"})
	if err != nil {
		return err
	}
	ln.SetUnlinkOnClose(true)
	pidPath := filepath.Join(s.Dir, pidName)
	if err := writeFileAtomic(pidPath, fmt.Appendf(nil, "%d\n", os.Getpid())); err != nil {
		ln.Close()
		return err
	}
	defer os.Remove(pidPath)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	go s.janitor(ctx, cancel)
	s.Log.Info("worker listening", "dir", s.Dir, "dedicated", s.Dedicated)
	for {
		c, err := ln.Accept()
		if err != nil {
			break
		}
		s.attachCtl(ctx, NewConn(c))
	}
	s.mu.Lock()
	for _, ws := range s.sessions {
		ws.cancel()
	}
	if s.ctl != nil {
		s.ctl.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return nil
}

func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// janitor ends orphaned sessions and the worker itself.
func (s *Server) janitor(ctx context.Context, exit context.CancelFunc) {
	tick := time.NewTicker(min(time.Second, s.Orphan/4))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		s.mu.Lock()
		if s.ctl == nil && now.Sub(s.ctlGone) >= s.Orphan {
			s.mu.Unlock()
			s.Log.Info("no agent for the orphan timeout, exiting", "after", s.Orphan)
			exit()
			return
		}
		for _, ws := range s.sessions {
			if d := ws.detached.Load(); d != 0 && now.Sub(time.Unix(0, d)) >= s.Orphan {
				s.Log.Info("session not attached for the orphan timeout", "session", ws.id, "channel", ws.channel)
				ws.cancel()
			}
		}
		s.mu.Unlock()
	}
}

// attachCtl makes c the control connection, replacing an older one.
func (s *Server) attachCtl(ctx context.Context, c *Conn) {
	s.mu.Lock()
	if s.ctl != nil {
		s.ctl.Close()
	}
	s.ctl = c
	s.mu.Unlock()
	go func() {
		defer func() {
			c.Close()
			s.mu.Lock()
			if s.ctl == c {
				s.ctl = nil
				s.ctlGone = time.Now()
			}
			s.mu.Unlock()
		}()
		for ctx.Err() == nil {
			m, err := c.Recv()
			if err != nil {
				return
			}
			s.handle(c, m)
		}
	}()
}

func (s *Server) handle(c *Conn, m Msg) {
	switch m.Op {
	case OpHello:
		s.counts.Store(m.Counts)
		_ = c.Send(s.hello())
	case OpOpen:
		if err := s.open(m); err != nil {
			_ = c.Send(endMsg(m.ID, err))
			return
		}
		_ = c.Send(Msg{Op: OpOpened, ID: m.ID})
	case OpStall:
		s.mu.Lock()
		ws := s.sessions[m.ID]
		s.mu.Unlock()
		if ws != nil && m.StallMS > 0 {
			ws.stall.Store(m.StallMS)
		}
	case OpClose:
		s.mu.Lock()
		ws := s.sessions[m.ID]
		s.mu.Unlock()
		if ws == nil {
			_ = c.Send(Msg{Op: OpEnded, ID: m.ID, Kind: source.KindStopped.String()})
			return
		}
		ws.cancel()
	default:
		s.Log.Warn("unknown control message", "op", m.Op)
	}
}

func (s *Server) hello() Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := Msg{Op: OpHello, Version: Version, PID: os.Getpid(), Worker: s.ID, Dedicated: s.Dedicated, Routes: true}
	for _, ws := range s.sessions {
		si := SessionInfo{ID: ws.id, Channel: ws.channel, SpecHash: ws.specHash,
			Attached: ws.detached.Load() == 0, Dropped: ws.dropped.Load()}
		if ws.via != nil {
			si.Proxy = ws.via.ID
		}
		m.Sessions = append(m.Sessions, si)
	}
	return m
}

func (s *Server) sendCtl(m Msg) {
	s.mu.Lock()
	c := s.ctl
	s.mu.Unlock()
	if c != nil {
		_ = c.Send(m)
	}
}

// open starts a session; its source is read from the first data connection on.
func (s *Server) open(m Msg) error {
	if !validID(m.ID) || m.Spec == nil {
		return &source.Error{Kind: source.KindDead, Err: errors.New("worker: bad open request")}
	}
	if err := m.Spec.Validate(); err != nil {
		return &source.Error{Kind: source.KindDead, Err: err}
	}
	if source.Routed(*m.Spec) && m.Via == nil && !m.Direct { // never directly by oversight
		return &source.Error{Kind: source.KindTransient, Err: errors.New("worker: a source with a proxy route came without its proxy")}
	}
	if m.Via != nil {
		if err := m.Via.Validate(); err != nil {
			return &source.Error{Kind: source.KindDead, Err: err}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[m.ID] != nil {
		return &source.Error{Kind: source.KindTransient, Err: errors.New("worker: session exists")}
	}
	s.Reader.Remember(m.Spec.URL, m.Memory)
	path := filepath.Join(s.Dir, m.ID+".sock")
	_ = os.Remove(path)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return &source.Error{Kind: source.KindTransient, Err: err}
	}
	ln.SetUnlinkOnClose(true)
	ctx, cancel := context.WithCancel(context.Background())
	ws := &wsession{srv: s, id: m.ID, channel: m.Channel, specHash: SpecHash(*m.Spec), spec: *m.Spec, via: m.Via, direct: m.Direct, ln: ln,
		path: path, ctx: ctx, cancel: cancel, started: make(chan struct{}), q: make(chan qbatch, s.QueueBatches)}
	stall := m.StallMS
	if stall <= 0 {
		stall = 2500
	}
	ws.stall.Store(stall)
	ws.detached.Store(time.Now().UnixNano())
	s.sessions[m.ID] = ws
	s.wg.Add(1)
	go ws.run()
	go ws.accept()
	return nil
}

// queueWait is how long the reader waits for room in a full queue before
// it drops a batch (an agent that is slow, not one that is gone).
const queueWait = 250 * time.Millisecond

// accept takes data connections; a new one replaces the old one.
func (ws *wsession) accept() {
	for {
		c, err := ws.ln.Accept()
		if err != nil {
			return
		}
		ws.mu.Lock()
		if ws.data != nil {
			ws.data.Close()
		}
		ws.data = c
		ws.detached.Store(0)
		ws.mu.Unlock()
		ws.start.Do(func() { close(ws.started) })
		go func() { // the agent never writes: a read returns when it goes away
			var b [1]byte
			for {
				if _, err := c.Read(b[:]); err != nil {
					ws.detach(c)
					return
				}
			}
		}()
	}
}

func (ws *wsession) detach(c net.Conn) {
	c.Close()
	ws.mu.Lock()
	if ws.data == c {
		ws.data = nil
		ws.gen.Add(1)
		ws.detached.Store(time.Now().UnixNano())
	}
	ws.mu.Unlock()
}

func (ws *wsession) conn() net.Conn {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return ws.data
}

// qbatch is a queued batch and the data connection generation it is for.
type qbatch struct {
	b   []byte
	gen uint64
}

// write sends queued batches to the attached agent. Without one they are
// dropped; while it is slow the queue fills and the reader drops (sink). An
// agent that takes nothing for 30 s is hung: its connection is closed.
func (ws *wsession) write(done chan<- struct{}) {
	defer close(done)
	for qb := range ws.q {
		b := qb.b
		c := ws.conn()
		if c == nil || qb.gen != ws.gen.Load() {
			// queued for a connection that is gone: the next agent must not
			// get them before the data that follows the gap (a hole in a GOP)
			ws.dropped.Add(1)
			source.PutBatch(b)
			continue
		}
		_ = c.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_, err := c.Write(b)
		source.PutBatch(b)
		if err != nil {
			ws.dropped.Add(1)
			ws.detach(c)
		}
	}
}

func (ws *wsession) run() {
	s := ws.srv
	defer s.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			// name the channel for the agent's quarantine rule, then crash
			_ = os.WriteFile(filepath.Join(s.Dir, crashName), []byte(ws.channel), 0o600)
			panic(r)
		}
	}()
	var err error
	select {
	case <-ws.started:
		wdone := make(chan struct{})
		go ws.write(wdone)
		push := func(b []byte) {
			if ws.conn() == nil {
				ws.dropped.Add(1)
				source.PutBatch(b)
				return
			}
			qb := qbatch{b, ws.gen.Load()}
			select {
			case ws.q <- qb:
				return
			default:
			}
			// one read of a keyframe's burst is more batches than the
			// queue holds: wait for the writer a little (the source's TCP
			// window holds the rest) before dropping, which would cut the
			// keyframe
			t := time.NewTimer(queueWait)
			defer t.Stop()
			select {
			case ws.q <- qb:
			case <-t.C:
				ws.dropped.Add(1)
				source.PutBatch(b)
			case <-ws.ctx.Done():
				ws.dropped.Add(1)
				source.PutBatch(b)
			}
		}
		// what the reader finds wrong with the source's packets follows the
		// data as a packet of its own (source.InputMark): the counts since
		// the last one, so an agent that attaches later starts at nothing
		// (and one that does not read them gets none; what was counted
		// meanwhile is told to the next that does)
		var in source.Counters
		var told ts.Faults
		read := s.Reader.Run
		if source.Routed(ws.spec) { // through the proxy the agent chose, and no other
			read = func(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
				return s.Reader.RunVia(ctx, spec, ws.via, func() { s.sendCtl(Msg{Op: OpAnswered, ID: ws.id}) }, stall, sink)
			}
		}
		err = read(source.WithCounters(ws.ctx, &in), ws.spec, func() time.Duration { return time.Duration(ws.stall.Load()) * time.Millisecond },
			func(b []byte) {
				if len(b) == 0 { // a joint: a packet on the byte stream (source.JoinMark)
					source.PutBatch(b)
					b = source.JoinMark()
				}
				plainNulls(b)
				push(b)
				if f := in.Load(); f != told && s.counts.Load() {
					push(source.InputMark(f.Sub(told)))
					told = f
				}
			})
		close(ws.q)
		<-wdone
	case <-ws.ctx.Done():
		err = &source.Error{Kind: source.KindStopped, Err: ws.ctx.Err()}
	}
	ws.cancel()
	ws.ln.Close()
	ws.mu.Lock()
	if ws.data != nil {
		ws.data.Close()
		ws.data = nil
	}
	ws.mu.Unlock()
	s.mu.Lock()
	delete(s.sessions, ws.id)
	s.mu.Unlock()
	s.Log.Info("session ended", "session", ws.id, "channel", ws.channel, "err", redactErr(err), "dropped", ws.dropped.Load())
	m := endMsg(ws.id, err)
	m.Memory = s.Reader.Memory(ws.spec.URL)
	s.sendCtl(m)
}

// plainNulls empties null packets of the source that look like a counts
// packet: only the worker itself says what it counted.
func plainNulls(b []byte) {
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		if b[i+1] != 0x1F || b[i+2] != 0xFF {
			continue
		}
		if _, mark := source.IsInputMark(b[i:]); mark {
			for j := i + 4; j < i+ts.PacketSize; j++ {
				b[j] = 0xFF
			}
		}
	}
}
