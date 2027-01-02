// Package events keeps what goes wrong with the channels and servers
// (Streams › Events): a source that failed, a channel on its backup, no
// picture, a server that is away. The stream engine says when a problem
// begins and ends; the recorder turns that into one row per problem, counts
// a problem that comes back (a channel that flaps is one row), and writes in
// batches every few seconds. Nothing here is written per viewer or per
// report: a panel whose channels all play writes nothing.
package events

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Kinds of events. The stateful ones are problems that last (they are open
// from Begin to End); the others are moments (Note).
const (
	Down          = "down"           // the channel's sources fail: it does not play on this server
	Backup        = "backup"         // it plays from a backup source
	Frozen        = "frozen"         // the picture does not change
	NoAudio       = "no_audio"       // no sound in the output
	Silent        = "silent"         // the sound is silence
	Damaged       = "damaged"        // the source's packets arrive damaged
	TranscodeSlow = "transcode_slow" // the server converts it more slowly than it plays
	ServerAway    = "server_away"    // a stream server is not connected
	RecordFailed  = "record_failed"  // a channel's recording does not run
	PushFailed    = "push_failed"    // a channel is not sent on to another platform
	Restart       = "restart"        // a source failed and the channel connected again (a moment)
	ImportFailed  = "import_failed"  // a file could not be imported into the library (a moment)
)

// Kinds lists every kind in display order.
var Kinds = []string{Down, Backup, Frozen, NoAudio, Silent, Damaged, Restart, TranscodeSlow, ServerAway, RecordFailed, PushFailed, ImportFailed}

// Severities.
const (
	Info     = "info"
	Warning  = "warning"
	Critical = "critical"
)

// SeverityOf is how bad a kind is.
func SeverityOf(kind string) string {
	switch kind {
	case Down, ServerAway, RecordFailed:
		return Critical
	case Restart:
		return Info
	}
	return Warning
}

// Key names a problem: what, of which channel (0: none), on which server (0: none).
type Key struct {
	Kind   string
	Stream int64
	Server uint32
}

// Event is what the engine says of a problem.
type Event struct {
	Key
	Provider int64  // the provider of the source concerned (0: none)
	Detail   string // a few words of the server; scrubbed before it is written
	At       time.Time
}

// Limits.
const (
	// MaxRows is the hard limit of the table: the oldest closed rows beyond
	// it are deleted, whatever the retention says.
	MaxRows = 500_000
	// maxTracked bounds what is held in memory (open problems, and closed
	// ones for Flap): a problem beyond it is not noted.
	maxTracked = 100_000
	// Flap: a problem that comes back within this time of its end counts up
	// the same row.
	Flap       = 15 * time.Minute
	flushEvery = 3 * time.Second
	batch      = 5000 // rows per statement
	trimEvery  = 10 * time.Minute
	// adoptGrace: after a start the problems open in the database wait this
	// long for the servers' first reports; what no report confirmed by then
	// is closed.
	adoptGrace = 3 * time.Minute
)

// Store is what the recorder needs of the database.
type Store interface {
	AddStreamEvents(ctx context.Context, evs []*store.StreamEvent) error
	UpdateStreamEvents(ctx context.Context, evs []*store.StreamEvent) ([]int64, error)
	OpenStreamEvents(ctx context.Context) ([]store.StreamEvent, error)
	TrimStreamEvents(ctx context.Context, keep int) (int64, error)
}

type entry struct {
	row     store.StreamEvent
	dirty   bool
	adopted bool // open in the database at the start, not confirmed by a report yet
}

// Recorder collects events in memory and writes them every few seconds.
type Recorder struct {
	st  Store
	log *i18n.Logger
	now func() time.Time

	mu      sync.Mutex
	m       map[Key]*entry
	dropped int64     // events not noted because maxTracked was reached
	warned  time.Time // when the log last said so
	started time.Time
	swept   bool
}

// clean takes out of a detail what must not be kept: logins, keys,
// addresses. It costs more than everything else here, so Flush does it
// outside the lock: an outage of a thousand channels in one report holds
// nobody up (the stream engine waits for Begin). A variable for the test.
var clean = func(detail string) string { return logsafe.Hidden(logsafe.Scrub(detail)) }

// rawDetail is a detail until it is written: bounded, not scrubbed yet
// (longer than what Scrub takes, which cuts between two words).
func rawDetail(s string) string { return store.CutUTF8(s, 8*logsafe.MaxLine) }

// New returns a recorder; it writes once Run has started.
func New(st Store, log *i18n.Logger) *Recorder {
	return &Recorder{st: st, log: log, now: time.Now, m: map[Key]*entry{}}
}

func (r *Recorder) at(t time.Time) time.Time {
	if t.IsZero() {
		return r.now()
	}
	return t
}

// get returns the entry of k, or a new one (nil: the memory is full).
func (r *Recorder) get(ev Event, at time.Time) (e *entry, fresh bool) {
	if e = r.m[ev.Key]; e != nil {
		return e, false
	}
	if len(r.m) >= maxTracked {
		r.dropped++
		return nil, false
	}
	e = &entry{row: store.StreamEvent{Kind: ev.Kind, Severity: SeverityOf(ev.Kind), Stream: ev.Stream, Server: int64(ev.Server),
		Provider: ev.Provider, Detail: rawDetail(ev.Detail), Hits: 0, First: at, Last: at}, dirty: true}
	r.m[ev.Key] = e
	return e, true
}

// Begin: the problem is there. Saying it again while it lasts changes
// nothing; one that comes back soon after its end counts up its row.
func (r *Recorder) Begin(ev Event) {
	if r == nil {
		return
	}
	at := r.at(ev.At)
	r.mu.Lock()
	defer r.mu.Unlock()
	e, fresh := r.get(ev, at)
	if e == nil {
		return
	}
	if e.row.Open && !fresh {
		e.adopted = false // a report confirms what was open before the restart
		return
	}
	e.row.Open, e.row.Ended, e.row.Last, e.dirty = true, nil, at, true
	e.row.Hits++
	if !fresh {
		if ev.Provider != 0 {
			e.row.Provider = ev.Provider
		}
		if ev.Detail != "" {
			e.row.Detail = rawDetail(ev.Detail)
		}
	}
}

// End: the problem of k is over (nothing happens when it was not open).
func (r *Recorder) End(k Key, at time.Time) {
	if r == nil {
		return
	}
	at = r.at(at)
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.m[k]; e != nil && e.row.Open {
		r.end(e, at)
	}
}

func (r *Recorder) end(e *entry, at time.Time) {
	e.row.Open, e.row.Ended, e.row.Last, e.dirty, e.adopted = false, &at, at, true, false
}

// EndServer ends every open problem of channels on a server: it is away, and
// nobody knows how they do.
func (r *Recorder) EndServer(server uint32, at time.Time) {
	if r == nil {
		return
	}
	at = r.at(at)
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, e := range r.m {
		if k.Server == server && k.Stream != 0 && e.row.Open {
			r.end(e, at)
		}
	}
}

// Note counts n occurrences of a moment (a source that failed).
func (r *Recorder) Note(ev Event, n int) {
	if r == nil || n <= 0 {
		return
	}
	at := r.at(ev.At)
	r.mu.Lock()
	defer r.mu.Unlock()
	e, fresh := r.get(ev, at)
	if e == nil {
		return
	}
	e.row.Hits += n
	e.row.Last, e.dirty = at, true
	if !fresh && ev.Detail != "" {
		e.row.Detail = rawDetail(ev.Detail)
	}
}

// OpenEvent is a problem that is there now.
type OpenEvent struct {
	Key
	Provider int64
	Since    time.Time
}

// Open lists the problems that are there now (for the alert thresholds).
func (r *Recorder) Open() []OpenEvent {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]OpenEvent, 0, 64)
	for k, e := range r.m {
		if e.row.Open && !e.adopted {
			// a problem that came back: since it came back (Last), not since its first time
			out = append(out, OpenEvent{Key: k, Provider: e.row.Provider, Since: e.row.Last})
		}
	}
	return out
}

