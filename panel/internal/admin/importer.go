package admin

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/m3u"
	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

//	POST /api/admin/import/preview  {url | provider_id, entries}  → groups with counts (and their channels)
//	POST /api/admin/import          {url | provider_id, mapping, exclude, server_ids, archive_days, archive_server_id}
//	                                (legacy: {groups, bouquets, extra_categories, adult_groups})
//
// The review (mapping) decides per playlist group: the target category (an
// existing one or a new name, live or vod), adult flag, bouquets (existing
// ones and/or a new one) and delivery (on demand, servers, catch-up; nil =
// the request's defaults). Per channel (entries, identified by their position
// in the group plus URL) it may change name, logo, EPG id, category and what
// happens with a duplicate: add, skip or update the existing channel.
//
// Duplicates are existing channels of the same type with the same source URL,
// the same stream of the same provider, the same EPG id or the same
// normalised name (see matchExisting). Defaults: URL match → skip, other
// match → update (new source, logo, EPG id; category, bouquets and settings
// stay), no match → add.
//
// A VOD group may go to a remote series library instead (as_series plus the
// request's series_library_id; 0 = the first remote series library, created
// as series_library_name when there is none): its episodes (see
// seriesEpisode) become series with episodes there, in a series category
// named like the group's target; the others stay VOD. A flat VOD stream
// imported earlier from the same source is replaced by its episode. The
// review ticks as_series for a group that is mostly episodes (as_series in
// the preview).
//
// The playlist is fetched once per call (a plain HTTP download, not a stream
// connection). Typical XUI/XC "m3u_plus" playlists are supported.

// Duplicate actions.
const (
	actAdd    = "add"
	actSkip   = "skip"
	actUpdate = "update"
	actBackup = "backup" // add the entry's source to the matching live channel as a backup
)

type previewGroup struct {
	Name     string             `json:"name"`
	Prefix   string             `json:"prefix"`
	Type     string             `json:"type"`
	Count    int                `json:"count"`
	Existing int                `json:"existing"`            // entries whose source URL is already imported
	Matched  int                `json:"matched"`             // entries matching an existing channel by name
	Catchup  int                `json:"catchup"`             // entries with catch-up days in the playlist
	Episodes int                `json:"episodes"`            // series episodes (see seriesEpisode)
	Shows    int                `json:"shows"`               // the series they belong to
	AsSeries bool               `json:"as_series,omitempty"` // the review imports the group as series by default (seriesByDefault)
	Suggest  *bouquetSuggestion `json:"suggest,omitempty"`   // bouquets for the group by its name (suggestBouquets)
	Entries  []previewEntry     `json:"entries,omitempty"`
}

