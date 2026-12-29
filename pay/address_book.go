package main

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// addressInfo is what the owner says about a receiving address. It never leads
// to a payment decision. The monitor keeps watching an archived address, so a
// late payment is still seen, and it is paused, so no new invoice gets it.
type addressInfo struct {
	Label    string    `json:",omitempty"`
	Note     string    `json:",omitempty"`
	By       string    `json:",omitempty"`
	Archived time.Time `json:",omitzero"`
}

const (
	addressArchived = "archived"
	addressRestored = "restored"
	addressDeleted  = "deleted"
)

var archivedAddress = bad("address_archived", "This address is in the archive. Restore it first.")

func addressKey(net *payNetwork, address string) string {
	return net.Name + "/" + strings.ToLower(address)
}

func (st payStore) archived(net *payNetwork, address string) bool {
	return !st.Addresses[addressKey(net, address)].Archived.IsZero()
}

// plainLine is one line of text for people, or false when it is not.
func plainLine(v string, most int) (string, bool) {
	v = strings.TrimSpace(v)
	if len([]rune(v)) > most || strings.ContainsFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", false
	}
	return v, true
}

// openOn reports whether an order still waits for a payment to this receiver,
// or for the rest of one. The state of a paused receiver hides it.
func (v *poolSnapshot) openOn(slot poolReceiver) bool {
	if slot.State == "Reserved" || slot.State == "Monitoring" {
		return true
	}
	for _, row := range v.Tracking {
		if row.Slot == slot.Number && row.Order != "" && v.Now < row.Until && row.State != "Observed" {
			return true
		}
	}
	return false
}

// finishDelete completes a deletion whose answer was lost on the way from the
// monitor. The address is not listed there, so it starts again without a past.
func (s *server) finishDelete(store, by string, net *payNetwork, address string) error {
	var st payStore
	if !s.j.get("store/"+store, &st) || st.ID != store {
		return errNotFound
	}
	key := addressKey(net, address)
	note, next := st.Addresses[key].Note, map[string]addressInfo{}
	for k, v := range st.Addresses {
		if k != key {
			next[k] = v
		}
	}
	st.Addresses = next
	s.noteReceiver(&st, by, net.Name, "", address)
	last := &st.Receivers[len(st.Receivers)-1]
	last.Event, last.Note = addressDeleted, note
	return s.j.put("store/"+store, st)
}

