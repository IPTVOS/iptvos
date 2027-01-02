package streamlink

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/events"
)

// The events of all channels and servers (Streams › Events, package events):
// the engine follows each started channel on each server through the reports
// and says when a problem begins and ends. Only a change is said, so a
// report in which nothing changed costs a comparison per started channel and
// writes nothing.

// EventSink takes the events (events.Recorder). Its methods never block.
type EventSink interface {
	Begin(ev events.Event)
	End(k events.Key, at time.Time)
	EndServer(server uint32, at time.Time)
	Note(ev events.Event, n int)
}

// The problems of a channel on a server, one bit each.
const (
	evDown uint8 = 1 << iota
	evBackup
	evFrozen
	evNoAudio
	evSilent
	evDamaged
	evSlow
)

var evKinds = []struct {
	bit  uint8
	kind string
}{{evDown, events.Down}, {evBackup, events.Backup}, {evFrozen, events.Frozen}, {evNoAudio, events.NoAudio},
	{evSilent, events.Silent}, {evDamaged, events.Damaged}, {evSlow, events.TranscodeSlow}}

// chanEvents is a channel on a server as the last report showed it.
type chanEvents struct {
	mask     uint8
	failures uint64
	uptime   int64
	gone     time.Time // since when no report shows it (zero: the last one did)
	down     time.Time // since when it is down (evDown)
}

// downHolds is how long a channel that did not play counts as down after
// its server stopped it (nobody waited for it): a player that tries again
// within this time goes on with the same problem.
const downHolds = 2 * time.Minute

func evMask(cs uplink.ChannelState, was uint8) uint8 {
	var m uint8
	switch cs.State {
	case uplink.ChannelDown:
		m |= evDown
	case uplink.ChannelRunning:
		if cs.Source > 0 {
			m |= evBackup
		}
		if q := cs.Quality; q != nil {
			if q.Frozen {
				m |= evFrozen
			}
			if q.NoAudio {
				m |= evNoAudio
			}
			if q.Silent {
				m |= evSilent
			}
		}
		if cs.Input != nil {
			m |= evDamaged
		}
		if cs.TranscodeSlow {
			m |= evSlow
		}
	default: // starting: a channel that was down and tries again is not playing yet
		m |= was & evDown
	}
	return m
}

// eventsReport notes what changed for the channels of a fresh report (e.mu held).
func (e *Engine) eventsReport(id uint32, l *lbLive, rep uplink.Report, now time.Time) {
	sink := e.o.Events
	if sink == nil || rep.Protocol < adminProtocol {
		return
	}
	l.lost = nil
	if l.events == nil {
		l.events = map[string]*chanEvents{}
	}
	seen := make(map[string]bool, len(rep.ChannelStates))
	for _, cs := range rep.ChannelStates {
		stream, ok := streamOf(cs.ID)
		if !ok || e.checkingIdle(cs, now) { // a check of a channel nobody watches: the stream health has its outcome
			continue
		}
		seen[cs.ID] = true
		c, had := l.events[cs.ID], true
		if c == nil {
			c, had = &chanEvents{}, false
			l.events[cs.ID] = c
		}
		info := e.chanInfo[cs.ID]
		mask := evMask(cs, c.mask)
		if diff := mask ^ c.mask; diff != 0 {
			for _, k := range evKinds {
				if diff&k.bit == 0 {
					continue
				}
				key := events.Key{Kind: k.kind, Stream: stream, Server: id}
				if mask&k.bit == 0 {
					sink.End(key, now)
					continue
				}
				ev := events.Event{Key: key, At: now}
				switch k.bit {
				case evDown:
					c.down = now
					ev.Provider, ev.Detail = info.provider(cs.FailedSource), cs.LastFailure
				case evBackup:
					ev.Provider, ev.Detail = info.provider(0), "source "+strconv.Itoa(cs.Source+1) // the provider whose main source is not playing
				default:
					ev.Provider = info.provider(cs.Source)
				}
				sink.Begin(ev)
			}
		}
		// a source failed and the channel connected again; a new start
		// (its uptime went back) counts from nothing
		if had && c.gone.IsZero() && cs.UptimeSeconds >= c.uptime && cs.Failures > c.failures {
			sink.Note(events.Event{Key: events.Key{Kind: events.Restart, Stream: stream, Server: id}, Provider: info.provider(cs.FailedSource),
				Detail: cs.LastFailure, At: now}, int(min(cs.Failures-c.failures, 1000)))
		}
		c.mask, c.failures, c.uptime, c.gone = mask, cs.Failures, cs.UptimeSeconds, time.Time{}
	}
	for key, c := range l.events {
		if seen[key] {
			continue
		}
		stream, _ := streamOf(key)
		_, exists := e.chanInfo[key]
		if c.gone.IsZero() {
			c.gone = now
			for _, k := range evKinds { // what only a playing channel has is over with it
				if c.mask&k.bit != 0 && k.bit != evDown {
					sink.End(events.Key{Kind: k.kind, Stream: stream, Server: id}, now)
				}
			}
			c.mask &= evDown
		}
		if c.mask == 0 || !exists || now.Sub(c.gone) > downHolds {
			if c.mask&evDown != 0 {
				sink.End(events.Key{Kind: events.Down, Stream: stream, Server: id}, now)
			}
			delete(l.events, key)
		}
	}
}

