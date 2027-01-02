package logring

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRingKeepsTheNewest(t *testing.T) {
	r := New(3)
	for _, s := range []string{"one", "two", "three", "four"} {
		r.Add(time.Now(), "info", s)
	}
	got := r.Read(Filter{})
	if len(got) != 3 || got[0].Text != "two" || got[2].Text != "four" {
		t.Fatalf("lines = %+v", got)
	}
	if got := r.Read(Filter{Limit: 1}); len(got) != 1 || got[0].Text != "four" {
		t.Fatalf("limit 1 = %+v", got)
	}
}

func TestFilter(t *testing.T) {
	r := New(10)
	r.Add(time.Now(), "debug", "a detail")
	r.Add(time.Now(), "info", "Channel started")
	r.Add(time.Now(), "warn", "channel slow")
	r.Add(time.Now(), "error", "source failed")
	if got := r.Read(Filter{Level: "warn"}); len(got) != 2 {
		t.Fatalf("warn and above = %+v", got)
	}
	if got := r.Read(Filter{Contains: "CHANNEL"}); len(got) != 2 {
		t.Fatalf("text filter = %+v", got)
	}
}

// What a program logs reaches the ring without its access data, whatever
// way the value takes: a message, an attribute, an error, WithAttrs, a group.
func TestHandlerScrubs(t *testing.T) {
	r := New(0)
	log := slog.New(Handler(slog.NewJSONHandler(io.Discard, nil), r))
	log.Info("source http://user:topsecret1@host.example/live/user/topsecret2/1.ts failed")
	log.Warn("refused", "password", "topsecret3", "channel", "c1")
	log.Error("open", "err", errors.New(`Get "http://host.example/get.php?username=u&password=topsecret4": EOF`))
	log.With("token", "topsecret5").Info("with")
	log.WithGroup("req").Info("group", slog.Group("auth", "secret", "topsecret6 with blanks"))
	lines := r.Read(Filter{})
	if len(lines) != 5 {
		t.Fatalf("%d lines, want 5", len(lines))
	}
	for _, l := range lines {
		if strings.Contains(l.Text, "topsecret") {
			t.Errorf("a secret is in the ring: %q", l.Text)
		}
	}
	if !strings.Contains(lines[1].Text, "channel=c1") || lines[1].Level != "warn" {
		t.Errorf("line = %+v", lines[1])
	}
}
