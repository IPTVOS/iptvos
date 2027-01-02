// Package xtream emulates the Xtream Codes (XC) client API so standard IPTV
// players (TiviMate, IPTV Smarters, etc.) can log in natively:
//
//	GET /get.php?username=&password=&type=m3u_plus&output=ts   M3U playlist (channels, VOD streams, library movies and episodes)
//	GET /player_api.php?username=&password=[&action=...]      JSON API
//	GET /live/{username}/{password}/{id}.{ext}                 live redirect
//	GET /movie/{username}/{password}/{id}.{ext}                VOD redirect
//	GET /series/{username}/{password}/{id}.{ext}               episode redirect
//	GET /{username}/{password}/{id}                            short live form
//
// Stream requests are answered with a 302 to one of the channel's stream
// servers with a viewer token (engine2.go).
package xtream

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"github.com/IPTVOS/iptvos/internal/engine/pace"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"io"
	"net"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/edge"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/listformat"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
)

type Handler struct {
	cfg    *config.Config
	b      *i18n.Bundle
	log    *i18n.Logger
	auth   *auth.Service
	st     *store.Store // reads; the writes go to sink
	sink   edge.Sink
	quiet  chan struct{} // the checks of countQuietly that run (legacy.go)
	c      *cache.Cache
	set    *settings.Service
	vod    *catalog.Catalog // VOD libraries
	play   Guide            // EPG incl. generated 24/7 schedules
	guides *guideCache      // finished xmltv.php answers

	notify alert.Notifier
	links  *secure.PlayBox  // encrypted /play/ links
	doms   *domains.Service // login DNS
	brands *branding.Service
	clips  *statusclip.Service // videos instead of playback errors
	maint  maintCache          // whether maintenance of the live channels runs (outclip.go)
	// cards over the picture for players that draw them (cards.go)
	cards       *cards.Service
	cardCountry func(ip string) string
	// engine2 is the stream engine (engine2.go); nil: nothing plays
	engine2 StreamEngine
	// relay passes titles of playlists on (vodrelay.go); titles says how
	// their providers want to be asked (nil: the address alone)
	relay  *vodremote.Relay
	titles TitleSources
	// pace sends the titles the panel passes on at about watching speed;
	// fetches counts what the lines fetch of them (vodrelay.go)
	pace    pace.Set
	fetches Fetches
	// readers: the sessions whose title a request reads right now (vodsession.go)
	readers relayReaders
}

// SetStatusClips plays a video instead of an error when a line may not watch.
func (h *Handler) SetStatusClips(c *statusclip.Service) {
	h.clips = c
}

// playError answers a refused stream request: the situation's clip when
// there is one and it is switched on, else the error as before.
func (h *Handler) playError(w http.ResponseWriter, r *http.Request, err error) {
	if k, ok := statusclip.ForError(err); ok && h.statusClip(w, r, k, nil) {
		return
	}
	h.authError(w, r, err)
}

// limitReached refuses line u's viewer because every connection of the line
// is in use: the clip or the error, and the refusal is remembered.
func (h *Handler) limitReached(w http.ResponseWriter, r *http.Request, u *store.User) {
	err := h.limitError(u, httpx.ClientIP(r))
	h.auth.Refused(r.Context(), u, err, httpx.ClientIP(r))
	if !h.statusClip(w, r, statusclip.Limit, nil) {
		httpx.Text(w, r, h.b, http.StatusForbidden, auth.MessageKey(err))
	}
}

// limitError is why line u has no connection for the viewer at ip: every one
// is in use, or the line's own rule for that refused him (linedelivery.go).
func (h *Handler) limitError(u *store.User, ip string) error {
	if e, ok := h.engine2.(RuleEngine); ok {
		switch e.LimitReason(u.ID, ip) {
		case "home":
			return auth.ErrOtherHome
		case "taken":
			return auth.ErrTakenOver
		}
	}
	return auth.ErrMaxConnections
}

// statusClip plays a situation's clip (again while more says so, nil: for
// some minutes); false when there is none or it is off.
func (h *Handler) statusClip(w http.ResponseWriter, r *http.Request, k statusclip.Kind, more func() bool) bool {
	if h.clips == nil || !h.clips.Enabled(r.Context(), k) {
		return false
	}
	ext := streamExt(r)
	return h.clips.Serve(w, r, k, ext == "m3u8" || (ext == "" && timeshiftHLS(r)), more) // timeshift.php names the format in its query
}

// SetBranding shows resellers' brands under their domains (portal).
func (h *Handler) SetBranding(b *branding.Service) { h.brands = b }

// SetDomains plugs in the domains (login DNS).
func (h *Handler) SetDomains(d *domains.Service) { h.doms = d }

// SetNotifier reports IP bans.
func (h *Handler) SetNotifier(n alert.Notifier) { h.notify = n }

func New(cfg *config.Config, b *i18n.Bundle, log *i18n.Logger, a *auth.Service, st *store.Store, c *cache.Cache, set *settings.Service, v *catalog.Catalog, play Guide) *Handler {
	pb, _ := secure.NewPlayBox(cfg.SecretKey) // nil without SECRET_KEY: playlists carry the user name and password
	guides := newGuideCache(cfg.DataDir)
	guides.noFiles = func(err error) { log.Warn("log.guide_cache_failed", "error", err.Error()) }
	return &Handler{sink: edge.Local{Store: st}, cfg: cfg, b: b, log: log, auth: a, st: st, c: c, set: set, vod: v, play: play, links: pb,
		relay: vodremote.New(secure.VODLinkKey(cfg.SecretKey)), guides: guides, quiet: make(chan struct{}, 4)}
}

