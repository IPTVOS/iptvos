package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// What the panel holds for a line is listed one by one, with when each began,
// and one of them ends without the others.
func TestHeldConnections(t *testing.T) {
	ctx := context.Background()
	c, err := New(ctx, Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now().Add(-time.Hour).UnixMilli()
	for tag, ip := range map[string]string{"one": "192.0.2.1", "two": "192.0.2.1", "three": "2001:db8::1"} {
		s := VODSession{Tag: tag, UserID: 7, IP: ip, ItemID: int64(len(tag)), Started: began}
		if ok, _, err := c.AddConnection(ctx, 7, VODMemberPrefix+tag, ip, 0, true, false); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := c.StartVODSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	held, err := c.HeldConnections(ctx, 7)
	if err != nil || len(held) != 3 {
		t.Fatal(held, err)
	}
	for _, h := range held {
		if h.Since.UnixMilli() != began || h.IP == "" {
			t.Errorf("%+v", h)
		}
		if VODTagOf(h.ID) == "two" {
			if err := c.EndConnection(ctx, 7, h.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if held, _ = c.HeldConnections(ctx, 7); len(held) != 2 {
		t.Errorf("after one ended: %+v", held)
	}
	if ended, _ := c.VODEnded(ctx, []string{"one", "two", "three"}); len(ended) != 1 || !ended["two"] {
		t.Errorf("ended: %v", ended)
	}
}
