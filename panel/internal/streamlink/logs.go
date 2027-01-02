package streamlink

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The stream servers' logs in the panel (Settings › Maintenance › Logs): the
// panel asks a server's agent for its last log lines over the link (MsgLogs)
// and waits a few seconds for the answer. Nobody needs the server's shell
// for it, and the agent keeps the lines without access data; what arrives is
// scrubbed once more here, so an agent that did not cannot show any.

// Errors of AgentLogs.
var (
	ErrLogsUnsupported = errors.New("streamlink: the server's agent keeps no log for the panel")
	ErrLogsTimeout     = errors.New("streamlink: the server did not answer")
)

const logsWait = 8 * time.Second

type logAsks struct {
	mu   sync.Mutex
	wait map[string]logAsk
}

type logAsk struct {
	lb uint32
	ch chan []uplink.LogLine
}

// LogFilter chooses the lines of a log.
type LogFilter struct {
	Level    string
	Contains string
	Limit    int
}

// LogServer is a stream server whose log the panel can ask for.
type LogServer struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Logs      bool   `json:"logs"` // its agent keeps its log for the panel
}

// LogServers lists the stream servers for the Logs page.
func (e *Engine) LogServers() []LogServer {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]LogServer, 0, len(e.servers))
	for id, s := range e.servers {
		if s.Status != StatusActive {
			continue
		}
		ls := LogServer{ID: id, Name: s.Name}
		if l := e.live[id]; l != nil && l.connected && now.Sub(l.repAt) <= reportFresh {
			ls.Connected, ls.Logs = true, l.rep.Logs
		}
		out = append(out, ls)
	}
	return out
}

// AgentLogs asks server id for the newest lines of its agent's log.
func (e *Engine) AgentLogs(ctx context.Context, id uint32, f LogFilter) ([]uplink.LogLine, error) {
	now := time.Now()
	e.mu.Lock()
	l := e.live[id]
	ok := l != nil && l.connected && now.Sub(l.repAt) <= reportFresh
	logs := ok && l.rep.Logs
	e.mu.Unlock()
	switch {
	case !ok:
		return nil, ErrNotSent
	case !logs:
		return nil, ErrLogsUnsupported
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	ref := hex.EncodeToString(b[:])
	ch := make(chan []uplink.LogLine, 1)
	a := &e.logAsk
	a.mu.Lock()
	if a.wait == nil {
		a.wait = map[string]logAsk{}
	}
	a.wait[ref] = logAsk{lb: id, ch: ch}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.wait, ref)
		a.mu.Unlock()
	}()
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgLogs, Logs: &uplink.LogsRequest{Ref: ref, Level: f.Level, Contains: f.Contains, Limit: f.Limit}}) {
		return nil, ErrNotSent
	}
	t := time.NewTimer(logsWait)
	defer t.Stop()
	select {
	case lines := <-ch:
		return lines, nil
	case <-t.C:
		return nil, ErrLogsTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// onLogs takes a server's answer (the hub's handler): only the server that
// was asked may answer a question, and once.
func (e *Engine) onLogs(lb uint32, ans uplink.LogsAnswer) {
	a := &e.logAsk
	a.mu.Lock()
	w, ok := a.wait[ans.Ref]
	if ok && w.lb == lb {
		delete(a.wait, ans.Ref)
	}
	a.mu.Unlock()
	if !ok || w.lb != lb {
		return
	}
	for i := range ans.Lines {
		l := &ans.Lines[i]
		l.Text = logsafe.Scrub(l.Text)
		switch l.Level {
		case "debug", "info", "warn", "error":
		default:
			l.Level = "info"
		}
	}
	w.ch <- ans.Lines
}

// SupportServers lists the servers with their state and load, without their
// addresses and without anything that names one (the support bundle).
func (e *Engine) SupportServers(ctx context.Context) ([]ServerView, error) {
	list, err := e.Servers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i] = list[i].withoutAddresses()
	}
	return list, nil
}