// previewEntry is one channel of a group in the review. I (its position in
// the group) and URL identify it in the import request.
type previewEntry struct {
	I     int    `json:"i"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Logo  string `json:"logo,omitempty"`
	TvgID string `json:"tvg_id,omitempty"`
	// catch-up days, guide offset (minutes) and channel number from the playlist
	CatchupDays int       `json:"catchup_days,omitempty"`
	EPGShift    int       `json:"epg_shift,omitempty"`
	ChNo        int       `json:"chno,omitempty"`
	Radio       bool      `json:"radio,omitempty"`  // the playlist marks it as a radio station
	Series      string    `json:"series,omitempty"` // the series of an episode (see Episodes)
	Exists      bool      `json:"exists,omitempty"` // same source URL already imported
	Match       *dupMatch `json:"match,omitempty"`
	Action      string    `json:"action"` // default action: add | skip | update
}

// dupMatch is the existing channel a playlist entry duplicates.
type dupMatch struct {
	live     bool   // a channel, not a VOD stream
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	By       string `json:"by"` // url | stream | tvg | name
	Category string `json:"category,omitempty"`
	// Taken: an earlier entry already matches this channel (default: skip).
	Taken bool `json:"taken,omitempty"`
	// OtherCountry: the channel is one of another country (its name says so, else its
	// first entry); the group action "backup" leaves this entry out.
	OtherCountry bool `json:"other_country,omitempty"`
}

func (h *Handler) importPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL        string `json:"url"`
		ProviderID int64  `json:"provider_id"` // use a stored provider instead of a URL
		Entries    bool   `json:"entries"`     // include the channels of each group (review)
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	src, prov, ok := h.importSource(w, r, in.URL, in.ProviderID)
	if !ok {
		return
	}
	entries := src.Entries
	importPhase(r.Context(), phaseReview)
	existing, err := h.st.ListStreams(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var pid int64
	if prov != nil {
		pid = prov.ID
	}
	matches := matchExisting(entries, existing, pid)
	type key struct{ name, typ string }
	idx := map[key]*previewGroup{}
	shows := map[key]map[string]bool{}
	var order []key
	for i, e := range entries {
		k := key{e.Group, e.Type}
		g, ok := idx[k]
		if !ok {
			g = &previewGroup{Name: e.Group, Prefix: m3u.PrefixOf(e.Group), Type: e.Type}
			idx[k] = g
			order = append(order, k)
		}
		m := matches[i]
		byURL := m != nil && m.By == "url"
		switch {
		case byURL:
			g.Existing++
		case m != nil:
			g.Matched++
		}
		if e.CatchupDays > 0 {
			g.Catchup++
		}
		series := ""
		if ep, ok := seriesEpisode(e, e.Name); ok {
			series = ep.Show
			g.Episodes++
			if sk := store.RemoteKey(ep.Show, ep.Year); !shows[k][sk] {
				if shows[k] == nil {
					shows[k] = map[string]bool{}
				}
				shows[k][sk] = true
				g.Shows++
			}
		}
		if in.Entries {
			g.Entries = append(g.Entries, previewEntry{I: g.Count, Name: e.Name, URL: e.URL, Logo: e.Logo, TvgID: e.TvgID,
				CatchupDays: e.CatchupDays, EPGShift: e.EPGShift, ChNo: e.ChNo, Radio: e.Radio, Series: series, Exists: byURL, Match: m, Action: defaultAction(m, true)})
		}
		g.Count++
	}
	bqs, err := h.st.ListBouquets(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	known := readBouquets(bqs)
	groups := make([]previewGroup, 0, len(order))
	for _, k := range order {
		g := idx[k]
		g.AsSeries = seriesByDefault(g)
		g.Suggest = suggestBouquets(g, known)
		groups = append(groups, *g)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Prefix < groups[j].Prefix })
	// skipped_lines / rejected: what the playlist has but the import leaves out
	out := map[string]any{"total": len(entries), "groups": groups, "skipped_lines": src.LongLines, "rejected": src.Rejected,
		"epg_urls": h.guidesToOffer(r.Context(), src.EPGURLs)}
	if prov != nil && len(prov.ImportMapping) > 0 {
		out["mapping"] = prov.ImportMapping // the review choices of the last import from this provider
	}
	httpx.JSON(w, http.StatusOK, out)
}

// savedMapping is what the review remembers per group for the next import
// from the same provider (no per-channel edits, no delivery).
type savedMapping struct {
	Name             string `json:"name"`
	Type             string `json:"type"`
	TargetCategoryID int    `json:"target_category_id,omitempty"`
	TargetName       string `json:"target_name,omitempty"`
	TargetType       string `json:"target_type,omitempty"`
	Adult            bool   `json:"adult"`
	BouquetIDs       []int  `json:"bouquet_ids"`
	NewBouquet       string `json:"new_bouquet,omitempty"`
	Duplicates       string `json:"duplicates,omitempty"`
	// AsSeries of a VOD group (nil: saved before the review offered series by default).
	AsSeries *bool `json:"as_series,omitempty"`
}

// rememberMapping stores the groups' review choices on the provider.
func (h *Handler) rememberMapping(r *http.Request, providerID int64, mapping []groupMapping) {
	saved := make([]savedMapping, 0, len(mapping))
	for _, m := range mapping {
		sm := savedMapping{Name: m.Name, Type: m.Type, TargetCategoryID: m.TargetCategoryID, Adult: m.Adult,
			BouquetIDs: m.BouquetIDs, NewBouquet: strings.TrimSpace(m.NewBouquet), Duplicates: m.Duplicates}
		if m.Type == "vod" {
			sm.AsSeries = &m.AsSeries
		}
		if sm.BouquetIDs == nil {
			sm.BouquetIDs = []int{}
		}
		if m.TargetCategoryID <= 0 {
			sm.TargetName, sm.TargetType = strings.TrimSpace(m.TargetName), m.TargetType
		}
		saved = append(saved, sm)
	}
	if b, err := json.Marshal(saved); err == nil {
		_ = h.st.SetProviderImportMapping(context.WithoutCancel(r.Context()), providerID, b)
	}
}

// dupKey is the name a duplicate is found by: names.Match for live
// channels, the slug for VOD (so the year of a title counts). A slug has only
// a-z and 0-9: a title in another script is compared by its own letters.
func dupKey(typ, name string) string {
	if typ == "vod" {
		if strings.ContainsFunc(name, names.OtherScript) {
			return store.TitleKey(name)
		}
		return store.FullSlug(name)
	}
	if _, k := names.Split(name); k == "" {
		return ""
	}
	return names.Match(name)
}

// matchExisting finds per playlist entry an existing channel of the same
// type, strongest evidence first:
//
//	url    the same source URL
//	stream the same stream of the same provider (an Xtream URL whose host or
//	       credentials changed: /live/u/p/123.ts → …/123)
//	tvg    the same EPG id (tvg-id)
//	name   the same name ("DE: Sky Sport 1 HD" also matches "Sky Sport 1"),
//	       unless both have an EPG id and they differ
//
// stream and tvg only look at channels whose source is no longer in the
// playlist (the provider changed the URL): a "+1" channel shares its main
// channel's EPG id, and two paths of one provider may end in the same
// number. A stream number found twice in the playlist is no evidence, and
// an EPG id match needs the same guide offset or the same name.
//
// A channel matched by an earlier entry is taken; later matches prefer
// another candidate. providerID is the provider the playlist comes from (0 = none).
func matchExisting(entries []store.ImportEntry, existing []store.Stream, providerID int64) []*dupMatch {
	type tk struct{ typ, key string }
	incoming := map[tk]bool{}
	streamCount := map[tk]int{}
	for _, e := range entries {
		incoming[tk{e.Type, e.URL}] = true
		incoming[tk{"live", e.URL}] = true // a file imported as a channel before films were told by their ending
		if k := streamKey(e.URL); k != "" {
			streamCount[tk{e.Type, k}]++
		}
	}
	byURL := map[tk]*store.Stream{}
	byStream := map[tk][]*store.Stream{}
	byTvg := map[tk][]*store.Stream{}
	byName := map[tk][]*store.Stream{}
	byKey := map[tk][]*store.Stream{} // live: name without country prefix
	for i := range existing {
		s := &existing[i]
		if playout.IsSource(s.SourceURL) {
			continue
		}
		if _, ok := byURL[tk{s.StreamType, s.SourceURL}]; !ok {
			byURL[tk{s.StreamType, s.SourceURL}] = s
		}
		orphan := !incoming[tk{s.StreamType, s.SourceURL}]
		if k := streamKey(s.SourceURL); k != "" && orphan && providerID > 0 && s.ProviderID != nil && *s.ProviderID == providerID {
			byStream[tk{s.StreamType, k}] = append(byStream[tk{s.StreamType, k}], s)
		}
		if k := tvgKey(s.EPGChannelID); k != "" && orphan {
			byTvg[tk{s.StreamType, k}] = append(byTvg[tk{s.StreamType, k}], s)
		}
		if k := dupKey(s.StreamType, s.Name); k != "" {
			byName[tk{s.StreamType, k}] = append(byName[tk{s.StreamType, k}], s)
		}
		if s.StreamType == "live" {
			if _, k := names.Split(s.Name); k != "" {
				byKey[tk{"live", k}] = append(byKey[tk{"live", k}], s)
			}
		}
	}
	out := make([]*dupMatch, len(entries))
	taken := map[int64]bool{}
	country := map[int64]string{} // a matched live channel's, from its name, else from its first entry that names one
	match := func(e store.ImportEntry, s *store.Stream, by string) *dupMatch {
		m := &dupMatch{live: s.StreamType == "live", ID: s.ID, Name: s.Name, By: by, Category: s.CategoryName, Taken: taken[s.ID]}
		if s.StreamType == "live" {
			if country[s.ID] == "" {
				country[s.ID], _ = names.Split(s.Name)
			}
			c, _ := names.Split(e.Name)
			m.OtherCountry = m.Taken && c != "" && country[s.ID] != "" && c != country[s.ID]
			if country[s.ID] == "" {
				country[s.ID] = c
			}
		}
		taken[s.ID] = true
		return m
	}
	// pick prefers a candidate not taken yet, then one with the entry's name
	pick := func(e store.ImportEntry, cands []*store.Stream) *store.Stream {
		key := dupKey(e.Type, e.Name)
		var best *store.Stream
		bestScore := -1
		for _, s := range cands {
			score := 0
			if !taken[s.ID] {
				score += 2
			}
			if key != "" && dupKey(s.StreamType, s.Name) == key {
				score++
			}
			if score > bestScore {
				best, bestScore = s, score
			}
		}
		return best
	}
	for i, e := range entries {
		s := byURL[tk{e.Type, e.URL}]
		if s == nil && e.Type == "vod" {
			s = byURL[tk{"live", e.URL}] // the channel made of this file stays one
		}
		if s != nil {
			out[i] = match(e, s, "url")
		}
	}
	for i, e := range entries {
		if out[i] != nil {
			continue
		}
		if k := streamKey(e.URL); k != "" && streamCount[tk{e.Type, k}] == 1 {
			if cands := byStream[tk{e.Type, k}]; len(cands) > 0 {
				out[i] = match(e, pick(e, cands), "stream")
			}
		}
	}
	// entries with the channel's name first, so a renamed main channel wins
	// over its "+1" sharing the EPG id
	for _, sameName := range []bool{true, false} {
		for i, e := range entries {
			if out[i] != nil {
				continue
			}
			k := tvgKey(e.TvgID)
			if k == "" {
				continue
			}
			key := dupKey(e.Type, e.Name)
			var cands []*store.Stream
			for _, s := range byTvg[tk{e.Type, k}] {
				named := key != "" && dupKey(s.StreamType, s.Name) == key
				if named == sameName && (named || s.EPGOffset == e.EPGShift) {
					cands = append(cands, s)
				}
			}
			if len(cands) > 0 {
				out[i] = match(e, pick(e, cands), "tvg")
			}
		}
	}
	for i, e := range entries {
		if out[i] != nil {
			continue
		}
		cands := slices.Clone(byName[tk{e.Type, dupKey(e.Type, e.Name)}])
		if len(cands) == 0 && e.Type == "live" {
			// one side without country prefix: compare the bare names
			p, k := names.Split(e.Name)
			for _, s := range byKey[tk{"live", k}] {
				if sp, _ := names.Split(s.Name); p == "" || sp == "" {
					cands = append(cands, s)
				}
			}
		}
		// another EPG id is another channel ("Sport 1" of two countries)
		et := tvgKey(e.TvgID)
		cands = slices.DeleteFunc(cands, func(s *store.Stream) bool {
			st := tvgKey(s.EPGChannelID)
			return et != "" && st != "" && et != st
		})
		if len(cands) == 0 {
			continue
		}
		pickName := cands[0]
		for _, s := range cands {
			if !taken[s.ID] {
				pickName = s
				break
			}
		}
		out[i] = match(e, pickName, "name")
	}
	return out
}

// tvgKey is an EPG id compared case-insensitively ("" = none).
func tvgKey(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// streamKey is the stream of an Xtream Codes style URL (store.XtreamKey).
func streamKey(raw string) string { return store.XtreamKey(raw) }

// defaultAction: URL match → skip (add when skipExisting is off), any
// other match → update (skip when the channel is taken), no match → add.
func defaultAction(m *dupMatch, skipExisting bool) string {
	switch {
	case m == nil:
		return actAdd
	case m.By == "url":
		if skipExisting {
			return actSkip
		}
		return actUpdate // the same source again: refresh it – a second copy only when explicitly added
	case m.Taken:
		return actSkip
	}
	return actUpdate
}

// importRequest is the body of POST /api/admin/import.
type importRequest struct {
	URL          string            `json:"url"`
	Groups       []string          `json:"groups"`        // group names to import
	Direct       *bool             `json:"direct"`        // VOD streams: the player goes to the source itself (default false)
	SkipExisting *bool             `json:"skip_existing"` // default true
	ServerIDs    []int             `json:"server_ids"`    // stream servers of the live channels (enrolled ones; others are dropped)
	Bouquets     map[string]string `json:"bouquets"`      // prefix → bouquet name
	// Extra (possibly empty) categories to create and attach to a bouquet,
	// e.g. {"Germany": [{"name":"DE | Filme","type":"vod"}]}.
	ExtraCategories map[string][]store.CategoryRef `json:"extra_categories"`
	AdultGroups     []string                       `json:"adult_groups"` // mark these groups as adult
	ProviderID      int64                          `json:"provider_id"`  // use a stored provider instead of a URL
	Mapping         []groupMapping                 `json:"mapping"`      // reviewed import (replaces groups/bouquets)
	Exclude         []string                       `json:"exclude"`      // source URLs to leave out
	// Catch-up of the live channels (reviewed import): days (-1 = the playlist's
	// catch-up days of each channel, at most 30) and the stream server that records.
	ArchiveDays     *int `json:"archive_days"`
	ArchiveServerID *int `json:"archive_server_id"` // one of server_ids (0: the engine picks)
	// RunMode: the new live channels' mode ("" = on_demand; store/runmode.go).
	// Existing ones keep theirs.
	RunMode string `json:"run_mode"`
	// What the existing live channels take over when they are updated: without
	// these they keep their stream servers, their catch-up and an EPG id they
	// have (an empty one is filled).
	UpdateServers bool `json:"update_servers"`
	UpdateArchive bool `json:"update_archive"`
	UpdateEPG     bool `json:"update_epg"`
	// Remote series library for the groups imported as series (as_series): 0 =
	// the first one, or a new one named SeriesLibraryName ("" = "Series").
	SeriesLibraryID   int    `json:"series_library_id"`
	SeriesLibraryName string `json:"series_library_name"`
	// NameSync: the new channels keep their name in sync with the provider's
	// playlist (title sync); only for an import from a stored provider.
	NameSync bool `json:"name_sync"`
	// ContentLanguage of the new movie / series categories (#516): "" = the
	// language tag in each group name ("DE | …"), else Settings › Default
	// content language.
	ContentLanguage string `json:"content_language"`
	// MoviesToLibrary is ignored: the imported films always become library
	// titles (#516; TMDB metadata). Kept so older clients are not refused.
	MoviesToLibrary *bool `json:"movies_to_library"`
}

// decodeImport is decode with room for the review of a large playlist.
func decodeImport(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (h *Handler) importRun(w http.ResponseWriter, r *http.Request) {
	var in importRequest
	if err := decodeImport(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if !vodparse.ValidLanguage(in.ContentLanguage) {
		h.badRequest(w, r, "unknown content_language")
		return
	}
	if len(in.Mapping) > 0 {
		h.importMapped(w, r, &in)
		return
	}
	if len(in.Groups) == 0 {
		h.badRequest(w, r, "select at least one group")
		return
	}
	src, prov, ok := h.importSource(w, r, in.URL, in.ProviderID)
	if !ok {
		return
	}
	entries := src.Entries
	var providerID *int64
	if prov != nil {
		providerID = &prov.ID
	}
	want := map[string]bool{}
	for _, g := range in.Groups {
		want[g] = true
	}
	opt := store.ImportOptions{ProviderID: providerID, SkipExisting: true, Bouquets: map[string][]store.CategoryRef{}, AdultGroups: map[store.CategoryRef]bool{}, ServerIDs: in.ServerIDs, NameSync: in.NameSync,
		Language: in.ContentLanguage, DefaultLanguage: h.defaultContentLanguage()}
	adult := map[string]bool{}
	for _, g := range in.AdultGroups {
		adult[g] = true
	}
	if in.Direct != nil {
		opt.Direct = *in.Direct
	}
	if in.SkipExisting != nil {
		opt.SkipExisting = *in.SkipExisting
	}
	anyLive := false
	for _, e := range entries {
		anyLive = anyLive || (want[e.Group] && e.Type == "live")
	}
	if anyLive { // a new live channel names a stream server (#188)
		if ok, err := h.liveServersOK(r.Context(), in.ServerIDs); err != nil {
			h.fail(w, r, err)
			return
		} else if !ok {
			h.noServer(w, r)
			return
		}
	}
	var selected []store.ImportEntry
	seenRef := map[string]map[store.CategoryRef]bool{}
	for _, e := range entries {
		if !want[e.Group] {
			continue
		}
		selected = append(selected, e)
		if adult[e.Group] {
			opt.AdultGroups[store.CategoryRef{Name: e.Group, Type: e.Type}] = true
		}
		if bname := strings.TrimSpace(in.Bouquets[m3u.PrefixOf(e.Group)]); bname != "" {
			ref := store.CategoryRef{Name: e.Group, Type: e.Type}
			if seenRef[bname] == nil {
				seenRef[bname] = map[store.CategoryRef]bool{}
			}
			if !seenRef[bname][ref] {
				seenRef[bname][ref] = true
				opt.Bouquets[bname] = append(opt.Bouquets[bname], ref)
			}
		}
	}
	for bname, refs := range in.ExtraCategories {
		for _, ref := range refs {
			ref.Name = strings.TrimSpace(ref.Name)
			if ref.Name == "" || (ref.Type != "live" && ref.Type != "vod") {
				h.badRequest(w, r, "extra_categories need a name and type live|vod")
				return
			}
			opt.Bouquets[bname] = append(opt.Bouquets[bname], ref)
		}
	}
	if res := h.runImport(w, r, selected, opt); res != nil {
		h.log.Info("log.import_done", "created", fmt.Sprint(res.Created), "skipped", fmt.Sprint(res.Skipped), "updated", "0")
		httpx.JSON(w, http.StatusOK, res)
	}
}

// runImport stores the import; nil when it failed (the error is written).
// The new films become library titles right afterwards (moveToMovies), the
// episodes among them a moment later (RunVODLibrary).
func (h *Handler) runImport(w http.ResponseWriter, r *http.Request, selected []store.ImportEntry, opt store.ImportOptions) *store.ImportResult {
	res, err := h.storeImport(r.Context(), selected, opt)
	if err != nil {
		h.fail(w, r, err)
		return nil
	}
	return res
}

func (h *Handler) storeImport(ctx context.Context, selected []store.ImportEntry, opt store.ImportOptions) (*store.ImportResult, error) {
	res, err := h.st.Import(ctx, selected, opt)
	if err != nil {
		return nil, err
	}
	h.c.FlushAccessCache(ctx)
	if res.Created > 0 && h.epg != nil {
		// new channels without a tvg-id get one from the guide (setting epg_auto_map)
		go h.epg.MapNew(context.Background())
	}
	defer h.wakeVODLibrary()
	// the films now, unless RunVODLibrary is moving already: then it takes them
	// next (the import does not wait for a long move)
	if len(res.CreatedIDs) > 0 && h.vodMoveMu.TryLock() {
		defer h.vodMoveMu.Unlock()
		want := make(map[int64]bool, len(res.CreatedIDs))
		for _, id := range res.CreatedIDs {
			want[id] = true
		}
		// the streams are committed: a failure leaves them as streams (RunVODLibrary tries again)
		if mv, err := h.moveMovies(context.WithoutCancel(ctx), want, false); err != nil {
			h.log.Error("log.vod_library_failed", "kind", "movie", "error", err.Error())
			res.MoviesFailed = true
		} else {
			res.Movies = mv.Moved
		}
	}
	return res, nil
}

// groupMapping is the review decision for one playlist group.
type groupMapping struct {
	Name             string `json:"name"` // group in the playlist
	Type             string `json:"type"` // its type (live | vod)
	TargetCategoryID int    `json:"target_category_id"`
	TargetName       string `json:"target_name"` // new category name ("" = group name)
	TargetType       string `json:"target_type"` // live | vod ("" = as in the playlist)
	Adult            bool   `json:"adult"`
	BouquetIDs       []int  `json:"bouquet_ids"`
	NewBouquet       string `json:"new_bouquet"`
	// Delivery of the group's channels (nil = the request's values).
	Direct          *bool  `json:"direct"` // VOD groups
	ServerIDs       *[]int `json:"server_ids"`
	ArchiveDays     *int   `json:"archive_days"`
	ArchiveServerID *int   `json:"archive_server_id"`
	RunMode         string `json:"run_mode"`
	// Duplicates: action for every entry with a match ("" = the defaults).
	Duplicates string `json:"duplicates"`
	// AsSeries: the group's series episodes go to the request's series library.
	AsSeries bool        `json:"as_series"`
	Entries  []entryEdit `json:"entries"` // per-channel changes
}

// entryEdit changes one channel of a group; I (position in the group, from
// the preview) and URL identify it. Nil / empty fields keep the playlist's.
type entryEdit struct {
	I            int     `json:"i"`
	URL          string  `json:"url"`
	Action       string  `json:"action"` // add | skip | update
	Name         *string `json:"name"`
	Logo         *string `json:"logo"`
	TvgID        *string `json:"tvg_id"`
	CategoryID   int     `json:"category_id"`   // an existing category of the entry's type
	CategoryName string  `json:"category_name"` // or one by name (created when missing)
}

// importTarget is a group's resolved review decision.
type importTarget struct {
	ref        store.CategoryRef
	adult      bool
	bouquets   []string
	delivery   store.ImportDelivery
	duplicates string
	asSeries   bool
	language   string // the content language of the group's films and series ("" = not known)
	set        updateSets
	// automatic additions (learnTargets): the category, library and servers of
	// the group's episodes, which need not be those of its films
	seriesRef     store.CategoryRef
	library       int
	seriesServers []int
}

// updateSets is what an update sets on an existing live channel besides its
// source (importRequest.Update…).
type updateSets struct{ servers, archive, epg bool }

// resolvedEdit is a checked entryEdit.
type resolvedEdit struct {
	action           string
	name, logo, tvg  *string
	category         *store.CategoryRef
	explicitAddition bool
}

func validAction(a string) bool {
	return a == "" || a == actAdd || a == actSkip || a == actUpdate || a == actBackup
}

func hasControl(s string) bool { return strings.IndexFunc(s, unicode.IsControl) >= 0 }

// validLogo: empty, an http(s) URL or a path on the panel (/logos/…).
func validLogo(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > 2048 || hasControl(s) || strings.ContainsAny(s, " \t") {
		return false
	}
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// archiveFromPlaylist as archive_days: each channel records as many days as
// the playlist's catch-up attributes give it (at most 30; none: off).
const archiveFromPlaylist = -1

// checkDelivery validates servers and catch-up ("" = ok).
func checkDelivery(d *store.ImportDelivery) string {
	seen := map[int]bool{}
	clean := d.ServerIDs[:0:0]
	for _, id := range d.ServerIDs {
		if id <= 0 {
			return "server_ids must be stream server ids"
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	d.ServerIDs = clean
	switch {
	case len(clean) > 1000:
		return "too many servers"
	case d.RunMode != "" && !store.ValidRunMode(d.RunMode):
		return badRunMode
	case d.ArchiveDays < archiveFromPlaylist || d.ArchiveDays > 30:
		return "archive_days must be 0-30 (-1 = as in the playlist)"
	case d.ArchiveServerID < 0, d.ArchiveServerID > 0 && !seen[d.ArchiveServerID]:
		return "archive_server_id must be one of the channel's servers (0: the engine picks)"
	}
	return ""
}

// groupDelivery applies a group's overrides to the defaults. An inherited
// catch-up server that is not among the group's servers is dropped.
func groupDelivery(def store.ImportDelivery, m groupMapping) (store.ImportDelivery, string) {
	d := def
	d.ServerIDs = slices.Clone(def.ServerIDs)
	if m.Direct != nil {
		d.Direct = *m.Direct
	}
	if m.ServerIDs != nil {
		d.ServerIDs = slices.Clone(*m.ServerIDs)
		if m.ArchiveServerID == nil && !slices.Contains(d.ServerIDs, d.ArchiveServerID) {
			d.ArchiveServerID = 0
		}
	}
	if m.ArchiveDays != nil {
		d.ArchiveDays = *m.ArchiveDays
	}
	if m.ArchiveServerID != nil {
		d.ArchiveServerID = *m.ArchiveServerID
	}
	if m.RunMode != "" {
		d.RunMode = m.RunMode
	}
	return d, checkDelivery(&d)
}

// resolveEdit checks one entry edit; typ is the type of the entry's target.
func resolveEdit(e entryEdit, typ string, catByID map[int]store.Category) (resolvedEdit, string) {
	out := resolvedEdit{action: e.Action, explicitAddition: e.Action == actAdd}
	if !validAction(e.Action) {
		return out, "action must be add, skip, update or backup"
	}
	if e.Action == actBackup && typ != "live" {
		return out, "only a live channel takes a backup source"
	}
	if e.Name != nil {
		n := strings.TrimSpace(*e.Name)
		if n == "" || utf8.RuneCountInString(n) > 200 || hasControl(n) {
			return out, "channel name must be 1-200 characters"
		}
		out.name = &n
	}
	if e.Logo != nil {
		l := strings.TrimSpace(*e.Logo)
		if !validLogo(l) {
			return out, "logo must be an http(s) URL or a /logos path (max. 2048 characters)"
		}
		out.logo = &l
	}
	if e.TvgID != nil {
		v := strings.TrimSpace(*e.TvgID)
		if len(v) > 200 || hasControl(v) {
			return out, "tvg_id must be at most 200 characters"
		}
		out.tvg = &v
	}
	switch {
	case e.CategoryID > 0:
		c, ok := catByID[e.CategoryID]
		if !ok {
			return out, "unknown category " + fmt.Sprint(e.CategoryID)
		}
		if c.Type != typ {
			return out, fmt.Sprintf("category %q is not a %s category", c.Name, typ)
		}
		out.category = &store.CategoryRef{Name: c.Name, Type: c.Type}
	case strings.TrimSpace(e.CategoryName) != "":
		n := strings.TrimSpace(e.CategoryName)
		if utf8.RuneCountInString(n) > 100 || hasControl(n) {
			return out, "category name too long"
		}
		out.category = &store.CategoryRef{Name: n, Type: typ}
	}
	return out, ""
}

// findEdited returns the position (in the playlist) of an edited entry: at
// index I of the group when the URL agrees, else the group's first entry
// with that URL not edited yet (-1: no longer in the playlist).
func findEdited(group []int, entries []store.ImportEntry, e entryEdit, used map[int]bool) int {
	if e.I >= 0 && e.I < len(group) && entries[group[e.I]].URL == e.URL {
		return group[e.I]
	}
	for _, pos := range group {
		if entries[pos].URL == e.URL && !used[pos] {
			return pos
		}
	}
	return -1
}

// importPlan is what a reviewed import does with the playlist.
type importPlan struct {
	create  []store.ImportEntry
	updates []store.ImportUpdate
	backups []store.ImportBackup
	skipped int
	refs    map[gkey][]store.CategoryRef // categories per group (for bouquets / adult)
	series  []seriesTitle                // series of the groups imported as series
	moved   map[string][]int64           // episode URL → the flat VOD streams it replaces (imported before)
}

// seriesTitle is a series to add to the series library and its category.
type seriesTitle struct {
	title    store.RemoteTitle
	category store.CategoryRef // type series
	library  int               // automatic additions: its library
}

// seriesEpisode reads an entry (by name, possibly edited) as a series episode:
// a VOD entry with a season/episode marker in its name ("Show S01 E02",
// "Show Sezon 1 Bölüm 2"). A loose marker ("Show 1x02") also needs a sign of
// a series: tvg-type="series", a /series/ URL or a series group (seriesGroup).
// tvg-type="movie" keeps an entry a film, unless its URL is a /series/ one.
func seriesEpisode(e store.ImportEntry, name string) (vodparse.Episode, bool) {
	if e.Type != "vod" {
		return vodparse.Episode{}, false
	}
	seriesURL := strings.Contains(strings.ToLower(e.URL), "/series/")
	if e.Kind == "movie" && !seriesURL {
		return vodparse.Episode{}, false
	}
	ep, ok := vodparse.EpisodeName(name)
	if !ok || ep.Loose && !seriesURL && e.Kind != "series" && !seriesGroup(e.Group) {
		return vodparse.Episode{}, false
	}
	return ep, true
}

// seriesGroupRe: words of a series group's name ("TR | Diziler", "DE | Serien", "Séries", "EXYU | Serije").
var seriesGroupRe = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:dizi|diziler|dizileri|series|serie|serien|séries|serije|serija|seriale|seriali|sorozatok|staffeln?|tv shows?|shows|temporadas?)(?:[^\pL]|$)`)

