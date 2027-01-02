package streamlink

// The link's health per server (#188): how often its control stream
// dropped in the last hour (flaps), since when it is up, when the panel last
// heard from it (its last report), and the round trip of its pings (the
// Servers page's ping). A link that flaps is a server issue, so the health
// watcher opens an incident for it (serverissues.go). The server page also
// lists the channels the server carries and its place in each channel's
// tree (source, relay of whom, reading the provider after its parent could
// not be reached).

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Link health thresholds.
const (
	flapWindow = time.Hour // drops counted this far back
	flapIssue  = 3         // drops in the window that make an issue
)

// IssueLinkFlaps: the control stream dropped flapIssue times or more in the
// last hour.
const IssueLinkFlaps = "link_flaps"

// LinkHealth is a server's link to the panel.
type LinkHealth struct {
	Flaps       int        `json:"flaps"`                  // drops of the control stream in the last hour
	UpSince     *time.Time `json:"up_since,omitempty"`     // the current stream's start (nil: away)
	LastContact *time.Time `json:"last_contact,omitempty"` // its last report
	LastDrop    *time.Time `json:"last_drop,omitempty"`
	// RelayRTTMs is the slowest TCP connect time of its relays to their
	// parents in its last report (nil: it relays nothing)
	RelayRTTMs *float64 `json:"relay_rtt_ms,omitempty"`
	// Ingest: the ports its agent takes own encoders on (nil: an agent
	// that takes none), why one of them does not listen, and how many
	// encoders send now (ingest.go).
	Ingest *ServerIngest `json:"ingest,omitempty"`
}

// ServerIngest is a server's ingest in its last report.
type ServerIngest struct {
	SRTPort   int               `json:"srt_port"`
	RTMPPort  int               `json:"rtmp_port"`
	Errors    map[string]string `json:"errors,omitempty"` // per protocol ("srt", "rtmp")
	Receiving int               `json:"receiving"`
}

// noteDrop counts a drop of l's control stream (e.mu held).
func (l *lbLive) noteDrop(now time.Time) {
	l.drops = append(l.drops, now)
	l.trimDrops(now)
}

func (l *lbLive) trimDrops(now time.Time) {
	i := 0
	for i < len(l.drops) && now.Sub(l.drops[i]) > flapWindow {
		i++
	}
	l.drops = l.drops[i:]
}

// linkHealth is a server's link health now (e.mu held).
func linkHealth(l *lbLive, now time.Time) *LinkHealth {
	if l == nil {
		return &LinkHealth{}
	}
	l.trimDrops(now)
	h := &LinkHealth{Flaps: len(l.drops)}
	if l.connected && !l.upSince.IsZero() {
		t := l.upSince
		h.UpSince = &t
	}
	if !l.repAt.IsZero() {
		t := l.repAt
		h.LastContact = &t
	}
	if n := len(l.drops); n > 0 {
		t := l.drops[n-1]
		h.LastDrop = &t
	}
	if g := l.rep.Ingest; g != nil && l.connected {
		h.Ingest = &ServerIngest{SRTPort: g.SRTPort, RTMPPort: g.RTMPPort, Errors: g.Errors}
		for _, c := range g.Channels {
			if c.Receiving {
				h.Ingest.Receiving++
			}
		}
	}
	var worst int64 = -1
	for _, r := range l.rep.Relays {
		worst = max(worst, r.RTTMillis)
	}
	if worst >= 0 && len(l.rep.Relays) > 0 {
		ms := math.Round(float64(worst))
		h.RelayRTTMs = &ms
	}
	return h
}

// flapIssueOf is the link_flaps issue of a server whose stream dropped
// flapIssue times in the last hour.
func flapIssueOf(l *lbLive, now time.Time) *ServerIssue {
	if l == nil {
		return nil
	}
	l.trimDrops(now)
	if len(l.drops) < flapIssue {
		return nil
	}
	since := l.drops[0]
	return &ServerIssue{Kind: IssueLinkFlaps, Level: "warning", Since: &since,
		Args: map[string]string{"value": strconv.Itoa(len(l.drops))}, Alarm: true}
}

// Roles of a server in a channel's tree (CarriedChannel.Role).
const (
	CarrySource   = "source"   // it reads the provider (the source node; in multi mode every server)
	CarryRelay    = "relay"    // it pulls the channel from Parent
	CarryFallback = "fallback" // cut off from the tree: it reads the provider itself (#188)
)

// CarriedChannel is a channel a server carries in the plans in force.
type CarriedChannel struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	Parent     uint32 `json:"parent,omitempty"`
	ParentName string `json:"parent_name,omitempty"`
	Timeshift  bool   `json:"timeshift,omitempty"` // it records the channel
	Encoder    bool   `json:"encoder,omitempty"`   // the channel's main source is an own encoder, not an address
}

// carried lists the channels server id carries in the plans in force, by
// name (e.mu held).
func (e *Engine) carried(id uint32) []CarriedChannel {
	out := []CarriedChannel{}
	me := lbID(id)
	for ch, p := range e.planView {
		cid, err := strconv.ParseInt(strings.TrimPrefix(ch, "c"), 10, 64)
		if err != nil {
			continue
		}
		c := CarriedChannel{ID: cid, Name: e.chanInfo[ch].Name, Timeshift: p.Timeshift == me, Encoder: isIngest(e.chanInfo[ch].Source)}
		parent, in := p.Parent[me]
		switch {
		case slices.Contains(e.fellBack[ch], id):
			c.Role = CarryFallback
		case !in:
			continue
		case parent == "":
			c.Role = CarrySource
		default:
			c.Role, c.Parent = CarryRelay, uint32(lbNum(parent))
			c.ParentName = e.servers[c.Parent].Name
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}
