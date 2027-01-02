package streamlink

// Recording, catch-up and Minute Delay on the 2.0 engine (#31, phase 5 of
// docs/stream-engine.md): the channel's catch-up days (streams.archive_days)
// and Minute Delay (engine_channel_delay) go to the channel's timeshift
// server only, in its channel list (uplink protocol 5); its agent records
// and keeps the archive. The viewers of a delayed channel are sent there
// with a token, catch-up viewers to the server whose archive holds the
// span (archives stay where they were recorded when the role moves); the
// recording servers' reports (disk level, recorder state) raise health
// alarms once per state change.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

// recordProtocol is the first agent protocol that records on Main's word
// (the recording fields of the channel list).
const recordProtocol = 5

// recAlarmAfter: a recording problem is reported when it lasted this long
// (a recorder that restarts, a disk level that flaps for a moment and the
// start of the panel, before the servers reported, raise nothing).
const recAlarmAfter = 30 * time.Second

// maxDays is the engine's longest timeshift (record.Settings).
const maxDays = 365

// recSettings are a channel's catch-up days and Minute Delay.
type recSettings struct {
	Days     int    // streams.archive_days; 0: not recorded
	Delay    int    // minutes (engine_channel_delay)
	Fallback string // "live" or "stop"
}

// delay is the Minute Delay in force: only with catch-up, and shorter than
// it (as the engine bounds it).
func (r recSettings) delay() int {
	if r.Days <= 0 || r.Delay <= 0 {
		return 0
	}
	return min(r.Delay, min(r.Days, maxDays)*24*60-1)
}

// withRecording is lc with its recording settings, for the channel's
// timeshift server.
func withRecording(lc uplink.Channel, rs recSettings) uplink.Channel {
	if rs.Days <= 0 {
		return lc
	}
	lc.Record, lc.TimeshiftDays = true, min(rs.Days, maxDays)
	if d := rs.delay(); d > 0 {
		lc.MinuteDelay, lc.DelayFallback = d, rs.Fallback
	}
	return lc
}

// timeshiftOf is a channel's timeshift server in plans (the new plans),
// else in prev (the plans in force before: a channel whose lease is
// someone else's keeps its recording where it was); 0: none.
func timeshiftOf(plans, prev map[string]*seed.Plan, ch string) uint32 {
	p := plans[ch]
	if p == nil {
		p = prev[ch]
	}
	if p == nil || p.Timeshift == "" {
		return 0
	}
	return uint32(lbNum(p.Timeshift))
}

// defaultTimeshift is the timeshift server of a recorded channel without
// a pinned one (#31): the source server (preferred: is_source or the first
// of its list, 0 without a list) while it can record, else the server
// that records it now, else the first of the list that can record; 0: none
// can (the planner's own rule then). Only servers that record (protocol 5)
// count, and the recording does not wander with the servers' load.
func defaultTimeshift(preferred, current uint32, prio []uint32, records map[uint32]bool) uint32 {
	switch {
	case preferred != 0 && records[preferred]:
		return preferred
	case current != 0 && records[current] && slices.Contains(prio, current):
		return current
	}
	for _, id := range prio {
		if records[id] {
			return id
		}
	}
	return 0
}

// servable tells whether server id can take a viewer of channel ch now: it
// carries the channel, its stream is up, it has a play address, a fresh
// report of protocol 3 or later and does not drain (its agent for a
// restart, or the operator: Server.Drain, #145); Main like any other
// (takesPart, #69) (e.mu held).
func (e *Engine) servable(id uint32, ch string, now time.Time) bool {
	l, s := e.live[id], e.servers[id]
	// an agent before ViewerProtocol (K-251) gets no channel list and no
	// viewers from here
	return l != nil && l.carry[ch] && l.connected && takesPart(s) && s.PlayURL != "" && !l.rep.Draining && !s.Drain &&
		!l.repAt.IsZero() && l.rep.Protocol >= ViewerProtocol && now.Sub(l.repAt) <= reportFresh
}

// recordServer is channel ch's timeshift server when it can serve its
// recording now; 0: none (e.mu held).
func (e *Engine) recordServer(ch string, now time.Time) uint32 {
	id := timeshiftOf(nil, e.planView, ch)
	if id == 0 || !e.servable(id, ch, now) || e.live[id].rep.Protocol < recordProtocol {
		return 0
	}
	return id
}

