package xtream

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The Stalker / Ministra portal protocol, for clients that do not load the
// HTML portal but talk to the portal API themselves: Formuler / MYTVOnline
// in portal mode, TiviMate, OTT Navigator and IPTV Smarters with a "Stalker
// portal" login, the Kodi stalker add-on, StbEmu in its internal-portal mode
// and MAG firmware in protocol mode. They all ask one of
//
//	/portal.php  /c/portal.php  /stalker_portal/c/portal.php
//	/server/load.php  /stalker_portal/server/load.php
//
// with ?type=<module>&action=<name>, the MAC in the "mac" cookie and – after
// type=stb&action=handshake issued one – the token in "Authorization: Bearer".
// Every answer is JSON {"js": …}.
//
// The same paths exist under the per-line portal URL, /s/<token>/…: the
// token names the line whose devices may sign in there (stb.go).
//
// A token is a box session (stb.go) of the device with that MAC: the same
// line lookup, portal check, binding, status checks and connection limits
// as the HTML portal. The handshake issues the token at once (also for an
// unknown MAC); get_profile then signs the device in and reports in the
// profile's "status" whether it may watch (0) or is blocked (2, with
// "block_msg": unknown MAC, wrong portal, expired line, in use elsewhere …).
//
// Channel and movie commands carry the line's stream URLs with the session
// token in place of the password. use_http_tmp_link is on, so clients ask
// create_link before every play: that refreshes the session and gives a URL
// with a live token even after a long time on one channel.
//
// The video club (type=vod) lists the line's movies and the library's series
// the way Ministra 5 does: a series is an item with is_series=1 whose
// "series" array holds its season numbers; get_ordered_list with
// movie_id=<series> lists its seasons (is_season=1), with season_id=<season>
// the episodes (is_episode=1) whose cmd plays the file. type=series is the
// same module restricted to series (some apps ask it for the seasons).
// Catch-up (tv_archive) hands out the MPEG-TS timeshift URL.

const (
	stalkerPending  = 10 * time.Minute // a token between handshake and sign-in
	stalkerPageSize = 14               // channels per page of get_ordered_list (the Ministra default)
	stalkerGuideMax = 20000            // about how many programmes get_epg_info answers
	stalkerFavTTL   = 400 * 24 * time.Hour
	stalkerText     = "generated in: 0s; query counter: 0; cache hits: 0; cache miss: 0; php errors: 0; sql errors: 0;"
)

func stalkerPendingKey(hash string) string { return "stb:k:" + hash }
func stalkerFavKey(devID int64) string     { return "stb:fav:" + strconv.FormatInt(devID, 10) }
func stalkerVODFavKey(devID int64) string  { return "stb:favvod:" + strconv.FormatInt(devID, 10) }

var stalkerPaths = []string{
	"/portal.php", "/c/portal.php", "/stalker_portal/portal.php", "/stalker_portal/c/portal.php",
	"/server/load.php", "/c/server/load.php", "/stalker_portal/server/load.php", "/stalker_portal/c/server/load.php",
}

// portalTokenPrefix is where the per-line portal lives: /s/<token>/….
const portalTokenPrefix = "/s/{token}"

func (h *Handler) registerStalker(mux *http.ServeMux) {
	for _, p := range stalkerPaths {
		for _, pre := range []string{"", portalTokenPrefix} {
			mux.HandleFunc("GET "+pre+p, h.stalker)
			mux.HandleFunc("POST "+pre+p, h.stalker)
		}
	}
}

// stalkerToken is the client's token: the Bearer header, or (emulators) the
// token parameter.
func stalkerToken(r *http.Request) string {
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "Bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return strings.TrimSpace(r.Form.Get("token"))
}

// stalkerMAC is the box's MAC: the mac or vmac parameter, the "metrics"
// JSON some apps send with get_profile (Smart STB), else the mac cookie.
func stalkerMAC(r *http.Request) string {
	for _, k := range []string{"mac", "vmac"} {
		if m := NormalizeMAC(r.Form.Get(k)); m != "" {
			return m
		}
	}
	if raw := r.Form.Get("metrics"); raw != "" && len(raw) < 2048 {
		var m struct {
			MAC string `json:"mac"`
		}
		if json.Unmarshal([]byte(raw), &m) == nil {
			if v := NormalizeMAC(m.MAC); v != "" {
				return v
			}
		}
	}
	return cookieMAC(r)
}

// cookieMAC is the MAC in the "mac" cookie MAG firmware and emulators send
// ("00%3A1A%3A79%3A…" or plain), "" when there is none.
func cookieMAC(r *http.Request) string {
	c, err := r.Cookie("mac")
	if err != nil {
		return ""
	}
	v, _ := url.QueryUnescape(c.Value)
	return NormalizeMAC(v)
}

// stalkerJSON writes the protocol's {"js": …} envelope.
func stalkerJSON(w http.ResponseWriter, v any) {
	httpx.JSON(w, http.StatusOK, map[string]any{"js": v, "text": stalkerText})
}

// stalkerUnauthorized tells the client its token is gone: it handshakes again.
func stalkerUnauthorized(w http.ResponseWriter) {
	httpx.JSON(w, http.StatusUnauthorized, map[string]any{"js": false, "text": "Authorization failed"})
}

// stalkerSession is what a token stands for: a signed-in device (u, devID;
// err when its line may not watch), or – before get_profile – just the MAC
// it was issued to.
type stalkerSession struct {
	tok, hash string
	u         *store.User
	devID     int64
	err       error
	mac       string // pending: the MAC of the handshake
	prevHash  string // pending: hash of the token the client had before
	denied    bool   // pending: the sign-in was refused (answered without counting again)
}

func (h *Handler) stalker(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	_ = r.ParseForm()
	w.Header().Set("Cache-Control", "no-store")
	typ, action := r.Form.Get("type"), r.Form.Get("action")
	tok := stalkerToken(r)
	if typ == "stb" && action == "handshake" {
		h.stalkerHandshake(w, r, tok)
		return
	}
	s, r, ok := h.stalkerResolve(w, r, tok)
	if !ok {
		return
	}
	switch typ {
	case "stb":
		h.stalkerSTB(w, r, s, action)
		return
	case "watchdog":
		h.stalkerEvents(w, r, s, action)
		return
	}
	if s.u == nil || s.err != nil {
		stalkerUnauthorized(w) // not signed in: the client handshakes and reads the profile
		return
	}
	switch typ {
	case "itv":
		h.stalkerITV(w, r, s, action)
	case "epg":
		h.stalkerEPG(w, r, s, action)
	case "tv_archive":
		h.stalkerArchive(w, r, s, action)
	case "vod", "series":
		h.stalkerVOD(w, r, s, typ, action)
	case "account_info":
		h.stalkerAccount(w, r, s)
	default:
		stalkerJSON(w, []any{})
	}
}

