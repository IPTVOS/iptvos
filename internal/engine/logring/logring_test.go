package logring

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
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

// A record whose message was made of its values is kept as that message,
// with the names in it marked; any other keeps its values after the text.
func TestHandlerNames(t *testing.T) {
	ring := New(10)
	log := slog.New(Handler(slog.NewTextHandler(io.Discard, nil), ring))
	log.Info("Line anna refused from 192.0.2.1: expired", "msg_key", "log.line_restricted", "user", "anna", "ip", "192.0.2.1", "reason", "expired")
	log.Warn("source failed", "channel", "c7", "error", "timeout")
	lines := ring.Read(Filter{})
	if len(lines) != 2 {
		t.Fatalf("%d lines", len(lines))
	}
	if got := logsafe.NoNames(lines[0].Text); got != "Line [name] refused from 192.0.2.1: expired" {
		t.Errorf("hidden: %q", got)
	}
	if got := logsafe.Names(lines[0].Text, nil); got != "Line anna refused from 192.0.2.1: expired" {
		t.Errorf("shown: %q", got)
	}
	if got := ring.Read(Filter{Contains: "line ANNA refused"}); len(got) != 1 {
		t.Errorf("a search across a marked name finds %d lines", len(got))
	}
	if lines[1].Text != "source failed channel=c7 error=timeout" {
		t.Errorf("%q", lines[1].Text)
	}
}