// delayTarget is where a viewer of channel ch goes (e.mu held): only its
// timeshift server when the channel is delayed (0: any server); refused
// when it is delayed, the server cannot serve it and the fallback is stop.
func (e *Engine) delayTarget(ch string, now time.Time) (only uint32, refuse bool) {
	rs := e.chanInfo[ch].Rec
	if rs.delay() == 0 {
		return 0, false
	}
	if id := e.recordServer(ch, now); id != 0 {
		return id, false
	}
	return 0, rs.Fallback == "stop" // live on any server (the alarm is recordTick's)
}

// archiveServer is the server that serves channel ch's catch-up of
// [from, to) (unix ms; e.mu held). The archive does not move with the
// timeshift role (#31): each server keeps what it recorded and serves it
// until it expires, and its reports name the spans it holds. So the span
// goes to the server whose archive holds its start, the channel's
// timeshift server first; when none does (the start lies in a hole or
// before every archive), to the one that holds most of the span, else to
// the timeshift server. A server qualifies when it can take a catch-up
// viewer: connected, active, a play address, a fresh report of protocol 5
// or later, not draining, room and bandwidth for who; it need not carry the
// channel any more. 0: none, or every one that holds some of it is full.
func (e *Engine) archiveServer(ch string, from, to int64, who viewerAt, now time.Time) uint32 {
	cur := e.recordServer(ch, now)
	type rank struct {
		holds, cur bool // holds the start; is the timeshift server
		over       int64
	}
	less := func(a, b rank) bool {
		if a.holds != b.holds {
			return b.holds
		}
		if a.cur != b.cur {
			return b.cur
		}
		return a.over < b.over
	}
	var best uint32
	var br rank
	full := false
	for _, id := range slices.Sorted(maps.Keys(e.live)) {
		if !e.archiveTaker(id, now) {
			continue
		}
		// the timeshift server's own check is issue's
		noRoom := id != cur && e.noArchiveRoom(id, who, now)
		for _, x := range e.live[id].rep.Record.Archives {
			if x.Channel != ch || x.Last <= from || x.First >= to {
				continue
			}
			if noRoom {
				full = true
				continue
			}
			r := rank{holds: x.First <= from, cur: id == cur, over: min(x.Last, to) - max(x.First, from)}
			if best == 0 || less(br, r) {
				best, br = id, r
			}
		}
	}
	if best == 0 && !full {
		return cur
	}
	return best
}

// archiveServerFor is archiveServer for a viewer at from: when another
// server holds as much of the span and the servers' rules (prefer.go) put it
// before that one for the viewer, it is taken. The rules only choose between
// servers that hold the same; none is left out for its rule (e.mu held).
func (e *Engine) archiveServerFor(ch string, from, to int64, who viewerAt, at viewerPlace, now time.Time) uint32 {
	best := e.archiveServer(ch, from, to, who, now)
	if best == 0 || at.free {
		return best
	}
	// the range archiveServer would take: one that holds the start, else the longest
	span := func(id uint32) (holds bool, over int64) {
		l := e.live[id]
		if l == nil || l.rep.Record == nil {
			return false, 0
		}
		for _, x := range l.rep.Record.Archives {
			if x.Channel == ch && x.Last > from && x.First < to {
				h, o := x.First <= from, min(x.Last, to)-max(x.First, from)
				if h && !holds || h == holds && o > over {
					holds, over = h, o
				}
			}
		}
		return holds, over
	}
	holds, over := span(best)
	rank, pick := at.rank(e.servers[best]), best
	for _, id := range slices.Sorted(maps.Keys(e.live)) {
		r := at.rank(e.servers[id])
		if r >= rank || over == 0 || !e.archiveTaker(id, now) || e.noArchiveRoom(id, who, now) || !e.reachable(id, at.country, now) {
			continue
		}
		if h, o := span(id); h && !holds || h == holds && o >= over {
			rank, pick = r, id
		}
	}
	return pick
}

