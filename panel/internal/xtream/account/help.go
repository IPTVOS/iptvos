package account

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
)

// Help center and incidents in the customer area:
//
//	GET  /api/account/help?q=&category=&kind=   published articles and device guides
//	GET  /api/account/help/{id}?line=           one article (guides filled in with the line's data)
//	POST /api/account/help/{id}/vote            {helpful}
//	GET  /api/account/incidents                 known problems touching the customer's lines
//	POST /api/account/tickets/{id}/rating       {rating 1–5, comment}

func (h *Handler) registerHelp(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/account/help", h.account(h.accHelp))
	mux.HandleFunc("GET /api/account/help/{id}", h.account(h.accHelpArticle))
	mux.HandleFunc("POST /api/account/help/{id}/vote", h.account(h.accHelpVote))
	mux.HandleFunc("GET /api/account/incidents", h.account(h.accIncidents))
	mux.HandleFunc("POST /api/account/tickets/{id}/rating", h.account(h.accRateTicket))
	mux.HandleFunc("GET /api/status", h.publicStatus)
	mux.HandleFunc("GET /api/status/notes", h.statusNotes)
	mux.HandleFunc("GET /api/status/feed.atom", h.statusFeed)
	mux.HandleFunc("GET /api/status/feed.rss", h.statusFeed)
	mux.HandleFunc("GET /api/maintenance", h.publicMaintenance)
}

// helpView is an article in the customer's language.
type helpView struct {
	ID         int    `json:"id"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Body       string `json:"body,omitempty"`
	Excerpt    string `json:"excerpt"`
	CategoryID *int   `json:"category_id"`
	Device     string `json:"device"`
}

func localized(a *store.KBArticle, lang string) (string, string) {
	var tr map[string]map[string]string
	_ = json.Unmarshal(a.Translations, &tr)
	title, body := a.Title, a.Body
	if v := tr[lang]["title"]; v != "" {
		title = v
	}
	if v := tr[lang]["body"]; v != "" {
		body = v
	}
	return title, body
}

func excerpt(body string) string {
	b := strings.NewReplacer("**", "", "`", "", "#", "", "{server}", "…", "{portal}", "…", "{username}", "…").Replace(body)
	b = strings.Join(strings.Fields(b), " ")
	if r := []rune(b); len(r) > 160 {
		b = string(r[:157]) + "…"
	}
	return b
}

func (h *Handler) helpLang(r *http.Request, s *session) string {
	if s.Customer != nil && s.Customer.Lang != "" {
		return s.Customer.Lang
	}
	if s.Line != nil && s.Line.LangPreference != "" {
		return s.Line.LangPreference
	}
	return h.b.Resolve(r.URL.Query().Get("lang"), "", "")
}