// serverName and loc are the panel's name and timezone (Settings › General).
func (h *Handler) serverName() string  { return h.set.Get().ServerName }
func (h *Handler) loc() *time.Location { return h.set.Get().Location() }

func (h *Handler) Register(mux *http.ServeMux) {
	player := newPlayerMux(mux) // open to web players of other origins (cors.go)
	player.HandleFunc("GET /get.php", h.getPlaylist)
	h.registerPlay(player)
	h.registerRelay(player) // relayed remote titles (vodrelay.go)
	mux.HandleFunc("POST /stb/api/login", h.stbLogin)
	mux.HandleFunc("POST "+portalTokenPrefix+"/stb/api/login", h.stbLogin) // the per-line portal's sign-in
	mux.HandleFunc("GET /stb/api/ping", h.stbPing)
	mux.HandleFunc("POST /stb/api/command", h.stbCommandDone)
	mux.HandleFunc("GET /stb/api/settings", h.stbSettings)
	mux.HandleFunc("POST /stb/api/settings", h.stbSaveSettings)
	h.registerPortal(mux) // the customer area's routes: package account
	h.registerStalker(mux)
	player.HandleFunc("GET /xmltv.php", h.xmltv)
	h.registerLineAPI(mux)
	player.HandleFunc("GET /player_api.php", h.playerAPI)
	player.HandleFunc("POST /player_api.php", h.playerAPI)
	player.HandleFunc("GET /timeshift/{username}/{password}/{minutes}/{start}/{file}", h.timeshiftPath)
	player.HandleFunc("GET /streaming/timeshift.php", h.timeshiftPHP)
	player.HandleFunc("GET /status-clip/{file}", func(w http.ResponseWriter, r *http.Request) {
		if h.clips == nil {
			http.NotFound(w, r)
			return
		}
		h.clips.ServeSegment(w, r)
	})
	player.HandleFunc("GET /live/{username}/{password}/{file}", h.streamRedirect("live"))
	player.HandleFunc("GET /movie/{username}/{password}/{file}", h.streamRedirect("vod"))
	player.HandleFunc("GET /series/{username}/{password}/{file}", h.streamRedirect("series"))
	h.registerLegacy(player) // addresses of older panels (legacy.go)
	player.handle("GET /{username}/{password}/{file}", shortStream, h.streamRedirect("live"))
}

// authenticate validates credentials and switches the request language to
// the user's preference (unless ?lang= overrides it). A set-top box passes
// its session token as the password; MAG lines accept nothing else.
func (h *Handler) authenticate(r *http.Request, username, password string) (*store.User, *http.Request, error) {
	return h.authenticateFor(r, username, password, h.auth.CheckClient, true)
}

// accessCheck applies a line's access rules to a request.
type accessCheck func(ctx context.Context, u *store.User, ip, ua string) error

// authenticateFor is authenticate with the access rules check for a use of
// the line (use), or for a playlist or guide fetch, which stores nothing on
// the line: neither its provider (ISP lock) nor an address it was used from.
func (h *Handler) authenticateFor(r *http.Request, username, password string, check accessCheck, use bool) (*store.User, *http.Request, error) {
	var u *store.User
	var err error
	stb, app := strings.HasPrefix(password, stbTokenPrefix), false
	if stb {
		u, app, err = h.stbSession(r, username, password)
	} else if h.lineLocked(r, username) {
		err = auth.ErrInvalidCredentials // too many wrong passwords for this line lately, from anywhere
		h.auth.RefusedRequest(refusals.LineLocked, httpx.ClientIP(r))
	} else {
		u, err = h.auth.AuthenticateFrom(r.Context(), username, password, httpx.ClientIP(r))
		if errors.Is(err, auth.ErrInvalidCredentials) {
			h.failedLogin(r, username)
		}
		if err == nil && u.Kind == "mag" {
			err = auth.ErrMagOnly
			h.auth.Refused(r.Context(), u, err, httpx.ClientIP(r))
		}
	}
	if stb && err == nil {
		r = withSTB(r, app)
	}
	if u != nil {
		r = withAsks(withDevice(r.WithContext(i18n.WithLang(r.Context(), h.b.ForRequest(r, u.LangPreference)))), asksParam(r))
	}
	if err == nil && !(stb && app) { // a portal app's calls come from its vendor's servers: the stream server checks and records the TV
		if cerr := check(r.Context(), u, httpx.ClientIP(r), r.UserAgent()); cerr != nil {
			h.log.Info("log.line_restricted", "user", u.Username, "ip", httpx.ClientIP(r), "reason", h.log.T(auth.MessageKey(cerr)))
			return u, r, cerr
		}
		if use {
			h.auth.Observe(r.Context(), u, httpx.ClientIP(r), r.UserAgent())
		}
	} else if err == nil && use {
		h.auth.Used(r.Context(), u.ID) // no address of its own to record: that the line is in use is noted all the same
	}
	return u, r, err
}

func (h *Handler) authError(w http.ResponseWriter, r *http.Request, err error) {
	if !auth.IsClientError(err) {
		h.log.Error("log.request_failed", "method", r.Method, "path", httpx.LogPath(r), "error", err.Error())
		httpx.Text(w, r, h.b, http.StatusInternalServerError, "error.internal")
		return
	}
	status := http.StatusForbidden
	if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrMissingCredentials) || errors.Is(err, auth.ErrSTBSession) {
		status = http.StatusUnauthorized
	}
	httpx.Text(w, r, h.b, status, auth.MessageKey(err))
}