// archiveTaker: server id can take catch-up viewers now (e.mu held).
func (e *Engine) archiveTaker(id uint32, now time.Time) bool {
	l, s := e.live[id], e.servers[id]
	return l.connected && takesPart(s) && s.PlayURL != "" && !l.rep.Draining && !s.Drain && !l.repAt.IsZero() &&
		now.Sub(l.repAt) <= reportFresh && l.rep.Protocol >= recordProtocol && l.rep.Record != nil
}

// noArchiveRoom: server id has no place, or no bandwidth, left for who (e.mu
// held).
func (e *Engine) noArchiveRoom(id uint32, who viewerAt, now time.Time) bool {
	s := e.servers[id]
	return s.Capacity > 0 && e.viewersBeside(id, who, nil, now) >= s.Capacity || e.busyFor(id, who)
}

// TimeshiftURL sends a catch-up viewer of line to channel's recording: the
// server whose archive holds the span (archiveServer; the timeshift server
// unless the recording moved since), after the line's limit as for live
// (PlayURL), then the server's /timeshift/ URL with a token (the start as
// Unix seconds, the span in minutes, 1–1440). ErrNoServer when no server
// with the archive can be reached.
func (e *Engine) TimeshiftURL(ctx context.Context, lineID int64, maxConn int, ip string, ch int64, start time.Time, minutes int, hls bool) (dest string, limited bool, err error) {
	e.untilFree(ctx, lineID, maxConn, ip, uint64(ch), func() bool {
		dest, limited, err = e.timeshiftURL(ctx, lineID, maxConn, ip, ch, start, minutes, hls)
		return limited
	})
	return dest, limited, err
}

func (e *Engine) timeshiftURL(ctx context.Context, lineID int64, maxConn int, ip string, ch int64, start time.Time, minutes int, hls bool) (string, bool, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false, ErrBadIP
	}
	others := e.panelConnections(ctx, lineID, maxConn, ip)
	if maxConn > 0 && others >= maxConn {
		return "", true, nil
	}
	maxConn -= others // 0 of 0: no limit
	now := time.Now()
	minutes = max(1, min(minutes, 24*60))
	e.mu.Lock()
	defer e.mu.Unlock()
	// a channel whose providers are all disabled does not run, but what was
	// recorded of it plays (the caller checked its catch-up days); a stopped
	// one's too
	if e.chanInfo[chanID(ch)].Rec.Days <= 0 && !e.providerOff(ch) && !e.stoppedRec[ch] {
		return "", false, ErrNoServer
	}
	from := start.UnixMilli()
	place := e.placeOfViewer(lineID, e.viewerOf(lineID, addr.Unmap(), hls).country, addr.Unmap())
	only := e.archiveServerFor(chanID(ch), from, from+int64(minutes)*60_000, viewerFor(uint64(lineID), addr, ch), place, now)
	if only == 0 || e.stoppedRec[ch] && e.live[only].rep.Protocol < archiveProtocol { // its sessions would not be told from live ones and close
		return "", false, ErrNoServer
	}
	var lb uint32
	var tok string
	if only == e.recordServer(chanID(ch), now) {
		var limited bool
		if lb, tok, _, limited, err = e.issue(lineID, maxConn, ip, ch, only, now, true); limited || err != nil {
			return "", limited, err
		}
	} else { // a server that no longer records (or carries) the channel: its archive only
		addr = addr.Unmap()
		e.pruneTokens(now)
		var limited bool
		if limited, _ = e.overLimit(uint64(lineID), addr, ch, maxConn, now); limited {
			return "", true, nil
		}
		lb, tok = only, e.sign(uint64(lineID), ch, only, addr, now, true)
	}
	ext := ".ts"
	if hls {
		ext = ".m3u8"
	}
	base, ok := e.playBase(ctx, lb, e.viewerOf(lineID, addr.Unmap(), hls), now)
	if !ok {
		e.notSent()
		return "", false, ErrNoServer
	}
	if !playscheme.IsProbe(ctx) {
		e.takePlace(lineID, maxConn, addr.Unmap(), ch, playscheme.Agent(ctx), now)
	} else {
		e.notSent()
	}
	// the user and password in the path are not used with a token
	return base + "/timeshift/-/-/" + strconv.Itoa(minutes) + "/" +
		strconv.FormatInt(start.Unix(), 10) + "/" + strconv.FormatInt(ch, 10) + ext + "?t=" + url.QueryEscape(tok), false, nil
}