// seriesGroup: the playlist group's name says it holds series.
func seriesGroup(name string) bool { return seriesGroupRe.MatchString(name) }

// seriesByDefault: the review imports a VOD group as series when most of its
// entries are episodes, or when it is a series group with episodes.
func seriesByDefault(g *previewGroup) bool {
	return g.Type == "vod" && g.Episodes > 0 && (g.Episodes*2 > g.Count || seriesGroup(g.Name))
}

type gkey struct{ name, typ string }

// planImport decides per playlist entry: leave out, skip, update a duplicate or create.
func planImport(entries []store.ImportEntry, matches []*dupMatch, targets map[gkey]importTarget,
	edits map[int]resolvedEdit, exclude map[string]bool, skipExisting bool) importPlan {
	p := importPlan{refs: map[gkey][]store.CategoryRef{}, moved: map[string][]int64{}}
	updated := map[int64]bool{}
	added := map[string]bool{}
	seriesAt := map[string]int{} // series key → index in p.series
	touch := func(k gkey, ref store.CategoryRef) {
		if !slices.Contains(p.refs[k], ref) {
			p.refs[k] = append(p.refs[k], ref)
		}
	}
	for pos, e := range entries {
		k := gkey{e.Group, e.Type}
		t, ok := targets[k]
		if !ok || exclude[e.URL] {
			continue
		}
		m := matches[pos]
		ed := edits[pos]
		if t.asSeries && ed.action != actSkip {
			name := e.Name
			if ed.name != nil {
				name = *ed.name
			}
			if ep, ok := seriesEpisode(e, name); ok {
				ref, servers := store.CategoryRef{Name: t.ref.Name, Type: "series"}, t.delivery.ServerIDs
				if t.seriesRef.Name != "" {
					ref, servers = t.seriesRef, t.seriesServers
				}
				touch(k, ref)
				key := store.RemoteKey(ep.Show, ep.Year)
				i, seen := seriesAt[t.language+key]
				if !seen {
					i = len(p.series)
					seriesAt[t.language+key] = i
					// its episodes play through the group's servers (#523; none: a series
					// in the library keeps its own); the same series of a group in another
					// language is a series of its own
					p.series = append(p.series, seriesTitle{title: store.RemoteTitle{Key: key, Title: ep.Show, Year: ep.Year, Language: t.language, ServerIDs: servers}, category: ref, library: t.library})
				}
				st := &p.series[i]
				if st.title.Poster == "" && validLogo(e.Logo) {
					st.title.Poster = e.Logo
				}
				st.title.Episodes = append(st.title.Episodes, store.EpisodesIn(ep, store.RemoteEpisode{Title: ep.Title, URL: e.URL, SourceName: e.Name,
					Request: store.SourceRequest{UserAgent: e.UserAgent, Referer: e.Referer}})...)
				if m != nil && !m.live && (m.By == "url" || m.By == "stream") {
					p.moved[e.URL] = append(p.moved[e.URL], m.ID) // imported before as a film: the episode replaces it
				}
				continue
			}
		}
		action := ed.action
		if action == "" && m != nil && t.duplicates != "" {
			action = t.duplicates
			if action == actBackup && m.OtherCountry {
				action = actSkip // another country's channel of the same name: only when chosen on the entry
			}
		}
		if action == "" {
			action = defaultAction(m, skipExisting)
		}
		if (action == actUpdate || action == actBackup) && m == nil {
			action = actAdd // the channel is gone: add it
		}
		if m != nil || action != actSkip {
			touch(k, t.ref) // the group's category also holds its duplicates
		}
		switch action {
		case actSkip:
			if m != nil {
				p.skipped++
			}
			continue
		case actBackup:
			if m.By == "url" {
				p.skipped++ // the channel plays this very source
				continue
			}
			p.backups = append(p.backups, store.ImportBackup{ID: m.ID, URL: e.URL})
			continue
		case actUpdate:
			if updated[m.ID] {
				p.skipped++ // one update per existing channel
				continue
			}
			updated[m.ID] = true
			// the group's delivery for the existing channel too (#523): direct
			// playback of a VOD stream, servers and catch-up of a live channel
			// when this import sets them
			d := t.delivery
			if d.ArchiveDays == archiveFromPlaylist {
				d.ArchiveDays = min(e.CatchupDays, 30)
			}
			u := store.ImportUpdate{ID: m.ID, URL: e.URL, Logo: e.Logo, TvgID: e.TvgID, UserAgent: e.UserAgent, Referer: e.Referer, Delivery: &d,
				SetTvgID: t.set.epg && e.TvgID != "", SetServers: t.set.servers, SetArchive: t.set.archive}
			if ed.name != nil {
				u.Name = *ed.name // the name only changes when edited
			}
			if ed.logo != nil {
				u.Logo = *ed.logo
			}
			if ed.tvg != nil {
				u.TvgID, u.SetTvgID, u.TvgIDTyped = *ed.tvg, true, true
			}
			p.updates = append(p.updates, u)
			continue
		}
		// a URL repeated in the playlist is created once (unless explicitly added); so is a film
		// listed several times under the same title in one language (qualities, groups – one entry per title)
		titleKey := ""
		if t.ref.Type == "vod" {
			if k := dupKey("vod", e.Name); k != "" {
				titleKey = "title:" + t.language + ":" + k
			}
		}
		if (added[e.URL] || titleKey != "" && added[titleKey]) && !ed.explicitAddition {
			p.skipped++
			continue
		}
		added[e.URL] = true
		if titleKey != "" {
			added[titleKey] = true
		}
		e.Group, e.Type = t.ref.Name, t.ref.Type
		if ed.category != nil {
			e.Group = ed.category.Name
			touch(k, *ed.category)
		}
		if ed.name != nil {
			e.Name = *ed.name
		}
		if ed.logo != nil {
			e.Logo = *ed.logo
		}
		if ed.tvg != nil {
			e.TvgID, e.TvgIDTyped = *ed.tvg, true
		}
		d := t.delivery
		if d.ArchiveDays == archiveFromPlaylist {
			d.ArchiveDays = min(e.CatchupDays, 30)
		}
		e.Delivery = &d
		p.create = append(p.create, e)
	}
	return p
}

