package events

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

// Alert thresholds (Streams › Events › Alert thresholds): when something that
// lasts becomes an alert, and which of the panel's notification channels
// gets it. Every threshold is off until the operator switches it on: what
// the panel sent before stays as it was.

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

// DefaultRules: everything off, with numbers that make sense once it is on.
func DefaultRules() Rules {
	return Rules{
		ChannelDown:  Rule{Value: 5},
		ProviderDown: Rule{Value: 10, Minutes: 2},
		ServerCPU:    Rule{Value: 90, Minutes: 10}, ServerMemory: Rule{Value: 90, Minutes: 10},
		ServerDisk: Rule{Value: 90, Minutes: 5}, ServerTraffic: Rule{Value: 90, Minutes: 10},
		ProviderConns: Rule{Value: 90, Minutes: 5},
		CertExpiry:    Rule{Value: 14},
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
	for _, x := range []Rule{r.ChannelDown, r.ProviderDown, r.ServerCPU, r.ServerMemory, r.ServerDisk, r.ServerTraffic, r.ProviderConns, r.CertExpiry} {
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

// on tells whether the rule of a message is switched on.
func (r Rules) on(msg string) bool {
	switch msg {
	case "channel_down":
		return r.ChannelDown.On
	case "provider_down":
		return r.ProviderDown.On
	case "server_cpu":
		return r.ServerCPU.On
	case "server_memory":
		return r.ServerMemory.On
	case "server_disk":
		return r.ServerDisk.On
	case "server_traffic":
		return r.ServerTraffic.On
	case "provider_conns":
		return r.ProviderConns.On
	case "cert":
		return r.CertExpiry.On
	}
	return false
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

// ---- what the rules look at -----------------------------------------------------------------------

// Facts is the state the rules are checked against, as the stream engine
// sees it now.
type Facts struct {
	Now time.Time
	// Doubt: a server does not report, so a channel that is no longer listed
	// as down may only be out of sight: nothing is called over.
	Doubt     bool
	Down      []DownChannel
	Servers   []ServerLoad
	Providers []ProviderUse
	Certs     []Cert
}

// DownChannel is a channel that plays on no server.
type DownChannel struct {
	ID       int64
	Name     string
	Provider int64 // of its main source (0: none)
	Since    time.Time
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
	Server   string
	Name     string
	NotAfter time.Time
}

// ---- the watcher ---------------------------------------------------------------------------------

type cond struct {
	key   string
	rule  Rule
	typ   string
	level string
	msg   string // notify.rule_<msg>, and notify.rule_<msg>_ok when it is over
	args  map[string]string
	link  string
	since time.Time     // zero: since the watcher first saw it
	wait  time.Duration // how long it must last
	doubt bool          // Facts.Doubt holds its all-clear back
	mute  bool          // there, but another alert says it: no message of its own
}

type condState struct {
	since   time.Time
	alerted bool
	last    cond
}

// Watcher turns the facts into alerts by the rules.
type Watcher struct {
	Rules  func() Rules
	Facts  func() Facts
	Names  func(ctx context.Context) map[int64]string // the providers' names
	Notify alert.Notifier
	Every  time.Duration // default 30 s

	state map[string]*condState
	sent  map[string]time.Time // when each alert went out last
}

// Run checks the rules until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	every := w.Every
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			var names map[int64]string
			if w.Names != nil {
				names = w.Names(ctx)
			}
			for _, ev := range w.Step(w.Rules(), w.Facts(), names) {
				alert.Send(w.Notify, ev)
			}
		}
	}
}

func provName(names map[int64]string, id int64) string {
	if n := names[id]; n != "" {
		return n
	}
	return "#" + strconv.FormatInt(id, 10)
}

// conds lists what is over its threshold now.
func conds(r Rules, f Facts, names map[int64]string) []cond {
	var out []cond
	// the channels that are down, by provider: many of one provider are one alert
	byProv := map[int64][]DownChannel{}
	for _, d := range f.Down {
		byProv[d.Provider] = append(byProv[d.Provider], d)
	}
	grouped := map[int64]bool{}
	if r.ProviderDown.On {
		for p, list := range byProv {
			if p == 0 || len(list) < r.ProviderDown.Value {
				continue
			}
			grouped[p] = true
			out = append(out, cond{key: "provider_down:" + strconv.FormatInt(p, 10), rule: r.ProviderDown, typ: alert.TypeStream, level: alert.LevelCritical,
				msg: "provider_down", args: map[string]string{"provider": provName(names, p), "n": strconv.Itoa(len(list))},
				link: "/events?view=now&provider=" + strconv.FormatInt(p, 10), wait: time.Duration(r.ProviderDown.Minutes) * time.Minute, doubt: true})
		}
	}
	if r.ChannelDown.On {
		for _, d := range f.Down {
			// one of many of its provider: said with the provider, and not called over meanwhile
			out = append(out, cond{mute: grouped[d.Provider], key: "channel_down:" + strconv.FormatInt(d.ID, 10), rule: r.ChannelDown, typ: alert.TypeStream, level: alert.LevelCritical,
				msg: "channel_down", args: map[string]string{"channel": d.Name, "minutes": strconv.Itoa(r.ChannelDown.Value)},
				link: "/channels/" + strconv.FormatInt(d.ID, 10), since: d.Since, wait: time.Duration(r.ChannelDown.Value) * time.Minute, doubt: true})
		}
	}
	load := func(rule Rule, name string, s ServerLoad, v float64) {
		if !rule.On || v < float64(rule.Value) {
			return
		}
		out = append(out, cond{key: name + ":" + strconv.FormatUint(uint64(s.ID), 10), rule: rule, typ: alert.TypeHealth, level: alert.LevelWarning, msg: name,
			args: map[string]string{"server": s.Name, "value": strconv.Itoa(int(v)), "minutes": strconv.Itoa(rule.Minutes)},
			link: "/servers/" + strconv.FormatUint(uint64(s.ID), 10), wait: time.Duration(rule.Minutes) * time.Minute})
	}
	for _, s := range f.Servers {
		if !s.Fresh {
			continue
		}
		load(r.ServerCPU, "server_cpu", s, s.CPU)
		load(r.ServerMemory, "server_memory", s, s.Memory)
		load(r.ServerDisk, "server_disk", s, s.Disk)
		load(r.ServerTraffic, "server_traffic", s, s.Traffic)
	}
	if r.ProviderConns.On {
		for _, p := range f.Providers {
			if p.Max <= 0 || p.Used*100 < p.Max*r.ProviderConns.Value {
				continue
			}
			out = append(out, cond{key: "provider_conns:" + strconv.FormatInt(p.ID, 10), rule: r.ProviderConns, typ: alert.TypeHealth, level: alert.LevelWarning,
				msg: "provider_conns", args: map[string]string{"provider": provName(names, p.ID), "used": strconv.Itoa(p.Used), "max": strconv.Itoa(p.Max)},
				link: "/providers/" + strconv.FormatInt(p.ID, 10), wait: time.Duration(r.ProviderConns.Minutes) * time.Minute, doubt: true})
		}
	}
	if r.CertExpiry.On {
		for _, c := range f.Certs {
			left := c.NotAfter.Sub(f.Now)
			if c.NotAfter.IsZero() || left > time.Duration(r.CertExpiry.Value)*24*time.Hour {
				continue
			}
			out = append(out, cond{key: "cert:" + c.Server + "/" + c.Name, rule: r.CertExpiry, typ: alert.TypeHealth, level: alert.LevelWarning, msg: "cert",
				args: map[string]string{"server": c.Server, "name": c.Name, "days": strconv.Itoa(max(0, int(left.Hours()/24)))}, link: "/servers", doubt: true})
		}
	}
	return out
}

// Step checks the rules once and returns the alerts to send.
func (w *Watcher) Step(r Rules, f Facts, names map[int64]string) []alert.Event {
	if w.state == nil {
		w.state, w.sent = map[string]*condState{}, map[string]time.Time{}
	}
	now := f.Now
	again := time.Duration(r.AgainMinutes) * time.Minute
	held := map[string]bool{} // servers that do not report: their alerts stay as they are
	for _, s := range f.Servers {
		if !s.Fresh {
			held[strconv.FormatUint(uint64(s.ID), 10)] = true
		}
	}
	var out []alert.Event
	present := map[string]bool{}
	list := conds(r, f, names)
	sort.Slice(list, func(i, j int) bool { return list[i].key < list[j].key })
	for _, c := range list {
		present[c.key] = true
		st := w.state[c.key]
		if st == nil {
			st = &condState{since: now}
			if !c.since.IsZero() {
				st.since = c.since
			}
			w.state[c.key] = st
		}
		st.last = c
		if c.mute {
			continue
		}
		if st.alerted || now.Sub(st.since) < c.wait || r.quiet(now, c.level) {
			continue
		}
		st.alerted = true
		if last, ok := w.sent[c.key]; ok && now.Sub(last) < again {
			st.alerted = false // said lately: neither again, nor that it is over
			st.since = now.Add(again - now.Sub(last) - c.wait)
			continue
		}
		w.sent[c.key] = now
		out = append(out, alert.Event{Type: c.typ, Level: c.level, Key: "notify.rule_" + c.msg, Args: c.args, Link: c.link,
			Incident: "rule:" + c.key, ResolveAfter: -1, Only: c.rule.Only})
	}
	for key, st := range w.state {
		if present[key] {
			continue
		}
		if (st.last.doubt && f.Doubt) || held[serverOf(key)] {
			continue // out of sight, not over
		}
		if st.alerted {
			// the incident closes in any case; the message goes out when it is
			// wanted, the quiet hours do not hold it, and the rule was not
			// just switched off (then nothing is known to be over)
			silent := !r.Resolved || r.quiet(now, st.last.level) || !r.on(st.last.msg)
			out = append(out, alert.Event{Type: st.last.typ, Level: alert.LevelResolved, Key: "notify.rule_" + st.last.msg + "_ok", Args: st.last.args, Link: st.last.link,
				Incident: "rule:" + key, Only: st.last.rule.Only, Repeat: silent})
		}
		delete(w.state, key)
	}
	for k, t := range w.sent {
		if now.Sub(t) > 8*24*time.Hour {
			delete(w.sent, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Incident < out[j].Incident })
	return out
}

// serverOf is the server a load rule's key names ("": another rule's).
func serverOf(key string) string {
	for _, p := range []string{"server_cpu:", "server_memory:", "server_disk:", "server_traffic:"} {
		if len(key) > len(p) && key[:len(p)] == p {
			return key[len(p):]
		}
	}
	return ""
}
