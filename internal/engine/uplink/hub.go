package uplink

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/picture"
	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
)

// Registry tells the hub which certificates are still allowed (the panel's
// list of LBs; a cancelled or removed LB's certificate is refused).
type Registry interface {
	Allowed(lb uint32, cert *x509.Certificate) bool
}

// Hub is Main's side of the link: it holds the LBs' control streams and
// takes their reports.
type Hub struct {
	CA       *CA
	Registry Registry
	// OnReport receives every report; it must not block long.
	OnReport func(Report)
	// Ping is the interval of ping messages. Default 5 s.
	Ping time.Duration
	// OnConnect is told of every new control stream (also a reconnect that
	// replaced an older one), after its first message went out; Main sends
	// its full state again then. It must not block long.
	OnConnect func(lb uint32)
	// Hello returns the messages a new control stream starts with, before
	// its first ping and before anything else (K-251: Main's revocations
	// first, so a server back from an outage ends the sessions of lines
	// revoked meanwhile before it does anything else). Nil: none.
	Hello func(lb uint32) []Message
	// OnSlot answers an LB's provider slot request (protocol 14, #119):
	// the grant, or ErrSlotFull when every account of the provider is in
	// use; another error is a 503 (the LB tries again). Nil: 404.
	OnSlot func(lb uint32, req SlotRequest) (SlotGrant, error)
	// OnVODSource answers an LB's question for a remote title's source
	// (protocol 26). ErrSlotFull as for OnSlot; ErrNoTitle: the viewer may not have it or it is gone;
	// another error is a 503. Nil: 404.
	OnVODSource func(ctx context.Context, lb uint32, req VODSourceRequest) (VODSource, error)
	// OnSourceProxy answers an LB that wants one more connection of a source
	// proxy with a limit; ErrSlotFull: none is free. Nil: 404.
	OnSourceProxy func(lb uint32, req SourceProxyRequest) (SourceProxyGrant, error)
	// OnPicture takes a live picture of a channel (a JPEG of at most
	// picture.MaxBytes, checked); false: it was not asked of this LB, 409.
	// Nil: 404.
	OnPicture func(lb uint32, channel string, jpeg []byte) bool
	// OnReachCheck takes an agent's answer to MsgReachCheck (at most
	// reachcheck.MaxTargets results). Nil: 404.
	OnReachCheck func(lb uint32, ans ReachCheckAnswer)
	// OnLogs takes an agent's answer to MsgLogs (at most MaxLogLines lines
	// of MaxLogText bytes). Nil: 404.
	OnLogs func(lb uint32, ans LogsAnswer)

	mu    sync.Mutex
	conns map[uint32]*stream
}

// writeTimeout is how long the control stream may take to write a message.
const writeTimeout = 10 * time.Second

type stream struct {
	out  chan Message
	done chan struct{}
	addr string // the address the control stream comes from (#145)
	// the ping in flight and the smoothed round trip (protocol 19, #156; h.mu).
	// seq starts at a random number per stream, so a late pong of an older
	// stream does not match; sent marks another message since the last ping:
	// the agent handles messages in order, so that ping's answer waited for
	// it (a channel list) and is not a sample of the network
	seq    uint64
	pingAt time.Time
	clean  bool
	sent   bool
	rtt    time.Duration
}

// rttWeight is the share of a new sample in the smoothed round trip: one
// slow answer moves the figure, it does not take it over.
const rttWeight = 0.3

// TLSConfig is the control port's server configuration: only clients with
// a certificate from Main's CA get in.
func (h *Hub) TLSConfig(server tls.Certificate) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(h.CA.Cert)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{server},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
	}
}

// Handler serves GET /lb/v1/control, POST /lb/v1/report and POST
// /lb/v1/slot.
func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lb/v1/control", h.control)
	mux.HandleFunc("POST /lb/v1/report", h.report)
	mux.HandleFunc("POST /lb/v1/slot", h.slot)
	mux.HandleFunc("POST /lb/v1/vod-source", h.vodSource)
	mux.HandleFunc("POST /lb/v1/source-proxy", h.sourceProxy)
	mux.HandleFunc("POST /lb/v1/pong", h.pong)
	mux.HandleFunc("POST /lb/v1/picture", h.picture)
	mux.HandleFunc("POST /lb/v1/reach-check", h.reachCheck)
	mux.HandleFunc("POST /lb/v1/logs", h.logs)
	return mux
}

