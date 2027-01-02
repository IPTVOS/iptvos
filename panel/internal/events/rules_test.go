package events

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

var t0 = time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)

func keys(evs []alert.Event) string {
	out := ""
	for _, e := range evs {
		silent := ""
		if e.Repeat {
			silent = "(silent)"
		}
		out += e.Key + "/" + e.Incident + silent + " "
	}
	return out
}

func down(since time.Time, provider int64, ids ...int64) []DownChannel {
	var out []DownChannel
	for _, id := range ids {
		out = append(out, DownChannel{ID: id, Name: fmt.Sprintf("Channel %d", id), Provider: provider, Since: since})
	}
	return out
}

// Nothing is sent while no threshold is switched on.
func TestDefaultsSendNothing(t *testing.T) {
	w := &Watcher{}
	f := Facts{Now: t0, Down: down(t0.Add(-time.Hour), 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12),
		Servers:   []ServerLoad{{ID: 1, Name: "a", Fresh: true, CPU: 100, Memory: 100, Disk: 100, Traffic: 100}},
		Providers: []ProviderUse{{ID: 1, Used: 10, Max: 10}}, Certs: []Cert{{Server: "a", Name: "tv.example", NotAfter: t0.Add(time.Hour)}}}
	for i := 0; i < 5; i++ {
		f.Now = f.Now.Add(time.Hour)
		if got := w.Step(DefaultRules(), f, nil); len(got) != 0 {
			t.Fatalf("defaults sent %s", keys(got))
		}
	}
}

// A channel down for N minutes is one alert, then one message when it plays again.
func TestChannelDown(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On = true
	w := &Watcher{}
	f := Facts{Now: t0, Down: down(t0, 0, 7), Plays: map[int64]bool{7: false}}
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("at once: %s", keys(got))
	}
	f.Now = t0.Add(4 * time.Minute)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("after 4 min: %s", keys(got))
	}
	f.Now = t0.Add(5 * time.Minute)
	got := w.Step(r, f, nil)
	if keys(got) != "notify.rule_channel_down/rule:channel_down:7 " || got[0].Level != alert.LevelCritical || got[0].Args["channel"] != "Channel 7" {
		t.Fatalf("after 5 min: %s", keys(got))
	}
	for i := 0; i < 10; i++ { // it stays down: not again
		f.Now = f.Now.Add(30 * time.Second)
		if got := w.Step(r, f, nil); len(got) != 0 {
			t.Fatalf("again: %s", keys(got))
		}
	}
	// its server stops reporting: the channel is out of sight, not over
	f.Down[0].Lost = true
	for i := 0; i < 30; i++ {
		f.Now = f.Now.Add(time.Minute)
		if got := w.Step(r, f, nil); len(got) != 0 {
			t.Fatalf("in doubt: %s", keys(got))
		}
	}
	// it plays: over once it has played for as long as it had to be down
	f.Down, f.Plays[7] = nil, true
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("over at once: %s", keys(got))
	}
	f.Now = f.Now.Add(5 * time.Minute)
	got = w.Step(r, f, nil)
	if keys(got) != "notify.rule_channel_down_ok/rule:channel_down:7 " || got[0].Level != alert.LevelResolved {
		t.Fatalf("over: %s", keys(got))
	}
	w.sent["channel_down:7"] = f.Now
	// down again ten minutes later: the same alert is not sent within the hour, and no "over" for what was not said
	f.Down = down(f.Now, 0, 7)
	f.Now = f.Now.Add(10 * time.Minute)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("again within the hour: %s", keys(got))
	}
	f.Down = nil
	f.Now = f.Now.Add(time.Minute)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("over without alert: %s", keys(got))
	}
	// and after the hour it is sent again
	f.Down = down(f.Now, 0, 7)
	f.Now = f.Now.Add(70 * time.Minute)
	if got := w.Step(r, f, nil); keys(got) != "notify.rule_channel_down/rule:channel_down:7 " {
		t.Fatalf("after the hour: %s", keys(got))
	}
}

