package events

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Alert thresholds (Streams › Events › Alert thresholds): when something that
// lasts becomes an alert, and which of the panel's notification channels
// gets it. Every threshold but one is off until the operator switches it on:
// what the panel sent before stays as it was. Reach is on, because the panel
// sent a message of failed starts before there was a threshold for it.

// Rule is one threshold.
type Rule struct {
	On      bool  `json:"on"`
	Value   int   `json:"value"`    // minutes, channels, percent or days: what the rule counts
	Minutes int   `json:"minutes"`  // how long it must last (the rules of servers and providers)
	Only    []int `json:"channels"` // the notification channels it goes to; empty: all that take its kind
}

// Rules are the thresholds and what they share.
type Rules struct {
	ChannelDown   Rule `json:"channel_down"`   // a channel plays nowhere for Value minutes
	ProviderDown  Rule `json:"provider_down"`  // Value channels of one provider are down at once, for Minutes: one message
	ServerCPU     Rule `json:"server_cpu"`     // processor at Value percent for Minutes
	ServerMemory  Rule `json:"server_memory"`  // memory
	ServerDisk    Rule `json:"server_disk"`    // its fullest disk
	ServerTraffic Rule `json:"server_traffic"` // its network card, percent of its speed
	ProviderConns Rule `json:"provider_conns"` // Value percent of a provider's connections in use for Minutes
	CertExpiry    Rule `json:"cert_expiry"`    // a certificate a server serves runs out within Value days
	Reach         Rule `json:"reach"`          // a viewer network that does not arrive at a server (Monitor › Reach; its limits are there)

	// Quiet hours, in the panel's time zone ("HH:MM"; both empty: none): no
	// alert of these rules is sent. What is still wrong when they end is
	// sent then. QuietCritical: also the critical ones wait.
	QuietFrom     string `json:"quiet_from"`
	QuietTo       string `json:"quiet_to"`
	QuietCritical bool   `json:"quiet_critical"`
	// Resolved: a message when it is over.
	Resolved bool `json:"resolved"`
	// AgainMinutes: the same alert is not sent again within this time.
	AgainMinutes int `json:"again_minutes"`
}

// DefaultRules: everything off but Reach, with numbers that make sense once
// it is on.
func DefaultRules() Rules {
	return Rules{
		ChannelDown:  Rule{Value: 5},
		ProviderDown: Rule{Value: 10, Minutes: 2},
		ServerCPU:    Rule{Value: 90, Minutes: 10}, ServerMemory: Rule{Value: 90, Minutes: 10},
		ServerDisk: Rule{Value: 90, Minutes: 5}, ServerTraffic: Rule{Value: 90, Minutes: 10},
		ProviderConns: Rule{Value: 90, Minutes: 5},
		CertExpiry:    Rule{Value: 14},
		Reach:         Rule{On: true},
		Resolved:      true, AgainMinutes: 60,
	}
}

// ParseRules reads stored rules ("": the defaults).
func ParseRules(doc string) Rules {
	r := DefaultRules()
	if doc != "" {
		_ = json.Unmarshal([]byte(doc), &r)
	}
	if r.Check() != nil {
		return DefaultRules()
	}
	return r
}