// stalkerHandshake issues the token. A client that brings a token whose
// session or handshake is still alive keeps it.
func (h *Handler) stalkerHandshake(w http.ResponseWriter, r *http.Request, tok string) {
	ctx := r.Context()
	prev := ""
	if strings.HasPrefix(tok, stbTokenPrefix) && len(tok) <= 128 {
		hash := stbHash(tok)
		if _, ok, _ := h.c.KVGet(ctx, stbSessionKey(hash)); ok {
			stalkerJSON(w, map[string]any{"token": tok, "random": hash[:16], "not_valid": 0})
			return
		}
		if _, ok, _ := h.c.KVGet(ctx, stalkerPendingKey(hash)); ok {
			stalkerJSON(w, map[string]any{"token": tok, "random": hash[:16], "not_valid": 0})
			return
		}
		prev = hash
	}
	nt, err := newSTBToken()
	if err == nil {
		err = h.c.KVSet(ctx, stalkerPendingKey(stbHash(nt)), stalkerMAC(r)+"|"+prev, stalkerPending)
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	stalkerJSON(w, map[string]any{"token": nt, "random": stbHash(nt)[:16], "not_valid": 0})
}

// stalkerResolve looks the token up; false = answered (401 or a fault).
func (h *Handler) stalkerResolve(w http.ResponseWriter, r *http.Request, tok string) (*stalkerSession, *http.Request, bool) {
	if !strings.HasPrefix(tok, stbTokenPrefix) || len(tok) > 128 {
		stalkerUnauthorized(w)
		return nil, r, false
	}
	ctx, ip := r.Context(), httpx.ClientIP(r)
	s := &stalkerSession{tok: tok, hash: stbHash(tok)}
	u, devID, app, err := h.stbSessionByToken(r, tok)
	switch {
	case err == nil:
		s.u, s.devID = u, devID
		r = withAsks(withSTB(withDevice(r.WithContext(i18n.WithLang(ctx, h.b.ForRequest(r, u.LangPreference)))), app), true) // the box asks for its parental PIN (censored)
		// A portal app reaches the panel through its vendor's servers (Smart
		// STB) while the TV fetches the stream itself: the line's network
		// rules (countries, VPN, IPs) are applied where the stream is played,
		// and the app server's address is not recorded as the viewer's.
		if !app {
			if cerr := h.auth.CheckClient(ctx, u, ip, r.UserAgent()); cerr != nil {
				h.log.Info("log.line_restricted", "user", u.Username, "ip", ip, "reason", h.log.T(auth.MessageKey(cerr)))
				s.err = cerr
			} else {
				h.auth.Observe(ctx, u, ip, r.UserAgent())
			}
		} else {
			h.auth.Used(ctx, u.ID)
		}
		return s, r, true
	case errors.Is(err, auth.ErrSTBSession):
		val, ok, kerr := h.c.KVGet(ctx, stalkerPendingKey(s.hash))
		if kerr != nil {
			h.authError(w, r, kerr)
			return nil, r, false
		}
		if !ok {
			stalkerUnauthorized(w)
			return nil, r, false
		}
		p := strings.Split(val, "|")
		s.mac = p[0]
		if len(p) > 1 {
			s.prevHash = p[1]
		}
		s.denied = len(p) > 2 && p[2] == "denied"
		return s, r, true
	case u != nil && auth.IsClientError(err): // known line that may not watch (expired …)
		s.u, s.devID, s.err = u, devID, err
		r = withDevice(r.WithContext(i18n.WithLang(ctx, h.b.ForRequest(r, u.LangPreference))))
		return s, r, true
	}
	h.authError(w, r, err)
	return nil, r, false
}

// ---- type=stb -----------------------------------------------------------------

func (h *Handler) stalkerSTB(w http.ResponseWriter, r *http.Request, s *stalkerSession, action string) {
	switch action {
	case "get_profile":
		h.stalkerProfile(w, r, s)
	case "do_auth":
		h.stalkerDoAuth(w, r, s)
	case "get_localization":
		stalkerJSON(w, map[string]any{})
	case "get_modules", "get_all_modules":
		stalkerJSON(w, map[string]any{
			"all_modules":      []string{"tv", "epg", "vclub", "account_info", "settings", "favorites"},
			"disabled_modules": []string{"karaoke", "audioclub", "radio", "anec", "game", "weather", "downloads", "records", "remote_pvr", "cities_list", "vclub_adv", "course", "ex", "tvcost", "mediaplayer"},
		})
	case "get_events":
		h.stalkerEvents(w, r, s, action)
	case "get_storages":
		stalkerJSON(w, []any{})
	case "set_parent_password":
		stalkerJSON(w, h.stalkerParentPin(r, s))
	default: // log, set_last_id …
		stalkerJSON(w, true)
	}
}

// parentPin is the parental PIN the box checks by itself.
func parentPin(u *store.User) string {
	if u == nil || u.ParentPin == "" {
		return "0000"
	}
	return u.ParentPin
}

// stalkerParentPin stores the PIN chosen on the box; false = not stored. The
// new PIN is "pass" (repeated in "repeat_pass"), or "parent_password" alone.
func (h *Handler) stalkerParentPin(r *http.Request, s *stalkerSession) bool {
	if s.u == nil || s.err != nil || s.u.Kind != "mag" {
		return false
	}
	pin := r.Form.Get("pass")
	if pin == "" {
		pin = r.Form.Get("parent_password")
	}
	if again := r.Form.Get("repeat_pass"); again != "" && again != pin || !auth.ValidParentPin(pin) {
		return false
	}
	u, err := h.sink.SetParentPin(r.Context(), s.u.ID, pin)
	if err != nil {
		h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		return false
	}
	_ = h.c.DropUser(r.Context(), u)
	return true
}

// stalkerSignIn is what the client reports about its device in get_profile.
func stalkerSignIn(r *http.Request, mac, prevHash string) stbSignIn {
	cut := func(s string, n int) string { return store.CutUTF8(strings.TrimSpace(s), n) }
	model := cut(r.Form.Get("stb_type"), 64)
	if model == "" {
		model = "Stalker app"
	}
	return stbSignIn{mac: mac, serial: cut(r.Form.Get("sn"), 64), model: model, devID: cut(r.Form.Get("device_id"), 128),
		portalToken: portalTokenOf(r), prevHash: prevHash}
}

func (h *Handler) stalkerProfile(w http.ResponseWriter, r *http.Request, s *stalkerSession) {
	lang := i18n.LangFrom(r.Context())
	switch {
	case s.u != nil && s.err == nil:
		stalkerJSON(w, h.stalkerProfileOf(r, s, 0, ""))
		return
	case s.u != nil:
		stalkerJSON(w, h.stalkerProfileOf(r, s, 2, h.b.T(lang, auth.MessageKey(s.err))))
		return
	}
	mac := s.mac
	if mac == "" {
		mac = stalkerMAC(r)
	}
	if mac == "" {
		stalkerJSON(w, h.stalkerProfileOf(r, s, 2, h.b.T(lang, "error.stb_mac")))
		return
	}
	if s.denied && s.mac != "" {
		stalkerJSON(w, h.stalkerProfileOf(r, s, 2, h.b.T(lang, "error.stb_denied")+" "+mac))
		return
	}
	in := stalkerSignIn(r, mac, s.prevHash)
	u, dev, err := h.stbAuthorize(r, in)
	h.stalkerSignedIn(w, r, s, in, u, dev, err, false)
}

// stalkerDoAuth is the login form some clients show when the profile said
// no: another sign-in attempt (there is no password; the login is the MAC
// over the right portal URL).
func (h *Handler) stalkerDoAuth(w http.ResponseWriter, r *http.Request, s *stalkerSession) {
	if s.u != nil && s.err == nil {
		stalkerJSON(w, true)
		return
	}
	mac := s.mac
	if mac == "" {
		mac = stalkerMAC(r)
	}
	if mac == "" || s.u != nil {
		stalkerJSON(w, false)
		return
	}
	in := stalkerSignIn(r, mac, s.prevHash)
	u, dev, err := h.stbAuthorize(r, in)
	h.stalkerSignedIn(w, r, s, in, u, dev, err, true)
}

// stalkerSignedIn answers get_profile (the profile) or do_auth (true/false)
// after the sign-in attempt.
func (h *Handler) stalkerSignedIn(w http.ResponseWriter, r *http.Request, s *stalkerSession, in stbSignIn, u *store.User, dev *store.Device, err error, doAuth bool) {
	ctx, ip := r.Context(), httpx.ClientIP(r)
	if u != nil {
		r = withDevice(r.WithContext(i18n.WithLang(ctx, h.b.ForRequest(r, u.LangPreference))))
	}
	lang := i18n.LangFrom(r.Context())
	blocked := func(msg string) {
		if doAuth {
			stalkerJSON(w, false)
			return
		}
		stalkerJSON(w, h.stalkerProfileOf(r, s, 2, msg))
	}
	var denied *stbDenied
	switch {
	case errors.As(err, &denied):
		if !h.stbCountFail(r, in.mac, denied.logKey) {
			return
		}
		_ = h.c.KVSet(ctx, stalkerPendingKey(s.hash), in.mac+"|"+s.prevHash+"|denied", stalkerPending)
		if doAuth {
			stalkerJSON(w, false)
			return
		}
		stalkerJSON(w, h.stalkerProfileOf(r, s, 2, h.b.T(lang, "error.stb_denied")+" "+in.mac))
	case err == nil:
		if err := h.stbStartSession(ctx, u, dev, ip, in.model, s.tok, true); err != nil {
			h.authError(w, r, err)
			return
		}
		_ = h.c.KVDel(ctx, stalkerPendingKey(s.hash))
		if in.box { // a protocol app's server address is not the viewer's: the stream server records the TV
			h.auth.Observe(ctx, u, ip, r.UserAgent())
		} else {
			h.auth.Used(ctx, u.ID)
		}
		s.u, s.devID, s.err = u, dev.ID, nil
		if doAuth {
			stalkerJSON(w, true)
			return
		}
		stalkerJSON(w, h.stalkerProfileOf(r, s, 0, ""))
	case errors.Is(err, errSTBInUse):
		s.u = u
		blocked(h.b.T(lang, "error.stb_in_use"))
	case u != nil && auth.IsClientError(err):
		s.u = u
		blocked(h.b.T(lang, auth.MessageKey(err)))
	default:
		h.authError(w, r, err)
	}
}

// stalkerProfileOf is the profile in the common Ministra shape.
func (h *Handler) stalkerProfileOf(r *http.Request, s *stalkerSession, status int, msg string) map[string]any {
	v := h.set.Get()
	tz := v.Timezone
	if tz == "" {
		tz = "Europe/London"
	}
	mac := s.mac
	if mac == "" {
		mac = stalkerMAC(r)
	}
	var id int64
	name, expires := "", ""
	if s.u != nil {
		id, name = s.u.ID, s.u.Username
		if until := s.u.PlayableUntil(); until != nil {
			expires = until.In(h.loc()).Format("2006-01-02 15:04:05")
		}
	}
	stbType := store.CutUTF8(strings.TrimSpace(r.Form.Get("stb_type")), 64)
	return map[string]any{
		"id": id, "name": name, "sname": "", "pass": "", "parent_password": parentPin(s.u),
		"bright": 50, "contrast": 50, "saturation": 50, "video_out": "hdmi", "volume": 100,
		"playback_buffer_bytes": 0, "playback_buffer_size": 0, "audio_out": 0,
		"mac": mac, "ip": httpx.ClientIP(r), "ls": "", "version": "IPTVOS", "lang": i18n.LangFrom(r.Context()), "locale": "en_GB.utf8",
		"city_id": 0, "hd": 1, "main_notify": 0, "fav_itv_on": 1,
		"now_playing_start": "", "now_playing_type": "0", "now_playing_content": "", "additional_services_on": "1",
		"time_last_play_tv": "", "time_last_play_video": "", "last_itv_id": 0,
		"updated": map[string]string{"anec": "", "vclub": "", "tv": ""}, "hd_content": 1, "image_version": "218",
		"login": name, "password": "", "aspect": "fit_16_9", "timezone": tz, "default_timezone": tz,
		"status": status, "block_msg": msg, "msg": msg, "tv_quality": "high", "stb_type": stbType, "settings_password": "",
		"show_tv_channel_logo": 1, "play_in_preview_by_ok": "1", "plasma_saving": 1, "strict_stb_type_check": 0,
		"allow_subscription_from_stb": 0, "token": s.tok, "watchdog_timeout": 120, "max_local_recordings": 0,
		"storages": map[string]any{}, "last_id": 0, "last_ch_id": 0, "expires": expires, "tariff_expired_date": expires,
		"fname": "", "phone": "", "tariff_plan": "", "comment": "", "account_balance": 0,
		"web_proxy_host": "", "web_proxy_port": "", "web_proxy_user": "", "web_proxy_pass": "", "web_proxy_exclude_list": "",
		"ts_enabled": 0, "ts_enable_icon": 0, "ts_path": "", "ts_max_length": 0, "ts_buffer_use": "", "ts_action_on_exit": "", "ts_delay": "",
		"rtsp_type": 4, "rtsp_flags": 0, "demo_video_url": "", "cas_type": 0, "cas_params": "", "cas_additional_params": "",
		"plasma_saving_timeout": 600, "overwrite_stb_name": "", "shoutcast": 0, "fading_tv_retry_timeout": 0,
	}
}

// ---- streams -------------------------------------------------------------------

// stbStreamURL is a stream of the line for the device: the session token in
// place of the password.
func stbStreamURL(r *http.Request, kind string, u *store.User, tok string, id int64, ext string) string {
	return stbBase(r, u) + "/" + kind + "/" + url.PathEscape(u.Username) + "/" + url.PathEscape(tok) + "/" + strconv.FormatInt(id, 10) + "." + ext
}

// stbBase is the panel's address in a portal session's stream links
// (#192, owner 19 Dec 2026: old MAG boxes and TLS): a box's player gets
// HTTP also when its portal came over HTTPS (a portal URL typed with
// https:// keeps working, its links stay HTTP); a line set to HTTPS, or a
// browser's player (the HTML portal's own), keeps HTTPS. The panel and
// Caddy answer the player paths over HTTP on every name and never send
// them to HTTPS. Logos and the guide stay on the page's own scheme (the
// box's browser loaded the page over it; a page on HTTPS may not load
// HTTP pictures).
func stbBase(r *http.Request, u *store.User) string {
	base := panelBase(r)
	host, ok := strings.CutPrefix(base, "https://")
	if !ok {
		return base
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		if p != "443" {
			return base // a port of its own: plain HTTP is not there
		}
		host = h
		if strings.Contains(h, ":") {
			host = "[" + h + "]"
		}
	}
	line := ""
	if u != nil {
		line = u.PlayScheme
	}
	if playscheme.Choose(line, playscheme.Classify(r, true, true), true) == "https" {
		return base
	}
	return "http://" + host
}

// stalkerCmdID is the stream id in a command ("ffrt http://…/live/u/p/5.ts",
// "/media/100000007.mpg"); 0 when there is none.
var stalkerCmdIDRe = regexp.MustCompile(`/(\d+)\.([A-Za-z0-9]{1,5})(?:\?\S*)?$`)

func stalkerCmdID(cmd string) int64 {
	id, _ := stalkerCmdIDExt(cmd)
	return id
}

// stalkerCmdIDExt is the stream id and the file extension of a command.
func stalkerCmdIDExt(cmd string) (int64, string) {
	cmd = strings.TrimSpace(cmd)
	if i := strings.LastIndex(cmd, " "); i >= 0 {
		cmd = strings.TrimSpace(cmd[i+1:]) // "ffrt <url>", "auto /media/…"
	}
	m := stalkerCmdIDRe.FindStringSubmatch(cmd)
	if m == nil {
		return 0, ""
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	return id, m[2]
}

// stalkerLink is create_link's answer.
func stalkerLink(id int64, cmd string) map[string]any {
	return map[string]any{"id": strconv.FormatInt(id, 10), "cmd": cmd, "streamer_id": 0, "link_id": 0, "load": 0, "error": ""}
}

// ---- type=itv ------------------------------------------------------------------

// stalkerFavs reads the device's favourite channel ids (best effort).
func (h *Handler) stalkerFavs(r *http.Request, s *stalkerSession) map[string]bool {
	return h.stalkerIDs(r, stalkerFavKey(s.devID))
}

// stalkerIDs reads a device's set of ids (best effort).
func (h *Handler) stalkerIDs(r *http.Request, key string) map[string]bool {
	out := map[string]bool{}
	val, ok, _ := h.c.KVGet(r.Context(), key)
	if !ok {
		return out
	}
	for _, id := range strings.Split(val, ",") {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

// stalkerChannel is a channel in Ministra's shape.
func stalkerChannel(r *http.Request, s *stalkerSession, p placement, adultCat map[int]bool, fav map[string]bool) map[string]any {
	st := p.s
	id := strconv.FormatInt(st.ID, 10)
	cmd := "ffrt " + stbStreamURL(r, "live", s.u, s.tok, st.ID, "ts")
	archive, days := archiveFlags(*st)
	censored := 0
	if st.IsAdult || adultCat[p.catID] {
		censored = 1
	}
	favFlag := 0
	if fav[id] {
		favFlag = 1
	}
	return map[string]any{
		"id": id, "number": strconv.Itoa(p.num), "name": st.Name, "cmd": cmd, "cmd_1": "", "cmd_2": "", "cmd_3": "",
		"cost": "0", "count": "0", "status": 1, "hd": 1, "tv_genre_id": strconv.Itoa(p.catID), "base_ch": 1,
		"xmltv_id": st.EPGKey(), "service_id": "", "bonus_ch": "0", "volume_correction": "0", "use_http_tmp_link": 1,
		"mc_cmd": "", "enable_tv_archive": archive, "tv_archive_duration": days, "archive": archive, "allow_pvr": 0,
		"allow_local_pvr": 0, "allow_remote_pvr": 0, "allow_local_timeshift": "0", "wowza_tmp_link": "0", "wowza_dvr": "0",
		"flussonic_dvr": "0", "nginx_secure_link": "0", "nimble_dvr": "0", "correct_time": "0", "modified": "",
		"lock": 0, "fav": favFlag, "censored": censored, "genres_str": p.catName, "cur_playing": "", "epg": []any{}, "open": 1, "pvr": "0",
		"logo": logo(panelBase(r), st.LogoURL),
		"cmds": []map[string]any{{
			"id": id, "ch_id": id, "priority": "0", "url": cmd, "status": "1", "use_http_tmp_link": "1", "wowza_tmp_link": "0",
			"user_agent_filter": "", "use_load_balancing": "0", "changed": "", "enable_monitoring": "0", "enable_balancer_monitoring": "0",
			"nginx_secure_link": "0", "flussonic_dvr": "0", "wowza_dvr": "0", "nimble_dvr": "0", "edgecast_dvr": "0", "catchup_type": "", "flussonic_tmp_link": "0",
		}},
	}
}

// stalkerPage is a page of a list in Ministra's shape; size 0 = all at once.
func stalkerPage(items []map[string]any, page, size int) map[string]any {
	return stalkerPageOf(len(items), page, size, func(i int) map[string]any { return items[i] })
}

// stalkerPageOf is stalkerPage of total entries of which only the page's are made.
func stalkerPageOf(total, page, size int, entry func(i int) map[string]any) map[string]any {
	if size <= 0 || size > total {
		size = max(total, 1)
	}
	if page < 1 {
		page = 1
	}
	from := min((page-1)*size, total)
	to := min(from+size, total)
	data := make([]map[string]any, 0, to-from) // a box expects a list, never null
	for i := from; i < to; i++ {
		data = append(data, entry(i))
	}
	return map[string]any{"total_items": total, "max_page_items": size, "selected_item": 0, "cur_page": page, "data": data}
}

// stalkerLive loads the line's channels, their categories and which of those are adult.
func (h *Handler) stalkerLive(r *http.Request, u *store.User) ([]placement, []store.Category, map[int]bool, error) {
	ctx := r.Context()
	streams, err := h.st.StreamsForUser(ctx, u.ID, "live")
	if err != nil {
		return nil, nil, nil, err
	}
	cats, _ := h.st.CachedCategories(ctx)
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	adult := map[int]bool{}
	for _, c := range cats {
		if c.IsAdult {
			adult[c.ID] = true
		}
	}
	return place(streams, cats, ord), cats, adult, nil
}

func (h *Handler) stalkerITV(w http.ResponseWriter, r *http.Request, s *stalkerSession, action string) {
	ctx := r.Context()
	switch action {
	case "set_fav":
		ids := []string{}
		for _, part := range strings.FieldsFunc(r.Form.Get("fav_ch"), func(c rune) bool { return c == ',' || c == ' ' || c == '[' || c == ']' || c == '"' }) {
			if _, err := strconv.ParseInt(part, 10, 64); err == nil && len(ids) < 500 {
				ids = append(ids, part)
			}
		}
		_ = h.c.KVSet(ctx, stalkerFavKey(s.devID), strings.Join(ids, ","), stalkerFavTTL)
		stalkerJSON(w, true)
		return
	case "get_fav", "get_fav_ids":
		ids := []string{}
		for id := range h.stalkerFavs(r, s) {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		stalkerJSON(w, ids)
		return
	case "set_last_id", "set_cur_ch":
		stalkerJSON(w, true)
		return
	}
	placed, cats, adult, err := h.stalkerLive(r, s.u)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	switch action {
	case "get_genres":
		out := []map[string]any{{"id": "*", "title": "All", "alias": "all", "active_sub": true, "censored": 0}}
		for _, c := range categoriesOf(placed, cats) {
			cid, _ := strconv.Atoi(c.CategoryID)
			censored := 0
			if adult[cid] {
				censored = 1
			}
			out = append(out, map[string]any{"id": c.CategoryID, "title": c.CategoryName, "alias": c.CategoryID, "active_sub": true, "censored": censored})
		}
		stalkerJSON(w, out)
	case "get_all_channels", "get_ordered_list", "get_all_fav_channels":
		fav := h.stalkerFavs(r, s)
		genre, search := r.Form.Get("genre"), strings.ToLower(strings.TrimSpace(r.Form.Get("search")))
		favOnly := action == "get_all_fav_channels" || r.Form.Get("fav") == "1"
		// A channel in several categories stands once in the list of all and in
		// the favorites. get_all_channels keeps it per category: some boxes
		// fetch that list once and filter it by tv_genre_id themselves.
		once := action == "get_all_fav_channels" || action == "get_ordered_list" && (genre == "" || genre == "*")
		seen := map[int64]bool{}
		out := make([]placement, 0, len(placed))
		for _, p := range placed {
			if action != "get_all_channels" && genre != "" && genre != "*" && genre != strconv.Itoa(p.catID) {
				continue
			}
			if favOnly && !fav[strconv.FormatInt(p.s.ID, 10)] {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(p.s.Name), search) {
				continue
			}
			if once {
				if seen[p.s.ID] {
					continue
				}
				seen[p.s.ID] = true
			}
			out = append(out, p)
		}
		if r.Form.Get("sortby") == "name" {
			sort.SliceStable(out, func(i, j int) bool { return out[i].s.Name < out[j].s.Name })
		}
		entry := func(i int) map[string]any { return stalkerChannel(r, s, out[i], adult, fav) }
		if action == "get_ordered_list" {
			page, _ := strconv.Atoi(r.Form.Get("p"))
			stalkerJSON(w, stalkerPageOf(len(out), page, stalkerPageSize, entry))
			return
		}
		stalkerJSON(w, stalkerPageOf(len(out), 1, 0, entry))
	case "create_link":
		cmd := r.Form.Get("cmd")
		id := stalkerCmdID(cmd)
		for _, p := range placed {
			if p.s.ID == id {
				link := h.directLiveLink(r, s.u, id) // the streaming server itself: no redirect for the player to follow
				if link == "" {
					link = stbStreamURL(r, "live", s.u, s.tok, id, "ts")
				}
				stalkerJSON(w, stalkerLink(id, "ffrt "+link))
				return
			}
		}
		stalkerJSON(w, stalkerLink(id, cmd)) // not ours: as it came
	case "get_epg_info":
		hours, _ := strconv.Atoi(r.Form.Get("period"))
		if hours <= 0 {
			hours = 3
		}
		hours = min(hours, 24)
		now := time.Now()
		byKey := map[string][]*store.Stream{}
		var ids []string
		channels := 0
		for _, p := range placed {
			if k := p.s.EPGKey(); k != "" {
				channels++
				if _, seen := byKey[k]; !seen {
					ids = append(ids, k)
				}
				byKey[k] = append(byKey[k], p.s)
			}
		}
		data := map[string][]map[string]any{}
		if len(ids) > 0 {
			// the whole period; a line of thousands of channels gets the next few of each
			progs, err := h.play.Programmes(h.viewer(ctx, s.u), ids, now, now.Add(time.Duration(hours)*time.Hour), max(2, stalkerGuideMax/channels))
			if err == nil {
				for _, pr := range progs {
					for _, st := range byKey[pr.ChannelID] {
						id := strconv.FormatInt(st.ID, 10)
						data[id] = append(data[id], h.stalkerProg(st, pr, now))
					}
				}
			}
		}
		stalkerJSON(w, map[string]any{"data": data})
	default:
		stalkerJSON(w, []any{})
	}
}

// ---- type=epg ------------------------------------------------------------------

// stalkerProgID names a programme so that tv_archive can find it again.
func stalkerProgID(s *store.Stream, p store.EPGProgramme) string {
	return fmt.Sprintf("%d_%d_%d", s.ID, p.Start.Unix(), p.Stop.Unix())
}

// stalkerProg is a programme in Ministra's shape.
func (h *Handler) stalkerProg(s *store.Stream, p store.EPGProgramme, now time.Time) map[string]any {
	loc := h.loc()
	archive := 0
	if h.watchable(s, p.Start, p.Stop, now) {
		archive = 1
	}
	id := stalkerProgID(s, p)
	return map[string]any{
		"id": id, "real_id": id, "ch_id": strconv.FormatInt(s.ID, 10), "correct_time": "0",
		"time": p.Start.In(loc).Format("2006-01-02 15:04:05"), "time_to": p.Stop.In(loc).Format("2006-01-02 15:04:05"),
		"t_time": p.Start.In(loc).Format("15:04"), "t_time_to": p.Stop.In(loc).Format("15:04"),
		"duration": int64(p.Stop.Sub(p.Start).Seconds()), "name": p.Title, "descr": p.Description, "category": p.Category,
		"director": "", "actor": "", "start_timestamp": p.Start.Unix(), "stop_timestamp": p.Stop.Unix(),
		"mark_memo": 0, "mark_archive": archive,
	}
}

// stalkerProgs lists a channel's programmes between from and to.
func (h *Handler) stalkerProgs(r *http.Request, u *store.User, chID string, from, to time.Time, limit int) ([]map[string]any, *store.Stream) {
	id, _ := strconv.ParseInt(chID, 10, 64)
	s, err := h.st.StreamForUser(r.Context(), u.ID, id)
	if err != nil {
		return nil, nil
	}
	out := []map[string]any{}
	if s.EPGKey() == "" {
		return out, s
	}
	progs, err := h.play.Programmes(h.viewer(r.Context(), u), []string{s.EPGKey()}, from, to, limit)
	if err != nil {
		return out, s
	}
	now := time.Now()
	for _, p := range progs {
		out = append(out, h.stalkerProg(s, p, now))
	}
	return out, s
}

func (h *Handler) stalkerEPG(w http.ResponseWriter, r *http.Request, s *stalkerSession, action string) {
	now := time.Now()
	switch action {
	case "get_short_epg":
		size, _ := strconv.Atoi(r.Form.Get("size"))
		if size <= 0 || size > 50 {
			size = 4
		}
		progs, _ := h.stalkerProgs(r, s.u, r.Form.Get("ch_id"), now, now.Add(guideFuture), size)
		stalkerJSON(w, progs)
	case "get_simple_data_table":
		day := now.In(h.loc())
		if d, err := time.ParseInLocation("2006-01-02", r.Form.Get("date"), h.loc()); err == nil {
			day = d
		}
		from := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, h.loc())
		progs, _ := h.stalkerProgs(r, s.u, r.Form.Get("ch_id"), from, from.AddDate(0, 0, 1), 0)
		page := stalkerPage(progs, 1, 0)
		for i, p := range progs {
			if st, _ := p["start_timestamp"].(int64); st <= now.Unix() {
				if sp, _ := p["stop_timestamp"].(int64); sp > now.Unix() {
					page["selected_item"] = i
				}
			}
		}
		stalkerJSON(w, page)
	default:
		stalkerJSON(w, []any{})
	}
}

// ---- type=tv_archive ----------------------------------------------------------

// stalkerArchive turns a programme ("auto /media/<id>.mpg", id from the EPG)
// into the line's catch-up URL.
func (h *Handler) stalkerArchive(w http.ResponseWriter, r *http.Request, s *stalkerSession, action string) {
	if action != "create_link" {
		stalkerJSON(w, []any{})
		return
	}
	cmd := r.Form.Get("cmd")
	name := cmd
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), ".mpg")
	parts := strings.Split(name, "_")
	if len(parts) != 3 {
		stalkerJSON(w, stalkerLink(0, cmd))
		return
	}
	id, _ := strconv.ParseInt(parts[0], 10, 64)
	start, _ := strconv.ParseInt(parts[1], 10, 64)
	stop, _ := strconv.ParseInt(parts[2], 10, 64)
	st, err := h.st.StreamForUser(r.Context(), s.u.ID, id)
	if err != nil || start <= 0 || stop <= start || !h.watchable(st, time.Unix(start, 0), time.Unix(stop, 0), time.Now()) {
		stalkerJSON(w, stalkerLink(id, cmd))
		return
	}
	stop = min(stop, time.Now().Unix())
	stalkerJSON(w, stalkerLink(id, "ffmpeg "+stbTimeshiftURL(r, s.u, s.tok, id, start, max(1, (stop-start+59)/60))))
}

// stbTimeshiftURL is the catch-up range of a channel as MPEG-TS, in the XC
// path form (the start as Unix seconds) with the session token.
func stbTimeshiftURL(r *http.Request, u *store.User, tok string, id, start, minutes int64) string {
	return stbBase(r, u) + "/timeshift/" + url.PathEscape(u.Username) + "/" + url.PathEscape(tok) + "/" +
		strconv.FormatInt(minutes, 10) + "/" + strconv.FormatInt(start, 10) + "/" + strconv.FormatInt(id, 10) + ".ts"
}

// ---- type=vod ------------------------------------------------------------------

// stalkerMovie is a movie of the line: a VOD stream or a library title.
type stalkerMovie struct {
	id                                               int64 // XC stream id; a series: stalkerSeriesOffset + item id
	name, oname, desc, pic, genres, director, actors string
	year, rating                                     string
	score                                            float32 // rating as a number
	runtime                                          int
	added                                            time.Time
	adult                                            bool
	age, mpaa                                        string   // "16+", "PG-13"; "": not rated
	locked                                           bool     // held by the line's age lock (agelock.go)
	catID                                            string   // the main one
	catIDs                                           []string // a library title: every category it is listed in
	ext                                              string
	series                                           *store.VODItem // a series of the library
	// others: the other versions of the series the line may see, when its lists
	// name every work once (versions.go): their episodes stand under this series
	others []int64
}

// holds: id is this series or one of the versions listed under it.
func (m stalkerMovie) holds(id int64) bool {
	return m.series != nil && (m.series.ID == id || slices.Contains(m.others, id))
}

// in: the movie is listed in the category.
func (m *stalkerMovie) in(cat string) bool { return m.catID == cat || slices.Contains(m.catIDs, cat) }

func catStrings(ids []int) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.Itoa(id)
	}
	return out
}

