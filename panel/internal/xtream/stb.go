package xtream

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// MAG lines work only on their set-top boxes (MAG and emulators such as
// Smart STB), which open the line's own portal at /s/<token>/c/ (the shared
// /c/ when the per-line portal is off) and sign in with their MAC address:
//
//	POST /s/<token>/stb/api/login   mac, sn, model, device_id   (also /stb/api/login)
//	GET  /stb/api/ping              username, password=<session>   (every minute);
//	                                messages=1: a message for the screen comes back (boxmessages.go);
//	                                commands=1: a command for the box (boxcommands.go)
//
// The box never gets a password. It gets a session token that the portal
// uses in place of the password on player_api.php, the line API and the
// stream URLs. The session is bound to the box's IP, ends after a few
// minutes without ping, and a box is at one address at a time: the same MAC
// signing in from another place while the box is on is refused and reported
// as a clone – unless it brings the token of that session: then it is the
// same box behind a new address (a reconnect) and simply gets a new session,
// which ends the ones at the old address. Signing in again at the same
// address leaves the earlier sessions there valid until they run out.
// Stream tokens of a session are always bound to the IP.
//
// Apps that speak the Stalker / Ministra protocol (stalker.go) get the same
// kind of session; theirs follows the address (phones change networks) and
// lives longer, because such apps do not ping.
//
// Guessing and copying MACs is countered by:
//   - the portal URL: every MAG line has a secret portal token in its URL;
//     a device signs in only over its own line's URL (a guessed MAC is
//     worthless without it), and "Generate new" cuts off every box that
//     still uses the old one,
//   - binding: on the first sign-in a device is bound to the serial number
//     and the hardware ID the box reports; another box is refused,
//   - uniform answers: unknown MAC, wrong box and wrong portal look the same
//     and take the same time, so scanning reveals nothing,
//   - limits: failures count towards the IP ban, at most stbFailMax per IP
//     and hour, and a server-wide scan alarm.

const (
	stbTokenPrefix = "stb."
	stbActive      = 3 * time.Minute  // a box without ping for this long is off
	stbAppActive   = 30 * time.Minute // a protocol app without any request for this long is gone
	stbFailMax     = 6                // failed box sign-ins per IP and hour
	stbScanLimit   = 30               // failed box sign-ins per minute (all IPs) = scan
	portalTokenTTL = time.Minute      // portal token → line lookups are cached this long
)

var macRe = regexp.MustCompile(`^[0-9A-F]{12}$`)

// NormalizeMAC returns "00:1A:79:12:34:56" or "" for an invalid address.
func NormalizeMAC(s string) string {
	s = strings.ToUpper(strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(strings.TrimSpace(s)))
	if !macRe.MatchString(s) {
		return ""
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(s[i : i+2])
	}
	return b.String()
}

func stbHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:16])
}

func stbSessionKey(hash string) string { return "stb:s:" + hash }

// STBDeviceKey holds the session of a device ("<hash>|<ip>|<gen>"); deleting
// it ends the device's sessions (device removed or unbound in the panel).
func STBDeviceKey(id int64) string { return "stb:d:" + strconv.FormatInt(id, 10) }

// stbDevSession splits the value of a device key: the hash of the current
// session, its address and the generation of the box sessions there. The
// generation is new whenever the key is (first sign-in, after the sessions
// were ended, a new address), so a session that was ended stays ended.
func stbDevSession(cur string) (hash, ip, gen string) {
	hash, rest, _ := strings.Cut(cur, "|")
	ip, gen, _ = strings.Cut(rest, "|")
	return hash, ip, gen
}

type stbCtxKey struct{}

// isSTB reports whether the request was authenticated with a box session.
func isSTB(r *http.Request) bool { return r.Context().Value(stbCtxKey{}) != nil }