// AuthError, Gate, FailedLogin and TokenHash are shared with the customer
// area (package account).
func (h *Handler) AuthError(w http.ResponseWriter, r *http.Request, err error) {
	h.authError(w, r, err)
}
func (h *Handler) Gate(w http.ResponseWriter, r *http.Request) bool { return h.gate(w, r) }
func (h *Handler) FailedLogin(r *http.Request, username string)     { h.failedLogin(r, username) }
func TokenHash(tok string) string                                   { return stbHash(tok) }

// LineLocked: the line's username is locked after too many wrong passwords
// (see lineLocked); the customer area refuses its sign-in like the API does.
func (h *Handler) LineLocked(r *http.Request, username string) bool { return h.lineLocked(r, username) }

// ---- security (Settings → Playlist & API security) --------------------------

// gate rejects blocked IPs / clients and enforces the per-IP request rate
// before any credentials are checked. It writes the response when it fails.
func (h *Handler) gate(w http.ResponseWriter, r *http.Request) bool {
	v, ip, ctx := h.set.Get(), httpx.ClientIP(r), r.Context()
	if why := h.set.BlockReason(ctx, ip); why != "" {
		h.auth.RefusedRequest(why, ip)
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.ip_blocked")
		return false
	}
	if v.UABlocked(r.UserAgent()) && !h.set.Allowed(ip) {
		h.auth.RefusedRequest(refusals.UserAgent, ip)
		h.log.Info("log.client_blocked", "ip", ip, "agent", r.UserAgent())
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.client_blocked")
		return false
	}
	if h.edgeHeld(w, r, ip) {
		return false
	}
	if v.APIPerMinute > 0 {
		if n, err := h.c.Hit(ctx, "rl:api:"+clientip.RateKey(ip), time.Minute); err == nil && n > int64(v.APIPerMinute) {
			h.auth.RefusedRequest(refusals.RateLimit, ip)
			w.Header().Set("Retry-After", "60")
			httpx.Text(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
			return false
		}
	}
	return true
}

// failedLogin counts wrong credentials per IP and bans the IP for a while
// once the limit is reached (brute-force / credential-stuffing protection).
func (h *Handler) failedLogin(r *http.Request, username string) {
	v, ip := h.set.Get(), httpx.ClientIP(r)
	if v.BruteforceMax <= 0 || h.set.Allowed(ip) {
		return
	}
	if username != "" && username != "play" {
		if n, err := h.c.Hit(r.Context(), "bf:u:"+username, 15*time.Minute); err == nil && n >= int64(v.BruteforceMax) {
			_ = h.c.KVSet(r.Context(), "bf:lock:"+username, "1", 5*time.Minute)
		}
	}
	n, err := h.c.Hit(r.Context(), "bf:"+clientip.RateKey(ip), 15*time.Minute)
	if err == nil && n >= int64(v.BruteforceMax) {
		if h.holdEdge(r.Context(), ip) {
			return
		}
		_ = h.c.BanIP(r.Context(), ip, "bruteforce", time.Duration(v.BruteforceBanMinutes)*time.Minute)
		h.log.Warn("log.ip_banned", "ip", ip, "user", username, "count", strconv.FormatInt(n, 10))
		alert.Send(h.notify, alert.Event{Type: alert.TypeSecurity, Level: alert.LevelWarning, Key: "notify.ip_banned", Link: "/settings#bans",
			Args:   map[string]string{"ip": ip, "user": username, "count": strconv.FormatInt(n, 10), "minutes": strconv.Itoa(v.BruteforceBanMinutes)},
			Dedupe: "ip_banned:" + ip})
	}
}

// An address of Cloudflare's networks is the address of a request that came
// from there without a visitor the panel takes Cloudflare's word for
// (clientip.From). It is not one viewer's, so no ban is written for it. Such
// requests are limited by that address instead, tightly: edgePerMinute of
// them a minute, and none for edgeHold once wrong sign-ins from it reached
// the limit.
const (
	edgePerMinute = 30
	edgeHold      = 15 * time.Minute
)

// holdEdge holds back the unnamed requests from ip when it is one of
// Cloudflare's addresses (true: no ban is to be written).
func (h *Handler) holdEdge(ctx context.Context, ip string) bool {
	if !clientip.EdgeAddr(ip) {
		return false
	}
	if set, _ := h.c.KVSetNX(ctx, "bf:edge:"+clientip.RateKey(ip), "1", edgeHold); set {
		h.log.Warn("log.edge_held", "ip", ip, "minutes", strconv.Itoa(int(edgeHold/time.Minute)))
	}
	return true
}

// edgeHeld refuses a request whose address is one of Cloudflare's while such
// requests are held back or come too fast (true: answered).
func (h *Handler) edgeHeld(w http.ResponseWriter, r *http.Request, ip string) bool {
	if !clientip.EdgeAddr(ip) || h.set.Allowed(ip) {
		return false
	}
	ctx, key := r.Context(), clientip.RateKey(ip)
	_, held, _ := h.c.KVGet(ctx, "bf:edge:"+key)
	if !held && clientip.EdgeLooked() { // before the first look at the names nothing says which requests name nobody for good
		n, err := h.c.Hit(ctx, "rl:edge:"+key, time.Minute)
		held = err == nil && n > edgePerMinute
	}
	if !held {
		return false
	}
	h.auth.RefusedRequest(refusals.RateLimit, ip)
	w.Header().Set("Retry-After", "60")
	httpx.Text(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
	return true
}

// lineLocked: a username with BruteforceMax wrong passwords in 15 minutes
// (from any address) refuses every password for 5 minutes – a distributed
// guess against one known line is slowed down like a single address.
func (h *Handler) lineLocked(r *http.Request, username string) bool {
	v := h.set.Get()
	if v.BruteforceMax <= 0 || username == "" {
		return false
	}
	_, locked, _ := h.c.KVGet(r.Context(), "bf:lock:"+username)
	return locked
}

// ---- URL helpers ---------------------------------------------------------

// panelBase is the scheme + host the client used (reseller DNS included).
func panelBase(r *http.Request) string {
	scheme := httpx.Scheme(r)
	host := r.Host
	if h, p, err := net.SplitHostPort(host); err == nil && strings.EqualFold(h, "localhost") {
		host = net.JoinHostPort("127.0.0.1", p)
	}
	return scheme + "://" + host
}

// logo turns library logos ("/logos/…", hosted by the panel) into absolute URLs.
func logo(base, u string) string {
	if strings.HasPrefix(u, "/") {
		return base + u
	}
	return u
}

func splitHost(r *http.Request) (host, port string) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		host, port = r.Host, "80"
		if httpx.IsHTTPS(r) {
			port = "443"
		}
	}
	return host, port
}

