package streamlink

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The start history and the stream health on 2.0 (#82): the panel follows
// each channel on each server through the reports (protocol 7). A channel
// that appears (or whose uptime went back) started; its first "running" is
// a start that worked, a "down" one that failed with the agent's words;
// running again after down is noted too. The source failures the reports
// count go to the stream health (unstable channels, a dead channel's alarm).
// Writing happens in the main loop, never under e.mu.

// HealthSink takes the channels' source failures (package streamhealth).
type HealthSink interface {
	// SourceFailures: n failures of source (0 the primary) of channel id.
	// plays: it plays all the same, on another source or another server;
	// down: it plays nowhere and every source of it rests after failing (n
	// may be 0: a report that shows it without a new failure).
	SourceFailures(id int64, source, n int, plays, down bool)
	// ChannelPlays: channel id started to play, from source.
	ChannelPlays(id int64, source int)
}

// SetHealth plugs in the stream health (nil: none).
func (e *Engine) SetHealth(h HealthSink) {
	e.mu.Lock()
	e.health = h
	e.mu.Unlock()
}

// chanTrack is a channel on one server as the last report showed it.
type chanTrack struct {
	uptime   int64
	failures uint64
	outcome  byte // 0 nothing noted yet, 'o' running noted, 'f' down noted
	plays    bool // a source plays
	down     bool // every source rests
}

type trackKey struct {
	lb  uint32
	key string
}

// startEvent is a start attempt to note.
type startEvent struct {
	stream int64
	server uint32 // 0: none
	ok     bool
	reason string
	detail string
	at     time.Time
}

// failEvent is source failures to pass to the stream health.
type failEvent struct {
	stream int64
	source int
	n      int
	plays  bool // it plays (n 0: it just started to)
	down   bool
}

// maxEvents caps what waits for the main loop (a burst of reports while the
// database is slow).
const maxEvents = 10000

// trackReport follows the channels of a fresh report (e.mu held).
func (e *Engine) trackReport(id uint32, l *lbLive, rep uplink.Report, now time.Time) {
	if rep.Protocol < adminProtocol {
		return
	}
	// the first report this panel process sees of the server: what runs
	// there started before (a panel restart), its starts and failures were
	// noted then
	baseline := l.tracks == nil
	if baseline {
		l.tracks = map[string]*chanTrack{}
	}
	seen := map[string]bool{}
	for _, cs := range rep.ChannelStates {
		stream, ok := streamOf(cs.ID)
		if !ok {
			continue
		}
		if cs.Reason == ReasonServerFull { // it was not started there: no source failed, and a viewer may start it
			delete(l.outs, cs.ID)
			continue
		}
		seen[cs.ID] = true
		t := l.tracks[cs.ID]
		if t == nil || cs.UptimeSeconds < t.uptime { // a new start
			t = &chanTrack{}
			l.tracks[cs.ID] = t
		}
		t.uptime = cs.UptimeSeconds
		played, wasDown := t.plays, t.down
		t.plays = cs.State == uplink.ChannelRunning
		if t.plays {
			delete(l.outs, cs.ID)
		} else if cs.State == uplink.ChannelDown {
			o := l.outs[cs.ID]
			if now.Sub(o.seen) > outHolds {
				o.since = now
			}
			o.seen = now
			if l.outs == nil {
				l.outs = map[string]outMark{}
			}
			l.outs[cs.ID] = o
		}
		t.down = cs.State == uplink.ChannelDown && cs.Reason == uplink.ReasonBreakerOpen
		var fail *failEvent
		if n := cs.Failures - t.failures; !baseline && cs.Failures > t.failures {
			fail = &failEvent{stream: stream, source: cs.FailedSource, n: int(min(n, 100))}
		} else if t.down && !wasDown { // the report before it had its last failure already
			fail = &failEvent{stream: stream, source: cs.FailedSource}
		}
		if fail != nil && !e.checkingIdle(cs, now) {
			fail.plays = e.playsAnywhere(cs.ID, now)
			fail.down = t.down && !fail.plays
			e.noteFail(*fail)
		}
		if t.plays && !played && !baseline && !e.checkingIdle(cs, now) {
			e.noteFail(failEvent{stream: stream, source: cs.Source, plays: true})
		}
		if baseline {
			t.failures = cs.Failures
			switch cs.State {
			case uplink.ChannelRunning:
				t.outcome = 'o'
			case uplink.ChannelDown:
				t.outcome = 'f'
			}
			continue
		}
		t.failures = cs.Failures
		var ev *startEvent
		switch {
		case cs.State == uplink.ChannelRunning && t.outcome != 'o':
			t.outcome = 'o'
			ev = &startEvent{stream: stream, server: id, ok: true, at: now}
		case cs.State == uplink.ChannelDown && t.outcome != 'f':
			t.outcome = 'f'
			ev = &startEvent{stream: stream, server: id, reason: failureReason(cs.LastFailure), detail: cs.LastFailure, at: now}
		}
		if ev != nil {
			e.outcomes[trackKey{id, cs.ID}] = *ev
			if len(e.starts) < maxEvents {
				e.starts = append(e.starts, *ev)
			}
		}
	}
	for k := range l.tracks {
		if !seen[k] { // stopped here: the next start is a new one
			delete(l.tracks, k)
		}
	}
	for k, o := range l.outs {
		if now.Sub(o.seen) > outHolds {
			delete(l.outs, k)
		}
	}
}

// playsAnywhere: a server's last report shows channel key playing (e.mu held).
func (e *Engine) playsAnywhere(key string, now time.Time) bool {
	for _, l := range e.live {
		if t := l.tracks[key]; t != nil && t.plays && l.connected && now.Sub(l.repAt) <= reportFresh {
			return true
		}
	}
	return false
}

// noteFail queues what the stream health is to know (e.mu held).
func (e *Engine) noteFail(ev failEvent) {
	if len(e.fails) < maxEvents {
		e.fails = append(e.fails, ev)
	}
}

// noteStart queues an attempt the panel made itself (a control that did not
// go out, no server).
func (e *Engine) noteStart(ev startEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.starts) < maxEvents {
		e.starts = append(e.starts, ev)
	}
}