// adultCategories are the ids of the categories a box asks the PIN for: those
// marked as adult, and an adult library's own ones.
func adultCategories(cats []store.Category, views []libraryView) map[string]bool {
	adult := map[string]bool{}
	for _, c := range cats {
		if c.IsAdult {
			adult[strconv.Itoa(c.ID)] = true
		}
	}
	for _, v := range views {
		if !v.lib.Adult {
			continue
		}
		adult[strconv.Itoa(libCatID(v.lib.ID, 0))] = true
		for _, c := range v.auto {
			adult[strconv.Itoa(c.ID)] = true
		}
	}
	return adult
}

// stalkerMovies lists the line's movies and their categories.
func (h *Handler) stalkerMovies(r *http.Request, u *store.User) ([]stalkerMovie, []category, map[string]bool, error) {
	ctx := r.Context()
	streams, lock, err := h.listedStreams(ctx, u, "vod")
	if err != nil {
		return nil, nil, nil, err
	}
	cats, _ := h.st.CachedCategories(ctx)
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	placed := place(streams, cats, ord)
	var out []stalkerMovie
	for _, p := range placed {
		s := p.s
		out = append(out, stalkerMovie{id: s.ID, name: s.Name, oname: s.Name, pic: logo(panelBase(r), s.LogoURL), genres: p.catName,
			added: s.CreatedAt, adult: s.IsAdult, locked: lock.holdsStream(s), catID: strconv.Itoa(p.catID), ext: streamContainer(p.s)})
	}
	categories := categoriesOf(placed, cats)
	views := h.libraries(ctx, u, "movie")
	adult := adultCategories(cats, views)
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			out = append(out, stalkerMovie{id: movieOffset + it.ID, name: displayName(it), oname: it.OriginalTitle, desc: it.Overview, pic: logo(panelBase(r), it.Poster),
				genres: strings.Join(it.Genres, ", "), director: it.Director, actors: it.Actors, year: yearStr(it), rating: ratingStr(it.Rating), score: it.Rating,
				runtime: it.Runtime, added: it.AddedAt, adult: v.adult(it), age: ageLabel(it), mpaa: mpaaStr(it), locked: v.ageLocked(it), catID: strconv.Itoa(v.itemCat(it)), catIDs: catStrings(v.itemCats(it)), ext: containerExt(it.Container)})
		}
	}
	categories = append(categories, libraryCategories(views, categories)...)
	return out, categories, adult, nil
}