// addressAction names, archives, restores or deletes a receiving address. Only
// an archived one can be deleted. The monitor then forgets it, its payments and
// the change history stay.
func (c *console) addressAction(s *server, r *http.Request, principal operator, st payStore, access string) (any, error) {
	if access != "owner" || principal.Role != "merchant" || !c.poolAvailable(s, st) || r.Header.Get("X-11Pay-Store") != st.ID {
		return nil, errNotFound
	}
	var in struct{ Action, Network, Address, Label, Note, Confirm string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	net, pool := c.network(in.Network), c.poolOf(in.Network)
	if in.Network == "" || net == nil || pool == nil {
		return nil, errNotFound
	}
	label, okLabel := plainLine(in.Label, 40)
	note, okNote := plainLine(in.Note, 200)
	if !okLabel || !okNote {
		return nil, bad("address_text", "Use one line: up to 40 characters for the name and 200 for the note.")
	}
	defer s.lock("store/" + st.ID)()
	var latest payStore
	if !s.j.get("store/"+st.ID, &latest) || latest.ID != st.ID ||
		(principal.Store != st.ID && latest.Parent != principal.Store) || !c.poolAvailable(s, latest) {
		return nil, errNotFound
	}
	if m, ok := c.member(s, principal.Name); !ok || m.Access != "owner" || !c.sessionActive(s, principal, r) {
		return nil, denied
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	changed := bad("pool_changed", "Pool unavailable or changed. Refresh and check the latest state.")
	apply := func(cmd poolCommand) *poolSnapshot {
		v, err := pool.Apply(ctx, st.ID, principal.Name, cmd)
		if err != nil || v == nil || v.Store != st.ID || net.Name != shasta && v.Mode != net.Name || v.Revision < 1 {
			return nil
		}
		return v
	}
	find := func(v *poolSnapshot) *poolReceiver {
		for i := range v.Slots {
			// After a restored backup an archived one may need its proof again.
			if (v.Slots[i].Verified || latest.archived(net, v.Slots[i].Address)) && strings.EqualFold(v.Slots[i].Address, in.Address) {
				return &v.Slots[i]
			}
		}
		return nil
	}
	view := apply(poolCommand{Action: "view"})
	if view == nil {
		return nil, changed
	}
	slot := find(view)
	// An earlier try may have got through to the monitor only.
	gone := slot == nil && in.Action == "delete" && latest.archived(net, in.Address)
	if in.Address == "" || slot == nil && !gone {
		return nil, errNotFound
	}
	address := in.Address
	if slot != nil {
		address = slot.Address
	}
	if in.Action != "delete" && in.Confirm != "" {
		return nil, bad("pool_command", "Check the selected action.")
	}
	key := addressKey(net, address)
	info, event := latest.Addresses[key], ""
	switch in.Action {
	case "name":
		info.Label = label
		if in.Note != "" {
			return nil, bad("pool_command", "Check the selected action.")
		}
	case "archive":
		if !info.Archived.IsZero() {
			return nil, changed
		}
		if view.openOn(*slot) {
			return nil, bad("address_open", "An open invoice still uses this address. Pause it now and archive it when the invoice has closed.")
		}
		// Paused first: when the rest fails, the address only stays paused.
		// A payment may change the ledger in between, so this tries again.
		for try := 0; slot.State != "Paused"; try++ {
			next := apply(poolCommand{Action: "pause", Slot: slot.Number, Revision: view.Revision})
			if next == nil {
				next = apply(poolCommand{Action: "view"})
			}
			if next == nil || find(next) == nil || try == 5 {
				return nil, changed
			}
			view, slot = next, find(next)
		}
		if view.openOn(*slot) { // reserved while it was being paused
			return nil, bad("address_open", "An invoice was opened for this address meanwhile. It is paused now. Archive it when the invoice has closed.")
		}
		info.Note, info.By, info.Archived, event = note, principal.Name, s.now().UTC(), addressArchived
	case "restore":
		if info.Archived.IsZero() {
			return nil, changed
		}
		note = info.Note
		info.Note, info.By, info.Archived, event = "", "", time.Time{}, addressRestored
	case "delete":
		if info.Archived.IsZero() {
			return nil, bad("address_active", "Archive this address first. Only an archived address can be deleted.")
		}
		if !strings.EqualFold(in.Confirm, address[max(0, len(address)-6):]) {
			return nil, bad("address_confirm", "The last six characters do not match this address.")
		}
		for try := 0; !gone; try++ {
			command := poolCommand{Action: "remove", Slot: slot.Number, Revision: view.Revision}
			if slot.State != "Paused" { // after a restored backup
				command.Action = "pause"
			}
			next, err := pool.Apply(ctx, st.ID, principal.Name, command)
			if err == receiverBusy {
				return nil, err
			}
			if err != nil || next == nil {
				next = apply(poolCommand{Action: "view"})
			}
			if next == nil || next.Store != st.ID || next.Revision < 1 || try == 5 {
				return nil, changed
			}
			view, slot = next, find(next)
			gone = slot == nil
		}
		note, info, event = info.Note, addressInfo{}, addressDeleted
	default:
		return nil, bad("pool_command", "Check the selected action.")
	}
	next := map[string]addressInfo{}
	for k, v := range latest.Addresses {
		next[k] = v
	}
	if next[key] = info; info == (addressInfo{}) {
		delete(next, key)
	}
	latest.Addresses = next
	if event != "" {
		s.noteReceiver(&latest, principal.Name, net.Name, "", address)
		last := &latest.Receivers[len(latest.Receivers)-1]
		last.Event, last.Note = event, note
	}
	if err := s.j.put("store/"+st.ID, latest); err != nil {
		return nil, err
	}
	if event == addressDeleted {
		if err := s.j.put(receiverKey(net, address), nil); err != nil {
			return nil, err
		}
	}
	c.dress(s, net, view)
	return view, nil
}