func clock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Check tells what is wrong with rules somebody typed (nil: nothing).
func (r Rules) Check() error {
	in := func(name string, v, lo, hi int) error {
		if v < lo || v > hi {
			return fmt.Errorf("%s: %d to %d", name, lo, hi)
		}
		return nil
	}
	pct := func(name string, x Rule) error {
		if err := in(name+".value", x.Value, 50, 100); err != nil {
			return err
		}
		return in(name+".minutes", x.Minutes, 1, 1440)
	}
	for _, x := range []Rule{r.ChannelDown, r.ProviderDown, r.ServerCPU, r.ServerMemory, r.ServerDisk, r.ServerTraffic, r.ProviderConns, r.CertExpiry, r.Reach} {
		if len(x.Only) > 50 || slices.ContainsFunc(x.Only, func(id int) bool { return id <= 0 }) {
			return fmt.Errorf("channels: at most 50 notification channels")
		}
	}
	if (r.QuietFrom == "") != (r.QuietTo == "") {
		return fmt.Errorf("quiet hours: both times, or none")
	}
	if r.QuietFrom != "" {
		a, ok1 := clock(r.QuietFrom)
		b, ok2 := clock(r.QuietTo)
		if !ok1 || !ok2 || a == b {
			return fmt.Errorf("quiet hours: two different times as HH:MM")
		}
	}
	for _, err := range []error{
		in("channel_down.value", r.ChannelDown.Value, 1, 1440),
		in("provider_down.value", r.ProviderDown.Value, 2, 100000), in("provider_down.minutes", r.ProviderDown.Minutes, 1, 1440),
		pct("server_cpu", r.ServerCPU), pct("server_memory", r.ServerMemory), pct("server_disk", r.ServerDisk), pct("server_traffic", r.ServerTraffic),
		pct("provider_conns", r.ProviderConns),
		in("cert_expiry.value", r.CertExpiry.Value, 1, 90),
		in("again_minutes", r.AgainMinutes, 5, 10080),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}

// of is the rule behind a message.
func (r Rules) of(msg string) Rule {
	switch msg {
	case "channel_down":
		return r.ChannelDown
	case "provider_down":
		return r.ProviderDown
	case "server_cpu":
		return r.ServerCPU
	case "server_memory":
		return r.ServerMemory
	case "server_disk":
		return r.ServerDisk
	case "server_traffic":
		return r.ServerTraffic
	case "provider_conns":
		return r.ProviderConns
	case "cert":
		return r.CertExpiry
	case "reach":
		return r.Reach
	}
	return Rule{}
}

// Reminder says how the hourly reminder of an open alert of these rules goes
// out now: to the same channels as the alert, and not at all while the quiet
// hours hold the critical ones back (key: its incident's).
func (r Rules) Reminder(key string, now time.Time) (only []int, hold bool) {
	return r.of(msgOf(strings.TrimPrefix(key, IncidentPrefix))).Only, r.quiet(now, alert.LevelCritical)
}

// IncidentPrefix begins the key of every incident of these rules.
const IncidentPrefix = "rule:"

// msgOf is the message of an alert's key ("channel_down:7").
func msgOf(key string) string {
	msg, _, _ := strings.Cut(key, ":")
	return msg
}

// settle is how long the problem of an alert must stay away before the alert
// is called over: as long as it had to last, at most five minutes. A dip of
// half a minute ends nothing.
func (r Rules) settle(msg string) time.Duration {
	x := r.of(msg)
	m := x.Minutes
	if msg == "channel_down" {
		m = x.Value
	}
	return min(time.Duration(m)*time.Minute, 5*time.Minute)
}

// quiet tells whether the quiet hours hold an alert of level back at now.
func (r Rules) quiet(now time.Time, level string) bool {
	if r.QuietFrom == "" || (level == alert.LevelCritical && !r.QuietCritical) {
		return false
	}
	from, _ := clock(r.QuietFrom)
	to, _ := clock(r.QuietTo)
	m := now.Hour()*60 + now.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to // over midnight
}

// quietSince is when the quiet hours that hold an alert of level now began
// (zero: none do).
func (r Rules) quietSince(now time.Time, level string) time.Time {
	if !r.quiet(now, level) {
		return time.Time{}
	}
	from, _ := clock(r.QuietFrom)
	day := now.Day()
	if now.Hour()*60+now.Minute() < from { // over midnight: yesterday evening
		day--
	}
	at := time.Date(now.Year(), now.Month(), day, from/60, from%60, 0, 0, now.Location())
	if e := at.Add(-time.Hour); e.Hour() == at.Hour() { // the clock shows that hour twice: the first
		at = e
	}
	if at.After(now) { // the clock skipped the time they begin at
		return now
	}
	return at
}

// ---- what the rules look at -----------------------------------------------------------------------

// Facts is the state the rules are checked against, as the stream engine
// sees it now.
type Facts struct {
	Now       time.Time
	Down      []DownChannel
	Plays     map[int64]bool // the channels asked for that exist: a server shows it playing
	Servers   []ServerLoad   // every server that should report
	Providers []ProviderUse  // every provider with a limit
	Certs     []Cert
	Reach     []ReachFinding    // the networks that do not arrive at a server now
	ReachEnds map[string]string // those it ended for lately: ReachFinding.Whose → "recovered", "quiet" (nobody came there any more) or another reason
	ReachRead bool              // the findings are known (not yet after a start)
}

// ReachFinding is a viewer network that does not arrive at a server
// (streamlink, reachfinding.go: what becomes one, and when it ends).
type ReachFinding struct {
	Whose   string // server and network, for the alert's key
	Server  string
	Network string
	Gone    bool // nearly nobody of it arrives; else: clearly fewer than usual
	Since   time.Time
	Lines   int
}

// DownChannel is a channel that plays on no server.
type DownChannel struct {
	ID       int64
	Name     string
	Provider int64 // of its main source (0: none)
	Since    time.Time
	// Lost: it was down on a server that does not report now. Nobody knows
	// whether it still is: no reason for an alert, and none to call one over.
	Lost bool
}

// ServerLoad is a server's load; a value below 0 is not known.
type ServerLoad struct {
	ID      uint32
	Name    string
	Fresh   bool // it reports: without, nothing is known of it
	CPU     float64
	Memory  float64
	Disk    float64
	Traffic float64
}

// ProviderUse is a provider's connections in use.
type ProviderUse struct {
	ID   int64
	Used int
	Max  int
}

// Cert is a certificate a server serves.
type Cert struct {
	ServerID uint32
	Server   string
	Name     string
	NotAfter time.Time
}

// away tells whether a server does not report.
func (f Facts) away() bool {
	return slices.ContainsFunc(f.Servers, func(s ServerLoad) bool { return !s.Fresh })
}

// ---- the watcher ---------------------------------------------------------------------------------

// cond is something over its threshold now, and what its alert says.
type cond struct {
	key   string // "<msg>:<whose>"
	typ   string
	level string
	args  map[string]string
	link  string
	since time.Time     // zero: since the watcher first saw it
	wait  time.Duration // how long it must last
	mute  bool          // there, but another alert says it: no message of its own
	text  string        // its message, when the rule has more than one
}

type condState struct {
	since    time.Time
	alerted  bool
	gone     time.Time // alerted: since when it is not there any more (zero: it is)
	restored bool      // alerted before the panel's start, and not seen since
	last     cond
}

// Watcher turns the facts into alerts by the rules. What it sent is in the
// panel's incidents; a start reads them (Past), so an alert sent before is
// not sent again and its end is still said.
type Watcher struct {
	Rules  func() (Rules, error)
	Facts  func(channels []int64) Facts               // channels: whose Plays it asks for
	Names  func(ctx context.Context) map[int64]string // the providers' names
	Past   func(ctx context.Context) ([]store.OpsIncident, error)
	Notify alert.Notifier
	Every  time.Duration // default 30 s

	state   map[string]*condState
	sent    map[string]time.Time // when each alert went out last
	owed    map[string]cond      // over during the quiet hours: said when they end
	started time.Time            // when Past was read
}

// restoreGrace: after a start the servers report again first, and a channel
// that is down has to fail once more, before an alert of before is over.
const restoreGrace = 3 * time.Minute

// Run checks the rules until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	every := w.Every
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	loaded := w.Past == nil
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rules, err := w.Rules()
			if err != nil { // not known is not "all off": that would close every alert
				continue
			}
			if !loaded { // without what was sent before, nothing can be told from it
				past, err := w.Past(ctx)
				if err != nil {
					continue
				}
				w.restore(rules, w.Facts(nil).Now, past)
				loaded = true
			}
			var names map[int64]string
			if w.Names != nil {
				names = w.Names(ctx)
			}
			for i, ev := range w.Step(rules, w.Facts(w.watched()), names) {
				if i > 0 && i%100 == 0 { // the incidents take them one by one: none may get lost
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second):
					}
				}
				alert.Send(w.Notify, ev)
			}
		}
	}
}