// Many channels of one provider down at once are one message, not one each;
// channels alerted before are not called over while their provider is down.
func TestProviderDownIsOneMessage(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On, r.ProviderDown.On = true, true
	r.ChannelDown.Value = 1
	w := &Watcher{}
	f := Facts{Now: t0, Down: down(t0.Add(-10*time.Minute), 5, 1, 2), Plays: map[int64]bool{1: true, 2: true}}
	if got := w.Step(r, f, map[int64]string{5: "Feed"}); len(got) != 2 {
		t.Fatalf("two single channels: %s", keys(got))
	}
	var ids []int64
	for i := int64(1); i <= 300; i++ {
		ids = append(ids, i)
	}
	f.Down = down(t0, 5, ids...)
	f.Now = t0.Add(time.Minute)
	if got := w.Step(r, f, map[int64]string{5: "Feed"}); len(got) != 0 {
		t.Fatalf("before its minutes: %s", keys(got))
	}
	f.Now = t0.Add(3 * time.Minute)
	got := w.Step(r, f, map[int64]string{5: "Feed"})
	if keys(got) != "notify.rule_provider_down/rule:provider_down:5 " || got[0].Args["n"] != "300" || got[0].Args["provider"] != "Feed" {
		t.Fatalf("300 channels down: %s", keys(got))
	}
	f.Now = f.Now.Add(10 * time.Minute)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("while it lasts: %s", keys(got))
	}
	f.Down = nil
	f.Now = f.Now.Add(time.Minute)
	w.Step(r, f, nil)
	f.Now = f.Now.Add(2 * time.Minute)
	if got := w.Step(r, f, nil); len(got) != 3 || got[2].Args["left"] != "0" { // the provider and the two channels said before
		t.Fatalf("over: %s", keys(got))
	}
}

// A server's load must last its minutes; a server that stops reporting keeps its alert.
func TestServerLoad(t *testing.T) {
	r := DefaultRules()
	r.ServerCPU.On, r.ServerDisk.On = true, true
	w := &Watcher{}
	srv := func(cpu, disk float64, fresh bool) []ServerLoad {
		return []ServerLoad{{ID: 3, Name: "edge", Fresh: fresh, CPU: cpu, Memory: 99, Disk: disk, Traffic: -1}}
	}
	f := Facts{Now: t0, Servers: srv(95, 50, true)}
	w.Step(r, f, nil)
	f.Now = t0.Add(9 * time.Minute)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("after 9 min: %s", keys(got))
	}
	f.Now, f.Servers = t0.Add(9*time.Minute+30*time.Second), srv(40, 50, true) // a dip: the time starts again
	w.Step(r, f, nil)
	f.Now, f.Servers = t0.Add(10*time.Minute), srv(95, 50, true)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("after a dip: %s", keys(got))
	}
	f.Now = t0.Add(20 * time.Minute)
	got := w.Step(r, f, nil)
	if keys(got) != "notify.rule_server_cpu/rule:server_cpu:3 " || got[0].Type != alert.TypeHealth || got[0].Args["server"] != "edge" {
		t.Fatalf("after 10 min: %s", keys(got))
	}
	f.Now, f.Servers = f.Now.Add(time.Minute), srv(-1, -1, false)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("server silent: %s", keys(got))
	}
	f.Now, f.Servers = f.Now.Add(time.Minute), srv(20, 50, true)
	w.Step(r, f, nil)
	f.Now = f.Now.Add(5 * time.Minute)
	if got := w.Step(r, f, nil); keys(got) != "notify.rule_server_cpu_ok/rule:server_cpu:3 " {
		t.Fatalf("over: %s", keys(got))
	}
}