func (h *Handler) accHelp(w http.ResponseWriter, r *http.Request, s *session) {
	f := store.KBFilter{PublishedOnly: true, Audiences: []string{"all", "customer"}, Query: r.URL.Query().Get("q"), Kind: r.URL.Query().Get("kind"), Limit: 100}
	if c, err := strconv.Atoi(r.URL.Query().Get("category")); err == nil && c > 0 {
		f.CategoryID = &c
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n < 100 {
		f.Limit = n
	}
	list, err := h.st.KBArticles(r.Context(), f)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	lang := h.helpLang(r, s)
	out := []helpView{}
	for i := range list {
		title, body := localized(&list[i], lang)
		out = append(out, helpView{ID: list[i].ID, Kind: list[i].Kind, Title: title, Excerpt: excerpt(body), CategoryID: list[i].CategoryID, Device: list[i].Device})
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) accHelpArticle(w http.ResponseWriter, r *http.Request, s *session) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	a, err := h.st.KBArticle(r.Context(), id)
	if err != nil || !a.Published || a.Audience == "reseller" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	h.st.KBViewed(r.Context(), id)
	title, body := localized(a, h.helpLang(r, s))
	if a.Kind == "guide" {
		// The customer's own line: its login and the addresses of its provider.
		var u *store.User
		lineID, _ := strconv.ParseInt(r.URL.Query().Get("line"), 10, 64)
		if s.Line != nil {
			u = s.Line
		} else if s.Customer != nil {
			if lines, err := h.st.CustomerLines(r.Context(), s.Customer.ID); err == nil && len(lines) > 0 {
				u = &lines[0]
				for i := range lines {
					if lines[i].ID == lineID {
						u = &lines[i]
					}
				}
			}
		}
		server, portal, username := "", "", ""
		if u != nil {
			v := h.set.Get()
			base := strings.TrimRight(h.customerBase(r, u), "/")
			server, portal, username = base, v.MagPortalBase(base)+"/c/", u.Username
			if u.Kind == "mag" {
				if tok, err := h.st.EnsurePortalToken(r.Context(), u); err == nil && tok != "" {
					portal = store.PortalURL(v.MagPortalBase(base), tok)
				}
			}
		}
		body = strings.NewReplacer("{server}", server, "{portal}", portal, "{username}", username).Replace(body)
	}
	httpx.JSON(w, http.StatusOK, helpView{ID: a.ID, Kind: a.Kind, Title: title, Body: body, Excerpt: excerpt(body), CategoryID: a.CategoryID, Device: a.Device})
}

func (h *Handler) accHelpVote(w http.ResponseWriter, r *http.Request, s *session) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	var in struct {
		Helpful bool `json:"helpful"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	// one vote per session and article
	key := "kbvote:" + strconv.Itoa(id) + ":" + h.sessionKey(r)
	if ok, _ := h.c.KVSetNX(r.Context(), key, "1", 30*24*time.Hour); ok {
		_ = h.st.KBVote(r.Context(), id, in.Helpful)
	}
	w.WriteHeader(http.StatusNoContent)
}

// sessionKey identifies the signed-in browser (votes once).
func (h *Handler) sessionKey(r *http.Request) string {
	if c, err := r.Cookie(accountCookie); err == nil {
		return stbHash(c.Value)
	}
	return httpx.ClientIP(r)
}

// incidentView is a known problem in the customer's language.
type incidentView struct {
	ID       int64                 `json:"id"`
	Title    string                `json:"title"`
	Message  string                `json:"message"`
	Streams  []store.ChannelChoice `json:"streams"`
	Since    string                `json:"since"`
	Severity string                `json:"severity"` // warning | critical
	Auto     bool                  `json:"auto"`     // opened by the panel (a server is down): no "all channels" when it names none
	// Updates are the team's public updates (the status page; #187), oldest first.
	Updates []store.IncidentUpdate `json:"updates,omitempty"`
}

func incidentFor(i *store.Incident, lang string) incidentView {
	var tr map[string]map[string]string
	_ = json.Unmarshal(i.Translations, &tr)
	v := incidentView{ID: i.ID, Title: i.Title, Message: i.Message, Streams: i.Streams, Since: i.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), Severity: i.Severity, Auto: i.Source != ""}
	if t := tr[lang]["title"]; t != "" {
		v.Title = t
	}
	if m := tr[lang]["message"]; m != "" {
		v.Message = m
	}
	return v
}

func (h *Handler) accIncidents(w http.ResponseWriter, r *http.Request, s *session) {
	a, _ := h.customerActor(r, s)
	list, err := h.st.IncidentsForLines(r.Context(), a.LineIDs)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	lang := h.helpLang(r, s)
	out := []incidentView{}
	for i := range list {
		out = append(out, incidentFor(&list[i], lang))
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) accRateTicket(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	t, a, ok := h.accTicketLoad(w, r, s)
	if !ok {
		return
	}
	var in struct {
		Rating  int    `json:"rating"`
		Comment string `json:"comment"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if err := h.tickets.Rate(r.Context(), a, t, in.Rating, in.Comment); err != nil {
		h.ticketErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var _ = tickets.ErrInvalid

// SetNetworks tells an address's network and country (the GeoIP databases).
func (h *Handler) SetNetworks(f func(ip string) (asn int64, country string)) { h.networkOf = f }

// statusNotes are the operator's notes this visitor sees on the status page:
// those for everybody, and those for the network the visitor comes from. An
// answer of their own, as no cache may keep it for somebody else.
func (h *Handler) statusNotes(w http.ResponseWriter, r *http.Request) {
	if !h.set.Get().StatusPage {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	list, err := h.notes.get(r.Context(), h.st)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	type note struct {
		ID   int64     `json:"id"`
		Text string    `json:"text"`
		At   time.Time `json:"at"`
	}
	asn, country := int64(0), ""
	if h.networkOf != nil && len(list) > 0 {
		asn, country = h.networkOf(httpx.ClientIP(r))
	}
	lang := h.b.Resolve(r.URL.Query().Get("lang"), r.Header.Get("Accept-Language"), "")
	out := []note{}
	for _, n := range list {
		if n.For(asn, country) {
			out = append(out, note{n.ID, noteText(n.Texts, lang, h.b.Default()), n.CreatedAt})
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.JSON(w, http.StatusOK, out)
}

// noteCache keeps the notes for a few seconds: every open status page asks
// once a minute.
type noteCache struct {
	mu   sync.Mutex
	at   time.Time
	list []store.StatusNote
}

const noteCacheFor = 5 * time.Second

func (c *noteCache) get(ctx context.Context, st *store.Store) ([]store.StatusNote, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); now.Sub(c.at) >= noteCacheFor || c.list == nil {
		list, err := st.StatusNotes(ctx, now)
		if err != nil {
			return nil, err
		}
		c.at, c.list = now, list
	}
	return slices.DeleteFunc(slices.Clone(c.list), func(n store.StatusNote) bool { return !n.EndsAt.After(time.Now()) }), nil
}

// noteText is a note in the visitor's language, else in the panel's, in
// English or in the first there is.
func noteText(texts map[string]string, langs ...string) string {
	for _, l := range append(langs, "en") {
		if t := texts[l]; t != "" {
			return t
		}
	}
	for _, l := range slices.Sorted(maps.Keys(texts)) {
		return texts[l]
	}
	return ""
}

// publicStatus is the public status page (/status, no sign-in; #131, #187):
// the components the operator shows (their state, 90 days of bars and the
// uptime, maintenance left out), the announced maintenance, the open
// incidents with their public updates, those of the last 30 days with how
// long they lasted, and one bar per day over all incidents, in the
// visitor's language. A stream server appears only under its public name:
// never its host, address, port, version or error. Off with the setting
// status_page.
func (h *Handler) publicStatus(w http.ResponseWriter, r *http.Request) {
	if !h.set.Get().StatusPage {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	const days = 90
	now := time.Now().UTC()
	first := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	list, err := h.st.IncidentHistory(r.Context(), first)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	lang := h.b.Resolve(r.URL.Query().Get("lang"), r.Header.Get("Accept-Language"), "")
	type fixed struct {
		incidentView
		Resolved string `json:"resolved"`
		Minutes  int    `json:"minutes"`
	}
	type day struct {
		Date    string `json:"date"`
		Level   string `json:"level"` // ok | minor | warning | critical
		Minutes int    `json:"minutes"`
	}
	bars := make([]day, days)
	for d := range bars {
		bars[d] = day{Date: first.AddDate(0, 0, d).Format("2006-01-02"), Level: "ok"}
	}
	ids := make([]int64, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	updates, _ := h.st.IncidentUpdates(r.Context(), ids)
	var criticalMin float64
	open, recent := []incidentView{}, []fixed{}
	for i := range list {
		inc := &list[i]
		v := incidentFor(inc, lang)
		v.Updates = updates[inc.ID]
		end := now
		if inc.ResolvedAt != nil {
			end = inc.ResolvedAt.UTC()
		}
		if inc.Status == "open" {
			open = append(open, v)
		} else if end.After(now.Add(-30 * 24 * time.Hour)) {
			recent = append(recent, fixed{v, end.Format("2006-01-02T15:04:05Z"), int(math.Ceil(end.Sub(inc.CreatedAt).Minutes()))})
		}
		// spread the time over the days it touched
		for d := range bars {
			ds := first.AddDate(0, 0, d)
			de := ds.Add(24 * time.Hour)
			from, to := maxTime(ds, inc.CreatedAt.UTC()), minTime(de, end)
			if !to.After(from) {
				continue
			}
			bars[d].Minutes += int(to.Sub(from).Minutes() + 0.5)
			if inc.Severity == "critical" {
				criticalMin += to.Sub(from).Minutes()
			}
			if levelRank[inc.Severity] > levelRank[bars[d].Level] {
				bars[d].Level = inc.Severity
			}
		}
	}
	// newest first in the list of the last days
	for a, b := 0, len(recent)-1; a < b; a, b = a+1, b-1 {
		recent[a], recent[b] = recent[b], recent[a]
	}
	total := now.Sub(first).Minutes()
	uptime := 100 - criticalMin/total*100
	comps, maint := h.statusComponents(r, lang, now, first)
	// the headline: the worst of the components and the open incidents
	states := make([]statuspage.State, 0, len(comps)+len(open))
	for _, c := range comps {
		states = append(states, c.State)
	}
	for _, i := range open {
		if i.Severity == "critical" {
			states = append(states, statuspage.StateOutage)
		} else {
			states = append(states, statuspage.StateDegraded)
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	httpx.JSON(w, http.StatusOK, map[string]any{"open": open, "recent": recent, "days": bars, "uptime": uptime,
		"components": comps, "maintenance": maint, "overall": statuspage.Overall(states),
		"server_name": h.serverName(), "checked": now.Format("2006-01-02T15:04:05Z"),
		"check_minutes": h.set.Get().StatusCheckMinutes})
}

// statusComponents: the page's components and the announced maintenance.
func (h *Handler) statusComponents(r *http.Request, lang string, now, first time.Time) ([]statuspage.CompView, []statuspage.MaintView) {
	ctx := r.Context()
	comps, err := h.st.StatusComponents(ctx, false)
	if err != nil {
		return []statuspage.CompView{}, []statuspage.MaintView{}
	}
	periods, _ := h.st.StatusPeriodsSince(ctx, first)
	past, _ := h.st.MaintenancesSince(ctx, first)
	open, _ := h.st.OpenMaintenances(ctx)
	seen := map[int64]bool{}
	var maint []store.Maintenance
	for _, m := range append(past, open...) {
		if !seen[m.ID] {
			seen[m.ID] = true
			maint = append(maint, m)
		}
	}
	return statuspage.Page(statuspage.PageInput{Components: comps, Group: h.set.Get().StatusGroupServers, Periods: periods, Maint: maint,
		Days: 90, Now: now, Name: func(c store.StatusComponent) string { return statuspage.Name(h.b.T, c, lang) }})
}

// publicMaintenance lists the announced maintenance (the strip in the
// customer area and the reseller panel; also while the status page is off:
// the operator announced it).
func (h *Handler) publicMaintenance(w http.ResponseWriter, r *http.Request) {
	lang := h.b.Resolve(r.URL.Query().Get("lang"), r.Header.Get("Accept-Language"), "")
	open, err := h.st.OpenMaintenances(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	comps, _ := h.st.StatusComponents(r.Context(), false)
	_, maint := statuspage.Page(statuspage.PageInput{Components: comps, Maint: open, Now: time.Now(),
		Name: func(c store.StatusComponent) string { return statuspage.Name(h.b.T, c, lang) }})
	w.Header().Set("Cache-Control", "public, max-age=30")
	httpx.JSON(w, http.StatusOK, map[string]any{"maintenance": maint, "status_page": h.set.Get().StatusPage})
}

// statusFeed is the status page as Atom (feed.atom) or RSS (feed.rss): the
// incidents and the announced maintenance of the last 30 days, newest first.
func (h *Handler) statusFeed(w http.ResponseWriter, r *http.Request) {
	if !h.set.Get().StatusPage {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	since := now.Add(-30 * 24 * time.Hour)
	lang := h.b.Resolve(r.URL.Query().Get("lang"), r.Header.Get("Accept-Language"), "")
	// the links name the panel's known address (PUBLIC_URL, a domain of its
	// own, the one learned at a sign-in), never a Host header a shared cache
	// would keep; with none known the answer is not cached
	base, cache := strings.TrimRight(h.mailURL(r), "/"), "public, max-age=60"
	if base == "" {
		base, cache = strings.TrimRight(h.panelURL(r), "/"), "no-store"
	}
	page := base + "/status"
	list, err := h.st.IncidentHistory(ctx, since)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	ids := make([]int64, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	updates, _ := h.st.IncidentUpdates(ctx, ids)
	feed := statuspage.Feed{Title: h.b.T(lang, "account.st_feed_title", "name", h.serverName()), Link: page, Self: base + r.URL.Path, Updated: now}
	newest := time.Time{}
	for i := range list {
		inc := &list[i]
		v := incidentFor(inc, lang)
		upd := inc.CreatedAt
		text := v.Message
		if u := updates[inc.ID]; len(u) > 0 {
			upd, text = u[len(u)-1].CreatedAt, u[len(u)-1].Body
		}
		title := v.Title
		if inc.Status != "open" && inc.ResolvedAt != nil {
			upd = *inc.ResolvedAt
			title = h.b.T(lang, "account.st_feed_resolved", "title", v.Title)
		}
		feed.Items = append(feed.Items, statuspage.Item{ID: "incident-" + strconv.FormatInt(inc.ID, 10), Title: title, Text: text, Link: page,
			Published: inc.CreatedAt, Updated: upd})
	}
	if past, err := h.st.MaintenancesSince(ctx, since); err == nil {
		open, _ := h.st.OpenMaintenances(ctx)
		seen := map[int64]bool{}
		for _, m := range append(past, open...) {
			if seen[m.ID] || (m.State == "scheduled" && !m.Announced(now)) {
				continue
			}
			seen[m.ID] = true
			pub := m.CreatedAt
			if m.AnnounceFrom != nil && m.AnnounceFrom.After(pub) {
				pub = *m.AnnounceFrom
			}
			text := h.b.T(lang, "account.st_feed_maint", "from", m.StartsAt.UTC().Format("2006-01-02 15:04"), "to", m.EndsAt.UTC().Format("2006-01-02 15:04"))
			if m.Body != "" {
				text += "\n\n" + m.Body
			}
			feed.Items = append(feed.Items, statuspage.Item{ID: "maintenance-" + strconv.FormatInt(m.ID, 10), Title: m.Title, Text: text, Link: page,
				Published: pub, Updated: pub})
		}
	}
	sort.Slice(feed.Items, func(i, j int) bool { return feed.Items[i].Updated.After(feed.Items[j].Updated) })
	for _, it := range feed.Items {
		if it.Updated.After(newest) {
			newest = it.Updated
		}
	}
	if !newest.IsZero() {
		feed.Updated = newest
	}
	var body []byte
	ct := "application/atom+xml; charset=utf-8"
	if strings.HasSuffix(r.URL.Path, ".rss") {
		body, err = feed.RSS()
		ct = "application/rss+xml; charset=utf-8"
	} else {
		body, err = feed.Atom()
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", cache)
	_, _ = w.Write(body)
}

var levelRank = map[string]int{"ok": 0, "minor": 1, "warning": 2, "critical": 3}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
