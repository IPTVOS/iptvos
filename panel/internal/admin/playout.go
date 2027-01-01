package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Custom channels (playout from the files of the stream servers).
//
//	GET    /api/admin/playout                 channels with now playing
//	POST   /api/admin/playout                 create {name, stream_slug?, logo_url, category_ids, bouquet_ids, items, server_ids}
//	GET    /api/admin/playout/{id}            channel, items, upcoming schedule
//	PUT    /api/admin/playout/{id}            {items?, restart}
//	POST   /api/admin/playout/check           {items, server_ids | stream_id}: which titles would play, before saving
//
// mode, height and audio_lang (before 2.0.4) are accepted and do nothing: the
// servers copy the files as they are.
//
// items: [{item_id, episode_id?, season?}] – a series without episode_id
// expands to all its episodes with files (or one season). at and days give a
// title a fixed time; titles with the same ones take turns.

func (h *Handler) registerPlayout(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/playout", h.protect(h.listPlayout))
	mux.HandleFunc("POST /api/admin/playout", h.protect(h.createPlayout))
	mux.HandleFunc("POST /api/admin/playout/check", h.protect(h.checkPlayout))
	mux.HandleFunc("GET /api/admin/playout/{id}", h.protect(h.getPlayout))
	mux.HandleFunc("PUT /api/admin/playout/{id}", h.protect(h.updatePlayout))
}

type playoutItemIn struct {
	ItemID    int64                `json:"item_id"`
	EpisodeID *int64               `json:"episode_id"`
	Season    int                  `json:"season"`
	FileID    *int64               `json:"file_id"` // a single file of a library folder
	Folder    *store.PlayoutFolder `json:"folder"`  // a whole folder (its files, also those added later)
	At        string               `json:"at"`      // a fixed time of day, "20:15" ("": none)
	Days      int                  `json:"days"`    // its days of the week, bit 0 is Monday (0: every day)
}

const maxPlayoutItems = 5000

var errPlayoutItems = fmt.Errorf("a channel's list holds at most %d entries; add a whole folder for more", maxPlayoutItems)

var errPlayoutSource = errors.New("invalid file or folder: only files and folders of the library roots can be played")

var errPlayoutTime = errors.New("bad fixed time: give the time as 20:15 and the days of the week as 1 to 127")

// expandItems turns the editor's items into the stored list (series -> episodes).
func (h *Handler) expandItems(r *http.Request, in []playoutItemIn) ([]store.PlayoutItem, error) {
	if len(in) > maxPlayoutItems {
		return nil, errPlayoutItems
	}
	out := []store.PlayoutItem{}
	from := 0 // where the titles of the item before begin in out
	timed := func(it playoutItemIn) {
		for ; from < len(out); from++ {
			out[from].At, out[from].Days = it.At, it.Days
		}
	}
	for n, it := range in {
		if n > 0 {
			timed(in[n-1])
		}
		if _, err := timetable.ParseAt(it.At); it.At != "" && err != nil || it.Days < 0 || it.Days > 127 || it.At == "" && it.Days != 0 {
			return nil, errPlayoutTime
		}
		if it.Folder != nil {
			p := strings.TrimLeft(it.Folder.Prefix, "/")
			if p != "" && !strings.HasSuffix(p, "/") {
				p += "/"
			}
			if strings.Contains(p, "..") || !h.st.RootExists(r.Context(), it.Folder.RootID) {
				return nil, errPlayoutSource
			}
			out = append(out, store.PlayoutItem{Folder: &store.PlayoutFolder{RootID: it.Folder.RootID, Prefix: p, Recursive: it.Folder.Recursive}})
			continue
		}
		if it.FileID != nil {
			if !h.st.FileExists(r.Context(), *it.FileID) {
				return nil, errPlayoutSource
			}
			out = append(out, store.PlayoutItem{FileID: it.FileID})
			continue
		}
		kind, err := h.st.ItemKind(r.Context(), it.ItemID)
		if err != nil {
			return nil, err
		}
		if kind == "series" && it.EpisodeID == nil {
			eps, err := h.st.SeriesEpisodes(r.Context(), it.ItemID, it.Season)
			if err != nil {
				return nil, err
			}
			for _, e := range eps {
				out = append(out, store.PlayoutItem{ItemID: it.ItemID, EpisodeID: &e})
			}
			continue
		}
		if kind == "movie" {
			it.EpisodeID = nil
		}
		out = append(out, store.PlayoutItem{ItemID: it.ItemID, EpisodeID: it.EpisodeID})
	}
	if len(in) > 0 {
		timed(in[len(in)-1])
	}
	if len(out) > maxPlayoutItems {
		return nil, errPlayoutItems // never a part of the list without a word
	}
	return out, nil
}

