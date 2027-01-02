package events

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// An alert means something and its end is real: what these tests hold.

// walk steps the watcher every 30 s for d and returns what it sent.
func walk(w *Watcher, r Rules, f *Facts, d time.Duration) []alert.Event {
	var out []alert.Event
	for end := f.Now.Add(d); f.Now.Before(end); {
		f.Now = f.Now.Add(30 * time.Second)
		out = append(out, w.Step(r, *f, nil)...)
	}
	return out
}

func expect(t *testing.T, what string, got []alert.Event, want string) {
	t.Helper()
	if keys(got) != want {
		t.Fatalf("%s: got %q, want %q", what, keys(got), want)
	}
}

// What was sent before the panel's start is not sent again, and its end is
// still said; the same alert stays within "Not again within".
func TestRestart(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On, r.ProviderDown.On, r.ServerCPU.On = true, true, true
	resolved := t0.Add(-25 * time.Minute)
	past := []store.OpsIncident{
		{Key: "rule:channel_down:7", Type: alert.TypeStream, Level: alert.LevelCritical, Args: map[string]string{"channel": "Seven"}, State: "open", OpenedAt: t0.Add(-time.Hour), LastSeenAt: t0.Add(-time.Hour)},
		{Key: "rule:channel_down:8", Type: alert.TypeStream, Level: alert.LevelCritical, Args: map[string]string{"channel": "Eight"}, State: "acknowledged", OpenedAt: t0.Add(-time.Hour), LastSeenAt: t0.Add(-time.Hour)},
		{Key: "rule:channel_down:9", Type: alert.TypeStream, Level: alert.LevelCritical, State: "resolved", ResolvedAt: &resolved, ResolvedBy: "auto", LastSeenAt: t0.Add(-30 * time.Minute)},
		{Key: "rule:server_cpu:3", Type: alert.TypeHealth, Level: alert.LevelWarning, Args: map[string]string{"server": "edge"}, State: "open", OpenedAt: t0.Add(-time.Hour), LastSeenAt: t0.Add(-time.Hour)},
	}
	w := &Watcher{}
	w.restore(r, t0, past)
	// the servers are not back yet: nothing is known
	f := Facts{Now: t0, Servers: []ServerLoad{{ID: 3, Name: "edge", CPU: -1}}, Plays: map[int64]bool{7: false, 8: false}}
	expect(t, "before the servers report", walk(w, r, &f, 10*time.Minute), "")
	// 7 plays, 8 is down still, 9 is down again 30 minutes after its alert
	f.Servers[0].Fresh, f.Servers[0].CPU = true, 20
	f.Plays[7] = true
	f.Down = down(f.Now, 0, 8, 9)
	expect(t, "after a start", walk(w, r, &f, 15*time.Minute), "notify.rule_channel_down_ok/rule:channel_down:7 notify.rule_server_cpu_ok/rule:server_cpu:3 ")
	if got := walk(w, r, &f, 10*time.Minute); keys(got) != "notify.rule_channel_down/rule:channel_down:9 " {
		t.Fatalf("an hour after the alert before the start: %s", keys(got))
	}
}

// The watcher does nothing before it read what it sent, and nothing while it
// cannot read the rules: not known is neither "nothing was sent" nor "all off".
func TestNothingWithoutThePast(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On = true
	sent := make(chan alert.Event, 10)
	rules, pasts := 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	w := &Watcher{Every: time.Millisecond, Notify: notifier(func(ev alert.Event) { sent <- ev }),
		Rules: func() (Rules, error) {
			if rules++; rules < 4 {
				return Rules{}, errors.New("database away")
			}
			return r, nil
		},
		Past: func(context.Context) ([]store.OpsIncident, error) {
			if pasts++; pasts < 4 {
				return nil, errors.New("database away")
			}
			return []store.OpsIncident{{Key: "rule:channel_down:7", State: "open", LastSeenAt: t0, OpenedAt: t0}}, nil
		},
		Facts: func([]int64) Facts {
			if rules < 4 {
				t.Error("looked without rules")
			}
			return Facts{Now: t0.Add(time.Hour), Down: down(t0, 0, 7, 8)}
		}}
	go func() { w.Run(ctx); close(done) }()
	if ev := <-sent; ev.Incident != "rule:channel_down:8" || pasts != 4 { // 7 was sent before the start
		t.Errorf("sent %s after %d tries", ev.Incident, pasts)
	}
	cancel()
	<-done
}

type notifier func(alert.Event)

func (f notifier) Notify(ev alert.Event) { f(ev) }

