package streamlink

import (
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The statistics on 2.0 (#82): every 5 s the main loop samples the servers'
// fresh reports (viewers per server and channel, the lines, the rates) and
// adds the sample to the minute in progress; the statistics service takes
// each minute (StatMinute) and stores it like the 1.x samples (5-minute
// rows per server, viewer minutes and peaks per channel and day), so the
// charts and their retention stay as they are.

// statEvery is the sampling interval.
const statEvery = 5 * time.Second

// StatServer is a server's minute.
type StatServer struct {
	ID      uint32
	Name    string
	Main    bool // the panel's own server (its traffic is the panel host's)
	Viewers int  // peak
	OutKbps int  // average over the samples it reported in
	InKbps  int
}

// StatChannel is a channel's minute.
type StatChannel struct {
	ViewerMinutes int     // the viewers averaged over the minute's samples
	Peak          int     // at one sample, over all servers
	Starts        int     // sessions that began
	Lines         []int64 // the lines that watched it
}

// StatVOD is a line watching a library title in the minute.
type StatVOD struct {
	Line      int64
	ItemID    int64 // the movie, or the episode's series
	EpisodeID int64
}

// StatMinute is what the servers reported in one minute.
type StatMinute struct {
	Samples  int
	Viewers  int // peak sessions (live and VOD) at one sample
	Lines    int // peak distinct lines at one sample
	VOD      int // peak VOD sessions
	Servers  []StatServer
	Channels map[int64]StatChannel
	Watching []StatVOD
}

type statSrv struct {
	name     string
	main     bool
	viewers  int
	out, in  int64
	n, rated int
}

type statChan struct {
	sum, peak, starts int
	lines             map[int64]bool
}

// statMeter is the minute in progress (e.mu held).
type statMeter struct {
	last    time.Time
	samples int
	viewers int
	lines   int
	vod     int
	servers map[uint32]*statSrv
	chans   map[int64]*statChan
	watch   map[StatVOD]bool
	seen    map[string]bool // the sessions at the last sample: new ones are starts
}

// statSample adds a sample of the fresh reports when one is due (e.mu
// held: the main loop).
func (e *Engine) statSample(now time.Time) {
	m := &e.stat
	every := e.o.StatEvery
	if every <= 0 {
		every = statEvery
	}
	if !m.last.IsZero() && now.Sub(m.last) < every {
		return
	}
	m.last = now
	if m.servers == nil {
		m.servers, m.chans, m.watch = map[uint32]*statSrv{}, map[int64]*statChan{}, map[StatVOD]bool{}
	}
	m.samples++
	viewers, vod, lines := 0, 0, map[uint64]bool{}
	perChan := map[int64]int{}
	seen := map[string]bool{}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		s := e.servers[id]
		ss := m.servers[id]
		if ss == nil {
			ss = &statSrv{}
			m.servers[id] = ss
		}
		ss.name, ss.main = s.Name, s.Role == RoleMain
		ss.viewers = max(ss.viewers, len(l.rep.Sessions))
		ss.n++
		if l.rep.Protocol >= detailProtocol {
			ss.out += l.rep.OutBps
			ss.in += l.rep.InBps
			ss.rated++
		}
		for _, x := range l.rep.Sessions {
			if x.Line == PreviewLine {
				continue // a staff preview is no viewer
			}
			viewers++
			lines[x.Line] = true
			seen[x.Session] = true
			if x.Channel&uplink.VODChannel(0) != 0 {
				vod++
				n := int64(x.Channel &^ uplink.VODChannel(0))
				w := StatVOD{Line: int64(x.Line)}
				switch {
				case n >= vodEpisodeOffset:
					w.EpisodeID = n - vodEpisodeOffset
				case n >= vodMovieOffset:
					w.ItemID = n - vodMovieOffset
				}
				m.watch[w] = true
				continue
			}
			ch := int64(x.Channel)
			perChan[ch]++
			c := m.chans[ch]
			if c == nil {
				c = &statChan{lines: map[int64]bool{}}
				m.chans[ch] = c
			}
			c.lines[int64(x.Line)] = true
			if !m.seen[x.Session] {
				c.starts++
			}
		}
	}
	for ch, n := range perChan {
		c := m.chans[ch]
		c.sum += n
		c.peak = max(c.peak, n)
	}
	m.viewers, m.vod, m.lines = max(m.viewers, viewers), max(m.vod, vod), max(m.lines, len(lines))
	m.seen = seen
}

// StatMinute takes the samples since the last call (the statistics
// service, once a minute); Samples 0: nothing was sampled.
func (e *Engine) StatMinute() StatMinute {
	e.mu.Lock()
	m := &e.stat
	out := StatMinute{Samples: m.samples, Viewers: m.viewers, Lines: m.lines, VOD: m.vod, Channels: map[int64]StatChannel{}}
	for id, s := range m.servers {
		x := StatServer{ID: id, Name: s.name, Main: s.main, Viewers: s.viewers}
		if s.rated > 0 {
			x.OutKbps, x.InKbps = int(s.out/int64(s.rated)/1000), int(s.in/int64(s.rated)/1000)
		}
		out.Servers = append(out.Servers, x)
	}
	for id, c := range m.chans {
		sc := StatChannel{Peak: c.peak, Starts: c.starts}
		if m.samples > 0 {
			sc.ViewerMinutes = (c.sum + m.samples/2) / m.samples
		}
		for ln := range c.lines {
			sc.Lines = append(sc.Lines, ln)
		}
		sort.Slice(sc.Lines, func(i, j int) bool { return sc.Lines[i] < sc.Lines[j] })
		out.Channels[id] = sc
	}
	for w := range m.watch {
		out.Watching = append(out.Watching, w)
	}
	m.samples, m.viewers, m.lines, m.vod = 0, 0, 0, 0
	m.servers, m.chans, m.watch = nil, nil, nil
	e.mu.Unlock()
	sort.Slice(out.Servers, func(i, j int) bool { return out.Servers[i].ID < out.Servers[j].ID })
	// not under e.mu
	for i, w := range out.Watching { // an episode's series
		if w.EpisodeID != 0 {
			num := uint64(vodEpisodeOffset + w.EpisodeID)
			e.vod.mu.Lock()
			f, ok := e.vod.byNum[num]
			e.vod.mu.Unlock()
			if ok && f.ItemID != nil {
				out.Watching[i].ItemID = *f.ItemID
			} else {
				out.Watching[i].ItemID = e.seriesOf(num)
			}
		}
	}
	return out
}