// flushStarts writes the queued attempts and passes the failures on, in the
// background so a slow database never holds the main loop up; one at a
// time (the main loop).
func (e *Engine) flushStarts(ctx context.Context) {
	if !e.flushing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer e.flushing.Store(false)
		e.flushStartsNow(ctx)
	}()
}

func (e *Engine) flushStartsNow(ctx context.Context) {
	e.mu.Lock()
	starts, fails, h := e.starts, e.fails, e.health
	e.starts, e.fails = nil, nil
	for k, o := range e.outcomes {
		if time.Since(o.at) > time.Hour {
			delete(e.outcomes, k)
		}
	}
	e.mu.Unlock()
	for _, ev := range starts {
		if err := e.d.noteStart(ctx, ev); err != nil && ctx.Err() == nil {
			e.log.Warn("start attempt not noted", "channel", ev.stream, "err", err)
		}
	}
	if h != nil {
		for _, f := range fails {
			if f.plays && f.n == 0 {
				h.ChannelPlays(f.stream, f.source)
			} else {
				h.SourceFailures(f.stream, f.source, f.n, f.plays, f.down)
			}
		}
	}
}

// StartsOf lists channel id's start attempts on the stream servers, newest
// first (the channel editor's start history).
func (e *Engine) StartsOf(ctx context.Context, id int64) ([]store.StartAttempt, error) {
	return e.d.starts(ctx, `WHERE a.stream_id = $1 ORDER BY a.at DESC, a.id DESC`, id)
}

// FailedStarts lists, per channel and server, the last attempt since t when
// it failed (the stream health's list), by channel and newest first.
func (e *Engine) FailedStarts(ctx context.Context, since time.Time) ([]store.StartAttempt, error) {
	return e.d.starts(ctx, `JOIN (SELECT DISTINCT ON (stream_id, COALESCE(server_id, 0)) id FROM engine_start_attempts WHERE at >= $1
		ORDER BY stream_id, COALESCE(server_id, 0), at DESC, id DESC) last ON last.id = a.id
		WHERE NOT a.ok ORDER BY a.stream_id, a.at DESC`, since)
}

// startsKept is how many attempts a channel keeps.
const startsKept = 30

