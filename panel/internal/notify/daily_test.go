package notify

import (
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDailyCount(t *testing.T) {
	s := &Service{dg: &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}, on: false}}
	ev := func(key, name, link, level string) Event {
		return Event{Type: TypeStream, Level: level, Key: key, Args: map[string]string{"stream": name}, Link: link}
	}
	// counted for the day even with the interval reports off
	s.count(ev("notify.stream_frozen", "A", "/channels/1?tab=source", LevelWarning))
	s.count(ev("notify.stream_frozen", "A", "/channels/1", LevelWarning)) // same episode
	s.count(ev("notify.stream_down", "B", "/channels/2", LevelCritical))
	s.count(ev("notify.stream_down", "C", "/channels/3", LevelCritical))
	s.dg.day["/channels/3"].downSince = time.Now().Add(-90 * time.Minute)
	s.count(ev("notify.stream_back", "C", "/channels/3", LevelResolved))

	lines, _ := s.dg.takeDay(time.Now())
	if len(lines) != 3 || lines[0].Name != "B" || !lines[0].DownNow || lines[1].Name != "C" || lines[1].DownNow ||
		lines[1].Downtime < 89*time.Minute || lines[1].Downs != 1 || lines[2].Name != "A" || lines[2].Hits != 1 || lines[2].Kinds["frozen"] != 1 {
		t.Fatalf("got %+v", lines)
	}
	// the next day: only B, still down, is carried over
	lines, _ = s.dg.takeDay(time.Now())
	if len(lines) != 1 || lines[0].Name != "B" || !lines[0].DownNow || lines[0].Hits != 0 {
		t.Fatalf("next day: %+v", lines)
	}
}

// TestDailyPutBack: a day whose report did not go out is counted on with what
// happened since, the downtime without a gap or an overlap.
func TestDailyPutBack(t *testing.T) {
	s := &Service{dg: &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}}}
	now := time.Now()
	g := s.dg
	g.daySince = now.Add(-5 * time.Hour)
	g.dayCount("/channels/1", "A", "down", false, now.Add(-4*time.Hour))
	g.dayCount("/channels/2", "B", "frozen", false, now.Add(-4*time.Hour))
	_, taken := g.takeDay(now.Add(-2 * time.Hour))
	g.dayCount("/channels/1", "A", "down", true, now.Add(-time.Hour)) // back while the mail server was asked
	g.dayCount("/channels/2", "B", "frozen", false, now.Add(-time.Hour))
	g.putBack(taken)
	lines, again := g.takeDay(now)
	if !again.since.Equal(now.Add(-5 * time.Hour)) {
		t.Errorf("since %s", again.since)
	}
	if len(lines) != 2 || lines[0].Name != "A" || lines[0].DownNow || lines[0].Downtime != 3*time.Hour || lines[0].Downs != 1 || lines[0].Hits != 1 ||
		lines[1].Hits != 2 || lines[1].Kinds["frozen"] != 2 {
		t.Fatalf("%+v", lines)
	}
}

// TestDailyDue: the report goes out once a day from 09:00 on, also when the
// panel was off at that time.
func TestDailyDue(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		since, now time.Time
		want       bool
	}{
		{at(1, 9), at(1, 10), false}, {at(1, 9), at(2, 8), false}, {at(1, 9), at(2, 9), true}, {at(1, 9), at(2, 15), true},
		{at(2, 3), at(2, 9), true}, {at(2, 10), at(2, 11), false}, {at(1, 9), at(4, 8), false}, {at(1, 9), at(4, 9), true},
	} {
		if got := dailyDue(c.since, c.now); got != c.want {
			t.Errorf("since %s, now %s: %v", c.since, c.now, got)
		}
	}
}

func TestEmailDaily(t *testing.T) {
	ch := Event{Type: TypeStream, Key: "notify.stream_frozen", Link: "/channels/1", Args: map[string]string{"stream": "A"}}
	for _, ev := range []Event{ch, {Type: TypeStream, Key: "notify.stream_digest"}, {Type: TypeStream, Key: "notify.stream_digest_ok"}} {
		if !emailDaily(ev) {
			t.Fatalf("%s: should wait for the daily e-mail", ev.Key)
		}
	}
	if emailDaily(Event{Type: TypeHealth, Key: "notify.health_cpu", Link: "/servers"}) {
		t.Fatal("server problems are e-mailed at once")
	}
}

func TestDailyMail(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{b: b, serverName: func() string { return "DEMO" }, publicURL: "https://panel.example"}
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	lines := []dailyLine{
		{Name: "Sport <1>", Link: "/channels/7", Kinds: map[string]int{"down": 1}, Hits: 1, Downs: 1, DownNow: true, Downtime: 135 * time.Minute, Last: now.Add(-3 * time.Hour)},
		{Name: "News", Link: "/channels/8", Kinds: map[string]int{"frozen": 3, "backup": 2}, Hits: 5},
	}
	subject, text, body := s.dailyMail("en", lines, now.Add(-24*time.Hour), now)
	if subject != "[DEMO] Daily channel report 27.11.2026: 2 channel(s) with problems, 1 down now" {
		t.Fatalf("subject: %q", subject)
	}
	for _, want := range []string{"OVERVIEW", "REPORT", "Sport <1> – Down – 1×", "2 h 15 min", "https://panel.example/admin/channels"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text without %q:\n%s", want, text)
		}
	}
	for _, want := range []string{"Sport &lt;1&gt;", `href="https://panel.example/admin/channels/7"`, "Down now", "frozen 3", "backup source 2", "down 1×"} {
		if !strings.Contains(body, want) {
			t.Fatalf("html without %q", want)
		}
	}
	if strings.Contains(body, "Sport <1>") {
		t.Fatal("channel name not escaped")
	}
	if p := os.Getenv("DAILY_MAIL_PREVIEW"); p != "" { // a look at it in a browser
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
}

func TestFmtDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "–", 20 * time.Second: "< 1 min", 45 * time.Minute: "45 min", 2 * time.Hour: "2 h", 135 * time.Minute: "2 h 15 min"} {
		if got := fmtDuration(d); got != want {
			t.Fatalf("%v: %q, want %q", d, got, want)
		}
	}
}
