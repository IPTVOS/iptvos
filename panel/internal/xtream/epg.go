package xtream

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/secure"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

const (
	guidePast        = 12 * time.Hour
	guidePastArchive = 7 * 24 * time.Hour // the most a channel with catch-up gets; the sources' listings are kept as long
	guideFuture      = 7 * 24 * time.Hour
	guideStep        = time.Hour // xmltv.php: the guide moves on once an hour, in between it is the same document
)

// guideSince: from when on players get a channel's programmes, as far back as
// its catch-up reaches, at least guidePast and at most guidePastArchive.
func guideSince(s *store.Stream, now time.Time) time.Time {
	_, days := archiveFlags(*s)
	return now.Add(-min(max(time.Duration(days)*24*time.Hour, guidePast), guidePastArchive))
}

// xmltv serves GET /xmltv.php?username=&password= — the guide for the
// channels this line can watch (players load it via the M3U url-tvg header).
func (h *Handler) xmltv(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	q := r.URL.Query()
	u, r, err := h.authenticateFor(r, q.Get("username"), q.Get("password"), h.auth.CheckGuide, false)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	h.legacyUsed(r)
	h.xmltvFor(w, r, u)
}

// xmltvToken serves GET /xmltv/{token}: the guide behind a sealed play token
// (kind guide), the url-tvg of playlists with encrypted links – a leaked
// playlist then holds no credentials at all.
func (h *Handler) xmltvToken(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	if h.links == nil {
		http.NotFound(w, r)
		return
	}
	t, err := h.links.Open(r.PathValue("token"))
	if err != nil || t.Kind != secure.PlayGuide {
		h.failedLogin(r, "play")
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r)) // the link itself is not kept
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	u, err := h.auth.UserByID(r.Context(), t.LineID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && secure.PasswordFingerprint(u.PasswordHash) != t.PassFP) {
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r))
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_expired")
		return
	}
	if err == nil {
		if err = auth.CheckAccount(u); err != nil {
			h.auth.Refused(r.Context(), u, err, httpx.ClientIP(r))
		} else {
			err = h.auth.CheckGuide(r.Context(), u, httpx.ClientIP(r), r.UserAgent()) // remembers its own refusals
		}
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	h.xmltvFor(w, r, u)
}

// guideLink is the url-tvg of a playlist: with encrypted links a sealed
// token, otherwise the classic xmltv.php with the credentials.
func (h *Handler) guideLink(r *http.Request, u *store.User, username, password string) string {
	base := panelBase(r)
	if h.links != nil && h.set.Get().PlaylistLinks != "legacy" {
		return base + "/xmltv/" + h.links.Seal(secure.PlayToken{Kind: secure.PlayGuide, LineID: u.ID, PassFP: secure.PasswordFingerprint(u.PasswordHash)})
	}
	return base + "/xmltv.php?username=" + url.QueryEscape(username) + "&password=" + url.QueryEscape(password)
}

