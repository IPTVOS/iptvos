package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Event is one thing a test source did, as GET /events lists it.
type Event struct {
	Seq   uint64 `json:"seq"`
	T     int64  `json:"t"` // wall clock, Unix ms
	Ch    int    `json:"ch"`
	Route string `json:"route"`
	Kind  string `json:"kind"` // connect, close, end, silent, jump
	Peer  string `json:"peer"`
}

// eventLog keeps the newest events in a ring.
type eventLog struct {
	mu   sync.Mutex
	ring []Event
	next uint64 // sequence number of the next event
}

func newEventLog(n int) *eventLog { return &eventLog{ring: make([]Event, n)} }

func (l *eventLog) add(ch int, route, kind, peer string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring[l.next%uint64(len(l.ring))] = Event{Seq: l.next, T: time.Now().UnixMilli(), Ch: ch, Route: route, Kind: kind, Peer: peer}
	l.next++
}

// since returns the events from seq on (the oldest still kept when seq has
// left the ring) and the sequence number to ask for next.
func (l *eventLog) since(seq uint64) ([]Event, uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := uint64(len(l.ring)); l.next > n && seq < l.next-n {
		seq = l.next - n
	}
	out := make([]Event, 0, l.next-min(seq, l.next))
	for i := seq; i < l.next; i++ {
		out = append(out, l.ring[i%uint64(len(l.ring))])
	}
	return out, l.next
}

func (l *eventLog) serve(w http.ResponseWriter, r *http.Request) {
	seq, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	ev, next := l.since(seq)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Next   uint64  `json:"next"`
		Events []Event `json:"events"`
	}{next, ev})
}