// ErrSlotFull: every account of the provider is in use (protocol 14).
var ErrSlotFull = errors.New("all connections of this channel's provider are in use")

func (h *Hub) slot(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnSlot == nil {
		http.NotFound(w, r)
		return
	}
	var req SlotRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Holder == "" {
		http.Error(w, "bad slot request", http.StatusBadRequest)
		return
	}
	g, err := h.OnSlot(id, req)
	switch {
	case errors.Is(err, ErrSlotFull):
		http.Error(w, ErrSlotFull.Error(), SlotFull)
	case err != nil:
		http.Error(w, "slot not available now", http.StatusServiceUnavailable)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(g)
	}
}

// ErrNoTitle: Main names no source for this viewer and title.
var ErrNoTitle = errors.New("no such title for this viewer")

func (h *Hub) vodSource(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnVODSource == nil {
		http.NotFound(w, r)
		return
	}
	var req VODSourceRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil || req.Channel == 0 || req.Session == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	src, err := h.OnVODSource(r.Context(), id, req)
	switch {
	case errors.Is(err, ErrNoTitle):
		http.Error(w, ErrNoTitle.Error(), http.StatusNotFound)
	case errors.Is(err, ErrSlotFull):
		http.Error(w, ErrSlotFull.Error(), SlotFull)
	case err != nil:
		http.Error(w, "not available now", http.StatusServiceUnavailable)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(src)
	}
}

func (h *Hub) sourceProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnSourceProxy == nil {
		http.NotFound(w, r)
		return
	}
	var req SourceProxyRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil || len(req.IDs) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	g, err := h.OnSourceProxy(id, req)
	if err != nil {
		http.Error(w, "no connection of these proxies is free", SlotFull)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(g)
}

func (h *Hub) picture(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnPicture == nil {
		http.NotFound(w, r)
		return
	}
	channel := r.URL.Query().Get("channel")
	b, err := io.ReadAll(io.LimitReader(r.Body, picture.MaxBytes+1))
	if err != nil || channel == "" || len(channel) > 128 || picture.Check(b) != nil {
		http.Error(w, "bad picture", http.StatusBadRequest)
		return
	}
	if !h.OnPicture(id, channel, b) {
		http.Error(w, "not asked for", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) reachCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnReachCheck == nil {
		http.NotFound(w, r)
		return
	}
	var ans ReachCheckAnswer
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&ans); err != nil || ans.Ref == "" || len(ans.Ref) > 64 ||
		len(ans.Results) > reachcheck.MaxTargets {
		http.Error(w, "bad answer", http.StatusBadRequest)
		return
	}
	h.OnReachCheck(id, ans)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) logs(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.OnLogs == nil {
		http.NotFound(w, r)
		return
	}
	var ans LogsAnswer
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&ans); err != nil || ans.Ref == "" || len(ans.Ref) > 64 {
		http.Error(w, "bad answer", http.StatusBadRequest)
		return
	}
	if len(ans.Lines) > MaxLogLines {
		ans.Lines = ans.Lines[len(ans.Lines)-MaxLogLines:]
	}
	for i := range ans.Lines {
		if l := &ans.Lines[i]; len(l.Text) > MaxLogText {
			l.Text = l.Text[:MaxLogText]
		}
	}
	h.OnLogs(id, ans)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) lb(r *http.Request) (uint32, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return 0, false
	}
	c := r.TLS.PeerCertificates[0]
	id, ok := LBFromCert(c)
	if !ok || h.Registry == nil || !h.Registry.Allowed(id, c) { // no registry: nobody
		return 0, false
	}
	return id, true
}

