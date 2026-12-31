package access

import (
	"net/netip"
	"testing"
	"time"
)

// A paused film: its session is no connection of the line while it is idle,
// and goes on when the player asks again. A channel's session does not.
func TestPausedFilmGoesOn(t *testing.T) {
	s := NewSessions()
	now := time.Now()
	s.now = func() time.Time { return now }
	ip, other := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	film := s.Open(Claims{Line: 1, Channel: 7 | 1<<63, IP: ip, Nonce: 5})
	live := s.Open(Claims{Line: 1, Channel: 7, IP: ip})
	now = now.Add(30 * time.Minute)
	if len(s.Snapshot()) != 0 || s.Count()[1] != 0 || len(s.Parked()) != 1 {
		t.Fatal("idle sessions count")
	}
	if _, ok := s.Touch(live.ID, 7, ip); ok {
		t.Fatal("a channel's idle session goes on")
	}
	if _, ok := s.Touch(film.ID, film.Channel, other); ok {
		t.Fatal("from another address")
	}
	if _, ok := s.Touch(film.ID, 8|1<<63, ip); ok {
		t.Fatal("for another film")
	}
	got, ok := s.Touch(film.ID, film.Channel, ip)
	if !ok || !got.Started.Equal(now) || got.Nonce != 5 || s.Count()[1] != 1 || len(s.Parked()) != 0 {
		t.Fatalf("%+v %v", got, ok)
	}
	// revoked, closed or waiting too long: over
	now = now.Add(time.Hour)
	s.Snapshot()
	s.CloseLine(1)
	if _, ok := s.Touch(film.ID, film.Channel, ip); ok {
		t.Fatal("a closed line's film goes on")
	}
	film = s.Open(Claims{Line: 1, Channel: 7 | 1<<63, IP: ip})
	now = now.Add(ParkFor + time.Hour)
	if _, ok := s.Touch(film.ID, film.Channel, ip); ok {
		t.Fatal("after ParkFor")
	}
	// an upgrade of the agent carries it over
	film = s.Open(Claims{Line: 1, Channel: 7 | 1<<63, IP: ip})
	now = now.Add(time.Hour)
	s.Snapshot()
	n := NewSessions()
	n.now = s.now
	n.Restore(append(s.Snapshot(), s.Parked()...))
	if len(n.Snapshot()) != 0 {
		t.Fatal("a paused film counts after the upgrade")
	}
	if _, ok := n.Touch(film.ID, film.Channel, ip); !ok {
		t.Fatal("lost in the upgrade")
	}
}
