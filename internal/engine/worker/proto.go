// Package worker reads TLS sources (HTTPS today) in separate worker
// processes, so that the stream agent can be restarted or upgraded without
// dropping a source connection.
//
// A worker process (cmd/iptv-worker) runs the source.Reader for up to
// PerWorker sessions. It has its own directory under the runtime directory:
//
//	<runtime>/<worker id>/pid        the worker's pid, written once it listens
//	<runtime>/<worker id>/ctl.sock   control socket (one agent at a time)
//	<runtime>/<worker id>/<sid>.sock data socket of one session: raw TS
//	<runtime>/<worker id>/crash      channel id of a session that panicked
//	<runtime>/<worker id>/log        the worker's log (stderr)
//
// Control protocol: newline-delimited JSON objects (Msg) on ctl.sock, at most
// MaxLine bytes each. The agent sends hello, open, stall and close; the
// worker answers hello and opened and reports ended for every session that
// ends while an agent is connected. Data: after opened the agent connects to
// the session's data socket and reads raw, packet-aligned MPEG-TS until EOF;
// the worker starts reading the source on the first data connection, closes
// the data connection when the session ends and then sends ended. A new
// connection on either socket replaces the old one (a restarted agent
// re-attaches). Without a data connection the worker keeps reading and drops
// the data; without a control connection for the orphan timeout it exits.
package worker

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
)

// Version of the control protocol.
const Version = 1

// MaxLine is the longest control message.
const MaxLine = 64 << 10

// Ops of Msg.
const (
	OpHello  = "hello"  // agent → worker, worker → agent (with Sessions)
	OpOpen   = "open"   // agent → worker: ID, Channel, Spec, StallMS
	OpOpened = "opened" // worker → agent: ID, its data socket is listening
	OpStall  = "stall"  // agent → worker: ID, StallMS
	OpClose  = "close"  // agent → worker: ID; answered by ended (stopped)
	OpEnded  = "ended"  // worker → agent: ID, Kind, Status, Err
	// OpAnswered: worker → agent: an answer came through the proxy of
	// session ID (Msg.Via). An agent that does not know it passes it over.
	OpAnswered = "answered"
)

// Msg is one control message.
type Msg struct {
	Op        string        `json:"op"`
	Version   int           `json:"version,omitempty"`
	ID        string        `json:"id,omitempty"`      // session id: 16 hex digits
	Channel   string        `json:"channel,omitempty"` // channel id of a session
	SpecHash  string        `json:"spec_hash,omitempty"`
	Spec      *source.Spec  `json:"spec,omitempty"`
	StallMS   int64         `json:"stall_ms,omitempty"`
	Kind      string        `json:"kind,omitempty"` // how a session ended: source.Kind's names
	Status    int           `json:"status,omitempty"`
	Err       string        `json:"err,omitempty"`
	PID       int           `json:"pid,omitempty"`
	Worker    string        `json:"worker,omitempty"`    // worker id
	Dedicated string        `json:"dedicated,omitempty"` // channel id of a quarantine worker
	Sessions  []SessionInfo `json:"sessions,omitempty"`
	// Counts: the agent that says hello reads the counts packets on the
	// data sockets (source.InputMark). To an agent that does not say so (an
	// older one, after a rollback) none is sent: it would pass them on.
	Counts bool `json:"counts,omitempty"`
	// Routes (hello, worker → agent): the worker reads sources through the
	// operator's proxies as it is told. A session of a source with a route
	// (source.Spec.Route) goes only to such a worker: another one would
	// read it directly. With open the agent, which keeps the proxies'
	// state, names the one proxy to go through (Via) or says that the
	// route's direct way is taken (Direct). ended tells what the proxy did
	// (source.Error's Proxy fields).
	Routes        bool            `json:"routes,omitempty"`
	Via           *srcproxy.Proxy `json:"via,omitempty"`
	Direct        bool            `json:"direct,omitempty"`
	ProxyAnswered bool            `json:"proxy_answered,omitempty"`
	ProxyFault    string          `json:"proxy_fault,omitempty"`
	ProxyWhy      string          `json:"proxy_why,omitempty"`
	// Memory is what a reader remembers of a DASH source for its next session
	// (source.Reader.Memory): in ended for the agent to keep, in open from
	// it, as the next session may be another worker's.
	Memory []byte `json:"memory,omitempty"`
}

// SessionInfo describes a running session in a hello answer.
type SessionInfo struct {
	ID       string `json:"id"`
	Channel  string `json:"channel"`
	SpecHash string `json:"spec_hash"`
	Attached bool   `json:"attached"`
	Dropped  uint64 `json:"dropped"` // batches dropped while no agent read them
	// Proxy is the source proxy it reads through (0: none), so that the
	// next agent counts it where it is.
	Proxy int64 `json:"proxy,omitempty"`
}

// Conn is a control connection: Send is safe for concurrent use, Recv is
// for one reader.
type Conn struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

// NewConn wraps a control connection.
func NewConn(c net.Conn) *Conn { return &Conn{c: c, r: bufio.NewReaderSize(c, 4096)} }

// ErrLineTooLong is a control message over MaxLine.
var ErrLineTooLong = errors.New("worker: control message too long")

// Send writes one message.
func (c *Conn) Send(m Msg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) >= MaxLine {
		return ErrLineTooLong
	}
	b = append(b, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = c.c.Write(b)
	return err
}

// Recv reads one message.
func (c *Conn) Recv() (Msg, error) {
	var line []byte
	for {
		part, isPrefix, err := c.r.ReadLine()
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return Msg{}, err
		}
		line = append(line, part...)
		if len(line) >= MaxLine {
			return Msg{}, ErrLineTooLong
		}
		if !isPrefix {
			break
		}
	}
	var m Msg
	if err := json.Unmarshal(line, &m); err != nil {
		return Msg{}, fmt.Errorf("worker: bad control message: %w", err)
	}
	return m, nil
}

// Close closes the connection.
func (c *Conn) Close() error { return c.c.Close() }

// kindNames are source.Kind's names on the wire.
var kindNames = map[string]source.Kind{
	source.KindTransient.String(): source.KindTransient,
	source.KindDead.String():      source.KindDead,
	source.KindStall.String():     source.KindStall,
	source.KindStopped.String():   source.KindStopped,
	source.KindEnded.String():     source.KindEnded,
}

// endMsg encodes how a session ended.
func endMsg(id string, err error) Msg {
	m := Msg{Op: OpEnded, ID: id, Kind: source.KindOf(err).String()}
	var se *source.Error
	if errors.As(err, &se) {
		m.Status = se.Status
		m.ProxyAnswered, m.ProxyFault, m.ProxyWhy = se.ProxyAnswered, se.ProxyFault.String(), se.ProxyWhy
		if se.Err != nil {
			m.Err = se.Err.Error()
		}
	} else if err != nil {
		m.Err = err.Error()
	}
	return m
}

// endError decodes an ended message into a *source.Error.
func endError(m Msg) *source.Error {
	k, ok := kindNames[m.Kind]
	if !ok {
		k = source.KindTransient
	}
	e := &source.Error{Kind: k, Status: m.Status, ProxyAnswered: m.ProxyAnswered, ProxyFault: srcproxy.FaultOf(m.ProxyFault), ProxyWhy: m.ProxyWhy}
	if m.Err != "" {
		e.Err = errors.New(m.Err)
	}
	return e
}
