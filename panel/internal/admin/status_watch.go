package admin

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The status watch opens an incident on the status page (and the customer
// area) on its own and closes it when the problem is over (#131): channels
// whose picture is frozen or that have no sound, light green (minor), the
// channels listed. The stream servers' outages are the status page's own
// checks since #187 (statuspage.go: a component per server, public after
// status_outage_minutes and three failed checks).
//
// A channel's picture or sound problem counts after it lasted qualityLasts;
// one good check closes.
const (
	statusWatchEvery = time.Minute
	qualityLasts     = 3 * time.Minute
	maxListed        = 500 // more channels than this: shown as "all channels"
	sourceQuality    = "auto:quality"
	qualityText      = "status.auto_quality" // its texts: …_title, …_message
)

// statusEngine is what the watch and the status page read of the stream engine.
type statusEngine interface {
	Dashboard(ctx context.Context) (streamlink.Dashboard, error)
}

// RunStatusWatch runs until ctx ends.
func (h *Handler) RunStatusWatch(ctx context.Context) {
	t := time.NewTicker(statusWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.statusCheck(ctx, time.Now())
		}
	}
}

func (h *Handler) statusCheck(ctx context.Context, now time.Time) {
	if h.streamHealth != nil {
		if since, ready := h.streamHealth.PictureSound(); ready {
			h.qualityIncident(ctx, since, now)
		}
	}
}

// qualityIncident: running channels whose picture is frozen or that have no
// sound (no audio, or silence) for qualityLasts (since: when that began).
// Loops and a low bitrate stay with the team (notifications, the channel
// list). The watch waits for the stream health's second check after a
// panel restart, so an open incident is not closed for want of reports.
func (h *Handler) qualityIncident(ctx context.Context, since map[int64]time.Time, now time.Time) {
	// a channel the open incident lists stays while its problem lasts (also
	// after a panel restart, which forgets when the problems began)
	listed := map[int64]bool{}
	if cur, err := h.st.OpenIncidentBySource(ctx, sourceQuality); err != nil {
		return
	} else if cur != nil {
		for _, id := range cur.StreamIDs {
			listed[id] = true
		}
	}
	var ids []int64
	for id, at := range since {
		if listed[id] || now.Sub(at) >= qualityLasts {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		h.closeAuto(ctx, sourceQuality)
		return
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	h.openAuto(ctx, sourceQuality, "minor", qualityText, ids)
}

// openAuto opens the incident of a source, title and message in every
// language, or updates its channels.
func (h *Handler) openAuto(ctx context.Context, source, severity, key string, streamIDs []int64) {
	if len(streamIDs) > maxListed {
		streamIDs = nil
	}
	cur, err := h.st.OpenIncidentBySource(ctx, source)
	if err != nil {
		return
	}
	if cur != nil { // only the channels follow: the rest may be the team's by now
		if !sameIDs(cur.StreamIDs, streamIDs) {
			_ = h.st.SetIncidentStreams(ctx, cur.ID, streamIDs)
		}
		return
	}
	def := h.b.Default()
	tr := map[string]map[string]string{}
	for _, l := range h.b.Supported() {
		tr[l] = map[string]string{"title": h.b.T(l, key+"_title"), "message": h.b.T(l, key+"_message"), "resolution": h.b.T(l, "status.auto_resolved")}
	}
	raw, _ := json.Marshal(tr)
	inc := store.Incident{Title: tr[def]["title"], Message: tr[def]["message"], Resolution: tr[def]["resolution"], Translations: raw,
		StreamIDs: streamIDs, Notify: true, CreatedBy: "IPTVOS", Severity: severity, Source: source}
	if _, err := h.st.SaveIncident(ctx, inc); err == nil {
		h.log.Warn("log.status_incident_opened", "title", inc.Title)
	}
}

// autoTexts are the texts the panel itself gives an incident of source in
// lang, by field.
func (h *Handler) autoTexts(ctx context.Context, source, lang string) map[string][]string {
	out := map[string][]string{"resolution": {h.b.T(lang, "status.auto_resolved")}}
	if source == sourceQuality {
		out["title"], out["message"] = []string{h.b.T(lang, qualityText+"_title")}, []string{h.b.T(lang, qualityText+"_message")}
		return out
	}
	out["message"] = []string{h.b.T(lang, "status.inc_message")}
	if key, ok := strings.CutPrefix(source, statusSourcePref); ok {
		if c, err := h.st.StatusComponent(ctx, key); err == nil {
			unnamed := c
			unnamed.PublicName = "" // the incident may be older than the name
			for _, x := range []store.StatusComponent{c, unnamed} {
				name := h.statusName(x, lang)
				out["title"] = append(out["title"], h.b.T(lang, "status.inc_degraded_title", "name", name), h.b.T(lang, "status.inc_outage_title", "name", name))
			}
		}
	}
	return out
}

// teamTexts: a text the team changed on an incident the panel opened counts
// in every language. The panel's own text goes from the languages the team
// wrote nothing for, else their customers would go on reading that one.
func (h *Handler) teamTexts(ctx context.Context, old, in *store.Incident) {
	var tr map[string]map[string]string
	if old.Source == "" || json.Unmarshal(in.Translations, &tr) != nil {
		return
	}
	changed := map[string]bool{"title": in.Title != old.Title, "message": in.Message != old.Message, "resolution": in.Resolution != old.Resolution}
	for l, m := range tr {
		auto := h.autoTexts(ctx, old.Source, l)
		for f, c := range changed {
			if c && slices.Contains(auto[f], m[f]) {
				delete(m, f)
			}
		}
	}
	in.Translations, _ = json.Marshal(tr)
}

func (h *Handler) closeAuto(ctx context.Context, source string) {
	cur, err := h.st.OpenIncidentBySource(ctx, source)
	if err != nil || cur == nil {
		return
	}
	if h.tickets != nil {
		_, _ = h.tickets.ResolveIncident(ctx, cur.ID, "IPTVOS") // answers the linked tickets
	} else {
		_, _ = h.st.ResolveIncident(ctx, cur.ID)
	}
	h.log.Info("log.status_incident_closed", "title", cur.Title)
}

func sameIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[int64]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, x := range b {
		if !m[x] {
			return false
		}
	}
	return true
}
