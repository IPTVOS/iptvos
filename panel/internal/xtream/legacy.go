package xtream

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Addresses of older panels, which receivers, Enigma2 plugins and old apps
// have saved. Each is a thin map onto a handler that exists, with the same
// sign-in, bans, rate limits, adult rules and restrictions of the line:
//
//	GET /panel_api.php?username=&password=             the line, the server and its whole catalogue in one answer
//	GET /enigma2.php?username=&password=[&type=…]      the lists an Enigma2 plugin browses (XML)
//	GET /epg/{username}/{password}[/gz]                xmltv.php
//	GET /player_api/{username}/{password}[/{action}]   player_api.php
//
// Each has a switch (Settings › Playlist & API security, legacy_<name>) and
// is off until the operator needs it: it is one more address that takes a
// line's user name and password. Whether anybody needs it shows the count of
// the lines that asked, which goes on while the address is off.

type legacyKey struct{}

type guideFileKey struct{}

// guideAsFile: the guide is asked for as a packed file (/epg/…/gz).
func guideAsFile(r *http.Request) bool { return r.Context().Value(guideFileKey{}) != nil }

func (h *Handler) registerLegacy(mux playerMux) {
	form := func(r *http.Request) (string, string) {
		_ = r.ParseForm()
		return r.Form.Get("username"), r.Form.Get("password")
	}
	inPath := func(r *http.Request) (string, string) { return r.PathValue("username"), r.PathValue("password") }
	for _, m := range []string{"GET", "POST"} {
		mux.HandleFunc(m+" /panel_api.php", h.legacy("panel_api", form, h.panelAPI))
		mux.HandleFunc(m+" /player_api/{username}/{password}", h.orShortStream("player_api", "player_path", h.legacy("player_path", inPath, h.playerPath)))
		mux.HandleFunc(m+" /player_api/{username}/{password}/{action}", h.legacy("player_path", inPath, h.playerPath))
	}
	mux.HandleFunc("GET /enigma2.php", h.legacy("enigma2", form, h.enigma2))
	mux.HandleFunc("GET /epg/{username}/{password}", h.orShortStream("epg", "epg_path", h.legacy("epg_path", inPath, h.epgPath)))
	mux.HandleFunc("GET /epg/{username}/{password}/gz", h.legacy("epg_path", inPath, func(w http.ResponseWriter, r *http.Request) {
		h.epgPath(w, r.WithContext(context.WithValue(r.Context(), guideFileKey{}, true)))
	}))
}

// legacy answers an address of an older panel with next while its switch is
// on. Off, it answers nothing; a line that signs in is counted all the same,
// so the operator sees that somebody still uses the address.
func (h *Handler) legacy(name string, login func(*http.Request) (string, string), next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.set.Get().LegacyOn(name) {
			next(w, r.WithContext(context.WithValue(r.Context(), legacyKey{}, name)))
			return
		}
		if !h.gate(w, r) { // the API's rate limit
			return
		}
		username, password := login(r)
		h.countQuietly(r, name, username, password)
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.legacy_off")
	}
}

// countQuietly counts a request over an address that is off, if a line that
// may use the panel sent it. Nothing else follows from the request: no failed
// login or refusal is counted, no line locked, no address banned, nothing kept on the
// line. The check runs after the answer is decided and beside it, so neither
// the answer nor its time says whether the login was right. Only a few run at
// once; a request that finds them busy is not counted.
func (h *Handler) countQuietly(r *http.Request, name, username, password string) {
	if username == "" || password == "" || strings.HasPrefix(password, stbTokenPrefix) {
		return
	}
	select {
	case h.quiet <- struct{}{}:
	default:
		return
	}
	ctx, ip := context.WithoutCancel(r.Context()), httpx.ClientIP(r)
	go func() {
		defer func() { <-h.quiet }()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		u, ok := h.auth.Peek(ctx, username, password)
		if !ok || u.Kind == "mag" || auth.CheckAccount(u) != nil || h.auth.LookGuide(u, ip) != nil {
			return
		}
		h.c.CountUse(ctx, settings.LegacyCounter(name), time.Now())
	}()
}

// legacyUsed counts a request that came in over an address of an older panel
// and signed a line in. The handlers these addresses map to call it.
func (h *Handler) legacyUsed(r *http.Request) {
	if name, ok := r.Context().Value(legacyKey{}).(string); ok {
		h.c.CountUse(r.Context(), settings.LegacyCounter(name), time.Now())
	}
}

