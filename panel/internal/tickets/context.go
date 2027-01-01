package tickets

import (
	"context"
	"encoding/json"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// LineContext is what support needs to know about the line of a ticket:
// its state, where and with what it is used, why it was refused lately and
// how the channel in question is doing.
type LineContext struct {
	At      time.Time           `json:"at"`
	Line    LineInfo            `json:"line"`
	IPs     []store.LineIP      `json:"ips"`
	Denials []cache.Denial      `json:"denials"`
	Stream  *store.ChannelState `json:"stream,omitempty"`
}

type LineInfo struct {
	ID             int64      `json:"id"`
	Username       string     `json:"username"`
	Status         string     `json:"status"`
	ExpDate        *time.Time `json:"exp_date"`
	StartHours     *int       `json:"start_hours,omitempty"` // an activation code nobody has played yet (store.User)
	Expired        bool       `json:"expired"`
	IsTrial        bool       `json:"is_trial"`
	Kind           string     `json:"kind"`
	MaxConnections int        `json:"max_connections"`
	Active         int        `json:"active"`
	Package        string     `json:"package"`
	OwnerID        *int64     `json:"owner_id"`
	OwnerName      string     `json:"owner_name"`
	ISPLock        bool       `json:"isp_lock"`
	ISPName        string     `json:"isp_name"`
	AllowVPN       bool       `json:"allow_vpn"`
	Countries      []string   `json:"countries"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Context is the line's state now (nil when the line is gone).
func (s *Service) Context(ctx context.Context, lineID int64, streamID *int64) *LineContext {
	u, err := s.st.UserByID(ctx, lineID)
	if err != nil {
		return nil
	}
	return s.lineContext(ctx, u, streamID)
}

func (s *Service) lineContext(ctx context.Context, u *store.User, streamID *int64) *LineContext {
	c := &LineContext{At: time.Now().UTC(), IPs: []store.LineIP{}, Denials: []cache.Denial{}}
	c.Line = LineInfo{ID: u.ID, Username: u.Username, Status: u.Status, ExpDate: u.ExpDate, StartHours: u.StartHours, IsTrial: u.IsTrial, Kind: u.Kind,
		MaxConnections: u.MaxConnections + u.ExtraConnections, Active: u.ActiveConnections, OwnerID: u.OwnerID,
		ISPLock: u.ISPLock, ISPName: u.ISPName, AllowVPN: u.AllowVPN, Countries: u.AllowedCountries, CreatedAt: u.CreatedAt}
	if c.Line.Countries == nil {
		c.Line.Countries = []string{}
	}
	c.Line.Expired = u.ExpDate != nil && u.ExpDate.Before(time.Now())
	if s.active != nil {
		c.Line.Active = s.active(ctx, u.ID)
	}
	if u.PackageID != nil {
		if p, err := s.st.PackageByID(ctx, *u.PackageID); err == nil {
			c.Line.Package = p.Name
		}
	}
	if u.OwnerID != nil {
		if o, err := s.st.AdminByID(ctx, *u.OwnerID); err == nil {
			c.Line.OwnerName = o.Username
		}
	}
	if ips, err := s.st.LineIPs(ctx, u.ID, 5); err == nil {
		c.IPs = ips
	}
	if s.c != nil {
		c.Denials = s.c.Denials(ctx, u.ID)
	}
	if streamID != nil {
		if h, err := s.st.TicketChannelState(ctx, *streamID); err == nil {
			c.Stream = h
		}
	}
	return c
}

// snapshot is the line's state when the ticket is opened (kept with it).
func (s *Service) snapshot(ctx context.Context, u *store.User, streamID *int64) json.RawMessage {
	b, err := json.Marshal(s.lineContext(ctx, u, streamID))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}