// Run writes every few seconds until ctx ends, then once more.
func (r *Recorder) Run(ctx context.Context) {
	r.adopt(ctx)
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	trimmed := r.now()
	for {
		select {
		case <-ctx.Done():
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			r.Flush(wctx)
			cancel()
			return
		case <-t.C:
			r.Flush(ctx)
			if r.now().Sub(trimmed) >= trimEvery {
				trimmed = r.now()
				if _, err := r.st.TrimStreamEvents(ctx, MaxRows); err != nil && ctx.Err() == nil && r.log != nil {
					r.log.Warn("log.events_failed", "error", err.Error())
				}
			}
		}
	}
}

// adopt takes the problems that were open when the panel stopped: a report
// that shows one again goes on with its row (its time since stays).
func (r *Recorder) adopt(ctx context.Context) {
	open, err := r.st.OpenStreamEvents(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = r.now()
	if err != nil {
		return
	}
	for _, row := range open {
		k := Key{Kind: row.Kind, Stream: row.Stream, Server: uint32(row.Server)}
		if r.m[k] == nil && len(r.m) < maxTracked {
			r.m[k] = &entry{row: row, adopted: true}
		} else if e := r.m[k]; e != nil && e.row.ID == 0 { // said again before the database answered
			first := row.First
			e.row.ID, e.row.First, e.row.Hits, e.dirty = row.ID, first, row.Hits, true
		}
	}
}

// Flush writes what changed since the last flush. What cannot be written
// stays for the next one (bounded by maxTracked).
func (r *Recorder) Flush(ctx context.Context) {
	now := r.now()
	var add, upd []*store.StreamEvent
	var addE, updE []*entry
	r.mu.Lock()
	if !r.swept && !r.started.IsZero() && now.Sub(r.started) >= adoptGrace {
		r.swept = true
		for _, e := range r.m {
			if e.adopted { // no report showed it again: it ended while the panel was away
				r.end(e, now)
			}
		}
	}
	for k, e := range r.m {
		switch {
		case e.dirty:
			cp := e.row
			e.dirty = false
			if e.row.ID == 0 {
				add, addE = append(add, &cp), append(addE, e)
			} else {
				upd, updE = append(upd, &cp), append(updE, e)
			}
		case !e.row.Open && now.Sub(e.row.Last) > Flap:
			delete(r.m, k)
		}
	}
	var dropped int64
	if r.dropped > 0 && now.Sub(r.warned) >= time.Minute { // said once a minute, however long it lasts
		dropped, r.dropped, r.warned = r.dropped, 0, now
	}
	r.mu.Unlock()
	for _, list := range [][]*store.StreamEvent{add, upd} {
		for _, row := range list {
			if row.Detail != "" {
				row.Detail = clean(row.Detail)
			}
		}
	}
	if dropped > 0 && r.log != nil {
		r.log.Warn("log.events_dropped", "count", strconv.FormatInt(dropped, 10))
	}
	fail := func(err error, es []*entry) {
		if ctx.Err() == nil && r.log != nil {
			r.log.Warn("log.events_failed", "error", err.Error())
		}
		r.mu.Lock()
		for _, e := range es {
			e.dirty = true
		}
		r.mu.Unlock()
	}
	for i := 0; i < len(add); i += batch {
		j := min(i+batch, len(add))
		if err := r.st.AddStreamEvents(ctx, add[i:j]); err != nil {
			fail(err, addE[i:])
			break
		}
		r.mu.Lock()
		for n, e := range addE[i:j] {
			e.row.ID = add[i+n].ID
		}
		r.mu.Unlock()
	}
	for i := 0; i < len(upd); i += batch {
		j := min(i+batch, len(upd))
		gone, err := r.st.UpdateStreamEvents(ctx, upd[i:j])
		if err != nil {
			fail(err, updE[i:])
			break
		}
		if len(gone) > 0 { // the list was emptied: what still matters gets a new row
			lost := make(map[int64]bool, len(gone))
			for _, id := range gone {
				lost[id] = true
			}
			r.mu.Lock()
			for _, e := range updE[i:j] {
				if lost[e.row.ID] {
					e.row.ID, e.dirty = 0, e.row.Open
				}
			}
			r.mu.Unlock()
		}
	}
}

// tracked is how many problems are held in memory (tests).
func (r *Recorder) tracked() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.m)
}
