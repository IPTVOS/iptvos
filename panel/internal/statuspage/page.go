package statuspage

import (
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The public page's components as /api/status gives them: only what the
// operator chose to show, under its public name; a stream server never with
// its host, address, port, version or error (the panel's own name for it is
// not used either: the default public name is "Playback n").

// CompView is a component on the public page.
type CompView struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	State  State   `json:"state"`
	Uptime float64 `json:"uptime"` // percent over the days shown, maintenance left out
	Days   []Day   `json:"days"`
}

// MaintView is an announced maintenance on the public page.
type MaintView struct {
	ID         int64     `json:"id"`
	Title      string    `json:"title"`
	Body       string    `json:"body"`
	State      string    `json:"state"` // scheduled | running
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	Components []string  `json:"components"` // public names; empty: everything
	Emergency  bool      `json:"emergency,omitempty"`
	// ResellerReadOnly: while it runs the reseller panel changes nothing.
	ResellerReadOnly bool `json:"reseller_read_only,omitempty"`
}

// PageInput is what the page is built from.
type PageInput struct {
	Components []store.StatusComponent
	// Name is a component's public name (its own, or the panel's word for
	// it in the visitor's language).
	Name    func(c store.StatusComponent) string
	Group   bool // the stream servers as one row ("servers") instead of one each
	Periods []store.StatusPeriod
	Maint   []store.Maintenance // running and done since the first day, and the open ones
	Days    int
	Now     time.Time
}

// IsServer: the component is one stream server.
func IsServer(key string) bool { return strings.HasPrefix(key, "server:") }

// Shown reports whether the public page shows a component.
func Shown(c store.StatusComponent, group bool) bool {
	if c.Hidden || c.Retired {
		return false
	}
	if group {
		return !IsServer(c.Key)
	}
	return c.Key != "servers"
}

// Page builds the public components and the announced maintenance.
func Page(in PageInput) ([]CompView, []MaintView) {
	if in.Days <= 0 {
		in.Days = 90
	}
	byComp := map[string][]Period{}
	for _, p := range in.Periods {
		byComp[p.Component] = append(byComp[p.Component], Period{State: State(p.State), Start: p.StartedAt, End: p.EndedAt})
	}
	running := map[string]bool{}
	var maintOpen []store.Maintenance
	for _, m := range in.Maint {
		if m.State == "cancelled" || m.State == "scheduled" {
			if m.State == "scheduled" && m.Announced(in.Now) {
				maintOpen = append(maintOpen, m)
			}
			continue
		}
		if m.State == "running" {
			maintOpen = append(maintOpen, m)
		}
		start := m.StartsAt
		if m.StartedAt != nil {
			start = *m.StartedAt
		}
		var end *time.Time
		if m.State == "done" {
			e := m.EndsAt
			if m.EndedAt != nil {
				e = *m.EndedAt
			}
			end = &e
		}
		for _, c := range in.Components {
			if m.Covers(c.Key) {
				byComp[c.Key] = append(byComp[c.Key], Period{State: StateMaintenance, Start: start, End: end})
				if m.State == "running" {
					running[c.Key] = true
				}
			}
		}
	}
	comps := []CompView{}
	names := map[string]string{}
	for _, c := range in.Components {
		names[c.Key] = in.Name(c)
		if !Shown(c, in.Group) {
			continue
		}
		days, up := Days(byComp[c.Key], in.Days, in.Now, c.CreatedAt)
		st := State(c.State)
		if running[c.Key] {
			st = StateMaintenance
		} else if st == StateMaintenance { // the window ended since the last check
			st = StateOK
		}
		comps = append(comps, CompView{Key: c.Key, Name: names[c.Key], State: st, Uptime: up, Days: days})
	}
	maint := []MaintView{}
	for _, m := range maintOpen {
		v := MaintView{ID: m.ID, Title: m.Title, Body: m.Body, State: m.State, StartsAt: m.StartsAt, EndsAt: m.EndsAt, Components: []string{}, Emergency: m.Emergency, ResellerReadOnly: m.ResellerReadOnly}
		for _, k := range m.Components {
			if n := names[k]; n != "" {
				v.Components = append(v.Components, n)
			} else if k == "servers" {
				v.Components = append(v.Components, names["servers"])
			}
		}
		maint = append(maint, v)
	}
	sort.SliceStable(maint, func(i, j int) bool {
		if (maint[i].State == "running") != (maint[j].State == "running") {
			return maint[i].State == "running"
		}
		return maint[i].StartsAt.Before(maint[j].StartsAt)
	})
	return comps, maint
}

// Translator is the i18n bundle's T.
type Translator func(lang, key string, args ...string) string

// DefaultName is the panel's word for a component in lang (status.c_*): a
// stream server is "Playback <its number>", never its own name.
func DefaultName(t Translator, key, lang string) string {
	if id, ok := strings.CutPrefix(key, "server:"); ok {
		return t(lang, "status.c_server", "n", id)
	}
	return t(lang, "status.c_"+key)
}

// Name is a component's public name: the operator's, else DefaultName.
func Name(t Translator, c store.StatusComponent, lang string) string {
	if c.PublicName != "" {
		return c.PublicName
	}
	return DefaultName(t, c.Key, lang)
}