// orShortStream: /epg/<a>/<number> and /player_api/<a>/<number> were, before
// these addresses existed, the short stream address /<user>/<password>/<id>
// of a line with that very name (line), and are now also the address of an
// older panel (name) for a line <a> whose password is a number.
//
// While the address is off nothing changed: a panel that has such a line
// answers as it always did. While it is on, the request is the short stream
// address only if <a> is that line's password; everything else is the older
// panel's address, whoever <a> is. So a wrong login is counted once, for the
// reading that was taken, and the answer does not tell whether <a> is a line.
func (h *Handler) orShortStream(line, name string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("password")
		if _, err := strconv.ParseInt(strings.TrimSuffix(file, path.Ext(file)), 10, 64); err == nil && h.shortStream(r, line, name) {
			r.SetPathValue("file", file)
			r.SetPathValue("password", r.PathValue("username"))
			r.SetPathValue("username", line)
			h.streamRedirect("live")(w, r)
			return
		}
		next(w, r)
	}
}

func (h *Handler) shortStream(r *http.Request, line, name string) bool {
	if !h.set.Get().LegacyOn(name) {
		_, err := h.st.UserByUsername(r.Context(), line)
		return err == nil
	}
	_, ok := h.auth.Peek(r.Context(), line, r.PathValue("username"))
	return ok
}

// playerPath is player_api.php with the login and the action in the path.
func (h *Handler) playerPath(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	r.Form.Set("username", r.PathValue("username"))
	r.Form.Set("password", r.PathValue("password"))
	if a := r.PathValue("action"); a != "" {
		r.Form.Set("action", a)
	}
	h.playerAPI(w, r)
}

// epgPath is xmltv.php with the login in the path.
func (h *Handler) epgPath(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	q.Set("username", r.PathValue("username"))
	q.Set("password", r.PathValue("password"))
	r.URL.RawQuery = q.Encode()
	h.xmltv(w, r)
}

// legacyLine signs a line in like player_api.php does, and refuses it like
// player_api.php (api) or like a playlist. Boxes have their portal: a box's
// session gets nothing here.
func (h *Handler) legacyLine(w http.ResponseWriter, r *http.Request, api bool) (u *store.User, rr *http.Request, username, password string, ok bool) {
	if !h.gate(w, r) {
		return nil, r, "", "", false
	}
	_ = r.ParseForm()
	w.Header().Set("Cache-Control", "no-store") // the answer carries the line's password
	username, password = r.Form.Get("username"), r.Form.Get("password")
	u, r, err := h.authenticate(r, username, password)
	if err == nil && isSTB(r) {
		err = auth.ErrMagOnly
	}
	if err != nil {
		if api {
			h.apiRefused(w, r, u, err)
		} else {
			h.authError(w, r, err)
		}
		return nil, r, "", "", false
	}
	h.legacyUsed(r)
	return u, r, username, password, true
}

// panelAPI answers /panel_api.php: what player_api.php answers without an
// action, and with it the categories and every channel and film of the line
// in one go. That is as much as a playlist, so it counts as one
// (playlist_per_hour).
func (h *Handler) panelAPI(w http.ResponseWriter, r *http.Request) {
	u, r, _, password, ok := h.legacyLine(w, r, true)
	if !ok || !h.playlistBudget(w, r, u) {
		return
	}
	ctx, base := r.Context(), panelBase(r)
	cats := map[string][]category{}
	channels := map[string]map[string]any{}
	for _, kind := range []struct{ typ, word, name, live string }{{"live", "live", "Live Streams", "1"}, {"vod", "movie", "Movies", "0"}} {
		list, err := h.apiCategories(ctx, u, kind.typ)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		cats[kind.word] = list
		names := make(map[string]string, len(list))
		for _, c := range list {
			names[c.CategoryID] = c.CategoryName
		}
		entries, err := h.apiStreams(ctx, base, u, kind.typ, "")
		if err != nil {
			h.authError(w, r, err)
			return
		}
		for _, e := range entries {
			id := fmt.Sprint(e["stream_id"])
			if _, listed := channels[id]; listed { // in several categories: once, under the first
				continue
			}
			cat, _ := e["category_id"].(string)
			e["type_name"], e["live"], e["series_no"], e["category_name"] = kind.name, kind.live, nil, names[cat]
			channels[id] = e
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"user_info":          h.userInfo(r, u, password),
		"server_info":        h.serverInfo(r),
		"categories":         cats,
		"available_channels": channels,
	})
}

