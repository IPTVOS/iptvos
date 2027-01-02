package cache

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// DropUsers forgets the cached profiles of many lines (more than one batch)
// and leaves the others.
func TestDropUsers(t *testing.T) {
	ctx := context.Background()
	c, err := New(ctx, Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	var users []store.User
	for i := range 1203 {
		u := store.User{ID: int64(i + 1), Username: fmt.Sprintf("drop%04d", i)}
		if err := c.PutUser(ctx, &u); err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}
	if err := c.DropUsers(ctx, users[:1201]); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 499, 500, 1200} {
		if u, _ := c.UserByID(ctx, users[i].ID); u != nil {
			t.Errorf("line %d is still cached by its id", i)
		}
		if u, _ := c.UserByName(ctx, users[i].Username); u != nil {
			t.Errorf("line %d is still cached by its name", i)
		}
	}
	for _, i := range []int{1201, 1202} {
		if u, _ := c.UserByID(ctx, users[i].ID); u == nil {
			t.Errorf("line %d was dropped too", i)
		}
	}
	if err := c.DropUsers(ctx, nil); err != nil {
		t.Errorf("no lines: %v", err)
	}
}