// ---- alarms ------------------------------------------------------------------

// recAlarm is one alarm's state: the state last notified ("": fine), the
// event that raised it, and the state seen now with when it began.
type recAlarm struct {
	shown, cand string
	since       time.Time
	raised      alert.Event
}

// recAlarms are the recording alarms (e.mu).
type recAlarms struct {
	// "disk/<lb>", "rec/<lb>/<ch>", "delay/<ch>", "norec/<ch>", "vodpin/<lb>", "vodfault/<lb>", "push/<push>"
	st        map[string]*recAlarm
	fallbacks map[string]uint64 // "<lb>/<ch>": the delay fallbacks last reported
}

// step feeds the state seen now ("": fine). ok: the state to show changed
// (it differs from the one shown and lasted after; also a return to fine,
// so an alarm does not flap); prev and raised are the state and event
// shown before.
func (a *recAlarms) step(key, state string, now time.Time, after time.Duration) (prev string, raised alert.Event, ok bool) {
	if a.st == nil {
		a.st = map[string]*recAlarm{}
	}
	s := a.st[key]
	if s == nil {
		if state == "" {
			return "", alert.Event{}, false
		}
		s = &recAlarm{}
		a.st[key] = s
	}
	if s.cand != state {
		s.cand, s.since = state, now
	}
	if s.cand == s.shown {
		if state == "" { // a problem that did not last: forgotten
			delete(a.st, key)
		}
		return "", alert.Event{}, false
	}
	if now.Sub(s.since) < after {
		return "", alert.Event{}, false
	}
	prev, raised = s.shown, s.raised
	s.shown = state
	if state == "" {
		delete(a.st, key)
	}
	return prev, raised, true
}

// resolvedKey is the all-clear of an alarm key.
func resolvedKey(key string) string {
	switch kind, _, _ := strings.Cut(key, "/"); kind {
	case "disk":
		return "notify.record_disk_ok"
	case "rec":
		return "notify.record_resumed"
	case "delay":
		return "notify.delay_restored"
	case "vodpin":
		return "notify.vod_pins_ok"
	case "vodfault":
		return "notify.vod_files_ok"
	case "push":
		return "notify.push_ok"
	}
	return "notify.record_server_back"
}

// readAlarms takes over the alarms open from before a restart, once.
func (e *Engine) readAlarms(ctx context.Context) {
	if e.alarmsRead {
		return
	}
	if err := e.loadAlarms(ctx); err != nil {
		if ctx.Err() == nil {
			e.log.Warn("open alarms not read", "err", err)
		}
		return
	}
	e.alarmsRead = true
}

// loadAlarms reads the open alarms: they end with an all-clear only
// (ResolveAfter -1), which the engine sends for those it knows of.
func (e *Engine) loadAlarms(ctx context.Context) error {
	rows, err := e.o.Pool.Query(ctx, `SELECT key, type, level, title_key, args, link FROM ops_incidents
		WHERE state <> 'resolved' AND (key = $1 OR key ~ '^(disk|rec|delay|norec|vodpin|vodfault|push)/')`, certIncident)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ev alert.Event, err error) {
		err = row.Scan(&ev.Incident, &ev.Type, &ev.Level, &ev.Key, &ev.Args, &ev.Link)
		ev.ResolveAfter = -1
		return ev, err
	})
	if err != nil {
		return err
	}
	st, cert := map[string]*recAlarm{}, false
	for _, ev := range list {
		if ev.Incident == certIncident {
			cert = true
			continue
		}
		state := alarmState(ev)
		st[ev.Incident] = &recAlarm{shown: state, cand: state, raised: ev}
	}
	e.mu.Lock()
	e.recAl.st = st
	e.mu.Unlock()
	if cert {
		e.certMu.Lock()
		e.cs.alarmed = true
		e.certMu.Unlock()
	}
	return nil
}

