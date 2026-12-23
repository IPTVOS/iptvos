// Package tickets holds the rules of the support tickets: who writes to whom,
// who sees what, how statuses move, credentials masking, the line context,
// e-mail in and out. The admin panel and the customer area call it.
//
// Routing (one level at a time):
//
//	customer ──► the account that owns the line (team lines: the team)
//	reseller ──► the account above it ──► … ──► top-level reseller ──► the operator's team
//
// An escalation is its own ticket between two levels; the customer only ever
// talks to the account that owns the line. Only a top-level reseller reaches
// the team, and the team opens tickets only to top-level resellers.
package tickets

import (
	"context"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Actor is who acts: the team, an account of the reseller tree, or a customer.
type Actor struct {
	Team       bool
	AdminID    int64 // team member or account (0 = API key / customer)
	Role       string
	Name       string
	CustomerID int64   // customer signed in with the customer account
	LineIDs    []int64 // a customer's lines (or the one line it signed in with)
	Email      string
}

// IsCustomer: the customer area.
func (a Actor) IsCustomer() bool { return !a.Team && a.AdminID == 0 }

func (a Actor) adminPtr() *int64 {
	if a.AdminID == 0 {
		return nil
	}
	id := a.AdminID
	return &id
}

// Level is what an actor may do with a ticket.
type Level int

const (
	None      Level = iota
	Observe         // read the public conversation (accounts above the handler, the team)
	Requester       // write as the one who asked
	Handler         // answer, notes, properties, escalate
)

// Access tells the actor's level for a ticket.
func (s *Service) Access(ctx context.Context, a Actor, t *store.Ticket) Level {
	switch {
	case a.IsCustomer():
		if t.Kind != "customer" {
			return None
		}
		if a.CustomerID != 0 && t.CustomerID != nil && *t.CustomerID == a.CustomerID {
			return Requester
		}
		if t.LineID != nil && contains(a.LineIDs, *t.LineID) {
			return Requester
		}
		return None
	case a.Team:
		if t.HandlerID == nil {
			return Handler
		}
		return Observe // the team sees everything, but answers only its own
	}
	if t.HandlerID != nil && *t.HandlerID == a.AdminID {
		return Handler
	}
	if t.Kind == "escalation" && t.AccountID != nil && *t.AccountID == a.AdminID {
		return Requester
	}
	if t.HandlerID != nil {
		if up, err := s.st.IsAncestor(ctx, a.AdminID, *t.HandlerID); err == nil && up {
			return Observe
		}
	}
	return None
}

func contains(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// Box is a list view: what the actor handles, what it asked the tier above,
// or (accounts above, the team) what its tree handles.
type Box string

const (
	BoxHandle    Box = "handle"
	BoxRequested Box = "requested"
	BoxObserve   Box = "observe"
)

// Filter turns a box into the store's scope for the actor.
func (s *Service) Filter(ctx context.Context, a Actor, box Box) (store.TicketFilter, error) {
	var f store.TicketFilter
	switch {
	case a.IsCustomer():
		if a.CustomerID != 0 {
			id := a.CustomerID
			f.CustomerID = &id
		}
		f.LineIDs = a.LineIDs
	case a.Team:
		switch box {
		case BoxObserve:
			f.Any = true // everything; the handler column tells who answers
		default:
			f.HandlerTeam = true
		}
	default:
		switch box {
		case BoxRequested:
			id := a.AdminID
			f.Requester = &id
		case BoxObserve:
			sub, err := s.st.SubtreeIDs(ctx, a.AdminID)
			if err != nil {
				return f, err
			}
			f.Handlers = sub
		default:
			f.Handlers = []int64{a.AdminID}
		}
	}
	return f, nil
}

// handlerFor is who answers an account's escalation: the account above it;
// a top-level reseller's go to the team (nil).
func (s *Service) handlerFor(ctx context.Context, a Actor) (*int64, error) {
	acc, err := s.st.AdminByID(ctx, a.AdminID)
	if err != nil {
		return nil, err
	}
	if !store.IsResellerRole(acc.Role) {
		return nil, ErrNotAllowed
	}
	return acc.ParentID, nil
}
