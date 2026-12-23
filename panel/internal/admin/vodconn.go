package admin

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Lines watching remote library titles through the panel's relay (Redis
// sessions) in the connection list, next to the stream servers' viewers:
// kind movie | episode, the title.

// vodConnections lists the VOD viewers as connections.
func (h *Handler) vodConnections(ctx context.Context) []connectionView {
	list, err := h.c.WatchingVOD(ctx)
	if err != nil || len(list) == 0 {
		return nil
	}
	var items, eps []int64
	for _, s := range list {
		if s.EpisodeID > 0 {
			eps = append(eps, s.EpisodeID)
		} else {
			items = append(items, s.ItemID)
		}
	}
	titles, epNames, _ := h.st.VODNames(ctx, items, eps)
	users := map[int64]string{}
	out := make([]connectionView, 0, len(list))
	for _, s := range list {
		cv := connectionView{ID: cache.VODMemberPrefix + s.Tag, UserID: s.UserID, IP: s.IP, UserAgent: s.UserAgent,
			Created: time.UnixMilli(s.Started).UTC().Format(time.RFC3339), Bytes: s.Bytes,
			Kind: "movie", ItemID: s.ItemID, EpisodeID: s.EpisodeID, Stream: titles[s.ItemID]}
		if s.EpisodeID > 0 {
			cv.Kind, cv.Stream = "episode", epNames[s.EpisodeID]
		}
		if name, ok := users[s.UserID]; ok {
			cv.Username = name
		} else if u, err := h.auth.UserByID(ctx, s.UserID); err == nil {
			cv.Username, users[s.UserID] = u.Username, u.Username
		}
		if h.geo != nil {
			cv.Country = h.geo.Country(cv.IP)
			_, cv.ISP = h.geo.ASN(cv.IP)
		}
		out = append(out, cv)
	}
	return out
}

// allConnections: channel viewers and VOD viewers, newest first. The error
// is the streaming server's (the VOD viewers are listed without it).
func (h *Handler) allConnections(ctx context.Context) ([]connectionView, error) {
	live, err := h.connections(ctx)
	for i := range live {
		if live[i].Kind == "" { // a server's VOD sessions say movie or episode themselves
			live[i].Kind = "live"
		}
	}
	if names, nerr := h.st.StreamNamesBySlug(ctx, channelSlugs(live)); nerr == nil {
		setChannelNames(live, names)
	}
	out := append(live, h.vodConnections(ctx)...)
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	if err != nil && len(out) > 0 {
		err = nil
	}
	return out, err
}

// vodViewers counts the lines watching each title now (an episode counts
// for its series).
func (h *Handler) vodViewers(ctx context.Context) map[int64]int {
	out := map[int64]int{}
	list, err := h.c.WatchingVOD(ctx)
	if err != nil {
		return out
	}
	for _, s := range list {
		out[s.ItemID]++
	}
	return out
}

// fillViewers sets the viewers of library titles in a list.
func (h *Handler) fillViewers(ctx context.Context, list []store.Title) {
	v := h.vodViewers(ctx)
	if len(v) == 0 {
		return
	}
	for i := range list {
		if id := list[i].ItemID; id != nil {
			list[i].Viewers = v[*id]
		}
	}
}

// kickVOD ends a relayed VOD viewer's session.
func (h *Handler) kickVOD(ctx context.Context, c connectionView) error {
	return h.c.EndVODSession(ctx, strings.TrimPrefix(c.ID, cache.VODMemberPrefix))
}

// channelSlugs are the slugs of a list's channel connections.
func channelSlugs(list []connectionView) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range list {
		if c.Kind == "live" && c.Stream != "" && !seen[c.Stream] {
			seen[c.Stream] = true
			out = append(out, c.Stream)
		}
	}
	return out
}

// setChannelNames names a list's channel connections by their slugs (the
// Watching column shows the name; the servers report the slug).
func setChannelNames(list []connectionView, names map[string]string) {
	for i := range list {
		if list[i].Kind == "live" {
			list[i].StreamName = names[list[i].Stream]
		}
	}
}