// A server that stays away holds back only what was on it.
func TestAwayServerHoldsOnlyItsOwn(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On = true
	w := &Watcher{}
	f := Facts{Now: t0, Down: down(t0, 0, 7, 8), Plays: map[int64]bool{7: false, 8: false},
		Servers: []ServerLoad{{ID: 1, Fresh: true}, {ID: 2, Fresh: true}}}
	if got := walk(w, r, &f, 6*time.Minute); len(got) != 2 {
		t.Fatalf("two down: %s", keys(got))
	}
	f.Servers[1].Fresh = false // the server of 8 goes away, for good
	f.Down = down(t0, 0, 8)
	f.Down[0].Lost = true
	f.Plays[7] = true
	expect(t, "7 plays again", walk(w, r, &f, 6*time.Minute), "notify.rule_channel_down_ok/rule:channel_down:7 ")
	expect(t, "8 is not known", walk(w, r, &f, 2*time.Hour), "")
	f.Down = append(down(f.Now, 0, 7), f.Down...)
	expect(t, "7 is down again", walk(w, r, &f, 6*time.Minute), "notify.rule_channel_down/rule:channel_down:7 ")
	f.Down, f.Plays[7] = f.Down[1:], false // its server stopped it
	expect(t, "7 is not started any more", walk(w, r, &f, 6*time.Minute), "notify.rule_channel_down_off/rule:channel_down:7 ")
	f.Servers, f.Down = f.Servers[:1], nil // the server is removed
	expect(t, "8 has no server any more", walk(w, r, &f, 6*time.Minute), "notify.rule_channel_down_off/rule:channel_down:8 ")
}