// alarmState is the state recordTick raised ev for.
func alarmState(ev alert.Event) string {
	switch kind, _, _ := strings.Cut(ev.Incident, "/"); kind {
	case "disk":
		return strings.TrimPrefix(ev.Key, "notify.record_disk_")
	case "rec":
		if s := recFailure(ev.Args["state"]); s != "" {
			return s
		}
	case "vodpin":
		return "too_big"
	case "vodfault":
		return "faulty"
	case "push":
		return strings.TrimPrefix(ev.Key, "notify.push_")
	}
	return "unavailable"
}

// recFailure is what is wrong with a recorder in state ("": nothing).
func recFailure(state string) string {
	switch kind, _, _ := strings.Cut(state, ":"); kind {
	case "recording", "starting", "elsewhere", "stopped":
		if strings.HasPrefix(state, "stopped:") { // disk full, Main away: a failure
			return "stopped"
		}
		return ""
	default:
		return kind
	}
}

// recordTick raises and clears the recording alarms from the servers'
// newest reports and the recorded channels' plans (the main loop). With
// the 2.0 engine not in use nothing is raised (and what was is cleared).
func (e *Engine) recordTick(now time.Time) {
	after := e.o.RecordAlarmAfter
	if after <= 0 {
		after = recAlarmAfter
	}
	var evs []alert.Event
	e.mu.Lock()
	if e.lastBuild.IsZero() { // the channels are not read yet: that is no all-clear
		e.mu.Unlock()
		return
	}
	a := &e.recAl
	seen := map[string]bool{}
	// set feeds a state; a new problem's event comes from build, the
	// all-clear from the event that raised it
	set := func(key, state string, wait time.Duration, build func() alert.Event) {
		prev, raised, ok := a.step(key, state, now, wait)
		switch {
		case !ok:
		case state != "":
			ev := build()
			ev.Type, ev.Incident, ev.ResolveAfter = alert.TypeHealth, key, -1
			a.st[key].raised = ev
			evs = append(evs, ev)
			e.eventAlarm(key, state, alarmDetail(ev.Args), now)
		case prev != "":
			e.eventAlarm(key, "", "", now)
			ev := raised
			ev.Level, ev.Key, ev.Dedupe, ev.Window = alert.LevelResolved, resolvedKey(key), "", 0
			if strings.HasPrefix(key, "push/") && !seen[key] { // switched off or deleted: not sent again
				ev.Key = "notify.push_off"
			}
			evs = append(evs, ev)
		}
	}
	srvName := func(id uint32) string {
		if s, ok := e.servers[id]; ok && s.Name != "" {
			return s.Name
		}
		return "#" + lbID(id)
	}
	chName := func(ch string) string {
		if c, ok := e.chanInfo[ch]; ok && c.Name != "" {
			return c.Name
		}
		return ch
	}
	chLink := func(ch string) string { return "/channels/" + strings.TrimPrefix(ch, "c") }
	for id, s := range e.servers {
		if s.Status != StatusActive {
			continue // its alarms are cleared below
		}
		l := e.live[id]
		if l == nil || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			// no fresh word from it: its alarms stay as they are
			for k := range a.st {
				if k == "disk/"+lbID(id) || k == "vodpin/"+lbID(id) || k == "vodfault/"+lbID(id) || strings.HasPrefix(k, "rec/"+lbID(id)+"/") {
					seen[k] = true
				}
			}
			continue
		}
		// pinned VOD files larger than the server's cache (#71): never fetched
		pins := ""
		if v := l.rep.VOD; v != nil && len(v.PinsTooBig) > 0 {
			pins = "too_big"
		}
		pinKey := "vodpin/" + lbID(id)
		seen[pinKey] = true
		set(pinKey, pins, after, func() alert.Event {
			return alert.Event{Level: alert.LevelWarning, Key: "notify.vod_pins_too_big", Link: "/libraries",
				Args: map[string]string{"server": srvName(id), "count": strconv.Itoa(len(l.rep.VOD.PinsTooBig))}}
		})
		// files of its library with something wrong (vodfault.go)
		faulty := ""
		if v := l.rep.VOD; v != nil && len(v.Faults) > 0 {
			faulty = "faulty"
		}
		faultKey := "vodfault/" + lbID(id)
		seen[faultKey] = true
		set(faultKey, faulty, after, func() alert.Event {
			return alert.Event{Level: alert.LevelWarning, Key: "notify.vod_files_faulty", Link: "/vod",
				Args: map[string]string{"server": srvName(id), "count": strconv.Itoa(len(l.rep.VOD.Faults))}}
		})
		rec := l.rep.Record
		disk := ""
		if rec != nil {
			switch {
			case rec.DiskErr != "":
				disk = "error"
			case rec.Disk == "warn" || rec.Disk == "prune" || rec.Disk == "stop":
				disk = rec.Disk
			}
		}
		key := "disk/" + lbID(id)
		seen[key] = true
		set(key, disk, after, func() alert.Event {
			args := map[string]string{"server": srvName(id), "used": strconv.FormatFloat(rec.UsedPct, 'f', 0, 64),
				"free": strconv.FormatFloat(float64(rec.Free)/(1<<30), 'f', 1, 64), "error": rec.DiskErr}
			lvl := alert.LevelCritical
			if disk == "warn" || disk == "prune" {
				lvl = alert.LevelWarning
			}
			return alert.Event{Level: lvl, Key: "notify.record_disk_" + disk, Args: args, Link: "/servers"}
		})
		if rec == nil {
			continue
		}
		for _, c := range rec.Channels {
			state := recFailure(c.State)
			key := "rec/" + lbID(id) + "/" + c.Channel
			seen[key] = true
			set(key, state, after, func() alert.Event {
				return alert.Event{Level: alert.LevelCritical, Key: "notify.record_failed", Link: chLink(c.Channel),
					Args: map[string]string{"server": srvName(id), "channel": chName(c.Channel), "state": c.State}}
			})
			fk := lbID(id) + "/" + c.Channel
			if a.fallbacks == nil {
				a.fallbacks = map[string]uint64{}
			}
			if last, ok := a.fallbacks[fk]; ok && c.DelayFallbacks > last {
				evs = append(evs, alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Key: "notify.delay_fallback",
					Args: map[string]string{"server": srvName(id), "channel": chName(c.Channel)}, Link: chLink(c.Channel),
					Dedupe: "delay_fallback/" + fk, Window: time.Hour})
			}
			a.fallbacks[fk] = c.DelayFallbacks
		}
	}
	// recorded channels without a server that can record them (offline,
	// an agent before protocol 5); for a delayed one the viewers' fallback
	for ch, info := range e.chanInfo {
		if info.Rec.Days <= 0 || len(e.chanSrc[ch]) == 0 { // its providers are disabled: it is not to run
			continue
		}
		state := ""
		if e.recordServer(ch, now) == 0 {
			state = "unavailable"
		}
		args := map[string]string{"channel": info.Name, "fallback": info.Rec.Fallback}
		if info.Rec.delay() > 0 {
			key := "delay/" + ch
			seen[key] = true
			set(key, state, after, func() alert.Event {
				k := "notify.delay_no_server_live"
				if info.Rec.Fallback == "stop" {
					k = "notify.delay_no_server_stop"
				}
				return alert.Event{Level: alert.LevelCritical, Key: k, Args: args, Link: chLink(ch)}
			})
			continue
		}
		key := "norec/" + ch
		seen[key] = true
		set(key, state, after, func() alert.Event {
			return alert.Event{Level: alert.LevelCritical, Key: "notify.record_no_server", Args: args, Link: chLink(ch)}
		})
	}
	e.pushAlarms(now, after, seen, set)
	// what is gone (a server cancelled or removed, a channel no longer
	// recorded or delayed, the engine not in use) is fine again at once
	var gone []string
	for k := range a.st {
		if !seen[k] {
			gone = append(gone, k)
		}
	}
	sort.Strings(gone)
	for _, k := range gone {
		set(k, "", 0, nil)
	}
	for fk := range a.fallbacks {
		lb, ch, _ := strings.Cut(fk, "/")
		if !seen["rec/"+lb+"/"+ch] {
			delete(a.fallbacks, fk)
		}
	}
	e.mu.Unlock()
	for _, ev := range evs {
		e.log.Warn("recording alarm", "key", ev.Key, "level", ev.Level, "args", ev.Args)
		alert.Send(e.o.Notify, ev)
	}
}

