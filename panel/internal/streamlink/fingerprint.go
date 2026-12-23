package streamlink

// The fingerprint on 2.0 (#108, owner decision K-224): Main's side.
//
//   - Invisible mark: a channel's option (engine_fingerprint_channels) goes
//     to the servers as Channel.Fingerprint; every server gets its own mark
//     key (fpmark.LBKey of the panel's, which is derived from the token
//     key's seed: nothing new is stored, and it is as old and as safe as
//     that key). The detector (Detect) verifies with the panel's key.
//   - Visible fingerprint: an admin turns it on for a line on a channel
//     until a time (engine_fingerprint_overlays); every server gets the
//     list, and the one where the line watches runs the encode while it
//     watches. The servers report what runs (Report.Overlays).
//
// The `fingerprint` message goes to a server when its content changes,
// when the server connects and every fpResend.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// FingerprintProtocol is the first agent protocol that marks and runs
// visible fingerprints.
const FingerprintProtocol = 11

const (
	fpReload = 2 * time.Second  // the tables are read again this often
	fpResend = 30 * time.Second // the message is sent again unchanged this often
)

// Overlay limits the admin API applies.
const (
	MaxOverlays     = 10 // visible fingerprints in force at once (each one costs an encode while its line watches)
	MaxOverlayHours = 24
)

// Overlay is a visible fingerprint as the admin set it.
type Overlay struct {
	LineID    int64     `json:"line_id"`
	StreamID  int64     `json:"stream_id"`
	Text      string    `json:"text"`
	Size      string    `json:"size"`
	Position  string    `json:"position"`
	Opacity   int       `json:"opacity"`
	Period    int       `json:"period"`
	Visible   int       `json:"visible"`
	Until     time.Time `json:"until"`
	By        string    `json:"by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// OverlayRun is what a server reports of a visible fingerprint.
type OverlayRun struct {
	Server  uint32 `json:"server"`
	State   string `json:"state"` // uplink.OverlayRunning, OverlayRefused or OverlayFailed
	Viewers int    `json:"viewers"`
	Error   string `json:"error,omitempty"`
}

// fpMain is the engine's fingerprint state (its own lock).
type fpMain struct {
	mu       sync.Mutex
	loaded   time.Time
	kick     bool
	marked   map[int64]bool
	overlays []Overlay
	sent     map[uint32]fpSent
}

type fpSent struct {
	hash [32]byte
	at   time.Time
}

// MarkKey is the panel's mark key (the detector's).
func (e *Engine) MarkKey() []byte { return fpmark.PanelKey(e.keys.Token.Seed()) }

// fingerprintKick has the next tick read the tables and send at once.
func (e *Engine) fingerprintKick() {
	e.fp.mu.Lock()
	e.fp.kick = true
	e.fp.mu.Unlock()
}

// fingerprintForget sends a server the message again (it connected).
func (e *Engine) fingerprintForget(lb uint32) {
	e.fp.mu.Lock()
	delete(e.fp.sent, lb)
	e.fp.mu.Unlock()
}

// fingerprintTick reads the tables (every fpReload, or when kicked) and
// sends each connected server its message when it changed.
func (e *Engine) fingerprintTick(ctx context.Context, now time.Time) {
	e.fp.mu.Lock()
	load := e.fp.kick || now.Sub(e.fp.loaded) >= fpReload
	e.fp.mu.Unlock()
	if load {
		marked, err := e.d.fingerprintChannels(ctx)
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("fingerprint channels not loaded", "err", err)
			}
			return
		}
		ovs, err := e.d.overlays(ctx, now)
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("visible fingerprints not loaded", "err", err)
			}
			return
		}
		e.fp.mu.Lock()
		changed := !sameSet(e.fp.marked, marked)
		e.fp.marked, e.fp.overlays, e.fp.loaded, e.fp.kick = marked, ovs, now, false
		e.fp.mu.Unlock()
		if changed { // the channel lists carry the option: build them again
			e.mu.Lock()
			e.dirty = true
			e.mu.Unlock()
		}
	}
	e.fp.mu.Lock()
	var list []uplink.Overlay
	for _, o := range e.fp.overlays {
		if now.Before(o.Until) {
			list = append(list, uplink.Overlay{Line: uint64(o.LineID), Channel: uint64(o.StreamID), Text: o.Text, Size: o.Size,
				Pos: o.Position, Opacity: o.Opacity, Period: o.Period, Visible: o.Visible})
		}
	}
	if e.fp.sent == nil {
		e.fp.sent = map[uint32]fpSent{}
	}
	e.fp.mu.Unlock()
	panelKey := e.MarkKey()
	for _, id := range e.hub.Connected() {
		msg := uplink.Fingerprints{Key: fpmark.LBKey(panelKey, id), Overlays: list}
		body, _ := json.Marshal(msg)
		h := sha256.Sum256(body)
		e.fp.mu.Lock()
		last, ok := e.fp.sent[id]
		e.fp.mu.Unlock()
		if ok && last.hash == h && now.Sub(last.at) < fpResend {
			continue
		}
		if e.hub.Send(id, uplink.Message{Type: uplink.MsgFingerprint, Fingerprint: &msg}) {
			e.fp.mu.Lock()
			e.fp.sent[id] = fpSent{hash: h, at: now}
			e.fp.mu.Unlock()
		}
	}
}

func sameSet(a, b map[int64]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// markChannels sets the option on the channel list (Build).
func (e *Engine) markChannels(list []uplink.Channel) {
	e.fp.mu.Lock()
	defer e.fp.mu.Unlock()
	for i := range list {
		list[i].Fingerprint = e.fp.marked[int64(list[i].Num)]
	}
}

// Marked tells whether channel id has the invisible mark on.
func (e *Engine) Marked(ctx context.Context, id int64) (bool, error) {
	var on bool
	err := e.o.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM engine_fingerprint_channels WHERE stream_id = $1)`, id).Scan(&on)
	return on, err
}