// eventsTick says which servers are away (the main loop; e.mu held). Saying
// it again changes nothing.
func (e *Engine) eventsTick(now time.Time) {
	sink := e.o.Events
	if sink == nil {
		return
	}
	for id, s := range e.servers {
		key := events.Key{Kind: events.ServerAway, Server: id}
		l := e.live[id]
		switch {
		case s.Status != StatusActive || s.CertFP == "": // cancelled, or waiting for its enrollment
			sink.End(key, now)
		case l != nil && l.connected:
			sink.End(key, now)
		default:
			since := e.started
			if l != nil && !l.lostAt.IsZero() {
				since = l.lostAt
			}
			if now.Sub(since) < awayGrace { // a reconnect (an agent's handover) is no event
				continue
			}
			sink.Begin(events.Event{Key: key, At: since})
			if l != nil && l.events != nil { // nobody knows how its channels do
				l.lost = map[string]time.Time{}
				for ch, c := range l.events {
					if c.mask&evDown != 0 {
						l.lost[ch] = c.down
					}
				}
				l.events = nil
				sink.EndServer(id, now)
			}
		}
	}
	for id := range e.eventSrv {
		if _, ok := e.servers[id]; !ok { // removed
			sink.End(events.Key{Kind: events.ServerAway, Server: id}, now)
			sink.EndServer(id, now)
			delete(e.eventSrv, id)
		}
	}
	for id := range e.servers {
		if e.eventSrv == nil {
			e.eventSrv = map[uint32]bool{}
		}
		e.eventSrv[id] = true
	}
}

// eventAlarm turns a recording or push alarm (recording.go: its key, and the
// state that raised it; "": it is over) into an event (e.mu held).
func (e *Engine) eventAlarm(key, state, detail string, now time.Time) {
	sink := e.o.Events
	if sink == nil {
		return
	}
	var k events.Key
	parts := strings.Split(key, "/")
	switch {
	case parts[0] == "rec" && len(parts) == 3:
		stream, ok := streamOf(parts[2])
		srv, err := strconv.ParseUint(parts[1], 10, 32)
		if !ok || err != nil {
			return
		}
		k = events.Key{Kind: events.RecordFailed, Stream: stream, Server: uint32(srv)}
	case (parts[0] == "norec" || parts[0] == "delay") && len(parts) == 2:
		stream, ok := streamOf(parts[1])
		if !ok {
			return
		}
		k = events.Key{Kind: events.RecordFailed, Stream: stream}
	case parts[0] == "push" && len(parts) == 2:
		stream := e.pushStream(parts[1])
		if stream == 0 {
			return
		}
		k = events.Key{Kind: events.PushFailed, Stream: stream}
	default:
		return
	}
	if state == "" {
		sink.End(k, now)
		return
	}
	sink.Begin(events.Event{Key: k, Detail: detail, At: now})
}

