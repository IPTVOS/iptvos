package streamlink

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// alarmLog keeps the events and, as the notifications do, the incidents.
type alarmLog struct {
	t    *testing.T
	st   *store.Store
	keys []string
}

func (n *alarmLog) Notify(ev alert.Event) {
	n.keys = append(n.keys, ev.Key)
	if ev.Level == alert.LevelResolved {
		if _, err := n.st.ResolveOpsIncident(context.Background(), ev.Incident, "auto"); err != nil {
			n.t.Errorf("%s: %v", ev.Incident, err)
		}
	} else if _, _, _, err := n.st.RaiseOpsIncident(context.Background(), ev.Incident, ev.Type, ev.Level, ev.Key, ev.Args, ev.Link, ev.ResolveAfter); err != nil {
		n.t.Error(err)
	}
}

func (n *alarmLog) take() []string {
	k := n.keys
	n.keys = nil
	slices.Sort(k)
	return k
}

// TestAlarmsOverRestart: an alarm that is open when the panel restarts is
// not raised again while its problem lasts, gets its all-clear when that is
// over (or its server gone), and none before the servers reported.
func TestAlarmsOverRestart(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM ops_incidents WHERE key = 'play_cert' OR key ~ '^(disk|rec|delay|norec|vodpin)/'`)
	}
	clean()
	t.Cleanup(clean)
	n := &alarmLog{t: t, st: store.New(pool)}
	now := time.Now()
	const after = time.Second
	// a panel's engine: the servers and the channel are known, nobody reported
	start := func(servers ...uint32) *Engine {
		e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil)), o: Options{Pool: pool, Notify: n, RecordAlarmAfter: after},
			servers: map[uint32]Server{}, live: map[uint32]*lbLive{}, chanInfo: map[string]liveChannel{}, lastBuild: now}
		for _, id := range servers {
			e.servers[id] = Server{ID: id, Name: "lb", Status: StatusActive}
		}
		e.readAlarms(ctx)
		if !e.alarmsRead {
			t.Fatal("open alarms not read")
		}
		return e
	}
	report := func(e *Engine, id uint32, disk, recorder string) {
		e.live[id] = &lbLive{connected: true, repAt: now, rep: uplink.Report{LB: id,
			Record: &uplink.RecordReport{Disk: disk, Channels: []uplink.RecordChannel{{Channel: "c1", State: recorder}}}}}
	}
	tick := func(e *Engine) []string {
		for range 2 {
			for _, l := range e.live {
				l.repAt = now
			}
			e.recordTick(now)
			now = now.Add(after)
		}
		return n.take()
	}
	expect := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
	domains := []string{"play.example.com"}

	e := start(3, 4)
	e.certAlarm(domains, errors.New("dns"))
	report(e, 3, "prune", "failed: no space")
	report(e, 4, "warn", "recording")
	expect("raised", tick(e), "notify.play_cert_failed", "notify.record_disk_prune", "notify.record_disk_warn", "notify.record_failed")

	// restarted, server 4 was removed meanwhile; server 3 is not back yet
	e = start(3)
	expect("server 4 is gone", tick(e), "notify.record_disk_ok")
	report(e, 3, "prune", "failed: no space")
	expect("still the same", tick(e))
	report(e, 3, "ok", "recording")
	expect("over", tick(e), "notify.record_disk_ok", "notify.record_resumed")

	e.certClear(domains)
	expect("certificate good", n.take(), "notify.play_cert_renewed")
	e.certClear(domains)
	expect("said once", n.take())
	if open, err := n.st.OpenOpsIncidentKeys(ctx); err != nil || len(open) != 0 {
		t.Fatalf("still open: %v %v", open, err)
	}
}

func TestAlarmState(t *testing.T) {
	for _, c := range []struct {
		ev   alert.Event
		want string
	}{
		{alert.Event{Incident: "disk/3", Key: "notify.record_disk_stop"}, "stop"},
		{alert.Event{Incident: "rec/3/c1", Args: map[string]string{"state": "stopped: disk full"}}, "stopped"},
		{alert.Event{Incident: "rec/3/c1", Args: map[string]string{"state": "failed: x"}}, "failed"},
		{alert.Event{Incident: "vodpin/3"}, "too_big"},
		{alert.Event{Incident: "vodfault/3"}, "faulty"},
		{alert.Event{Incident: "delay/c1"}, "unavailable"},
		{alert.Event{Incident: "norec/c1"}, "unavailable"},
	} {
		if got := alarmState(c.ev); got != c.want {
			t.Errorf("%s: %q, want %q", c.ev.Incident, got, c.want)
		}
	}
}
