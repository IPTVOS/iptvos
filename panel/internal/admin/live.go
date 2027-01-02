package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

//	PATCH /api/admin/streams/{id}               update stream (partial, slug immutable)
//	GET   /api/admin/stats                      dashboard numbers + channel states
//	GET   /api/admin/connections                live viewer sessions
//	POST  /api/admin/connections/{id}/kick      disconnect a viewer session

func (h *Handler) updateStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		Name         *string `json:"name"`
		SourceURL    *string `json:"source_url"`
		StreamType   *string `json:"stream_type"`
		Enabled      *bool   `json:"enabled"`
		Category     *string `json:"category"`
		CategoryID   *int    `json:"category_id"`  // 0 = no category
		CategoryIDs  *[]int  `json:"category_ids"` // several categories, first = primary
		LogoURL      *string `json:"logo_url"`
		EPGChannelID *string `json:"epg_channel_id"`
		SortOrder    *int    `json:"sort_order"`
		ProviderID   *int64  `json:"provider_id"` // 0 = no provider
		Notes        *string `json:"notes"`
		ArchiveDays  *int    `json:"archive_days"` // catch-up days, 0 = off
		EPGOffset    *int    `json:"epg_offset"`   // minutes
		EPGLanguage  *string `json:"epg_language"` // the guide language ("" = the category's)
		Radio        *bool   `json:"radio"`        // a radio station (live channels)
		// Output formats of this channel (empty = settings).
		Delivery *store.StreamDelivery `json:"delivery"`
		// NameSync: the name follows the provider (title sync).
		NameSync *bool `json:"name_sync"`
		// RestartSchedule: automatic restarts of the ingest (mode off = none).
		RestartSchedule *store.RestartSchedule `json:"restart_schedule"`
		// Request headers for the main source ("" = the provider's user agent / none).
		SourceUserAgent *string `json:"source_user_agent"`
		SourceReferer   *string `json:"source_referer"`
		// More request headers for the sources on the main source's host (Cookie, X-…; {} = none).
		SourceHeaders *map[string]string `json:"source_headers"`
		// The main source's highest HLS variant bandwidth for the 2.0 stream servers (bits/s; 0 = the highest).
		SourceHLSMaxBandwidth *int64 `json:"source_hls_max_bandwidth"`
		// The channel's settings of plan §8 (#102), the whole object (a missing field: its default).
		EngineOptions *store.ChannelOptions `json:"engine_options"`
		// The options the caller read to work out engine_options (a mass edit):
		// changed by another since, nothing is saved (409).
		EngineOptionsWas *store.ChannelOptions `json:"engine_options_was"`
		// RunMode: a live channel's mode, live | on_demand | stopped (runmode.go);
		// named together with engine_options it decides their keep_running.
		RunMode *string `json:"run_mode"`
		// The backup sources, as PUT …/sources takes them, stored in one step
		// with the main one: a source that moves between them is never missing
		// for a channel that plays it.
		Backups *[]store.StreamSource `json:"backup_sources"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if msg := validDelivery(in.Delivery); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if in.RestartSchedule != nil {
		if err := in.RestartSchedule.Validate(); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	if in.EngineOptions != nil {
		if err := in.EngineOptions.Clean(); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		if h.transcodeKnown(w, r, append([]string{in.EngineOptions.Transcode}, in.EngineOptions.Qualities...)...) {
			return
		}
	}
	if in.RunMode != nil && !store.ValidRunMode(*in.RunMode) {
		h.badRequest(w, r, badRunMode)
		return
	}
	if in.EPGOffset != nil && (*in.EPGOffset < -1440 || *in.EPGOffset > 1440) {
		h.badRequest(w, r, "epg_offset must be between -1440 and 1440 minutes")
		return
	}
	if in.Name != nil {
		n, ok := cleanName(*in.Name)
		if !ok {
			h.badRequest(w, r, "name is required (up to 100 characters, no control characters)")
			return
		}
		in.Name = &n
	}
	if in.SourceURL != nil && strings.HasPrefix(*in.SourceURL, playout.SourcePrefix) {
		in.SourceURL = nil // 24/7 channels are edited in their own editor
	}
	if in.SourceURL != nil {
		if err := store.ChannelSourceError(*in.SourceURL); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	// an own encoder is a live channel's source: not a movie's, whichever of
	// the two this change names
	if in.SourceURL != nil && strings.HasPrefix(*in.SourceURL, "ingest:") || in.StreamType != nil && *in.StreamType != "live" {
		cur, err := h.st.StreamByID(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		typ, src := cur.StreamType, cur.SourceURL
		if in.StreamType != nil {
			typ = *in.StreamType
		}
		if in.SourceURL != nil {
			src = *in.SourceURL
		}
		if typ != "live" && strings.HasPrefix(src, "ingest:") {
			h.badRequest(w, r, store.SourceURLError(src).Error())
			return
		}
	}
	for _, v := range []*string{in.SourceUserAgent, in.SourceReferer} {
		if v != nil {
			if *v = strings.TrimSpace(*v); len(*v) > 512 || hasControl(*v) {
				h.badRequest(w, r, "source_user_agent / source_referer: at most 512 characters, no control characters")
				return
			}
		}
	}
	if in.SourceHLSMaxBandwidth != nil && !validHLSMaxBandwidth(*in.SourceHLSMaxBandwidth) {
		h.badRequest(w, r, errHLSMaxBandwidth)
		return
	}
	if in.SourceHeaders != nil {
		h2, err := store.CleanSourceHeaders(*in.SourceHeaders)
		if err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		in.SourceHeaders = &h2
	}
	if in.StreamType != nil && *in.StreamType != "live" && *in.StreamType != "vod" {
		h.badRequest(w, r, "stream_type must be live or vod")
		return
	}
	if in.Category != nil {
		c := strings.TrimSpace(*in.Category)
		in.Category = &c
	}
	if in.ArchiveDays != nil && (*in.ArchiveDays < 0 || *in.ArchiveDays > 30) {
		h.badRequest(w, r, "archive_days must be 0-30")
		return
	}
	if msg := h.guideLook(in.EPGLanguage, nil, nil); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	var before *store.Stream // the guide it had: a new one is a choice by hand
	if in.EPGChannelID != nil && *in.EPGChannelID != "" {
		before, _ = h.st.StreamByID(r.Context(), id)
	}
	if in.Backups != nil {
		cur, err := h.st.StreamByID(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if strings.HasPrefix(cur.SourceURL, playout.SourcePrefix) {
			h.badRequest(w, r, "24/7 channels have no backup sources")
			return
		}
		main := cur.SourceURL
		if in.SourceURL != nil {
			main = *in.SourceURL
		}
		list, msg := cleanBackups(main, *in.Backups)
		if msg != "" {
			h.badRequest(w, r, msg)
			return
		}
		in.Backups = &list
	}
	s, err := h.st.UpdateStream(r.Context(), id, store.StreamPatch{
		Name: in.Name, SourceURL: in.SourceURL, StreamType: in.StreamType,
		Enabled: in.Enabled, Category: in.Category, CategoryID: in.CategoryID, CategoryIDs: in.CategoryIDs, LogoURL: in.LogoURL, EPGChannelID: in.EPGChannelID,
		SortOrder: in.SortOrder, ProviderID: in.ProviderID, Notes: in.Notes, ArchiveDays: in.ArchiveDays,
		EPGOffset: in.EPGOffset, Delivery: in.Delivery, NameSync: in.NameSync, RestartSchedule: in.RestartSchedule,
		SourceUserAgent: in.SourceUserAgent, SourceReferer: in.SourceReferer, SourceHeaders: in.SourceHeaders,
		SourceHLSMaxBandwidth: in.SourceHLSMaxBandwidth, EngineOptions: in.EngineOptions, Backups: in.Backups,
		EngineOptionsWas: in.EngineOptionsWas, EPGLanguage: in.EPGLanguage, Radio: in.Radio,
		RunMode: in.RunMode, RunModeBy: adminID(r),
	})
	if errors.Is(err, store.ErrChangedMeanwhile) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.changed_meanwhile")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if before != nil && before.EPGChannelID != s.EPGChannelID && s.StreamType == "live" {
		h.epg.Remember(r.Context(), s.ID, s.Name, before.EPGChannelID, s.CategoryName, s.EPGChannelID) // for channels of this name that come later
	}
	h.c.FlushAccessCache(r.Context()) // enabled/disabled affects entitlements
	if in.RunMode != nil {
		h.runModeSet(r.Context(), s.RunMode, []int64{s.ID})
	}
	h.saidWithRunState(w, s)
	httpx.JSON(w, http.StatusOK, s)
}

// validDelivery checks a channel's delivery overrides ("" = ok).
func validDelivery(d *store.StreamDelivery) string {
	switch {
	case d == nil:
		return ""
	case d.TSOutput != "" && d.TSOutput != "ts" && d.TSOutput != "hls":
		return "delivery.ts_output must be ts or hls"
	case d.HLSMode != "" && d.HLSMode != "hls" && d.HLSMode != "llhls":
		return "delivery.hls_mode must be hls or llhls"
	case len(d.ServerIDs) > 1000 || slices.ContainsFunc(d.ServerIDs, func(id int) bool { return id < 0 }):
		return "delivery.server_ids must be stream server ids"
	}
	return ""
}

// ---- live state ----------------------------------------------------------

type connectionView struct {
	ID       string `json:"id"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Stream   string `json:"stream"`
	// StreamName: a channel's name (Stream is its slug); "" for library
	// titles and channels that are gone.
	StreamName string `json:"stream_name,omitempty"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Created    string `json:"created"`
	Bytes      int64  `json:"bytes"`
	Skips      int    `json:"skips,omitempty"`   // pieces the viewer's connection was too slow for (MPEG-TS)
	Picture    string `json:"picture,omitempty"` // the lower quality the viewer's player gets ("480p")
	Preview    bool   `json:"preview,omitempty"` // admin preview, not a line connection
	Country    string `json:"country,omitempty"` // ISO code from GeoIP
	ISP        string `json:"isp,omitempty"`     // network (ASN organisation)
	Server     string `json:"server,omitempty"`  // the stream server the viewer is on ("" = the panel's relay)
	// NotPreferred: the line prefers another stream server; why the viewer is
	// not on it (away | channel | room | other).
	NotPreferred string `json:"not_preferred,omitempty"`
	// Kind: live (a channel) | movie | episode (library titles; Stream is then
	// the title, ItemID the movie or the series).
	Kind      string `json:"kind"`
	ItemID    int64  `json:"item_id,omitempty"`
	EpisodeID int64  `json:"episode_id,omitempty"`
	// Quality: how well the viewer's connection keeps up (nil: not judged –
	// a film, a recording, a player that pauses, the first half minute).
	Quality *streamlink.ViewQuality `json:"quality,omitempty"`
}

// connections lists the stream servers' viewer sessions.
func (h *Handler) connections(ctx context.Context) ([]connectionView, error) {
	out := []connectionView{}
	if h.engine2 != nil { // the stream servers' sessions (#82)
		out = h.engineConnections(ctx)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func (h *Handler) listConnections(w http.ResponseWriter, r *http.Request) {
	conns, err := h.allConnections(r.Context())
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.stream_server_unavailable")
		return
	}
	allowed, err := h.allowedLineIDs(r, conns)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, scopedConnections(conns, allowed))
}

// scopedConnections are the connections of the lines a reseller may see (nil:
// the team, all of them), without what its lines' delivery says (teamOnly).
func scopedConnections(conns []connectionView, allowed map[int64]bool) []connectionView {
	if allowed == nil {
		return conns
	}
	mine := conns[:0]
	for _, c := range conns {
		if allowed[c.UserID] {
			c.NotPreferred = ""
			mine = append(mine, c)
		}
	}
	return mine
}

func (h *Handler) kickConnection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	conns, err := h.allConnections(r.Context())
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.stream_server_unavailable")
		return
	}
	allowed, err := h.allowedLineIDs(r, conns)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for _, c := range conns {
		if c.ID != id {
			continue
		}
		if allowed != nil && !allowed[c.UserID] {
			break // not this caller's line
		}
		if err := h.kickConn(r.Context(), c); err != nil {
			switch {
			case errors.Is(err, streamlink.ErrNoSession): // it ended meanwhile
				httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
			case errors.Is(err, streamlink.ErrNotSent):
				httpx.Error(w, r, h.b, http.StatusBadGateway, "error.stream_server_unavailable")
			default:
				h.fail(w, r, err)
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
}

type channelState struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Slug     string   `json:"stream_slug"`
	Online   bool     `json:"online"`
	Since    *string  `json:"since"`
	Tracks   []string `json:"tracks"`
	Viewers  int      `json:"viewers"`
	Source   int      `json:"source"`  // 0 = main source, n = backup source n
	Backups  int      `json:"backups"` // number of backup sources
	BytesIn  int64    `json:"bytes_in"`
	BytesOut int64    `json:"bytes_out"`
	InKbps   int      `json:"in_kbps"`
	Video    string   `json:"video,omitempty"`
	Width    int      `json:"width,omitempty"`
	Height   int      `json:"height,omitempty"`
	// quality problems the stream servers see in the output (#131; the
	// channel list's icons)
	Frozen     bool `json:"frozen,omitempty"`
	NoAudio    bool `json:"no_audio,omitempty"` // no audio, or only silence
	Loops      int  `json:"loops,omitempty"`    // in the last 10 min
	LowBitrate bool `json:"low_bitrate,omitempty"`
	// TranscodeSlow: its server converts it more slowly than it plays.
	TranscodeSlow bool `json:"transcode_slow,omitempty"`
	// Transcode: how its server converts it now (nil: it does not).
	Transcode *channelTranscode `json:"transcode,omitempty"`
	// Qualities: its lower qualities, on each server that runs it.
	Qualities []streamlink.ServerQuality `json:"qualities,omitempty"`
	// Input: the source's packets were damaged in the last minute (nil: not
	// worth telling).
	Input *damagedInput `json:"input,omitempty"`
}

// channelTranscode is a running channel's conversion.
type channelTranscode struct {
	Encoder string  `json:"encoder"`          // "cpu", "nvenc", "qsv", "vaapi"; "": passed on as it is
	Note    string  `json:"note,omitempty"`   // no_card, card_full, card_failed, limit, failed
	Detail  string  `json:"detail,omitempty"` // FFmpeg's last line
	CPUPct  float64 `json:"cpu_pct"`          // of all the server's cores
	Server  string  `json:"server"`
}

// damagedInput is what a stream server counted wrong in the packets of a
// channel's source in the last minute.
type damagedInput struct {
	Seconds   int    `json:"seconds"` // of the last 60 in which something was wrong
	Lost      uint64 `json:"lost"`
	Dropped   uint64 `json:"dropped"`
	Flagged   uint64 `json:"flagged"`
	Realigned uint64 `json:"realigned"`
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := h.st.ListUsers(ctx, nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	streams, err := h.st.ListStreams(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	var st struct {
		Users struct {
			Total    int `json:"total"`
			Active   int `json:"active"`
			Expired  int `json:"expired"`
			Disabled int `json:"disabled"`
			Trial    int `json:"trial"`
		} `json:"users"`
		Streams struct {
			Total    int `json:"total"`
			Live     int `json:"live"`
			VOD      int `json:"vod"`
			Disabled int `json:"disabled"`
		} `json:"streams"`
		Connections    int            `json:"connections"`
		ChannelsOnline int            `json:"channels_online"`
		StreamServerUp bool           `json:"stream_server_up"` // false: no stream server is connected, no channel plays
		Channels       []channelState `json:"channels"`
		ServerTime     time.Time      `json:"server_time"`
	}
	st.ServerTime = time.Now()

	for i := range users {
		u := &users[i]
		st.Users.Total++
		if u.IsTrial {
			st.Users.Trial++
		}
		switch err := auth.CheckAccount(u); err {
		case nil:
			st.Users.Active++
		case auth.ErrExpired:
			st.Users.Expired++
		default:
			st.Users.Disabled++
		}
	}

	var engineLive map[int64]streamlink.ChannelLive
	if h.engine2 != nil { // the channels' states from the stream servers' reports (#82)
		engineLive, st.StreamServerUp = h.engine2.LiveChannels(), h.engine2.ServersUp()
	}
	viewers := map[string]int{}
	if conns, err := h.connections(ctx); err == nil {
		st.Connections = len(conns)
		for _, c := range conns {
			if c.Preview {
				st.Connections--
				continue
			}
			if c.Kind == "movie" || c.Kind == "episode" { // a server's VOD session
				continue
			}
			viewers[c.Stream]++
		}
	}
	if vs, err := h.c.WatchingVOD(ctx); err == nil {
		st.Connections += len(vs) // lines watching remote titles through the panel's relay
	}

	st.Channels = []channelState{}
	backups, _ := h.st.BackupCounts(ctx)
	for _, s := range streams {
		st.Streams.Total++
		if s.StreamType == "vod" {
			st.Streams.VOD++
		} else {
			st.Streams.Live++
		}
		if !s.Enabled {
			st.Streams.Disabled++
		}
		cs := channelState{ID: s.ID, Name: s.Name, Slug: s.Slug, Viewers: viewers[s.Slug], Tracks: []string{}}
		cs.Backups = backups[s.ID]
		if c, ok := engineLive[s.ID]; ok {
			viewers := cs.Viewers // the sessions counted above
			engineChannelState(&cs, c)
			cs.Viewers = max(viewers, c.Viewers)
		}
		if cs.Online {
			st.ChannelsOnline++
		}
		// Only active channels are listed: with thousands of channels the
		// full list would be large and mostly idle.
		if cs.Online || cs.Viewers > 0 {
			st.Channels = append(st.Channels, cs)
		}
	}
	httpx.JSON(w, http.StatusOK, st)
}

// ---- bouquet membership of one channel ----------------------------------------

func (h *Handler) streamBouquets(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	list, err := h.st.StreamBouquets(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// setStreamBouquets: {"bouquet_ids": [...]} = bouquets that contain the channel directly.
func (h *Handler) setStreamBouquets(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		BouquetIDs []int `json:"bouquet_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.st.SetStreamBouquets(r.Context(), id, in.BouquetIDs); err != nil {
		h.fail(w, r, err)
		return
	}
	h.c.FlushAccessCache(r.Context()) // entitlements depend on bouquets
	h.streamBouquets(w, r)
}