// isSTBApp: the session is a protocol app's (Smart STB, StbEmu, TiviMate …),
// not a box's. Such apps often reach the panel through their vendor's servers
// while the TV fetches the stream itself, so nothing is tied to one address.
func isSTBApp(r *http.Request) bool {
	v, _ := r.Context().Value(stbCtxKey{}).(string)
	return v == "app"
}

// stbSignIn is what a device tells about itself when it signs in.
type stbSignIn struct {
	mac, serial, model, devID string
	portalToken               string // the token of the portal URL the request came over ("" = the shared /c/)
	prevHash                  string // hash of the token of its previous session (reconnect after an address change)
	box                       bool   // a set-top box (the HTML portal); false for a protocol app
}

// stbDenied is a refused sign-in that must look like every other refusal
// (unknown MAC, wrong box, wrong portal).
type stbDenied struct{ logKey string }

func (e *stbDenied) Error() string { return e.logKey }

// errSTBInUse: the MAC has a live session at another address.
var errSTBInUse = errors.New("set-top box in use elsewhere")

// stbSameBox tells whether a sign-in from ip comes from the box that holds
// the device's current session cur ("<hash>|<ip>"): the same address, or –
// after an address change – the token of that session (tokHash).
func stbSameBox(cur, ip, tokHash string) bool {
	hash, curIP, _ := stbDevSession(cur)
	return curIP == ip || tokHash != "" && tokHash == hash
}

// PortalTokenKey caches the line id a portal token stands for ("0" = none).
func PortalTokenKey(tok string) string { return "stb:pt:" + tok }

// portalTokenOf is the token of the per-line portal URL a request came over
// (/s/{token}/…), "" for the shared /c/ portal.
func portalTokenOf(r *http.Request) string {
	tok := r.PathValue("token")
	if !store.ValidPortalToken(tok) {
		return ""
	}
	return tok
}

// portalLine is the MAG line whose portal URL carries tok (nil = none).
// Lookups are cached a minute so that scanning tokens does not hit the
// database.
func (h *Handler) portalLine(ctx context.Context, tok string) *store.User {
	if !store.ValidPortalToken(tok) {
		return nil
	}
	var id int64
	if v, ok, _ := h.c.KVGet(ctx, PortalTokenKey(tok)); ok {
		id, _ = strconv.ParseInt(v, 10, 64)
	} else {
		u, err := h.st.UserByPortalToken(ctx, tok)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if u != nil {
			id = u.ID
		}
		_ = h.c.KVSet(ctx, PortalTokenKey(tok), strconv.FormatInt(id, 10), portalTokenTTL)
	}
	if id == 0 {
		return nil
	}
	u, err := h.auth.UserByID(ctx, id)
	if err != nil || u.Kind != "mag" || u.PortalToken != tok {
		return nil
	}
	return u
}

// portalCheck decides whether the device may sign in over the portal the
// request came through: over a per-line URL (tok != "") the device's line
// must be the token's line; over the shared /c/ only while the per-line
// portal is off. nil = allowed.
func portalCheck(perLine bool, tok string, tokUser *store.User, dev *store.Device) *stbDenied {
	if tok != "" {
		if tokUser == nil || dev == nil || tokUser.ID != dev.UserID {
			return &stbDenied{"log.stb_wrong_portal"}
		}
		return nil
	}
	if perLine {
		return &stbDenied{"log.stb_shared_portal"}
	}
	return nil
}

