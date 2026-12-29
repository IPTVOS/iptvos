package main

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Only available on a test console with an explicitly attached provider.
// Never accept a merchant identity, payment evidence, received amount or settlement from the browser.
type tronPool interface {
	Apply(context.Context, string, string, poolCommand) (*poolSnapshot, error)
}

type poolCommand struct {
	Action              string
	Candidate           string `json:",omitempty"`
	ProofNonce          string `json:",omitempty"`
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
	Enrollment      bool
	BalancesEnabled bool
	Slots           []poolReceiver
	Reviews         []poolReview
	Links           []poolLink
	Mode, Token     string
	Scanned, Height int64
	Tracking        []watchRow
	InvoiceEnabled  bool
	Now             int64
	Bills           []testBill
}
type poolLink struct {
	Case, Order, Amount, Asset, Actor string
}
type poolReceiver struct {
	Number                      int
	Address, Challenge, Message string
	Deadline                    int64
	Verified                    bool
	Balance                     *receiverBalance
	State, Order, Asset, Amount string
	Uses                        int
	Received                    []receiverTotal `json:",omitempty"`
	Typed                       bool            `json:",omitempty"` // entered by the owner, not signed
	Info                        addressInfo
}

// What a receiver got since it was added. Display only.
type receiverTotal struct {
	Asset, Amount string
	Last          int64
}

// Display-only Shasta account balances, never evidence of a payment.
type receiverBalance struct {
	TRX, USDT string
	At        int64
	Stale     bool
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
	return c.pool != nil && (c.TronWatchStore == "" || c.TronWatchStore == st.ID) && (c.Network == "testnet" || c.live() && c.TronWatchStore != "") && !st.Paused && st.Move == nil && s.canInvoice(st.ID)
}

