package webhooks

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Events the API emits.
var Events = []string{
	"line.created", "line.updated", "line.extended", "line.deleted", "line.expiring", "line.expired",
	"line.suspended", "line.unsuspended", "credits.low",
	"order.paid", "order.pending", "customer.registered",
	"ticket.created", "ticket.answered",
	"channel.down", "channel.up", "server.down", "server.up",
}

// areas: the right a staff account needs for an event; teamOnly: no
// reseller gets it.
var (
	areas = map[string]string{"channel.down": "channels", "channel.up": "channels", "server.down": "servers", "server.up": "servers",
		"ticket.created": "support", "ticket.answered": "support"}
	teamOnly = []string{"channel.down", "channel.up", "server.down", "server.up"}
)

// EventsFor are the events the hooks of account a may have (nil: the
// panel's own hooks, every event).
func EventsFor(a *store.Admin) []string {
	out := []string{}
	for _, e := range Events {
		if a != nil && store.IsResellerRole(a.Role) && slices.Contains(teamOnly, e) {
			continue
		}
		if area := areas[e]; a != nil && a.Role == "staff" && area != "" && a.Permissions[area] != "read" && a.Permissions[area] != "write" {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Ticket publishes ticket.created or ticket.answered: to everybody who may
// read the ticket. What was written stays in the panel.
func (s *Service) Ticket(ctx context.Context, name string, t *store.Ticket) {
	if s == nil {
		return
	}
	hooks, err := s.st.TicketWebhooks(context.WithoutCancel(ctx), name, t.HandlerID, t.AccountID)
	s.publish(ctx, name, hooks, err, map[string]any{
		"id": t.ID, "kind": t.Kind, "subject": t.Subject, "status": t.Status, "priority": t.Priority, "category": t.CategoryName,
		"account_id": t.AccountID, "handler_id": t.HandlerID, "line_id": t.LineID, "created_at": t.CreatedAt,
	})
}

// Reasons of channel.up.
const (
	ReasonPlaying = "playing" // it runs again
	ReasonOff     = "off"     // it is not to run any more: stopped, switched off or deleted
	ReasonQuiet   = "quiet"   // no new failure for a day: nobody watches it
)

// ChannelDown and ChannelUp publish a channel's outage and its end, as the
// stream health decides them (one each per outage).
func (s *Service) ChannelDown(ctx context.Context, id int64, name string) {
	s.team(ctx, "channel.down", map[string]any{"id": id, "name": name, "at": now()})
}

func (s *Service) ChannelUp(ctx context.Context, id int64, name, reason string) {
	s.team(ctx, "channel.up", map[string]any{"id": id, "name": name, "reason": reason, "at": now()})
}

// Health takes the health watcher's events and publishes those that say a
// stream server does not report any more, or does again.
func (s *Service) Health(key string, args map[string]string, link string) {
	name := map[string]string{"notify.health_srv_away": "server.down", "notify.resolved_srv_away": "server.up"}[key]
	if name == "" {
		return
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(link, "/servers/"), 10, 64)
	s.team(context.Background(), name, map[string]any{"id": id, "name": args["server"], "at": now()})
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

func (s *Service) team(ctx context.Context, name string, data any) {
	if s == nil {
		return
	}
	hooks, err := s.st.TeamWebhooks(context.WithoutCancel(ctx), name, areas[name])
	s.publish(ctx, name, hooks, err, data)
}