// stbAuthorize checks a device's sign-in: a MAG line's device, the portal
// URL it came over, the box it is bound to, the line's status and rules,
// and that no other box uses the MAC right now. A *stbDenied is a uniform
// refusal, errSTBInUse a clone, an auth client error a line that may be
// told why. The user is returned with those errors when known.
func (h *Handler) stbAuthorize(r *http.Request, in stbSignIn) (*store.User, *store.Device, error) {
	ctx, ip := r.Context(), httpx.ClientIP(r)
	dev, err := h.st.DeviceByMAC(ctx, in.mac)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, err
	}
	var u *store.User
	if dev != nil {
		if u, err = h.auth.UserByID(ctx, dev.UserID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, nil, err
		}
	}
	if u == nil || u.Kind != "mag" {
		return nil, nil, &stbDenied{"log.stb_unknown"}
	}
	v := h.set.Get()
	if d := portalCheck(v.StbPortalPerLine, in.portalToken, h.portalLine(ctx, in.portalToken), dev); d != nil {
		return nil, nil, d
	}
	// Only real boxes: they always report their serial number (and hardware
	// ID); a desktop browser has neither (and sends its fetch headers).
	// Protocol clients are apps – the setting is about the HTML portal.
	if in.box && v.StbBoxesOnly && !realBox(r, in.serial, in.devID, in.model) {
		return nil, nil, &stbDenied{"log.stb_not_box"}
	}
	bind, refuse := stbBinding(v.StbLockSerial, dev, in)
	if refuse {
		return nil, nil, &stbDenied{"log.stb_serial"}
	}
	if bind {
		if err := h.sink.BindDevice(ctx, dev.ID, in.serial, in.devID); err != nil {
			return nil, nil, err
		}
		h.log.Info("log.stb_bound", "mac", in.mac, "user", u.Username, "serial", in.serial, "ip", ip)
	}
	if err := auth.CheckAccount(u); err != nil {
		h.auth.Refused(ctx, u, err, ip)
		return u, dev, err
	}
	if err := h.auth.CheckClient(ctx, u, ip, ""); err != nil {
		return u, dev, err
	}

	// One session per box: the same MAC from another place while the box is
	// on is a copy. The box itself (same IP, or a new IP with the token of
	// its session) simply gets a new session.
	dkey := STBDeviceKey(dev.ID)
	if cur, ok, _ := h.c.KVGet(ctx, dkey); ok && !stbSameBox(cur, ip, in.prevHash) {
		_, curIP, _ := stbDevSession(cur)
		h.log.Warn("log.stb_clone", "mac", in.mac, "user", u.Username, "ip", ip, "other", curIP)
		alert.Send(h.notify, alert.Event{Type: alert.TypeSecurity, Level: alert.LevelWarning, Key: "notify.stb_clone",
			Link: "/lines", Args: map[string]string{"mac": in.mac, "user": u.Username, "ip": ip, "other": curIP},
			Dedupe: "stb_clone:" + dkey, Window: time.Hour})
		return u, dev, errSTBInUse
	}
	return u, dev, nil
}

// stbBinding decides what a sign-in does with the device's binding: bind
// the device to the client (the first box that tells who it is), or refuse
// the client (with the serial lock on, anything but the bound box). A
// client without a serial number and hardware ID (some apps) is never bound
// and never locks the device for the real box. Neither is a browser (the
// HTML portal without a box API): the ID it sends is its own (older pages
// made one up), so whichever browser came first would lock out the box and
// every other browser. A bound box still refuses a browser.
func stbBinding(lock bool, dev *store.Device, in stbSignIn) (bind, refuse bool) {
	browser := in.box && strings.EqualFold(in.model, "browser")
	identified := !browser && (in.serial != "" || in.devID != "")
	if dev.BoundAt == nil {
		return identified, false
	}
	if !lock || dev.Serial == "" && dev.DeviceID == "" {
		return false, false
	}
	return false, browser || identified && (in.serial != dev.Serial || in.devID != dev.DeviceID)
}