// Quiet hours hold an alert back and send it when they end, if it is still there.
func TestQuietHours(t *testing.T) {
	r := DefaultRules()
	r.ProviderConns.On = true
	r.ChannelDown.On = true
	r.QuietFrom, r.QuietTo = "23:00", "07:00"
	w := &Watcher{}
	night := time.Date(2030, 1, 2, 23, 30, 0, 0, time.UTC)
	f := Facts{Now: night, Providers: []ProviderUse{{ID: 1, Used: 19, Max: 20}}, Down: down(night.Add(-time.Hour), 0, 9)}
	got := w.Step(r, f, nil)
	if keys(got) != "notify.rule_channel_down/rule:channel_down:9 " { // critical is not held unless asked
		t.Fatalf("at night: %s", keys(got))
	}
	f.Now = time.Date(2030, 1, 3, 6, 59, 0, 0, time.UTC)
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("before the end: %s", keys(got))
	}
	f.Now = time.Date(2030, 1, 3, 7, 0, 0, 0, time.UTC)
	if got := w.Step(r, f, nil); keys(got) != "notify.rule_provider_conns/rule:provider_conns:1 " {
		t.Fatalf("at the end: %s", keys(got))
	}
	// with the critical ones held too
	r.QuietCritical = true
	w = &Watcher{}
	f.Now = night
	if got := w.Step(r, f, nil); len(got) != 0 {
		t.Fatalf("critical held: %s", keys(got))
	}
	if r.quiet(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC), alert.LevelWarning) || !r.quiet(time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC), alert.LevelWarning) {
		t.Fatal("quiet over midnight")
	}
}

// A rule switched off closes its alert without saying it is over; "message
// when over" off does the same.
func TestSwitchedOff(t *testing.T) {
	r := DefaultRules()
	r.CertExpiry.On = true
	r.CertExpiry.Only = []int{4}
	w := &Watcher{}
	f := Facts{Now: t0, Certs: []Cert{{ServerID: 3, Server: "edge", Name: "tv.example", NotAfter: t0.Add(72 * time.Hour)}, {Server: "edge", Name: "ok.example", NotAfter: t0.Add(60 * 24 * time.Hour)}}}
	got := w.Step(r, f, nil)
	if keys(got) != "notify.rule_cert/rule:cert:3/tv.example " || got[0].Args["days"] != "3" || len(got[0].Only) != 1 {
		t.Fatalf("cert: %s", keys(got))
	}
	r.CertExpiry.On = false
	f.Now = t0.Add(time.Minute)
	if got := w.Step(r, f, nil); keys(got) != "notify.rule_cert_ok/rule:cert:3/tv.example(silent) " {
		t.Fatalf("switched off: %s", keys(got))
	}
	r = DefaultRules()
	r.ProviderConns.On, r.Resolved = true, false
	r.ProviderConns.Minutes = 1
	w = &Watcher{}
	f = Facts{Now: t0, Providers: []ProviderUse{{ID: 1, Used: 20, Max: 20}}}
	w.Step(r, f, nil)
	f.Now = t0.Add(time.Minute)
	if got := w.Step(r, f, nil); len(got) != 1 {
		t.Fatalf("conns: %s", keys(got))
	}
	f.Providers[0].Used = 1
	f.Now = t0.Add(2 * time.Minute)
	w.Step(r, f, nil)
	f.Now = t0.Add(3 * time.Minute)
	if got := w.Step(r, f, nil); keys(got) != "notify.rule_provider_conns_ok/rule:provider_conns:1(silent) " {
		t.Fatalf("no message wanted: %s", keys(got))
	}
}

func TestRulesCheck(t *testing.T) {
	if err := DefaultRules().Check(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Rules){
		func(r *Rules) { r.ChannelDown.Value = 0 },
		func(r *Rules) { r.ServerCPU.Value = 101 },
		func(r *Rules) { r.QuietFrom = "22:00" },
		func(r *Rules) { r.QuietFrom, r.QuietTo = "25:00", "07:00" },
		func(r *Rules) { r.QuietFrom, r.QuietTo = "07:00", "07:00" },
		func(r *Rules) { r.AgainMinutes = 0 },
		func(r *Rules) { r.CertExpiry.Only = []int{0} },
	}
	for i, f := range bad {
		r := DefaultRules()
		f(&r)
		if r.Check() == nil {
			t.Errorf("case %d passed", i)
		}
	}
	if got := ParseRules(`{"channel_down":{"on":true,"value":0}}`); got.ChannelDown.On {
		t.Error("bad stored rules were used")
	}
	if got := ParseRules(`{"channel_down":{"on":true,"value":3}}`); !got.ChannelDown.On || got.ChannelDown.Value != 3 || got.ServerCPU.Value != 90 {
		t.Errorf("stored rules: %+v", got)
	}
}