// recordInfo fills in channel id's recording server for the editor.
func (e *Engine) recordInfo(id int64, c *delayConf) {
	now := time.Now()
	ch := chanID(id)
	e.mu.Lock()
	defer e.mu.Unlock()
	pin := e.confs[id].Timeshift
	c.RecordServer = timeshiftOf(nil, e.planView, ch) // the chosen one away: another records meanwhile
	if c.RecordServer == 0 {
		c.RecordServer = pin
	}
	c.RecordPinned = pin != 0 && c.RecordServer == pin
	if s, ok := e.servers[c.RecordServer]; ok {
		c.RecordServerName = s.Name
	}
	c.RecordReady = c.RecordServer != 0 && e.recordServer(ch, now) == c.RecordServer
}

// ---- admin API: Minute Delay -----------------------------------------------------

var errBadDelay = fmt.Errorf("%w: minute delay", errBadChannel)

// delayConf is a channel's Minute Delay as the admin API shows it.
type delayConf struct {
	MinuteDelay   int    `json:"minute_delay"`
	DelayFallback string `json:"delay_fallback"`
	ArchiveDays   int    `json:"archive_days"` // the channel's catch-up: the delay must be shorter
	// The channel's recording server in the plan in force (0: none),
	// whether it was chosen (the channel's timeshift server) or follows the
	// default, and whether it can record now (usable, protocol 5).
	RecordServer     uint32 `json:"record_server"`
	RecordServerName string `json:"record_server_name,omitempty"`
	RecordPinned     bool   `json:"record_pinned"`
	RecordReady      bool   `json:"record_ready"`
}