func (w *Watcher) init() {
	if w.state == nil {
		w.state, w.sent, w.owed = map[string]*condState{}, map[string]time.Time{}, map[string]cond{}
	}
}

// restore takes up the alerts of before the panel's start.
func (w *Watcher) restore(r Rules, now time.Time, past []store.OpsIncident) {
	w.init()
	w.started = now
	for _, i := range past {
		key, ok := strings.CutPrefix(i.Key, IncidentPrefix)
		if !ok {
			continue
		}
		if i.LastSeenAt.After(w.sent[key]) {
			w.sent[key] = i.LastSeenAt
		}
		c := cond{key: key, typ: i.Type, level: i.Level, args: i.Args, link: i.Link}
		if i.State != "resolved" {
			w.state[key] = &condState{since: i.OpenedAt, alerted: true, restored: true, last: c}
		} else if at := r.quietSince(now, i.Level); !at.IsZero() && i.ResolvedBy == "auto" && i.ResolvedAt != nil && !i.ResolvedAt.Before(at) && i.LastSeenAt.Before(at) {
			w.owed[key] = c
		}
	}
}

// watched lists the channels whose end somebody waits for.
func (w *Watcher) watched() []int64 {
	var out []int64
	add := func(key string) {
		if id, ok := strings.CutPrefix(key, "channel_down:"); ok {
			n, _ := strconv.ParseInt(id, 10, 64)
			out = append(out, n)
		}
	}
	for key, st := range w.state {
		if st.alerted {
			add(key)
		}
	}
	for key := range w.owed {
		add(key)
	}
	return out
}