// byChannelNumber orders the channels of each category by their tvg-chno
// (the store keeps the order as sort order); channels without one keep
// their place after the numbered ones. Categories keep their order.
func byChannelNumber(create []store.ImportEntry) {
	first := map[store.CategoryRef]int{}
	for i, e := range create {
		k := store.CategoryRef{Name: e.Group, Type: e.Type}
		if _, ok := first[k]; !ok {
			first[k] = i
		}
	}
	num := func(e store.ImportEntry) int {
		if e.ChNo > 0 {
			return e.ChNo
		}
		return math.MaxInt
	}
	sort.SliceStable(create, func(i, j int) bool {
		a, b := create[i], create[j]
		fa, fb := first[store.CategoryRef{Name: a.Group, Type: a.Type}], first[store.CategoryRef{Name: b.Group, Type: b.Type}]
		if fa != fb {
			return fa < fb
		}
		return num(a) < num(b)
	})
}

// groupLanguage is the language of a VOD group's titles: its language tag
// ("DE | Serien"), else the import's, else its category's ("" = not known).
func groupLanguage(group string, ref store.CategoryRef, cats []store.Category, chosen string) string {
	if l := cmp.Or(vodparse.GroupLanguage(group), chosen, vodparse.GroupLanguage(ref.Name)); l != "" {
		return l
	}
	for _, c := range cats {
		if c.Name == ref.Name && c.Type == ref.Type {
			return c.ContentLanguage
		}
	}
	return ""
}