// newSTBToken makes a session token.
func newSTBToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return stbTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// stbStartSession opens the device's session for tok, ending the one it had
// at another address (app = a protocol app's session: follows the address,
// lives longer). A box session at the same address stays valid until it
// runs out: two portal pages of one box (an emulator that loads the page
// twice, a tab left open) would otherwise end each other's session on every
// sign-in, and each signs in again on the 401 – for ever. Such a session is
// tied to the generation of the device key, so it ends with the key.
func (h *Handler) stbStartSession(ctx context.Context, u *store.User, dev *store.Device, ip, model, tok string, app bool) error {
	dkey, hash := STBDeviceKey(dev.ID), stbHash(tok)
	gen := ""
	if cur, ok, _ := h.c.KVGet(ctx, dkey); ok {
		old, oldIP, oldGen := stbDevSession(cur)
		if app || oldIP != ip {
			if old != hash {
				_ = h.c.KVDel(ctx, stbSessionKey(old))
			}
		} else {
			gen = oldGen
		}
	}
	if gen == "" {
		buf := make([]byte, 8)
		if _, err := rand.Read(buf); err != nil {
			return err
		}
		gen = hex.EncodeToString(buf)
	}
	val, ttl := strconv.FormatInt(u.ID, 10)+"|"+strconv.FormatInt(dev.ID, 10)+"|"+ip, stbActive
	if app {
		val, ttl = val+"|app", stbAppActive
	} else {
		val += "|box|" + gen
	}
	if err := h.c.KVSet(ctx, stbSessionKey(hash), val, ttl); err != nil {
		return err
	}
	if err := h.c.KVSet(ctx, dkey, hash+"|"+ip+"|"+gen, ttl); err != nil {
		return err
	}
	_ = h.sink.TouchDevice(ctx, dev.ID, model, ip)
	return nil
}

func (h *Handler) stbLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !h.gate(w, r) {
		return
	}
	_ = r.ParseForm()
	ctx, ip := r.Context(), httpx.ClientIP(r)
	mac := NormalizeMAC(r.Form.Get("mac"))
	serial := strings.TrimSpace(r.Form.Get("sn"))
	model := strings.TrimSpace(r.Form.Get("model"))
	devID := strings.TrimSpace(r.Form.Get("device_id"))
	prev := strings.TrimSpace(r.Form.Get("token")) // the session the box had (sign-in again after an address change)
	if len(serial) > 64 || len(model) > 64 || len(devID) > 128 || len(prev) > 128 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	serial, model, devID = store.CutUTF8(serial, 64), store.CutUTF8(model, 64), store.CutUTF8(devID, 128)
	if mac == "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.stb_mac")
		return
	}
	in := stbSignIn{mac: mac, serial: serial, model: model, devID: devID, portalToken: portalTokenOf(r), box: true}
	if strings.HasPrefix(prev, stbTokenPrefix) {
		in.prevHash = stbHash(prev)
	}
	u, dev, err := h.stbAuthorize(r, in)
	var denied *stbDenied
	if errors.As(err, &denied) {
		h.stbDeny(w, r, mac, denied.logKey)
		return
	}
	if u != nil {
		r = withDevice(r.WithContext(i18n.WithLang(ctx, h.b.ForRequest(r, u.LangPreference))))
	}
	if errors.Is(err, errSTBInUse) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_in_use")
		return
	}
	if err != nil {
		h.stbError(w, r, err)
		return
	}
	tok, err := newSTBToken()
	if err == nil {
		err = h.stbStartSession(ctx, u, dev, ip, model, tok, false)
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	h.auth.Observe(ctx, u, ip, "MAG "+model)
	name, logo, color := h.portalBrand(r)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"username": u.Username, "token": tok,
		"portal": map[string]string{"name": name, "logo": logo, "color": color},
	})
}

// stbError answers a sign-in of a known, correctly bound box that the line
// does not allow (expired, disabled, restricted) – those may be told.
func (h *Handler) stbError(w http.ResponseWriter, r *http.Request, err error) {
	if !auth.IsClientError(err) {
		h.authError(w, r, err)
		return
	}
	httpx.Error(w, r, h.b, http.StatusForbidden, auth.MessageKey(err))
}

// stbDeny answers every failed box sign-in the same way and equally slowly,
// and counts it towards the IP ban and the scan alarm.
func (h *Handler) stbDeny(w http.ResponseWriter, r *http.Request, mac, logKey string) {
	if !h.stbCountFail(r, mac, logKey) {
		return
	}
	httpx.Error(w, r, h.b, http.StatusUnauthorized, "error.stb_denied")
}