// SetMarked turns channel id's invisible mark on or off.
func (e *Engine) SetMarked(ctx context.Context, id int64, on bool, by string) error {
	var err error
	if on {
		_, err = e.o.Pool.Exec(ctx, `INSERT INTO engine_fingerprint_channels (stream_id, by_admin) VALUES ($1, $2) ON CONFLICT (stream_id) DO NOTHING`, id, by)
	} else {
		_, err = e.o.Pool.Exec(ctx, `DELETE FROM engine_fingerprint_channels WHERE stream_id = $1`, id)
	}
	if err == nil {
		e.fingerprintKick()
	}
	return err
}

// Overlays returns the visible fingerprints in force (of one channel; 0:
// all), soonest end first.
func (e *Engine) Overlays(ctx context.Context, streamID int64) ([]Overlay, error) {
	all, err := e.d.overlays(ctx, time.Now())
	if err != nil || streamID == 0 {
		return all, err
	}
	out := all[:0]
	for _, o := range all {
		if o.StreamID == streamID {
			out = append(out, o)
		}
	}
	return out, nil
}

// ErrTooManyOverlays: MaxOverlays are in force.
var ErrTooManyOverlays = errors.New("streamlink: too many visible fingerprints")

// SetOverlay starts or changes a visible fingerprint (o is checked by the
// caller; its text is cleaned again by the agent).
func (e *Engine) SetOverlay(ctx context.Context, o Overlay) error {
	tx, err := e.o.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// one at a time: the count below holds
	if _, err := tx.Exec(ctx, `LOCK TABLE engine_fingerprint_overlays IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM engine_fingerprint_overlays WHERE until > now() AND NOT (line_id = $1 AND stream_id = $2)`,
		o.LineID, o.StreamID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxOverlays {
		return ErrTooManyOverlays
	}
	if _, err := tx.Exec(ctx, `DELETE FROM engine_fingerprint_overlays WHERE until <= now()`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO engine_fingerprint_overlays (line_id, stream_id, text, size, position, opacity, period, visible, until, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (line_id, stream_id) DO UPDATE SET text = $3, size = $4, position = $5, opacity = $6, period = $7, visible = $8, until = $9,
			created_by = $10, created_at = now()`,
		o.LineID, o.StreamID, o.Text, o.Size, o.Position, o.Opacity, o.Period, o.Visible, o.Until, o.By); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	e.fingerprintKick()
	return nil
}

// RemoveOverlays ends the visible fingerprints of a channel (of one line
// when line is not 0); it returns how many.
func (e *Engine) RemoveOverlays(ctx context.Context, streamID, line int64) (int, error) {
	tag, err := e.o.Pool.Exec(ctx, `DELETE FROM engine_fingerprint_overlays WHERE stream_id = $1 AND ($2 = 0 OR line_id = $2) AND until > now()`, streamID, line)
	if err != nil {
		return 0, err
	}
	e.fingerprintKick()
	return int(tag.RowsAffected()), nil
}

// OverlayRuns returns what the servers report of the visible fingerprints
// (line, channel → per server).
func (e *Engine) OverlayRuns() map[[2]int64][]OverlayRun {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[[2]int64][]OverlayRun{}
	for id, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Overlays {
			k := [2]int64{int64(s.Line), int64(s.Channel)}
			out[k] = append(out[k], OverlayRun{Server: id, State: s.State, Viewers: s.Viewers, Error: s.Error})
		}
	}
	for _, runs := range out {
		sort.Slice(runs, func(i, j int) bool { return runs[i].Server < runs[j].Server })
	}
	return out
}

// OldServers counts the connected servers whose agent cannot mark yet
// (protocol before FingerprintProtocol).
func (e *Engine) OldServers() int {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, l := range e.live {
		if l.connected && now.Sub(l.repAt) <= reportFresh && l.rep.Protocol < FingerprintProtocol {
			n++
		}
	}
	return n
}

// fingerprintChannels is the set of channels with the mark on.
func (d db) fingerprintChannels(ctx context.Context) (map[int64]bool, error) {
	rows, err := d.pool.Query(ctx, `SELECT stream_id FROM engine_fingerprint_channels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// overlays lists the visible fingerprints in force at now.
func (d db) overlays(ctx context.Context, now time.Time) ([]Overlay, error) {
	rows, err := d.pool.Query(ctx, `SELECT line_id, stream_id, text, size, position, opacity, period, visible, until, created_by, created_at
		FROM engine_fingerprint_overlays WHERE until > $1 ORDER BY until, line_id, stream_id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Overlay
	for rows.Next() {
		var o Overlay
		if err := rows.Scan(&o.LineID, &o.StreamID, &o.Text, &o.Size, &o.Position, &o.Opacity, &o.Period, &o.Visible, &o.Until, &o.By, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