// xmltvFor renders the guide of a line (at most PlaylistPerHour times an hour,
// like the playlist: it is the heaviest answer the API gives).
func (h *Handler) xmltvFor(w http.ResponseWriter, r *http.Request, u *store.User) {
	limit, asked := h.set.Get().PlaylistPerHour, "rl:epg:"+strconv.FormatInt(u.ID, 10)
	if limit > 0 {
		if n, err := h.c.Hit(r.Context(), asked, time.Hour); err == nil && n > int64(limit) {
			h.auth.RefusedLine(refusals.FetchLimit, u, httpx.ClientIP(r))
			w.Header().Set("Retry-After", "3600")
			httpx.Text(w, r, h.b, http.StatusTooManyRequests, "error.playlist_limit")
			return
		}
	}
	streams, err := h.st.StreamsForUser(r.Context(), u.ID, "live")
	if err != nil {
		h.authError(w, r, err)
		return
	}
	base := panelBase(r)
	now := time.Now().Truncate(guideStep)
	var chans []guideChannel
	var want []playout.Listing
	var keys []string
	at := map[string]int{}
	for i := range streams {
		s := &streams[i]
		k := s.EPGKey()
		if k == "" {
			continue
		}
		from := guideSince(s, now)
		if n, ok := at[k]; ok { // several channels share a guide: as far back as the one with the longest catch-up
			if from.Before(want[n].From) {
				want[n].From = from
			}
			continue
		}
		at[k] = len(want)
		want = append(want, playout.Listing{Key: k, From: from, To: now.Add(guideStep + guideFuture)})
		chans, keys = append(chans, guideChannel{s.Name, logo(base, s.LogoURL)}), append(keys, k)
	}
	// The document's key is everything it is made of. Of the line only its
	// language is in it: lines with the same channels get the same document,
	// others never.
	name := h.serverName()
	keyOf := func(lang string) (string, error) {
		rev, err := h.play.Revision(playout.Viewer(r.Context(), lang), keys) // with the languages and placeholders a line gets
		if err != nil {
			return "", err
		}
		sum := sha256.New()
		_ = json.NewEncoder(sum).Encode([]any{1, rev, name, now.Unix()})
		for i, c := range chans {
			_ = json.NewEncoder(sum).Encode([]any{want[i].Key, want[i].From.Unix(), c.name, c.icon})
		}
		return hex.EncodeToString(sum.Sum(nil)), nil
	}
	common, err := keyOf("") // the document for everybody
	if err != nil {
		h.authError(w, r, err)
		return
	}
	key, lang := common, ""
	if own := vodparse.ShortLanguage(u.VODLanguage); own != "" {
		// in the line's own language, where guides are kept in it: a variant
		// of the document (guideCache); else the same key
		if key, err = keyOf(own); err != nil {
			h.authError(w, r, err)
			return
		}
		lang = own
	}

	render := func(lang string) func(ctx context.Context, out io.Writer) error {
		return func(ctx context.Context, out io.Writer) error {
			return h.renderGuide(playout.Viewer(ctx, lang), out, name, want, chans)
		}
	}
	// Behind Cloudflare an answer has to begin within its time limit (error
	// 524 after it): a guide that takes longer goes on being made for the
	// next request, and this player is asked to come back.
	ctx := r.Context()
	if httpx.ViaEdge(r) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, edgeWait, errEdgeWait)
		defer cancel()
	}
	var d *guideDoc
	if key != common {
		if d, err = h.guides.open(ctx, key, common, render(lang)); errors.Is(err, errGuideVariant) {
			key = common
		}
	}
	if key == common {
		d, err = h.guides.open(ctx, key, "", render(""))
	}
	if err == nil {
		defer d.Close()
		h.guides.serve(w, r, key, d)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	// the wait behind Cloudflare running out is no failure; a guide that
	// hits its own limit (guideRenderTime) is, and is logged like any other
	waited := errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil && context.Cause(ctx) == errEdgeWait
	if !errors.Is(err, errGuideBusy) && !waited {
		h.log.Warn("log.guide_failed", "error", err.Error())
	}
	if limit > 0 { // it got none, and is asked to come back
		_ = h.c.Unhit(r.Context(), asked, time.Hour)
	}
	w.Header().Set("Retry-After", "60")
	httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.guide_busy")
}

// guideChannel is a channel of a line's guide document.
type guideChannel struct{ name, icon string }