func provName(names map[int64]string, id int64) string {
	if n := names[id]; n != "" {
		return n
	}
	return "#" + strconv.FormatInt(id, 10)
}

// condKey names an alert; its incident's key has a limit (notify).
func condKey(msg, whose string) string { return store.CutUTF8(msg+":"+whose, 190) }

func num(id int64) string { return strconv.FormatInt(id, 10) }

func (w *Watcher) alerted(key string) bool {
	st := w.state[key]
	return st != nil && st.alerted
}

// conds lists what is over its threshold now, and the alerts that stay.
func (w *Watcher) conds(r Rules, f Facts, names map[int64]string) []cond {
	var out []cond
	// the channels that are down, by provider: many of one provider are one
	// alert. It lasts until fewer than half of its number are down, and until
	// it is called over its channels are its own: a provider that comes back
	// channel by channel is no news about the channels that are still to come
	total, known := map[int64]int{}, map[int64]int{}
	for _, d := range f.Down {
		total[d.Provider]++
		if !d.Lost {
			known[d.Provider]++
		}
	}
	grouped := map[int64]bool{}
	if r.ProviderDown.On {
		for p, n := range total {
			key := condKey("provider_down", num(p))
			grouped[p] = w.alerted(key)
			if p == 0 || (known[p] < r.ProviderDown.Value && !(w.alerted(key) && n >= (r.ProviderDown.Value+1)/2)) {
				continue
			}
			grouped[p] = true
			out = append(out, cond{key: key, typ: alert.TypeStream, level: alert.LevelCritical,
				args: map[string]string{"provider": provName(names, p), "n": strconv.Itoa(n)},
				link: "/events?view=now&provider=" + num(p), wait: time.Duration(r.ProviderDown.Minutes) * time.Minute})
		}
	}
	if r.ChannelDown.On {
		for _, d := range f.Down {
			key := condKey("channel_down", num(d.ID))
			if d.Lost && !w.alerted(key) {
				continue
			}
			// one of many of its provider: said with the provider, and not called over meanwhile
			out = append(out, cond{mute: grouped[d.Provider], key: key, typ: alert.TypeStream, level: alert.LevelCritical,
				args: map[string]string{"channel": d.Name, "minutes": strconv.Itoa(r.ChannelDown.Value)},
				link: "/channels/" + num(d.ID), since: d.Since, wait: time.Duration(r.ChannelDown.Value) * time.Minute})
		}
	}
	for _, s := range f.Servers {
		for _, msg := range []string{"server_cpu", "server_memory", "server_disk", "server_traffic"} {
			rule, v := r.of(msg), s.value(msg)
			if !rule.On || !s.Fresh || v < float64(rule.Value) {
				continue
			}
			out = append(out, cond{key: condKey(msg, num(int64(s.ID))), typ: alert.TypeHealth, level: alert.LevelWarning,
				args: map[string]string{"server": s.Name, "value": strconv.Itoa(int(v)), "minutes": strconv.Itoa(rule.Minutes)},
				link: "/servers/" + num(int64(s.ID)), wait: time.Duration(rule.Minutes) * time.Minute})
		}
	}
	if r.ProviderConns.On {
		for _, p := range f.Providers {
			if p.Max <= 0 || p.Used*100 < p.Max*r.ProviderConns.Value {
				continue
			}
			out = append(out, cond{key: condKey("provider_conns", num(p.ID)), typ: alert.TypeHealth, level: alert.LevelWarning,
				args: map[string]string{"provider": provName(names, p.ID), "used": strconv.Itoa(p.Used), "max": strconv.Itoa(p.Max)},
				link: "/providers/" + num(p.ID), wait: time.Duration(r.ProviderConns.Minutes) * time.Minute})
		}
	}
	if r.CertExpiry.On {
		for _, c := range f.Certs {
			left := c.NotAfter.Sub(f.Now)
			if c.NotAfter.IsZero() || left > time.Duration(r.CertExpiry.Value)*24*time.Hour {
				continue
			}
			out = append(out, cond{key: c.key(), typ: alert.TypeHealth, level: alert.LevelWarning,
				args: map[string]string{"server": c.Server, "name": c.Name, "days": strconv.Itoa(max(0, int(left.Hours()/24)))}, link: "/servers"})
		}
	}
	if r.Reach.On {
		for _, x := range f.Reach {
			c := cond{key: condKey("reach", x.Whose), typ: alert.TypeHealth, level: alert.LevelWarning, link: "/reach",
				args: map[string]string{"server": x.Server, "network": x.Network, "since": clockTime(x.Since, f.Now), "lines": strconv.Itoa(x.Lines)}}
			if !x.Gone {
				c.text = "notify.rule_reach_worse"
			}
			out = append(out, c)
		}
	}
	return out
}