// oldServers refuses fixed times while a server of the channel has an agent
// that cannot play them: the channel would go off air there.
func (h *Handler) oldServers(w http.ResponseWriter, r *http.Request, items []store.PlayoutItem, servers []int) bool {
	if !slices.ContainsFunc(items, func(it store.PlayoutItem) bool { return it.At != "" }) {
		return false
	}
	names, err := store.OldPlayoutServers(r.Context(), h.st.Pool(), append([]int{}, servers...), timetable.Protocol)
	if err != nil {
		h.fail(w, r, err)
		return true
	}
	if len(names) > 0 {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.playout_old_server", "servers", strings.Join(names, ", "))
		return true
	}
	return false
}

// timesZone is the time zone of the items' fixed times: the panel's.
func (h *Handler) timesZone(items []store.PlayoutItem) string {
	for _, it := range items {
		if it.At != "" {
			return h.tz().String()
		}
	}
	return ""
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugFrom(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(name)), "-"), "-")
	if len(s) > 56 {
		s = s[:56]
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "24-7-"), "247-")
	if s == "" { // nothing Latin in it
		s = "channel"
	}
	return "247-" + s
}

type playoutView struct {
	store.PlayoutChannel
	Now      *playout.Slot   `json:"now"`
	Next     *playout.Slot   `json:"next"`
	Encoding string          `json:"encoding"` // always "copy"
	Check    playout.Summary `json:"check"`
}

func (h *Handler) playoutView(r *http.Request, c store.PlayoutChannel, plan *store.PlayoutPlan, upcoming int) (playoutView, []playout.Slot, []store.PlayoutEntry, error) {
	entries, err := playout.Entries(r.Context(), h.st, &c, plan)
	if err != nil {
		return playoutView{}, nil, nil, err
	}
	v := playoutView{PlayoutChannel: c, Encoding: "copy", Check: playout.Summarize(entries)}
	now := time.Now()
	slots := playout.Schedule(c.Epoch, c.Zone, entries, now, now.Add(30*24*time.Hour), upcoming)
	if len(slots) > 0 {
		v.Now = &slots[0]
	}
	if len(slots) > 1 {
		v.Next = &slots[1]
	}
	return v, slots, entries, nil
}