// renderGuide writes the XMLTV document of want (chans: their channels).
func (h *Handler) renderGuide(ctx context.Context, out io.Writer, name string, want []playout.Listing, chans []guideChannel) error {
	bw := bufio.NewWriterSize(out, 64<<10)
	esc := func(s string) { _ = xml.EscapeText(bw, []byte(s)) }
	bw.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<!DOCTYPE tv SYSTEM "xmltv.dtd">` + "\n")
	bw.WriteString(`<tv generator-info-name="`)
	esc(name)
	bw.WriteString(`">` + "\n")
	const layout = "20060102150405 -0700"
	opt := func(tag, v string) {
		if v != "" {
			bw.WriteString("<" + tag + ">")
			esc(v)
			bw.WriteString("</" + tag + ">")
		}
	}
	// Only channels with listings: players otherwise show empty rows.
	err := h.play.Listings(ctx, want, func(i int) error {
		bw.WriteString(`  <channel id="`)
		esc(want[i].Key)
		bw.WriteString(`"><display-name>`)
		esc(chans[i].name)
		bw.WriteString(`</display-name>`)
		if chans[i].icon != "" {
			bw.WriteString(`<icon src="`)
			esc(chans[i].icon)
			bw.WriteString(`"/>`)
		}
		_, err := bw.WriteString("</channel>\n")
		return err
	}, func(_ int, p *store.EPGProgramme) error {
		bw.WriteString(`  <programme start="` + p.Start.Format(layout) + `" stop="` + p.Stop.Format(layout) + `" channel="`)
		esc(p.ChannelID)
		bw.WriteString(`"><title>`)
		esc(p.Title)
		bw.WriteString(`</title>`)
		opt("sub-title", p.SubTitle)
		opt("desc", p.Description)
		opt("category", p.Category)
		_, err := bw.WriteString("</programme>\n") // an error of the writer stays with it: this one tells
		return err
	})
	if err != nil {
		return err
	}
	bw.WriteString("</tv>\n")
	return bw.Flush()
}

// viewer marks a request for the guide as a line's player's: the guide comes
// in the line's content language where a programme has it, and channels
// without a guide get their category's placeholder (playout.Viewer).
func (h *Handler) viewer(ctx context.Context, u *store.User) context.Context {
	return playout.Viewer(ctx, vodparse.ShortLanguage(u.VODLanguage))
}

// archiveSince is the moment from which the channel's catch-up archive can
// be watched: the archive window.
func (h *Handler) archiveSince(s *store.Stream, now time.Time) time.Time {
	return now.Add(-time.Duration(s.ArchiveDays) * 24 * time.Hour)
}

// shortEPG answers get_short_epg (next listings, ?limit=) and
// get_simple_data_table (everything in the guide window) for one stream.
func (h *Handler) shortEPG(w http.ResponseWriter, r *http.Request, u *store.User, action string) {
	empty := map[string]any{"epg_listings": []any{}}
	id, _ := strconv.ParseInt(r.Form.Get("stream_id"), 10, 64)
	s, err := h.liveChannel(r.Context(), u, id)
	if err != nil || s.EPGKey() == "" {
		httpx.JSON(w, http.StatusOK, empty)
		return
	}
	now := time.Now()
	from, limit := now, 4
	if action == "get_simple_data_table" {
		from, limit = guideSince(s, now), 0
	} else if l, err := strconv.Atoi(r.Form.Get("limit")); err == nil && l > 0 {
		limit = min(l, 100)
	}
	progs, err := h.play.Programmes(h.viewer(r.Context(), u), []string{s.EPGKey()}, from, now.Add(guideFuture), limit)
	if err != nil {
		httpx.JSON(w, http.StatusOK, empty)
		return
	}
	b64 := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	list := make([]map[string]any, 0, len(progs))
	for i, p := range progs {
		playing := 0
		if !now.Before(p.Start) && now.Before(p.Stop) {
			playing = 1
		}
		// Programmes that started within the archive can be watched again.
		archive := 0
		// (a programme already running when recording began plays from there)
		if h.watchable(s, p.Start, p.Stop, now) {
			archive = 1
		}
		list = append(list, map[string]any{
			"id": strconv.Itoa(i + 1), "epg_id": strconv.Itoa(i + 1),
			"title": b64(p.Title), "description": b64(p.Description), "lang": "",
			"start": p.Start.In(h.loc()).Format("2006-01-02 15:04:05"), "end": p.Stop.In(h.loc()).Format("2006-01-02 15:04:05"),
			"start_timestamp": strconv.FormatInt(p.Start.Unix(), 10), "stop_timestamp": strconv.FormatInt(p.Stop.Unix(), 10),
			"channel_id": p.ChannelID, "stream_id": strconv.FormatInt(id, 10), "now_playing": playing, "has_archive": archive,
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"epg_listings": list})
}
