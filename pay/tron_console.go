package main

import (
	"context"
	"net/http"
	"time"
)

// Only available on a test console with an explicitly attached provider.
// Never accept a merchant identity, destination, received amount or settlement from the browser.
type tronPool interface {
	Apply(context.Context, string, string, poolCommand) (*poolSnapshot, error)
}

type poolCommand struct {
	Action              string
	Revision            int64
	Slot                int
	Case, Order, Reason string
	Minutes, Grace      int
	Asset, Expected     string
}
type poolSnapshot struct {
	Store           string
	Revision        int64
	Minutes, Grace  int
	Current         bool
	Slots           []poolReceiver
	Reviews         []poolReview
	Links           []poolLink
	Mode, Token     string
	Scanned, Height int64
	Tracking        []watchRow
}
type poolLink struct {
	Case, Order, Amount, Asset, Actor string
}
type poolReceiver struct {
	Number                      int
	State, Order, Asset, Amount string
	Uses                        int
}
type poolReview struct {
	ID, Asset, Amount, Reason string
	Slot                      int
	FollowUp                  bool
	Candidates                []poolCandidate
}
type poolCandidate struct {
	Order, Amount, State       string
	Exact, Reference, Verified bool
}

func (c *console) poolAvailable(s *server, st payStore) bool {
	return c.pool != nil && (c.TronWatchStore == "" || c.TronWatchStore == st.ID) && c.Network == "testnet" && !st.Paused && st.Move == nil && s.canInvoice(st.ID)
}

func (c *console) poolAction(s *server, r *http.Request, principal operator, st payStore, access string) (any, error) {
	if access != "owner" || principal.Role != "merchant" || !c.poolAvailable(s, st) ||
		r.Header.Get("X-11Pay-Store") != st.ID {
		return nil, errNotFound
	}
	// Credentials terminate here. They are never serialized for the provider.
	var request struct {
		poolCommand
		Current, OTP string
	}
	if err := decodeConsole(r, &request); err != nil {
		return nil, err
	}
	in := request.poolCommand
	valid := false
	switch in.Action {
	case "view":
		valid = in.Revision == 0 && in.Slot == 0 && in.Case == ""
	case "pause", "resume":
		valid = in.Revision > 0 && in.Slot > 0 && in.Slot <= 4096 && in.Case == ""
	case "flag", "unflag":
		valid = in.Revision > 0 && in.Slot == 0 && upstreamID.MatchString(in.Case)
	case "windows":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot == 0 && in.Minutes >= 5 && in.Minutes <= 1440 && in.Grace >= 1 && in.Grace <= 1440
	case "track":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot == 0 && in.Reason == "" && watchOrder.MatchString(in.Order) && (in.Asset == "TRX" || in.Asset == "TRC20") && watchAmount.MatchString(in.Expected) && watchNonzero.MatchString(in.Expected)
	case "link":
		valid = c.TronWatchStore == "" && in.Revision > 0 && in.Slot == 0 && upstreamID.MatchString(in.Case) &&
			upstreamID.MatchString(in.Order) && in.Reason == "verified-late"
	}
	if in.Action != "windows" && (in.Minutes != 0 || in.Grace != 0) {
		valid = false
	}
	if in.Action != "track" && (in.Asset != "" || in.Expected != "") {
		valid = false
	}
	if in.Action != "link" && (in.Action != "track" && in.Order != "" || in.Reason != "" || request.Current != "" || request.OTP != "") {
		valid = false
	}
	if !valid || (in.Action == "view") != (r.PathValue("action") == "pool-view") {
		return nil, bad("pool_command", "Check the selected action.")
	}
	// The body may have arrived after a store pause or wallet rotation.
	defer s.lock("store/" + st.ID)()
	var latest payStore
	if !s.j.get("store/"+st.ID, &latest) || latest.ID != st.ID ||
		(principal.Store != st.ID && latest.Parent != principal.Store) || !c.poolAvailable(s, latest) {
		return nil, errNotFound
	}
	m, ok := c.member(s, principal.Name)
	if !ok || m.Access != "owner" || !c.sessionActive(s, principal, r) {
		return nil, denied
	}
	if in.Action == "link" {
		if err := c.verifyCurrent(s, principal, request.Current, request.OTP); err != nil {
			return nil, err
		}
		if !c.sessionActive(s, principal, r) {
			return nil, denied
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	view, err := c.pool.Apply(ctx, st.ID, principal.Name, in)
	if err == duplicateOrder || err == noReceiver {
		return nil, err
	}
	if err != nil || view == nil || view.Store != st.ID || view.Revision < 1 || (in.Action != "view" && view.Revision <= in.Revision) {
		return nil, bad("pool_changed", "Pool unavailable or changed. Refresh and check the latest state.")
	}
	if in.Action == "link" {
		for _, link := range view.Links {
			if link.Case == in.Case && link.Order == in.Order && link.Actor == principal.Name {
				return view, nil
			}
		}
		return nil, bad("pool_changed", "Link not confirmed. Refresh and check the latest state.")
	}
	return view, nil
}