func (h *Hub) control(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s := &stream{out: make(chan Message, 64), done: make(chan struct{})}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		s.addr = host
	}
	h.mu.Lock()
	if h.conns == nil {
		h.conns = map[uint32]*stream{}
	}
	if old := h.conns[id]; old != nil {
		close(old.done) // one stream per LB: the newer one wins
	}
	h.conns[id] = s
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.conns[id] == s {
			delete(h.conns, id)
		}
		h.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	every := h.Ping
	if every <= 0 {
		every = 5 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	send := func(m Message) bool {
		if m.At.IsZero() {
			m.At = time.Now()
		}
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if enc.Encode(m) != nil {
			return false
		}
		return rc.Flush() == nil
	}
	// a numbered ping (protocol 19): the time it goes out is kept for the pong
	var start [4]byte
	_, _ = rand.Read(start[:])
	h.mu.Lock()
	s.seq = uint64(start[0])<<24 | uint64(start[1])<<16 | uint64(start[2])<<8 | uint64(start[3])
	h.mu.Unlock()
	ping := func() bool {
		h.mu.Lock()
		s.seq++
		m := Message{Type: MsgPing, Seq: s.seq}
		s.pingAt, s.clean, s.sent = time.Now(), !s.sent, false
		h.mu.Unlock()
		return send(m)
	}
	if h.Hello != nil {
		for _, m := range h.Hello(id) {
			h.mu.Lock()
			s.sent = true
			h.mu.Unlock()
			if !send(m) {
				return
			}
		}
	}
	if !ping() {
		return
	}
	if h.OnConnect != nil {
		h.OnConnect(id)
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case m := <-s.out:
			h.mu.Lock()
			s.sent = true
			h.mu.Unlock()
			if !send(m) {
				return
			}
		case <-tick.C:
			if !ping() {
				return
			}
		}
	}
}

func (h *Hub) report(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var rep Report
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&rep); err != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	rep.LB = id // the certificate says who it is, not the body
	if h.OnReport != nil {
		h.OnReport(rep)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Send queues a message for LB lb; false when it is not connected or its
// queue is full (the LB will get the state again with the next refresh).
func (h *Hub) Send(lb uint32, m Message) bool {
	h.mu.Lock()
	s := h.conns[lb]
	h.mu.Unlock()
	if s == nil {
		return false
	}
	select {
	case s.out <- m:
		return true
	default:
		return false
	}
}

// Connected lists the LBs with a live control stream.
func (h *Hub) Connected() []uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]uint32, 0, len(h.conns))
	for id := range h.conns {
		out = append(out, id)
	}
	return out
}

// Addr is the address LB lb's control stream comes from ("" when it is
// not connected): the server page shows it beside the server's own
// addresses (#145).
func (h *Hub) Addr(lb uint32) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.conns[lb]; s != nil {
		return s.addr
	}
	return ""
}

// pong takes an agent's answer to the latest ping (protocol 19): the time
// since that ping went out is a sample of the round trip. An answer to an
// older ping (it crossed a newer one), a second answer and the answer to a
// ping that followed another message (it waited for that one) are dropped.
func (h *Hub) pong(w http.ResponseWriter, r *http.Request) {
	id, ok := h.lb(r)
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var p Pong
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&p); err != nil || p.Seq == 0 {
		http.Error(w, "bad pong", http.StatusBadRequest)
		return
	}
	now := time.Now()
	h.mu.Lock()
	if s := h.conns[id]; s != nil && s.seq == p.Seq && !s.pingAt.IsZero() && s.clean {
		d := now.Sub(s.pingAt)
		if s.rtt == 0 {
			s.rtt = d
		} else {
			s.rtt = time.Duration((1-rttWeight)*float64(s.rtt) + rttWeight*float64(d))
		}
		s.pingAt = time.Time{}
	}
	h.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// RTT is the smoothed round trip of LB lb's pings (protocol 19); 0: not
// connected, an agent before 19, or no answer yet.
func (h *Hub) RTT(lb uint32) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.conns[lb]; s != nil {
		return s.rtt
	}
	return 0
}

// Drop ends an LB's stream (its certificate was revoked).
func (h *Hub) Drop(lb uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.conns[lb]; s != nil {
		close(s.done)
		delete(h.conns, lb)
	}
}