// ---- /get.php ------------------------------------------------------------

func (h *Handler) getPlaylist(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	v := h.set.Get()
	if !v.PlaylistEnabled {
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.playlist_disabled")
		return
	}
	q := r.URL.Query()
	u, r, err := h.authenticateFor(r, q.Get("username"), q.Get("password"), h.auth.CheckFetch, false)
	if err == nil && isSTB(r) {
		err = auth.ErrMagOnly // boxes use the portal, not playlists
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if listExt(r, u) == "" { // a line for the web player only: no list plays
		h.formatRefused(w, r, u)
		return
	}
	if !h.playlistBudget(w, r, u) {
		return
	}
	streams, _, err := h.listedStreams(r.Context(), u, "")
	if err != nil {
		h.authError(w, r, err)
		return
	}
	cats, _ := h.st.CachedCategories(r.Context())
	ord, _ := h.st.OrderingFor(r.Context(), u.ID)
	placed := place(streams, cats, ord)
	f, _ := listformat.Lookup(q.Get("type")) // a type nobody knows is M3U Plus, like XC
	want := kindsOf(q.Get("key"), f.Channels())
	m3u := f.Key == "m3u" || f.Key == "m3u_plus"
	// A player loads its playlist again and again, so its links may expire and
	// be bound (linkguard.go). A receiver keeps its list for months, so the
	// channels of its list stay good as long as the line's password. Films,
	// VOD streams and episodes get the links the operator chose in every list.
	token := h.playlistToken(r, u)
	kept := token
	if !m3u {
		kept = keptToken(u)
	}
	base := panelBase(r)
	var lib []m3uLibEntry
	if v.PlaylistLibrary && (want.movie || want.series) {
		lib = h.libraryM3U(r, u)
	}
	vars := listformat.Vars{Server: h.serverName(), User: u.Username}
	if f.Key == "m3u_plus" {
		vars.Guide = h.guideLink(r, u, q.Get("username"), q.Get("password"))
	}
	// written as it goes: with the library a playlist can hold hundreds of thousands of lines
	w.Header().Set("Content-Type", f.Mime)
	w.Header().Set("Content-Disposition", `attachment; filename="`+f.FileName(vars)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	var body io.Writer = w
	w.Header().Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") { // Caddy does not pack this type
		w.Header().Set("Content-Encoding", "gzip")
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer gz.Close() // after the flush below
		body = gz
	}
	sb := bufio.NewWriterSize(body, 64<<10)
	defer sb.Flush()
	f.Render(sb, vars, func(yield func(*listformat.Item)) {
		num := 0 // the library's titles are numbered after the highest channel number
		for _, p := range placed {
			s := p.s
			num = max(num, p.num)
			if !want.stream(s.StreamType) {
				continue
			}
			t := token
			if s.StreamType != "vod" {
				t = kept
			}
			it := listformat.Item{Name: s.Name, Group: p.catName, Num: p.num, Logo: logo(base, s.LogoURL),
				URL: h.streamLink(r, u, q.Get("username"), q.Get("password"), *s, t)}
			if m3u {
				it.EPG, it.Extra = s.EPGKey(), m3uCatchup(*s)
			} else {
				it.Ref = e2Ref(*s)
			}
			yield(&it)
		}
		for _, e := range lib {
			num++
			if (e.kind == secure.PlaySeries && !want.series) || (e.kind != secure.PlaySeries && !want.movie) {
				continue
			}
			yield(&listformat.Item{Name: e.name, Group: e.group, Num: num, Logo: logo(base, e.logo),
				URL: h.libraryLink(base, q.Get("username"), q.Get("password"), e, token)})
		}
	})
}

// keptToken is what the play tokens of a receiver's channels have in common:
// no time and no address, as the receiver keeps its list. It is for live
// channels only.
func keptToken(u *store.User) secure.PlayToken {
	return secure.PlayToken{LineID: u.ID, PassFP: secure.PasswordFingerprint(u.PasswordHash)}
}

// listKinds is what a list holds: key= of get.php names it, comma separated
// (live, movie, series), so a receiver with little memory can ask for the
// channels alone. Without key= it is everything the format takes.
type listKinds struct{ live, movie, series bool }

func kindsOf(key string, channelsOnly bool) listKinds {
	k := listKinds{live: true, movie: true, series: true}
	if key != "" {
		k = listKinds{} // a word nobody knows adds nothing
		for _, word := range strings.Split(key, ",") {
			switch strings.TrimSpace(word) {
			case "live", "created_live":
				k.live = true
			case "movie":
				k.movie = true
			case "series":
				k.series = true
			}
		}
	}
	if channelsOnly {
		k.movie, k.series = false, false
	}
	return k
}

// stream: whether a stream of this type is listed (live | vod).
func (k listKinds) stream(streamType string) bool {
	if streamType == "vod" {
		return k.movie
	}
	return k.live
}

// playlistBudget counts one download of everything a line has (a playlist,
// or the whole catalogue of an older API) against Settings › playlist_per_hour.
// It writes the answer when the line has used its hour up.
func (h *Handler) playlistBudget(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	limit := h.set.Get().PlaylistPerHour
	if limit <= 0 {
		return true
	}
	if n, err := h.c.Hit(r.Context(), "rl:m3u:"+strconv.FormatInt(u.ID, 10), time.Hour); err == nil && n > int64(limit) {
		h.auth.RefusedLine(refusals.FetchLimit, u, httpx.ClientIP(r))
		w.Header().Set("Retry-After", "3600")
		httpx.Text(w, r, h.b, http.StatusTooManyRequests, "error.playlist_limit")
		return false
	}
	return true
}

// ---- stream redirects ------------------------------------------------------

func (h *Handler) streamRedirect(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		idStr := strings.TrimSuffix(file, path.Ext(file))
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if !h.gate(w, r) {
			return
		}
		u, r, err := h.authenticate(r, r.PathValue("username"), r.PathValue("password"))
		if err != nil {
			h.playError(w, r, err)
			return
		}
		h.sendStream(w, r, u, kind, id)
	}
}

