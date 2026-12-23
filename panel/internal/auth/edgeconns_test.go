package auth

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
)

// TestEdgeConnectionsCount (#415): a line's viewers on the edges – a hosted
// panel's Main server is one – count like the panel's own wherever a line's
// connections are read (Lines › Connections, the line stats, the mirror into
// users.active_connections).
func TestEdgeConnectionsCount(t *testing.T) {
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{c: c}
	if ok, _, err := c.AddConnection(ctx, 7, "own", "1.2.3.4", 2, true, false); err != nil || !ok {
		t.Fatalf("own connection: %v %v", ok, err)
	}
	if n := s.ActiveConnections(ctx, 7); n != 1 {
		t.Fatalf("without edges: %d, want 1", n)
	}
	s.SetExtraConnections(func() map[int64]int { return map[int64]int{7: 1, 9: 2} })
	if n := s.ActiveConnections(ctx, 7); n != 2 {
		t.Errorf("line 7: %d, want 2 (one here, one on the Main server)", n)
	}
	if n := s.ActiveConnections(ctx, 9); n != 2 {
		t.Errorf("line 9 (Main server only): %d, want 2", n)
	}
	all, err := s.AllActiveConnections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all[7] != 2 || all[9] != 2 || len(all) != 2 {
		t.Errorf("all lines: %v, want map[7:2 9:2]", all)
	}
}