func (h *Handler) stalkerMovieEntry(r *http.Request, s *stalkerSession, m stalkerMovie, adultCat map[string]bool) map[string]any {
	censored := 0
	if m.adult || adultCat[m.catID] || m.locked { // the box asks for its parental PIN
		censored = 1
	}
	e := map[string]any{
		"id": strconv.FormatInt(m.id, 10), "name": m.name, "o_name": m.oname, "description": m.desc,
		"pic": m.pic, "screenshot_uri": m.pic, "cover_big": m.pic, "time": strconv.Itoa(m.runtime), "year": m.year,
		"director": m.director, "actors": m.actors, "genres_str": m.genres, "rating_imdb": m.rating, "rating_kinopoisk": "", "age": m.age, "rating_mpaa": m.mpaa,
		"added":     m.added.In(h.loc()).Format("2006-01-02 15:04:05"),
		"is_series": 0, "is_movie": 1, "is_season": 0, "is_episode": 0, "censored": censored, "hd": 1, "fav": 0, "category_id": m.catID, "lock": 0, "status": 1,
		"has_files": 1, "series": []any{}, "path": "", "accessed": 1, "count": 0, "use_http_tmp_link": 0,
	}
	if m.series != nil {
		// A series: the seasons are its "series"; the cmd is a folder that
		// create_link resolves (with &series=<season> to its first episode).
		e["is_series"], e["is_movie"], e["series"], e["cmd"], e["rtsp_url"] = 1, 0, []int{}, "auto /media/"+strconv.FormatInt(m.id, 10)+".mpg", ""
		e["has_files"], e["use_http_tmp_link"] = boolInt(m.series.Episodes > 0), 1
		return e
	}
	u := stbStreamURL(r, "movie", s.u, s.tok, m.id, m.ext)
	e["cmd"], e["rtsp_url"] = "ffmpeg "+u, u
	return e
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- series (Ministra 5 video club with seasons) ----------------------------------

const (
	stalkerSeriesOffset = 300_000_000   // a series in the video club: offset + item id
	stalkerSeasonBase   = 1_000_000_000 // a season below 100: base + item id*100 + season number
	stalkerYearBase     = 2_000_000_000 // any other season ("2024"): base + the id of its first episode; boxes keep 32-bit ids
)

// stalkerSeasonID is the id of a season; first: the lowest id of its episodes.
func stalkerSeasonID(itemID int64, season int, first int64) int64 {
	if id := stalkerSeasonBase + itemID*100 + int64(season); season < 100 && id < stalkerYearBase {
		return id
	}
	return stalkerYearBase + first
}

// stalkerSeasonOf splits a season id into its series' item id and season number.
func (h *Handler) stalkerSeasonOf(ctx context.Context, id int64) (int64, int, bool) {
	switch {
	case id < stalkerSeasonBase:
		return 0, 0, false
	case id < stalkerYearBase:
		v := id - stalkerSeasonBase
		return v / 100, int(v % 100), true
	}
	item, season, err := h.st.EpisodeSeason(ctx, id-stalkerYearBase)
	return item, season, err == nil
}

// firstOfSeason is the lowest id of a season's episodes.
func firstOfSeason(eps []store.VODEpisode, season int) (first int64) {
	for _, e := range eps {
		if e.Season == season && (first == 0 || e.ID < first) {
			first = e.ID
		}
	}
	return first
}

func isStalkerSeriesID(id int64) bool { return id >= stalkerSeriesOffset && id < stalkerSeasonBase }

// stalkerSeries lists the line's series (as video club items) and their
// categories; adult: which categories are adult ones.
func (h *Handler) stalkerSeries(r *http.Request, u *store.User) (list []stalkerMovie, categories []category, adult map[string]bool) {
	views := h.libraries(r.Context(), u, "series")
	var out []stalkerMovie
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			out = append(out, stalkerMovie{id: stalkerSeriesOffset + it.ID, name: displayName(it), oname: it.OriginalTitle, desc: it.Overview, pic: logo(panelBase(r), it.Poster),
				genres: strings.Join(it.Genres, ", "), director: it.Director, actors: it.Actors, year: yearStr(it), rating: ratingStr(it.Rating), score: it.Rating,
				runtime: it.Runtime, added: it.ContentAt, adult: v.adult(it), age: ageLabel(it), mpaa: mpaaStr(it), locked: v.ageLocked(it), catID: strconv.Itoa(v.itemCat(it)), catIDs: catStrings(v.itemCats(it)), series: it,
				others: v.others[it.ID]})
		}
	}
	cats, _ := h.st.CachedCategories(r.Context())
	return out, libraryCategories(views, nil), adultCategories(cats, views)
}