// ---- /enigma2.php ------------------------------------------------------------

// The lists of an Enigma2 plugin: every entry is a <channel> whose title and
// description are base64, with the address of the next list (playlist_url)
// or of the stream (stream_url). The plugin only follows these addresses.
type e2List struct {
	XMLName  xml.Name `xml:"items"`
	Name     string   `xml:"playlist_name"`
	Category e2Head   `xml:"category"`
	Entries  []e2Entry
}

type e2Head struct {
	ID    string `xml:"category_id"`
	Title string `xml:"category_title"`
}

type e2Entry struct {
	XMLName     xml.Name `xml:"channel"`
	Title       string   `xml:"title"`
	Description string   `xml:"description"`
	Image       *e2Text  `xml:"desc_image"`
	CategoryID  string   `xml:"category_id"`
	Playlist    *e2Text  `xml:"playlist_url"`
	Stream      *e2Text  `xml:"stream_url"`
}

type e2Text struct {
	Text string `xml:",cdata"`
}

func e2b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// enigma2 answers /enigma2.php: channels and films by category. Its lists
// carry stream addresses like a playlist does, so the switch that turns
// playlists off turns them off too, and a list of everything counts as a
// playlist (playlist_per_hour).
func (h *Handler) enigma2(w http.ResponseWriter, r *http.Request) {
	u, r, username, password, ok := h.legacyLine(w, r, false)
	if !ok {
		return
	}
	if !h.set.Get().PlaylistEnabled {
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.playlist_disabled")
		return
	}
	ctx, base := r.Context(), panelBase(r)
	self := func(typ, cat string) *e2Text {
		q := url.Values{"username": {username}, "password": {password}, "type": {typ}}
		if cat != "" {
			q.Set("cat_id", cat)
		}
		return &e2Text{base + "/enigma2.php?" + q.Encode()}
	}
	out := e2List{Name: h.serverName(), Category: e2Head{ID: "1", Title: h.serverName()}}
	typ := r.Form.Get("type")
	kind, word := "live", "Live"
	if strings.Contains(typ, "vod") {
		kind, word = "vod", "VOD"
	}
	switch typ {
	case "":
		out.Entries = []e2Entry{
			{Title: e2b64("Live"), Description: e2b64(""), CategoryID: "0", Playlist: self("get_live_categories", "")},
			{Title: e2b64("VOD"), Description: e2b64(""), CategoryID: "1", Playlist: self("get_vod_categories", "")},
		}
	case "get_live_categories", "get_vod_categories":
		cats, err := h.apiCategories(ctx, u, kind)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		out.Category.Title = word
		out.Entries = []e2Entry{{Title: e2b64("All"), Description: e2b64(""), CategoryID: "0", Playlist: self("get_"+kind+"_streams", "0")}}
		for _, c := range cats {
			if c.CategoryID == "0" { // what has no category is under "All"
				continue
			}
			out.Entries = append(out.Entries, e2Entry{Title: e2b64(c.CategoryName), Description: e2b64(""), CategoryID: c.CategoryID,
				Playlist: self("get_"+kind+"_streams", c.CategoryID)})
		}
	case "get_live_streams", "get_vod_streams":
		cat := r.Form.Get("cat_id")
		if cat == "0" {
			cat = ""
		}
		if cat == "" && !h.playlistBudget(w, r, u) {
			return
		}
		entries, err := h.apiStreams(ctx, base, u, kind, cat)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		out.Category.Title = word
		token := keptToken(u) // a receiver keeps its channels
		if kind == "vod" {
			token = h.playlistToken(r, u) // films: the links the operator chose, as in every list
		}
		for _, e := range entries {
			id, _ := e["stream_id"].(int64)
			name, _ := e["name"].(string)
			icon, _ := e["stream_icon"].(string)
			catID, _ := e["category_id"].(string)
			link := m3uLibEntry{kind: secure.PlayLive, id: id, ext: "ts"}
			if kind == "vod" {
				link.kind = secure.PlayMovie
				link.ext, _ = e["container_extension"].(string)
			}
			out.Entries = append(out.Entries, e2Entry{Title: e2b64(name), Description: e2b64(""), Image: &e2Text{icon}, CategoryID: catID,
				Stream: &e2Text{h.libraryLink(base, username, password, link, token)}})
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(out)
}
