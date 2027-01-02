package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The status page's checks (#187, plan 24; the rules are internal/statuspage):
// every component is checked every status_check_minutes. At the first failed
// check the team hears of it: an operations incident of its own
// ("status:<key>", notifications as for any incident), or – when something
// earlier already opened one for the same thing (a server away, its play
// port, the channels' digest, the EPG) – a note on that one, so there is one
// incident, not two. The public page shows it once it lasted
// status_outage_minutes and three checks: a public incident opens
// (Tickets › Incidents, the customer area, the feeds; source
// "auto:status:<key>"), its period counts against the uptime. Two good
// checks end both. A running maintenance window covers its components: their
// checks do not count.
//
//	GET  /api/admin/status-page                        components, checks, settings
//	PUT  /api/admin/status-page/components/{key}       {public_name, hidden, position}
//	GET  /api/admin/status-page/incidents/{id}/updates the public updates of an incident
//	POST /api/admin/status-page/incidents/{id}/updates {text}: a public update
//	GET  /api/admin/maintenance                        the windows (open first)
//	POST /api/admin/maintenance                        {title, body, components, starts_at, ends_at, announce_from, broadcast, now}
//	PUT  /api/admin/maintenance/{id}                   the same fields (not now)
//	POST /api/admin/maintenance/{id}/start|end|cancel
//	POST /api/admin/maintenance/{id}/extend            {minutes}

const (
	statusFirstCheck  = 2 * time.Minute  // after the panel's start: the servers reconnect first
	statusTick        = 30 * time.Second // maintenance starts and ends, a check that is due
	statusSourcePref  = "auto:status:"   // the public incidents' source
	statusOpsPref     = "status:"        // the team's incidents' key
	statusHistoryDays = 90
	maintMaxTitle     = 120
	maintMaxBody      = 2000
	maintMaxDays      = 14 // the longest window
	maintMaxAhead     = 366 * 24 * time.Hour
)

// statusRun is the checks' state in memory: why each component failed last
// (for the team's page; never public) and when the next check is due.
type statusRun struct {
	// readOnly: a running window keeps the reseller panel read only; asked
	// again after readOnlyFor (and at once after a window changed here).
	roMu       sync.Mutex
	readOnly   bool
	readOnlyAt time.Time

	mu   sync.Mutex
	why  map[string]string
	next time.Time
	kick chan struct{}
	// probes replaces the checks (tests)
	probes func(context.Context) []statusProbe
}

// statusServers is what the checks read of the stream engine.
type statusServers interface {
	StatusServers(ctx context.Context) ([]streamlink.StatusServer, error)
}

// RunStatusPage runs the checks and the maintenance windows until ctx ends.
func (h *Handler) RunStatusPage(ctx context.Context) {
	h.status.mu.Lock()
	h.status.next = time.Now().Add(statusFirstCheck)
	h.status.mu.Unlock()
	t := time.NewTicker(statusTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-h.status.kick:
		}
		now := time.Now()
		h.maintenanceTick(ctx, now)
		h.status.mu.Lock()
		due := !now.Before(h.status.next)
		if due {
			h.status.next = now.Add(time.Duration(h.statusEvery()) * time.Minute)
		}
		h.status.mu.Unlock()
		if due {
			h.statusChecks(ctx, now)
		}
	}
}

func (h *Handler) statusEvery() int {
	if n := h.set.Get().StatusCheckMinutes; n >= 1 && n <= 15 {
		return n
	}
	return 5
}

func (h *Handler) statusRules() statuspage.Rules {
	r := statuspage.DefaultRules()
	if n := h.set.Get().StatusOutageMinutes; n >= 5 && n <= 60 {
		r.OutageAfter = time.Duration(n) * time.Minute
	}
	return r
}

// readOnlyFor is how long the answer of ResellerReadOnly is reused.
const readOnlyFor = 5 * time.Second