// sendStream redirects an authorized line to a stream (live, vod) or a
// library title (movie / series ids above the offsets).
func (h *Handler) sendStream(w http.ResponseWriter, r *http.Request, u *store.User, kind string, id int64) {
	{
		switch {
		case kind == "series" && id > episodeOffset:
			h.libraryRedirect(w, r, u, 0, id-episodeOffset)
			return
		case kind == "vod" && id > movieOffset && id < episodeOffset:
			h.libraryRedirect(w, r, u, id-movieOffset, 0)
			return
		case kind == "series":
			// an episode under its XUI id (an XUI import, migration 0148)
			if eps, err := h.st.XUIMappedAll(r.Context(), store.XUIKindEpisode, id); err == nil {
				for _, ep := range eps {
					if h.libraryAccess(r.Context(), u, 0, ep) {
						h.libraryRedirect(w, r, u, 0, ep)
						return
					}
				}
			}
			http.NotFound(w, r)
			return
		}
		s, err := h.st.StreamForUser(r.Context(), u.ID, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && s.StreamType != kind) {
			// a movie or a channel under its XUI id that it could not keep here
			// (with several XUI sources: the first one this line may watch)
			switch kind {
			case "vod":
				// a VOD stream moved into the library (#516) first: an XUI movie map
				// of the same id was made while that stream held the id
				if item, ep, ok := h.movedStream(r.Context(), u, id); ok {
					h.libraryRedirect(w, r, u, item, ep)
					return
				}
				if items, merr := h.st.XUIMappedAll(r.Context(), store.XUIKindMovie, id); merr == nil {
					for _, item := range items {
						if h.libraryAccess(r.Context(), u, item, 0) {
							h.libraryRedirect(w, r, u, item, 0)
							return
						}
					}
				}
			case "live":
				if ls := h.xuiChannel(r.Context(), u, id); ls != nil {
					s, err = ls, nil
				}
			}
		}
		if errors.Is(err, store.ErrNotFound) || (err == nil && s.StreamType != kind) {
			httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
			return
		}
		if err != nil {
			h.playError(w, r, err)
			return
		}
		if s.StreamType == "vod" {
			// Legacy streams never send provider credentials to the player.
			tag := ""
			if r.Method != http.MethodHead {
				tag, err = h.vodSession(r, u, -s.ID, 0)
				if err != nil {
					h.playError(w, r, err)
					return
				}
			}
			req, err := h.st.SourceRequestOf(r.Context(), s)
			if err != nil {
				h.playError(w, r, err)
				return
			}
			var prov int64
			if s.ProviderID != nil {
				prov = *s.ProviderID
			}
			sid := strconv.FormatInt(s.ID, 10)
			h.relayTitle(w, r, "s"+sid, s.SourceURL, req, prov, titleViewer{u.ID, tag, uint64(s.ID)}, r.URL.Query().Get("u"), func(sealed, ext string) string {
				if name, _, _ := strings.Cut(path.Base(r.URL.Path), "."); name == sid { // …/<id>.m3u8
					return sid + ext + "?u=" + sealed
				}
				return "?u=" + sealed // /play/<token>/m3u8: the same address
			})
			return
		}
		if start, minutes, ok := shiftOf(r, time.Now()); ok { // the playlist's catch-up (m3uCatchup)
			h.serveTimeshift(w, r, u, id, start, minutes, "")
			return
		}
		h.engine2Live(w, r, u, s) // the stream servers (engine2.go)
	}
}

// xuiChannel is the channel an XUI import made of XUI channel id under
// another id, when the line may watch it (nil: none).
func (h *Handler) xuiChannel(ctx context.Context, u *store.User, id int64) *store.Stream {
	locals, err := h.st.XUIMappedAll(ctx, store.XUIKindStream, id)
	if err != nil {
		return nil
	}
	for _, local := range locals {
		if local == id {
			continue
		}
		if s, err := h.st.StreamForUser(ctx, u.ID, local); err == nil && s.StreamType == "live" {
			return s
		}
	}
	return nil
}

