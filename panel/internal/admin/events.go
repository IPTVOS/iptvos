package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/events"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The events of all channels and servers, and when one becomes an alert:
//
//	GET /api/admin/events?view=&hours=&kind=&severity=&server=&provider=&stream=&q=   Streams › Events
//	GET /api/admin/alert-rules          the thresholds, and the notification channels to choose from
//	PUT /api/admin/alert-rules          (admin)
func (h *Handler) registerEvents(mux *http.ServeMux) {
	view := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	mux.HandleFunc("GET /api/admin/events", view(h.listEvents))
	mux.HandleFunc("GET /api/admin/alert-rules", view(h.getAlertRules))
	mux.HandleFunc("PUT /api/admin/alert-rules", h.guard.Protect("admin", h.putAlertRules))
}

const (
	eventRows     = 200
	eventMaxHours = 90 * 24
)

// eventFilter reads the list's filter from the request ("": a bad one, said in msg).
func eventFilter(r *http.Request) (f store.StreamEventFilter, hours int, msg string) {
	q := r.URL.Query()
	num := func(name string) int64 {
		if msg != "" || q.Get(name) == "" {
			return 0
		}
		n, err := strconv.ParseInt(q.Get(name), 10, 64)
		if err != nil || n < 0 {
			msg = name + ": a number"
		}
		return n
	}
	f.Server, f.Provider, f.Stream = num("server"), num("provider"), num("stream")
	f.Text = strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(f.Text) > 100 {
		msg = "q: at most 100 characters"
	}
	if k := q.Get("kind"); k != "" {
		for _, known := range events.Kinds {
			if k == known {
				f.Kind = k
			}
		}
		if f.Kind == "" {
			msg = "kind: unknown"
		}
	}
	switch s := q.Get("severity"); s {
	case "", events.Info, events.Warning, events.Critical:
		f.Severity = s
	default:
		msg = "severity: info, warning or critical"
	}
	if q.Get("view") == "now" {
		f.Open = true // what is wrong at this moment, however long ago it began
		return f, 0, msg
	}
	hours = int(num("hours"))
	if hours <= 0 || hours > eventMaxHours {
		hours = 24
	}
	f.Since = time.Now().Add(-time.Duration(hours) * time.Hour)
	return f, hours, msg
}

func (h *Handler) listEvents(w http.ResponseWriter, r *http.Request) {
	f, hours, msg := eventFilter(r)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	ctx := r.Context()
	list, err := h.st.StreamEvents(ctx, f, eventRows)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	sev, kinds, err := h.st.StreamEventCounts(ctx, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	open, err := h.openEventCount(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	servers, providers, err := h.st.StreamEventNames(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// a staff account without the servers' or the channels' area gets no
	// link it could not open; the names stay (the list is about them)
	p := principal(r)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"rows": list, "more": len(list) == eventRows, "hours": hours, "severities": sev, "kinds": kinds, "all_kinds": events.Kinds,
		"open": open, "keep_days": h.set.Get().RetainEventsDays, "max_rows": events.MaxRows, "flap_minutes": int(events.Flap / time.Minute),
		"servers": servers, "providers": providers,
		"links": map[string]bool{"channels": p.Sees("channels"), "servers": p.Sees("servers")},
	})
}

// openEvents caches the count of what is wrong now (the menu asks for it
// with every page).
type openEvents struct {
	mu sync.Mutex
	at time.Time
	n  int64
}

func (h *Handler) openEventCount(ctx context.Context) (int64, error) {
	c := &h.openEvents
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < 5*time.Second {
		return c.n, nil
	}
	_, kinds, err := h.st.StreamEventCounts(ctx, store.StreamEventFilter{Open: true})
	if err != nil {
		return 0, err
	}
	var n int64
	for _, k := range kinds {
		n += k
	}
	c.at, c.n = time.Now(), n
	return n, nil
}

// ---- alert thresholds ----------------------------------------------------------

// AlertRulesKey is the setting the thresholds are stored under.
const AlertRulesKey = "alert_thresholds"

// AlertRules reads the thresholds (the defaults while none are stored).
func (h *Handler) AlertRules(ctx context.Context) (events.Rules, error) {
	doc, err := h.st.Setting(ctx, AlertRulesKey, "")
	if err != nil {
		return events.Rules{}, err
	}
	return events.ParseRules(doc), nil
}

type alertChannelView struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Enabled bool     `json:"enabled"`
	Events  []string `json:"events"`
}

func (h *Handler) getAlertRules(w http.ResponseWriter, r *http.Request) {
	chans, err := h.st.ListNotifyChannels(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]alertChannelView, 0, len(chans))
	for _, c := range chans {
		out = append(out, alertChannelView{ID: c.ID, Name: c.Name, Kind: c.Kind, Enabled: c.Enabled, Events: c.Events})
	}
	rules, err := h.AlertRules(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"rules": rules, "defaults": events.DefaultRules(), "channels": out,
		"timezone": h.set.Get().Timezone})
}

func (h *Handler) putAlertRules(w http.ResponseWriter, r *http.Request) {
	in, err := h.AlertRules(r.Context()) // what the request leaves out stays as it is
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, "invalid JSON")
		return
	}
	if err := in.Check(); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	doc, err := jsonText(in)
	if err == nil {
		err = h.st.SetSetting(r.Context(), AlertRulesKey, doc)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"rules": in})
}