// ResellerReadOnly: a running maintenance window leaves the reseller panel
// open for reading only (the guard refuses every change of a reseller
// account and its API keys, adminauth/resellergates.go).
func (h *Handler) ResellerReadOnly() bool {
	h.status.roMu.Lock()
	defer h.status.roMu.Unlock()
	if time.Since(h.status.readOnlyAt) < readOnlyFor {
		return h.status.readOnly
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if on, err := h.st.ResellerReadOnly(ctx); err == nil { // a failed question keeps the last answer
		h.status.readOnly, h.status.readOnlyAt = on, time.Now()
	}
	return h.status.readOnly
}

// kickStatus runs the maintenance step now (a window started or ended by hand).
func (h *Handler) kickStatus() {
	h.status.roMu.Lock()
	h.status.readOnlyAt = time.Time{} // the window may have changed what resellers may do
	h.status.roMu.Unlock()
	select {
	case h.status.kick <- struct{}{}:
	default:
	}
}

// statusProbe is one component's check.
type statusProbe struct {
	key    string
	pos    int
	result statuspage.Result
	why    string // for the team only
	team   string // the team's name for it (notifications)
	link   string // the panel page that shows it

	unknown bool // not checked: the panel could not read whether it exists (key may be "server:", all of them)
}

// statusProbes checks every component that exists now.
func (h *Handler) statusProbes(ctx context.Context) []statusProbe {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out []statusProbe
	// the panel and the customer area: its database and cache answer
	p := statusProbe{key: "panel", pos: 10, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_panel"), link: "/settings#system"}
	if err := h.st.Ping(ctx); err != nil {
		p.result, p.why = statuspage.ResultDown, "database"
	} else if h.c != nil {
		if err := h.c.Ping(ctx); err != nil {
			p.result, p.why = statuspage.ResultDown, "cache"
		}
	}
	out = append(out, p)

	// the stream servers, one by one and together
	var servers []streamlink.StatusServer
	engineOn := false
	if e, ok := h.engine2.(statusServers); ok {
		if list, err := e.StatusServers(ctx); err == nil {
			servers, engineOn = list, true
		}
	}
	if !engineOn {
		for _, k := range []string{"server:", "servers", "live", "vod"} {
			out = append(out, statusProbe{key: k, unknown: true})
		}
	}
	if engineOn && len(servers) > 0 {
		down, bad := 0, 0
		for _, s := range servers {
			out = append(out, statusProbe{key: "server:" + strconv.FormatUint(uint64(s.ID), 10), pos: 100 + int(s.ID),
				result: statuspage.Result(s.Result), why: s.Why, team: s.Name, link: "/servers/" + strconv.FormatUint(uint64(s.ID), 10)})
			switch s.Result {
			case streamlink.StatusDown:
				down++
				bad++
			case streamlink.StatusDegraded:
				bad++
			}
		}
		agg := statusProbe{key: "servers", pos: 20, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_servers"), link: "/servers"}
		switch {
		case down == len(servers):
			agg.result, agg.why = statuspage.ResultDown, "all_servers"
		case bad > 0:
			agg.result, agg.why = statuspage.ResultDegraded, "some_servers"
		}
		out = append(out, agg)
	}

	// the live channels: the share that is down
	if e, ok := h.engine2.(statusEngine); ok && engineOn {
		if d, err := e.Dashboard(ctx); err == nil {
			c := d.Channels
			live := statusProbe{key: "live", pos: 30, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_live"), link: "/channels"}
			total := c.Running + c.Starting + c.Down
			switch {
			case len(servers) > 0 && allDown(servers):
				live.result, live.why = statuspage.ResultDown, "no_server"
			case total > 0 && c.Down == total:
				live.result, live.why = statuspage.ResultDown, "channels"
			case total > 0 && float64(c.Down) > 0.10*float64(total):
				live.result, live.why = statuspage.ResultDegraded, "channels"
			}
			out = append(out, live)
		} else {
			out = append(out, statusProbe{key: "live", unknown: true})
		}
	}

	// movies and series: a server that holds them answers
	if has, err := h.st.HasLibrary(ctx); err != nil {
		out = append(out, statusProbe{key: "vod", unknown: true})
	} else if has && engineOn {
		v := statusProbe{key: "vod", pos: 40, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_vod"), link: "/vod"}
		if len(servers) > 0 && allDown(servers) {
			v.result, v.why = statuspage.ResultDown, "no_server"
		}
		out = append(out, v)
	}

	// the TV guide: what players get still has programmes ahead. A failed import
	// alone is no outage, and a source without its subscription is the panel's
	// own affair, not its customers' news
	if srcs, err := h.st.EPGGuides(ctx); err != nil {
		out = append(out, statusProbe{key: "epg", unknown: true})
	} else if len(srcs) > 0 {
		v := statusProbe{key: "epg", pos: 50, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_epg"), link: "/epg"}
		if slices.ContainsFunc(srcs, guideRunOut) {
			v.result, v.why = statuspage.ResultDegraded, "stale"
		}
		out = append(out, v)
	}

	// the shop: on, and the payment servers that take new orders answer
	if bc, err := h.st.BillingConfig(ctx); err != nil {
		out = append(out, statusProbe{key: "shop", unknown: true})
	} else if bc.ShopEnabled {
		v := statusProbe{key: "shop", pos: 60, result: statuspage.ResultOK, team: h.b.T(h.b.Default(), "status.c_shop"), link: "/shop"}
		var pay11 string
		if c, err := h.st.SelectedPay11(ctx, nil); err == nil && c.Enabled {
			pay11 = c.Origin
		}
		if !paymentsUp(ctx, pay11) {
			v.result, v.why = statuspage.ResultDegraded, "payment"
		}
		out = append(out, v)
	}
	return out
}

func guideRunOut(s store.EPGSourceGuide) bool {
	return s.Until != nil && s.Until.Before(time.Now()) && s.LastError != epg.ErrNotEntitled.Error()
}

func allDown(list []streamlink.StatusServer) bool {
	for _, s := range list {
		if s.Result != streamlink.StatusDown {
			return false
		}
	}
	return true
}

// paymentsUp asks the public health address of the payment server in use
// ("" = none).
func paymentsUp(ctx context.Context, pay11 string) bool {
	return pay11 == "" || paymentServerUp(ctx, pay11, "/healthz")
}

func paymentServerUp(ctx context.Context, base, path string) bool {
	u, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}

// statusChecks runs one round of checks.
func (h *Handler) statusChecks(ctx context.Context, now time.Time) {
	var probes []statusProbe
	if h.status.probes != nil {
		probes = h.status.probes(ctx)
	} else {
		probes = h.statusProbes(ctx)
	}
	var keys, unknown []string
	var pos []int
	for _, p := range probes {
		if p.unknown {
			unknown = append(unknown, p.key)
			continue
		}
		keys, pos = append(keys, p.key), append(pos, p.pos)
	}
	if err := h.st.SyncStatusComponents(ctx, keys, pos, unknown); err != nil {
		h.log.Warn("log.status_checks_failed", "err", err.Error())
		return
	}
	comps, err := h.st.StatusComponents(ctx, true)
	if err != nil {
		h.log.Warn("log.status_checks_failed", "err", err.Error())
		return
	}
	byKey := map[string]store.StatusComponent{}
	for _, c := range comps {
		if c.Retired {
			h.statusRetired(ctx, c, now)
			continue
		}
		byKey[c.Key] = c
	}
	maint, _ := h.st.OpenMaintenances(ctx)
	rules := h.statusRules()
	group := h.set.Get().StatusGroupServers
	why := map[string]string{}
	for _, p := range probes {
		c, ok := byKey[p.key]
		if !ok || p.unknown {
			continue
		}
		why[p.key] = p.why
		inMaint := false
		for _, m := range maint {
			if m.State == "running" && m.Covers(p.key) {
				inMaint = true
			}
		}
		st := statuspage.Comp{State: statuspage.State(c.State), Last: statuspage.Result(c.LastResult), Fails: c.Fails, Goods: c.Goods,
			FailSince: c.FailSince, Alerted: c.OpsKey != ""}
		ch := statuspage.Step(&st, p.result, inMaint, now, rules)
		c.State, c.LastResult, c.Fails, c.Goods, c.FailSince = string(st.State), string(st.Last), st.Fails, st.Goods, st.FailSince
		c.LastCheck = &now
		name := h.statusName(c, h.b.Default())
		if ch.Alert && p.key != "servers" { // the servers' row: each server tells the team itself
			c.OpsKey, c.OpsOwn = h.statusAlert(ctx, p, name, rules)
		}
		opsWas := c.OpsKey // a window that begins ends the link and the public incident at once
		if ch.Clear && c.OpsKey != "" {
			// over (two good checks), or a maintenance window began: its
			// checks pause, so the team's incident of its own ends
			msg, kind := "notify.status_recovered", "status_ok"
			if ch.Maint {
				msg, kind = "notify.status_maintenance", "status_maint"
			}
			if c.OpsOwn && h.notify != nil {
				h.notify.Resolve(notify.TypeHealth, c.OpsKey, msg, map[string]string{"component": p.team, "public": name}, p.link)
			} else {
				h.opsNote(ctx, c.OpsKey, kind, "")
			}
			c.OpsKey, c.OpsOwn = "", false
		}
		if ch.Public() {
			if err := h.st.SetStatusPeriod(ctx, c.Key, c.State, now); err != nil {
				h.log.Warn("log.status_checks_failed", "err", err.Error())
			}
			public := statuspage.Shown(c, group)
			switch st.State {
			case statuspage.StateDegraded, statuspage.StateOutage:
				if public {
					c.IncidentID = h.statusIncident(ctx, c, st.State)
					if ch.Started && c.OpsKey != "" {
						h.opsNote(ctx, c.OpsKey, "public", name)
					}
				}
			default: // over, or a maintenance window took it
				if c.IncidentID != nil {
					h.closeStatusIncident(ctx, *c.IncidentID)
					c.IncidentID = nil
					if opsWas != "" {
						h.opsNote(ctx, opsWas, "public_end", name)
					}
				}
			}
		}
		if err := h.st.SaveStatusCheck(ctx, c); err != nil {
			h.log.Warn("log.status_checks_failed", "err", err.Error())
		}
	}
	h.status.mu.Lock()
	h.status.why = why
	h.status.mu.Unlock()
	h.st.PruneStatusHistory(ctx, now.AddDate(0, 0, -(statusHistoryDays+5)))
}

// statusRetired ends what a component that is gone (a deleted server, the
// shop switched off) left open: nothing checks it any more, so nothing else
// would. The team's incident of its own, the public one, the period.
func (h *Handler) statusRetired(ctx context.Context, c store.StatusComponent, now time.Time) {
	if c.State == string(statuspage.StateOK) && c.OpsKey == "" && c.IncidentID == nil && c.Fails == 0 {
		return
	}
	if c.OpsKey != "" {
		if !c.OpsOwn {
			h.opsNote(ctx, c.OpsKey, "status_gone", "")
		} else if h.notify != nil {
			open, err := h.st.OpsIncidents(ctx, false, 500)
			if err != nil {
				return // the next round
			}
			for _, i := range open {
				if i.Key == c.OpsKey {
					h.notify.Notify(notify.Event{Type: notify.TypeHealth, Level: notify.LevelResolved, Key: "notify.status_gone", Link: "/incidents/" + strconv.FormatInt(i.ID, 10), Incident: i.Key,
						Args: map[string]string{"component": i.Args["component"], "public": i.Args["public"]}})
				}
			}
		}
	}
	if err := h.st.SetStatusPeriod(ctx, c.Key, string(statuspage.StateOK), now); err != nil {
		h.log.Warn("log.status_checks_failed", "err", err.Error())
		return
	}
	if c.IncidentID != nil {
		h.closeStatusIncident(ctx, *c.IncidentID)
	}
	c.State, c.LastResult, c.Fails, c.Goods, c.FailSince = string(statuspage.StateOK), string(statuspage.ResultOK), 0, 0, nil
	c.OpsKey, c.OpsOwn, c.IncidentID = "", false, nil
	if err := h.st.SaveStatusCheck(ctx, c); err != nil {
		h.log.Warn("log.status_checks_failed", "err", err.Error())
	}
}

// statusAlert tells the team at a component's first failed check: a note on
// an incident something else opened for the same thing, else an incident of
// its own. Returns its key and whether it is the component's own.
func (h *Handler) statusAlert(ctx context.Context, p statusProbe, public string, rules statuspage.Rules) (string, bool) {
	if open, err := h.st.OpsIncidents(ctx, false, 500); err == nil {
		for _, i := range open {
			if i.Link == p.link && !strings.HasPrefix(i.Key, statusOpsPref) {
				_ = h.st.AddOpsIncidentNote(ctx, i.ID, "status", "auto", public)
				return i.Key, false
			}
		}
	}
	if h.notify == nil {
		return "", false
	}
	level := notify.LevelWarning
	if p.result == statuspage.ResultDown {
		level = notify.LevelCritical
	}
	key := statusOpsPref + p.key
	h.notify.Notify(notify.Event{Type: notify.TypeHealth, Level: level, Key: "notify.status_failed", Link: p.link, Incident: key, ResolveAfter: -1,
		Args: map[string]string{"component": p.team, "public": public, "minutes": strconv.Itoa(int(rules.OutageAfter.Minutes()))}})
	return key, true
}

// opsNote adds a note of kind to the open operations incident of key.
func (h *Handler) opsNote(ctx context.Context, key, kind, text string) {
	open, err := h.st.OpsIncidents(ctx, false, 500)
	if err != nil {
		return
	}
	for _, i := range open {
		if i.Key == key {
			_ = h.st.AddOpsIncidentNote(ctx, i.ID, kind, "auto", text)
			return
		}
	}
}

// statusName is a component's public name in lang: the operator's, or the
// panel's word for it ("Playback 2" for a server: never its own name).
func (h *Handler) statusName(c store.StatusComponent, lang string) string {
	return statuspage.Name(h.b.T, c, lang)
}

func statusDefaultName(t func(lang, key string, args ...string) string, key, lang string) string {
	return statuspage.DefaultName(t, key, lang)
}

// statusIncident opens or updates the public incident of a component.
func (h *Handler) statusIncident(ctx context.Context, c store.StatusComponent, st statuspage.State) *int64 {
	sev := "warning"
	titleKey := "status.inc_degraded_title"
	if st == statuspage.StateOutage {
		sev, titleKey = "critical", "status.inc_outage_title"
	}
	tr := map[string]map[string]string{}
	for _, l := range h.b.Supported() {
		name := h.statusName(c, l)
		tr[l] = map[string]string{"title": h.b.T(l, titleKey, "name", name), "message": h.b.T(l, "status.inc_message"), "resolution": h.b.T(l, "status.auto_resolved")}
	}
	def := h.b.Default()
	raw, _ := json.Marshal(tr)
	inc := store.Incident{Title: tr[def]["title"], Message: tr[def]["message"], Resolution: tr[def]["resolution"], Translations: raw,
		Notify: true, CreatedBy: "IPTVOS", Severity: sev, Source: statusSourcePref + c.Key}
	cur, err := h.st.OpenIncidentBySource(ctx, inc.Source)
	if err != nil {
		return c.IncidentID
	}
	if cur != nil {
		if cur.Severity == sev {
			return &cur.ID
		}
		// only the level and the title follow, and a title the team wrote stays
		var old map[string]map[string]string
		_ = json.Unmarshal(cur.Translations, &old)
		titles, title := map[string]string{}, ""
		for l, m := range tr {
			if slices.Contains(h.autoTexts(ctx, cur.Source, l)["title"], old[l]["title"]) {
				titles[l] = m["title"]
			}
		}
		if slices.Contains(h.autoTexts(ctx, cur.Source, def)["title"], cur.Title) {
			title = inc.Title
		}
		if err := h.st.SetIncidentLevel(ctx, cur.ID, sev, title, titles); err != nil {
			h.log.Warn("log.status_checks_failed", "err", err.Error())
		}
		return &cur.ID
	}
	id, err := h.st.SaveIncident(ctx, inc)
	if err != nil {
		return c.IncidentID
	}
	h.log.Warn("log.status_incident_opened", "title", inc.Title)
	return &id
}

func (h *Handler) closeStatusIncident(ctx context.Context, id int64) {
	if h.tickets != nil {
		_, _ = h.tickets.ResolveIncident(ctx, id, "IPTVOS") // answers the linked tickets
	} else {
		_, _ = h.st.ResolveIncident(ctx, id)
	}
}

// ---- maintenance ------------------------------------------------------------------

// maintenanceTick starts and ends the windows on time and keeps the apps'
// broadcast message while one is announced.
func (h *Handler) maintenanceTick(ctx context.Context, now time.Time) {
	list, err := h.st.OpenMaintenances(ctx)
	if err != nil {
		return
	}
	for _, m := range list {
		switch {
		case m.State == "scheduled" && !now.Before(m.StartsAt):
			if h.st.SetMaintenanceState(ctx, m.ID, "running", now, "scheduled") == nil {
				h.log.Info("log.maintenance_started", "title", m.Title)
				m.State = "running"
			}
		case m.State == "running" && !now.Before(m.EndsAt):
			if h.st.SetMaintenanceState(ctx, m.ID, "done", now, "running") == nil {
				h.log.Info("log.maintenance_ended", "title", m.Title)
				m.State = "done"
			}
		}
		h.maintBroadcast(ctx, m, now)
	}
	// windows that ended by hand: their message goes
	if done, err := h.st.Maintenances(ctx, 20); err == nil {
		for _, m := range done {
			if (m.State == "done" || m.State == "cancelled") && m.BroadcastSet != nil {
				h.maintBroadcast(ctx, m, now)
			}
		}
	}
}

// maintBroadcast sets the broadcast message while a window with broadcast
// is announced, and puts the one before back afterwards (unless someone
// changed it meanwhile).
func (h *Handler) maintBroadcast(ctx context.Context, m store.Maintenance, now time.Time) {
	want := m.Broadcast && m.Announced(now)
	cur := h.set.Get().BroadcastMessage
	switch {
	case want && m.BroadcastSet == nil:
		text := h.maintText(m)
		if _, err := h.set.Update(ctx, map[string]any{"broadcast_message": text}); err == nil {
			_ = h.st.SetMaintenanceBroadcast(ctx, m.ID, &text, &cur)
		}
	case want && *m.BroadcastSet != h.maintText(m) && cur == *m.BroadcastSet: // its times changed
		text := h.maintText(m)
		if _, err := h.set.Update(ctx, map[string]any{"broadcast_message": text}); err == nil {
			_ = h.st.SetMaintenanceBroadcast(ctx, m.ID, &text, m.BroadcastWas)
		}
	case !want && m.BroadcastSet != nil:
		// as it is now: a window that ended a moment ago may have passed its
		// message on to this one
		if x, err := h.st.MaintenanceByID(ctx, m.ID); err != nil {
			return // the next tick
		} else if m.BroadcastWas = x.BroadcastWas; x.BroadcastSet == nil {
			return
		}
		was := ""
		if m.BroadcastWas != nil {
			was = *m.BroadcastWas
		}
		if cur == *m.BroadcastSet {
			_, _ = h.set.Update(ctx, map[string]any{"broadcast_message": was})
		} else if h.st.PassMaintenanceBroadcast(ctx, *m.BroadcastSet, was) != nil {
			return
		}
		_ = h.st.SetMaintenanceBroadcast(ctx, m.ID, nil, nil)
	}
}

// maintText is the broadcast message of a window: its title and times in
// the panel's time zone (at most 500 characters, the setting's limit).
func (h *Handler) maintText(m store.Maintenance) string {
	loc := time.UTC
	if l, err := time.LoadLocation(h.set.Get().Timezone); err == nil {
		loc = l
	}
	lang := h.b.Default()
	s, e := m.StartsAt.In(loc), m.EndsAt.In(loc)
	end := e.Format("15:04")
	if s.YearDay() != e.YearDay() || s.Year() != e.Year() {
		end = e.Format("02.01. 15:04")
	}
	text := h.b.T(lang, "status.maint_broadcast", "title", m.Title, "from", s.Format("02.01. 15:04"), "to", end, "tz", s.Format("MST"))
	if r := []rune(text); len(r) > 500 {
		text = string(r[:499]) + "…"
	}
	return text
}

// ---- API --------------------------------------------------------------------------

func (h *Handler) registerStatusPage(mux *http.ServeMux) {
	read := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", next) }
	write := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/status-page", read(h.statusPageView))
	mux.HandleFunc("PUT /api/admin/status-page/components/{key}", write(h.statusComponentSet))
	mux.HandleFunc("GET /api/admin/status-page/incidents/{id}/updates", read(h.incidentUpdates))
	mux.HandleFunc("POST /api/admin/status-page/incidents/{id}/updates", write(h.incidentUpdateAdd))
	mux.HandleFunc("GET /api/admin/maintenance", read(h.maintList))
	mux.HandleFunc("POST /api/admin/maintenance", write(h.maintCreate))
	mux.HandleFunc("PUT /api/admin/maintenance/{id}", write(h.maintEdit))
	mux.HandleFunc("POST /api/admin/maintenance/{id}/{action}", write(h.maintAction))
}

type statusCompView struct {
	store.StatusComponent
	Kind        string `json:"kind"` // panel | servers | server | live | vod | epg | shop
	TeamName    string `json:"team_name"`
	DefaultName string `json:"default_name"`
	Name        string `json:"name"` // what the public page shows
	Shown       bool   `json:"shown"`
	Why         string `json:"why,omitempty"`
	OpsID       int64  `json:"ops_incident_id,omitempty"`
}

func (h *Handler) statusPageView(w http.ResponseWriter, r *http.Request) {
	comps, err := h.st.StatusComponents(r.Context(), false)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	lang := h.reqLang(r)
	h.status.mu.Lock()
	why, next := h.status.why, h.status.next
	h.status.mu.Unlock()
	names := map[uint32]string{}
	if e, ok := h.engine2.(statusServers); ok {
		if list, err := e.StatusServers(r.Context()); err == nil {
			for _, s := range list {
				names[s.ID] = s.Name
			}
		}
	}
	ops := map[string]int64{}
	if open, err := h.st.OpsIncidents(r.Context(), false, 500); err == nil {
		for _, i := range open {
			ops[i.Key] = i.ID
		}
	}
	set := h.set.Get()
	out := []statusCompView{}
	for _, c := range comps {
		v := statusCompView{StatusComponent: c, Kind: c.Key, DefaultName: statusDefaultName(h.b.T, c.Key, lang), Name: h.statusName(c, lang),
			Shown: statuspage.Shown(c, set.StatusGroupServers), Why: why[c.Key], OpsID: ops[c.OpsKey]}
		v.TeamName = v.DefaultName
		if id, ok := strings.CutPrefix(c.Key, "server:"); ok {
			v.Kind = "server"
			if n, err := strconv.ParseUint(id, 10, 32); err == nil && names[uint32(n)] != "" {
				v.TeamName = names[uint32(n)]
			}
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"components": out, "next_check": next, "enabled": set.StatusPage,
		"check_minutes": h.statusEvery(), "outage_minutes": int(h.statusRules().OutageAfter.Minutes()), "group_servers": set.StatusGroupServers})
}

func (h *Handler) reqLang(r *http.Request) string {
	if l := r.URL.Query().Get("lang"); l != "" {
		return h.b.Resolve(l)
	}
	return h.b.ForRequest(r, "")
}

func (h *Handler) statusComponentSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PublicName string `json:"public_name"`
		Hidden     bool   `json:"hidden"`
		Position   int    `json:"position"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.PublicName = strings.TrimSpace(in.PublicName)
	if len([]rune(in.PublicName)) > 60 || strings.ContainsAny(in.PublicName, "\r\n") || in.Position < 0 || in.Position > 100000 {
		h.badRequest(w, r, "public_name: up to 60 characters on one line; position: 0–100000")
		return
	}
	if err := h.st.SetStatusComponent(r.Context(), r.PathValue("key"), in.PublicName, in.Hidden, in.Position); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) incidentUpdates(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m, err := h.st.IncidentUpdates(r.Context(), []int64{id})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list := m[id]
	if list == nil {
		list = []store.IncidentUpdate{}
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) incidentUpdateAdd(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || len([]rune(in.Text)) > 2000 {
		h.badRequest(w, r, "a text of up to 2000 characters")
		return
	}
	inc, err := h.st.IncidentByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// the right "servers" is enough for what the status watch opened; the rest is the support team's
	if !strings.HasPrefix(inc.Source, "auto:") && !principal(r).Writes("support") {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	u, err := h.st.AddIncidentUpdate(r.Context(), id, in.Text, principalName(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, u)
}

func (h *Handler) maintList(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.Maintenances(r.Context(), 100)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"maintenance": list, "now": time.Now().UTC()})
}

type maintIn struct {
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	Components   []string   `json:"components"`
	StartsAt     *time.Time `json:"starts_at"`
	EndsAt       *time.Time `json:"ends_at"`
	AnnounceFrom *time.Time `json:"announce_from"`
	Broadcast    bool       `json:"broadcast"`
	// ResellerReadOnly: while it runs the reseller panel is open for reading only.
	ResellerReadOnly bool `json:"reseller_read_only"`
	// Now starts it at once (an emergency: no announcement ahead).
	Now bool `json:"now"`
	// Minutes is the length when it starts now without an end (default 60).
	Minutes int `json:"minutes"`
}

// maintCheck turns the input into a window; the error names the field.
func (h *Handler) maintCheck(r *http.Request, in maintIn, now time.Time, create bool) (store.Maintenance, string) {
	m := store.Maintenance{Title: strings.TrimSpace(in.Title), Body: strings.TrimSpace(in.Body), Broadcast: in.Broadcast, ResellerReadOnly: in.ResellerReadOnly, Components: []string{}}
	if m.Title == "" || len([]rune(m.Title)) > maintMaxTitle || strings.ContainsAny(m.Title, "\r\n") {
		return m, "title: 1–120 characters on one line"
	}
	if len([]rune(m.Body)) > maintMaxBody {
		return m, "body: up to 2000 characters"
	}
	known := map[string]bool{"servers": true}
	if comps, err := h.st.StatusComponents(r.Context(), false); err == nil {
		for _, c := range comps {
			known[c.Key] = true
		}
	}
	for _, c := range in.Components {
		if !known[c] {
			return m, "components: unknown component " + strconv.Quote(c)
		}
		m.Components = append(m.Components, c)
	}
	if create && in.Now {
		m.StartsAt, m.Emergency, m.State = now, true, "running"
		m.StartedAt = &now
		mins := in.Minutes
		if mins == 0 {
			mins = 60
		}
		m.EndsAt = now.Add(time.Duration(mins) * time.Minute)
		if in.EndsAt != nil {
			m.EndsAt = *in.EndsAt
		}
	} else {
		if in.StartsAt == nil || in.EndsAt == nil {
			return m, "starts_at and ends_at are required"
		}
		m.StartsAt, m.EndsAt = *in.StartsAt, *in.EndsAt
		if create && m.StartsAt.Before(now.Add(-time.Minute)) {
			return m, "starts_at: in the past (start it now instead)"
		}
		if m.StartsAt.After(now.Add(maintMaxAhead)) {
			return m, "starts_at: more than a year ahead"
		}
		m.AnnounceFrom = in.AnnounceFrom
		if m.AnnounceFrom != nil && m.AnnounceFrom.After(m.StartsAt) {
			return m, "announce_from: after the start"
		}
	}
	if !m.EndsAt.After(m.StartsAt) || m.EndsAt.Sub(m.StartsAt) > maintMaxDays*24*time.Hour {
		return m, "ends_at: after the start, at most 14 days later"
	}
	return m, ""
}

func (h *Handler) maintCreate(w http.ResponseWriter, r *http.Request) {
	var in maintIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	m, bad := h.maintCheck(r, in, time.Now(), true)
	if bad != "" {
		h.badRequest(w, r, bad)
		return
	}
	m.CreatedBy = principalName(r)
	id, err := h.st.SaveMaintenance(r.Context(), m)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.kickStatus()
	m, _ = h.st.MaintenanceByID(r.Context(), id)
	httpx.JSON(w, http.StatusCreated, m)
}

func (h *Handler) maintEdit(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	cur, err := h.st.MaintenanceByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in maintIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if cur.State == "running" { // a running window keeps its start, and it is announced
		s := cur.StartsAt
		in.StartsAt, in.AnnounceFrom = &s, nil
	}
	m, bad := h.maintCheck(r, in, time.Now(), false)
	if bad != "" {
		h.badRequest(w, r, bad)
		return
	}
	m.ID = id
	if _, err := h.st.SaveMaintenance(r.Context(), m); err != nil {
		h.fail(w, r, err)
		return
	}
	h.kickStatus()
	m, _ = h.st.MaintenanceByID(r.Context(), id)
	httpx.JSON(w, http.StatusOK, m)
}

func (h *Handler) maintAction(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	now := time.Now()
	ctx := r.Context()
	var err error
	switch act := r.PathValue("action"); act {
	case "start": // ahead of its time
		err = h.st.StartMaintenance(ctx, id, now)
	case "end": // early
		err = h.st.SetMaintenanceState(ctx, id, "done", now, "running")
		if err == nil {
			_ = h.st.SetMaintenanceEnd(ctx, id, now)
		}
	case "cancel":
		err = h.st.SetMaintenanceState(ctx, id, "cancelled", now, "scheduled")
	case "extend":
		var in struct {
			Minutes int `json:"minutes"`
		}
		if e := decode(w, r, &in); e != nil || in.Minutes < 1 || in.Minutes > maintMaxDays*24*60 {
			h.badRequest(w, r, "minutes: 1–20160")
			return
		}
		m, e := h.st.MaintenanceByID(ctx, id)
		if e != nil {
			h.fail(w, r, e)
			return
		}
		err = h.st.SetMaintenanceEnd(ctx, id, m.EndsAt.Add(time.Duration(in.Minutes)*time.Minute))
	default:
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.maintenance_state")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.kickStatus()
	m, _ := h.st.MaintenanceByID(ctx, id)
	httpx.JSON(w, http.StatusOK, m)
}