func (d db) delayConf(ctx context.Context, id int64) (delayConf, bool, error) {
	var c delayConf
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(d.minute_delay, 0), COALESCE(d.delay_fallback, 'live'), s.archive_days
		FROM streams s LEFT JOIN engine_channel_delay d ON d.stream_id = s.id WHERE s.id = $1 AND s.stream_type = 'live'`, id).
		Scan(&c.MinuteDelay, &c.DelayFallback, &c.ArchiveDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (d db) setDelay(ctx context.Context, id int64, minutes int, fallback string) error {
	if minutes == 0 && fallback == "live" {
		_, err := d.pool.Exec(ctx, `DELETE FROM engine_channel_delay WHERE stream_id = $1`, id)
		return err
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO engine_channel_delay (stream_id, minute_delay, delay_fallback) VALUES ($1, $2, $3)
		ON CONFLICT (stream_id) DO UPDATE SET minute_delay = $2, delay_fallback = $3, updated_at = now()`, id, minutes, fallback)
	return err
}

func (a api) delay(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, ok, err := a.e.d.delayConf(r.Context(), id)
	if err != nil || !ok {
		a.fail(w, r, cmpErr(err, errNotFound))
		return
	}
	a.e.recordInfo(id, &c)
	httpx.JSON(w, http.StatusOK, c)
}

// setDelay: PUT {minute_delay, delay_fallback}. The delay needs the
// channel's catch-up and must be shorter than it (minutes < days × 1440).
func (a api) setDelay(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in delayConf
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
		a.fail(w, r, errBadDelay)
		return
	}
	if err := a.e.SetDelay(r.Context(), id, in.MinuteDelay, in.DelayFallback); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.Replan(r.Context())
	a.delay(w, r)
}

// ErrBadDelay: a Minute Delay that is not one, or not shorter than the
// channel's catch-up.
var ErrBadDelay = errBadDelay

// SetDelay stores channel id's Minute Delay by the rules of PUT …/delay
// (fallback "": live). The servers hear of it with the next plan: the
// caller replans, once for many channels.
func (e *Engine) SetDelay(ctx context.Context, id int64, minutes int, fallback string) error {
	if fallback == "" {
		fallback = "live"
	}
	cur, ok, err := e.d.delayConf(ctx, id)
	if err != nil || !ok {
		return cmpErr(err, errNotFound)
	}
	if minutes < 0 || (fallback != "live" && fallback != "stop") ||
		(minutes > 0 && minutes >= min(cur.ArchiveDays, maxDays)*24*60) {
		return errBadDelay
	}
	return e.d.setDelay(ctx, id, minutes, fallback)
}