// clockTime writes when something began, in the time zone of now: the time
// of day, and the day when it was another one.
func clockTime(at, now time.Time) string {
	at = at.In(now.Location())
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2006-01-02 15:04")
}

func (c Cert) key() string { return condKey("cert", num(int64(c.ServerID))+"/"+c.Name) }

// value is the load a server rule looks at.
func (s ServerLoad) value(msg string) float64 {
	switch msg {
	case "server_cpu":
		return s.CPU
	case "server_memory":
		return s.Memory
	case "server_disk":
		return s.Disk
	}
	return s.Traffic
}

// How an alert ended, as far as the facts show it.
const (
	endUnknown = iota // who knew does not report: the alert stays
	endSilent         // what it was about is not there any more: closed without a message
	endOver           // it is over, and the facts show it
)

// end tells how the alert of c ended, now that nothing is over its
// threshold: no message says more than the facts show. left: the channels of
// a provider that are still down.
func (w *Watcher) end(c cond, f Facts) (how int, text string) {
	msg, whose, _ := strings.Cut(c.key, ":")
	id, _ := strconv.ParseInt(whose, 10, 64)
	st := w.state[c.key]
	blind := st != nil && st.restored && f.away() // nobody remembers which server it was on
	ok := "notify.rule_" + msg + "_ok"
	switch msg {
	case "channel_down":
		plays, exists := f.Plays[id]
		if !exists {
			return endSilent, "" // the channel was deleted
		}
		if plays {
			return endOver, ok
		}
		if blind {
			return endUnknown, ""
		}
		return endOver, "notify.rule_channel_down_off" // neither down nor playing: nobody watches it
	case "provider_down":
		if blind {
			return endUnknown, ""
		}
		return endOver, ok
	case "provider_conns":
		if !slices.ContainsFunc(f.Providers, func(p ProviderUse) bool { return p.ID == id && p.Max > 0 }) {
			return endSilent, "" // no limit any more
		}
		if f.away() { // its connections are not in the sum
			return endUnknown, ""
		}
		return endOver, ok
	case "cert":
		server, _, _ := strings.Cut(whose, "/")
		for _, s := range f.Servers {
			if num(int64(s.ID)) == server && !s.Fresh {
				return endUnknown, ""
			}
		}
		if slices.ContainsFunc(f.Certs, func(x Cert) bool { return x.key() == c.key }) {
			return endOver, ok
		}
		return endSilent, ""
	case "reach":
		if !f.ReachRead {
			return endUnknown, ""
		}
		switch f.ReachEnds[whose] {
		case "recovered":
			return endOver, ok
		case "quiet":
			return endOver, "notify.rule_reach_quiet"
		}
		return endSilent, "" // the watch was switched off, or the server removed
	}
	for _, s := range f.Servers { // the load of a server
		if int64(s.ID) == id {
			if !s.Fresh || s.value(msg) < 0 {
				return endUnknown, ""
			}
			return endOver, ok
		}
	}
	return endSilent, "" // the server was removed
}

