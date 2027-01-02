// Package restream scores lines that look like someone re-sells or re-streams
// them: one stream held around the clock, server addresses, streaming tools
// as player, many addresses or countries. And lines that copy the library:
// many titles fetched nearly whole in far less time than they take to watch
// (fetch.go).
//
// The main rule (#449): a connection plays one thing at a time – a channel, a
// movie or an episode. A viewer switches; a restream holds one stream day
// and night. So a line that plays the same thing 20 hours a day is a suspect
// by itself; playing 20 hours with switching counts a little.
//
// Every hour; only database and Redis data, no connection to anything. Nothing is blocked automatically – the
// team sees the suspects with their reasons and acts (fingerprint, disable,
// mark as fine).
package restream

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	every       = time.Hour
	listFrom    = 30      // score shown in the list
	notifyFrom  = 60      // score the team is told about
	nonstopMins = 20 * 60 // "around the clock": 20 of 24 hours
)

// Reason is one signal of a score.
type Reason struct {
	Key    string `json:"key"` // one_stream | library | datacenter | tool | player_lib | nonstop | many_ips | countries
	Points int    `json:"points"`
	Detail string `json:"detail"` // e.g. the network, the user agent, hours a day
}

// Hosting tells data centre addresses (netguard).
type Hosting interface {
	Hosting(ip string) (bool, string)
}

// WatchMinutes reads the lines' watch minutes of a day (Redis): in all, and
// on the thing each line played longest.
type WatchMinutes interface {
	WatchMinutes(ctx context.Context, day string) (map[int64]int, error)
	TopStreams(ctx context.Context, day string, uids []int64) (map[int64]cache.StreamMinutes, error)
}

type Service struct {
	st     *store.Store
	host   Hosting
	watch  WatchMinutes
	log    *i18n.Logger
	notify *notify.Service
	tz     func() *time.Location // the panel's timezone (Settings › General)
	fetch  *Fetches              // what the lines fetch of the library (nil: not counted)
}

func New(st *store.Store, host Hosting, watch WatchMinutes, log *i18n.Logger, tz func() *time.Location) *Service {
	if tz == nil {
		tz = func() *time.Location { return time.UTC }
	}
	return &Service{st: st, host: host, watch: watch, log: log, tz: tz}
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// SetFetches plugs in the count of what the lines fetch of the library.
func (s *Service) SetFetches(f *Fetches) { s.fetch = f }

// Run scores the lines every hour.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.Evaluate(ctx)
		}
	}
}

// Tools that are streaming software rather than a player.
var (
	toolUA   = regexp.MustCompile(`(?i)\b(ffmpeg|ffprobe|streamlink|curl|wget|python-requests|python-urllib|aiohttp|go-http-client|httpie|node-fetch|axios|libcurl|tvheadend|xteve|threadfin)\b`)
	playerUA = regexp.MustCompile(`(?i)^lavf/`) // ffmpeg's library: also some players
)

// Signals of one line.
type Signals struct {
	IPs     []store.LineIPRow
	Minutes []int       // watch minutes of the last days, newest first (every connection)
	Top     []TopStream // the thing played longest on each of those days
	Copy    Copy        // the titles it fetched nearly whole in the last day
}

// TopStream is the thing a line played longest on a day.
type TopStream struct {
	Thing   string // "s:<slug>", "v:<item>", "e:<series>:<episode>"
	Name    string // the channel's or title's name
	Minutes int
}

// Score turns a line's signals into points and reasons.
func Score(sig Signals, hosting func(ip string) (bool, string)) (int, []Reason) {
	var reasons []Reason
	// The same stream around the clock on at least two of the last three
	// days: that is what a restream does, a viewer switches.
	held, longest := map[string]int{}, TopStream{}
	for i, t := range sig.Top {
		if i >= 3 {
			break
		}
		if t.Minutes >= nonstopMins {
			held[t.Thing]++
		}
	}
	oneStream := false
	for i, t := range sig.Top {
		if i < 3 && held[t.Thing] >= 2 && t.Minutes > longest.Minutes {
			oneStream, longest = true, t
		}
	}
	if oneStream {
		reasons = append(reasons, Reason{"one_stream", 60, strings.TrimSpace(trim(longest.Name, 60) + " · " + strconv.Itoa(longest.Minutes/60) + " h")})
	}
	// Far more of the library than its screens can show: a hint that it is
	// copied, which alone does not notify the team (fetch.go).
	if sig.Copy.Suspect() {
		reasons = append(reasons, Reason{"library", copyPoints, sig.Copy.detail()})
	}
	// Server addresses: restreams run in data centres, viewers at home.
	var nets []string
	for _, ip := range sig.IPs {
		if ok, org := hosting(ip.IP); ok {
			nets = append(nets, strings.TrimSpace(ip.IP+" "+org))
		}
	}
	if len(nets) > 0 {
		reasons = append(reasons, Reason{"datacenter", 40, strings.Join(first(nets, 3), ", ")})
	}
	// Streaming tools as player.
	tool, lib := "", ""
	for _, ip := range sig.IPs {
		switch {
		case toolUA.MatchString(ip.UserAgent):
			tool = ip.UserAgent
		case playerUA.MatchString(ip.UserAgent):
			lib = ip.UserAgent
		}
	}
	if tool != "" {
		reasons = append(reasons, Reason{"tool", 30, trim(tool, 80)})
	} else if lib != "" {
		reasons = append(reasons, Reason{"player_lib", 10, trim(lib, 80)})
	}
	// Playing around the clock with switching (a TV that runs all day):
	// counts a little, and not on top of one stream.
	long, most := 0, 0
	for i, m := range sig.Minutes {
		if i >= 3 {
			break
		}
		if m >= nonstopMins {
			long++
		}
		most = max(most, m)
	}
	if long >= 2 && !oneStream {
		reasons = append(reasons, Reason{"nonstop", 20, strconv.Itoa(most/60) + " h"})
	}
	// Many addresses and countries within a day.
	countries := map[string]bool{}
	for _, ip := range sig.IPs {
		if ip.Country != "" {
			countries[ip.Country] = true
		}
	}
	if n := len(sig.IPs); n >= 5 {
		reasons = append(reasons, Reason{"many_ips", 15, strconv.Itoa(n)})
	}
	if len(countries) >= 2 {
		cs := make([]string, 0, len(countries))
		for c := range countries {
			cs = append(cs, c)
		}
		sort.Strings(cs)
		reasons = append(reasons, Reason{"countries", 10, strings.Join(cs, ", ")})
	}
	score := 0
	for _, r := range reasons {
		score += r.Points
	}
	return min(score, 100), reasons
}