// stbCountFail logs a failed sign-in, counts it towards the IP ban and the
// scan alarm and waits the uniform delay; false when the client is gone.
func (h *Handler) stbCountFail(r *http.Request, mac, logKey string) bool {
	ctx, ip := r.Context(), httpx.ClientIP(r)
	h.log.Info(logKey, "mac", mac, "ip", ip)
	h.auth.RefusedRequest(refusals.Box, ip)
	h.failedLogin(r, "mac:"+mac)
	if !h.set.Allowed(ip) {
		if n, err := h.c.Hit(ctx, "bfstb:"+clientip.RateKey(ip), time.Hour); err == nil && n >= stbFailMax {
			mins := h.set.Get().BruteforceBanMinutes
			if mins <= 0 {
				mins = 60
			}
			if !h.holdEdge(ctx, ip) {
				_ = h.c.BanIP(ctx, ip, "bruteforce", time.Duration(mins)*time.Minute)
				h.log.Warn("log.ip_banned", "ip", ip, "user", "mac:"+mac, "count", strconv.FormatInt(n, 10))
				alert.Send(h.notify, alert.Event{Type: alert.TypeSecurity, Level: alert.LevelWarning, Key: "notify.ip_banned", Link: "/settings#bans",
					Args:   map[string]string{"ip": ip, "user": "mac:" + mac, "count": strconv.FormatInt(n, 10), "minutes": strconv.Itoa(mins)},
					Dedupe: "ip_banned:" + ip})
			}
		}
	}
	delay := time.Second
	if n, err := h.c.Hit(ctx, "stb:scan", time.Minute); err == nil && n > stbScanLimit {
		delay = 4 * time.Second
		alert.Send(h.notify, alert.Event{Type: alert.TypeSecurity, Level: alert.LevelWarning, Key: "notify.stb_scan",
			Link: "/settings#bans", Args: map[string]string{"count": strconv.FormatInt(n, 10)}, Dedupe: "stb_scan", Window: time.Hour})
	}
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return false
	}
	return true
}

// stbSession resolves a box session used in place of the password.
func (h *Handler) stbSession(r *http.Request, username, tok string) (*store.User, bool, error) {
	u, _, app, err := h.stbSessionByToken(r, tok)
	if err == nil && u.Username != username {
		return nil, false, auth.ErrSTBSession
	}
	return u, app, err
}

// stbSessionByToken resolves the session of a token: the line and the id of
// the device. A box session is bound to its address; an app session follows
// it. Both are kept alive by every use. The line is returned with the error
// when only its status is wrong (expired …).
func (h *Handler) stbSessionByToken(r *http.Request, tok string) (*store.User, int64, bool, error) {
	ctx, ip := r.Context(), httpx.ClientIP(r)
	hash := stbHash(tok)
	val, ok, err := h.c.KVGet(ctx, stbSessionKey(hash))
	if err != nil {
		return nil, 0, false, err
	}
	p := strings.Split(val, "|")
	if !ok || len(p) < 3 {
		return nil, 0, false, auth.ErrSTBSession
	}
	app, ttl := len(p) > 3 && p[3] == "app", stbActive
	if app {
		ttl = stbAppActive
	}
	if p[2] != ip && !app {
		return nil, 0, false, auth.ErrSTBSession
	}
	dkey := "stb:d:" + p[1]
	// The device's current session, or a box session started at its address
	// under the same device key (one that was ended stays ended).
	cur, ok, _ := h.c.KVGet(ctx, dkey)
	curHash, curIP, curGen := stbDevSession(cur)
	if !ok || curHash != hash && (app || len(p) < 5 || p[4] != curGen || curIP != ip) {
		return nil, 0, false, auth.ErrSTBSession // device removed, unbound or signed in again elsewhere
	}
	uid, _ := strconv.ParseInt(p[0], 10, 64)
	devID, _ := strconv.ParseInt(p[1], 10, 64)
	u, err := h.auth.UserByID(ctx, uid)
	if errors.Is(err, store.ErrNotFound) {
		return nil, 0, false, auth.ErrSTBSession
	}
	if err != nil {
		return nil, 0, false, err
	}
	if u.Kind != "mag" {
		return nil, 0, false, auth.ErrSTBSession
	}
	if p[2] != ip { // an app moved to another network: the session goes with it
		p[2] = ip
		_ = h.c.KVSet(ctx, stbSessionKey(hash), strings.Join(p, "|"), ttl)
		_ = h.c.KVSet(ctx, dkey, hash+"|"+ip+"|"+curGen, ttl)
	} else {
		_ = h.c.KVExpire(ctx, stbSessionKey(hash), ttl)
		_ = h.c.KVExpire(ctx, dkey, ttl)
	}
	if err := auth.CheckAccount(u); err != nil {
		h.auth.Refused(ctx, u, err, ip)
		return u, devID, app, err
	}
	return u, devID, app, nil
}