// Step checks the rules once and returns the alerts to send.
func (w *Watcher) Step(r Rules, f Facts, names map[int64]string) []alert.Event {
	w.init()
	now := f.Now
	again := time.Duration(r.AgainMinutes) * time.Minute
	var out []alert.Event
	over := func(c cond, text string, silent bool) {
		args := maps.Clone(c.args)
		if msgOf(c.key) == "provider_down" {
			left := 0
			for _, d := range f.Down {
				if "provider_down:"+num(d.Provider) == c.key {
					left++
				}
			}
			args["left"] = strconv.Itoa(left)
		}
		out = append(out, alert.Event{Type: c.typ, Level: alert.LevelResolved, Key: text, Args: args, Link: c.link,
			Incident: IncidentPrefix + c.key, Only: r.of(msgOf(c.key)).Only, Repeat: silent})
	}
	present := map[string]bool{}
	list := w.conds(r, f, names)
	sort.Slice(list, func(i, j int) bool { return list[i].key < list[j].key })
	for _, c := range list {
		if present[c.key] {
			continue
		}
		present[c.key] = true
		st := w.state[c.key]
		if st == nil {
			st = &condState{since: now}
			if !c.since.IsZero() {
				st.since = c.since
			}
			w.state[c.key] = st
		}
		st.last, st.gone, st.restored = c, time.Time{}, false
		if last, ok := w.sent[c.key]; c.mute || st.alerted || now.Sub(st.since) < c.wait || r.quiet(now, c.level) || (ok && now.Sub(last) < again) {
			continue
		}
		st.alerted = true
		w.sent[c.key] = now
		text := c.text
		if text == "" {
			text = "notify.rule_" + msgOf(c.key)
		}
		out = append(out, alert.Event{Type: c.typ, Level: c.level, Key: text, Args: c.args, Link: c.link,
			Incident: IncidentPrefix + c.key, ResolveAfter: -1, Only: r.of(msgOf(c.key)).Only})
	}
	for key, st := range w.state {
		if present[key] {
			continue
		}
		if !st.alerted { // not said, so not over either
			delete(w.state, key)
			continue
		}
		ok := "notify.rule_" + msgOf(key) + "_ok"
		if !r.of(msgOf(key)).On { // switched off: nothing is known to be over
			over(st.last, ok, true)
			delete(w.state, key)
			continue
		}
		how, text := w.end(st.last, f)
		if how == endUnknown || (st.restored && now.Sub(w.started) < restoreGrace) {
			st.gone = time.Time{}
			continue
		}
		if how == endSilent {
			over(st.last, ok, true)
			delete(w.state, key)
			continue
		}
		if st.gone.IsZero() {
			st.gone = now
		}
		if now.Sub(st.gone) < r.settle(msgOf(key)) {
			continue
		}
		quiet := r.quiet(now, st.last.level)
		if quiet && r.Resolved {
			w.owed[key] = st.last
		}
		over(st.last, text, quiet || !r.Resolved)
		delete(w.state, key)
	}
	for key, c := range w.owed { // over in the quiet hours, and they ended
		if !r.Resolved || !r.of(msgOf(key)).On || w.alerted(key) {
			delete(w.owed, key)
			continue
		}
		if present[key] || r.quiet(now, c.level) { // there again: not over
			continue
		}
		if how, text := w.end(c, f); how == endOver {
			over(c, text, false)
		} else if how == endUnknown {
			continue
		}
		delete(w.owed, key)
	}
	for k, t := range w.sent {
		if now.Sub(t) > pastDays*24*time.Hour {
			delete(w.sent, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Incident < out[j].Incident })
	return out
}

// pastDays: how long an alert that went out is remembered ("Not again
// within" is at most a week).
const pastDays = 8

// PastSince is how far back Past has to look.
func PastSince(now time.Time) time.Time { return now.Add(-pastDays * 24 * time.Hour) }