func first(v []string, n int) []string {
	if len(v) > n {
		return append(v[:n:n], "…")
	}
	return v
}

func trim(s string, n int) string {
	if len(s) > n {
		return store.CutUTF8(s, n) + "…"
	}
	return s
}

// Evaluate scores every line used within the last day. When what the lines
// played cannot be read, the list stays as it is: scored without it, suspects
// would leave the list and be reported again by the next run.
func (s *Service) Evaluate(ctx context.Context) error {
	ips, err := s.st.LineIPsSince(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	now := time.Now().In(s.tz())
	uids := make([]int64, 0, len(ips))
	for uid := range ips {
		uids = append(uids, uid)
	}
	var days []map[int64]int
	var tops []map[int64]cache.StreamMinutes
	for i := 0; i < 3; i++ {
		day := now.AddDate(0, 0, -i).Format("20060102")
		m, err := s.watch.WatchMinutes(ctx, day)
		if err != nil {
			return err
		}
		days = append(days, m)
		top, err := s.watch.TopStreams(ctx, day, uids)
		if err != nil {
			return err
		}
		tops = append(tops, top)
	}
	copies, err := s.copies(ctx, uids)
	if err != nil {
		return err
	}
	names := map[string]string{}
	scores := map[int64]store.RestreamScore{}
	for uid, list := range ips {
		sig := Signals{IPs: list, Copy: copies[uid]}
		for i, d := range days {
			sig.Minutes = append(sig.Minutes, d[uid])
			t := tops[i][uid]
			ts := TopStream{Thing: t.Thing, Minutes: t.Minutes}
			if t.Minutes >= nonstopMins {
				ts.Name = s.thingName(ctx, t.Thing, names)
			}
			sig.Top = append(sig.Top, ts)
		}
		score, reasons := Score(sig, s.host.Hosting)
		if score < listFrom {
			continue
		}
		b, _ := json.Marshal(reasons)
		scores[uid] = store.RestreamScore{Score: score, Reasons: b}
	}
	if err := s.st.SaveRestreamScores(ctx, scores); err != nil {
		return err
	}
	return s.notifyNew(ctx)
}

// thingName: a channel's or title's name for a reason's detail (the key
// itself if it is gone); names caches the run's lookups.
func (s *Service) thingName(ctx context.Context, thing string, names map[string]string) string {
	if n, ok := names[thing]; ok {
		return n
	}
	n := thing
	kind, rest, _ := strings.Cut(thing, ":")
	switch kind {
	case "s":
		n = rest
		if st, err := s.st.StreamBySlug(ctx, rest); err == nil && st.Name != "" {
			n = st.Name
		}
	case "v", "e":
		item, _, _ := strings.Cut(rest, ":")
		if id, err := strconv.ParseInt(item, 10, 64); err == nil {
			if it, err := s.st.ItemByID(ctx, id); err == nil && it.Title != "" {
				n = it.Title
			}
		}
	}
	names[thing] = n
	return n
}

// notifyNew tells the team about suspects that reached the notify score (or
// rose by 10 since the last message).
func (s *Service) notifyNew(ctx context.Context) error {
	list, err := s.st.RestreamSuspects(ctx, false)
	if err != nil || s.notify == nil {
		return err
	}
	var names []string
	for _, x := range list {
		if x.Score < notifyFrom || x.Score < x.NotifiedScore+10 {
			continue
		}
		names = append(names, x.Username+" ("+strconv.Itoa(x.Score)+")")
		_ = s.st.MarkRestreamNotified(ctx, x.UserID, x.Score)
	}
	if len(names) == 0 {
		return nil
	}
	s.log.Warn("log.restream_suspects", "count", strconv.Itoa(len(names)))
	s.notify.Notify(notify.Event{Type: notify.TypeSecurity, Level: notify.LevelWarning, Key: "notify.restream_suspects",
		Args: map[string]string{"n": strconv.Itoa(len(names)), "lines": strings.Join(first(names, 8), ", ")}, Link: "/restream"})
	return nil
}