// serversNamed: every live channel the plan creates, and every one whose
// stream servers it sets, gets at least one (#188).
func (h *Handler) serversNamed(ctx context.Context, p importPlan) (bool, error) {
	seen := map[string]bool{}
	check := func(ids []int) (bool, error) {
		k := fmt.Sprint(ids)
		if seen[k] {
			return true, nil
		}
		seen[k] = true
		return h.liveServersOK(ctx, ids)
	}
	for _, e := range p.create {
		if e.Type == "live" {
			if ok, err := check(e.Delivery.ServerIDs); err != nil || !ok {
				return ok, err
			}
		}
	}
	for _, u := range p.updates {
		if u.SetServers {
			if ok, err := check(u.Delivery.ServerIDs); err != nil || !ok {
				return ok, err
			}
		}
	}
	return true, nil
}

func (h *Handler) importMapped(w http.ResponseWriter, r *http.Request, in *importRequest) {
	ctx := r.Context()
	def := store.ImportDelivery{ServerIDs: in.ServerIDs, RunMode: in.RunMode}
	if in.Direct != nil {
		def.Direct = *in.Direct
	}
	if in.ArchiveDays != nil {
		def.ArchiveDays = *in.ArchiveDays
	}
	if in.ArchiveServerID != nil {
		def.ArchiveServerID = *in.ArchiveServerID
	}
	if msg := checkDelivery(&def); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	skipExisting := in.SkipExisting == nil || *in.SkipExisting
	cats, err := h.st.ListCategories(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	catByID := map[int]store.Category{}
	for _, c := range cats {
		catByID[c.ID] = c
	}
	bqs, err := h.st.ListBouquets(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	bqName := map[int]string{}
	for _, b := range bqs {
		bqName[b.ID] = b.Name
	}
	enrolled, err := h.st.EnrolledStreamServers(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	targets := map[gkey]importTarget{}
	var seriesLib *store.Library // the series library of the groups imported as series
	for _, m := range in.Mapping {
		t := importTarget{adult: m.Adult, set: updateSets{in.UpdateServers, in.UpdateArchive, in.UpdateEPG}}
		switch {
		case m.TargetCategoryID > 0:
			c, ok := catByID[m.TargetCategoryID]
			if !ok {
				h.badRequest(w, r, "unknown category "+fmt.Sprint(m.TargetCategoryID))
				return
			}
			t.ref = store.CategoryRef{Name: c.Name, Type: c.Type}
		default:
			name, typ := strings.TrimSpace(m.TargetName), m.TargetType
			if name == "" {
				name = m.Name
			}
			if typ == "" {
				typ = m.Type
			}
			if typ != "live" && typ != "vod" {
				h.badRequest(w, r, "target_type must be live or vod")
				return
			}
			if utf8.RuneCountInString(name) > 100 {
				h.badRequest(w, r, "category name too long")
				return
			}
			t.ref = store.CategoryRef{Name: name, Type: typ}
		}
		for _, id := range m.BouquetIDs {
			n, ok := bqName[id]
			if !ok {
				h.badRequest(w, r, "unknown bouquet "+fmt.Sprint(id))
				return
			}
			t.bouquets = append(t.bouquets, n)
		}
		if nb := strings.TrimSpace(m.NewBouquet); nb != "" {
			if utf8.RuneCountInString(nb) > 100 {
				h.badRequest(w, r, "bouquet name too long")
				return
			}
			t.bouquets = append(t.bouquets, nb)
		}
		if m.Duplicates != "" && !validAction(m.Duplicates) {
			h.badRequest(w, r, "duplicates must be add, skip, update or backup")
			return
		}
		if m.Duplicates == actBackup && t.ref.Type != "live" {
			h.badRequest(w, r, m.Name+": only live channels take a backup source")
			return
		}
		t.duplicates = m.Duplicates
		if m.AsSeries {
			if t.ref.Type != "vod" {
				h.badRequest(w, r, m.Name+": only a VOD group can be imported as series")
				return
			}
			if seriesLib == nil && in.SeriesLibraryID != 0 {
				lib, err := h.st.LibraryByID(ctx, in.SeriesLibraryID)
				if err != nil || lib.Kind != "series" || lib.Source != "remote" {
					h.badRequest(w, r, "series_library_id must be a series library with source remote")
					return
				}
				seriesLib = lib
			}
			t.asSeries = true
		}
		var msg string
		if t.delivery, msg = groupDelivery(def, m); msg != "" {
			h.badRequest(w, r, m.Name+": "+msg)
			return
		}
		if t.ref.Type == "vod" {
			// a series' servers are enrolled ones, as store.Import has it for the films
			t.delivery.ServerIDs = slices.DeleteFunc(t.delivery.ServerIDs, func(id int) bool { return !enrolled[id] })
			t.language = groupLanguage(m.Name, t.ref, cats, in.ContentLanguage)
		}
		targets[gkey{m.Name, m.Type}] = t
	}
	src, prov, ok := h.importSource(w, r, in.URL, in.ProviderID)
	if !ok {
		return
	}
	entries := src.Entries
	var pid *int64
	if prov != nil {
		defer h.lockProvider(prov.ID)()
		pid = &prov.ID
	}
	importPhase(ctx, phaseReview)
	existing, err := h.st.ListStreams(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var provID int64
	if prov != nil {
		provID = prov.ID
	}
	matches := matchExisting(entries, existing, provID)
	groupPos := map[gkey][]int{}
	for pos, e := range entries {
		k := gkey{e.Group, e.Type}
		groupPos[k] = append(groupPos[k], pos)
	}
	edits := map[int]resolvedEdit{}
	used := map[int]bool{}
	for _, m := range in.Mapping {
		typ := targets[gkey{m.Name, m.Type}].ref.Type
		for _, e := range m.Entries {
			ed, msg := resolveEdit(e, typ, catByID)
			if msg != "" {
				h.badRequest(w, r, m.Name+": "+msg)
				return
			}
			if pos := findEdited(groupPos[gkey{m.Name, m.Type}], entries, e, used); pos >= 0 {
				edits[pos], used[pos] = ed, true
			}
		}
	}
	exclude := make(map[string]bool, len(in.Exclude))
	for _, u := range in.Exclude {
		exclude[u] = true
	}
	plan := planImport(entries, matches, targets, edits, exclude, skipExisting)
	if ok, err := h.serversNamed(ctx, plan); err != nil {
		h.fail(w, r, err)
		return
	} else if !ok {
		h.noServer(w, r)
		return
	}
	if len(plan.create) == 0 && len(plan.updates) == 0 && len(plan.backups) == 0 && plan.skipped == 0 && len(plan.series) == 0 {
		h.badRequest(w, r, "nothing to import")
		return
	}
	if len(plan.series) > 0 && seriesLib == nil {
		lib, msg, err := h.seriesLibrary(ctx, in.SeriesLibraryName)
		if msg != "" {
			h.badRequest(w, r, msg)
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		seriesLib = lib
	}
	opt := store.ImportOptions{ProviderID: pid, Bouquets: map[string][]store.CategoryRef{}, AdultGroups: map[store.CategoryRef]bool{}, Updates: plan.updates, Backups: plan.backups, NameSync: in.NameSync,
		Language: in.ContentLanguage, DefaultLanguage: h.defaultContentLanguage()}
	for k, refs := range plan.refs {
		t := targets[k]
		if t.adult {
			opt.AdultGroups[t.ref] = true
			if t.asSeries {
				opt.AdultGroups[store.CategoryRef{Name: t.ref.Name, Type: "series"}] = true
			}
		}
		for _, b := range t.bouquets {
			for _, ref := range refs {
				if !slices.Contains(opt.Bouquets[b], ref) {
					opt.Bouquets[b] = append(opt.Bouquets[b], ref)
				}
			}
		}
	}
	for _, refs := range opt.Bouquets {
		sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	}
	byChannelNumber(plan.create)
	importPhase(ctx, phaseStore)
	if prov == nil {
		// titles of the same playlist imported before under other credentials (a
		// provider's are followed whenever its playlist is downloaded)
		if _, err := h.st.SyncProviderFiles(ctx, 0, entries, func(string) string { return "" }, nil); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	res := h.runImport(w, r, plan.create, opt)
	if res == nil {
		return
	}
	if len(plan.series) > 0 {
		importPhase(ctx, phaseSeries)
		// the channels are committed already: say what failed instead of a 500
		stored, err := h.importSeries(ctx, seriesLib.ID, plan.series, opt.AdultGroups, opt, res)
		if err != nil {
			h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			res.SeriesFailed = true
		} else if n := h.dropMoved(ctx, plan.moved, stored); n > 0 { // the films go only once their series are complete
			res.Moved = n
			h.c.FlushAccessCache(ctx)
		}
		if n, err := h.st.MoveFilmsToEpisodes(ctx, seriesLib.ID, slices.Collect(maps.Keys(stored))); err != nil {
			h.log.Error("log.vod_library_failed", "kind", "series", "error", err.Error())
		} else if n > 0 {
			res.Moved += n
			h.c.FlushAccessCache(ctx)
			if h.vod != nil {
				h.vod.Invalidate()
			}
		}
	}
	// the names the playlist has for the new titles, not those typed in the review
	if err := h.st.RecordSourceNames(context.WithoutCancel(ctx), entries); err != nil {
		h.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error()) // learned at the next download
	}
	if prov != nil {
		h.rememberMapping(r, prov.ID, in.Mapping)
		offered := entries[:0:0] // what was left out in the review stays out
		for _, e := range entries {
			if _, ok := targets[gkey{e.Group, e.Type}]; ok {
				offered = append(offered, e)
			}
		}
		h.markKnown(context.WithoutCancel(ctx), prov, offered)
	}
	res.Skipped += plan.skipped
	h.log.Info("log.import_done", "created", fmt.Sprint(res.Created), "skipped", fmt.Sprint(res.Skipped), "updated", fmt.Sprint(res.Updated))
	httpx.JSON(w, http.StatusOK, res)
}

// importSource returns the entries of a stored provider (cached playlist,
// imported channels get linked to it; the provider is returned too) or of a
// one-off playlist URL (provider nil).
func (h *Handler) importSource(w http.ResponseWriter, r *http.Request, rawURL string, providerID int64) (m3u.Result, *store.Provider, bool) {
	importPhase(r.Context(), phaseDownload)
	if providerID > 0 {
		p, err := h.st.ProviderByID(r.Context(), providerID)
		if err != nil {
			h.fail(w, r, err)
			return m3u.Result{}, nil, false
		}
		pl, ok := h.playlistOrFail(w, r, p, false)
		if !ok {
			return m3u.Result{}, nil, false
		}
		return m3u.Result{Entries: pl.Entries, LongLines: pl.LongLines, Rejected: pl.Rejected, EPGURLs: pl.EPGURLs}, p, true
	}
	if id, ok := strings.CutPrefix(rawURL, uploadPrefix); ok {
		res, err := h.uploadedPlaylist(id)
		if err != nil {
			h.badRequest(w, r, "the uploaded playlist is gone – choose the file again")
			return m3u.Result{}, nil, false
		}
		return res, nil, true
	}
	res, err := m3u.Fetch(r.Context(), rawURL, m3u.FetchOptions{})
	if err != nil {
		h.badRequest(w, r, strings.ReplaceAll(err.Error(), rawURL, provider.Host(rawURL)+"/…")) // never echo credentials
		return m3u.Result{}, nil, false
	}
	return res, nil, true
}

// ---- playlist files from the admin's computer ----
//
// POST /api/admin/import/upload (multipart "file", at most m3u.MaxPlaylistBytes) keeps the
// file for an hour under DataDir/imports and answers {url: "upload:<id>", …}; that url
// stands in for a playlist URL in /import/preview and /import.

const (
	uploadPrefix = "upload:"
	uploadKeep   = time.Hour
)

func (h *Handler) importDir() string { return filepath.Join(h.cfg.DataDir, "imports") }

func (h *Handler) uploadedPlaylist(id string) (m3u.Result, error) {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return m3u.Result{}, errors.New("bad id")
	}
	f, err := os.Open(filepath.Join(h.importDir(), id+".m3u"))
	if err != nil {
		return m3u.Result{}, err
	}
	defer f.Close()
	return m3u.Parse(f) // at most m3u.MaxPlaylistBytes, else ErrTooLarge
}

func (h *Handler) importUpload(w http.ResponseWriter, r *http.Request) {
	const maxUpload = int64(m3u.MaxPlaylistBytes)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+64<<10)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		h.badRequest(w, r, fmt.Sprintf("multipart form with a \"file\" of at most %d MB expected", maxUpload>>20))
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		h.badRequest(w, r, "multipart field \"file\" is required")
		return
	}
	defer f.Close()
	dir := h.importDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		h.fail(w, r, err)
		return
	}
	// yesterday's files go; the id is random, the file name never the admin's
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > uploadKeep {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		h.fail(w, r, err)
		return
	}
	id := hex.EncodeToString(raw[:])
	dst, err := os.OpenFile(filepath.Join(dir, id+".m3u"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	n, err := io.Copy(dst, io.LimitReader(f, maxUpload+1))
	dst.Close()
	if err != nil || n == 0 || n > maxUpload {
		_ = os.Remove(dst.Name())
		h.badRequest(w, r, fmt.Sprintf("the file is empty or larger than %d MB – nothing was imported", maxUpload>>20))
		return
	}
	res, err := h.uploadedPlaylist(id)
	if err != nil || len(res.Entries) == 0 {
		_ = os.Remove(dst.Name())
		h.badRequest(w, r, "not an M3U playlist (no #EXTINF entries)")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"url": uploadPrefix + id, "name": filepath.Base(hdr.Filename), "size": n,
		"entries": len(res.Entries), "skipped_lines": res.LongLines, "rejected": res.Rejected})
}

// guidesToOffer are the playlist's guide URLs (x-tvg-url) that are not an EPG
// source yet – the review offers to add them.
func (h *Handler) guidesToOffer(ctx context.Context, urls []string) []string {
	out := []string{}
	if len(urls) == 0 {
		return out
	}
	have := map[string]bool{}
	if srcs, err := h.st.ListEPGSources(ctx); err == nil {
		for _, s := range srcs {
			have[s.URL] = true
		}
	}
	for _, u := range urls {
		if !have[u] {
			out = append(out, u)
		}
	}
	return out
}

// importSeries adds the series of a reviewed import to the series library –
// one that is in another library already gets its episodes there – and
// puts each into its category (created when missing, adult like its group).
// The channels are imported already; res gets the counts. stored are the
// URLs of the episodes now in the library.
func (h *Handler) importSeries(ctx context.Context, libraryID int, series []seriesTitle, adult map[store.CategoryRef]bool, lang store.ImportOptions, res *store.ImportResult) (stored map[string]bool, err error) {
	stored = map[string]bool{}
	titles := make([]store.RemoteTitle, 0, len(series))
	for _, s := range series {
		t := s.title
		if t.ProviderID == nil {
			t.ProviderID = lang.ProviderID
		}
		// a bad episode leaves out that episode, not the whole series
		t.Episodes = slices.DeleteFunc(slices.Clone(t.Episodes), func(e store.RemoteEpisode) bool {
			one := store.RemoteTitle{Title: t.Title, Episodes: []store.RemoteEpisode{e}}
			if checkRemoteTitle(&one) != "" {
				res.Rejected++
				return true
			}
			return false
		})
		if len(t.Episodes) == 0 {
			continue
		}
		if checkRemoteTitle(&t) != "" {
			res.Rejected += len(t.Episodes) // a URL or name the library would refuse
			continue
		}
		titles = append(titles, t)
	}
	if len(titles) == 0 {
		return stored, nil
	}
	if err := h.st.FindSeries(ctx, libraryID, titles); err != nil {
		return stored, err
	}
	rr, err := h.st.UpsertRemoteTitles(ctx, libraryID, titles)
	if err != nil {
		return stored, err
	}
	res.Series, res.SeriesCreated, res.Episodes = rr.Titles, rr.Created, rr.Episodes
	res.SeriesIDs = slices.Collect(maps.Values(rr.ItemIDs))
	for _, t := range titles {
		for _, e := range t.Episodes {
			stored[e.URL] = true
		}
	}
	if h.vod != nil {
		defer h.vod.Wake() // metadata for the new series
	}
	cats, err := h.st.ListCategories(ctx)
	if err != nil {
		return stored, err
	}
	catID := map[store.CategoryRef]int{}
	for _, c := range cats {
		catID[store.CategoryRef{Name: c.Name, Type: c.Type}] = c.ID
	}
	byCat := map[store.CategoryRef][]int64{}
	for _, s := range series {
		if id, ok := rr.ItemIDs[s.title.Ref()]; ok {
			byCat[s.category] = append(byCat[s.category], id)
		}
	}
	for ref, ids := range byCat {
		id, ok := catID[ref]
		if !ok {
			c, err := h.st.CreateCategory(ctx, ref.Name, ref.Type, nil, adult[ref], lang.CategoryLanguage(ref))
			if err != nil {
				return stored, err
			}
			id = c.ID
			res.CategoriesCreated++
		}
		if _, err := h.st.GiveItemsCategory(ctx, ids, id); err != nil {
			return stored, err
		}
	}
	return stored, nil
}

// dropMoved deletes the flat VOD streams whose episode is in the series
// library now (moved: episode URL → streams); the number deleted.
func (h *Handler) dropMoved(ctx context.Context, moved map[string][]int64, stored map[string]bool) int {
	var ids []int64
	for u, of := range moved {
		for _, id := range of {
			if stored[u] && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return 0
	}
	n, err := h.st.DeleteVODStreams(ctx, ids)
	if err != nil {
		h.log.Error("log.vod_library_failed", "kind", "series", "error", err.Error())
	}
	return n
}

// seriesLibrary is the remote series library imported episodes go to: the
// first enabled one (not Adult Content), or a new one (name "" = "Series"). msg: a bad name.
func (h *Handler) seriesLibrary(ctx context.Context, name string) (*store.Library, string, error) {
	libs, err := h.st.ListLibraries(ctx)
	if err != nil {
		return nil, "", err
	}
	for i := range libs {
		if l := &libs[i]; l.Kind == "series" && l.Source == "remote" && l.Enabled && !l.Adult {
			return l, "", nil
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Series"
	}
	if utf8.RuneCountInString(name) > 80 || hasControl(name) {
		return nil, "series_library_name must be at most 80 characters", nil
	}
	kind, source, mode := "series", "remote", "servers"
	in := store.LibraryInput{Name: &name, Kind: &kind, Source: &source, RemoteMode: &mode}
	if lang := h.metadataLanguage(ctx, "series", h.metadataLanguage(ctx, "movie", "")); lang != "" {
		in.Language = &lang
	}
	lib, err := h.st.SaveLibrary(ctx, 0, in)
	if err != nil {
		return nil, "", err
	}
	if h.vod != nil {
		h.vod.Invalidate()
		h.vod.WakeAutoCategories()
	}
	return lib, "", nil
}
