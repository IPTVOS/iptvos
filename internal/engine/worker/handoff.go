package worker

import (
	"net"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
)

// At an update of the agent a worker's session goes on in the worker, and the
// local socket it sends on goes to the next agent (source.Handoff): the
// worker notices nothing, no packet is lost, and the channel goes on within
// the session. An agent that comes back without the socket (a crash, a failed
// update) attaches to the session anew (claim).

// handed is what the next process gets of session id; nil: it attaches anew.
func handed(dc net.Conn, worker, id, spec string, rest []byte) *source.Handed {
	f, err := upgrade.File(dc)
	if err != nil {
		return nil
	}
	return &source.Handed{File: f, State: source.HandedState{Kind: source.KindWorker, Spec: spec, Worker: worker, Session: id,
		Rest: append([]byte(nil), rest...)}}
}

// goOn takes a handed session over when its worker was re-attached (Adopt) and
// still has it.
func (p *Pool) goOn(from *source.Handed, channel string, ev chan Msg) (*proc, string, net.Conn, []byte) {
	if from == nil {
		return nil, "", nil, nil
	}
	defer from.Close()
	dc, err := net.FileConn(from.File)
	if err != nil {
		return nil, "", nil, nil
	}
	st := from.State
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.workers[st.Worker]
	if w == nil || w.stopping || w.adopted[st.Session].Channel != channel {
		dc.Close()
		return nil, "", nil, nil
	}
	delete(w.adopted, st.Session)
	w.sessions[st.Session], w.events[st.Session] = channel, ev
	return w, st.Session, dc, st.Rest
}