// pushStream is the channel a push belongs to (0: gone; e.mu held).
func (e *Engine) pushStream(pushID string) int64 {
	for ch, list := range e.pushes {
		for _, p := range list {
			if strconv.FormatInt(p.ID, 10) == pushID {
				stream, _ := streamOf(ch)
				return stream
			}
		}
	}
	return 0
}

// eventImportFailed notes a file the library could not import.
func (e *Engine) eventImportFailed(f *VODFile) {
	sink := e.o.Events
	if sink == nil || f.Home == nil {
		return
	}
	sink.Note(events.Event{Key: events.Key{Kind: events.ImportFailed, Server: *f.Home}, Detail: f.Name + ": " + f.Error, At: time.Now()}, 1)
}

// alarmDetail is what an alarm says went wrong, in the server's words.
func alarmDetail(args map[string]string) string {
	if s := args["state"]; s != "" {
		return s
	}
	return args["error"]
}

// AlertFacts is what the alert thresholds are checked against
// (events.Watcher); watched: the channels whose Plays it asks for.
func (e *Engine) AlertFacts(watched []int64) events.Facts {
	now := time.Now()
	f := events.Facts{Now: now, Plays: make(map[int64]bool, len(watched))}
	e.mu.Lock()
	names := make(map[uint32]string, len(e.servers))
	for id, s := range e.servers {
		names[id] = s.Name
	}
	e.mu.Unlock()
	e.reachFacts(&f, names)
	e.mu.Lock()
	defer e.mu.Unlock()
	type downAt struct {
		since time.Time
		known bool // a server that reports says so
	}
	down := map[string]downAt{}
	add := func(key string, since time.Time, known bool) {
		t, had := down[key]
		if !had || since.Before(t.since) {
			t.since = since
		}
		t.known = t.known || known
		down[key] = t
	}
	for id, s := range e.servers {
		if s.Status != StatusActive || s.CertFP == "" {
			continue
		}
		l := e.live[id]
		sl := events.ServerLoad{ID: id, Name: s.Name, CPU: -1, Memory: -1, Disk: -1, Traffic: -1}
		sl.Fresh = l != nil && l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh
		if l != nil {
			for key, c := range l.events {
				if c.mask&evDown != 0 {
					add(key, c.down, sl.Fresh)
				}
			}
			for key, since := range l.lost {
				add(key, since, false)
			}
		}
		if !sl.Fresh {
			f.Servers = append(f.Servers, sl)
			continue
		}
		if h := l.rep.Host; h != nil {
			sl.CPU = h.CPUPct
			if h.MemTotal > 0 {
				sl.Memory = 100 * float64(h.MemUsed) / float64(h.MemTotal)
			}
			if len(h.Disks) > 0 {
				sl.Disk = fullestDisk(h.Disks)
			}
		}
		if pct, ok := nicBusyPct(s, l.rep); ok {
			sl.Traffic = pct
		}
		f.Servers = append(f.Servers, sl)
		certs := slices.Clone(l.rep.NamedCerts)
		if c := l.rep.Cert; c != nil {
			certs = append(certs, *c)
		}
		for _, c := range certs {
			if len(c.Names) > 0 {
				f.Certs = append(f.Certs, events.Cert{ServerID: id, Server: s.Name, Name: c.Names[0], NotAfter: c.NotAfter})
			}
		}
	}
	for key, d := range down {
		if e.playsAnywhere(key, now) {
			continue
		}
		stream, _ := streamOf(key)
		info, ok := e.chanInfo[key]
		if !ok {
			continue
		}
		f.Down = append(f.Down, events.DownChannel{ID: stream, Name: info.Name, Provider: info.Provider, Since: d.since, Lost: !d.known})
	}
	for _, id := range watched {
		if key := chanID(id); e.chanInfo[key].Name != "" {
			f.Plays[id] = e.playsAnywhere(key, now)
		}
	}
	// the providers with a connection limit: what the servers hold of them
	used := map[int64]int{}
	for _, id := range e.providerServers(now) {
		for _, u := range e.live[id].rep.Providers {
			used[u.ID] += u.Conns
		}
	}
	for p, limit := range e.provMax {
		if limit > 0 {
			f.Providers = append(f.Providers, events.ProviderUse{ID: p, Used: used[p] + e.titlesOn(p), Max: limit})
		}
	}
	return f
}
