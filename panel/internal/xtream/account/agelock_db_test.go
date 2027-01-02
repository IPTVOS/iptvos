package account

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The age lock in the customer area: switching it on needs a PIN, and once
// the line has one nothing changes without it (the line's login alone signs
// in here).
func TestSelfAgeLock(t *testing.T) {
	p := newSelfPanel(t)
	put := func(body string) int { return p.do("PUT", p.line("/age-lock"), body).Code }
	if c := put(`{"age_pin":16}`); c != http.StatusBadRequest {
		t.Fatalf("on without a PIN: %d", c)
	}
	if c := put(`{"age_pin":16,"new_pin":"12"}`); c != http.StatusBadRequest {
		t.Fatalf("a PIN of two digits: %d", c)
	}
	if c := put(`{"age_pin":30,"new_pin":"1234"}`); c != http.StatusBadRequest {
		t.Fatalf("age 30: %d", c)
	}
	if c := put(`{"age_pin":16,"age_unrated":true,"new_pin":"1234"}`); c != http.StatusOK {
		t.Fatalf("on with a new PIN: %d", c)
	}
	if w := p.do("GET", p.line(""), ""); !strings.Contains(w.Body.String(), `"age_lock":{"age_leave_out":false,"age_pin":16,"age_unrated":true,"box_pin_default":false,"pin_set":true}`) {
		t.Fatalf("the line's page: %s", w.Body)
	}
	// with a PIN set: not off, not another age, not another PIN without it
	for _, body := range []string{`{"age_pin":0}`, `{"age_pin":18,"pin":"0000"}`, `{"new_pin":"9999"}`} {
		if c := put(body); c != http.StatusForbidden {
			t.Errorf("%s without the PIN: %d", body, c)
		}
	}
	u, err := p.h.st.UserByID(t.Context(), p.u.ID)
	if err != nil || u.AgePin != 16 || !u.AgeUnrated {
		t.Fatalf("the lock after wrong PINs: %+v %v", u, err)
	}
	if c := put(`{"age_pin":12,"age_leave_out":true,"pin":"1234","new_pin":"5678"}`); c != http.StatusOK {
		t.Fatalf("with the PIN: %d", c)
	}
	if c := put(`{"age_pin":0,"pin":"5678"}`); c != http.StatusOK {
		t.Fatalf("off with the new PIN: %d", c)
	}
	if u, _ = p.h.st.UserByID(t.Context(), p.u.ID); u.AgePin != 0 || !u.AgeLeaveOut {
		t.Fatalf("after switching off: %+v", u)
	}
}

// A box asks for its own PIN: the customer area says so while that is 0000.
func TestBoxPinDefault(t *testing.T) {
	for _, c := range []struct {
		kind, pin string
		want      bool
	}{{"mag", "", true}, {"mag", "0000", true}, {"mag", "4711", false}, {"line", "", false}} {
		if got := ageLockOf(&store.User{Kind: c.kind, ParentPin: c.pin})["box_pin_default"]; got != c.want {
			t.Errorf("%s with %q: %v", c.kind, c.pin, got)
		}
	}
}