// withSTB marks a request authenticated by a box session.
func withSTB(r *http.Request, app bool) *http.Request {
	kind := "box"
	if app {
		kind = "app"
	}
	return r.WithContext(context.WithValue(r.Context(), stbCtxKey{}, kind))
}

// stbPing keeps the box's session alive while it plays.
func (h *Handler) stbPing(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	q := r.URL.Query()
	if !strings.HasPrefix(q.Get("password"), stbTokenPrefix) {
		httpx.Text(w, r, h.b, http.StatusUnauthorized, "error.stb_session")
		return
	}
	u, r, err := h.authenticate(r, q.Get("username"), q.Get("password"))
	if err != nil {
		h.authError(w, r, err)
		return
	}
	// a page loaded before it knew messages does not ask for them: none is lost on it
	if q.Get("messages") == "1" {
		if m := h.nextBoxMessage(r, u); m != nil {
			httpx.JSON(w, http.StatusOK, map[string]any{"message": m})
			return
		}
	}
	// commands (boxcommands.go): after the messages, so that a viewer reads what was sent before the box restarts;
	// a page that says "wait" has a message or a PIN entry open
	if !isSTBApp(r) {
		h.boxSeen(r.Context(), u.ID, "portal")
		if q.Get("commands") == "wait" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if c := h.nextBoxCommand(r, u, "portal", q.Get("commands") == "1"); c != nil {
			httpx.JSON(w, http.StatusOK, map[string]any{"command": map[string]any{"id": c.ID, "kind": c.Kind, "stream_id": c.StreamID, "created": c.CreatedAt.Unix()}})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// realBox tells whether a sign-in comes from a set-top box: it reports a
// serial number and a hardware ID, and is not a desktop browser (modern
// browsers always send Sec-Fetch / Sec-CH-UA headers; newer MAG models that
// do as well still name themselves in the user agent). Firmware without
// gSTB.GetUID (MAG 200, early MAG 250, some emulators) reports no hardware
// ID: the serial number is enough when the user agent names a box.
func realBox(r *http.Request, serial, devID, model string) bool {
	if serial == "" || strings.EqualFold(model, "browser") {
		return false
	}
	boxUA := boxAgent(r)
	if devID == "" && !boxUA {
		return false
	}
	browser := r.Header.Get("Sec-Fetch-Mode") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-CH-UA") != ""
	return boxUA || !browser
}

// boxAgent reports whether the user agent names a MAG box (or an emulator
// of one): their players want plain MPEG-TS.
func boxAgent(r *http.Request) bool {
	ua := strings.ToLower(r.UserAgent())
	return strings.Contains(ua, "mag") || strings.Contains(ua, "stbapp") || strings.Contains(ua, "infomir")
}