// A provider that comes back channel by channel is one alert to its end, and
// the end says how many channels are still down.
func TestProviderComesBackInSteps(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On, r.ProviderDown.On = true, true
	w := &Watcher{}
	all := down(t0, 5, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	f := Facts{Now: t0, Down: all, Plays: map[int64]bool{}}
	expect(t, "ten down", walk(w, r, &f, 10*time.Minute), "notify.rule_provider_down/rule:provider_down:5 ")
	for left := 9; left >= 5; left-- {
		f.Down = all[:left]
		expect(t, "coming back", walk(w, r, &f, 10*time.Minute), "")
	}
	f.Down = all[:2]
	got := walk(w, r, &f, 150*time.Second)
	expect(t, "two left", got, "notify.rule_provider_down_ok/rule:provider_down:5 ")
	if got[0].Args["left"] != "2" || got[0].Args["provider"] != "#5" {
		t.Fatalf("its end says %v", got[0].Args)
	}
	expect(t, "which two", walk(w, r, &f, 2*time.Minute), "notify.rule_channel_down/rule:channel_down:1 notify.rule_channel_down/rule:channel_down:2 ")
}

// A channel nobody watches any more does not "play again".
func TestChannelNotStartedAnyMore(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.On = true
	w := &Watcher{}
	f := Facts{Now: t0, Down: down(t0, 0, 7, 8), Plays: map[int64]bool{7: false}} // 8 is deleted meanwhile
	walk(w, r, &f, 6*time.Minute)
	f.Down = nil
	expect(t, "stopped", walk(w, r, &f, 6*time.Minute), "notify.rule_channel_down_ok/rule:channel_down:8(silent) notify.rule_channel_down_off/rule:channel_down:7 ")
}

// What a rule was about may be gone: the alert closes without a word.
func TestSubjectGone(t *testing.T) {
	r := DefaultRules()
	r.ServerCPU.On, r.ProviderConns.On, r.CertExpiry.On = true, true, true
	w := &Watcher{}
	f := Facts{Now: t0, Servers: []ServerLoad{{ID: 3, Name: "edge", Fresh: true, CPU: 99}}, Providers: []ProviderUse{{ID: 1, Used: 9, Max: 9}},
		Certs: []Cert{{ServerID: 3, Server: "edge", Name: "tv.example", NotAfter: t0.Add(time.Hour)}}}
	if got := walk(w, r, &f, 11*time.Minute); len(got) != 3 {
		t.Fatalf("three alerts: %s", keys(got))
	}
	// the server is away: neither its load nor its certificate nor the connections are known
	f.Servers[0].Fresh, f.Providers[0].Used, f.Certs = false, 0, nil
	expect(t, "away", walk(w, r, &f, time.Hour), "")
	f.Servers, f.Providers = nil, nil
	expect(t, "removed", walk(w, r, &f, time.Minute), "notify.rule_cert_ok/rule:cert:3/tv.example(silent) notify.rule_provider_conns_ok/rule:provider_conns:1(silent) notify.rule_server_cpu_ok/rule:server_cpu:3(silent) ")
	// renewed: said at once
	f = Facts{Now: f.Now.Add(100 * time.Hour), Servers: []ServerLoad{{ID: 3, Name: "edge", Fresh: true}}}
	f.Certs = []Cert{{ServerID: 3, Server: "edge", Name: "tv.example", NotAfter: f.Now.Add(time.Hour)}}
	if got := w.Step(r, f, nil); len(got) != 1 {
		t.Fatalf("runs out: %s", keys(got))
	}
	f.Certs[0].NotAfter = f.Now.Add(2000 * time.Hour)
	expect(t, "renewed", w.Step(r, f, nil), "notify.rule_cert_ok/rule:cert:3/tv.example ")
}

// A dip of half a minute ends nothing.
func TestDipIsNoEnd(t *testing.T) {
	r := DefaultRules()
	r.ServerCPU.On = true
	w := &Watcher{}
	f := Facts{Now: t0, Servers: []ServerLoad{{ID: 3, Name: "edge", Fresh: true, CPU: 99}}}
	expect(t, "busy", walk(w, r, &f, 11*time.Minute), "notify.rule_server_cpu/rule:server_cpu:3 ")
	for i := 0; i < 20; i++ {
		f.Servers[0].CPU = 40
		expect(t, "a dip", walk(w, r, &f, 30*time.Second), "")
		f.Servers[0].CPU = 99
		expect(t, "busy again", walk(w, r, &f, 3*time.Minute), "")
	}
	f.Servers[0].CPU = 40
	expect(t, "over", walk(w, r, &f, 6*time.Minute), "notify.rule_server_cpu_ok/rule:server_cpu:3 ")
}

// What ends in the quiet hours is closed then and said when they end, also
// over a restart of the panel; what came back meanwhile is not called over.
func TestOverInTheQuietHours(t *testing.T) {
	r := DefaultRules()
	r.ServerCPU.On = true
	r.QuietFrom, r.QuietTo = "23:00", "07:00"
	evening := time.Date(2030, 1, 2, 22, 30, 0, 0, time.UTC)
	morning := time.Date(2030, 1, 3, 7, 0, 0, 0, time.UTC)
	begin := func() (*Watcher, *Facts) {
		w := &Watcher{}
		f := &Facts{Now: evening, Servers: []ServerLoad{{ID: 3, Name: "edge", Fresh: true, CPU: 99}}}
		expect(t, "in the evening", walk(w, r, f, time.Hour), "notify.rule_server_cpu/rule:server_cpu:3 ")
		f.Servers[0].CPU = 20
		expect(t, "at night", walk(w, r, f, time.Hour), "notify.rule_server_cpu_ok/rule:server_cpu:3(silent) ")
		return w, f
	}
	w, f := begin()
	expect(t, "until the morning", walk(w, r, f, morning.Sub(f.Now)), "notify.rule_server_cpu_ok/rule:server_cpu:3 ")
	expect(t, "once", walk(w, r, f, time.Hour), "")

	_, f = begin()
	at := f.Now.Add(-30 * time.Minute)
	w = &Watcher{} // the panel starts anew at night
	w.restore(r, f.Now, []store.OpsIncident{{Key: "rule:server_cpu:3", Type: alert.TypeHealth, Level: alert.LevelWarning, Args: map[string]string{"server": "edge"},
		State: "resolved", ResolvedBy: "auto", ResolvedAt: &at, OpenedAt: evening, LastSeenAt: evening.Add(10 * time.Minute)}})
	expect(t, "after a start at night", walk(w, r, f, morning.Sub(f.Now)), "notify.rule_server_cpu_ok/rule:server_cpu:3 ")

	w, f = begin()
	f.Servers[0].CPU = 99 // and busy again before the morning
	got := walk(w, r, f, morning.Add(time.Hour).Sub(f.Now))
	expect(t, "busy in the morning", got, "notify.rule_server_cpu/rule:server_cpu:3 ")
}

// The reminders of an open alert go where the alert went, and wait for the
// end of the quiet hours when the critical alerts do.
func TestReminderRule(t *testing.T) {
	r := DefaultRules()
	r.ChannelDown.Only = []int{4}
	r.QuietFrom, r.QuietTo = "23:00", "07:00"
	night := time.Date(2030, 1, 2, 23, 30, 0, 0, time.UTC)
	if only, hold := r.Reminder("rule:channel_down:7", night); hold || len(only) != 1 || only[0] != 4 {
		t.Fatalf("critical alerts are not held: %v %v", only, hold)
	}
	r.QuietCritical = true
	if _, hold := r.Reminder("rule:channel_down:7", night); !hold {
		t.Fatal("critical alerts are held, the reminders are not")
	}
	if only, hold := r.Reminder("rule:provider_down:7", t0); hold || len(only) != 0 {
		t.Fatalf("at noon: %v %v", only, hold)
	}
}