func (c *console) poolAction(s *server, r *http.Request, principal operator, st payStore, access string) (any, error) {
	if access != "owner" || principal.Role != "merchant" || !c.poolAvailable(s, st) ||
		r.Header.Get("X-11Pay-Store") != st.ID {
		return nil, errNotFound
	}
	// Credentials terminate here. They are never serialized for the provider.
	var request struct {
		poolCommand
		Current, OTP, Signature string
		Network                 string // which pool, empty for the first one
		Passkey                 passkeyAnswer
		Addresses               []string // typed by the owner, only with "add"
		Owned                   bool
	}
	if err := decodeConsole(r, &request); err != nil {
		return nil, err
	}
	in := request.poolCommand
	net, pool := c.network(request.Network), c.poolOf(request.Network)
	if net == nil || pool == nil {
		return nil, errNotFound
	}
	reservation := in.Action == "track" || in.Action == "invoice" || in.Action == "quickInvoice"
	valid := false
	if reservation && c.live() {
		// Test invoices and orders by hand end in a simulated delivery.
		return nil, bad("pool_command", "Check the selected action.")
	}
	var typed []string
	if in.Action == "add" {
		if in != (poolCommand{Action: "add", Revision: in.Revision}) || in.Revision < 1 || request.Signature != "" || !request.Owned || c.TronWatchStore != st.ID || r.PathValue("action") != "pool-change" {
			return nil, bad("pool_command", "Check the selected action.")
		}
		var err error
		if typed, err = net.typed(request.Addresses); err != nil {
			return nil, err
		}
	} else if len(request.Addresses) > 0 || request.Owned {
		return nil, bad("pool_command", "Check the selected action.")
	}
	switch in.Action {
	case "add":
		valid = true
	case "view":
		valid = in.Revision == 0 && in.Slot == 0 && in.Case == ""
	case "pause", "resume":
		valid = in.Revision > 0 && in.Slot > 0 && in.Slot <= 4096 && in.Case == ""
	case "flag", "unflag":
		valid = in.Revision > 0 && in.Slot == 0 && upstreamID.MatchString(in.Case)
	case "enroll":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot == 0 && net.address(in.Candidate)
	case "challenge", "prove":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot > 0 && in.Slot <= 4096
	case "windows":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot == 0 && in.Minutes >= 5 && in.Minutes <= 1440 && in.Grace >= 1 && in.Grace <= 1440
	case "track", "invoice", "quickInvoice":
		valid = c.TronWatchStore == st.ID && in.Revision > 0 && in.Case == "" && in.Slot == 0 && in.Reason == "" && watchOrder.MatchString(in.Order) && net.wire(in.Asset) && watchAmount.MatchString(in.Expected) && watchNonzero.MatchString(in.Expected)
	case "link":
		valid = c.TronWatchStore == "" && in.Revision > 0 && in.Slot == 0 && upstreamID.MatchString(in.Case) &&
			upstreamID.MatchString(in.Order) && in.Reason == "verified-late"
	}
	if in.Action != "windows" && (in.Minutes != 0 || in.Grace != 0) {
		valid = false
	}
	if !reservation && (in.Asset != "" || in.Expected != "") {
		valid = false
	}
	if in.Action != "link" && (!reservation && in.Order != "" || in.Reason != "") || in.Action != "link" && in.Action != "enroll" && in.Action != "add" && (request.Current != "" || request.OTP != "") || in.Action != "enroll" && in.Action != "link" && in.Action != "add" && request.Passkey.ID != "" {
		valid = false
	}
	if in.Action != "enroll" && in.Candidate != "" || in.ProofNonce != "" || (request.Signature != "") != (in.Action == "prove") || !valid || (in.Action == "view") != (r.PathValue("action") == "pool-view") {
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
		if err := c.verifyCurrent(s, principal, r, proofFields{request.Current, request.OTP, request.Passkey}); err != nil {
			return nil, err
		}
		if !c.sessionActive(s, principal, r) {
			return nil, denied
		}
	}
	if in.Action == "add" {
		view, err := c.addTyped(s, r, net, latest, m, typed, proofFields{request.Current, request.OTP, request.Passkey})
		if err != nil {
			return nil, err
		}
		c.dress(s, net, view)
		return view, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	unfinished := false
	if in.Action == "resume" || in.Action == "challenge" || in.Action == "prove" || in.Action == "enroll" {
		// An archived address takes no payments until the owner restores it.
		fresh, err := pool.Apply(ctx, st.ID, principal.Name, poolCommand{Action: "view"})
		if err != nil || fresh == nil || fresh.Store != st.ID {
			return nil, bad("pool_changed", "Pool unavailable or changed. Refresh and check the latest state.")
		}
		for _, slot := range fresh.Slots {
			asked := slot.Number == in.Slot || in.Action == "enroll" && strings.EqualFold(slot.Address, in.Candidate)
			if asked && slot.State != "Pending signature" && latest.archived(net, slot.Address) {
				return nil, archivedAddress
			}
		}
		if in.Action == "enroll" {
			unfinished = latest.archived(net, in.Candidate)
		}
	}
	if in.Action == "enroll" {
		if err := c.usedOnAnother(ctx, net, st.ID, principal.Name, in.Candidate); err != nil {
			return nil, err
		}
		if err := c.receiverProof(s, m, net, r, proofFields{request.Current, request.OTP, request.Passkey}); err != nil {
			return nil, err
		}
		if unfinished {
			if err := s.finishDelete(st.ID, principal.Name, net, in.Candidate); err != nil {
				return nil, err
			}
		}
	}
	if in.Action == "prove" {
		fresh, err := pool.Apply(ctx, st.ID, principal.Name, poolCommand{Action: "view"})
		if err == nil && fresh != nil && fresh.Store == st.ID && fresh.Revision == in.Revision {
			for _, slot := range fresh.Slots {
				if slot.Number == in.Slot && receiverSigned(net, slot.Address, c.receiverMessage(fresh, slot, time.Now().Unix()), request.Signature) {
					if err := c.usedOnAnother(ctx, net, st.ID, principal.Name, slot.Address); err != nil {
						return nil, err
					}
					in.ProofNonce = slot.Challenge
					break
				}
			}
		}
		if in.ProofNonce == "" {
			return nil, bad("receiver_proof", "Check your wallet address and request a fresh verification message.")
		}
	}
	view, err := pool.Apply(ctx, st.ID, principal.Name, in)
	if err == duplicateOrder || err == noReceiver || err == amountHeld {
		return nil, err
	}
	if err != nil || view == nil || view.Store != st.ID || net.Name != shasta && view.Mode != net.Name || view.Revision < 1 || (in.Action != "view" && view.Revision <= in.Revision) {
		return nil, bad("pool_changed", "Pool unavailable or changed. Refresh and check the latest state.")
	}
	if in.Action == "prove" {
		for _, slot := range view.Slots {
			if slot.Number == in.Slot && slot.Verified {
				if err := s.j.put(receiverKey(net, slot.Address), nil); err != nil { // signed now
					return nil, err
				}
				if err := s.listedReceivers(st.ID, principal.Name, net, view, slot.Address); err != nil {
					return nil, err
				}
			}
		}
	}
	if c.TronWatchStore == st.ID {
		if err := s.listedReceivers(st.ID, "", net, view); err != nil {
			return nil, err
		}
	}
	c.dress(s, net, view)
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

// dress prepares a view of the monitor for the browser. The secret of an
// enrolment never leaves the server.
func (c *console) dress(s *server, net *payNetwork, view *poolSnapshot) {
	var st payStore
	s.j.get("store/"+view.Store, &st)
	for i, slot := range view.Slots {
		var typed typedReceiver
		view.Slots[i].Info = st.Addresses[addressKey(net, slot.Address)]
		view.Slots[i].Message = c.receiverMessage(view, slot, time.Now().Unix())
		view.Slots[i].Challenge = ""
		view.Slots[i].Typed = slot.Address != "" && s.j.get(receiverKey(net, slot.Address), &typed)
	}
}