// stalkerSeasonNumbers fills in the seasons ("series") of the series on a page.
// others: the versions listed under a series (stalkerMovie.others), whose
// seasons count as its own.
func (h *Handler) stalkerSeasonNumbers(ctx context.Context, page []map[string]any, others map[int64][]int64) {
	at := map[int64]map[string]any{}
	under := map[int64]int64{} // a version → the series it is listed under
	var ids []int64
	for _, e := range page {
		if e["is_series"] == 1 {
			id, _ := strconv.ParseInt(fmt.Sprint(e["id"]), 10, 64)
			id -= stalkerSeriesOffset
			at[id] = e
			ids = append(ids, id)
			for _, o := range others[id] {
				under[o] = id
				ids = append(ids, o)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	seasons, err := h.st.SeasonsWithFiles(ctx, ids)
	if err != nil {
		return
	}
	for id, list := range seasons {
		if _, own := at[id]; own {
			at[id]["series"] = list
		}
	}
	for o, id := range under {
		have, _ := at[id]["series"].([]int)
		for _, n := range seasons[o] {
			if !slices.Contains(have, n) {
				have = append(have, n)
			}
		}
		slices.Sort(have)
		at[id]["series"] = have
	}
}

// stalkerEpisodes are the playable episodes of a series in season / episode order.
func (h *Handler) stalkerEpisodes(r *http.Request, m stalkerMovie) []store.VODEpisode {
	all := map[int64][]store.VODEpisode{}
	for _, id := range append([]int64{m.series.ID}, m.others...) {
		eps, err := h.st.ItemEpisodes(r.Context(), id)
		if err != nil {
			continue
		}
		for _, e := range eps {
			if e.Files > 0 && !e.Reused {
				all[id] = append(all[id], e)
			}
		}
	}
	// an episode only another version has stands at its place in the season
	return withOtherVersions(all, m.series.ID, m.others)
}

// stalkerSeasonEntries lists a series' seasons the way Ministra 5 does: each
// is an item with is_season=1 whose "series" holds the episode numbers.
func (h *Handler) stalkerSeasonEntries(r *http.Request, s *stalkerSession, m stalkerMovie, adultCat map[string]bool) []map[string]any {
	eps := h.stalkerEpisodes(r, m)
	nums := map[int][]any{}
	var order []int
	for _, e := range eps {
		if _, seen := nums[e.Season]; !seen {
			order = append(order, e.Season)
		}
		nums[e.Season] = append(nums[e.Season], e.Episode)
	}
	own, _ := h.st.ItemSeasonDetails(r.Context(), m.series.ID) // a season's name, text and picture typed by hand
	out := make([]map[string]any, 0, len(order))
	for _, n := range order {
		name := fmt.Sprintf("Season %d", n)
		if n == 0 {
			name = "Specials"
		}
		if own[n].Name != "" {
			name = own[n].Name
		}
		e, id := h.stalkerMovieEntry(r, s, m, adultCat), stalkerSeasonID(m.series.ID, n, firstOfSeason(eps, n))
		e["id"], e["name"], e["o_name"] = strconv.FormatInt(id, 10), name, name
		if own[n].Overview != "" {
			e["description"] = own[n].Overview
		}
		if pic := logo(panelBase(r), own[n].Poster); pic != "" {
			e["pic"], e["screenshot_uri"], e["cover_big"] = pic, pic, pic
		}
		e["is_series"], e["is_season"], e["season_number"], e["series"] = 0, 1, n, nums[n]
		// an app may play an episode by its season: create_link with this command and series=<episode>
		e["cmd"], e["rtsp_url"], e["use_http_tmp_link"], e["has_files"] = fmt.Sprintf("auto /media/%d.mpg", id), "", 0, 1
		e["movie_id"], e["time"] = strconv.FormatInt(m.id, 10), ""
		out = append(out, e)
	}
	return out
}

// stalkerEpisodeEntry is an episode of a season (is_episode=1) with the
// command that plays its file; season: the season's id.
func (h *Handler) stalkerEpisodeEntry(r *http.Request, s *stalkerSession, m stalkerMovie, season int64, e store.VODEpisode, adultCat map[string]bool) map[string]any {
	title := e.Title
	if title == "" {
		title = fmt.Sprintf("Episode %d", e.Episode)
	}
	pic := logo(panelBase(r), e.Still) // an uploaded picture is the panel's own
	if pic == "" {
		pic = m.pic
	}
	year, air := m.year, ""
	if e.AirDate != nil {
		year, air = strconv.Itoa(e.AirDate.Year()), e.AirDate.Format("2006-01-02")
	}
	u := stbStreamURL(r, "series", s.u, s.tok, episodeOffset+e.ID, stalkerEpisodeExt(e))
	out := h.stalkerMovieEntry(r, s, m, adultCat)
	out["id"], out["name"], out["o_name"] = strconv.FormatInt(episodeOffset+e.ID, 10), fmt.Sprintf("%d. %s", e.Episode, title), title
	out["description"], out["pic"], out["screenshot_uri"], out["cover_big"] = e.Overview, pic, pic, pic
	out["time"], out["year"], out["released"] = strconv.Itoa(e.Runtime), year, air
	out["is_series"], out["is_season"], out["is_episode"], out["series"] = 0, 0, 1, []any{}
	out["season_number"], out["series_number"], out["episode_number"] = e.Season, e.Episode, e.Episode
	out["movie_id"], out["season_id"] = strconv.FormatInt(m.id, 10), strconv.FormatInt(season, 10)
	out["cmd"], out["rtsp_url"], out["use_http_tmp_link"], out["has_files"] = "ffmpeg "+u, u, 1, 1
	return out
}

func stalkerEpisodeExt(e store.VODEpisode) string {
	if e.Container != "" {
		return e.Container
	}
	return "mp4"
}

// stalkerEpisodeLink is create_link's answer for an episode: a fresh URL
// with the live token (the extension stays the file's).
func stalkerEpisodeLink(r *http.Request, s *stalkerSession, id int64, ext string) map[string]any {
	if ext == "" || ext == "mpg" {
		ext = "mp4"
	}
	return stalkerLink(id, "ffmpeg "+stbStreamURL(r, "series", s.u, s.tok, id, ext))
}

// stalkerEpisodeLinkFor is stalkerEpisodeLink, or with the 2.0 engine the
// stream server's address when the episode has a file there.
func (h *Handler) stalkerEpisodeLinkFor(r *http.Request, s *stalkerSession, id int64, ext string) map[string]any {
	if link := h.engine2VODLink(r, s.u, 0, id-episodeOffset); link != "" {
		return stalkerLink(id, "ffmpeg "+link)
	}
	return stalkerEpisodeLink(r, s, id, ext)
}

// stalkerVODFav adds or removes the title a box marks as favourite.
func (h *Handler) stalkerVODFav(r *http.Request, s *stalkerSession, on bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(cmp.Or(r.Form.Get("video_id"), r.Form.Get("movie_id"))), 10, 64)
	if err != nil || id <= 0 {
		return
	}
	key, name := stalkerVODFavKey(s.devID), strconv.FormatInt(id, 10)
	fav := h.stalkerIDs(r, key)
	if fav[name] == on || on && len(fav) >= 500 {
		return
	}
	if on {
		fav[name] = true
	} else {
		delete(fav, name)
	}
	_ = h.c.KVSet(r.Context(), key, strings.Join(slices.Sorted(maps.Keys(fav)), ","), stalkerFavTTL)
}

func (h *Handler) stalkerVOD(w http.ResponseWriter, r *http.Request, s *stalkerSession, typ, action string) {
	switch action {
	case "set_fav", "del_fav":
		// one title at a time: a box names it as video_id
		h.stalkerVODFav(r, s, action == "set_fav")
		stalkerJSON(w, true)
		return
	case "set_last_id", "set_not_ended", "set_played":
		stalkerJSON(w, true)
		return
	case "get_categories", "get_ordered_list", "create_link", "get_abc":
	default:
		stalkerJSON(w, []any{})
		return
	}
	var movies []stalkerMovie
	var cats []category
	adult := map[string]bool{}
	if typ == "vod" {
		var err error
		if movies, cats, adult, err = h.stalkerMovies(r, s.u); err != nil {
			h.authError(w, r, err)
			return
		}
	}
	series, seriesCats, seriesAdult := h.stalkerSeries(r, s.u)
	maps.Copy(adult, seriesAdult)
	movies = append(movies, series...)
	cats = append(cats, seriesCats...)
	switch action {
	case "get_abc":
		stalkerJSON(w, []map[string]any{{"id": "*", "title": "All"}})
	case "get_categories":
		out := []map[string]any{{"id": "*", "title": "All", "alias": "all", "active_sub": true, "censored": 0}}
		for _, c := range cats {
			censored := 0
			if adult[c.CategoryID] {
				censored = 1
			}
			out = append(out, map[string]any{"id": c.CategoryID, "title": c.CategoryName, "alias": c.CategoryID, "active_sub": true, "censored": censored})
		}
		stalkerJSON(w, out)
	case "get_ordered_list":
		page, _ := strconv.Atoi(r.Form.Get("p"))
		one, _ := strconv.ParseInt(r.Form.Get("movie_id"), 10, 64)
		if isStalkerSeriesID(one) {
			// Inside a series: its seasons, or the episodes of one season.
			for _, m := range movies {
				if m.id != one || m.series == nil {
					continue
				}
				seasonID, _ := strconv.ParseInt(r.Form.Get("season_id"), 10, 64)
				itemID, season, ok := h.stalkerSeasonOf(r.Context(), seasonID)
				if !ok || !m.holds(itemID) {
					stalkerJSON(w, stalkerPage(h.stalkerSeasonEntries(r, s, m, adult), page, stalkerPageSize))
					return
				}
				out := []map[string]any{}
				for _, e := range h.stalkerEpisodes(r, m) {
					if e.Season == season {
						out = append(out, h.stalkerEpisodeEntry(r, s, m, seasonID, e, adult))
					}
				}
				stalkerJSON(w, stalkerPage(out, page, stalkerPageSize))
				return
			}
			stalkerJSON(w, stalkerPage(nil, page, stalkerPageSize))
			return
		}
		if one != 0 {
			// Inside a movie (Ministra 5 apps such as Smart STB open a movie as a
			// folder and ask for its video files): one file row, playable, so the
			// app does not show the movie folder again.
			for _, m := range movies {
				if m.id == one && m.series == nil {
					f := h.stalkerMovieEntry(r, s, m, adult)
					f["is_movie"], f["is_episode"], f["movie_id"], f["use_http_tmp_link"] = 0, 1, strconv.FormatInt(m.id, 10), 1
					f["has_files"] = 0 // a leaf: nothing below it to list (has_files marks a folder with files inside)
					stalkerJSON(w, stalkerPage([]map[string]any{f}, page, stalkerPageSize))
					return
				}
			}
		}
		cat, search := r.Form.Get("category"), strings.ToLower(strings.TrimSpace(r.Form.Get("search")))
		if g := r.Form.Get("genre"); cat == "" && g != "" {
			cat = g
		}
		fav, favOnly := h.stalkerIDs(r, stalkerVODFavKey(s.devID)), r.Form.Get("fav") == "1"
		list := make([]stalkerMovie, 0, len(movies))
		for _, m := range movies {
			if favOnly && !fav[strconv.FormatInt(m.id, 10)] {
				continue
			}
			if cat != "" && cat != "*" && !m.in(cat) {
				continue
			}
			if one != 0 && m.id != one {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(m.name), search) {
				continue
			}
			list = append(list, m)
		}
		switch r.Form.Get("sortby") {
		case "name":
			sort.SliceStable(list, func(i, j int) bool { return list[i].name < list[j].name })
		case "rating":
			sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
		default: // added: newest first
			sort.SliceStable(list, func(i, j int) bool { return list[i].added.After(list[j].added) })
		}
		answer := stalkerPageOf(len(list), page, stalkerPageSize, func(i int) map[string]any { // only the page: a library has tens of thousands of titles
			e := h.stalkerMovieEntry(r, s, list[i], adult)
			e["fav"] = boolInt(fav[strconv.FormatInt(list[i].id, 10)])
			return e
		})
		others := map[int64][]int64{}
		for _, m := range list {
			if len(m.others) > 0 {
				others[m.series.ID] = m.others
			}
		}
		h.stalkerSeasonNumbers(r.Context(), answer["data"].([]map[string]any), others)
		stalkerJSON(w, answer)
	case "create_link":
		cmd := r.Form.Get("cmd")
		id, ext := stalkerCmdIDExt(cmd)
		switch {
		case id > episodeOffset && id < stalkerSeriesOffset: // an episode: a fresh URL with the live token
			stalkerJSON(w, h.stalkerEpisodeLinkFor(r, s, id, ext))
			return
		case isStalkerSeriesID(id): // the series folder (&series=<season>): the first episode of that season
			season, _ := strconv.Atoi(r.Form.Get("series"))
			for _, m := range movies {
				if m.id != id || m.series == nil {
					continue
				}
				eps := h.stalkerEpisodes(r, m)
				for _, e := range eps {
					if season == 0 || e.Season == season {
						stalkerJSON(w, h.stalkerEpisodeLinkFor(r, s, episodeOffset+e.ID, stalkerEpisodeExt(e)))
						return
					}
				}
			}
			stalkerJSON(w, stalkerLink(id, cmd))
			return
		case id > movieOffset && id < episodeOffset: // a favourite may name a copy that was merged
			id = movieOffset + h.mergedFilm(r.Context(), s.u, id-movieOffset)
		}
		if itemID, season, ok := h.stalkerSeasonOf(r.Context(), id); ok { // a season (&series=<episode>): that episode, else its first
			episode, _ := strconv.Atoi(r.Form.Get("series"))
			for _, m := range movies {
				if !m.holds(itemID) {
					continue
				}
				for _, e := range h.stalkerEpisodes(r, m) {
					if e.Season == season && (episode == 0 || e.Episode == episode) {
						stalkerJSON(w, h.stalkerEpisodeLinkFor(r, s, episodeOffset+e.ID, stalkerEpisodeExt(e)))
						return
					}
				}
			}
			stalkerJSON(w, stalkerLink(id, cmd))
			return
		}
		for _, m := range movies {
			if m.id == id && m.series == nil {
				link := ""
				if id > movieOffset && id < episodeOffset { // a library title: with the 2.0 engine the stream server itself
					link = h.engine2VODLink(r, s.u, id-movieOffset, 0)
				}
				if link == "" {
					link = stbStreamURL(r, "movie", s.u, s.tok, id, m.ext)
				}
				stalkerJSON(w, stalkerLink(id, "ffmpeg "+link))
				return
			}
		}
		stalkerJSON(w, stalkerLink(id, cmd))
	}
}

// ---- type=account_info ---------------------------------------------------------

func (h *Handler) stalkerAccount(w http.ResponseWriter, r *http.Request, s *stalkerSession) {
	end := "Unlimited"
	if until := s.u.PlayableUntil(); until != nil {
		end = until.In(h.loc()).Format("2006-01-02 15:04:05")
	}
	stalkerJSON(w, map[string]any{
		"mac": stalkerMAC(r), "phone": "", "end_date": end, "expire_billing_date": end, "ls": "", "login": s.u.Username, "fname": "",
		"status": 1, "tariff_plan": "", "account_balance": "0", "max_online": s.u.MaxConnections,
	})
}