// ---- /player_api.php -------------------------------------------------------

type category struct {
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
	ParentID     int    `json:"parent_id"`
}

func (h *Handler) playerAPI(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	_ = r.ParseForm()                           // XC clients send credentials as query or form values
	w.Header().Set("Cache-Control", "no-store") // the answer carries the line's password
	username, password := r.Form.Get("username"), r.Form.Get("password")
	u, r, err := h.authenticate(r, username, password)
	if err != nil {
		h.apiRefused(w, r, u, err)
		return
	}
	h.legacyUsed(r)
	if re, ok := h.engine2.(RuleEngine); ok { // where the line's app is (one home with two kinds of address)
		re.SeenAt(u.ID, httpx.ClientIP(r))
	}

	ctx := r.Context()
	base := panelBase(r)
	switch action := r.Form.Get("action"); action {
	case "":
		httpx.JSON(w, http.StatusOK, map[string]any{
			"user_info":   h.userInfo(r, u, password),
			"server_info": h.serverInfo(r),
		})
	case "get_live_categories", "get_vod_categories":
		out, err := h.apiCategories(ctx, u, typeFor(action))
		if err != nil {
			h.authError(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, out)
	case "get_live_streams", "get_vod_streams":
		out, err := h.apiStreams(ctx, base, u, typeFor(action), r.Form.Get("category_id"))
		if err != nil {
			h.authError(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, out)
	case "get_vod_info":
		id, _ := strconv.ParseInt(r.Form.Get("vod_id"), 10, 64)
		if id > movieOffset {
			h.libraryVODInfo(w, r, u, id)
			return
		}
		s, err := h.st.StreamForUser(ctx, u.ID, id)
		if err != nil || s.StreamType != "vod" {
			if item, ep, ok := h.movedStream(ctx, u, id); ok && ep == 0 { // a favourite from before the move (#516); an episode has no film info
				h.libraryVODInfo(w, r, u, movieOffset+item)
				return
			}
			httpx.JSON(w, http.StatusOK, map[string]any{"info": []any{}, "movie_data": map[string]any{}})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{
			"info": map[string]any{
				"name": s.Name, "movie_image": logo(panelBase(r), s.LogoURL), "cover_big": logo(panelBase(r), s.LogoURL),
				"plot": "", "genre": s.CategoryName, "releasedate": "", "duration_secs": 0, "rating": "",
			},
			"movie_data": map[string]any{
				"stream_id": s.ID, "name": s.Name, "added": strconv.FormatInt(s.CreatedAt.Unix(), 10),
				"category_id": categoryID(*s), "container_extension": streamContainer(s), "custom_sid": "", "direct_source": "",
				"is_adult": adultFlag(s.IsAdult), "age_lock": adultFlag(lineAgeLock(ctx, u).holdsStream(s)),
			},
		})
	case "get_series_categories":
		httpx.JSON(w, http.StatusOK, h.seriesCategories(ctx, u))
	case "get_series":
		httpx.JSON(w, http.StatusOK, h.seriesList(ctx, panelBase(r), u, r.Form.Get("category_id")))
	case "get_series_info":
		id, _ := strconv.ParseInt(r.Form.Get("series_id"), 10, 64)
		h.seriesInfo(w, r, u, id)
	case "get_play_tracks": // web player: languages of a library movie or episode
		id, _ := strconv.ParseInt(r.Form.Get("stream_id"), 10, 64)
		httpx.JSON(w, http.StatusOK, h.playTracks(ctx, u, id))
	case "get_subtitle": // web player: a subtitle added to a title that plays without HLS of ours
		id, _ := strconv.ParseInt(r.Form.Get("stream_id"), 10, 64)
		sub, _ := strconv.ParseInt(r.Form.Get("sub"), 10, 64)
		h.subtitle(w, r, u, id, sub)
	case "get_short_epg", "get_simple_data_table":
		h.shortEPG(w, r, u, action)
	default:
		httpx.JSON(w, http.StatusOK, []any{})
	}
}

// apiCategories: the line's categories of channels (typ live) or of films
// (vod: those of the VOD streams, then the library's), as the player API
// lists them.
func (h *Handler) apiCategories(ctx context.Context, u *store.User, typ string) ([]category, error) {
	streams, _, err := h.listedStreams(ctx, u, typ)
	if err != nil {
		return nil, err
	}
	cats, err := h.st.CachedCategories(ctx)
	if err != nil {
		return nil, err
	}
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	out := categoriesOf(place(streams, cats, ord), cats)
	if typ == "vod" {
		out = h.libraryVODCategories(ctx, u, out)
	}
	return out, nil
}

// apiStreams: the line's channels or films (of one category, "" all) as the
// player API lists them.
func (h *Handler) apiStreams(ctx context.Context, base string, u *store.User, typ, catFilter string) ([]map[string]any, error) {
	streams, lock, err := h.listedStreams(ctx, u, typ)
	if err != nil {
		return nil, err
	}
	cats, _ := h.st.CachedCategories(ctx)
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	placed := place(streams, cats, ord)
	out := make([]map[string]any, 0, len(placed))
	for _, p := range placed {
		catID := strconv.Itoa(p.catID)
		if catFilter != "" && catFilter != catID {
			continue
		}
		out = append(out, h.streamEntry(base, p.num, *p.s, catID, lock))
	}
	if typ == "vod" {
		out = append(out, h.libraryVODStreams(ctx, base, u, catFilter, len(out))...)
	}
	return out, nil
}

// apiRefused answers a line the player API does not let in.
func (h *Handler) apiRefused(w http.ResponseWriter, r *http.Request, u *store.User, err error) {
	if !auth.IsClientError(err) || errors.Is(err, auth.ErrSTBSession) { // a box signs in again on 401
		h.authError(w, r, err)
		return
	}
	// XC convention: HTTP 200 with auth=0 so players show the message.
	httpx.JSON(w, http.StatusOK, map[string]any{
		"user_info": map[string]any{
			"auth":    0,
			"status":  xcStatus(u, err),
			"message": h.b.T(i18n.LangFrom(r.Context()), auth.MessageKey(err)),
		},
	})
}

func typeFor(action string) string {
	if strings.Contains(action, "vod") {
		return "vod"
	}
	return "live"
}

func categoryID(s store.Stream) string {
	if s.CategoryID == nil {
		return "0"
	}
	return strconv.Itoa(*s.CategoryID)
}

// placement is a stream shown inside one of its categories. A stream with
// several categories yields several placements (same stream_id), because XC
// apps group entries by their single category_id.
type placement struct {
	s       *store.Stream
	catID   int // 0 = uncategorized
	catName string
	num     int // channel number in the apps
}

// place expands streams into placements in the order the line's apps show
// them: categories by the line's bouquet order (then the panel's category
// order, uncategorized last), channels by their position in the category.
// Numbers count on through the list; a category with a fixed first number
// starts there.
func place(streams []store.Stream, cats []store.Category, ord *store.Ordering) []placement {
	pos := make(map[int]int, len(cats))
	names := make(map[int]string, len(cats))
	for i, c := range cats {
		pos[c.ID] = i
		names[c.ID] = c.Name
	}
	out := make([]placement, 0, len(streams))
	for i := range streams {
		s := &streams[i]
		if len(s.CategoryIDs) == 0 {
			out = append(out, placement{s: s, catName: "Uncategorized"})
			continue
		}
		for _, id := range s.CategoryIDs {
			name, ok := names[id]
			if !ok {
				name = s.CategoryName // category cache slightly stale
			}
			out = append(out, placement{s: s, catID: id, catName: name})
		}
	}
	catRank := func(p placement) (int, int) {
		if p.catID == 0 {
			return 1 << 30, len(cats)
		}
		v, ok := pos[p.catID]
		if !ok {
			v = len(cats)
		}
		return ord.CategoryRank(p.catID), v
	}
	sort.SliceStable(out, func(i, j int) bool {
		bi, ci := catRank(out[i])
		bj, cj := catRank(out[j])
		if bi != bj {
			return bi < bj
		}
		if ci != cj {
			return ci < cj
		}
		return ord.Position(out[i].catID, out[i].s.ID) < ord.Position(out[j].catID, out[j].s.ID)
	})
	n, last := 0, -1
	for i := range out {
		if out[i].catID != last {
			last = out[i].catID
			if start := ord.NumberStart(last); start > 0 && start > n {
				n = start - 1
			}
		}
		n++
		out[i].num = n
	}
	return out
}

// categoriesOf lists the categories that contain at least one placement, in
// panel order (uncategorized last). Empty categories are hidden from apps.
func categoriesOf(placed []placement, cats []store.Category) []category {
	seen := map[int]bool{}
	out := []category{}
	for _, p := range placed { // the placements' order is the line's category order
		if seen[p.catID] {
			continue
		}
		seen[p.catID] = true
		if p.catID == 0 {
			continue
		}
		out = append(out, category{CategoryID: strconv.Itoa(p.catID), CategoryName: p.catName})
	}
	if seen[0] {
		out = append(out, category{CategoryID: "0", CategoryName: "Uncategorized"})
	}
	return out
}

// streamEntry is a channel or VOD stream as the player API lists it; lock:
// the line's age lock.
func (h *Handler) streamEntry(base string, num int, s store.Stream, catID string, lock ageLock) map[string]any {
	catIDs := s.CategoryIDs
	if len(catIDs) == 0 {
		catIDs = []int{0}
	}
	e := map[string]any{
		"num":           num,
		"name":          s.Name,
		"stream_id":     s.ID,
		"stream_icon":   logo(base, s.LogoURL),
		"added":         strconv.FormatInt(s.CreatedAt.Unix(), 10),
		"is_adult":      adultFlag(s.IsAdult),
		"category_id":   catID,
		"category_ids":  catIDs,
		"custom_sid":    "",
		"direct_source": "",
	}
	if s.StreamType == "vod" {
		e["stream_type"] = "movie"
		e["rating"] = ""
		e["rating_5based"] = 0
		if lock.holdsStream(&s) {
			e["age_lock"] = "1"
		}
		e["container_extension"] = streamContainer(&s)
	} else {
		e["stream_type"] = "live"
		if s.Radio {
			e["radio"] = 1             // for players that know it (the web player shows the logo)
			if h.set.Get().RadioType { // what apps with a radio section look for; others drop the channel
				e["stream_type"] = "radio_streams"
			}
		}
		e["custom_sid"] = s.EngineOptions.CustomSID // the channel's Custom Channel SID (#102): Enigma2 links the guide by it
		e["epg_channel_id"] = s.EPGKey()
		e["tv_archive"], e["tv_archive_duration"] = archiveFlags(s)
	}
	return e
}

func xcStatus(u *store.User, err error) string {
	switch {
	case u == nil:
		return "Disabled"
	case errors.Is(err, auth.ErrExpired):
		return "Expired"
	case errors.Is(err, auth.ErrBanned):
		return "Banned"
	case errors.Is(err, auth.ErrDisabled), errors.Is(err, auth.ErrSuspended):
		return "Disabled"
	}
	return "Active"
}

func (h *Handler) userInfo(r *http.Request, u *store.User, password string) map[string]any {
	var exp any // XC sends null for unlimited accounts
	if until := u.PlayableUntil(); until != nil {
		exp = strconv.FormatInt(until.Unix(), 10)
	}
	trial := "0"
	if u.IsTrial {
		trial = "1"
	}
	return map[string]any{
		"username":               u.Username,
		"password":               password,
		"message":                h.lineMessage(r, u),
		"auth":                   1,
		"status":                 "Active",
		"exp_date":               exp,
		"is_trial":               trial,
		"active_cons":            strconv.Itoa(h.auth.ActiveConnections(r.Context(), u.ID)),
		"created_at":             strconv.FormatInt(u.CreatedAt.Unix(), 10),
		"max_connections":        strconv.Itoa(u.MaxConnections),
		"allowed_output_formats": outputFormats(u),
		"web_player":             !formatRule(u) || store.Plays(u.OutFormats, store.FormatPlayer), // the web player may play the line
		"lang":                   i18n.LangFrom(r.Context()),
		"adult_mode":             adultMode(u),
		"broadcast":              h.set.Get().BroadcastMessage,
		"expiry_warning":         h.expiresSoon(u),
		"adult_pin_set":          u.AdultPinHash != "",
		// the age lock (agelock.go): the age the player asks for the PIN from (0 = off)
		"age_pin":     u.AgePin,
		"age_unrated": u.AgeUnrated,
		// IPTV OS extra: how the line's lists name a film that is there in
		// several languages ("work" = once, "each" = every language).
		"vod_listing": h.listing(u),
	}
}

func (h *Handler) serverInfo(r *http.Request) map[string]any {
	host, port := splitHost(r)
	now := time.Now().In(h.loc())
	httpsPort := "443"
	if httpx.IsHTTPS(r) {
		httpsPort = port // apps build their HTTPS addresses from https_port
	}
	return map[string]any{
		"url":             host,
		"port":            port,
		"https_port":      httpsPort,
		"server_protocol": httpx.Scheme(r), // apps build stream URLs from this: never send them to plain HTTP on a TLS-only panel
		"rtmp_port":       "1935",
		"timezone":        h.set.Get().Timezone,
		"timestamp_now":   now.Unix(),
		"time_now":        now.Format("2006-01-02 15:04:05"),
		"process":         true,
		// IPTV OS extra: the playlist link form the panel hands out (Settings ›
		// Playlist & API), so the web player copies the same one.
		"playlist_url_style": h.set.Get().PlaylistURLStyle,
	}
}

func adultFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// Guide returns EPG listings (imported guides and generated 24/7 schedules).
type Guide interface {
	Programmes(ctx context.Context, channelIDs []string, from, to time.Time, perChannel int) ([]store.EPGProgramme, error)
	Listings(ctx context.Context, want []playout.Listing, channel func(i int) error, programme func(i int, p *store.EPGProgramme) error) error
	Revision(ctx context.Context, keys []string) (string, error)
}

// expiresSoon reports whether the line expires within the notice period.
func (h *Handler) expiresSoon(u *store.User) bool {
	days := h.set.Get().ExpiryNoticeDays
	return days > 0 && u.ExpDate != nil && u.StartHours == nil && time.Until(*u.ExpDate) < time.Duration(days)*24*time.Hour
}

// expiryNotice is the text about the end of a line that has one.
func (h *Handler) expiryNotice(lang string, u *store.User) string {
	return h.b.T(lang, "api.expiry_notice", "date", u.ExpDate.In(h.loc()).Format("02.01.2006"))
}

// lineMessage is the text IPTV apps show from user_info.message: the
// operator's broadcast and an expiry notice, or the welcome text.
func (h *Handler) lineMessage(r *http.Request, u *store.User) string {
	lang := i18n.LangFrom(r.Context())
	var parts []string
	if m := strings.TrimSpace(h.set.Get().BroadcastMessage); m != "" {
		parts = append(parts, m)
	}
	if h.expiresSoon(u) {
		parts = append(parts, h.expiryNotice(lang, u))
	}
	if len(parts) == 0 {
		return h.b.T(lang, "api.welcome", "server", h.serverName())
	}
	return strings.Join(parts, " · ")
}

// m3uCatchup is what a channel's #EXTINF line says beside the usual: that it
// is a radio station, and that it has
// catch-up: with "shift" it asks for the channel's own address with
// ?utc=<start>&lutc=<now> (shiftOf).
func m3uCatchup(s store.Stream) string {
	radio := ""
	if s.Radio && s.StreamType == "live" {
		radio = ` radio="true"`
	}
	on, days := archiveFlags(s)
	if on == 0 || s.StreamType != "live" {
		return radio
	}
	return radio + ` catchup="shift" catchup-days="` + strconv.Itoa(days) + `"`
}

// shiftOf reads utc and lutc of a channel's address: from when to play, and
// what the time is for the player. Without a time, or with one of the last
// minute, the channel is meant live.
func shiftOf(r *http.Request, now time.Time) (start time.Time, minutes int, ok bool) {
	utc, err := strconv.ParseInt(r.URL.Query().Get("utc"), 10, 64)
	if err != nil || utc <= 0 || now.Unix()-utc < 60 {
		return time.Time{}, 0, false
	}
	// "shift" names no end: it plays on up to now
	return time.Unix(utc, 0), int(min((now.Unix()-utc)/60, maxShiftMinutes)), true
}