// noteStart writes an attempt: the same outcome as the server's last one
// for the channel counts as a repeat.
func (d db) noteStart(ctx context.Context, ev startEvent) error {
	var server *int32
	if ev.server != 0 {
		s := int32(ev.server)
		server = &s
	}
	tag, err := d.pool.Exec(ctx, `
		WITH cur AS (
			SELECT id, ok, reason, detail FROM engine_start_attempts
			WHERE stream_id = $1 AND server_id IS NOT DISTINCT FROM $2 ORDER BY at DESC, id DESC LIMIT 1
		), same AS (
			UPDATE engine_start_attempts t SET at = $6, repeats = t.repeats + 1 FROM cur
			WHERE t.id = cur.id AND cur.ok = $3 AND cur.reason = $4 AND cur.detail = $5
			RETURNING t.id
		)
		INSERT INTO engine_start_attempts (stream_id, server_id, ok, reason, detail, at, since)
		SELECT $1, $2, $3, $4, $5, $6, $6 WHERE NOT EXISTS (SELECT 1 FROM same)
			AND EXISTS (SELECT 1 FROM streams WHERE id = $1)
			AND ($2::int IS NULL OR EXISTS (SELECT 1 FROM engine_servers WHERE id = $2))`,
		ev.stream, server, ev.ok, ev.reason, cut(ev.detail, 300), ev.at)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, err = d.pool.Exec(ctx, `DELETE FROM engine_start_attempts WHERE stream_id = $1 AND id NOT IN (
		SELECT id FROM engine_start_attempts WHERE stream_id = $1 ORDER BY at DESC, id DESC LIMIT $2)`, ev.stream, startsKept)
	return err
}

func (d db) starts(ctx context.Context, where string, args ...any) ([]store.StartAttempt, error) {
	rows, err := d.pool.Query(ctx, `SELECT a.stream_id, COALESCE(a.server_id, -1), COALESCE(s.name, ''), a.at, a.since, a.repeats, a.ok, a.reason, a.detail
		FROM engine_start_attempts a LEFT JOIN engine_servers s ON s.id = a.server_id `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.StartAttempt{}
	for rows.Next() {
		var a store.StartAttempt
		if err := rows.Scan(&a.StreamID, &a.Server, &a.ServerName, &a.At, &a.Since, &a.Repeats, &a.OK, &a.Reason, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// cut shortens s to n runes.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

var statusRe = regexp.MustCompile(`status (\d{3})`)

// failureReason sorts an agent's source failure (source.Error's words, a
// redacted Go error) into the panel's start reasons (store.Start*).
func failureReason(msg string) string {
	m := strings.ToLower(msg)
	if s := statusRe.FindStringSubmatch(m); s != nil {
		code, _ := strconv.Atoi(s[1])
		switch {
		case code == 401:
			return store.StartProviderAuth
		case code == 403:
			return store.StartProviderForbidden
		case code == 429:
			return store.StartProviderRateLimit
		case code == 404 || code == 410:
			return store.StartSourceGone
		case code >= 500:
			return store.StartSourceServerError
		case code >= 400:
			return store.StartSourceHTTP
		}
	}
	switch {
	case strings.Contains(m, "no such host") || strings.Contains(m, "server misbehaving") || strings.Contains(m, "no address for"):
		return store.StartSourceDNS
	case strings.Contains(m, "connection refused") || strings.Contains(m, "connection reset") ||
		strings.Contains(m, "no route to host") || strings.Contains(m, "network is unreachable"):
		return store.StartSourceRefused
	case strings.Contains(m, "timeout") || strings.Contains(m, "deadline exceeded") || strings.Contains(m, "stall"):
		return store.StartSourceTimeout
	case strings.Contains(m, "no supported track") || strings.Contains(m, "no usable media"):
		return store.StartDemuxFailed
	}
	return store.StartIngestFailed
}

// outMark is a channel whose sources fail on a server: from the first report
// that said so to the latest.
type outMark struct{ since, seen time.Time }

const (
	// outAfter is how long a channel's sources have failed before its new
	// viewers see a clip instead of waiting for it.
	outAfter = 20 * time.Second
	// outHolds is how long that counts after the last such report: a source
	// that is tried again in between shows as starting. Nobody waits for the
	// channel meanwhile, so it may stop; its next viewer then starts it.
	outHolds = time.Minute
)

// ChannelOut: every server that could play channel id now has tried for a
// while, and no source of it plays.
func (e *Engine) ChannelOut(id int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now, key, out := time.Now(), chanID(id), false
	for _, lb := range e.orders[key] {
		if !e.servable(lb, key, now) {
			continue
		}
		o := e.live[lb].outs[key]
		if now.Sub(o.seen) > outHolds || o.seen.Sub(o.since) < outAfter {
			return false // it plays there, or may
		}
		out = true
	}
	return out
}
