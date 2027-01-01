package notify

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Channel report: with hundreds or thousands of channels, one message and one
// incident per channel problem drowns everything else. The problems of single
// channels (frozen, looping, on a backup source, down …) are counted instead,
// and every Interval one report goes out – one message and one note on one
// incident ("stream_digest") – listing the channels with at least Threshold
// problems in the last hour, and every channel that is down right now. A
// channel with a single hiccup is not listed. The incident closes when a
// report finds nothing. Interval 0: every problem is sent at once, as before.

// DigestSettings: Settings › Notifications (setting notify.stream_digest).
type DigestSettings struct {
	Interval  int `json:"interval"`  // minutes between reports; 0 = off
	Threshold int `json:"threshold"` // problems in the last hour that make a channel listed
}

const (
	digestSetting  = "notify.stream_digest"
	digestKey      = "stream_digest"
	digestWindow   = time.Hour
	digestEpisode  = 5 * time.Minute // the same problem of a channel counts once per this
	digestListMax  = 15              // channels named in a message (all are in the incident note)
	digestCritDown = 10              // this many channels down at once: a critical report
	digestCritBad  = 50              // or this many listed
)

// DefaultDigest: on, every 30 minutes, 5 problems an hour.
var DefaultDigest = DigestSettings{Interval: 30, Threshold: 5}

// DigestIntervals are the choices offered.
var DigestIntervals = []int{0, 15, 30, 60, 120}

type chanStat struct {
	name, link string
	hits       []chanHit            // counted problems (one per kind and episode)
	last       map[string]time.Time // kind -> last counted
	kinds      map[string]int       // kind -> count in the window (collect)
	down       bool                 // down now (all sources failed / dead), until it plays again
}

type chanHit struct {
	at   time.Time
	kind string
}

type digest struct {
	mu       sync.Mutex
	on       bool                 // reports are on (the setting, read every minute)
	chans    map[string]*chanStat // link -> stat
	listed   map[string]bool      // listed in the last report (new ones are marked)
	lastSent time.Time
	day      map[string]*dayStat // link -> the channel since the last daily e-mail (daily.go)
	daySince time.Time
	dayDirty map[string]bool // links that changed since the day was last saved
	dayWhole bool            // the saved day is another one: write all of it
}

// DigestConfig reads the setting (defaults when unset or invalid).
func (s *Service) DigestConfig(ctx context.Context) DigestSettings {
	d := DefaultDigest
	if raw, err := s.st.Setting(ctx, digestSetting, ""); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &d)
	}
	ok := false
	for _, v := range DigestIntervals {
		ok = ok || v == d.Interval
	}
	if !ok {
		d.Interval = DefaultDigest.Interval
	}
	if d.Threshold < 1 || d.Threshold > 1000 {
		d.Threshold = DefaultDigest.Threshold
	}
	return d
}

// SetDigestConfig stores the setting.
func (s *Service) SetDigestConfig(ctx context.Context, d DigestSettings) error {
	b, _ := json.Marshal(d)
	err := s.st.SetSetting(ctx, digestSetting, string(b))
	if err == nil {
		s.dg.mu.Lock()
		s.dg.on = d.Interval > 0
		s.dg.mu.Unlock()
	}
	return err
}

// channelEvent: a problem (or recovery) of one channel – these go to the report.
func channelEvent(ev Event) bool {
	return ev.Type == TypeStream && strings.HasPrefix(ev.Link, "/channels") && (ev.Args["stream"] != "" || ev.Args["streams"] != "")
}

// eventKind: the short name of a channel event (its i18n key without "notify.stream_").
func eventKind(key string) string {
	k := strings.TrimPrefix(key, "notify.")
	k = strings.TrimPrefix(k, "streams_")
	return strings.TrimPrefix(k, "stream_")
}

// countedInWindow: a check that looks back further than the report does (an
// unstable channel: its failures of the last hours) repeats its event as long
// as they are in its window. Those are no new problems, they count once per
// window. What has a window of up to an hour (frozen, looping) goes on right
// now and counts per episode; down and playing again always pass.
func (s *Service) countedInWindow(ev Event) bool {
	if ev.Repeat || ev.Dedupe == "" || ev.Window <= digestWindow || ev.Level == LevelResolved {
		return false
	}
	if k := eventKind(ev.Key); k == "down" || k == "dead" {
		return false
	}
	key := "count:" + ev.Dedupe // of its own: with reports off the event is still to be sent
	s.mu.Lock()
	t, ok := s.sent[key]
	if ok && time.Since(t) < ev.Window {
		s.mu.Unlock()
		return true
	}
	s.sent[key] = time.Now()
	s.mu.Unlock()
	if s.st != nil { // it outlives a restart, as the windows in Notify
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.st.NotifySentMark(ctx, key)
		}()
	}
	return false
}

// count takes a channel event into the report; false when reports are off.
func (s *Service) count(ev Event) bool {
	g := s.dg
	g.mu.Lock()
	defer g.mu.Unlock()
	name := ev.Args["stream"]
	if name == "" {
		name = ev.Args["streams"]
	}
	link := ev.Link
	if i := strings.IndexByte(link, '?'); i > 0 && strings.HasPrefix(link, "/channels/") {
		link = link[:i]
	}
	kind := eventKind(ev.Key)
	now := time.Now()
	if !ev.Repeat || ev.Level == LevelResolved {
		g.dayCount(link, name, kind, ev.Level == LevelResolved, now) // the daily e-mail counts always
	}
	if !g.on {
		return false
	}
	c := g.chans[link]
	if c == nil {
		c = &chanStat{link: link, last: map[string]time.Time{}, kinds: map[string]int{}}
		g.chans[link] = c
	}
	c.name = name
	switch {
	case ev.Level == LevelResolved:
		c.down = false
		return true
	case kind == "down" || kind == "dead":
		c.down = true
	}
	if ev.Repeat {
		return true
	}
	if t, ok := c.last[kind]; ok && now.Sub(t) < digestEpisode {
		return true
	}
	c.last[kind] = now
	c.hits = append(c.hits, chanHit{now, kind})
	return true
}

