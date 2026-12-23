package admin

import (
	"context"
	"encoding/json"
	"sort"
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
	h.openAuto(ctx, sourceQuality, "minor", "status.auto_quality", ids)
}

// openAuto opens (or updates) the incident of a source; title and message in
// every language.
func (h *Handler) openAuto(ctx context.Context, source, severity, key string, streamIDs []int64) {
	if len(streamIDs) > maxListed {
		streamIDs = nil
	}
	def := h.b.Default()
	tr := map[string]map[string]string{}
	for _, l := range h.b.Supported() {
		tr[l] = map[string]string{"title": h.b.T(l, key+"_title"), "message": h.b.T(l, key+"_message"), "resolution": h.b.T(l, "status.auto_resolved")}
	}
	raw, _ := json.Marshal(tr)
	inc := store.Incident{Title: tr[def]["title"], Message: tr[def]["message"], Resolution: tr[def]["resolution"], Translations: raw,
		StreamIDs: streamIDs, Notify: true, CreatedBy: "IPTVOS", Severity: severity, Source: source}
	cur, err := h.st.OpenIncidentBySource(ctx, source)
	if err != nil {
		return
	}
	if cur != nil {
		if cur.Title == inc.Title && cur.Severity == severity && sameIDs(cur.StreamIDs, streamIDs) {
			return
		}
		inc.ID, inc.AutoResolve = cur.ID, cur.AutoResolve
	}
	if _, err := h.st.SaveIncident(ctx, inc); err == nil && cur == nil {
		h.log.Warn("log.status_incident_opened", "title", inc.Title)
	}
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