func (h *Handler) listPlayout(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListPlayout(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	plans, err := store.PlayoutPlans(r.Context(), h.st.Pool(), 0)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]playoutView, 0, len(list))
	for _, c := range list {
		v, _, _, err := h.playoutView(r, c, plans[c.StreamID], 2)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) getPlayout(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	c, err := h.st.PlayoutByStream(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	plans, err := store.PlayoutPlans(r.Context(), h.st.Pool(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, slots, entries, err := h.playoutView(r, *c, plans[id], 25)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channel": v, "items": entries, "schedule": slots})
}

// checkPlayout tells which titles of a list would play, before it is saved:
// a new channel names its servers, a saved one (stream_id) has them.
func (h *Handler) checkPlayout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items     []playoutItemIn `json:"items"`
		ServerIDs []int           `json:"server_ids"`
		StreamID  int64           `json:"stream_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.Items) > maxPlayoutItems {
		in.Items = in.Items[:maxPlayoutItems]
	}
	source := 0
	if in.StreamID != 0 {
		var err error
		if in.ServerIDs, source, err = h.st.PlayoutServers(r.Context(), in.StreamID); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	items := make([]store.PlayoutItem, len(in.Items))
	for i, it := range in.Items {
		if it.Folder == nil && it.FileID == nil { // nothing plays a folder or a file of a 1.x library
			items[i] = store.PlayoutItem{ItemID: it.ItemID, EpisodeID: it.EpisodeID}
		}
	}
	entries, err := h.st.CheckPlayout(r.Context(), items, in.ServerIDs, source)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	playout.Evaluate(entries)
	type result struct {
		DurationMS int64           `json:"duration_ms"`
		Check      store.FileCheck `json:"check"`
	}
	out := make([]result, len(entries))
	for i, e := range entries {
		out[i] = result{e.DurationMS, e.Check}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out, "check": playout.Summarize(entries)})
}

func (h *Handler) createPlayout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string          `json:"name"`
		Slug        string          `json:"stream_slug"`
		LogoURL     string          `json:"logo_url"`
		CategoryIDs []int           `json:"category_ids"`
		BouquetIDs  []int           `json:"bouquet_ids"`
		Mode        any             `json:"mode"`       // before 2.0.4: accepted, does nothing
		Height      any             `json:"height"`     // the same
		AudioLang   any             `json:"audio_lang"` // the same
		Items       []playoutItemIn `json:"items"`
		ServerIDs   []int           `json:"server_ids"` // its stream servers (#188: at least one while the panel has any)
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if ok, err := h.liveServersOK(r.Context(), in.ServerIDs); err != nil {
		h.fail(w, r, err)
		return
	} else if !ok {
		h.noServer(w, r)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Slug == "" {
		slug, err := h.st.UniqueSlug(r.Context(), slugFrom(in.Name))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		in.Slug = slug
	}
	if in.Name == "" || !slugRe.MatchString(in.Slug) {
		h.badRequest(w, r, "name and a valid stream_slug are required")
		return
	}
	items, err := h.expandItems(r, in.Items)
	if err != nil {
		h.playoutItemsFail(w, r, err)
		return
	}
	if h.oldServers(w, r, items, in.ServerIDs) {
		return
	}
	s, err := h.st.CreateStream(r.Context(), store.NewStream{
		Name: in.Name, Slug: in.Slug, SourceURL: playout.SourcePrefix, StreamType: "live",
		CategoryIDs: in.CategoryIDs, Category: map[bool]string{true: "24/7"}[len(in.CategoryIDs) == 0],
		LogoURL: in.LogoURL, EPGChannelID: playout.EPGPrefix + in.Slug,
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if len(in.ServerIDs) > 0 {
		if _, err := h.st.SetChannelStreamServers(r.Context(), s.ID, in.ServerIDs); err != nil {
			_ = h.st.DeleteStream(context.WithoutCancel(r.Context()), s.ID)
			h.fail(w, r, err)
			return
		}
	}
	if len(in.BouquetIDs) > 0 {
		if err := h.st.SetStreamBouquets(r.Context(), s.ID, in.BouquetIDs); err != nil {
			_ = h.st.DeleteStream(context.WithoutCancel(r.Context()), s.ID)
			h.fail(w, r, err)
			return
		}
	}
	if err := h.st.SavePlayout(r.Context(), s.ID, items, true, h.timesZone(items)); err != nil {
		_ = h.st.DeleteStream(context.WithoutCancel(r.Context()), s.ID)
		h.fail(w, r, err)
		return
	}
	h.play.Invalidate()
	h.log.Info("log.playout_created", "name", s.Name, "items", strconv.Itoa(len(items)))
	httpx.JSON(w, http.StatusCreated, map[string]any{"stream_id": s.ID, "stream_slug": s.Slug, "items": len(items)})
}

func (h *Handler) updatePlayout(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	c, err := h.st.PlayoutByStream(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in struct {
		Mode      any             `json:"mode"`       // before 2.0.4: accepted, does nothing
		Height    any             `json:"height"`     // the same
		AudioLang any             `json:"audio_lang"` // the same
		Items     []playoutItemIn `json:"items"`      // nil = unchanged
		Restart   bool            `json:"restart"`    // start the loop over at the first item
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	var items []store.PlayoutItem
	if in.Items != nil {
		if items, err = h.expandItems(r, in.Items); err != nil {
			h.playoutItemsFail(w, r, err)
			return
		}
		servers, _, err := h.st.PlayoutServers(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if h.oldServers(w, r, items, servers) {
			return
		}
	}
	if err := h.st.SavePlayout(r.Context(), id, items, in.Restart, h.timesZone(items)); err != nil {
		h.fail(w, r, err)
		return
	}
	h.play.Invalidate()
	// A running channel picks up the new programme right away.
	h.refreshChannels(r.Context())
	restarted, _ := h.restartPath(r.Context(), "live/"+c.Slug)
	httpx.JSON(w, http.StatusOK, map[string]any{"restarted": restarted})
}

func (h *Handler) playoutItemsFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errPlayoutSource) || errors.Is(err, errPlayoutItems) || errors.Is(err, errPlayoutTime) {
		h.badRequest(w, r, err.Error())
		return
	}
	h.fail(w, r, err)
}