// digestLine is one channel of a report.
type digestLine struct {
	Name  string
	Link  string
	Count int
	Kinds map[string]int
	Down  bool
	New   bool
}

// collect drops what is older than the window and returns the listed channels
// (down first, then by count).
func (g *digest) collect(threshold int) []digestLine {
	g.mu.Lock()
	defer g.mu.Unlock()
	cut := time.Now().Add(-digestWindow)
	var out []digestLine
	listed := map[string]bool{}
	for link, c := range g.chans {
		keep := c.hits[:0]
		c.kinds = map[string]int{}
		for _, h := range c.hits {
			if h.at.After(cut) {
				keep = append(keep, h)
				c.kinds[h.kind]++
			}
		}
		c.hits = keep
		for k, t := range c.last {
			if t.Before(cut) {
				delete(c.last, k)
			}
		}
		if len(c.hits) == 0 && !c.down {
			delete(g.chans, link)
			continue
		}
		if c.down || len(c.hits) >= threshold {
			kinds := map[string]int{}
			for k, n := range c.kinds {
				kinds[k] = n
			}
			out = append(out, digestLine{Name: c.name, Link: link, Count: len(c.hits), Kinds: kinds, Down: c.down, New: !g.listed[link]})
			listed[link] = true
		}
	}
	g.listed = listed
	sort.Slice(out, func(a, b int) bool {
		if out[a].Down != out[b].Down {
			return out[a].Down
		}
		if out[a].Count != out[b].Count {
			return out[a].Count > out[b].Count
		}
		return out[a].Name < out[b].Name
	})
	return out
}

// runDigest sends the reports until ctx ends.
func (s *Service) runDigest(ctx context.Context) {
	cfg := s.DigestConfig(ctx)
	s.dg.mu.Lock()
	s.dg.on = cfg.Interval > 0
	s.dg.lastSent = time.Now()
	s.dg.mu.Unlock()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cfg = s.DigestConfig(ctx)
		s.dg.mu.Lock()
		s.dg.on = cfg.Interval > 0
		due := cfg.Interval > 0 && time.Since(s.dg.lastSent) >= time.Duration(cfg.Interval)*time.Minute
		if due {
			s.dg.lastSent = time.Now()
		}
		s.dg.mu.Unlock()
		if due {
			s.sendDigest(ctx, cfg)
		}
	}
}

// sendDigest makes one report: a message and a note on the incident, or –
// when nothing is listed any more – closes the incident.
func (s *Service) sendDigest(ctx context.Context, cfg DigestSettings) {
	lines := s.dg.collect(cfg.Threshold)
	lang := s.b.Default()
	if len(lines) == 0 {
		if s.HasIncident(digestKey) {
			s.Notify(Event{Type: TypeStream, Level: LevelResolved, Key: "notify.stream_digest_ok", Link: "/channels", Incident: digestKey})
		}
		return
	}
	down, fresh := 0, 0
	for _, l := range lines {
		if l.Down {
			down++
		}
		if l.New {
			fresh++
		}
	}
	level := LevelWarning
	if down >= digestCritDown || len(lines) >= digestCritBad {
		level = LevelCritical
	}
	var all, short []string
	for i, l := range lines {
		text := s.digestLine(lang, l)
		all = append(all, text)
		if i < digestListMax {
			short = append(short, text)
		}
	}
	if more := len(lines) - len(short); more > 0 {
		short = append(short, s.b.T(lang, "notify.stream_digest_more", "n", strconv.Itoa(more)))
	}
	args := map[string]string{"n": strconv.Itoa(len(lines)), "down": strconv.Itoa(down), "new": strconv.Itoa(fresh),
		"threshold": strconv.Itoa(cfg.Threshold)}
	// the incident: raised (level, count) and the full list as a note
	id, _, _, err := s.st.RaiseOpsIncident(ctx, digestKey, TypeStream, level, "notify.stream_digest_title", args, "/channels",
		time.Duration(cfg.Interval)*time.Minute*2+10*time.Minute)
	if err == nil {
		s.setOpen(digestKey, true)
		_ = s.st.AddOpsIncidentNote(ctx, id, "note", "auto", s.b.T(lang, "notify.stream_digest_title", kv(args)...)+"\n"+strings.Join(all, "\n"))
	}
	msg := Event{Type: TypeStream, Level: level, Key: "notify.stream_digest", Link: "/incidents",
		Args: map[string]string{"n": args["n"], "down": args["down"], "new": args["new"], "list": strings.Join(short, "\n")}}
	if err == nil {
		msg.Link = "/incidents/" + strconv.FormatInt(id, 10)
	}
	select {
	case s.queue <- msg: // straight to the channels: not counted again, not an incident of its own
	default:
	}
}

func (s *Service) digestLine(lang string, l digestLine) string {
	var kinds []string
	for k, n := range l.Kinds {
		kinds = append(kinds, s.b.T(lang, "notify.dk_"+k)+" "+strconv.Itoa(n))
	}
	sort.Strings(kinds)
	line := "• " + l.Name
	if l.Down {
		line += " – " + s.b.T(lang, "notify.stream_digest_down")
	}
	if l.Count > 0 {
		line += " – " + strconv.Itoa(l.Count) + "× (" + strings.Join(kinds, ", ") + ")"
	}
	if l.New {
		line += " " + s.b.T(lang, "notify.stream_digest_new")
	}
	return line
}

func kv(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k, v)
	}
	return out
}
